package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// followTrip is a run the user wants to be told about: one single run, or the
// same departure on chosen weekdays.
type followTrip struct {
	ID       int64       `json:"id"`
	User     int64       `json:"-"`
	Station  string      `json:"station"`
	Name     string      `json:"name"`
	Line     string      `json:"line"`
	Mode     string      `json:"mode"`
	Head     string      `json:"to"`
	Dep      int32       `json:"-"`        // seconds into the service day
	Weekdays int32       `json:"weekdays"` // bit 0 is Monday, 0 means once
	Lead     int32       `json:"lead"`     // minutes, 0 means no reminder
	Alight   string      `json:"alight"`   // station id, or empty
	Day      int32       `json:"-"`
	JKey     int64       `json:"-"`
	Skip     int32       `json:"-"` // service day on which another run was taken instead
	State    followState `json:"-"`
	Chain    string      `json:"chain,omitempty"` // the rides of one journey share it
	Walk     int32       `json:"walk,omitempty"`  // seconds needed to change to it
	now      *followed
	over     bool // finished long enough to be dropped
}

// followState remembers what was already said about the current run.
type followState struct {
	Day      int32    `json:"day"`
	Reminded bool     `json:"reminded,omitempty"`
	Delay    int64    `json:"delay,omitempty"`
	Platform string   `json:"platform,omitempty"`
	Canceled bool     `json:"canceled,omitempty"`
	Alighted bool     `json:"alighted,omitempty"`
	Alerts   []string `json:"alerts,omitempty"`
	Change   string   `json:"change,omitempty"` // trouble with getting here from the ride before
	From     []string `json:"from,omitempty"`   // runs switched away from, to find the way back
}

// followed is a run resolved in the timetable, with its current predictions.
type followed struct {
	key                 tripKey
	stop                int32
	look                *Look
	sched, est, end     int64
	delay               *int64
	platform            string
	changed, off        bool
	alightName          string
	alightSched, alight int64
	to                  int // where the ride ends: the stop to get off at, or the last one
	live                *Live
	load                int
	side                string // of the doors at the stop to get off
	planned             bool   // the train is known to use its planned platform, unless changed
	actual              func(i int, platform string, changed bool) (string, bool, bool)
}

// arrived is when the ride is over.
func (v *followed) arrived() int64 {
	if v.alight != 0 {
		return v.alight
	}
	return v.end
}

// A finished single trip stays on the list this long after its arrival.
const keepFinished = 30 * 60

const followColumns = `id, user_id, station, name, line, mode, head, dep, weekdays, lead, alight, day, jkey, skip, chain, walk, state`

func (a *App) followTrips(ctx context.Context, where string, args ...any) ([]*followTrip, error) {
	rows, err := a.db.Query(ctx, `SELECT `+followColumns+` FROM follow_trips `+where+` ORDER BY dep, id`, args...)
	if err != nil {
		return nil, err
	}
	var out []*followTrip
	var t followTrip
	var state []byte
	_, err = pgx.ForEachRow(rows, []any{&t.ID, &t.User, &t.Station, &t.Name, &t.Line, &t.Mode, &t.Head, &t.Dep, &t.Weekdays, &t.Lead, &t.Alight, &t.Day, &t.JKey, &t.Skip, &t.Chain, &t.Walk, &state}, func() error {
		c := t
		c.State = followState{}
		out = append(out, &c)
		return json.Unmarshal(state, &c.State)
	})
	return out, err
}

// on tells whether the chosen weekdays include the calendar day of departure,
// which is one later than the service day after midnight.
func (t *followTrip) on(day int32) bool {
	return t.Weekdays&(1<<((day+t.Dep/86400+3)%7)) != 0 // 1970-01-01 was a Thursday
}

type occurrence struct {
	key  tripKey
	trip *Trip
	stop int32
}

// occCache keeps resolved runs, as every follow is looked at twice a minute.
type occCache struct {
	mu   sync.Mutex
	feed *Feed
	m    map[string]*occurrence
}

// occurrenceOn finds the run of a follow on a service day, or nil if there is none.
func (a *App) occurrenceOn(ctx context.Context, f *Feed, t *followTrip, day int32) (*occurrence, error) {
	if t.Weekdays == 0 && day != t.Day {
		return nil, nil
	}
	if t.Weekdays != 0 && (!t.on(day) || day == t.Skip) {
		return nil, nil
	}
	id := fmt.Sprint(t.ID, "|", day, "|", t.JKey, "|", t.Dep)
	a.occ.mu.Lock()
	if a.occ.feed != f || len(a.occ.m) > 5000 {
		a.occ.feed, a.occ.m = f, map[string]*occurrence{}
	}
	o, ok := a.occ.m[id]
	a.occ.mu.Unlock()
	if ok {
		return o, nil
	}
	o, err := a.resolve(ctx, f, t, day)
	if err != nil {
		return nil, err
	}
	a.occ.mu.Lock()
	if a.occ.feed == f {
		a.occ.m[id] = o
	}
	a.occ.mu.Unlock()
	return o, nil
}

