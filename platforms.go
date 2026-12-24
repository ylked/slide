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

// quay is what the journey planner says about a train at a stop.
type quay struct {
	Actual string // platform, "" when it is the planned one
	Load   int    // how full it leaves in 2nd class, 1 to 3, or 0 if unknown
	Side   string // where the doors open, "left" or "right"
}

type ojpFetch struct {
	last time.Time // when it was last started
	done chan struct{}
}

type Platforms struct {
	app      *App
	mu       sync.RWMutex
	quays    map[quayKey]quay
	services map[string][]string // of a run: restaurant, quiet zone and so on
	refs     map[tripKey]runRef
	fetches  map[string]*ojpFetch
	pause    time.Time // no calls before, after a failure
	minute   int64
	day      int64
	inMin    int
	inDay    int
}

// runRef names a run in the journey planner.
type runRef struct{ Journey, Date, Number string }

func newPlatforms(a *App) *Platforms {
	return &Platforms{app: a, quays: map[quayKey]quay{}, services: map[string][]string{}, refs: map[tripKey]runRef{}, fetches: map[string]*ojpFetch{}}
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
func (p *Platforms) run(f *Feed, k tripKey, maxAge time.Duration, background bool) <-chan struct{} {
	p.mu.RLock()
	r, ok := p.refs[k]
	p.mu.RUnlock()
	if p.app.cfg.OJPKey == "" || !ok {
		return closedChan
	}
	id := r.Journey + "|" + r.Date
	return p.refresh(id, maxAge, background, func(ctx context.Context) error {
		body, err := p.post(ctx, fmt.Sprintf(`<OJPTripInfoRequest><siri:RequestTimestamp>%s</siri:RequestTimestamp><JourneyRef>%s</JourneyRef><OperatingDayRef>%s</OperatingDayRef><Params><IncludeCalls>true</IncludeCalls><IncludeService>true</IncludeService><UseRealtimeData>full</UseRealtimeData></Params></OJPTripInfoRequest>`,
			ojpTime(time.Now()), escape(r.Journey), escape(r.Date)))
		if err != nil {
			return err
		}
		q, services, err := parseRun(body, r.Number, f)
		p.store(q)
		if len(services) > 0 {
			p.mu.Lock()
			p.services[id] = services
			p.mu.Unlock()
		}
		return err
	})
}

func (p *Platforms) store(q map[quayKey]quay) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range q {
		if old := p.quays[k]; v.Side == "" { // only journeys have it
			v.Side = old.Side
		}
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
			delete(p.services, k)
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
	if q.Actual == "" || number == "" {
		return platform, changed, known && number != ""
	}
	return q.Actual, changed && q.Actual == platform || !samePlatform(platform, q.Actual), true
}

func (p *Platforms) at(station, number string, sched int64) quay {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.quays[quayKey{station, number, sched}]
}

// onBoard lists the services of a run, as codes of the national timetable.
func (p *Platforms) onBoard(k tripKey) []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	r := p.refs[k]
	return p.services[r.Journey+"|"+r.Date]
}

func (p *Platforms) fix(d *Departure, station string) {
	if d.Mode == "train" {
		d.Platform, d.Changed, _ = p.actual(station, d.Number, d.Sched, d.Platform, d.Changed)
		d.Load = p.at(station, d.Number, d.Sched).Load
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
	Stop    string `xml:"StopPointRef"`
	Name    string `xml:"StopPointName>Text"`
	Planned string `xml:"PlannedQuay>Text"`
	Actual  string `xml:"EstimatedQuay>Text"`
	Arr     string `xml:"ServiceArrival>TimetabledTime"`
	ArrEst  string `xml:"ServiceArrival>EstimatedTime"`
	Dep     string `xml:"ServiceDeparture>TimetabledTime"`
	DepEst  string `xml:"ServiceDeparture>EstimatedTime"`
	Seats   []struct {
		Class string `xml:"FareClass"`
		Level string `xml:"OccupancyLevel"`
	} `xml:"ExpectedDepartureOccupancy"`
	Notes []ojpNote `xml:"Attribute"`
}

type ojpNote struct {
	Text string `xml:"UserText>Text"`
	Code string
}

func (c *ojpCall) load() int {
	for _, s := range c.Seats {
		if strings.TrimSpace(s.Class) == "secondClass" {
			switch strings.TrimSpace(s.Level) {
			case "empty", "manySeatsAvailable":
				return 1
			case "fewSeatsAvailable":
				return 2
			case "standingRoomOnly", "standingAvailable", "crushedStandingRoomOnly", "full", "notAcceptingPassengers":
				return 3
			}
		}
	}
	return 0
}

func (c *ojpCall) side() string {
	for _, n := range c.Notes {
		switch n.Text {
		case "Aussteigeseite: Links":
			return "left"
		case "Aussteigeseite: Rechts":
			return "right"
		}
	}
	return ""
}

func (c *ojpCall) add(out map[quayKey]quay, station, number string) {
	for _, s := range []string{c.Arr, c.Dep} {
		if t, err := time.Parse(time.RFC3339, s); err == nil && number != "" {
			out[quayKey{station, number, t.Unix()}] = quay{strings.TrimSpace(c.Actual), c.load(), c.side()}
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

func parseBoard(body []byte, station string) (map[quayKey]quay, error) {
	out := map[quayKey]quay{}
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

func parseRun(body []byte, number string, f *Feed) (map[quayKey]quay, []string, error) {
	out := map[quayKey]quay{}
	var services []string
	err := elements(body, func(d *xml.Decoder, e *xml.StartElement) error {
		if e.Name.Local == "Service" {
			var x struct {
				Notes []ojpNote `xml:"Attribute"`
			}
			err := d.DecodeElement(&x, e)
			for _, n := range x.Notes {
				if c, ok := strings.CutPrefix(n.Code, "A_"); ok && !slices.Contains(services, strings.Trim(c, "_")) {
					services = append(services, strings.Trim(c, "_"))
				}
			}
			return err
		}
		var c ojpCall
		err := d.DecodeElement(&c, e)
		if s := stationOfStop(f, c.Stop); s != "" {
			c.add(out, s, number)
		}
		return err
	}, "PreviousCall", "OnwardCall", "Service")
	return out, services, err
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
