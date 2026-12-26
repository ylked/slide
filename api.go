package main

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed web
var webFS embed.FS

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	writeError(w, http.StatusInternalServerError, "internal error")
}

type stationJSON struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Modes []string   `json:"modes"`
	Dist  *int       `json:"dist,omitempty"`
	Lines []lineJSON `json:"lines"`
	Lat   float64    `json:"lat"`
	Lon   float64    `json:"lon"`
}

func hitsJSON(f *Feed, hits []stationHit) []stationJSON {
	out := make([]stationJSON, 0, len(hits))
	for _, h := range hits {
		s := &f.Stations[h.idx]
		j := stationJSON{ID: s.ID, Name: s.Name, Modes: s.Modes, Lines: []lineJSON{}, Lat: s.Lat, Lon: s.Lon}
		for _, i := range s.lines {
			r := &f.Routes[i]
			j.Lines = append(j.Lines, lineJSON{Line: r.Line, Mode: r.Mode, Look: r.Look})
		}
		if h.dist >= 0 {
			d := int(h.dist)
			j.Dist = &d
		}
		out = append(out, j)
	}
	return out
}

func coords(r *http.Request) (lat, lon *float64) {
	a, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	b, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil || !(a > -90 && a < 90 && b > -180 && b < 180) {
		return nil, nil
	}
	return &a, &b
}

type feedHandler func(w http.ResponseWriter, r *http.Request, f *Feed)

func (a *App) withFeed(h feedHandler) http.HandlerFunc {
	return a.auth.require(func(w http.ResponseWriter, r *http.Request) {
		f := a.feed.Load()
		if f == nil {
			writeError(w, http.StatusServiceUnavailable, "timetable loading")
			return
		}
		h(w, r, f)
	})
}

