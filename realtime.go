package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const noDelay = math.MinInt16

// tripKey identifies one run of a journey. JKey is derived from the journey's
// content, so recorded delays survive the twice-weekly change of trip ids.
type tripKey struct {
	Day  int32
	JKey int64
}

// Live is what is known about one run. Values are never modified once shared.
type Live struct {
	Canceled bool           `json:"c,omitempty"`
	Arr      []int16        `json:"a,omitempty"` // seconds of delay per stop
	Dep      []int16        `json:"d,omitempty"`
	Skip     []int          `json:"s,omitempty"`
	Plat     map[int]string `json:"p,omitempty"` // changed platforms
	end      int64          // when it can leave memory
	dirty    bool
}

func (l *Live) depDelay(i int32) int16 {
	if l == nil || int(i) >= len(l.Dep) {
		return noDelay
	}
	return l.Dep[i]
}
func (l *Live) arrDelay(i int32) int16 {
	if l == nil || int(i) >= len(l.Arr) {
		return noDelay
	}
	return l.Arr[i]
}

// Trip is a timetable trip. Extra trips only exist in the realtime feed.
type Trip struct {
	Idx, Route, Service int32
	JKey                int64
	Head, Number        string
	Stops               []StopTime
}

type Extra struct {
	Trip
	Key  tripKey
	Live *Live
}

type rtStatus struct {
	Header    int64 // timestamp of the feed itself
	Version   string
	Matched   int
	Unmatched int
	Err       string
}

type Realtime struct {
	app    *App
	mu     sync.RWMutex
	live   map[tripKey]*Live
	extras map[tripKey]*Extra
	status rtStatus

	// only used by the polling goroutine
	feed  *Feed
	trips map[string]*Trip
}

func newRealtime(a *App) *Realtime {
	return &Realtime{app: a, live: map[tripKey]*Live{}, extras: map[tripKey]*Extra{}}
}

var httpClient = &http.Client{Timeout: 25 * time.Second}

func fetchFeed(ctx context.Context, url, key string) (*gtfs.FeedMessage, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "departure-board/1.0")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 200<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d: %.200s", res.StatusCode, body)
	}
	m := &gtfs.FeedMessage{}
	return m, proto.UnmarshalOptions{AllowPartial: true}.Unmarshal(body, m)
}

// feedVersion reads FeedHeader.feed_version (field 4). The bindings are pinned to
// v1.0.0, which predates it: newer ones reject the Swiss feeds, because these use
// field 7 of TripDescriptor for their own journey id and not for modified_trip.
func feedVersion(m *gtfs.FeedMessage) string {
	for b := m.GetHeader().ProtoReflect().GetUnknown(); len(b) > 0; {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == 4 && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(b)
			return string(v)
		}
		if n = protowire.ConsumeFieldValue(num, typ, b); n < 0 {
			break
		}
		b = b[n:]
	}
	return ""
}

func (rt *Realtime) run(ctx context.Context) {
	// The API allows two calls per sliding minute and refreshes every 30 s.
	tick := time.NewTicker(31 * time.Second)
	defer tick.Stop()
	lastSave := time.Now()
	for {
		t0 := time.Now()
		if err := rt.poll(ctx); err != nil {
			log.Printf("realtime: %v", err)
			rt.mu.Lock()
			rt.status.Err = err.Error()
			rt.mu.Unlock()
		} else if d := time.Since(t0); d > 10*time.Second {
			log.Printf("realtime: slow update, %s", d.Round(time.Millisecond))
		}
		rt.app.checkTrips(ctx)
		if time.Since(lastSave) > 2*time.Minute {
			rt.save(ctx)
			lastSave = time.Now()
		}
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			rt.save(c)
			cancel()
			return
		case <-tick.C:
		}
	}
}

func (rt *Realtime) poll(ctx context.Context) error {
	msg, err := fetchFeed(ctx, rt.app.cfg.RTURL, rt.app.cfg.RTKey)
	if err != nil {
		return err
	}
	version := feedVersion(msg)
	rt.app.chooseFeed(ctx, version)
	f := rt.app.feed.Load()
	if f == nil {
		return nil
	}
	if f != rt.feed {
		rt.feed, rt.trips = f, map[string]*Trip{}
	}
	return rt.apply(ctx, msg, time.Now())
}

