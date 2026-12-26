package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Without a session no request may reach the database: here there is none, so that would crash.
func TestAnonymousNeverReachesDatabase(t *testing.T) {
	a := newApp(Config{PublicURL: "https://slide.example", History: time.Hour}, nil)
	f := &Feed{}
	a.feed.Store(f)
	b, err := pack(map[string]int{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	a.demo.Store(&map[string]*blob{"": b, "1": b})
	a.shares.put("ended", nil, time.Now().Add(-time.Second))
	h := a.routes()
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/", 200}, {"GET", "/demo", 200}, {"GET", "/robots.txt", 200}, {"GET", "/healthz", 200},
		{"GET", "/api/demo", 200}, {"GET", "/api/demo/1", 200}, {"GET", "/api/demo/1?x=y", 200}, {"GET", "/api/demo/2", 404},
		{"GET", "/s/made-up", 200}, {"GET", "/api/shared/made-up", 404}, {"GET", "/api/shared/ended", 404}, {"POST", "/api/shares", 401},
		{"GET", "/api/me", 401}, {"GET", "/api/stations?q=bern", 401}, {"GET", "/api/nearby?lat=46&lon=7", 401},
		{"GET", "/api/stations/1", 401}, {"GET", "/api/stations/1/departures", 401}, {"GET", "/api/trips/1-1", 401},
		{"GET", "/api/map/styles/x.json", 401}, {"GET", "/api/walk", 401}, {"GET", "/api/stations/1/platforms", 401}, {"GET", "/api/plan", 401}, {"POST", "/api/journeys", 401},
		{"GET", "/api/favorites", 401}, {"GET", "/api/follows", 401}, {"POST", "/api/favorites", 401}, {"POST", "/api/places", 401}, {"PUT", "/api/places/1", 401}, {"DELETE", "/api/places/1", 401}, {"POST", "/api/follows/trips", 401},
		{"POST", "/api/follows/trips/1/switch", 401}, {"PUT", "/api/prefs", 401}, {"POST", "/api/push", 401}, {"POST", "/api/push/test", 401},
		{"POST", "/auth/logout", 204}, {"GET", "/auth/callback?code=x&state=y", 302},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		r.Header.Set("Origin", "https://slide.example")
		r.AddCookie(&http.Cookie{Name: "__Host-session", Value: "made-up"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, w.Code, c.want)
		}
	}
}