func (a *App) resolve(ctx context.Context, f *Feed, t *followTrip, day int32) (*occurrence, error) {
	station, ok := f.stationByID[t.Station]
	if !ok {
		return nil, nil
	}
	if t.Weekdays == 0 {
		k := tripKey{day, t.JKey}
		trip, _, err := a.runOf(ctx, f, k)
		if err == nil {
			for i, s := range trip.Stops {
				if f.Stops[s.Stop].Station == station && s.Dep == t.Dep {
					return &occurrence{k, trip, int32(i)}, nil
				}
			}
		} else if !isNoRows(err) {
			return nil, err
		}
		// A new release may have changed the run, so look for it by time as well.
	}
	const slack = 150 // small timetable changes keep a follow alive
	rows, err := a.db.Query(ctx, `SELECT d.idx, t.idx, t.jkey, t.route, t.service, t.headsign, t.number, t.st
		FROM `+f.Schema+`.deps d JOIN `+f.Schema+`.trips t ON t.idx=d.trip
		WHERE d.stop = ANY($1) AND d.dep BETWEEN $2 AND $3 ORDER BY abs(d.dep-$4), t.idx`, f.Stations[station].stops, t.Dep-slack, t.Dep+slack, t.Dep)
	if err != nil {
		return nil, err
	}
	var found *occurrence
	var c Trip
	var idx int32
	var st []byte
	_, err = pgx.ForEachRow(rows, []any{&idx, &c.Idx, &c.JKey, &c.Route, &c.Service, &c.Head, &c.Number, &st}, func() error {
		r := &f.Routes[c.Route]
		if found == nil && r.Line == t.Line && r.Mode == t.Mode && c.Head == t.Head && f.active(c.Service, day) {
			x := c
			x.Stops = unpackStops(st)
			found = &occurrence{tripKey{day, c.JKey}, &x, idx}
		}
		return nil
	})
	return found, err
}

// current applies live data to a run.
func (a *App) current(ctx context.Context, f *Feed, t *followTrip, o *occurrence) (*followed, error) {
	m, err := a.rt.lookup(ctx, []tripKey{o.key})
	if err != nil {
		return nil, err
	}
	l := m[o.key]
	a.rt.mu.RLock()
	if x := a.rt.extras[o.key]; x != nil {
		l = x.Live
	}
	a.rt.mu.RUnlock()
	base := dayBase(o.key.Day)
	s := o.trip.Stops[o.stop]
	d := Departure{Sched: base + int64(s.Dep), Platform: f.Stops[s.Stop].Platform}
	a.fillLive(&d, l, o.stop)
	v := &followed{key: o.key, stop: o.stop, look: f.Routes[o.trip.Route].Look, sched: d.Sched, est: d.Est, delay: d.Delay,
		platform: d.Platform, changed: d.Changed, off: d.Status == "canceled" || d.Status == "skipped"}
	last := len(o.trip.Stops) - 1
	v.to, v.live = last, l
	if f.Routes[o.trip.Route].Mode == "train" {
		v.actual = func(i int, platform string, changed bool) (string, bool, bool) {
			sched := base + int64(o.trip.Stops[i].Arr)
			if i < last {
				sched = base + int64(o.trip.Stops[i].Dep)
			}
			return a.plat.actual(f.Stations[f.Stops[o.trip.Stops[i].Stop].Station].ID, o.trip.Number, sched, platform, changed)
		}
		var known bool
		v.platform, v.changed, known = v.actual(int(o.stop), v.platform, v.changed)
		v.planned = known && !v.changed
		v.load = a.plat.at(t.Station, o.trip.Number, v.sched).Load
	}
	arrival := func(i int) (int64, int64) {
		sched := base + int64(o.trip.Stops[i].Arr)
		if x := l.arrDelay(int32(i)); x != noDelay {
			return sched, sched + int64(x)
		}
		return sched, sched
	}
	_, v.end = arrival(last)
	if t.Alight != "" {
		for i := int(o.stop) + 1; i <= last; i++ {
			if st := &f.Stations[f.Stops[o.trip.Stops[i].Stop].Station]; st.ID == t.Alight {
				v.alightName, v.to = st.Name, i
				v.alightSched, v.alight = arrival(i)
				v.side = a.plat.at(t.Alight, o.trip.Number, v.alightSched).Side
				break
			}
		}
	}
	return v, nil
}

type event int

const (
	evNone event = iota
	evReminder
	evDelay
	evPlatform
	evCanceled
	evRestored
	evAlight
)

// evaluate decides whether something is worth saying about a run, and records it as said.
func evaluate(t *followTrip, v *followed, now int64) event {
	s := &t.State
	if s.Day != v.key.Day {
		*s = followState{Day: v.key.Day}
	}
	if now < v.est+grace {
		if v.off != s.Canceled {
			s.Canceled = v.off
			if v.off {
				return evCanceled
			}
			return evRestored
		}
		if v.off {
			return evNone
		}
		ev := evNone
		delay := int64(0)
		if v.delay != nil {
			delay = *v.delay
		}
		if t.Lead > 0 && !s.Reminded && now >= v.est-int64(t.Lead)*60 {
			s.Reminded = true
			ev = evReminder
		}
		if diff := delay - s.Delay; v.delay != nil && (diff >= 180 || diff <= -180) && now >= v.sched-90*60 {
			ev = evDelay
		}
		if v.changed && v.platform != s.Platform {
			s.Platform = v.platform
			ev = evPlatform
		} else if v.planned && s.Platform != "" {
			// Back to the planned platform. Missing data must not look like that.
			if s.Platform != v.platform {
				ev = evPlatform
			}
			s.Platform = ""
		}
		if ev != evNone {
			s.Delay = delay // every message states the current delay
		}
		if ev != evNone {
			return ev
		}
	}
	// Between the stop before and the arrival itself there is usually about two minutes.
	if v.alight != 0 && !v.off && !s.Alighted && now >= v.est && now >= v.alight-120 && now < v.alight+60 {
		s.Alighted = true
		return evAlight
	}
	return evNone
}

