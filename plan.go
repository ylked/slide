package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Journeys from door to door come from the journey planner (OJP). Their rides are then
// found in the timetable, so that they can be opened and followed like any departure.

var errBusy = errors.New("too many calls to the journey planner")

// answers keeps what was asked a moment ago, and lets simultaneous questions share one call.
type answers struct {
	mu sync.Mutex
	m  map[string]*answer
}

type answer struct {
	at   time.Time
	done chan struct{}
	v    any
	err  error
}

func (x *answers) get(ctx context.Context, key string, ttl time.Duration, ask func(context.Context) (any, error)) (any, error) {
	now := time.Now()
	x.mu.Lock()
	if x.m == nil {
		x.m = map[string]*answer{}
	}
	a := x.m[key]
	if a == nil || now.Sub(a.at) > ttl {
		for k, o := range x.m {
			if now.Sub(o.at) > 10*time.Minute || len(x.m) > 2000 {
				delete(x.m, k)
			}
		}
		a = &answer{at: now, done: make(chan struct{})}
		x.m[key] = a
		go func(a *answer) {
			c, cancel := context.WithTimeout(context.Background(), 14*time.Second)
			defer cancel()
			a.v, a.err = ask(c)
			if a.err != nil { // the next one may try again
				x.mu.Lock()
				if x.m[key] == a {
					delete(x.m, key)
				}
				x.mu.Unlock()
			}
			close(a.done)
		}(a)
	}
	x.mu.Unlock()
	select {
	case <-a.done:
		return a.v, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ask is a call that somebody is waiting for.
func (p *Platforms) ask(ctx context.Context, request string) ([]byte, error) {
	p.mu.Lock()
	ok := p.allow(time.Now(), false)
	p.mu.Unlock()
	if !ok {
		return nil, errBusy
	}
	return p.post(ctx, request)
}

func planError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case r.Context().Err() != nil:
	case errors.Is(err, errBusy):
		writeError(w, http.StatusTooManyRequests, "busy")
	default:
		// The address is not logged: it may tell where somebody lives.
		log.Printf("journey planner: %v", err)
		writeError(w, http.StatusBadGateway, "journey planner unavailable")
	}
}

// --- addresses ---

