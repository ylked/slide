package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
)

// The GTFS-RT feed practically never carries platform changes at Swiss stations. The
// journey planner (OJP 2.0) does, so trains are looked up there: whole boards for the
// stations people look at, and single runs for followed trips. Everything is shared
// between users, and the key allows 50 calls a minute and 20,000 a day.
const (
	ojpPerMinute = 40
	ojpPerDay    = 18000
	ojpSlot      = 600                    // boards are asked for from fixed moments, so that they can be shared
	ojpPatience  = 800 * time.Millisecond // how long a first view waits for platforms
)

type quayKey struct {
	Station, Number string
	Time            int64 // scheduled arrival or departure
}

type ojpFetch struct {
	last time.Time // when it was last started
	done chan struct{}
}

type Platforms struct {
	app     *App
	mu      sync.RWMutex
	quays   map[quayKey]string // the actual platform, "" when it is the planned one
	refs    map[tripKey]runRef
	fetches map[string]*ojpFetch
	pause   time.Time // no calls before, after a failure
	minute  int64
	day     int64
	inMin   int
	inDay   int
}

// runRef names a run in the journey planner.
type runRef struct{ Journey, Date, Number string }

func newPlatforms(a *App) *Platforms {
	return &Platforms{app: a, quays: map[quayKey]string{}, refs: map[tripKey]runRef{}, fetches: map[string]*ojpFetch{}}
}

// journeyRef reads field 8 of TripDescriptor, where the Swiss feeds put the journey id.
func journeyRef(d *gtfs.TripDescriptor) string {
	for b := d.ProtoReflect().GetUnknown(); len(b) > 0; {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == 8 && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(b)
			return string(v)
		}
		if n = protowire.ConsumeFieldValue(num, typ, b); n < 0 {
			break
		}
		b = b[n:]
	}
	return ""
}

func (p *Platforms) setRefs(refs map[tripKey]runRef) {
	p.mu.Lock()
	p.refs = refs
	p.mu.Unlock()
}

var closedChan = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// allow counts a call against the limits. Background work leaves half of them to people.
func (p *Platforms) allow(now time.Time, background bool) bool {
	if m := now.Unix() / 60; m != p.minute {
		p.minute, p.inMin = m, 0
	}
	if d := now.Unix() / 86400; d != p.day {
		p.day, p.inDay = d, 0
	}
	share := 1
	if background {
		share = 2
	}
	// The provider's minute slides, so at most half of it may fall on each side of ours.
	if p.inMin >= ojpPerMinute/2/share || p.inDay >= ojpPerDay/share || now.Before(p.pause) {
		return false
	}
	p.inMin++
	p.inDay++
	return true
}

// refresh starts a call unless there was one recently. The channel closes when there is
// something to show, which is at once if an earlier answer exists.
func (p *Platforms) refresh(id string, maxAge time.Duration, background bool, call func(context.Context) error) <-chan struct{} {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.fetches[id]
	if x != nil && now.Sub(x.last) < maxAge {
		return x.done
	}
	if !p.allow(now, background) {
		return closedChan
	}
	first := x == nil
	if first {
		x = &ojpFetch{done: make(chan struct{})}
		p.fetches[id] = x
	}
	x.last = now
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := call(ctx)
		p.mu.Lock()
		defer p.mu.Unlock()
		if err != nil {
			if time.Now().After(p.pause) {
				log.Printf("platforms: %v", err)
			}
			p.pause = time.Now().Add(30 * time.Second)
		}
		if first {
			close(x.done)
		}
	}()
	return x.done
}