// platformAge is how old the platforms of a followed train may get. They matter most
// just before getting on and off.
func platformAge(v *followed, now int64) time.Duration {
	if (now < v.est+grace && v.est-now < 40*60) || (now >= v.est && v.arrived()-now < 20*60) {
		return 25 * time.Second
	}
	return 3 * time.Minute
}

func hhmm(s int64) string { return time.Unix(s, 0).In(zurich).Format("15:04") }

func (t *followTrip) url(v *followed) string {
	if t.Chain != "" {
		return "/#/j/" + t.Chain
	}
	return fmt.Sprintf("/#/t/%s?s=%d", tripRef(v.key), v.stop)
}

// followNote words an event. walk is how many seconds it takes to get to the stop on foot.
func followNote(t *followTrip, v *followed, ev event, now, walk int64) func(string) Note {
	return func(lang string) Note {
		tr := func(en, fr string) string {
			if lang == "fr" {
				return fr
			}
			return en
		}
		n := Note{Title: t.Line + " → " + t.Head, Tag: fmt.Sprint("trip-", t.ID), URL: t.url(v)}
		when := hhmm(v.est)
		if v.delay != nil {
			if m := *v.delay / 60; m != 0 {
				when += fmt.Sprintf(" (%+d min)", m)
			}
		}
		place := t.Name
		if v.platform != "" {
			place += ", " + tr("platform ", map[bool]string{true: "voie ", false: "quai "}[t.Mode == "train"]) + v.platform
		}
		mins := max(0, (v.est-now)/60)
		switch ev {
		case evReminder:
			if walk >= 60 {
				n.Body = fmt.Sprintf(tr("Leave in %d min (%d min on foot). Leaves at %s. %s", "Partir dans %d min (%d min à pied). Départ à %s. %s"), max(0, (v.est-walk-now)/60), walk/60, when, place)
				break
			}
			n.Body = fmt.Sprintf(tr("Leaves in %d min, at %s. %s", "Départ dans %d min, à %s. %s"), mins, when, place)
		case evDelay:
			n.Body = fmt.Sprintf(tr("Now expected at %s. %s", "Départ désormais prévu à %s. %s"), when, place)
		case evPlatform:
			n.Body = fmt.Sprintf(tr("Platform changed: %s. Leaves at %s", "Changement de quai : %s. Départ à %s"), place, when)
		case evCanceled:
			n.Body = fmt.Sprintf(tr("Cancelled: the %s from %s does not run.", "Supprimé : le départ de %s à %s n’a pas lieu."), hhmm(v.sched), t.Name)
		case evRestored:
			n.Body = fmt.Sprintf(tr("Running after all, at %s. %s", "Finalement maintenu, à %s. %s"), when, place)
		case evAlight:
			n.Tag += "-off"
			n.Body = fmt.Sprintf(tr("Get off soon: %s at %s", "Descendez bientôt : %s à %s"), v.alightName, hhmm(v.alight))
		}
		return n
	}
}

// checkTrips runs after every realtime update.
func (a *App) checkTrips(ctx context.Context) {
	f := a.feed.Load()
	if f == nil {
		return
	}
	list, err := a.followTrips(ctx, "")
	if err != nil {
		log.Printf("followed trips: %v", err)
		return
	}
	now := time.Now()
	for _, t := range list {
		if err := a.checkTrip(ctx, f, t, now); err != nil {
			log.Printf("followed trip %d: %v", t.ID, err)
		}
	}
	a.checkChanges(ctx, f, list, now.Unix())
	if err := a.endJourneys(ctx, list); err != nil {
		log.Printf("journeys: %v", err)
	}
}

