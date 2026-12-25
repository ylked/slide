package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func delayed(s int64) *int64 { return &s }

func TestFollowEvents(t *testing.T) {
	const dep = int64(1_800_000_000)
	f := &followTrip{Line: "IR 15", Mode: "train", Head: "Luzern", Name: "Lausanne", Lead: 10}
	v := func(delay int64) *followed {
		return &followed{key: tripKey{1, 2}, sched: dep, est: dep + delay, delay: delayed(delay), platform: "5", alight: dep + 3000 + delay, alightName: "Bern"}
	}
	step := func(what string, x *followed, now int64, want event) {
		t.Helper()
		if got := evaluate(f, x, now); got != want {
			t.Errorf("%s: got %d, want %d", what, got, want)
		}
	}
	step("long before", v(0), dep-3600, evNone)
	step("small delay", v(120), dep-3000, evNone)
	step("big delay", v(300), dep-2900, evDelay)
	step("same delay", v(300), dep-2800, evNone)
	step("reminder follows the delay", v(300), dep-600, evNone)
	step("reminder", v(300), dep-300, evReminder)
	step("reminder once", v(300), dep-270, evNone)
	moved := v(300)
	moved.platform, moved.changed = "7", true
	step("platform", moved, dep-200, evPlatform)
	step("platform once", moved, dep-170, evNone)
	off := v(300)
	off.off = true
	step("canceled", off, dep-100, evCanceled)
	step("canceled once", off, dep-70, evNone)
	step("restored", moved, dep-40, evRestored)
	step("riding", moved, dep+1000, evNone)
	step("get off", moved, dep+3300-90, evAlight)
	step("get off once", moved, dep+3300-60, evNone)
	next := v(0)
	next.key.Day = 8
	step("next week reminds again", next, dep-600, evReminder)
}

func TestReminderNote(t *testing.T) {
	f := &followTrip{Line: "21", Mode: "bus", Head: "Blécherette", Name: "Ours"}
	v := &followed{sched: 10_000, est: 10_000}
	for walk, want := range map[int64]string{0: "Leaves in 15 min", 420: "Leave in 8 min (7 min on foot). Leaves at "} {
		if got := followNote(f, v, evReminder, 9_100, walk)("en").Body; !strings.HasPrefix(got, want) {
			t.Errorf("walk of %d s: %q", walk, got)
		}
	}
}

func TestFollowWeekdays(t *testing.T) {
	wed := dayOf(at("2026-12-23 12:00"))
	f := &followTrip{Weekdays: 1 << 2, Dep: 8 * 3600}
	if !f.on(wed) || f.on(wed-1) || f.on(wed+1) {
		t.Error("Wednesday morning")
	}
	f.Dep = 24*3600 + 1800 // 00:30 on Wednesday belongs to Tuesday's service
	if !f.on(wed-1) || f.on(wed) {
		t.Error("Wednesday after midnight")
	}
}

func TestPushEndpoints(t *testing.T) {
	for s, want := range map[string]bool{
		"https://web.push.apple.com/abc": true, "https://fcm.googleapis.com/fcm/send/x": true,
		"http://web.push.apple.com/abc": false, "https://web.push.apple.com.evil.test/": false,
		"https://localhost/": false, "https://a@web.push.apple.com/": false, "https://web.push.apple.com:22/": false, "https://evilpush.apple.com/": false,
	} {
		if validEndpoint(s) != want {
			t.Errorf("%s: want %v", s, want)
		}
	}
}