func (rt *Realtime) apply(ctx context.Context, msg *gtfs.FeedMessage, now time.Time) error {
	f := rt.feed
	var missing []string
	for _, e := range msg.Entity {
		if id := e.GetTripUpdate().GetTrip().GetTripId(); id != "" {
			if _, ok := rt.trips[id]; !ok {
				missing = append(missing, id)
			}
		}
	}
	if len(rt.trips) > 150000 {
		rt.trips = map[string]*Trip{}
		return rt.apply(ctx, msg, now)
	}
	if err := rt.loadTrips(ctx, missing); err != nil {
		return err
	}

	type item struct {
		key  tripKey
		trip *Trip
		tu   *gtfs.TripUpdate
	}
	var items []item
	var extras []*Extra
	refs := map[tripKey]runRef{}
	name := func(k tripKey, t *Trip, d *gtfs.TripDescriptor) {
		date, err := parseDay(d.GetStartDate())
		if j := journeyRef(d); err == nil && j != "" && f.Routes[t.Route].Mode == "train" {
			refs[k] = runRef{j, time.Unix(int64(date)*86400, 0).UTC().Format("2006-01-02"), t.Number}
		}
	}
	unmatched := 0
	exact := f.Version == feedVersion(msg)
	for _, e := range msg.Entity {
		tu := e.GetTripUpdate()
		if tu == nil || e.GetIsDeleted() {
			continue
		}
		if t := rt.trips[tu.GetTrip().GetTripId()]; t != nil {
			if day, ok := serviceDay(f, t, tu.GetTrip(), now, exact); ok {
				items = append(items, item{tripKey{day, t.JKey}, t, tu})
				name(tripKey{day, t.JKey}, t, tu.GetTrip())
				continue
			}
		}
		if x := makeExtra(f, tu); x != nil {
			extras = append(extras, x)
		} else {
			unmatched++
		}
	}

	// Fetch what was recorded before a restart, so passed stops keep their delay.
	keys := make([]tripKey, len(items))
	for i := range items {
		keys[i] = items[i].key
	}
	old, err := rt.lookup(ctx, keys)
	if err != nil {
		return err
	}
	fresh := make(map[tripKey]*Live, len(items))
	for _, it := range items {
		prev := old[it.key]
		if l := buildLive(f, it.trip, it.key.Day, it.tu, prev, now.Unix()); l != nil {
			fresh[it.key] = l
		}
	}

	rt.app.plat.setRefs(refs)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for k, l := range fresh {
		rt.live[k] = l
	}
	for k, l := range rt.live {
		if !l.dirty && l.end < now.Add(-3*time.Hour).Unix() {
			delete(rt.live, k)
		}
	}
	for _, x := range extras {
		rt.extras[x.Key] = x
	}
	for k, x := range rt.extras {
		if x.Live.end < now.Add(-rt.app.cfg.History).Unix() {
			delete(rt.extras, k)
		}
	}
	rt.status = rtStatus{Header: int64(msg.GetHeader().GetTimestamp()), Version: feedVersion(msg),
		Matched: len(items), Unmatched: unmatched}
	if unmatched > len(items)/5+20 {
		log.Printf("realtime: %d trips matched but %d not (feed version %q, timetable %q)", len(items), unmatched, rt.status.Version, f.Version)
	}
	return nil
}

func (rt *Realtime) loadTrips(ctx context.Context, ids []string) error {
	trips, err := rt.app.tripsByID(ctx, rt.feed, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		rt.trips[id] = trips[id] // nil remembers that an id is unknown
	}
	return nil
}

