package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSamePlatform(t *testing.T) {
	for _, x := range []struct {
		planned, actual string
		same            bool
	}{{"12", "13", false}, {"43/44", "43", true}, {"43/44", "33", false}, {"5", "5AB", true}, {"5A-C", "5", true}, {"13AB", "13D-F", false}, {"", "4", false}, {"7", "7", true}} {
		if samePlatform(x.planned, x.actual) != x.same {
			t.Errorf("%q and %q", x.planned, x.actual)
		}
	}
}

const ojpBoard = `<?xml version="1.0"?><OJP xmlns:siri="http://www.siri.org.uk/siri" xmlns="http://www.vdv.de/ojp"><OJPResponse>
<StopEvent><ThisCall><CallAtStop><siri:StopPointRef>ch:1:sloid:3000:7:13</siri:StopPointRef><PlannedQuay><Text xml:lang="de">12</Text></PlannedQuay><EstimatedQuay><Text xml:lang="de">13</Text></EstimatedQuay>
<ServiceDeparture><TimetabledTime>2026-12-24T10:08:00Z</TimetabledTime><EstimatedTime>2026-12-24T10:09:24Z</EstimatedTime></ServiceDeparture></CallAtStop></ThisCall><Service><TrainNumber>3265</TrainNumber></Service></StopEvent>
<StopEvent><ThisCall><CallAtStop><PlannedQuay><Text>16</Text></PlannedQuay><ServiceDeparture><TimetabledTime>2026-12-24T10:08:00Z</TimetabledTime></ServiceDeparture></CallAtStop></ThisCall><Service><TrainNumber>2264</TrainNumber></Service></StopEvent>
</OJPResponse></OJP>`

const ojpRun = `<OJP xmlns:siri="http://www.siri.org.uk/siri" xmlns="http://www.vdv.de/ojp"><TripInfoResult>
<PreviousCall><siri:StopPointRef>ch:1:sloid:1026:2:4</siri:StopPointRef><ServiceDeparture><TimetabledTime>2026-12-24T08:25:00Z</TimetabledTime></ServiceDeparture></PreviousCall>
<OnwardCall><siri:StopPointRef>ch:1:sloid:7000:0:1752</siri:StopPointRef><EstimatedQuay><Text>5</Text></EstimatedQuay><ServiceArrival><TimetabledTime>2026-12-24T10:27:00Z</TimetabledTime></ServiceArrival><ServiceDeparture><TimetabledTime>2026-12-24T10:31:00Z</TimetabledTime></ServiceDeparture></OnwardCall>
</TripInfoResult></OJP>`

func TestPlatforms(t *testing.T) {
	a := newApp(Config{}, nil)
	p := a.plat
	q, err := parseBoard([]byte(ojpBoard), "8503000")
	if err != nil || len(q) != 2 {
		t.Fatal(q, err)
	}
	p.store(q)
	p.quays[quayKey{"8503000", "3265", at("2026-12-24 11:08").Unix()}] = quay{Actual: "13"} // may be older than a day when this runs
	p.quays[quayKey{"8503000", "2264", at("2026-12-24 11:08").Unix()}] = quay{}
	sched := at("2026-12-24 11:08").Unix()
	d := Departure{Mode: "train", Number: "3265", Platform: "12", Sched: sched}
	if p.fix(&d, "8503000"); d.Platform != "13" || !d.Changed {
		t.Errorf("changed platform: %+v", d)
	}
	if x, changed, known := p.actual("8503000", "2264", sched, "16", false); x != "16" || changed || !known {
		t.Error("planned platform", x, changed, known)
	}
	if x, changed, known := p.actual("8503000", "9999", sched, "3", true); x != "3" || !changed || known {
		t.Error("an unknown train keeps what the feed said", x, changed, known)
	}
	r, _, err := parseRun([]byte(ojpRun), "715", &Feed{})
	if err != nil || len(r) != 3 || r[quayKey{"8507000", "715", at("2026-12-24 11:27").Unix()}].Actual != "5" || r[quayKey{"8507000", "715", at("2026-12-24 11:31").Unix()}].Actual != "5" {
		t.Error(r, err)
	}
}

// However many people look, the provider sees few calls.
func TestPlatformCallsAreShared(t *testing.T) {
	var calls atomic.Int32
	status := atomic.Int32{}
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "A &amp; B") || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("request %s", b)
		}
		w.WriteHeader(int(status.Load()))
		io.WriteString(w, ojpBoard)
	}))
	defer srv.Close()
	a := newApp(Config{OJPKey: "k", OJPURL: srv.URL}, nil)
	f := &Feed{Stations: []Station{{ID: "8503000", Name: "A & B", Modes: []string{"train"}}, {ID: "2", Name: "bus stop", Modes: []string{"bus"}}}}
	now := time.Now().Unix()
	for range 50 {
		patient(context.Background(), a.plat.board(f, 0, now, time.Minute, false))
		patient(context.Background(), a.plat.board(f, 1, now, time.Minute, false))
	}
	if calls.Load() != 1 {
		t.Errorf("%d calls", calls.Load())
	}
	for i := range 100 { // even distinct requests stay under the limit
		a.plat.board(f, 0, now+int64(i)*ojpSlot/6, time.Nanosecond, i%2 == 0)
	}
	time.Sleep(200 * time.Millisecond)
	if n := calls.Load(); n > ojpPerMinute {
		t.Errorf("%d calls in a minute", n)
	}
	status.Store(429)
	b := newApp(a.cfg, nil).plat
	n := calls.Load()
	patient(context.Background(), b.board(f, 0, now, time.Nanosecond, false))
	time.Sleep(50 * time.Millisecond)
	b.board(f, 0, now, time.Nanosecond, false)
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != n+1 {
		t.Error("no calls right after a refusal")
	}
}

func TestPlatformBackToPlanned(t *testing.T) {
	const dep = int64(1_800_000_000)
	f := &followTrip{Mode: "train"}
	v := func(platform string, changed, planned bool) *followed {
		return &followed{key: tripKey{1, 2}, sched: dep, est: dep, platform: platform, changed: changed, planned: planned}
	}
	for i, x := range []struct {
		v    *followed
		want event
	}{{v("12", false, true), evNone}, {v("13", true, false), evPlatform}, {v("13", true, false), evNone}, {v("12", false, false), evNone},
		{v("13", true, false), evNone}, {v("12", false, true), evPlatform}, {v("12", false, true), evNone}, {v("13", true, false), evPlatform}} {
		if got := evaluate(f, x.v, dep-600); got != x.want {
			t.Errorf("step %d: got %d, want %d", i, got, x.want)
		}
	}
}
