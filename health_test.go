package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	a := newApp(Config{RTKey: "x"}, nil)
	h := a.routes()
	check := func(what string, code int, text string) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/health", nil))
		if w.Code != code || !strings.Contains(w.Body.String(), text) {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
	}
	check("starting", 503, "no timetable")
	a.feed.Store(&Feed{End: dayOf(time.Now())})
	check("no live data yet", 503, "live data interrupted")
	a.rt.status.Header = time.Now().Unix() - 40
	check("fine", 200, `"status":"ok"`)
	a.rt.status.Header -= staleAfter
	check("stale", 503, "live data interrupted")
	a.cfg.RTKey = ""
	check("live data not set up", 200, `"liveAgeSeconds":null`)
	a.dbDown.Store(true)
	check("database", 503, "database unavailable")
	a.dbDown.Store(false)
	a.feed.Store(&Feed{End: dayOf(time.Now()) - 1})
	check("expired", 503, "timetable expired")
}
