package main

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Maps show how to walk to a platform or from one to another. They are drawn from swisstopo's light base map,
// fetched by the server so that phones do not tell anyone else where their users are.

const mapHost = "https://vectortiles.geo.admin.ch/"

// What a map is made of: its style, icons and letters, and the tiles themselves.
var mapPath = regexp.MustCompile(`^(styles/ch\.swisstopo\.lightbasemap\.vt/([\w.-]+/)*[\w@.-]+\.(json|png)|tiles/ch\.swisstopo\.base\.vt/v[\d.]+/(tiles\.json|\d{1,2}/\d{1,5}/\d{1,5}\.pbf)|fonts/[\w ,-]+/\d+-\d+\.pbf)$`)

const keptMap = 64 << 20 // bytes in memory

type tiles struct {
	host   string         // of the originals, with a slash at the end
	links  *regexp.Regexp // to them, in their files
	client http.Client
	slots  chan struct{} // simultaneous downloads

	mu    sync.Mutex
	size  int
	m     map[string]*list.Element
	order *list.List // most recently used first
}

type tile struct {
	path, kind, encoding string
	at                   time.Time
	body                 []byte // empty where there is nothing
}

func newTiles() *tiles {
	return &tiles{host: mapHost, links: regexp.MustCompile(`https://vectortiles\d*\.geo\.admin\.ch/`), client: http.Client{Timeout: 10 * time.Second}, slots: make(chan struct{}, 12), m: map[string]*list.Element{}, order: list.New()}
}

func (t *tiles) cached(path string) *tile {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.m[path]
	if e == nil {
		return nil
	}
	t.order.MoveToFront(e)
	return e.Value.(*tile)
}

func (t *tiles) keep(x *tile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	drop := func(e *list.Element) {
		old := t.order.Remove(e).(*tile)
		delete(t.m, old.path)
		t.size -= len(old.body) + 200
	}
	if e := t.m[x.path]; e != nil {
		drop(e)
	}
	t.m[x.path] = t.order.PushFront(x)
	for t.size += len(x.body) + 200; t.size > keptMap; {
		drop(t.order.Back())
	}
}

// get returns a part of the map. Links in it are made to lead back here, below base.
func (t *tiles) get(ctx context.Context, path, base string) (*tile, error) {
	old := t.cached(path)
	if old != nil && time.Since(old.at) < 24*time.Hour {
		return old, nil
	}
	x, err := t.fetch(ctx, path, base)
	if err != nil && old != nil {
		return old, nil
	} else if err != nil {
		return nil, err
	}
	t.keep(x)
	return x, nil
}

func (t *tiles) fetch(ctx context.Context, path, base string) (*tile, error) {
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", t.host+strings.ReplaceAll(path, " ", "%20"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "gzip") // asked for by hand, it is passed on as it comes
	res, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	x := &tile{path: path, at: time.Now()}
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusNoContent {
		return x, nil
	} else if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("map: HTTP %d", res.StatusCode)
	}
	if x.body, err = io.ReadAll(io.LimitReader(res.Body, 8<<20)); err != nil {
		return nil, err
	}
	x.encoding = res.Header.Get("Content-Encoding")
	switch path[strings.LastIndexByte(path, '.'):] {
	case ".png":
		x.kind = "image/png"
	case ".pbf":
		x.kind = "application/x-protobuf"
	case ".json":
		x.kind = "application/json"
		body := x.body
		if x.encoding == "gzip" {
			z, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				return nil, err
			}
			if body, err = io.ReadAll(io.LimitReader(z, 32<<20)); err != nil {
				return nil, err
			}
		}
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write(t.links.ReplaceAllLiteral(body, []byte(base)))
		z.Close()
		x.body, x.encoding = b.Bytes(), "gzip"
	}
	return x, nil
}

func (t *tiles) serve(w http.ResponseWriter, r *http.Request, base string) {
	path := r.PathValue("path")
	if !mapPath.MatchString(path) || strings.Contains(path, "..") {
		writeError(w, 404, "not part of the map")
		return
	}
	x, err := t.get(r.Context(), path, base)
	if r.Context().Err() != nil {
		return
	} else if err != nil {
		writeError(w, http.StatusBadGateway, "map unavailable")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=604800")
	if len(x.body) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", x.kind)
	if x.encoding != "" {
		w.Header().Set("Content-Encoding", x.encoding)
	}
	w.Write(x.body)
}

// --- platforms ---

type spot struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Platform string  `json:"platform,omitempty"`
}