func (a *App) checkTrip(ctx context.Context, f *Feed, t *followTrip, now time.Time) error {
	today := dayOf(now)
	for _, day := range []int32{today - 1, today, today + 1} {
		o, err := a.occurrenceOn(ctx, f, t, day)
		if err != nil {
			return err
		}
		if o == nil {
			continue
		}
		base, n := dayBase(day), now.Unix()
		once := t.Weekdays == 0
		if base+int64(o.trip.Stops[o.stop].Dep) > n+4*3600 || base+int64(o.trip.Stops[len(o.trip.Stops)-1].Arr)+maxLate < n {
			if once && base+int64(o.trip.Stops[o.stop].Dep) < n {
				return a.forget(ctx, t)
			}
			continue
		}
		v, err := a.current(ctx, f, t, o)
		if err != nil {
			return err
		}
		t.now = v
		if once && n > v.arrived()+keepFinished {
			if err := a.forget(ctx, t); err != nil || t.Chain == "" {
				return err
			}
		}
		if n > v.end+1800 {
			continue
		}
		if t.Mode == "train" {
			a.plat.run(f, o.key, platformAge(v, n), false) // for the next check, in half a minute
		}
		before, _ := json.Marshal(t.State)
		ev := evaluate(t, v, n)
		var texts []Alert
		if n < v.est+grace && !v.off {
			for _, x := range a.alerts.matchTrip(o.key) {
				if !slices.Contains(t.State.Alerts, x.ID) {
					t.State.Alerts = append(t.State.Alerts, x.ID)
					texts = append(texts, x)
				}
			}
		}
		after, _ := json.Marshal(t.State)
		if string(before) != string(after) {
			// Saved first: a repeated notification is worse than a lost one.
			if _, err := a.db.Exec(ctx, `UPDATE follow_trips SET state=$2 WHERE id=$1 AND day=$3 AND jkey=$4`, t.ID, string(after), t.Day, t.JKey); err != nil {
				return err
			}
		}
		if ev != evNone {
			var walk int64
			if ev == evReminder && t.Chain != "" { // only the first ride of a journey has one
				if err := a.db.QueryRow(ctx, `SELECT walk_in FROM journeys WHERE chain=$1`, t.Chain).Scan(&walk); err != nil {
					log.Printf("reminder: %v", err)
				}
			}
			a.push.deliver(t.User, 10*time.Minute, followNote(t, v, ev, n, walk))
		}
		for _, x := range texts {
			a.push.deliver(t.User, time.Hour, func(lang string) Note {
				return Note{Title: t.Line + " → " + t.Head, Body: alertText(x, lang), Tag: "alert-" + x.ID, URL: t.url(v)}
			})
		}
	}
	if t.Weekdays == 0 && today > t.Day+2 {
		return a.forget(ctx, t)
	}
	return nil
}

// forget drops a finished single trip, unless the user changed it in the meantime.
func (a *App) forget(ctx context.Context, t *followTrip) error {
	if t.over = true; t.Chain != "" { // the rides of a journey stay together until its end
		return nil
	}
	_, err := a.db.Exec(ctx, `DELETE FROM follow_trips WHERE id=$1 AND weekdays=0 AND day=$2 AND jkey=$3`, t.ID, t.Day, t.JKey)
	return err
}

func inLang(m map[string]string, lang string) string {
	for _, l := range []string{lang, "en", "de", "fr", "it"} {
		if m[l] != "" {
			return m[l]
		}
	}
	return ""
}

func alertText(x Alert, lang string) string {
	s := strings.TrimSpace(inLang(x.Header, lang) + "\n" + inLang(x.Text, lang))
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400]) + "…"
	}
	return s
}

type followLine struct {
	ID      int64    `json:"id"`
	User    int64    `json:"-"`
	Station string   `json:"station"`
	Name    string   `json:"name"`
	Line    string   `json:"line"`
	Mode    string   `json:"mode"`
	Routes  []string `json:"-"` // without the year
	Look    *Look    `json:"look"`
	Alerts  []Alert  `json:"alerts"`
}