func (a *App) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		// Only the container's own check looks at the database. Others get its last result.
		if host, _, _ := net.SplitHostPort(r.RemoteAddr); net.ParseIP(host).IsLoopback() {
			a.dbDown.Store(a.db.Ping(r.Context()) != nil)
		}
		if a.dbDown.Load() {
			http.Error(w, "database unavailable", 503)
			return
		}
		io.WriteString(w, "ok\n")
	})
	m.HandleFunc("GET /health", a.health)
	m.HandleFunc("GET /auth/login", a.auth.login)
	m.HandleFunc("GET /auth/callback", a.auth.callback)
	m.HandleFunc("POST /auth/logout", a.auth.logout)
	m.HandleFunc("GET /api/me", a.auth.require(func(w http.ResponseWriter, r *http.Request) {
		u := userOf(r)
		writeJSON(w, map[string]any{"name": u.Name, "email": u.Email, "feed": a.info()})
	}))
	m.HandleFunc("GET /api/demo", a.getDemo)
	m.HandleFunc("GET /api/demo/{id}", a.getDemo)
	m.HandleFunc("GET /api/shared/{token}", a.getShared)
	m.HandleFunc("POST /api/shares", a.withFeed(a.addShare))
	m.HandleFunc("GET /api/stations", a.withFeed(func(w http.ResponseWriter, r *http.Request, f *Feed) {
		lat, lon := coords(r)
		q := r.URL.Query().Get("q")
		if len(q) > 100 {
			q = q[:100]
		}
		writeJSON(w, hitsJSON(f, f.search(q, lat, lon, 30)))
	}))
	m.HandleFunc("GET /api/nearby", a.withFeed(func(w http.ResponseWriter, r *http.Request, f *Feed) {
		lat, lon := coords(r)
		if lat == nil {
			writeError(w, 400, "lat and lon required")
			return
		}
		writeJSON(w, hitsJSON(f, f.nearby(*lat, *lon, 12)))
	}))
	m.HandleFunc("GET /api/stations/{id}", a.withFeed(a.getStation))
	m.HandleFunc("GET /api/stations/{id}/departures", a.withFeed(a.getDepartures))
	m.HandleFunc("GET /api/trips/{ref}", a.withFeed(func(w http.ResponseWriter, r *http.Request, f *Feed) {
		k, err := parseTripRef(r.PathValue("ref"))
		if err != nil {
			writeError(w, 400, "bad trip")
			return
		}
		patient(r.Context(), a.plat.run(f, k, time.Minute, false))
		v, err := a.trip(r.Context(), f, k)
		if isNoRows(err) {
			writeError(w, 404, "trip not found")
		} else if err != nil {
			serverError(w, r, err)
		} else {
			writeJSON(w, v)
		}
	}))
	m.HandleFunc("GET /api/map/{path...}", a.auth.require(func(w http.ResponseWriter, r *http.Request) {
		a.tiles.serve(w, r, a.cfg.PublicURL+"/api/map/")
	}))
	m.HandleFunc("GET /api/walk", a.withFeed(a.getWalk))
	m.HandleFunc("GET /api/stations/{id}/platforms", a.withFeed(a.getPlatforms))
	m.HandleFunc("GET /api/places", a.auth.require(a.getPlaces))
	m.HandleFunc("GET /api/plan", a.withFeed(a.getPlan))
	m.HandleFunc("POST /api/journeys", a.withFeed(a.saveJourney))
	m.HandleFunc("PUT /api/journeys/{chain}", a.withFeed(a.saveJourney))
	m.HandleFunc("DELETE /api/journeys/{chain}", a.auth.require(a.deleteJourney))
	m.HandleFunc("GET /api/favorites", a.auth.require(a.getFavorites))
	m.HandleFunc("POST /api/favorites", a.withFeed(a.addFavorite))
	m.HandleFunc("PUT /api/favorites/order", a.auth.require(a.orderFavorites))
	m.HandleFunc("DELETE /api/favorites/{id}", a.auth.require(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if _, err := a.db.Exec(r.Context(), `DELETE FROM favorites WHERE id=$1 AND user_id=$2`, id, userOf(r).ID); err != nil {
			serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	m.HandleFunc("POST /api/places", a.withFeed(a.addPlace))
	m.HandleFunc("PUT /api/places/{id}", a.auth.require(a.renamePlace))
	m.HandleFunc("DELETE /api/places/{id}", a.auth.require(a.deletePlace))
	m.HandleFunc("GET /api/follows", a.withFeed(a.getFollows))
	m.HandleFunc("POST /api/follows/trips", a.withFeed(a.addFollowTrip))
	m.HandleFunc("PUT /api/follows/trips/{id}", a.auth.require(a.editFollowTrip))
	m.HandleFunc("POST /api/follows/trips/{id}/switch", a.withFeed(a.switchFollow))
	m.HandleFunc("DELETE /api/follows/trips/{id}", a.auth.require(a.deleteFollow("follow_trips")))
	m.HandleFunc("POST /api/follows/lines", a.withFeed(a.addFollowLine))
	m.HandleFunc("DELETE /api/follows/lines/{id}", a.auth.require(a.deleteFollow("follow_lines")))
	m.HandleFunc("PUT /api/prefs", a.auth.require(a.setPrefs))
	m.HandleFunc("POST /api/push", a.auth.require(a.push.subscribe))
	m.HandleFunc("DELETE /api/push", a.auth.require(a.push.unsubscribe))
	m.HandleFunc("POST /api/push/test", a.auth.require(a.push.test))
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeError(w, 404, "not found") })
	m.Handle("/", static())
	return a.guard(m)
}

// guard sets security headers and refuses writes coming from other sites.
func (a *App) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("Permissions-Policy", "geolocation=(self)")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("Origin") != a.cfg.PublicURL {
				writeError(w, http.StatusForbidden, "cross-origin request")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) station(w http.ResponseWriter, r *http.Request, f *Feed) (int32, bool) {
	i, ok := f.stationByID[r.PathValue("id")]
	if !ok {
		writeError(w, 404, "stop not found")
	}
	return i, ok
}

type lineJSON struct {
	Line  string   `json:"line"`
	Mode  string   `json:"mode"`
	Look  *Look    `json:"look"`
	Heads []string `json:"heads,omitempty"`
	n     int64
}

func (a *App) getStation(w http.ResponseWriter, r *http.Request, f *Feed) {
	i, ok := a.station(w, r, f)
	if !ok {
		return
	}
	v, err := a.stationInfo(r.Context(), f, i)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, v)
}

