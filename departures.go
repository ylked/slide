package main

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Vehicles can be this late and still be found.
const maxLate = 4 * 3600

// A vehicle stays on the board this long after its predicted departure.
const grace = 60

type Departure struct {
	ID       string `json:"id"`
	Trip     string `json:"trip"`
	Stop     int32  `json:"stop"` // position within the trip
	Line     string `json:"line"`
	Mode     string `json:"mode"`
	Number   string `json:"number,omitempty"`
	To       string `json:"to"`
	Platform string `json:"platform,omitempty"`
	Changed  bool   `json:"platformChanged,omitempty"`
	Sched    int64  `json:"sched"`
	Est      int64  `json:"est"`
	Delay    *int64 `json:"delay"`  // null without realtime data
	Status   string `json:"status"` // scheduled, live, canceled, skipped, added
	Headway  int32  `json:"headway,omitempty"`
	Alert    bool   `json:"alert,omitempty"` // this very run has a message
	Load     int    `json:"load,omitempty"`  // how full 2nd class is, 1 to 3

	Look    *Look    `json:"look"`
	Vehicle *Vehicle `json:"vehicle,omitempty"`

	route, trip int32
	key         tripKey
	live        *Live
}

// Vehicle is where a run is thought to be, derived from its predicted times.
type Vehicle struct {
	At      string `json:"at"`      // the last stop it left, or its first stop
	Away    int32  `json:"away"`    // stops until it gets here
	Waiting bool   `json:"waiting"` // it has not started yet
}