func (a *App) followLines(ctx context.Context, where string, args ...any) ([]*followLine, error) {
	rows, err := a.db.Query(ctx, `SELECT id, user_id, station, name, line, mode, routes FROM follow_lines `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	var out []*followLine
	var l followLine
	_, err = pgx.ForEachRow(rows, []any{&l.ID, &l.User, &l.Station, &l.Name, &l.Line, &l.Mode, &l.Routes}, func() error {
		c := l
		c.Routes = slices.Clone(l.Routes)
		out = append(out, &c)
		return nil
	})
	return out, err
}

func setOf(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, x := range list {
		m[x] = true
	}
	return m
}

// alertKeys recognise a message that was sent before, even under a new id.
func alertKeys(x *Alert) []string {
	h := fnv.New64a()
	fmt.Fprint(h, inLang(x.Header, "de"), "|", inLang(x.Text, "de"))
	return []string{"id:" + x.ID, "text:" + strconv.FormatUint(h.Sum64(), 36)}
}

func quietHour(t time.Time) bool { h := t.In(zurich).Hour(); return h >= 22 || h < 6 }

// checkLines runs after every update of the disruption messages.
func (a *App) checkLines(ctx context.Context) {
	now := time.Now()
	lines, err := a.followLines(ctx, `WHERE NOT ($1 AND (SELECT quiet FROM users u WHERE u.id=user_id))`, quietHour(now))
	if err != nil {
		log.Printf("followed lines: %v", err)
		return
	}
	for _, l := range lines {
		for _, x := range a.alerts.onLine(setOf(l.Routes), now.Unix(), now.Unix()+24*3600) {
			isNew, err := a.markSent(ctx, l.User, &x)
			if err != nil {
				log.Printf("followed lines: %v", err)
				return
			}
			if isNew {
				a.push.deliver(l.User, 2*time.Hour, func(lang string) Note {
					title := "Disruption on line "
					if lang == "fr" {
						title = "Perturbation ligne "
					}
					return Note{Title: title + l.Line, Body: alertText(x, lang), Tag: "alert-" + x.ID, URL: "/#/follow"}
				})
			}
		}
	}
	if _, err := a.db.Exec(ctx, `DELETE FROM sent WHERE at < now() - interval '60 days'`); err != nil {
		log.Printf("followed lines: %v", err)
	}
}

// markSent reports whether a message is new to the user, and remembers it.
func (a *App) markSent(ctx context.Context, user int64, x *Alert) (bool, error) {
	keys := alertKeys(x)
	tag, err := a.db.Exec(ctx, `INSERT INTO sent (user_id, key) SELECT $1, unnest($2::text[]) ON CONFLICT DO NOTHING`, user, keys)
	return tag.RowsAffected() == int64(len(keys)), err
}

// --- API ---

type followedJSON struct {
	*followTrip
	Next   *Departure   `json:"next"` // null when it no longer runs
	Arrive *arrivalJSON `json:"arrive"`
	Stops  []rideStop   `json:"stops,omitempty"` // from the first stop after boarding to the last one of the ride
	Before *option      `json:"before,omitempty"`
	After  *option      `json:"after,omitempty"`
	Ended  bool         `json:"ended,omitempty"`
}

type arrivalJSON struct {
	Name     string `json:"name"`
	Sched    int64  `json:"sched"`
	Est      int64  `json:"est"`
	Delay    *int64 `json:"delay"`
	Platform string `json:"platform,omitempty"`
	Changed  bool   `json:"platformChanged,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
	Terminus bool   `json:"terminus,omitempty"` // no stop was chosen
	Side     string `json:"side,omitempty"`     // where the doors open
}

type rideStop struct {
	Name string `json:"name"`
	Est  int64  `json:"est"`
}

// ride describes what remains interesting once on board.
func (v *followed) ride(f *Feed, trip *Trip) (*arrivalJSON, []rideStop) {
	base := dayBase(v.key.Day)
	stops := []rideStop{}
	var x *arrivalJSON
	for i := int(v.stop) + 1; i <= v.to; i++ {
		s := &f.Stops[trip.Stops[i].Stop]
		sched := base + int64(trip.Stops[i].Arr)
		x = &arrivalJSON{Name: f.Stations[s.Station].Name, Sched: sched, Est: sched, Platform: s.Platform, Terminus: v.alight == 0}
		if d := v.live.arrDelay(int32(i)); d != noDelay {
			n := int64(d)
			x.Delay, x.Est = &n, sched+n
		}
		if v.live != nil {
			if p, ok := v.live.Plat[i]; ok {
				x.Platform, x.Changed = p, true
			}
			x.Skipped = slices.Contains(v.live.Skip, i)
		}
		if v.actual != nil {
			x.Platform, x.Changed, _ = v.actual(i, x.Platform, x.Changed)
		}
		if i == v.to {
			x.Side = v.side
		}
		if !x.Skipped || i == v.to {
			stops = append(stops, rideStop{x.Name, x.Est})
		}
	}
	return x, stops
}

// option is another run that can be taken instead.
type option struct {
	*Departure
	Arrive int64 `json:"arrive"`
}

// goesTo finds where a run calls at a station after a stop, or -1.
func goesTo(f *Feed, stops []StopTime, from int32, station int32) int {
	for i := int(from) + 1; i < len(stops); i++ {
		if f.Stops[stops[i].Stop].Station == station {
			return i
		}
	}
	return -1
}

// options finds the runs just before and just after the followed one that have not
// left yet, or were switched away from, and go to the same place, or are of the same line if no place was chosen.
func (a *App) options(ctx context.Context, f *Feed, t *followTrip, v *followed, now int64) (before, after *option, err error) {
	station, ok := f.stationByID[t.Station]
	if !ok {
		return nil, nil, nil
	}
	flt := filter{Line: t.Line, Head: t.Head, Mode: t.Mode}
	dest := int32(-1)
	routes := map[int32]bool{}
	if t.Alight != "" {
		if dest, ok = f.stationByID[t.Alight]; !ok {
			return nil, nil, nil
		}
		flt = filter{}
		rows, err := a.db.Query(ctx, `SELECT DISTINCT route FROM `+f.Schema+`.lines WHERE station=$1`, dest)
		if err != nil {
			return nil, nil, err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[int32])
		if err != nil {
			return nil, nil, err
		}
		for _, r := range list {
			routes[r] = true
		}
	}
	// check returns the option a departure makes, or nil if it does not serve.
	check := func(d *Departure) (*option, error) {
		trip, _, err := a.runOf(ctx, f, d.key)
		if isNoRows(err) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		if int(d.Stop) >= len(trip.Stops)-1 || dayBase(d.key.Day)+int64(trip.Stops[d.Stop].Dep) != d.Sched {
			return nil, nil // runs known only by their frequency cannot be followed
		}
		i := len(trip.Stops) - 1
		if dest >= 0 {
			i = goesTo(f, trip.Stops, d.Stop, dest)
		}
		if i < 0 || d.live != nil && slices.Contains(d.live.Skip, i) {
			return nil, nil
		}
		at := dayBase(d.key.Day) + int64(trip.Stops[i].Arr)
		if x := d.live.arrDelay(int32(i)); x != noDelay {
			at += int64(x)
		}
		return &option{d, at}, nil
	}
	from := max(now, v.est)
	for _, h := range []int64{3600, 6 * 3600} {
		all, err := a.between(ctx, f, station, now-maxLate, from+h, flt)
		if err != nil {
			return nil, nil, err
		}
		// Those leaving at the same minute are ordered too, so that none is out of reach.
		order := func(est, sched int64, ref string) string { return fmt.Sprintf("%012d %012d %s", est, sched, ref) }
		here := order(v.est, v.sched, tripRef(v.key))
		var earlier, later []*Departure
		for i := range all {
			d := &all[i]
			left := d.Est <= now
			if (left && !slices.Contains(t.State.From, d.Trip)) || d.Est > from+h || d.key == v.key || d.Status == "canceled" || d.Status == "skipped" || (dest >= 0 && d.Status != "added" && !routes[d.route]) ||
				(d.Sched == v.sched && d.Line == t.Line && d.To == t.Head) { // listed twice in the timetable
				continue
			}
			if order(d.Est, d.Sched, d.Trip) < here {
				earlier = append(earlier, d)
			} else if !left {
				later = append(later, d)
			}
		}
		byTime := func(x, y *Departure) int {
			return strings.Compare(order(x.Est, x.Sched, x.Trip), order(y.Est, y.Sched, y.Trip))
		}
		slices.SortFunc(earlier, func(x, y *Departure) int { return byTime(y, x) })
		slices.SortFunc(later, byTime)
		for i := 0; i < len(earlier) && before == nil; i++ {
			if before, err = check(earlier[i]); err != nil {
				return nil, nil, err
			}
			if before != nil && before.Arrive <= now {
				before = nil // that ride is over
			}
		}
		for i := 0; i < len(later) && after == nil; i++ {
			if after, err = check(later[i]); err != nil {
				return nil, nil, err
			}
		}
		if after != nil {
			break
		}
	}
	return before, after, nil
}

// switchFollow replaces the followed run by another one from the same stop.
func (a *App) switchFollow(w http.ResponseWriter, r *http.Request, f *Feed) {
	ctx, user := r.Context(), userOf(r).ID
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		From, Trip string
		Stop       int
	}
	err := json.NewDecoder(r.Body).Decode(&in)
	from, e2 := parseTripRef(in.From)
	in.From = tripRef(from)
	k, e3 := parseTripRef(in.Trip)
	if errors.Join(err, e2, e3) != nil {
		writeError(w, 400, "bad request")
		return
	}
	list, err := a.followTrips(ctx, `WHERE id=$1 AND user_id=$2`, id, user)
	if err != nil {
		serverError(w, r, err)
		return
	}
	trip, _, err := a.runOf(ctx, f, k)
	if len(list) == 0 || isNoRows(err) {
		writeError(w, 404, "trip not found")
		return
	} else if err != nil {
		serverError(w, r, err)
		return
	}
	old := list[0]
	if in.Stop < 0 || in.Stop >= len(trip.Stops)-1 || f.Stations[f.Stops[trip.Stops[in.Stop].Stop].Station].ID != old.Station {
		writeError(w, 400, "bad stop")
		return
	}
	if old.Alight != "" {
		if dest, ok := f.stationByID[old.Alight]; !ok || goesTo(f, trip.Stops, int32(in.Stop), dest) < 0 {
			writeError(w, 400, "bad stop")
			return
		}
	}
	route := &f.Routes[trip.Route]
	t := &followTrip{Station: old.Station, Name: old.Name, Line: route.Line, Mode: route.Mode, Head: trip.Head, Dep: trip.Stops[in.Stop].Dep,
		Lead: old.Lead, Alight: old.Alight, Day: k.Day, JKey: k.JKey}
	if err := a.markSeen(ctx, f, t, &occurrence{k, trip, int32(in.Stop)}); err != nil {
		serverError(w, r, err)
		return
	}
	t.State.From = append(slices.DeleteFunc(old.State.From, func(x string) bool { return x == in.From }), in.From)
	if n := len(t.State.From); n > 20 {
		t.State.From = t.State.From[n-20:]
	}
	state, _ := json.Marshal(t.State)
	err = pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		if old.Weekdays == 0 {
			_, err := tx.Exec(ctx, `UPDATE follow_trips SET line=$2, mode=$3, head=$4, dep=$5, day=$6, jkey=$7, state=$8 WHERE id=$1`,
				id, t.Line, t.Mode, t.Head, t.Dep, t.Day, t.JKey, string(state))
			return err
		}
		// A weekly trip is only replaced this time. A second tap finds it replaced already.
		tag, err := tx.Exec(ctx, `UPDATE follow_trips SET skip=$2 WHERE id=$1 AND skip<>$2`, id, from.Day)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO follow_trips (user_id, station, name, line, mode, head, dep, weekdays, lead, alight, day, jkey, state)
			VALUES ($1,$2,$3,$4,$5,$6,$7,0,$8,$9,$10,$11,$12)`,
			user, t.Station, t.Name, t.Line, t.Mode, t.Head, t.Dep, t.Lead, t.Alight, t.Day, t.JKey, string(state))
		return err
	})
	if err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) getFollows(w http.ResponseWriter, r *http.Request, f *Feed) {
	ctx, user := r.Context(), userOf(r).ID
	trips, err := a.followTrips(ctx, `WHERE user_id=$1`, user)
	if err != nil {
		serverError(w, r, err)
		return
	}
	now := time.Now()
	out := make([]followedJSON, 0, len(trips))
	var soon []*Departure
	going := map[string]bool{} // journeys that are not over
	for _, t := range trips {
		j, gone := followedJSON{followTrip: t}, false
		first, last := dayOf(now)-1, dayOf(now)+8
		if t.Weekdays == 0 {
			first, last = t.Day, t.Day
		}
		for day := first; day <= last && j.Next == nil; day++ {
			o, err := a.occurrenceOn(ctx, f, t, day)
			if err != nil {
				serverError(w, r, err)
				return
			}
			if o == nil {
				continue
			}
			v, err := a.current(ctx, f, t, o)
			if err != nil {
				serverError(w, r, err)
				return
			}
			until := v.arrived()
			if n := now.Unix(); t.Mode == "train" && v.est < n+90*60 && v.est > n-15*60 {
				a.plat.board(f, f.Stops[o.trip.Stops[o.stop].Stop].Station, v.sched, 90*time.Second, false) // for the runs before and after
			}
			if t.Weekdays == 0 && until < now.Unix()-keepFinished {
				if gone = true; t.Chain == "" { // the next check deletes it
					break
				}
			}
			if t.Weekdays != 0 && until < now.Unix()-120 {
				continue
			}
			j.Ended = until < now.Unix()-120
			ref := tripRef(v.key)
			d := &Departure{ID: fmt.Sprint(ref, "-", v.stop), Trip: ref, Stop: v.stop, Line: t.Line, Mode: t.Mode, To: t.Head, Sched: v.sched, Est: v.est,
				Delay: v.delay, Platform: v.platform, Changed: v.changed, Load: v.load, Status: "scheduled", Look: v.look, key: v.key, trip: o.trip.Idx}
			if v.off {
				d.Status = "canceled"
			} else if v.delay != nil {
				d.Status = "live"
			}
			d.Alert = len(a.alerts.matchTrip(v.key)) > 0
			d.live = v.live
			soon = append(soon, d)
			j.Next = d
			j.Arrive, j.Stops = v.ride(f, o.trip)
			ahead := int64(90 * 60)
			if t.Chain != "" { // any ride of a journey can be changed at any time
				ahead = 48 * 3600
			}
			if n := now.Unix(); !j.Ended && v.est < n+ahead && v.est > n-15*60 {
				if j.Before, j.After, err = a.options(ctx, f, t, v, n); err != nil {
					serverError(w, r, err)
					return
				}
			}
		}
		if gone && t.Chain == "" {
			continue
		}
		if !gone {
			going[t.Chain] = true
		}
		out = append(out, j)
	}
	out = slices.DeleteFunc(out, func(j followedJSON) bool { return j.Chain != "" && !going[j.Chain] })
	journeys, err := a.journeys(ctx, user)
	if err != nil {
		serverError(w, r, err)
		return
	}
	if err := a.locate(ctx, f, soon); err != nil {
		serverError(w, r, err)
		return
	}
	lines, err := a.followLines(ctx, `WHERE user_id=$1`, user)
	if err != nil {
		serverError(w, r, err)
		return
	}
	for _, l := range lines {
		l.Look = &Look{}
		for i := range f.Routes {
			if f.Routes[i].Line == l.Line && slices.Contains(l.Routes, baseID(f.Routes[i].ID)) {
				l.Look = f.Routes[i].Look
				break
			}
		}
		l.Alerts = a.alerts.onLine(setOf(l.Routes), now.Unix(), now.Unix()+24*3600)
	}
	if lines == nil {
		lines = []*followLine{}
	}
	var quiet bool
	var phones int
	if err := a.db.QueryRow(ctx, `SELECT quiet, (SELECT count(*) FROM push_subs WHERE user_id=$1) FROM users WHERE id=$1`, user).Scan(&quiet, &phones); err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"now": now.Unix(), "feed": a.info(), "trips": out, "journeys": journeys, "lines": lines, "quiet": quiet, "phones": phones, "pushKey": a.push.public})
}