// platforms lists where the platforms of a station are. Sectors of the same platform are listed once.
func (f *Feed) platforms(station int32) []spot {
	out := []spot{}
	st := &f.Stations[station]
	for _, i := range st.stops {
		s := &f.Stops[i]
		if s.Platform == "" || s.Lat == 0 || s.Lat == st.Lat && s.Lon == st.Lon { // those not surveyed are put in the middle
			continue
		}
		if k := slices.IndexFunc(out, func(o spot) bool { return o.Lat == s.Lat && o.Lon == s.Lon }); k < 0 {
			out = append(out, spot{s.Lat, s.Lon, s.Platform})
		} else if len(s.Platform) < len(out[k].Platform) {
			out[k].Platform = s.Platform
		}
	}
	return out
}

var trackRe = regexp.MustCompile(`^\d+`)

// sameTrack also knows other sectors of a platform, and that 42 is at 41/42.
func sameTrack(a, b string) bool {
	for x := range strings.SplitSeq(a, "/") {
		for y := range strings.SplitSeq(b, "/") {
			if t := trackRe.FindString(x); t != "" && t == trackRe.FindString(y) {
				return true
			}
		}
	}
	return false
}

// spotOf finds a platform, or the station itself if it is not known.
func (f *Feed) spotOf(station int32, platform string) spot {
	st := &f.Stations[station]
	best := spot{st.Lat, st.Lon, ""}
	if platform == "" {
		return best
	}
	for _, i := range st.stops {
		s := &f.Stops[i]
		if s.Lat == 0 || s.Lat == st.Lat && s.Lon == st.Lon {
			continue
		}
		if s.Platform == platform {
			return spot{s.Lat, s.Lon, platform}
		}
		if best.Platform == "" && sameTrack(s.Platform, platform) {
			best = spot{s.Lat, s.Lon, platform}
		}
	}
	return best
}

func (a *App) getPlatforms(w http.ResponseWriter, r *http.Request, f *Feed) {
	i, ok := f.stationByID[r.PathValue("id")]
	if !ok {
		writeError(w, 404, "station not found")
		return
	}
	if p := r.URL.Query().Get("platform"); p != "" { // only this one; it comes without its name if nobody knows where it is
		writeJSON(w, f.spotOf(i, p))
		return
	}
	writeJSON(w, f.platforms(i))
}

// --- ways on foot ---

type walkWay struct {
	Points [][2]float64 `json:"points"` // empty if the way is not known
	Secs   int64        `json:"secs,omitempty"`
	Meters int          `json:"meters,omitempty"`
	Steps  []walkStep   `json:"steps"`
}

type walkStep struct {
	Kind string `json:"kind,omitempty"` // stairs, escalator, lift or ramp
	Up   bool   `json:"up,omitempty"`
	Name string `json:"name,omitempty"` // of a street or a passage
}

// spotFrom reads "s:8507000", "s:8507000@7" or "g:46.94800,7.44700".
func (f *Feed) spotFrom(s string) (spot, bool) {
	kind, v, _ := strings.Cut(s, ":")
	if kind == "s" {
		id, platform, _ := strings.Cut(v, "@")
		i, ok := f.stationByID[id]
		if !ok {
			return spot{}, false
		}
		return f.spotOf(i, platform), true
	}
	la, lo, _ := strings.Cut(v, ",")
	lat, e1 := strconv.ParseFloat(la, 64)
	lon, e2 := strconv.ParseFloat(lo, 64)
	return spot{Lat: lat, Lon: lon}, kind == "g" && errors.Join(e1, e2) == nil && lat > 45 && lat < 49 && lon > 5 && lon < 11.5
}