func (a *App) stationInfo(ctx context.Context, f *Feed, i int32) (map[string]any, error) {
	rows, err := a.db.Query(ctx, `SELECT route, headsign, sum(n)::bigint FROM `+f.Schema+`.lines WHERE station=$1 GROUP BY 1,2 ORDER BY 3 DESC`, i)
	if err != nil {
		return nil, err
	}
	by := map[[2]string]*lineJSON{}
	var route int32
	var head string
	var n int64
	if _, err = pgx.ForEachRow(rows, []any{&route, &head, &n}, func() error {
		x := &f.Routes[route]
		k := [2]string{x.Line, x.Mode}
		l := by[k]
		if l == nil {
			l = &lineJSON{Line: x.Line, Mode: x.Mode, Look: x.Look}
			by[k] = l
		}
		l.n += n
		for _, h := range l.Heads {
			if h == head {
				return nil
			}
		}
		l.Heads = append(l.Heads, head)
		return nil
	}); err != nil {
		return nil, err
	}
	lines := make([]*lineJSON, 0, len(by))
	for _, l := range by {
		lines = append(lines, l)
	}
	sort.Slice(lines, func(x, y int) bool {
		if lines[x].n != lines[y].n {
			return lines[x].n > lines[y].n
		}
		return lines[x].Line < lines[y].Line
	})
	s := &f.Stations[i]
	return map[string]any{"id": s.ID, "name": s.Name, "modes": s.Modes, "lines": lines, "lat": s.Lat, "lon": s.Lon}, nil
}

func (a *App) getDepartures(w http.ResponseWriter, r *http.Request, f *Feed) {
	i, ok := a.station(w, r, f)
	if !ok {
		return
	}
	q := r.URL.Query()
	flt := filter{q.Get("line"), q.Get("to"), q.Get("mode")}
	now := time.Now().Unix()
	at, err := strconv.ParseInt(q.Get("at"), 10, 64)
	if err != nil {
		at = now - grace
	}
	// Outside the timetable there is nothing to show.
	at = max(dayBase(f.Start), min(at, dayBase(f.End+1)))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit < 1 || limit > 100 {
		limit = 30
	}
	earlier := q.Get("dir") == "earlier"
	if !earlier {
		patient(r.Context(), a.plat.board(f, i, at, time.Minute, false))
	}
	b, err := a.board(r.Context(), f, i, at, flt, limit, earlier)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, b)
}

type boardJSON struct {
	Name       string      `json:"name"`
	Now        int64       `json:"now"`
	At         int64       `json:"at"`
	Departures []Departure `json:"departures"`
	Alerts     []Alert     `json:"alerts"`
	Feed       feedInfo    `json:"feed"`
}

func (a *App) board(ctx context.Context, f *Feed, i int32, at int64, flt filter, limit int, earlier bool) (*boardJSON, error) {
	find := a.later
	if earlier {
		find = a.earlier
	}
	now := time.Now().Unix()
	deps, err := find(ctx, f, i, at, flt, limit)
	if err != nil {
		return nil, err
	}
	if deps == nil {
		deps = []Departure{}
	}
	if !earlier {
		ptrs := make([]*Departure, len(deps))
		for i := range deps {
			ptrs[i] = &deps[i]
		}
		if err = a.locate(ctx, f, ptrs); err != nil {
			return nil, err
		}
	}
	routes := map[string]bool{}
	noted := a.alerts.tripSet()
	for i := range deps {
		d := &deps[i]
		d.Alert = noted[d.key]
		routes[baseID(f.Routes[d.route].ID)] = true
	}
	return &boardJSON{f.Stations[i].Name, now, at, deps, a.alerts.match(max(at, now), map[string]bool{f.Stations[i].ID: true}, routes), a.info()}, nil
}

type favorite struct {
	ID         int64       `json:"id"`
	Station    string      `json:"station"`
	Name       string      `json:"name"`
	Line       string      `json:"line"`
	Head       string      `json:"to"`
	Mode       string      `json:"mode,omitempty"`
	Look       *Look       `json:"look,omitempty"`
	Modes      []string    `json:"modes"`
	Departures []Departure `json:"departures"`
}