// Sends real encrypted notifications to a fake push service. Needs TEST_DATABASE_URL.
func TestPushAndLines(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got := make(chan *http.Request, 10)
	var status atomic.Int32
	status.Store(http.StatusCreated)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	a := &App{db: db, cfg: Config{PublicURL: "https://slide.example"}}
	a.push = &Push{app: a}
	if err := a.push.setup(ctx); err != nil {
		t.Fatal(err)
	}
	first := a.push.public
	if err := a.push.setup(ctx); err != nil || a.push.public != first {
		t.Fatal("keys must stay the same", err)
	}
	a.push.client = srv.Client()
	var user int64
	if err := db.QueryRow(ctx, `INSERT INTO users (sub, name, email) VALUES ('push-test', 'x', '') ON CONFLICT (sub) DO UPDATE SET name='x' RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	defer db.Exec(ctx, `DELETE FROM users WHERE id=$1`, user)
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	b64 := base64.RawURLEncoding.EncodeToString
	if _, err := db.Exec(ctx, `INSERT INTO push_subs (endpoint, user_id, p256dh, auth, lang) VALUES ($1,$2,$3,$4,'fr')`,
		srv.URL+"/x", user, b64(key.PublicKey().Bytes()), b64(make([]byte, 16))); err != nil {
		t.Fatal(err)
	}
	note := func(string) Note { return Note{Title: "x"} }
	if n, err := a.push.send(ctx, user, time.Minute, note); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if r := <-got; !strings.HasPrefix(r.Header.Get("Authorization"), "vapid ") || r.Header.Get("Content-Encoding") != "aes128gcm" {
		t.Error("bad push request", r.Header)
	}

	// A disruption is announced once, even when the message comes back under a new id.
	if _, err := db.Exec(ctx, `UPDATE users SET quiet=false WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO follow_lines (user_id, station, name, line, mode, routes) VALUES ($1,'s','S','9','tram','{91-9-j}')`, user); err != nil {
		t.Fatal(err)
	}
	a.alerts = &Alerts{app: a}
	count := func(id, text string) int {
		list := []*Alert{{ID: id, Header: map[string]string{"de": text}, lines: map[string]bool{"91-9-j": true}}}
		a.alerts.list.Store(&list)
		a.checkLines(ctx)
		time.Sleep(300 * time.Millisecond)
		n := len(got)
		for range n {
			<-got
		}
		return n
	}
	for i, c := range []struct {
		id, text string
		want     int
	}{{"1", "Unterbruch", 1}, {"1", "Unterbruch", 0}, {"2", "Unterbruch", 0}, {"1", "Unterbruch bis 9", 0}, {"3", "Neu", 1}} {
		if n := count(c.id, c.text); n != c.want {
			t.Errorf("message %d: %d notifications, want %d", i, n, c.want)
		}
	}

	// A journey of two rides: 10 minutes to change at Bern, of which 5 are needed.
	leg := func(chain string, day int32) *followTrip {
		x := &followTrip{User: user, Station: "8507000", Name: "Bern", Line: "IC 8", Alight: "8503000", Chain: chain, Walk: 300, Day: day}
		if err := db.QueryRow(ctx, `INSERT INTO follow_trips (user_id, station, name, line, mode, head, dep, weekdays, lead, alight, day, jkey, chain, walk)
			VALUES ($1,$2,$3,$4,'train','',0,0,0,$5,$6,0,$7,$8) RETURNING id`, user, x.Station, x.Name, x.Line, x.Alight, day, chain, x.Walk).Scan(&x.ID); err != nil {
			t.Fatal(err)
		}
		return x
	}
	one, two := leg("c", 1), leg("c", 2)
	const start = int64(1_800_000_000)
	for i, c := range []struct {
		late int64
		want int
		is   string
	}{{0, 0, ""}, {120, 0, ""}, {420, 1, "tight"}, {430, 0, "tight"}, {590, 1, "missed"}, {900, 0, "missed"}, {400, 0, "tight"}, {900, 1, "missed"}, {0, 1, ""}} {
		// Read again each time, as the state has to survive in the database.
		list, err := a.followTrips(ctx, `WHERE user_id=$1`, user)
		if err != nil || len(list) != 2 {
			t.Fatal(len(list), err)
		}
		for _, x := range list {
			if x.ID == one.ID {
				x.now = &followed{sched: start, est: start + c.late, alightSched: start + 3600, alight: start + 3600 + c.late}
			} else {
				x.now = &followed{sched: start + 4200, est: start + 4200}
			}
		}
		a.checkChanges(ctx, nil, list, start+600)
		time.Sleep(200 * time.Millisecond)
		n := len(got)
		for range n {
			<-got
		}
		var is string
		db.QueryRow(ctx, `SELECT coalesce(state->>'change','') FROM follow_trips WHERE id=$1`, two.ID).Scan(&is)
		if n != c.want || is != c.is {
			t.Errorf("change %d: %d notifications and %q, want %d and %q", i, n, is, c.want, c.is)
		}
	}
	// The rides stay together until the last one is over.
	if _, err := db.Exec(ctx, `INSERT INTO journeys VALUES ('c',$1,'A','s:1','B','s:2',0,0), ('gone',$1,'A','s:1','B','s:2',0,0)`, user); err != nil {
		t.Fatal(err)
	}
	for _, over := range []bool{false, true} {
		list, _ := a.followTrips(ctx, `WHERE user_id=$1`, user)
		for _, x := range list {
			if x.ID == one.ID || over {
				a.forget(ctx, x)
			}
		}
		if err := a.endJourneys(ctx, list); err != nil {
			t.Fatal(err)
		}
		list, _ = a.followTrips(ctx, `WHERE user_id=$1`, user)
		js, err := a.journeys(ctx, user)
		if want := map[bool]int{false: 1}[over]; err != nil || len(js) != want || len(list) != 2*want {
			t.Errorf("over %v: %d rides, %v, %v", over, len(list), js, err)
		}
	}
	two.now = &followed{sched: start + 4200, est: start + 4200}
	if n := changeNote(two, "missed", -60)("en"); n.URL != "/#/j/c" || !strings.Contains(n.Body, "miss the IC 8 at") {
		t.Error(n)
	}
	if n := changeNote(two, "tight", 185)("fr"); !strings.HasSuffix(n.Body, ": 3 min.") {
		t.Error(n)
	}

	status.Store(http.StatusGone)
	a.push.send(ctx, user, time.Minute, note)
	<-got
	var left int
	db.QueryRow(ctx, `SELECT count(*) FROM push_subs WHERE user_id=$1`, user).Scan(&left)
	if left != 0 {
		t.Error("a dead phone must be forgotten")
	}
}

func TestRide(t *testing.T) {
	f := &Feed{Stations: []Station{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}, {ID: "c", Name: "C"}, {ID: "d", Name: "D"}},
		Stops: []Stop{{Station: 0}, {Station: 1}, {Station: 2, Platform: "1"}, {Station: 3}}}
	trip := &Trip{Stops: []StopTime{{Stop: 0, Dep: 0}, {Stop: 1, Arr: 60, Dep: 60}, {Stop: 2, Arr: 120, Dep: 120}, {Stop: 3, Arr: 180}}}
	if goesTo(f, trip.Stops, 0, 2) != 2 || goesTo(f, trip.Stops, 2, 1) != -1 || goesTo(f, trip.Stops, 2, 2) != -1 {
		t.Error("only stops after boarding count")
	}
	base := dayBase(20000)
	v := &followed{key: tripKey{Day: 20000}, to: 2, alight: base + 150, end: base + 210,
		live: &Live{Arr: []int16{0, 30, 30, 30}, Skip: []int{1}, Plat: map[int]string{2: "4"}}}
	x, stops := v.ride(f, trip)
	if x.Name != "C" || x.Est != base+150 || *x.Delay != 30 || x.Platform != "4" || !x.Changed || x.Terminus || v.arrived() != base+150 {
		t.Errorf("arrival %+v", x)
	}
	if len(stops) != 1 || stops[0].Name != "C" {
		t.Errorf("a skipped stop is not ahead: %v", stops)
	}
	v.to, v.alight, v.live = 3, 0, nil
	if x, stops = v.ride(f, trip); x.Name != "D" || !x.Terminus || x.Delay != nil || len(stops) != 3 || v.arrived() != base+210 {
		t.Errorf("without a chosen stop: %+v %v", x, stops)
	}
}