func (a *App) getWalk(w http.ResponseWriter, r *http.Request, f *Feed) {
	from, ok1 := f.spotFrom(r.URL.Query().Get("from"))
	to, ok2 := f.spotFrom(r.URL.Query().Get("to"))
	if !ok1 || !ok2 {
		writeError(w, 400, "bad request")
		return
	}
	way := &walkWay{}
	meters := distance(from.Lat, from.Lon, to.Lat, to.Lon)
	if meters > 5 && meters < 6000 && a.cfg.OJPKey != "" {
		end := func(s spot) string {
			p, _ := f.place(fmt.Sprintf("g:%.6f,%.6f", s.Lat, s.Lon))
			return p
		}
		request := `<Origin><PlaceRef>` + end(from) + `</PlaceRef></Origin><Destination><PlaceRef>` + end(to) + `</PlaceRef></Destination>` +
			`<Params><NumberOfResults>1</NumberOfResults><IncludeTrackSections>true</IncludeTrackSections><IncludeLegProjection>true</IncludeLegProjection><IncludeTurnDescription>true</IncludeTurnDescription></Params>`
		v, err := a.asked.get(r.Context(), "walk|"+request, 24*time.Hour, func(ctx context.Context) (any, error) {
			body, err := a.plat.ask(ctx, `<OJPTripRequest><siri:RequestTimestamp>`+ojpTime(time.Now())+`</siri:RequestTimestamp>`+request+`</OJPTripRequest>`)
			if err != nil {
				return nil, err
			}
			return parseWalk(body)
		})
		if err == nil {
			way = v.(*walkWay)
		} else if r.Context().Err() == nil && !errors.Is(err, errBusy) {
			log.Printf("way on foot: %v", err) // both ends are still shown
		}
	}
	writeJSON(w, struct {
		From spot `json:"from"`
		To   spot `json:"to"`
		*walkWay
	}{from, to, way})
}

// parseWalk reads the way that uses no vehicle.
func parseWalk(body []byte) (*walkWay, error) {
	out := &walkWay{Points: [][2]float64{}, Steps: []walkStep{}}
	return out, elements(body, func(d *xml.Decoder, e *xml.StartElement) error {
		var x struct {
			Legs []struct {
				Timed *struct{} `xml:"TimedLeg"`
				Walk  *struct {
					Duration string
					Length   int
					Points   []ojpGeo `xml:"LegTrack>TrackSection>LinkProjection>Position"`
					Roads    []string `xml:"PathGuidance>PathGuidanceSection>TrackSection>RoadName"`
				} `xml:"ContinuousLeg"`
			} `xml:"Leg"`
		}
		if err := d.DecodeElement(&x, e); err != nil {
			return err
		}
		if len(out.Points) > 0 || len(x.Legs) != 1 || x.Legs[0].Walk == nil {
			return nil
		}
		l := x.Legs[0].Walk
		out.Meters = l.Length
		out.Secs = int64(seconds(l.Duration))
		for _, p := range l.Points {
			q := [2]float64{p.Lat, p.Lon}
			if n := len(out.Points); n == 0 || out.Points[n-1] != q {
				out.Points = append(out.Points, q)
			}
		}
		for _, r := range l.Roads {
			if s, ok := stepOf(r); ok && (len(out.Steps) == 0 || out.Steps[len(out.Steps)-1] != s) {
				out.Steps = append(out.Steps, s)
			}
		}
		return nil
	}, "Trip")
}

// Kinds of ways, which are not names worth telling.
var plainWays = []string{"weg", "bahnsteig", "strassenrand", "straßenrand", "ampel", "gebäude", "fußgänger", "fussgänger", "ausstieg", "einstieg", "zebrastreifen"}

func stepOf(road string) (walkStep, bool) {
	s := strings.ToLower(road)
	up := !strings.Contains(s, "abwärts")
	for _, k := range [][2]string{{"rolltreppe", "escalator"}, {"treppe", "stairs"}, {"aufzug", "lift"}, {"lift", "lift"}, {"rampe", "ramp"}} {
		if strings.Contains(s, k[0]) {
			return walkStep{Kind: k[1], Up: up}, strings.Contains(s, "wärts") || k[1] == "lift"
		}
	}
	if s == "" || slices.ContainsFunc(plainWays, func(w string) bool {
		return strings.Contains(s, w) && (w != "weg" || strings.HasPrefix(s, "fu") || strings.HasPrefix(s, "rad"))
	}) {
		return walkStep{}, false
	}
	name, _, _ := strings.Cut(road, "/")
	return walkStep{Name: name}, true
}