func (a *App) getFavorites(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), `SELECT id, station, name, line, head FROM favorites WHERE user_id=$1 ORDER BY pos, id`, userOf(r).ID)
	if err != nil {
		serverError(w, r, err)
		return
	}
	favs := []favorite{}
	var v favorite
	if _, err = pgx.ForEachRow(rows, []any{&v.ID, &v.Station, &v.Name, &v.Line, &v.Head}, func() error {
		favs = append(favs, v)
		return nil
	}); err != nil {
		serverError(w, r, err)
		return
	}
	now := time.Now().Unix()
	if f := a.feed.Load(); f != nil && r.URL.Query().Get("departures") != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		errs := make(chan error, len(favs))
		slots := make(chan struct{}, 4)
		for i := range favs {
			go func(v *favorite) {
				slots <- struct{}{}
				defer func() { <-slots }()
				s, ok := f.stationByID[v.Station]
				if !ok {
					errs <- nil
					return
				}
				v.Modes = f.Stations[s].Modes
				for _, i := range f.Stations[s].lines {
					if r := &f.Routes[i]; v.Line == r.Line {
						v.Mode, v.Look = r.Mode, r.Look
						break
					}
				}
				if v.Line == "" || v.Mode == "train" {
					patient(ctx, a.plat.board(f, s, now-grace, 90*time.Second, false))
				}
				d, err := a.later(ctx, f, s, now-grace, filter{v.Line, v.Head, ""}, 6)
				// A bus calling at two platforms of the stop only needs one row here.
				seen := map[string]bool{}
				for _, x := range d {
					if !seen[x.Trip] && len(v.Departures) < 3 {
						seen[x.Trip] = true
						v.Departures = append(v.Departures, x)
					}
				}
				if err == nil && len(v.Departures) > 0 {
					err = a.locate(ctx, f, []*Departure{&v.Departures[0]})
				}
				errs <- err
			}(&favs[i])
		}
		for range favs {
			if e := <-errs; e != nil {
				err = e
			}
		}
		if err != nil {
			serverError(w, r, err)
			return
		}
	}
	for i := range favs {
		if favs[i].Modes == nil {
			favs[i].Modes = []string{}
		}
		if favs[i].Departures == nil {
			favs[i].Departures = []Departure{}
		}
	}
	places, err := a.savedPlaces(r.Context(), userOf(r).ID)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"now": now, "favorites": favs, "places": places, "feed": a.info()})
}

func (a *App) addFavorite(w http.ResponseWriter, r *http.Request, f *Feed) {
	var in struct{ Station, Line, To string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Line) > 50 || len(in.To) > 200 || (in.To != "" && in.Line == "") {
		writeError(w, 400, "bad request")
		return
	}
	s, ok := f.stationByID[in.Station]
	if !ok {
		writeError(w, 404, "stop not found")
		return
	}
	var id int64
	err := a.db.QueryRow(r.Context(), `INSERT INTO favorites (user_id, station, name, line, head, pos)
		SELECT $1,$2,$3,$4,$5, coalesce(max(pos)+1, 0) FROM favorites WHERE user_id=$1 HAVING count(*) < 50
		ON CONFLICT (user_id, station, line, head) DO UPDATE SET name=excluded.name RETURNING id`,
		userOf(r).ID, in.Station, f.Stations[s].Name, in.Line, in.To).Scan(&id)
	if isNoRows(err) {
		writeError(w, 409, "too many favorites")
	} else if err != nil {
		serverError(w, r, err)
	} else {
		writeJSON(w, map[string]int64{"id": id})
	}
}

func (a *App) orderFavorites(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
		writeError(w, 400, "bad request")
		return
	}
	if _, err := a.db.Exec(r.Context(), `UPDATE favorites f SET pos=o.n FROM unnest($1::bigint[]) WITH ORDINALITY AS o(id, n)
		WHERE f.id=o.id AND f.user_id=$2`, ids, userOf(r).ID); err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// static serves the embedded app. Every file revalidates by content hash, and the
// service worker gets a version derived from all of them.
func static() http.Handler {
	type file struct {
		body, gz []byte
		etag     string
	}
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
	files := map[string]*file{}
	all := sha256.New()
	fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := webFS.ReadFile(p)
		all.Write([]byte(p))
		all.Write(b)
		files[strings.TrimPrefix(p, "web")] = &file{body: b}
		return err
	})
	version := hex.EncodeToString(all.Sum(nil))[:12]
	for name, f := range files {
		if name == "/sw.js" {
			f.body = []byte(strings.ReplaceAll(string(f.body), "__VERSION__", version))
		}
		h := sha256.Sum256(f.body)
		f.etag = `"` + hex.EncodeToString(h[:8]) + `"`
		if path.Ext(name) != ".png" {
			var z strings.Builder
			g, _ := gzip.NewWriterLevel(&z, 9)
			g.Write(f.body)
			g.Close()
			f.gz = []byte(z.String())
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if strings.HasPrefix(name, "/s/") {
			w.Header().Set("X-Robots-Tag", "noindex")
			name = "/"
		}
		if name == "/" || name == "/demo" {
			name = "/index.html"
		}
		f := files[name]
		if f == nil {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(name, "/logos/") || strings.HasPrefix(name, "/modes/") {
			h.Set("Cache-Control", "public, max-age=2592000")
		}
		h.Set("ETag", f.etag)
		h.Set("Vary", "Accept-Encoding")
		if r.Header.Get("If-None-Match") == f.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if f.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			w.Write(f.gz)
			return
		}
		w.Write(f.body)
	})
}
