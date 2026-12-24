package main

import (
	"context"
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/unicode/norm"
)

var zurich = func() *time.Location {
	l, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		panic(err)
	}
	return l
}()

// Service days are numbered in days since 1970-01-01.
func dayOf(t time.Time) int32 {
	y, m, d := t.In(zurich).Date()
	return int32(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// dayBase is GTFS time zero: local noon minus 12 hours, which stays right across DST changes.
func dayBase(day int32) int64 {
	y, m, d := time.Unix(int64(day)*86400, 0).UTC().Date()
	return time.Date(y, m, d, 12, 0, 0, 0, zurich).Unix() - 12*3600
}

func parseDay(s string) (int32, error) {
	t, err := time.Parse("20060102", s)
	return int32(t.Unix() / 86400), err
}

type Station struct {
	ID, Name string
	Lat, Lon float64
	Weight   int64 // departures over the whole timetable
	Modes    []string
	norm     string
	stops    []int32
	lines    []int32 // the busiest lines, as routes
}

type Stop struct {
	Station  int32
	Platform string
	Lat, Lon float64 // zero if not known
}

type Route struct {
	ID, Line, Desc, AgencyID, Agency, Mode string
	Look                                   *Look
}

// FreqDep is a headway-based departure ("every 5 minutes").
type FreqDep struct {
	Trip, Service, Idx  int32
	Start, End, Headway int32
}

type Feed struct {
	Key, Version string
	Schema       string // quoted identifier
	Start, End   int32
	Stations     []Station
	Stops        []Stop
	Routes       []Route
	services     [][]byte
	stopByID     map[string]int32
	stationByID  map[string]int32
	routeByID    map[string]int32
	freqs        map[int32][]FreqDep // by station
}

func (f *Feed) active(service, day int32) bool {
	d := day - f.Start
	b := f.services[service]
	return d >= 0 && int(d>>3) < len(b) && b[d>>3]&(1<<(d&7)) != 0
}

func modeOf(t int) string {
	switch {
	case t >= 100 && t < 200 || t == 2:
		return "train"
	case t >= 200 && t < 300 || t >= 700 && t < 900 || t == 3:
		return "bus"
	case t >= 400 && t < 700 || t == 1:
		return "metro"
	case t >= 900 && t < 1000 || t == 0:
		return "tram"
	case t >= 1000 && t < 1300 || t == 4:
		return "boat"
	case t >= 1300 && t < 1500 || t == 5 || t == 6 || t == 7:
		return "cable"
	}
	return "bus"
}

// StopTime times are seconds after the service day's base.
type StopTime struct {
	Seq, Stop, Arr, Dep int32
}

func packStops(st []StopTime) []byte {
	b := make([]byte, 0, len(st)*8)
	var seq, t int32
	for _, s := range st {
		b = binary.AppendVarint(b, int64(s.Seq-seq))
		b = binary.AppendVarint(b, int64(s.Stop))
		b = binary.AppendVarint(b, int64(s.Arr-t))
		b = binary.AppendVarint(b, int64(s.Dep-s.Arr))
		seq, t = s.Seq, s.Dep
	}
	return b
}

func unpackStops(b []byte) []StopTime {
	var out []StopTime
	var seq, t int32
	next := func() int32 {
		v, n := binary.Varint(b)
		if n <= 0 {
			b = nil
			return 0
		}
		b = b[n:]
		return int32(v)
	}
	for len(b) > 0 {
		s := StopTime{}
		seq += next()
		s.Seq, s.Stop = seq, next()
		s.Arr = t + next()
		s.Dep = s.Arr + next()
		t = s.Dep
		out = append(out, s)
	}
	return out
}

// normalize lowercases, strips accents and turns punctuation into single spaces.
func normalize(s string) string {
	var b strings.Builder
	space := true
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			space = false
		case !space:
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func loadFeed(ctx context.Context, db *pgxpool.Pool, key string) (*Feed, error) {
	f := &Feed{Key: key, Schema: pgx.Identifier{key}.Sanitize(),
		stopByID: map[string]int32{}, stationByID: map[string]int32{}, routeByID: map[string]int32{}, freqs: map[int32][]FreqDep{}}
	err := db.QueryRow(ctx, `SELECT version, start_day, end_day FROM feeds WHERE key=$1`, key).Scan(&f.Version, &f.Start, &f.End)
	if err != nil {
		return nil, err
	}
	each := func(sql string, scan func(pgx.Rows) error) {
		if err != nil {
			return
		}
		var rows pgx.Rows
		if rows, err = db.Query(ctx, sql); err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			if err = scan(rows); err != nil {
				return
			}
		}
		err = rows.Err()
	}
	each(`SELECT id, name, lat, lon, weight, modes FROM `+f.Schema+`.stations ORDER BY idx`, func(r pgx.Rows) error {
		var s Station
		e := r.Scan(&s.ID, &s.Name, &s.Lat, &s.Lon, &s.Weight, &s.Modes)
		s.norm = " " + normalize(s.Name)
		f.stationByID[s.ID] = int32(len(f.Stations))
		f.Stations = append(f.Stations, s)
		return e
	})
	if err == nil { // timetables loaded before there were maps
		_, err = db.Exec(ctx, `ALTER TABLE `+f.Schema+`.stops ADD COLUMN IF NOT EXISTS lat float8, ADD COLUMN IF NOT EXISTS lon float8`)
	}
	each(`SELECT station, platform, stop_id, coalesce(lat, 0), coalesce(lon, 0) FROM `+f.Schema+`.stops ORDER BY idx`, func(r pgx.Rows) error {
		var s Stop
		var id string
		e := r.Scan(&s.Station, &s.Platform, &id, &s.Lat, &s.Lon)
		i := int32(len(f.Stops))
		f.stopByID[id] = i
		f.Stops = append(f.Stops, s)
		f.Stations[s.Station].stops = append(f.Stations[s.Station].stops, i)
		return e
	})
	each(`SELECT route_id, line, descr, agency_id, agency, mode FROM `+f.Schema+`.routes ORDER BY idx`, func(r pgx.Rows) error {
		var x Route
		e := r.Scan(&x.ID, &x.Line, &x.Desc, &x.AgencyID, &x.Agency, &x.Mode)
		x.Look = lookOf(&x)
		f.routeByID[x.ID] = int32(len(f.Routes))
		f.Routes = append(f.Routes, x)
		return e
	})
	each(`SELECT days FROM `+f.Schema+`.services ORDER BY idx`, func(r pgx.Rows) error {
		var b []byte
		e := r.Scan(&b)
		f.services = append(f.services, b)
		return e
	})
	each(`SELECT q.trip, t.service, q.start_s, q.end_s, q.headway, t.st FROM `+f.Schema+`.freqs q JOIN `+f.Schema+`.trips t ON t.idx=q.trip`, func(r pgx.Rows) error {
		var q FreqDep
		var st []byte
		e := r.Scan(&q.Trip, &q.Service, &q.Start, &q.End, &q.Headway, &st)
		stops := unpackStops(st)
		for i := 0; i < len(stops)-1; i++ {
			d := q
			off := stops[i].Dep - stops[0].Dep
			d.Idx, d.Start, d.End = int32(i), q.Start+off, q.End+off
			s := f.Stops[stops[i].Stop].Station
			f.freqs[s] = append(f.freqs[s], d)
		}
		return e
	})
	each(`SELECT station, route FROM `+f.Schema+`.lines GROUP BY 1, 2 ORDER BY station, sum(n) DESC`, func(r pgx.Rows) error {
		var s, route int32
		if e := r.Scan(&s, &route); e != nil {
			return e
		}
		st, x := &f.Stations[s], &f.Routes[route]
		for _, o := range st.lines {
			if f.Routes[o].Line == x.Line && f.Routes[o].Mode == x.Mode {
				return nil
			}
		}
		if len(st.lines) < 8 {
			st.lines = append(st.lines, route)
		}
		return nil
	})
	return f, err
}

func distance(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	x := (lon2 - lon1) * rad * math.Cos((lat1+lat2)/2*rad)
	y := (lat2 - lat1) * rad
	return math.Hypot(x, y) * 6371000
}

type stationHit struct {
	idx   int32
	score float64
	dist  float64
}

func (f *Feed) nearby(lat, lon float64, limit int) []stationHit {
	var hits []stationHit
	for i := range f.Stations {
		s := &f.Stations[i]
		if s.Weight == 0 || math.Abs(s.Lat-lat) > 0.1 {
			continue
		}
		if d := distance(lat, lon, s.Lat, s.Lon); d < 5000 {
			hits = append(hits, stationHit{int32(i), 0, d})
		}
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].dist < hits[b].dist })
	return hits[:min(limit, len(hits))]
}

// search matches every query word against the start of a word in the name.
func (f *Feed) search(q string, lat, lon *float64, limit int) []stationHit {
	q = normalize(q)
	words := strings.Fields(q)
	if len(words) == 0 {
		return nil
	}
	var hits []stationHit
next:
	for i := range f.Stations {
		s := &f.Stations[i]
		if s.Weight == 0 {
			continue
		}
		for _, w := range words {
			if !strings.Contains(s.norm, " "+w) {
				continue next
			}
		}
		h := stationHit{int32(i), math.Log2(float64(s.Weight)), -1}
		switch {
		case s.norm[1:] == q:
			h.score += 14
		case strings.HasPrefix(s.norm[1:], q+" "):
			h.score += 5
		case strings.HasPrefix(s.norm[1:], q):
			h.score += 3
		}
		if lat != nil && lon != nil {
			h.dist = distance(*lat, *lon, s.Lat, s.Lon)
			h.score += 6 / (1 + h.dist/8000)
		}
		hits = append(hits, h)
	}
	sort.Slice(hits, func(a, b int) bool { return hits[a].score > hits[b].score })
	return hits[:min(limit, len(hits))]
}
