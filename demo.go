package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

// The demo is open to anyone, bots included, so visitors must not be able to make the
// server work: a few stops are prepared on a fixed schedule, whoever is there, and every
// request gets those same bytes from memory. Nothing a visitor sends reaches the database.
var demoStops = []string{"8501120", "8591988", "8587057", "8507000", "8500010", "8503000"}

const demoEvery = 30 * time.Second

type blob struct{ body, gz []byte }

func pack(v any) (*blob, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var z bytes.Buffer
	g := gzip.NewWriter(&z)
	g.Write(b)
	g.Close()
	return &blob{b, z.Bytes()}, nil
}

func (a *App) runDemo(ctx context.Context) {
	for wait := time.Second; ; wait = demoEvery {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		f := a.feed.Load()
		if f == nil {
			continue
		}
		c, cancel := context.WithTimeout(ctx, demoEvery)
		m, err := a.buildDemo(c, f)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("demo: %v", err)
			}
			continue // the previous one stays until the next attempt
		}
		a.demo.Store(&m)
	}
}

// buildDemo prepares the list of stops under "" and each stop under its id, with the
// same content the app gets when signed in.
func (a *App) buildDemo(ctx context.Context, f *Feed) (map[string]*blob, error) {
	out := map[string]*blob{}
	var hits []stationHit
	now := time.Now().Unix()
	for _, id := range demoStops {
		i, ok := f.stationByID[id]
		if !ok {
			continue
		}
		hits = append(hits, stationHit{idx: i, dist: -1})
		info, err := a.stationInfo(ctx, f, i)
		if err != nil {
			return nil, err
		}
		patient(ctx, a.plat.board(f, i, now-grace, 3*time.Minute, true))
		past, err := a.board(ctx, f, i, now-grace, filter{}, 10, true)
		if err != nil {
			return nil, err
		}
		next, err := a.board(ctx, f, i, now-grace, filter{}, 40, false)
		if err != nil {
			return nil, err
		}
		trips := map[string]*TripView{}
		for _, d := range append(past.Departures, next.Departures...) {
			if trips[d.Trip] != nil {
				continue
			}
			v, err := a.trip(ctx, f, d.key)
			if isNoRows(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			trips[d.Trip] = v
		}
		if out[id], err = pack(map[string]any{"info": info, "past": past.Departures, "next": next.Departures, "alerts": next.Alerts, "trips": trips, "feed": a.info()}); err != nil {
			return nil, err
		}
	}
	var err error
	out[""], err = pack(map[string]any{"stations": hitsJSON(f, hits), "feed": a.info()})
	return out, err
}

func (a *App) getDemo(w http.ResponseWriter, r *http.Request) {
	m := a.demo.Load()
	if m == nil {
		writeError(w, http.StatusServiceUnavailable, "timetable loading")
		return
	}
	b := (*m)[r.PathValue("id")]
	if b == nil {
		writeError(w, http.StatusNotFound, "not in the demo")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=15") // a proxy may answer in our place
	b.serve(w, r)
}

func (b *blob) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.Write(b.gz)
		return
	}
	w.Write(b.body)
}