type followOptions struct {
	Weekdays int32  `json:"weekdays"`
	Lead     int32  `json:"lead"`
	Alight   string `json:"alight"`
}

func (o followOptions) ok() bool {
	return o.Weekdays >= 0 && o.Weekdays < 128 && o.Lead >= 0 && o.Lead <= 60 && len(o.Alight) < 60
}

func (a *App) addFollowTrip(w http.ResponseWriter, r *http.Request, f *Feed) {
	var in struct {
		Trip string
		Stop int
		followOptions
	}
	err := json.NewDecoder(r.Body).Decode(&in)
	k, e2 := parseTripRef(in.Trip)
	if errors.Join(err, e2) != nil || !in.ok() {
		writeError(w, 400, "bad request")
		return
	}
	t, _, err := a.runOf(r.Context(), f, k)
	if isNoRows(err) {
		writeError(w, 404, "trip not found")
		return
	} else if err != nil {
		serverError(w, r, err)
		return
	}
	if in.Stop < 0 || in.Stop >= len(t.Stops)-1 {
		writeError(w, 400, "bad stop")
		return
	}
	s, route := t.Stops[in.Stop], &f.Routes[t.Route]
	st := &f.Stations[f.Stops[s.Stop].Station]
	var id int64
	err = a.db.QueryRow(r.Context(), `INSERT INTO follow_trips (user_id, station, name, line, mode, head, dep, weekdays, lead, alight, day, jkey)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 WHERE (SELECT count(*) FROM follow_trips WHERE user_id=$1) < 40 RETURNING id`,
		userOf(r).ID, st.ID, st.Name, route.Line, route.Mode, t.Head, s.Dep, in.Weekdays, in.Lead, in.Alight, k.Day, k.JKey).Scan(&id)
	if isNoRows(err) {
		writeError(w, 409, "too many")
	} else if err != nil {
		serverError(w, r, err)
	} else {
		writeJSON(w, map[string]int64{"id": id})
	}
}

