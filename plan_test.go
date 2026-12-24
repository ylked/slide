package main

import (
	"os"
	"strings"
	"testing"
)

func TestParsePlan(t *testing.T) {
	body, err := os.ReadFile("testdata/plan.xml") // Lausanne to St. Gallen, as answered
	if err != nil {
		t.Fatal(err)
	}
	f := &Feed{Stations: []Station{{ID: "8507000", Name: "Bern HB"}}, stationByID: map[string]int32{"8507000": 0}}
	trips, quays, err := parsePlan(body, f)
	if err != nil || len(trips) != 2 {
		t.Fatal(len(trips), err)
	}
	x := trips[1]
	if x.Changes != 2 || x.Dep != at("2026-12-24 11:40").Unix()+36 || len(x.Legs) != 5 || x.Canceled || x.Broken {
		t.Fatalf("%+v", x)
	}
	r, ch := x.Legs[0], x.Legs[1]
	if r.Kind != "ride" || r.Line != "IR15" || r.Number != "2519" || r.Mode != "train" || r.From.Platform != "1" || r.From.Changed || *r.From.Delay != 36 || r.Load != 1 || r.Between != 2 {
		t.Errorf("ride %+v", r)
	}
	if r.To.Name != "Bern HB" || r.To.Station != "8507000" {
		t.Errorf("our own names come first: %+v", r.To)
	}
	if ch.Kind != "change" || ch.Secs != 360 || x.Legs[2].Load != 2 {
		t.Errorf("change %+v", ch)
	}
	if len(quays) == 0 {
		t.Error("platforms seen on the way are kept")
	}
}

func TestParseServices(t *testing.T) {
	_, s, err := parseRun([]byte(`<R><Service><Attribute><UserText><Text>Restaurant</Text></UserText><Code>A__WR</Code></Attribute><Attribute><Code>A___R</Code></Attribute><Attribute><Code>ojp91_InfoCall</Code></Attribute></Service></R>`), "1", &Feed{})
	if err != nil || strings.Join(s, " ") != "WR R" {
		t.Error(s, err)
	}
}

func TestPlaces(t *testing.T) {
	const x = `<R><PlaceResult><Place><Name><Text>Avenue de Cour (Lausanne)</Text></Name><GeoPosition><Longitude>6.61</Longitude><Latitude>46.5</Latitude></GeoPosition></Place></PlaceResult>
		<PlaceResult><Place><Name><Text>Zizzéi (Blenio)</Text></Name><GeoPosition><Longitude>8</Longitude><Latitude>46</Latitude></GeoPosition></Place></PlaceResult></R>`
	p, err := parsePlaces([]byte(x), "avenue de cour")
	if err != nil || len(p) != 1 || p[0].Lat != 46.5 {
		t.Error(p, err)
	}
	f := &Feed{stationByID: map[string]int32{}}
	for s, want := range map[string]bool{"g:46.5,6.6": true, "g:0,0": false, "g:x": false, "s:1": false, "": false, "g:NaN,NaN": false} {
		if _, ok := f.place(s); ok != want {
			t.Errorf("place %q", s)
		}
	}
}

func TestChanges(t *testing.T) {
	for _, x := range []struct {
		planned, left, walk int64
		want                string
	}{{600, 600, 300, ""}, {600, 240, 300, "tight"}, {600, 30, 300, "missed"}, {600, -60, 300, "missed"}, {240, 240, 300, ""}, {0, 0, 0, ""}, {600, 480, 300, ""}} {
		if got := changeState(x.planned, x.left, x.walk); got != x.want {
			t.Errorf("%+v: %q", x, got)
		}
	}
	if seconds("PT3H27M24S") != 12444 || seconds("PT6M") != 360 || seconds("P1DT1M") != 86460 || seconds("x") != 0 {
		t.Error("durations")
	}
}