// locate adds the position of the vehicles arriving soon.
func (a *App) locate(ctx context.Context, f *Feed, deps []*Departure) error {
	now := time.Now().Unix()
	var ids []int32
	var soon []*Departure
	for _, d := range deps {
		if d.live != nil && d.Status == "live" && d.Stop > 0 && d.trip >= 0 && d.Est >= now-grace && d.Est < now+45*60 {
			ids, soon = append(ids, d.trip), append(soon, d)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := a.db.Query(ctx, `SELECT idx, st FROM `+f.Schema+`.trips WHERE idx = ANY($1)`, ids)
	if err != nil {
		return err
	}
	stops := map[int32][]StopTime{}
	var idx int32
	var st []byte
	if _, err = pgx.ForEachRow(rows, []any{&idx, &st}, func() error {
		stops[idx] = unpackStops(st)
		return nil
	}); err != nil {
		return err
	}
	for _, d := range soon {
		ts := stops[d.trip]
		if int(d.Stop) >= len(ts) {
			continue
		}
		base := dayBase(d.key.Day)
		name := func(i int32) string { return f.Stations[f.Stops[ts[i].Stop].Station].Name }
		d.Vehicle = &Vehicle{At: name(0), Away: d.Stop, Waiting: true}
		for i := d.Stop - 1; i >= 0; i-- {
			if x := d.live.depDelay(i); x != noDelay && base+int64(ts[i].Dep)+int64(x) <= now {
				d.Vehicle = &Vehicle{At: name(i), Away: d.Stop - i}
				break
			}
		}
	}
	return nil
}

type filter struct{ Line, Head, Mode string }

func (x filter) ok(r *Route, head string) bool {
	return (x.Line == "" || x.Line == r.Line) && (x.Head == "" || x.Head == head) && (x.Mode == "" || x.Mode == r.Mode)
}

func tripRef(k tripKey) string { return fmt.Sprintf("%d-%x", k.Day, uint64(k.JKey)) }

func parseTripRef(s string) (k tripKey, err error) {
	d, j, _ := strings.Cut(s, "-")
	day, err := strconv.ParseInt(d, 10, 32)
	if err != nil {
		return k, err
	}
	u, err := strconv.ParseUint(j, 16, 64)
	return tripKey{int32(day), int64(u)}, err
}

func (a *App) fillLive(d *Departure, l *Live, i int32) {
	d.live = l
	d.Est = d.Sched
	d.Status = "scheduled"
	if l == nil {
		return
	}
	if p, ok := l.Plat[int(i)]; ok {
		d.Platform, d.Changed = p, true
	}
	if x := l.depDelay(i); x != noDelay {
		v := int64(x)
		d.Delay, d.Status, d.Est = &v, "live", d.Sched+v
	}
	if l.Canceled {
		d.Status = "canceled"
	} else if slices.Contains(l.Skip, int(i)) {
		d.Status = "skipped"
	}
	if d.Status != "live" {
		d.Est, d.Delay = d.Sched, nil
	}
}

// between returns every departure scheduled in [lo, hi], with realtime data applied.
func (a *App) between(ctx context.Context, f *Feed, station int32, lo, hi int64, flt filter) ([]Departure, error) {
	type cand struct {
		trip, idx, stop, day int32
		sched                int64
	}
	var cands []cand
	stops := f.Stations[station].stops
	firstDay, lastDay := dayOf(time.Unix(lo, 0))-1, dayOf(time.Unix(hi, 0))
	for day := firstDay; day <= lastDay; day++ {
		base := dayBase(day)
		from, to := max(lo-base, 0), min(hi-base, 60*3600)
		if to < 0 || from > to {
			continue
		}
		rows, err := a.db.Query(ctx, `SELECT stop, dep, trip, service, idx FROM `+f.Schema+`.deps WHERE stop = ANY($1) AND dep BETWEEN $2 AND $3`, stops, from, to)
		if err != nil {
			return nil, err
		}
		var c cand
		var dep, svc int32
		if _, err = pgx.ForEachRow(rows, []any{&c.stop, &dep, &c.trip, &svc, &c.idx}, func() error {
			if f.active(svc, day) {
				c.day, c.sched = day, base+int64(dep)
				cands = append(cands, c)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	freqs := f.freqs[station]
	need := map[int32]bool{}
	for _, c := range cands {
		need[c.trip] = true
	}
	for _, q := range freqs {
		need[q.Trip] = true
	}
	ids := make([]int32, 0, len(need))
	for t := range need {
		ids = append(ids, t)
	}
	trips := make(map[int32]Trip, len(ids))
	if len(ids) > 0 {
		rows, err := a.db.Query(ctx, `SELECT idx, jkey, route, headsign, number FROM `+f.Schema+`.trips WHERE idx = ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		var t Trip
		if _, err = pgx.ForEachRow(rows, []any{&t.Idx, &t.JKey, &t.Route, &t.Head, &t.Number}, func() error {
			if flt.ok(&f.Routes[t.Route], t.Head) {
				trips[t.Idx] = t
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}

	now := time.Now().Unix()
	var keys []tripKey
	for _, c := range cands {
		if t, ok := trips[c.trip]; ok && c.sched < now+4*3600 && c.sched > now-int64(a.cfg.History.Seconds())-86400 {
			keys = append(keys, tripKey{c.day, t.JKey})
		}
	}
	live, err := a.rt.lookup(ctx, keys)
	if err != nil {
		return nil, err
	}
	make1 := func(t *Trip, day, idx int32, platform string, sched int64) Departure {
		r := &f.Routes[t.Route]
		k := tripKey{day, t.JKey}
		ref := tripRef(k)
		return Departure{ID: fmt.Sprintf("%s-%d", ref, idx), Trip: ref, Stop: idx, Line: r.Line, Mode: r.Mode, Number: t.Number,
			To: t.Head, Platform: platform, Sched: sched, Look: r.Look, route: t.Route, trip: t.Idx, key: k}
	}
	out := make([]Departure, 0, len(cands))
	for _, c := range cands {
		t, ok := trips[c.trip]
		if !ok {
			continue
		}
		d := make1(&t, c.day, c.idx, f.Stops[c.stop].Platform, c.sched)
		a.fillLive(&d, live[d.key], c.idx)
		a.plat.fix(&d, f.Stations[station].ID)
		out = append(out, d)
	}

	for _, q := range freqs {
		t, ok := trips[q.Trip]
		if !ok {
			continue
		}
		for day := firstDay; day <= lastDay; day++ {
			if !f.active(q.Service, day) {
				continue
			}
			base := dayBase(day)
			start, end, h := base+int64(q.Start), base+int64(q.End), int64(q.Headway)
			s := start
			if lo > s {
				s += (lo - s + h - 1) / h * h
			}
			for ; s < end && s <= hi; s += h {
				d := make1(&t, day, q.Idx, "", s)
				d.ID += "-" + strconv.FormatInt(s, 10)
				d.Status, d.Est = "scheduled", s
				if h < 600 {
					d.Headway = q.Headway
				}
				out = append(out, d)
			}
		}
	}

	a.rt.mu.RLock()
	for _, x := range a.rt.extras {
		for i := 0; i < len(x.Stops)-1; i++ {
			s := x.Stops[i]
			sched := dayBase(x.Key.Day) + int64(s.Dep)
			if f.Stops[s.Stop].Station != station || sched < lo || sched > hi || !flt.ok(&f.Routes[x.Route], x.Head) {
				continue
			}
			d := make1(&x.Trip, x.Key.Day, int32(i), f.Stops[s.Stop].Platform, sched)
			a.fillLive(&d, x.Live, int32(i))
			d.Status = "added"
			out = append(out, d)
		}
	}
	a.rt.mu.RUnlock()

	sort.SliceStable(out, func(i, j int) bool {
		x, y := &out[i], &out[j]
		if x.Est != y.Est {
			return x.Est < y.Est
		}
		if x.Line != y.Line {
			return x.Line < y.Line
		}
		if x.To != y.To {
			return x.To < y.To
		}
		return x.ID < y.ID
	})
	// The timetable lists some runs twice, e.g. once per operator.
	type dup struct {
		sched              int64
		line, to, platform string
	}
	seen := map[dup]int{}
	kept := out[:0]
	for _, d := range out {
		k := dup{d.Sched, d.Line, d.To, d.Platform}
		if i, ok := seen[k]; ok {
			if kept[i].Delay == nil && d.Delay != nil && kept[i].Est == d.Est {
				kept[i] = d
			}
			continue
		}
		seen[k] = len(kept)
		kept = append(kept, d)
	}
	return kept, nil
}

// later lists what had not left yet at a moment, whatever its scheduled time.
func (a *App) later(ctx context.Context, f *Feed, station int32, from int64, flt filter, limit int) ([]Departure, error) {
	var out []Departure
	for i, h := range []int64{2 * 3600, 10 * 3600, 36 * 3600, 8 * 86400} {
		all, err := a.between(ctx, f, station, from-maxLate, from+h, flt)
		if err != nil {
			return nil, err
		}
		out = out[:0]
		perLine := map[string]bool{}
		for _, d := range all {
			if d.Est < from || (d.Est > from+h && i < 3) {
				continue
			}
			if d.Headway > 0 { // show the next one with "every n min"
				k := d.Trip + strconv.Itoa(int(d.Stop))
				if perLine[k] {
					continue
				}
				perLine[k] = true
			}
			out = append(out, d)
		}
		if len(out) >= limit {
			end := limit
			for end < len(out) && out[end].Est == out[limit-1].Est {
				end++
			}
			return out[:end], nil
		}
	}
	return out, nil
}

// earlier lists what had already left at a moment.
func (a *App) earlier(ctx context.Context, f *Feed, station int32, before int64, flt filter, limit int) ([]Departure, error) {
	var out []Departure
	for _, h := range []int64{2 * 3600, 12 * 3600, 48 * 3600} {
		all, err := a.between(ctx, f, station, before-h-maxLate, before+1800, flt)
		if err != nil {
			return nil, err
		}
		out = out[:0]
		for _, d := range all {
			if d.Est < before && d.Est >= before-h && d.Headway == 0 {
				out = append(out, d)
			}
		}
		if len(out) >= limit {
			start := len(out) - limit
			for start > 0 && out[start-1].Est == out[start].Est {
				start--
			}
			return out[start:], nil
		}
	}
	return out, nil
}

type TripStop struct {
	Station  string  `json:"station"`
	Name     string  `json:"name"`
	Platform string  `json:"platform,omitempty"`
	Changed  bool    `json:"platformChanged,omitempty"`
	Arr      int64   `json:"arr"`
	Dep      int64   `json:"dep"`
	ArrDelay *int64  `json:"arrDelay"`
	DepDelay *int64  `json:"depDelay"`
	Skipped  bool    `json:"skipped,omitempty"`
	Load     int     `json:"load,omitempty"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

type TripView struct {
	Line     string     `json:"line"`
	Mode     string     `json:"mode"`
	Look     *Look      `json:"look"`
	Number   string     `json:"number,omitempty"`
	To       string     `json:"to"`
	Operator string     `json:"operator"`
	Canceled bool       `json:"canceled,omitempty"`
	Added    bool       `json:"added,omitempty"`
	Headway  bool       `json:"headway,omitempty"`
	Stops    []TripStop `json:"stops"`
	Services []string   `json:"services,omitempty"`
	Alerts   []Alert    `json:"alerts"`
	Now      int64      `json:"now"`
}

// runOf finds a run in the timetable, or among the extra trips of the realtime feed.
func (a *App) runOf(ctx context.Context, f *Feed, k tripKey) (*Trip, *Extra, error) {
	a.rt.mu.RLock()
	x := a.rt.extras[k]
	a.rt.mu.RUnlock()
	if x != nil {
		return &x.Trip, x, nil
	}
	rows, err := a.db.Query(ctx, `SELECT idx, route, service, headsign, number, st FROM `+f.Schema+`.trips WHERE jkey=$1`, k.JKey)
	if err != nil {
		return nil, nil, err
	}
	var t *Trip
	var c Trip
	var st []byte
	if _, err = pgx.ForEachRow(rows, []any{&c.Idx, &c.Route, &c.Service, &c.Head, &c.Number, &st}, func() error {
		if t == nil || f.active(c.Service, k.Day) {
			n := c
			n.JKey, n.Stops = k.JKey, unpackStops(st)
			t = &n
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	if t == nil {
		return nil, nil, pgx.ErrNoRows
	}
	return t, nil, nil
}

func (a *App) trip(ctx context.Context, f *Feed, k tripKey) (*TripView, error) {
	v := &TripView{Now: time.Now().Unix()}
	t, x, err := a.runOf(ctx, f, k)
	if err != nil {
		return nil, err
	}
	var l *Live
	if x != nil {
		l, v.Added = x.Live, true
	} else {
		m, err := a.rt.lookup(ctx, []tripKey{k})
		if err != nil {
			return nil, err
		}
		l = m[k]
	}
	r := &f.Routes[t.Route]
	v.Line, v.Mode, v.Number, v.To, v.Operator = r.Line, r.Mode, t.Number, t.Head, r.Agency
	v.Look = r.Look
	v.Canceled = l != nil && l.Canceled
	v.Services = a.plat.onBoard(k)
	base := dayBase(k.Day)
	ptr := func(d int16) *int64 {
		if d == noDelay {
			return nil
		}
		x := int64(d)
		return &x
	}
	for i, s := range t.Stops {
		st := &f.Stations[f.Stops[s.Stop].Station]
		ts := TripStop{Station: st.ID, Name: st.Name, Platform: f.Stops[s.Stop].Platform, Arr: base + int64(s.Arr), Dep: base + int64(s.Dep),
			ArrDelay: ptr(l.arrDelay(int32(i))), DepDelay: ptr(l.depDelay(int32(i)))}
		if ts.Lat, ts.Lon = f.Stops[s.Stop].Lat, f.Stops[s.Stop].Lon; ts.Lat == 0 {
			ts.Lat, ts.Lon = st.Lat, st.Lon
		}
		if l != nil {
			ts.Skipped = slices.Contains(l.Skip, i)
			if p, ok := l.Plat[i]; ok {
				ts.Platform, ts.Changed = p, true
			}
		}
		if r.Mode == "train" {
			sched := ts.Dep
			if i == len(t.Stops)-1 {
				sched = ts.Arr
			}
			ts.Platform, ts.Changed, _ = a.plat.actual(st.ID, t.Number, sched, ts.Platform, ts.Changed)
			ts.Load = a.plat.at(st.ID, t.Number, sched).Load
		}
		v.Stops = append(v.Stops, ts)
	}
	v.Alerts = a.alerts.match(max(v.Now, v.Stops[0].Dep), nil, map[string]bool{baseID(r.ID): true})
	v.Alerts = append(a.alerts.matchTrip(k), v.Alerts...)
	return v, nil
}
