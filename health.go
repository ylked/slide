package main

import (
	"encoding/json"
	"net/http"
	"time"
)

// Live data is polled every half minute, so this old means something is wrong.
const staleAfter = 10 * 60

// health is for uptime monitors: 200 when departures and delays can be trusted, or 503
// and the reason. It is public, so it only reads what is already in memory.
func (a *App) health(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	info := a.info()
	out := struct {
		Status    string   `json:"status"`
		Problems  []string `json:"problems"`
		Timetable string   `json:"timetable"`
		LiveAge   *int64   `json:"liveAgeSeconds"` // null when live data is not set up or never came
	}{"ok", []string{}, info.Timetable, nil}
	if a.dbDown.Load() {
		out.Problems = append(out.Problems, "database unavailable")
	}
	if f := a.feed.Load(); f == nil {
		out.Problems = append(out.Problems, "no timetable")
	} else if dayOf(now) > f.End {
		out.Problems = append(out.Problems, "timetable expired")
	}
	if info.Realtime {
		if info.RTTime > 0 {
			age := max(0, now.Unix()-info.RTTime)
			out.LiveAge = &age
		}
		if out.LiveAge == nil || *out.LiveAge > staleAfter {
			out.Problems = append(out.Problems, "live data interrupted")
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if len(out.Problems) > 0 {
		out.Status = "error"
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	json.NewEncoder(w).Encode(out)
}
