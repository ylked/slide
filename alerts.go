package main

import (
	"context"
	"html"
	"log"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
)

type Alert struct {
	ID     string            `json:"id"`
	Header map[string]string `json:"header"`
	Text   map[string]string `json:"text"`
	From   int64             `json:"from,omitempty"`
	To     int64             `json:"to,omitempty"`

	periods  [][2]int64
	stations map[string]bool
	routes   map[string]bool // without the year: the feed still uses last year's ids
	lines    map[string]bool // like routes, including those hit at some stops only
	trips    map[tripKey]bool
}

type Alerts struct {
	app  *App
	list atomic.Pointer[[]*Alert]
}

var tagRe = regexp.MustCompile(`<[^>]*>`)
var brRe = regexp.MustCompile(`(?i)<(br|/p|/li|/div)\b[^>]*>`)

func translations(t *gtfs.TranslatedString) map[string]string {
	m := map[string]string{}
	for _, x := range t.GetTranslation() {
		s := html.UnescapeString(tagRe.ReplaceAllString(brRe.ReplaceAllString(x.GetText(), "\n"), ""))
		if s = strings.TrimSpace(s); s != "" {
			lang, _, _ := strings.Cut(strings.ToLower(x.GetLanguage()), "-")
			m[lang] = s
		}
	}
	return m
}

// The feed is over 10 MB and changes slowly, so it is read less often than delays.
func (a *Alerts) run(ctx context.Context) {
	for {
		if err := a.poll(ctx); err != nil {
			log.Printf("alerts: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}

func (a *Alerts) poll(ctx context.Context) error {
	msg, err := fetchFeed(ctx, a.app.cfg.SAURL, a.app.cfg.SAKey)
	if err != nil {
		return err
	}
	f := a.app.feed.Load()
	if f == nil {
		return nil
	}
	var out []*Alert
	runs := map[string][]tripRun{}
	for _, e := range msg.Entity {
		al := e.GetAlert()
		if al == nil || e.GetIsDeleted() {
			continue
		}
		x := &Alert{ID: e.GetId(), Header: translations(al.GetHeaderText()), Text: translations(al.GetDescriptionText()),
			stations: map[string]bool{}, routes: map[string]bool{}, lines: map[string]bool{}, trips: map[tripKey]bool{}}
		if len(x.Header)+len(x.Text) == 0 {
			continue
		}
		for _, p := range al.ActivePeriod {
			x.periods = append(x.periods, [2]int64{int64(p.GetStart()), int64(p.GetEnd())})
		}
		for _, s := range al.InformedEntity {
			if d := s.GetTrip(); d.GetTripId() != "" {
				runs[d.GetTripId()] = append(runs[d.GetTripId()], tripRun{x, d})
				continue
			}
			if s.GetRouteId() != "" {
				x.lines[baseID(s.GetRouteId())] = true
			}
			// Selector fields combine with AND, so a stop always narrows a line down.
			if s.GetStopId() != "" {
				if i, ok := f.stopByID[s.GetStopId()]; ok {
					x.stations[f.Stations[f.Stops[i].Station].ID] = true
				}
			} else if s.GetRouteId() != "" {
				x.routes[baseID(s.GetRouteId())] = true
			}
		}
		out = append(out, x)
	}
	ids := make([]string, 0, len(runs))
	for id := range runs {
		ids = append(ids, id)
	}
	trips, err := a.app.tripsByID(ctx, f, ids)
	if err != nil {
		return err
	}
	exact := f.Version == feedVersion(msg)
	for id, t := range trips {
		for _, r := range runs[id] {
			if day, ok := serviceDay(f, t, r.trip, time.Now(), exact); ok {
				r.alert.trips[tripKey{day, t.JKey}] = true
			}
		}
	}
	a.list.Store(&out)
	a.app.checkLines(ctx)
	return nil
}

// onLine returns the alerts about any of the routes that are active between two moments.
func (a *Alerts) onLine(routes map[string]bool, from, to int64) []Alert {
	out := []Alert{}
	list := a.list.Load()
	if list == nil {
		return out
	}
next:
	for _, x := range *list {
		c := *x
		active := len(x.periods) == 0
		for _, p := range x.periods {
			if !active && p[0] <= to && (p[1] == 0 || from < p[1]) {
				active, c.From, c.To = true, p[0], p[1]
			}
		}
		if !active {
			continue
		}
		for r := range x.lines {
			if routes[r] {
				out = append(out, c)
				continue next
			}
		}
	}
	return out
}

type tripRun struct {
	alert *Alert
	trip  *gtfs.TripDescriptor
}

// matchTrip returns the alerts about one single run, whatever their active period.
func (a *Alerts) matchTrip(k tripKey) []Alert {
	out := []Alert{}
	if list := a.list.Load(); list != nil {
		for _, x := range *list {
			if x.trips[k] {
				out = append(out, *x)
			}
		}
	}
	return out
}

// tripSet returns every run that has an alert of its own.
func (a *Alerts) tripSet() map[tripKey]bool {
	m := map[tripKey]bool{}
	if list := a.list.Load(); list != nil {
		for _, x := range *list {
			for k := range x.trips {
				m[k] = true
			}
		}
	}
	return m
}

// match returns the alerts active at a moment for any of the stations or routes.
func (a *Alerts) match(at int64, stations, routes map[string]bool) []Alert {
	out := []Alert{}
	list := a.list.Load()
	if list == nil {
		return out
	}
	hits := func(have, want map[string]bool) bool {
		if len(have) > len(want) {
			have, want = want, have
		}
		for k := range have {
			if want[k] {
				return true
			}
		}
		return false
	}
	for _, x := range *list {
		c := *x
		active := len(x.periods) == 0
		for _, p := range x.periods {
			if p[0] <= at && (p[1] == 0 || at < p[1]) {
				active, c.From, c.To = true, p[0], p[1]
			}
		}
		if active && (hits(x.stations, stations) || hits(x.routes, routes)) {
			out = append(out, c)
		}
	}
	return out
}
