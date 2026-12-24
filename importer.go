package main

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math"
	"math/bits"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// eachRow streams a CSV file from the zip. get(name) reads the named column of the current row.
func eachRow(z *zip.Reader, name string, cols []string, fn func(v []string) error) error {
	fh, err := z.Open(name)
	if err != nil {
		return err
	}
	defer fh.Close()
	br := bufio.NewReaderSize(fh, 1<<20)
	if b, _ := br.Peek(3); string(b) == "\ufeff" {
		br.Discard(3)
	}
	r := csv.NewReader(br)
	r.ReuseRecord = true
	head, err := r.Read()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	at := make([]int, len(cols))
	for i, c := range cols {
		at[i] = -1
		for j, h := range head {
			if h == c {
				at[i] = j
			}
		}
		if at[i] < 0 {
			return fmt.Errorf("%s: missing column %s", name, c)
		}
	}
	v := make([]string, len(cols))
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for i, j := range at {
			v[i] = rec[j]
		}
		if err := fn(v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

func parseClock(s string) (int32, error) {
	p := strings.Split(s, ":")
	if len(p) != 3 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	x, e3 := strconv.Atoi(p[2])
	return int32(h*3600 + m*60 + x), errors.Join(e1, e2, e3)
}

// pgCopy writes PostgreSQL's binary COPY format, far cheaper than boxing 20M rows.
type pgCopy struct {
	pw   *io.PipeWriter
	w    *bufio.Writer
	buf  []byte
	done chan error
}

func startCopy(ctx context.Context, tx pgx.Tx, target string) *pgCopy {
	pr, pw := io.Pipe()
	c := &pgCopy{pw: pw, w: bufio.NewWriterSize(pw, 1<<18), done: make(chan error, 1)}
	go func() {
		_, err := tx.Conn().PgConn().CopyFrom(ctx, pr, "COPY "+target+" FROM STDIN BINARY")
		pr.CloseWithError(errors.Join(err, io.ErrClosedPipe))
		c.done <- err
	}()
	c.w.WriteString("PGCOPY\n\xff\r\n\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	return c
}
func (c *pgCopy) row(n int) { c.buf = binary.BigEndian.AppendUint16(c.buf[:0], uint16(n)) }
func (c *pgCopy) i32(v int32) {
	c.buf = binary.BigEndian.AppendUint32(c.buf, 4)
	c.buf = binary.BigEndian.AppendUint32(c.buf, uint32(v))
}
func (c *pgCopy) i64(v int64) {
	c.buf = binary.BigEndian.AppendUint32(c.buf, 8)
	c.buf = binary.BigEndian.AppendUint64(c.buf, uint64(v))
}
func (c *pgCopy) f64(v float64) { c.i64(int64(math.Float64bits(v))) }
func (c *pgCopy) str(v string) {
	c.buf = binary.BigEndian.AppendUint32(c.buf, uint32(len(v)))
	c.buf = append(c.buf, v...)
}
func (c *pgCopy) end() error { _, err := c.w.Write(c.buf); return err }
func (c *pgCopy) close() error {
	c.w.Write([]byte{0xff, 0xff})
	c.w.Flush()
	c.pw.Close()
	return <-c.done
}
func (c *pgCopy) abort(err error) { c.pw.CloseWithError(err); <-c.done }

// importFeed loads a GTFS zip into its own schema, so the running feed is never touched.
func importFeed(ctx context.Context, db *pgxpool.Pool, path, key string) (err error) {
	t0 := time.Now()
	defer debug.FreeOSMemory()
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	z := &zr.Reader
	schema := pgx.Identifier{key}.Sanitize()

	var version string
	var start, end int32
	if err = eachRow(z, "feed_info.txt", []string{"feed_version", "feed_start_date", "feed_end_date"}, func(v []string) (e error) {
		version = strings.Clone(v[0])
		var e2 error
		start, e = parseDay(v[1])
		end, e2 = parseDay(v[2])
		return errors.Join(e, e2)
	}); err != nil {
		return err
	}
	if version == "" || end <= start {
		return errors.New("feed_info.txt has no usable version or dates")
	}

	agencies := map[string]string{}
	if err = eachRow(z, "agency.txt", []string{"agency_id", "agency_name"}, func(v []string) error {
		agencies[strings.Clone(v[0])] = strings.Clone(v[1])
		return nil
	}); err != nil {
		return err
	}
	var routes []Route
	routeIdx := map[string]int32{}
	if err = eachRow(z, "routes.txt", []string{"route_id", "route_short_name", "route_desc", "agency_id", "route_type"}, func(v []string) error {
		t, e := strconv.Atoi(v[4])
		id := strings.Clone(v[0])
		routeIdx[id] = int32(len(routes))
		routes = append(routes, Route{ID: id, Line: strings.Clone(v[1]), Desc: strings.Clone(v[2]), AgencyID: strings.Clone(v[3]), Agency: agencies[v[3]], Mode: modeOf(t)})
		return e
	}); err != nil {
		return err
	}

	// Stations are identified by their DiDok number, which stays stable between releases.
	var stations []Station
	stationIdx := map[string]int32{}
	var stops []Stop
	var stopIDs []string
	stopIdx := map[string]int32{}
	if err = eachRow(z, "stops.txt", []string{"stop_id", "stop_name", "stop_lat", "stop_lon", "parent_station", "platform_code", "didok", "location_type"}, func(v []string) error {
		id := v[6]
		if id == "" {
			if id = v[4]; id == "" {
				id = v[0]
			}
		}
		si, ok := stationIdx[id]
		if !ok || v[7] == "1" {
			lat, e1 := strconv.ParseFloat(v[2], 64)
			lon, e2 := strconv.ParseFloat(v[3], 64)
			if e := errors.Join(e1, e2); e != nil {
				return e
			}
			s := Station{ID: strings.Clone(id), Name: strings.Clone(v[1]), Lat: lat, Lon: lon}
			if ok {
				stations[si] = s
			} else {
				si = int32(len(stations))
				stationIdx[s.ID] = si
				stations = append(stations, s)
			}
		}
		sid := strings.Clone(v[0])
		stopIdx[sid] = int32(len(stops))
		stopIDs = append(stopIDs, sid)
		lat, _ := strconv.ParseFloat(v[2], 64)
		lon, _ := strconv.ParseFloat(v[3], 64)
		stops = append(stops, Stop{si, strings.Clone(v[5]), lat, lon})
		return nil
	}); err != nil {
		return err
	}

	n := int(end-start)/8 + 1
	var services [][]byte
	svcIdx := map[string]int32{}
	service := func(id string) []byte {
		i, ok := svcIdx[id]
		if !ok {
			i = int32(len(services))
			svcIdx[strings.Clone(id)] = i
			services = append(services, make([]byte, n))
		}
		return services[i]
	}
	days := []string{"service_id", "sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "start_date", "end_date"}
	if err = eachRow(z, "calendar.txt", days, func(v []string) error {
		b := service(v[0])
		a, e1 := parseDay(v[8])
		o, e2 := parseDay(v[9])
		for d := max(a, start); d <= min(o, end); d++ {
			if v[1+(d+4)%7] == "1" { // 1970-01-01 was a Thursday
				b[(d-start)>>3] |= 1 << ((d - start) & 7)
			}
		}
		return errors.Join(e1, e2)
	}); err != nil {
		return err
	}
	if err = eachRow(z, "calendar_dates.txt", []string{"service_id", "date", "exception_type"}, func(v []string) error {
		d, e := parseDay(v[1])
		if e != nil || d < start || d > end {
			return e
		}
		b := service(v[0])
		if v[2] == "1" {
			b[(d-start)>>3] |= 1 << ((d - start) & 7)
		} else {
			b[(d-start)>>3] &^= 1 << ((d - start) & 7)
		}
		return nil
	}); err != nil {
		return err
	}
	popcount := make([]int64, len(services))
	for i, b := range services {
		for _, x := range b {
			popcount[i] += int64(bits.OnesCount8(x))
		}
	}

	type tripMeta struct {
		id, number       string
		sj               string
		head, route, svc int32
		freq             bool
	}
	var trips []tripMeta
	var heads []string
	headIdx := map[string]int32{}
	tripIdx := map[string]int32{}
	if err = eachRow(z, "trips.txt", []string{"trip_id", "route_id", "service_id", "trip_headsign", "trip_short_name", "original_trip_id"}, func(v []string) error {
		r, ok1 := routeIdx[v[1]]
		s, ok2 := svcIdx[v[2]]
		if !ok1 || !ok2 {
			return nil
		}
		h, ok := headIdx[v[3]]
		if !ok {
			h = int32(len(heads))
			hs := strings.Clone(v[3])
			heads = append(heads, hs)
			headIdx[hs] = h
		}
		id := strings.Clone(v[0])
		tripIdx[id] = int32(len(trips))
		trips = append(trips, tripMeta{id: id, number: strings.Clone(v[4]), sj: strings.Clone(v[5]), head: h, route: r, svc: s})
		return nil
	}); err != nil {
		return err
	}
	type freq struct{ trip, a, b, h int32 }
	var freqs []freq
	if err = eachRow(z, "frequencies.txt", []string{"trip_id", "start_time", "end_time", "headway_secs"}, func(v []string) error {
		t, ok := tripIdx[v[0]]
		if !ok {
			return nil
		}
		a, e1 := parseClock(v[1])
		b, e2 := parseClock(v[2])
		h, e3 := strconv.Atoi(v[3])
		if h > 0 {
			trips[t].freq = true
			freqs = append(freqs, freq{t, a, b, int32(h)})
		}
		return errors.Join(e1, e2, e3)
	}); err != nil && !strings.Contains(err.Error(), "does not exist") {
		return err
	}
	log.Printf("import %s: %d stations, %d trips read in %s", key, len(stations), len(trips), time.Since(t0).Round(time.Second))

	// Creating and filling tables in one transaction lets Postgres skip most WAL.
	if _, err = db.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE; CREATE SCHEMA `+schema); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			db.Exec(context.WithoutCancel(ctx), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		}
	}()
	txT, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer txT.Rollback(context.WithoutCancel(ctx))
	txD, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer txD.Rollback(context.WithoutCancel(ctx))
	if _, err = txT.Exec(ctx, `CREATE TABLE `+schema+`.trips (idx int, trip_id text, jkey bigint, route int, service int, headsign text, number text, st bytea)`); err != nil {
		return err
	}
	if _, err = txD.Exec(ctx, `CREATE TABLE `+schema+`.raw (stop int, dep int, trip int, service int, idx int)`); err != nil {
		return err
	}
	ct := startCopy(ctx, txT, schema+".trips")
	cd := startCopy(ctx, txD, schema+".raw")

	type lineKey struct{ station, route, head int32 }
	lines := map[lineKey]int64{}
	modes := make([]map[string]bool, len(stations))
	seen := make([]bool, len(trips))
	var st []StopTime
	var pickup []bool
	cur := int32(-1)
	curID := ""
	flush := func() error {
		if cur < 0 || len(st) < 2 {
			return nil
		}
		t := &trips[cur]
		if seen[cur] {
			return fmt.Errorf("stop times of trip %s are not contiguous", t.id)
		}
		seen[cur] = true
		if !sort.SliceIsSorted(st, func(a, b int) bool { return st[a].Seq < st[b].Seq }) {
			return fmt.Errorf("stop times of trip %s are not ordered", t.id)
		}
		first, last := st[0], st[len(st)-1]
		h := fnv.New64a()
		fmt.Fprint(h, t.sj, "|", routes[t.route].Line, "|", heads[t.head], "|", stations[stops[first.Stop].Station].ID, "|", first.Dep,
			"|", stations[stops[last.Stop].Station].ID, "|", last.Arr, "|", len(st))
		ct.row(8)
		ct.i32(cur)
		ct.str(t.id)
		ct.i64(int64(h.Sum64()))
		ct.i32(t.route)
		ct.i32(t.svc)
		ct.str(heads[t.head])
		ct.str(t.number)
		ct.str(string(packStops(st)))
		if e := ct.end(); e != nil {
			return e
		}
		for i, s := range st[:len(st)-1] {
			if !pickup[i] {
				continue
			}
			sta := stops[s.Stop].Station
			stations[sta].Weight += popcount[t.svc]
			lines[lineKey{sta, t.route, t.head}] += popcount[t.svc]
			if t.freq {
				continue // served from freqs
			}
			cd.row(5)
			cd.i32(s.Stop)
			cd.i32(s.Dep)
			cd.i32(cur)
			cd.i32(t.svc)
			cd.i32(int32(i))
			if e := cd.end(); e != nil {
				return e
			}
		}
		return nil
	}
	err = eachRow(z, "stop_times.txt", []string{"trip_id", "arrival_time", "departure_time", "stop_id", "stop_sequence", "pickup_type"}, func(v []string) error {
		if v[0] != curID {
			if e := flush(); e != nil {
				return e
			}
			curID = strings.Clone(v[0])
			st, pickup = st[:0], pickup[:0]
			cur = -1
			if i, ok := tripIdx[curID]; ok {
				cur = i
			}
		}
		if cur < 0 {
			return nil
		}
		s, ok := stopIdx[v[3]]
		if !ok {
			return fmt.Errorf("unknown stop %s", v[3])
		}
		if v[1] == "" {
			v[1] = v[2]
		}
		if v[2] == "" {
			v[2] = v[1]
		}
		a, e1 := parseClock(v[1])
		d, e2 := parseClock(v[2])
		q, e3 := strconv.Atoi(v[4])
		st = append(st, StopTime{int32(q), s, a, d})
		pickup = append(pickup, v[5] != "1")
		return errors.Join(e1, e2, e3)
	})
	if err == nil {
		err = flush()
	}
	if err != nil {
		ct.abort(err)
		cd.abort(err)
		return err
	}
	if err = errors.Join(ct.close(), cd.close()); err != nil {
		return err
	}
	for k := range lines {
		if modes[k.station] == nil {
			modes[k.station] = map[string]bool{}
		}
		modes[k.station][routes[k.route].Mode] = true
	}
	log.Printf("import %s: stop times copied after %s, indexing", key, time.Since(t0).Round(time.Second))

	if _, err = txT.Exec(ctx, `SET LOCAL maintenance_work_mem='256MB';
		CREATE UNIQUE INDEX ON `+schema+`.trips (idx);
		CREATE INDEX ON `+schema+`.trips (trip_id);
		CREATE INDEX ON `+schema+`.trips (jkey)`); err != nil {
		return err
	}
	if err = txT.Commit(ctx); err != nil {
		return err
	}
	// Sorted by stop and time, one station's departures sit next to each other on disk.
	if _, err = txD.Exec(ctx, `SET LOCAL work_mem='256MB'; SET LOCAL maintenance_work_mem='256MB';
		CREATE TABLE `+schema+`.deps AS SELECT stop, dep, trip, service, idx FROM `+schema+`.raw ORDER BY stop, dep;
		DROP TABLE `+schema+`.raw;
		CREATE INDEX ON `+schema+`.deps (stop, dep)`); err != nil {
		return err
	}

	copyTable := func(name, def string, n int, row func(c *pgCopy, i int)) {
		if err != nil {
			return
		}
		if _, err = txD.Exec(ctx, `CREATE TABLE `+schema+`.`+name+` (`+def+`)`); err != nil {
			return
		}
		c := startCopy(ctx, txD, schema+"."+name)
		for i := 0; i < n; i++ {
			row(c, i)
			if c.end() != nil {
				break // close reports the cause
			}
		}
		err = c.close()
	}
	copyTable("stations", "idx int, id text, name text, lat float8, lon float8, weight bigint, mode_list text", len(stations), func(c *pgCopy, i int) {
		s := &stations[i]
		var m []string
		for _, x := range []string{"train", "metro", "tram", "bus", "boat", "cable"} {
			if modes[i][x] {
				m = append(m, x)
			}
		}
		c.row(7)
		c.i32(int32(i))
		c.str(s.ID)
		c.str(s.Name)
		c.f64(s.Lat)
		c.f64(s.Lon)
		c.i64(s.Weight)
		c.str(strings.Join(m, ","))
	})
	copyTable("stops", "idx int, station int, platform text, stop_id text, lat float8, lon float8", len(stops), func(c *pgCopy, i int) {
		c.row(6)
		c.i32(int32(i))
		c.i32(stops[i].Station)
		c.str(stops[i].Platform)
		c.str(stopIDs[i])
		c.f64(stops[i].Lat)
		c.f64(stops[i].Lon)
	})
	copyTable("routes", "idx int, route_id text, line text, descr text, agency_id text, agency text, mode text", len(routes), func(c *pgCopy, i int) {
		r := &routes[i]
		c.row(7)
		c.i32(int32(i))
		for _, x := range []string{r.ID, r.Line, r.Desc, r.AgencyID, r.Agency, r.Mode} {
			c.str(x)
		}
	})
	copyTable("services", "idx int, days bytea", len(services), func(c *pgCopy, i int) {
		c.row(2)
		c.i32(int32(i))
		c.str(string(services[i]))
	})
	copyTable("freqs", "trip int, start_s int, end_s int, headway int", len(freqs), func(c *pgCopy, i int) {
		q := freqs[i]
		c.row(4)
		c.i32(q.trip)
		c.i32(q.a)
		c.i32(q.b)
		c.i32(q.h)
	})
	keys := make([]lineKey, 0, len(lines))
	for k := range lines {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return keys[a].station < keys[b].station })
	copyTable("lines", "station int, route int, headsign text, n bigint", len(keys), func(c *pgCopy, i int) {
		k := keys[i]
		c.row(4)
		c.i32(k.station)
		c.i32(k.route)
		c.str(heads[k.head])
		c.i64(lines[k])
	})
	if err != nil {
		return err
	}
	if _, err = txD.Exec(ctx, `ALTER TABLE `+schema+`.stations ADD modes text[] GENERATED ALWAYS AS (string_to_array(mode_list, ',')) STORED;
		CREATE INDEX ON `+schema+`.lines (station)`); err != nil {
		return err
	}
	if _, err = txD.Exec(ctx, `INSERT INTO feeds (key, version, start_day, end_day) VALUES ($1,$2,$3,$4)
		ON CONFLICT (key) DO UPDATE SET version=$2, start_day=$3, end_day=$4, imported_at=now()`, key, version, start, end); err != nil {
		return err
	}
	if err = txD.Commit(ctx); err != nil {
		return err
	}
	if _, e := db.Exec(ctx, `ANALYZE `+schema+`.trips; ANALYZE `+schema+`.deps; ANALYZE `+schema+`.lines`); e != nil {
		log.Printf("analyze: %v", e)
	}
	log.Printf("import %s: done in %s", key, time.Since(t0).Round(time.Second))
	return nil
}