// board asks for the platforms of the trains leaving a station from a moment on.
func (p *Platforms) board(f *Feed, station int32, at int64, maxAge time.Duration, background bool) <-chan struct{} {
	s := &f.Stations[station]
	now := time.Now().Unix()
	if p.app.cfg.OJPKey == "" || !slices.Contains(s.Modes, "train") || at < now-3600 || at > now+6*3600 {
		return closedChan
	}
	slot := (at - 300) / ojpSlot * ojpSlot
	id := func(slot int64) string { return fmt.Sprint(s.ID, "|", slot) }
	p.mu.RLock()
	before := p.fetches[id(slot-ojpSlot)]
	p.mu.RUnlock()
	c := p.refresh(id(slot), maxAge, background, func(ctx context.Context) error {
		body, err := p.post(ctx, fmt.Sprintf(`<OJPStopEventRequest><siri:RequestTimestamp>%s</siri:RequestTimestamp><Location><PlaceRef><siri:StopPointRef>%s</siri:StopPointRef><Name><Text>%s</Text></Name></PlaceRef><DepArrTime>%s</DepArrTime></Location><Params><ModeFilter><Exclude>false</Exclude><PtMode>rail</PtMode></ModeFilter><NumberOfResults>100</NumberOfResults><StopEventType>departure</StopEventType><UseRealtimeData>full</UseRealtimeData></Params></OJPStopEventRequest>`,
			ojpTime(time.Now()), escape(s.ID), escape(s.Name), ojpTime(time.Unix(slot, 0))))
		if err != nil {
			return err
		}
		q, err := parseBoard(body, s.ID)
		p.store(q)
		return err
	})
	if before != nil {
		return before.done // it already covers most of this
	}
	return c
}

// run asks for the platforms of one train at all its stops.
func (p *Platforms) run(f *Feed, k tripKey, maxAge time.Duration) <-chan struct{} {
	p.mu.RLock()
	r, ok := p.refs[k]
	p.mu.RUnlock()
	if p.app.cfg.OJPKey == "" || !ok {
		return closedChan
	}
	return p.refresh(r.Journey+"|"+r.Date, maxAge, false, func(ctx context.Context) error {
		body, err := p.post(ctx, fmt.Sprintf(`<OJPTripInfoRequest><siri:RequestTimestamp>%s</siri:RequestTimestamp><JourneyRef>%s</JourneyRef><OperatingDayRef>%s</OperatingDayRef><Params><IncludeCalls>true</IncludeCalls><UseRealtimeData>full</UseRealtimeData></Params></OJPTripInfoRequest>`,
			ojpTime(time.Now()), escape(r.Journey), escape(r.Date)))
		if err != nil {
			return err
		}
		q, err := parseRun(body, r.Number, f)
		p.store(q)
		return err
	})
}

func (p *Platforms) store(q map[quayKey]string) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range q {
		p.quays[k] = v
	}
	if len(p.quays) > 200000 { // far more than a day of normal use
		p.quays = q
	}
	for k := range p.quays {
		if k.Time < now.Unix()-24*3600 {
			delete(p.quays, k)
		}
	}
	for k, x := range p.fetches {
		if now.Sub(x.last) > time.Hour {
			delete(p.fetches, k)
		}
	}
}

// patient waits for a first answer, but not for long: times matter more than platforms.
func patient(ctx context.Context, c <-chan struct{}) {
	select {
	case <-c:
	case <-time.After(ojpPatience):
	case <-ctx.Done():
	}
}

// actual returns where a train really stops, given what was known so far. The last
// result tells whether the journey planner knows this stop of the train at all.
func (p *Platforms) actual(station, number string, sched int64, platform string, changed bool) (string, bool, bool) {
	p.mu.RLock()
	q, known := p.quays[quayKey{station, number, sched}]
	p.mu.RUnlock()
	if q == "" || number == "" {
		return platform, changed, known && number != ""
	}
	return q, changed && q == platform || !samePlatform(platform, q), true
}

func (p *Platforms) fix(d *Departure, station string) {
	if d.Mode == "train" {
		d.Platform, d.Changed, _ = p.actual(station, d.Number, d.Sched, d.Platform, d.Changed)
	}
}

var sectors = regexp.MustCompile(`^(\d+)([A-Z-]*)$`)