type placeJSON struct {
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

type ojpGeo struct {
	Lat float64 `xml:"Latitude"`
	Lon float64 `xml:"Longitude"`
}

// getPlaces finds addresses and sights. Stops are found faster in the timetable.
func (a *App) getPlaces(w http.ResponseWriter, r *http.Request) {
	q := strings.Join(strings.Fields(r.URL.Query().Get("q")), " ")
	if a.cfg.OJPKey == "" || len(q) < 3 || len(q) > 100 {
		writeJSON(w, []placeJSON{})
		return
	}
	v, err := a.asked.get(r.Context(), "place|"+strings.ToLower(q), time.Hour, func(ctx context.Context) (any, error) {
		body, err := a.plat.ask(ctx, `<OJPLocationInformationRequest><siri:RequestTimestamp>`+ojpTime(time.Now())+`</siri:RequestTimestamp><InitialInput><Name>`+escape(q)+
			`</Name></InitialInput><Restrictions><Type>address</Type><Type>poi</Type><NumberOfResults>8</NumberOfResults></Restrictions></OJPLocationInformationRequest>`)
		if err != nil {
			return nil, err
		}
		return parsePlaces(body, q)
	})
	if err != nil {
		planError(w, r, err)
		return
	}
	writeJSON(w, v)
}

func parsePlaces(body []byte, q string) ([]placeJSON, error) {
	out := []placeJSON{}
	words := strings.Fields(normalize(q))
	return out, elements(body, func(d *xml.Decoder, e *xml.StartElement) error {
		var x struct {
			Name string `xml:"Name>Text"`
			Geo  ojpGeo `xml:"GeoPosition"`
		}
		if err := d.DecodeElement(&x, e); err != nil {
			return err
		}
		// It always finds something, however far from what was typed.
		n := normalize(x.Name)
		alike := slices.ContainsFunc(words, func(w string) bool { return len(w) > 2 && strings.Contains(n, w) })
		if alike && x.Geo.Lat != 0 && !slices.ContainsFunc(out, func(o placeJSON) bool { return o.Name == x.Name }) {
			out = append(out, placeJSON{x.Name, x.Geo.Lat, x.Geo.Lon})
		}
		return nil
	}, "Place")
}

// --- journeys ---

type planPoint struct {
	Name     string  `json:"name"`
	Station  string  `json:"station,omitempty"`
	Lat      float64 `json:"lat,omitempty"`
	Lon      float64 `json:"lon,omitempty"`
	Sched    int64   `json:"sched,omitempty"`
	Est      int64   `json:"est,omitempty"`
	Delay    *int64  `json:"delay"`
	Platform string  `json:"platform,omitempty"`
	Changed  bool    `json:"platformChanged,omitempty"`
}

type planLeg struct {
	Kind     string    `json:"kind"` // ride, walk, or change within a station
	Secs     int64     `json:"secs"`
	From     planPoint `json:"from"`
	To       planPoint `json:"to"`
	Stay     bool      `json:"stay,omitempty"` // the vehicle goes on under another name
	Line     string    `json:"line,omitempty"`
	Mode     string    `json:"mode,omitempty"`
	Look     *Look     `json:"look,omitempty"`
	Head     string    `json:"head,omitempty"`
	Number   string    `json:"number,omitempty"`
	Between  int       `json:"between"` // stops on the way
	Load     int       `json:"load,omitempty"`
	Side     string    `json:"side,omitempty"` // where the doors open at the end
	Canceled bool      `json:"canceled,omitempty"`
	Trip     string    `json:"trip,omitempty"`
	Stop     int32     `json:"stop"`
}

type planTrip struct {
	ID       string     `json:"id"`
	Dep      int64      `json:"dep"`
	Arr      int64      `json:"arr"`
	Changes  int        `json:"changes"`
	Canceled bool       `json:"canceled,omitempty"`
	Broken   bool       `json:"broken,omitempty"` // a connection does not work out
	Legs     []*planLeg `json:"legs"`
}

type ojpEnd struct {
	Stop string `xml:"StopPointRef"`
	Name string `xml:"Name>Text"`
	Geo  ojpGeo `xml:"GeoPosition"`
}

type ojpLeg struct {
	Duration string
	Timed    *struct {
		Board   ojpCall `xml:"LegBoard"`
		Alight  ojpCall `xml:"LegAlight"`
		Between []struct {
			Order int
		} `xml:"LegIntermediate"`
		Number   string `xml:"Service>TrainNumber"`
		Line     string `xml:"Service>PublishedServiceName>Text"`
		Head     string `xml:"Service>DestinationText>Text"`
		Mode     string `xml:"Service>Mode>PtMode"`
		Canceled bool   `xml:"Service>Cancelled"`
	} `xml:"TimedLeg"`
	Transfer *struct {
		Type  string `xml:"TransferType"`
		Start ojpEnd `xml:"LegStart"`
		End   ojpEnd `xml:"LegEnd"`
	} `xml:"TransferLeg"`
	Continuous *struct {
		Start ojpEnd `xml:"LegStart"`
		End   ojpEnd `xml:"LegEnd"`
	} `xml:"ContinuousLeg"`
}

type ojpTrip struct {
	Start      string `xml:"StartTime"`
	End        string `xml:"EndTime"`
	Transfers  int
	Canceled   bool     `xml:"Cancelled"`
	Infeasible bool     `xml:"Infeasible"`
	Legs       []ojpLeg `xml:"Leg"`
}

var durationRe = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)(?:\.\d+)?S)?)?$`)

func seconds(iso string) int64 {
	m := durationRe.FindStringSubmatch(iso)
	if m == nil {
		return 0
	}
	n := func(i int) int64 { x, _ := strconv.ParseInt(m[i], 10, 64); return x }
	return n(1)*86400 + n(2)*3600 + n(3)*60 + n(4)
}

func unix(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func modeOfOJP(m string) string {
	switch m {
	case "rail", "suburbanRail", "urbanRail", "intercityRail":
		return "train"
	case "metro", "underground":
		return "metro"
	case "tram":
		return "tram"
	case "water", "ferry":
		return "boat"
	case "telecabin", "funicular", "cableway", "lift":
		return "cable"
	}
	return "bus"
}

func parsePlan(body []byte, f *Feed) ([]*planTrip, map[quayKey]quay, error) {
	out := []*planTrip{}
	quays := map[quayKey]quay{}
	end := func(e ojpEnd) planPoint {
		p := planPoint{Name: e.Name, Lat: e.Geo.Lat, Lon: e.Geo.Lon}
		if i, ok := f.stationByID[stationOfStop(f, e.Stop)]; ok {
			s := &f.Stations[i]
			p.Station, p.Name, p.Lat, p.Lon = s.ID, s.Name, s.Lat, s.Lon
		}
		return p
	}
	point := func(c *ojpCall, sched, est string) planPoint {
		p := end(ojpEnd{Stop: c.Stop, Name: c.Name})
		p.Sched = unix(sched)
		p.Est, p.Platform = p.Sched, strings.TrimSpace(c.Planned)
		if x := unix(est); x != 0 {
			d := x - p.Sched
			p.Est, p.Delay = x, &d
		}
		if q := strings.TrimSpace(c.Actual); q != "" {
			p.Changed = p.Platform != "" && !samePlatform(p.Platform, q)
			p.Platform = q
		}
		return p
	}
	err := elements(body, func(d *xml.Decoder, e *xml.StartElement) error {
		var x ojpTrip
		if err := d.DecodeElement(&x, e); err != nil {
			return err
		}
		t := &planTrip{Dep: unix(x.Start), Arr: unix(x.End), Changes: x.Transfers, Canceled: x.Canceled, Broken: x.Infeasible}
		var id []string
		for _, l := range x.Legs {
			y := &planLeg{Secs: seconds(l.Duration)}
			switch {
			case l.Timed != nil:
				r := l.Timed
				y.Kind, y.Line, y.Head, y.Number, y.Mode, y.Between = "ride", r.Line, r.Head, r.Number, modeOfOJP(r.Mode), len(r.Between)
				y.From, y.To = point(&r.Board, r.Board.Dep, r.Board.DepEst), point(&r.Alight, r.Alight.Arr, r.Alight.ArrEst)
				y.Load, y.Side, y.Canceled = r.Board.load(), r.Alight.side(), r.Canceled
				t.Canceled = t.Canceled || r.Canceled
				if y.Mode == "train" {
					r.Board.add(quays, y.From.Station, r.Number)
					r.Alight.add(quays, y.To.Station, r.Number)
				}
				id = append(id, fmt.Sprint(y.Line, y.From.Station, y.From.Sched))
			case l.Transfer != nil:
				y.Kind, y.Stay = "change", l.Transfer.Type == "changeWithinVehicle" || l.Transfer.Type == "stayInVehicle"
				y.From, y.To = end(l.Transfer.Start), end(l.Transfer.End)
				if y.From.Station != y.To.Station {
					y.Kind = "walk"
				}
			case l.Continuous != nil:
				y.Kind, y.From, y.To = "walk", end(l.Continuous.Start), end(l.Continuous.End)
			default:
				continue
			}
			t.Legs = append(t.Legs, y)
		}
		if len(t.Legs) == 0 || t.Dep == 0 {
			return nil
		}
		if t.ID = strings.Join(id, "|"); t.ID == "" {
			t.ID = "walk"
		}
		if !slices.ContainsFunc(out, func(o *planTrip) bool { return o.ID == t.ID }) {
			out = append(out, t)
		}
		return nil
	}, "Trip")
	return out, quays, err
}

// identify finds a ride in the timetable.
func (a *App) identify(ctx context.Context, f *Feed, l *planLeg) error {
	from, ok1 := f.stationByID[l.From.Station]
	to, ok2 := f.stationByID[l.To.Station]
	if !ok1 || !ok2 {
		return nil
	}
	day := dayOf(time.Unix(l.From.Sched, 0))
	days := map[int32]int32{} // seconds of departure to service day
	var deps []int32
	for _, d := range []int32{day, day - 1} {
		s := int32(l.From.Sched - dayBase(d))
		days[s] = d
		deps = append(deps, s)
	}
	rows, err := a.db.Query(ctx, `SELECT d.idx, d.dep, t.jkey, t.route, t.service, t.headsign, t.number, t.st FROM `+f.Schema+`.deps d JOIN `+f.Schema+`.trips t ON t.idx=d.trip
		WHERE d.stop = ANY($1) AND d.dep = ANY($2)`, f.Stations[from].stops, deps)
	if err != nil {
		return err
	}
	var idx, dep, route, service int32
	var jkey int64
	var head, number string
	var st []byte
	best := 0
	_, err = pgx.ForEachRow(rows, []any{&idx, &dep, &jkey, &route, &service, &head, &number, &st}, func() error {
		d := days[dep]
		if !f.active(service, d) {
			return nil
		}
		stops := unpackStops(st)
		i := goesTo(f, stops, idx, to)
		if i < 0 {
			return nil
		}
		if off := dayBase(d) + int64(stops[i].Arr) - l.To.Sched; off < -60 || off > 60 {
			return nil
		}
		r := &f.Routes[route]
		score := 1
		if strings.ReplaceAll(r.Line, " ", "") == strings.ReplaceAll(l.Line, " ", "") {
			score += 2
		}
		if number != "" && number == l.Number {
			score += 4
		}
		if score > best {
			best = score
			l.Trip, l.Stop, l.Look, l.Between = tripRef(tripKey{d, jkey}), idx, r.Look, i-int(idx)-1
			if score > 1 {
				l.Line, l.Mode, l.Head = r.Line, r.Mode, head
			}
		}
		return nil
	})
	if best == 1 { // leaves and arrives at the same time, but is something else
		l.Trip, l.Look = "", nil
	}
	return err
}

// place reads one end of a journey: "s:8503000", or "g:46.94800,7.44700".
func (f *Feed) place(s string) (string, bool) {
	kind, v, _ := strings.Cut(s, ":")
	if kind == "s" {
		i, ok := f.stationByID[v]
		if !ok {
			return "", false
		}
		return `<siri:StopPointRef>` + escape(f.Stations[i].ID) + `</siri:StopPointRef><Name><Text>` + escape(f.Stations[i].Name) + `</Text></Name>`, true
	}
	la, lo, _ := strings.Cut(v, ",")
	lat, e1 := strconv.ParseFloat(la, 64)
	lon, e2 := strconv.ParseFloat(lo, 64)
	if kind != "g" || errors.Join(e1, e2) != nil || !(lat > 45 && lat < 49 && lon > 5 && lon < 11.5) {
		return "", false
	}
	return fmt.Sprintf(`<GeoPosition><siri:Longitude>%.5f</siri:Longitude><siri:Latitude>%.5f</siri:Latitude></GeoPosition><Name><Text>-</Text></Name>`, lon, lat), true
}

func (a *App) getPlan(w http.ResponseWriter, r *http.Request, f *Feed) {
	q := r.URL.Query()
	from, ok1 := f.place(q.Get("from"))
	to, ok2 := f.place(q.Get("to"))
	now := time.Now().Unix()
	at, err := strconv.ParseInt(q.Get("at"), 10, 64)
	if err != nil {
		at = now / 60 * 60
	}
	if !ok1 || !ok2 || from == to || at < now-2*86400 || at > dayBase(f.End+1) {
		writeError(w, 400, "bad request")
		return
	}
	if a.cfg.OJPKey == "" {
		writeError(w, http.StatusNotImplemented, "no journey planner key")
		return
	}
	when, count := `<DepArrTime>`+ojpTime(time.Unix(at, 0))+`</DepArrTime>`, `<NumberOfResults>5</NumberOfResults>`
	start, finish := when, ""
	if q.Get("by") == "arr" {
		start, finish = "", when
	} else if q.Get("dir") == "earlier" {
		count = `<NumberOfResultsBefore>4</NumberOfResultsBefore><NumberOfResultsAfter>0</NumberOfResultsAfter>`
	}
	request := `<Origin><PlaceRef>` + from + `</PlaceRef>` + start + `</Origin><Destination><PlaceRef>` + to + `</PlaceRef>` + finish +
		`</Destination><Params>` + count + `<IncludeIntermediateStops>true</IncludeIntermediateStops><UseRealtimeData>full</UseRealtimeData></Params>`
	v, err := a.asked.get(r.Context(), "plan|"+f.Schema+request, 40*time.Second, func(ctx context.Context) (any, error) {
		body, err := a.plat.ask(ctx, `<OJPTripRequest><siri:RequestTimestamp>`+ojpTime(time.Now())+`</siri:RequestTimestamp>`+request+`</OJPTripRequest>`)
		if err != nil {
			return nil, err
		}
		trips, quays, err := parsePlan(body, f)
		if err != nil {
			return nil, err
		}
		a.plat.store(quays)
		for _, t := range trips {
			for _, l := range t.Legs {
				if l.Kind == "ride" {
					if err := a.identify(ctx, f, l); err != nil {
						return nil, err
					}
				}
			}
		}
		return trips, nil
	})
	if err != nil {
		planError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"now": now, "trips": v, "feed": a.info()})
}

// --- following a whole journey ---

type journeyEnd struct {
	Name string `json:"name"`
	At   string `json:"at"` // as in a search: "s:8503000" or "g:46.94800,7.44700"
}

// journeyJSON is what a followed journey has beyond its rides.
type journeyJSON struct {
	Chain   string     `json:"chain"`
	From    journeyEnd `json:"from"`
	To      journeyEnd `json:"to"`
	WalkIn  int32      `json:"walkIn"` // seconds to the first stop
	WalkOut int32      `json:"walkOut"`
}

type journeyLeg struct {
	Trip   string
	Stop   int32
	Alight string
	Walk   int32 // seconds needed to change to it
	Lead   int32 // minutes of warning, for the first one
}

type journeyInput struct {
	journeyJSON
	Keep []int64 // rides that stay when a journey is changed
	Legs []journeyLeg
}

func (in *journeyInput) ok(f *Feed) bool {
	for _, e := range []journeyEnd{in.From, in.To} {
		if _, ok := f.place(e.At); !ok || e.Name == "" || len(e.Name) > 200 {
			return false
		}
	}
	return len(in.Legs) <= 10 && len(in.Keep) <= 10 && len(in.Legs)+len(in.Keep) > 0 &&
		in.WalkIn >= 0 && in.WalkIn <= 20000 && in.WalkOut >= 0 && in.WalkOut <= 20000
}

var errBadLeg = errors.New("bad ride")

// rideOf checks a ride and prepares it for being followed.
func (a *App) rideOf(ctx context.Context, f *Feed, l journeyLeg) (*followTrip, error) {
	k, err := parseTripRef(l.Trip)
	if err != nil {
		return nil, errBadLeg
	}
	trip, _, err := a.runOf(ctx, f, k)
	if isNoRows(err) {
		return nil, errBadLeg
	} else if err != nil {
		return nil, err
	}
	dest, ok := f.stationByID[l.Alight]
	if l.Stop < 0 || int(l.Stop) >= len(trip.Stops)-1 || !ok || goesTo(f, trip.Stops, l.Stop, dest) < 0 || l.Walk < 0 || l.Walk > 20000 || l.Lead < 0 || l.Lead > 90 {
		return nil, errBadLeg
	}
	s, route := trip.Stops[l.Stop], &f.Routes[trip.Route]
	st := &f.Stations[f.Stops[s.Stop].Station]
	t := &followTrip{Station: st.ID, Name: st.Name, Line: route.Line, Mode: route.Mode, Head: trip.Head, Dep: s.Dep, Alight: l.Alight, Day: k.Day, JKey: k.JKey, Walk: l.Walk, Lead: l.Lead}
	return t, a.markSeen(ctx, f, t, &occurrence{k, trip, l.Stop})
}

// markSeen notes how a run is doing: the user is looking at it, so only what changes from now on is news.
func (a *App) markSeen(ctx context.Context, f *Feed, t *followTrip, o *occurrence) error {
	v, err := a.current(ctx, f, t, o)
	if err != nil {
		return err
	}
	evaluate(t, v, time.Now().Unix())
	for _, x := range a.alerts.matchTrip(o.key) {
		t.State.Alerts = append(t.State.Alerts, x.ID)
	}
	return nil
}

// saveJourney follows a new journey, or replaces the rides of one that are not kept.
func (a *App) saveJourney(w http.ResponseWriter, r *http.Request, f *Feed) {
	ctx, user := r.Context(), userOf(r).ID
	var in journeyInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !in.ok(f) {
		writeError(w, 400, "bad request")
		return
	}
	chain := r.PathValue("chain")
	if chain == "" {
		b := make([]byte, 8)
		rand.Read(b)
		chain, in.Keep = hex.EncodeToString(b), nil
		if len(in.Legs) == 0 {
			writeError(w, 400, "bad request")
			return
		}
	}
	var legs []*followTrip
	for _, l := range in.Legs {
		t, err := a.rideOf(ctx, f, l)
		if errors.Is(err, errBadLeg) {
			writeError(w, 400, "bad ride")
			return
		} else if err != nil {
			serverError(w, r, err)
			return
		}
		legs = append(legs, t)
	}
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		if r.PathValue("chain") != "" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM follow_trips WHERE chain=$1 AND user_id=$2 FOR UPDATE) x`, chain, user).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return pgx.ErrNoRows
			}
			if _, err := tx.Exec(ctx, `DELETE FROM follow_trips WHERE chain=$1 AND user_id=$2 AND NOT id = ANY($3)`, chain, user, append([]int64{}, in.Keep...)); err != nil {
				return err
			}
		}
		var all, kept int
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE chain=$2) FROM follow_trips WHERE user_id=$1`, user, chain).Scan(&all, &kept); err != nil {
			return err
		}
		if all+len(legs) > 40 || kept+len(legs) == 0 {
			return errBusy
		}
		if _, err := tx.Exec(ctx, `INSERT INTO journeys (chain, user_id, from_name, from_at, to_name, to_at, walk_in, walk_out) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (chain) DO UPDATE SET from_name=$3, from_at=$4, to_name=$5, to_at=$6, walk_in=$7, walk_out=$8`,
			chain, user, in.From.Name, in.From.At, in.To.Name, in.To.At, in.WalkIn, in.WalkOut); err != nil {
			return err
		}
		for _, t := range legs {
			state, _ := json.Marshal(t.State)
			if _, err := tx.Exec(ctx, `INSERT INTO follow_trips (user_id, station, name, line, mode, head, dep, weekdays, lead, alight, day, jkey, chain, walk, state)
				VALUES ($1,$2,$3,$4,$5,$6,$7,0,$8,$9,$10,$11,$12,$13,$14)`,
				user, t.Station, t.Name, t.Line, t.Mode, t.Head, t.Dep, t.Lead, t.Alight, t.Day, t.JKey, chain, t.Walk, string(state)); err != nil {
				return err
			}
		}
		return nil
	})
	if isNoRows(err) {
		writeError(w, 404, "journey not found")
	} else if errors.Is(err, errBusy) {
		writeError(w, 409, "too many")
	} else if err != nil {
		serverError(w, r, err)
	} else {
		writeJSON(w, map[string]string{"chain": chain})
	}
}

func (a *App) deleteJourney(w http.ResponseWriter, r *http.Request) {
	if _, err := a.db.Exec(r.Context(), `DELETE FROM follow_trips WHERE chain=$1 AND user_id=$2`, r.PathValue("chain"), userOf(r).ID); err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) journeys(ctx context.Context, user int64) ([]journeyJSON, error) {
	rows, err := a.db.Query(ctx, `SELECT chain, from_name, from_at, to_name, to_at, walk_in, walk_out FROM journeys WHERE user_id=$1`, user)
	if err != nil {
		return nil, err
	}
	out := []journeyJSON{}
	var j journeyJSON
	_, err = pgx.ForEachRow(rows, []any{&j.Chain, &j.From.Name, &j.From.At, &j.To.Name, &j.To.At, &j.WalkIn, &j.WalkOut}, func() error {
		out = append(out, j)
		return nil
	})
	return out, err
}

// endJourneys removes the journeys whose rides are all over, and what is left of deleted ones.
func (a *App) endJourneys(ctx context.Context, list []*followTrip) error {
	going := map[string]bool{}
	for _, t := range list {
		if t.Chain != "" {
			going[t.Chain] = going[t.Chain] || !t.over
		}
	}
	var over []string
	for c, on := range going {
		if !on {
			over = append(over, c)
		}
	}
	if len(over) > 0 {
		if _, err := a.db.Exec(ctx, `DELETE FROM follow_trips WHERE chain = ANY($1)`, over); err != nil {
			return err
		}
	}
	_, err := a.db.Exec(ctx, `DELETE FROM journeys j WHERE NOT EXISTS (SELECT 1 FROM follow_trips t WHERE t.chain=j.chain)`)
	return err
}

// changeState tells how a change of vehicles looks: "" is fine.
func changeState(planned, left, walk int64) string {
	switch {
	case left < min(60, planned):
		return "missed"
	case left < walk && left <= planned-60:
		return "tight"
	}
	return ""
}

// checkChanges warns when a late vehicle puts the next one of a journey at risk.
func (a *App) checkChanges(ctx context.Context, f *Feed, list []*followTrip, now int64) {
	chains := map[string][]*followTrip{}
	for _, t := range list {
		if t.Chain != "" && t.now != nil {
			chains[t.Chain] = append(chains[t.Chain], t)
		}
	}
	for _, legs := range chains {
		slices.SortFunc(legs, func(x, y *followTrip) int { return int(x.now.sched - y.now.sched) })
		for i := 1; i < len(legs); i++ {
			prev, t := legs[i-1].now, legs[i]
			if prev.off || t.now.off || prev.alight == 0 || now >= t.now.est {
				continue
			}
			left := t.now.est - prev.alight
			was, is := t.State.Change, changeState(t.now.sched-prev.alightSched, left, int64(t.Walk))
			if was == is {
				continue
			}
			t.State.Change = is
			state, _ := json.Marshal(t.State)
			if _, err := a.db.Exec(ctx, `UPDATE follow_trips SET state=$2 WHERE id=$1 AND day=$3 AND jkey=$4`, t.ID, string(state), t.Day, t.JKey); err != nil {
				log.Printf("journey: %v", err)
				continue
			}
			if is == "" && was == "tight" || is == "tight" && was == "missed" {
				continue // better, but no reason to disturb
			}
			a.push.deliver(t.User, 10*time.Minute, changeNote(t, is, left))
		}
	}
}

func changeNote(t *followTrip, is string, left int64) func(string) Note {
	return func(lang string) Note {
		text := map[string][2]string{
			"missed": {"You will probably miss the %s at %s. Tap to update your journey.", "Vous manquerez sans doute le %s de %s. Touchez pour adapter votre trajet."},
			"tight":  {"Short change to the %s at %s: %d min.", "Correspondance courte pour le %s de %s : %d min."},
			"":       {"You should catch the %s at %s after all.", "Vous devriez finalement avoir le %s de %s."},
		}[is]
		s := text[0]
		if lang == "fr" {
			s = text[1]
		}
		args := []any{t.Line, hhmm(t.now.est)}
		n := Note{Title: t.Name, Tag: fmt.Sprint("change-", t.ID), URL: "/#/j/" + t.Chain}
		if is == "tight" {
			args = append(args, left/60)
		}
		n.Body = fmt.Sprintf(s, args...)
		return n
	}
}