func (a *App) editFollowTrip(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in followOptions
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !in.ok() {
		writeError(w, 400, "bad request")
		return
	}
	// New options start with a clean slate, except for what was said about delays.
	if _, err := a.db.Exec(r.Context(), `UPDATE follow_trips SET weekdays=$3, lead=$4, alight=$5, state = state - 'reminded' - 'alighted' WHERE id=$1 AND user_id=$2`,
		id, userOf(r).ID, in.Weekdays, in.Lead, in.Alight); err != nil {
		serverError(w, r, err)
		return
	}
	a.occ.mu.Lock()
	a.occ.feed = nil
	a.occ.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) deleteFollow(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if _, err := a.db.Exec(r.Context(), `DELETE FROM `+table+` WHERE id=$1 AND user_id=$2`, id, userOf(r).ID); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func baseID(route string) string { return yearRe.ReplaceAllString(route, "") }

func (a *App) addFollowLine(w http.ResponseWriter, r *http.Request, f *Feed) {
	var in struct{ Station, Line, Mode string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, 400, "bad request")
		return
	}
	s, ok := f.stationByID[in.Station]
	if !ok {
		writeError(w, 404, "stop not found")
		return
	}
	ctx := r.Context()
	// A line has several route ids, one per variant, and the same number exists in
	// other towns. Variants of this line share its operator and at least two stops.
	rows, err := a.db.Query(ctx, `WITH here AS (
			SELECT DISTINCT r.idx, r.agency_id FROM `+f.Schema+`.lines l JOIN `+f.Schema+`.routes r ON r.idx=l.route
			WHERE l.station=$1 AND r.line=$2 AND r.mode=$3),
		stops AS (SELECT DISTINCT station FROM `+f.Schema+`.lines WHERE route IN (SELECT idx FROM here))
		SELECT r.route_id FROM `+f.Schema+`.routes r JOIN `+f.Schema+`.lines l ON l.route=r.idx
		WHERE r.line=$2 AND r.mode=$3 AND r.agency_id IN (SELECT agency_id FROM here) AND l.station IN (SELECT station FROM stops)
		GROUP BY r.idx, r.route_id HAVING count(DISTINCT l.station) >= 2 OR r.idx IN (SELECT idx FROM here)`, s, in.Line, in.Mode)
	if err != nil {
		serverError(w, r, err)
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		serverError(w, r, err)
		return
	}
	if len(ids) == 0 {
		writeError(w, 404, "line not found")
		return
	}
	for i := range ids {
		ids[i] = baseID(ids[i])
	}
	var id int64
	user := userOf(r).ID
	err = a.db.QueryRow(ctx, `INSERT INTO follow_lines (user_id, station, name, line, mode, routes)
		SELECT $1,$2,$3,$4,$5,$6 WHERE (SELECT count(*) FROM follow_lines WHERE user_id=$1) < 40
		ON CONFLICT (user_id, station, line, mode) DO UPDATE SET routes=excluded.routes RETURNING id`,
		user, in.Station, f.Stations[s].Name, in.Line, in.Mode, ids).Scan(&id)
	if isNoRows(err) {
		writeError(w, 409, "too many")
		return
	} else if err != nil {
		serverError(w, r, err)
		return
	}
	// What is already going on is shown in the app; only news is worth a notification.
	now := time.Now().Unix()
	for _, x := range a.alerts.onLine(setOf(ids), now, now+24*3600) {
		if _, err := a.markSent(ctx, user, &x); err != nil {
			serverError(w, r, err)
			return
		}
	}
	writeJSON(w, map[string]int64{"id": id})
}

func (a *App) setPrefs(w http.ResponseWriter, r *http.Request) {
	var in struct{ Quiet bool }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, 400, "bad request")
		return
	}
	if _, err := a.db.Exec(r.Context(), `UPDATE users SET quiet=$2 WHERE id=$1`, userOf(r).ID, in.Quiet); err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