// samePlatform tells whether the actual platform only makes the planned one more or
// less precise: "43/44" became "43", or "5" became "5AB".
func samePlatform(planned, actual string) bool {
	if planned == actual || slices.Contains(strings.Split(planned, "/"), actual) {
		return true
	}
	x, y := sectors.FindStringSubmatch(planned), sectors.FindStringSubmatch(actual)
	return x != nil && y != nil && x[1] == y[1] && (x[2] == "" || y[2] == "")
}

func ojpTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func escape(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (p *Platforms) post(ctx context.Context, request string) ([]byte, error) {
	body := `<?xml version="1.0" encoding="UTF-8"?><OJP xmlns="http://www.vdv.de/ojp" xmlns:siri="http://www.siri.org.uk/siri" version="2.0"><OJPRequest><siri:ServiceRequest><siri:RequestTimestamp>` +
		ojpTime(time.Now()) + `</siri:RequestTimestamp><siri:RequestorRef>departure-board</siri:RequestorRef>` + request + `</siri:ServiceRequest></OJPRequest></OJP>`
	req, err := http.NewRequestWithContext(ctx, "POST", p.app.cfg.OJPURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.app.cfg.OJPKey)
	req.Header.Set("Content-Type", "application/xml")
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", "departure-board/1.0")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var in io.Reader = res.Body
	if res.Header.Get("Content-Encoding") == "gzip" {
		if in, err = gzip.NewReader(in); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(in, 16<<20))
	if err == nil && res.StatusCode != 200 {
		err = fmt.Errorf("HTTP %d: %.200s", res.StatusCode, b)
	}
	return b, err
}

type ojpCall struct {
	Stop   string `xml:"StopPointRef"`
	Actual string `xml:"EstimatedQuay>Text"`
	Arr    string `xml:"ServiceArrival>TimetabledTime"`
	Dep    string `xml:"ServiceDeparture>TimetabledTime"`
}

func (c *ojpCall) add(out map[quayKey]string, station, number string) {
	for _, s := range []string{c.Arr, c.Dep} {
		if t, err := time.Parse(time.RFC3339, s); err == nil && number != "" {
			out[quayKey{station, number, t.Unix()}] = strings.TrimSpace(c.Actual)
		}
	}
}

// elements decodes every element with one of the names, wherever it is.
func elements(body []byte, fn func(d *xml.Decoder, e *xml.StartElement) error, names ...string) error {
	d := xml.NewDecoder(bytes.NewReader(body))
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if e, ok := t.(xml.StartElement); ok && slices.Contains(names, e.Name.Local) {
			if err := fn(d, &e); err != nil {
				return err
			}
		}
	}
}

func parseBoard(body []byte, station string) (map[quayKey]string, error) {
	out := map[quayKey]string{}
	return out, elements(body, func(d *xml.Decoder, e *xml.StartElement) error {
		var x struct {
			Call   ojpCall `xml:"ThisCall>CallAtStop"`
			Number string  `xml:"Service>TrainNumber"`
		}
		err := d.DecodeElement(&x, e)
		x.Call.add(out, station, x.Number)
		return err
	}, "StopEvent")
}

func parseRun(body []byte, number string, f *Feed) (map[quayKey]string, error) {
	out := map[quayKey]string{}
	return out, elements(body, func(d *xml.Decoder, e *xml.StartElement) error {
		var c ojpCall
		err := d.DecodeElement(&c, e)
		if s := stationOfStop(f, c.Stop); s != "" {
			c.add(out, s, number)
		}
		return err
	}, "CallAtStop", "PreviousCall", "OnwardCall")
}

// stationOfStop finds the station of a platform, which the timetable may not list:
// ch:1:sloid:7000:0:1752 is at 8507000.
func stationOfStop(f *Feed, id string) string {
	if i, ok := f.stopByID[id]; ok {
		return f.Stations[f.Stops[i].Station].ID
	}
	rest, ok := strings.CutPrefix(id, "ch:1:sloid:")
	if !ok {
		return ""
	}
	n, _, _ := strings.Cut(rest, ":")
	if len(n) > 5 {
		return ""
	}
	return "85" + strings.Repeat("0", 5-len(n)) + n
}
