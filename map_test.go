package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseWalk(t *testing.T) {
	b, err := os.ReadFile("testdata/walk.xml") // Bern, platform 7 to 4
	if err != nil {
		t.Fatal(err)
	}
	x, err := parseWalk(b)
	if err != nil {
		t.Fatal(err)
	}
	want := []walkStep{{Kind: "escalator", Up: true}, {Name: "Welle"}, {Kind: "stairs"}}
	if x.Secs != 124 || x.Meters != 91 || len(x.Points) < 10 || len(x.Steps) != len(want) {
		t.Fatalf("%+v", x)
	}
	for i := range want {
		if x.Steps[i] != want[i] {
			t.Errorf("step %d: %+v", i, x.Steps[i])
		}
	}
	for road, want := range map[string]string{"Bubenbergplatz/Spitalgasse": "Bubenbergplatz", "Schlossweg": "Schlossweg", "Fussweg": "", "Rad-/Fussweg": "", "": "", "Fußwege am Straßenrand": ""} {
		if s, ok := stepOf(road); s.Name != want || ok != (want != "") {
			t.Errorf("%q: %+v", road, s)
		}
	}
}

func TestSpots(t *testing.T) {
	f := &Feed{stationByID: map[string]int32{"1": 0}, Stations: []Station{{ID: "1", Lat: 47, Lon: 7, stops: []int32{0, 1, 2, 3, 4}}},
		Stops: []Stop{{Lat: 47, Lon: 7}, {Platform: "5A-C", Lat: 47.1, Lon: 7}, {Platform: "5", Lat: 47.1, Lon: 7}, {Platform: "30", Lat: 47, Lon: 7}, {Platform: "13", Lat: 47.2, Lon: 7}}}
	if s := f.spotOf(0, "nowhere"); s.Platform != "" {
		t.Errorf("unknown platform: %+v", s)
	}
	if p := f.platforms(0); len(p) != 2 || p[0].Platform != "5" || p[1].Platform != "13" {
		t.Error(p)
	}
	for ref, lat := range map[string]float64{"s:1": 47, "s:1@5": 47.1, "s:1@5D": 47.1, "s:1@13D-F": 47.2, "s:1@1": 47, "s:1@30": 47, "g:46.5,6.6": 46.5} {
		if s, ok := f.spotFrom(ref); !ok || s.Lat != lat {
			t.Errorf("%s: %+v %v", ref, s, ok)
		}
	}
	for _, ref := range []string{"", "s:2", "g:1,1", "g:x", "x:46.5,6.6"} {
		if _, ok := f.spotFrom(ref); ok {
			t.Errorf("%q accepted", ref)
		}
	}
}

func TestTiles(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/tiles/ch.swisstopo.base.vt/v1.0.0/8/1/1.pbf":
			w.WriteHeader(404)
		case "/tiles/ch.swisstopo.base.vt/v1.0.0/8/1/2.pbf":
			w.WriteHeader(503)
		default:
			w.Write([]byte("https://vectortiles3.geo.admin.ch/x https://vectortiles.geo.admin.ch/y"))
		}
	}))
	defer up.Close()
	x := newTiles()
	x.host = up.URL + "/"
	m := http.NewServeMux()
	m.HandleFunc("/{path...}", func(w http.ResponseWriter, r *http.Request) { x.serve(w, r, "https://slide.example/map/") })
	const base = "/tiles/ch.swisstopo.base.vt/v1.0.0/"
	for _, c := range []struct {
		path        string
		want, calls int
	}{{base + "8/133/90.pbf", 200, 1}, {base + "8/133/90.pbf", 200, 1}, {base + "8/1/1.pbf", 204, 2}, {base + "8/1/1.pbf", 204, 2}, {base + "8/1/2.pbf", 502, 3}, {base + "8/1/2.pbf", 502, 4},
		{"/fonts/Frutiger%20Neue%20Regular/0-255.pbf", 200, 5}, {"/tiles/other/1/1/1.pbf", 404, 5}, {"/styles/ch.swisstopo.lightbasemap.vt/..%2f..%2fx.json", 404, 5}, {"/styles/ch.swisstopo.lightbasemap.vt/style.json", 200, 6}} {
		w := httptest.NewRecorder()
		m.ServeHTTP(w, httptest.NewRequest("GET", c.path, nil))
		if w.Code != c.want || int(calls.Load()) != c.calls {
			t.Errorf("%s: %d after %d calls", c.path, w.Code, calls.Load())
		}
		if strings.HasSuffix(c.path, "style.json") {
			z, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := io.ReadAll(z); string(b) != "https://slide.example/map/x https://slide.example/map/y" {
				t.Errorf("links were not changed: %s", b)
			}
		}
	}
	for i := range 20 { // what was used last stays
		x.keep(&tile{path: fmt.Sprint(i), body: make([]byte, 8<<20)})
	}
	if x.size > keptMap || x.cached("19") == nil || x.cached("0") != nil || len(x.m) != x.order.Len() {
		t.Error(x.size, len(x.m))
	}
}

func TestSameTrack(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{{"41/42", "42", true}, {"41/42", "41", true}, {"7", "7A-B", true}, {"4", "42", false}, {"A", "B", false}, {"41/42", "43/44", false}} {
		if got := sameTrack(x.a, x.b); got != x.want {
			t.Errorf("%s and %s: %v", x.a, x.b, got)
		}
	}
}