func (a *App) tripsByID(ctx context.Context, f *Feed, ids []string) (map[string]*Trip, error) {
	out := make(map[string]*Trip, len(ids))
	for chunk := range slices.Chunk(ids, 5000) {
		rows, err := a.db.Query(ctx, `SELECT trip_id, idx, jkey, route, service, headsign, number, st FROM `+f.Schema+`.trips WHERE trip_id = ANY($1)`, chunk)
		if err != nil {
			return nil, err
		}
		var id string
		var t Trip
		var st []byte
		if _, err = pgx.ForEachRow(rows, []any{&id, &t.Idx, &t.JKey, &t.Route, &t.Service, &t.Head, &t.Number, &st}, func() error {
			c := t
			c.Stops = unpackStops(st)
			out[id] = &c
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// serviceDay finds which run an update is about. The feed gives calendar dates, while
// the timetable counts a 00:47 departure as 24:47 of the previous day.
func serviceDay(f *Feed, t *Trip, d *gtfs.TripDescriptor, now time.Time, exact bool) (int32, bool) {
	first, last := t.Stops[0].Dep, t.Stops[len(t.Stops)-1].Arr
	shift := int32(0)
	if s, err := parseClock(d.GetStartTime()); err == nil {
		diff := first - s
		switch {
		case diff > -60 && diff < 60:
		case diff > 86400-60 && diff < 86400+60:
			shift = -1
		default:
			return 0, false // same id, different journey
		}
	} else if !exact {
		return 0, false // ids of another timetable version cannot be trusted alone
	}
	if day, err := parseDay(d.GetStartDate()); err == nil {
		day += shift
		if f.active(t.Service, day) {
			return day, true
		}
		if shift == 0 && first >= 86400 && f.active(t.Service, day-1) {
			return day - 1, true
		}
		return 0, false
	}
	best, found, dist := int32(0), false, int64(math.MaxInt64)
	for day := dayOf(now) - 1; day <= dayOf(now)+1; day++ {
		if !f.active(t.Service, day) {
			continue
		}
		b := dayBase(day)
		if x := max(b+int64(first)-now.Unix(), now.Unix()-b-int64(last), 0); x < dist {
			best, found, dist = day, true, x
		}
	}
	return best, found
}

func eventDelay(e *gtfs.TripUpdate_StopTimeEvent, sched int64) (int16, bool) {
	if e == nil || (e.Delay == nil && e.GetTime() == 0) {
		return noDelay, false
	}
	d := int64(e.GetDelay())
	if e.Delay == nil {
		d = e.GetTime() - sched
	}
	return int16(max(-32000, min(32000, d))), true
}

func buildLive(f *Feed, t *Trip, day int32, tu *gtfs.TripUpdate, old *Live, now int64) *Live {
	n := len(t.Stops)
	base := dayBase(day)
	l := &Live{dirty: true, end: base + int64(t.Stops[n-1].Arr)}
	switch tu.GetTrip().GetScheduleRelationship() {
	case gtfs.TripDescriptor_CANCELED:
		l.Canceled = true
		if old != nil {
			l.Arr, l.Dep, l.Skip, l.Plat = old.Arr, old.Dep, old.Skip, old.Plat
			l.dirty = !old.Canceled || old.dirty
		}
		return l
	}
	if len(tu.StopTimeUpdate) == 0 {
		return nil // documented as a trigger without realtime data
	}

	at := make([]*gtfs.TripUpdate_StopTimeUpdate, n)
	pos := 0
	for _, u := range tu.StopTimeUpdate {
		stop, known := f.stopByID[u.GetStopId()]
		same := func(i int) bool { return !known || f.Stops[t.Stops[i].Stop].Station == f.Stops[stop].Station }
		hit := -1
		if u.StopSequence != nil {
			for i := range t.Stops {
				if t.Stops[i].Seq == int32(u.GetStopSequence()) && same(i) {
					hit = i
				}
			}
		}
		for i := pos; hit < 0 && known && i < n; i++ {
			if same(i) {
				hit = i
			}
		}
		if hit < 0 {
			continue
		}
		at[hit] = u
		pos = hit + 1
		if known && stop != t.Stops[hit].Stop {
			if p := f.Stops[stop].Platform; p != "" && p != f.Stops[t.Stops[hit].Stop].Platform {
				if l.Plat == nil {
					l.Plat = map[int]string{}
				}
				l.Plat[hit] = p
			}
		}
	}

	l.Arr, l.Dep = make([]int16, n), make([]int16, n)
	cur := int16(noDelay) // a delay applies to all later stops until the next update
	any := false
	for i, s := range t.Stops {
		a, d := cur, cur
		explicit := false
		if u := at[i]; u != nil {
			switch u.GetScheduleRelationship() {
			case gtfs.TripUpdate_StopTimeUpdate_SKIPPED:
				l.Skip = append(l.Skip, i)
				any = true
			case gtfs.TripUpdate_StopTimeUpdate_NO_DATA:
				a, d = noDelay, noDelay
			default:
				ua, okA := eventDelay(u.Arrival, base+int64(s.Arr))
				ud, okD := eventDelay(u.Departure, base+int64(s.Dep))
				explicit = okA || okD
				if okA {
					a, d = ua, ua
				}
				if okD {
					d = ud
					if !okA && cur == noDelay {
						a = ud
					}
				}
			}
			cur = d
		}
		// The feed normally keeps reporting passed stops, with corrections. If it stops
		// doing so, a passed stop keeps its last delay instead of inheriting a newer one.
		if od := old.depDelay(int32(i)); !explicit && od != noDelay && len(old.Dep) == n {
			passed := base + int64(s.Dep) + int64(od)
			if passed < now-30 && (d == noDelay || base+int64(s.Dep)+int64(d) <= now) {
				a, d = old.Arr[i], od
			}
		}
		l.Arr[i], l.Dep[i] = a, d
		any = any || d != noDelay || a != noDelay
	}
	if !any {
		return nil
	}
	if a := l.Arr[n-1]; a != noDelay {
		l.end += int64(a)
	}
	if old != nil && !old.dirty && !old.Canceled && slices.Equal(old.Arr, l.Arr) && slices.Equal(old.Dep, l.Dep) &&
		slices.Equal(old.Skip, l.Skip) && maps.Equal(old.Plat, l.Plat) {
		l.dirty = false
	}
	return l
}

// makeExtra turns an additional run into a trip of its own.
func makeExtra(f *Feed, tu *gtfs.TripUpdate) *Extra {
	switch tu.GetTrip().GetScheduleRelationship() {
	case gtfs.TripDescriptor_ADDED, gtfs.TripDescriptor_UNSCHEDULED, gtfs.TripDescriptor_REPLACEMENT, gtfs.TripDescriptor_DUPLICATED:
	default:
		return nil
	}
	route, ok := f.routeByID[tu.GetTrip().GetRouteId()]
	if !ok {
		return nil
	}
	x := &Extra{Trip: Trip{Idx: -1, Route: route}, Live: &Live{}}
	var base int64
	for i, u := range tu.StopTimeUpdate {
		stop, ok := f.stopByID[u.GetStopId()]
		a, d := u.GetArrival(), u.GetDeparture()
		if a.GetTime() == 0 {
			a = d
		}
		if d.GetTime() == 0 {
			d = a
		}
		if !ok || a.GetTime() == 0 {
			continue
		}
		if len(x.Stops) == 0 {
			x.Key.Day = dayOf(time.Unix(d.GetTime(), 0))
			base = dayBase(x.Key.Day)
		}
		// GTFS-RT times include the delay
		x.Stops = append(x.Stops, StopTime{int32(i), stop, int32(a.GetTime() - int64(a.GetDelay()) - base), int32(d.GetTime() - int64(d.GetDelay()) - base)})
		x.Live.Arr = append(x.Live.Arr, int16(a.GetDelay()))
		x.Live.Dep = append(x.Live.Dep, int16(d.GetDelay()))
		x.Live.end = a.GetTime()
	}
	if len(x.Stops) < 2 {
		return nil
	}
	x.Head = f.Stations[f.Stops[x.Stops[len(x.Stops)-1].Stop].Station].Name
	h := fnv.New64a()
	fmt.Fprint(h, "extra|", tu.GetTrip().GetTripId())
	x.JKey = int64(h.Sum64())
	x.Key.JKey = x.JKey
	return x
}

// lookup returns the recorded data of the given runs, from memory or the database.
func (rt *Realtime) lookup(ctx context.Context, keys []tripKey) (map[tripKey]*Live, error) {
	out := make(map[tripKey]*Live, len(keys))
	byDay := map[int32][]int64{}
	rt.mu.RLock()
	for _, k := range keys {
		if l, ok := rt.live[k]; ok {
			out[k] = l
		} else {
			byDay[k.Day] = append(byDay[k.Day], k.JKey)
		}
	}
	rt.mu.RUnlock()
	for day, js := range byDay {
		rows, err := rt.app.db.Query(ctx, `SELECT jkey, data FROM live WHERE day=$1 AND jkey = ANY($2)`, day, js)
		if err != nil {
			return nil, err
		}
		var j int64
		var data []byte
		if _, err = pgx.ForEachRow(rows, []any{&j, &data}, func() error {
			l := &Live{}
			out[tripKey{day, j}] = l
			return json.Unmarshal(data, l)
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (rt *Realtime) save(ctx context.Context) {
	var days []int32
	var js []int64
	var data []string
	var saved []tripKey
	var vals []*Live
	rt.mu.RLock()
	for k, l := range rt.live {
		if l.dirty {
			b, _ := json.Marshal(l)
			days, js, data = append(days, k.Day), append(js, k.JKey), append(data, string(b))
			saved, vals = append(saved, k), append(vals, l)
		}
	}
	rt.mu.RUnlock()
	for i := 0; i < len(days); i += 2000 {
		e := min(i+2000, len(days))
		if _, err := rt.app.db.Exec(ctx, `INSERT INTO live (day, jkey, data)
			SELECT d, j, x::json FROM unnest($1::int[], $2::bigint[], $3::text[]) AS u(d, j, x)
			ON CONFLICT (day, jkey) DO UPDATE SET data = excluded.data`, days[i:e], js[i:e], data[i:e]); err != nil {
			log.Printf("saving delays: %v", err)
			return
		}
		rt.mu.Lock()
		for n := i; n < e; n++ {
			if rt.live[saved[n]] == vals[n] {
				c := *vals[n]
				c.dirty = false
				rt.live[saved[n]] = &c
			}
		}
		rt.mu.Unlock()
	}
	oldest := dayOf(time.Now().Add(-rt.app.cfg.History)) - 1
	if _, err := rt.app.db.Exec(ctx, `DELETE FROM live WHERE day < $1`, oldest); err != nil {
		log.Printf("cleaning history: %v", err)
	}
}
