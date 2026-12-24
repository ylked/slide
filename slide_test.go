package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	gtfs "github.com/MobilityData/gtfs-realtime-bindings/golang/gtfs"
	"google.golang.org/protobuf/proto"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, zurich)
	if err != nil {
		panic(err)
	}
	return t
}

func TestDayBaseAcrossDST(t *testing.T) {
	for _, c := range []struct{ day, want string }{
		{"2027-01-13 05:00", "2027-01-13 08:00"}, {"2027-03-28 05:00", "2027-03-28 08:00"}, {"2027-10-31 05:00", "2027-10-31 08:00"},
	} {
		if got := dayBase(dayOf(at(c.day))) + 8*3600; got != at(c.want).Unix() {
			t.Errorf("08:00 on %s is %s", c.day, time.Unix(got, 0).In(zurich))
		}
	}
}

func TestTimetableYear(t *testing.T) {
	for s, want := range map[string]int{"2026-12-12 23:59": 2026, "2026-12-13 00:00": 2027, "2026-12-23 12:00": 2027, "2027-06-01 12:00": 2027, "2027-12-11 12:00": 2027, "2027-12-12 00:00": 2028} {
		if got := timetableYear(at(s)); got != want {
			t.Errorf("%s: %d, want %d", s, got, want)
		}
	}
}

func TestStopPacking(t *testing.T) {
	in := []StopTime{{1, 70000, 100, 160}, {2, 3, 90000, 90000}, {9, 0, 90060, 90061}}
	if got := unpackStops(packStops(in)); fmt.Sprint(got) != fmt.Sprint(in) {
		t.Errorf("got %v", got)
	}
}

// A four-stop trip leaving at `first`, ten minutes between stops.
func sample(first int32) (*Feed, *Trip, int32) {
	day := dayOf(at("2027-01-13 12:00"))
	f := &Feed{Start: day - 10, End: day + 10, services: [][]byte{{0, 0b100, 0}}, stopByID: map[string]int32{}} // only `day` is active
	tr := &Trip{}
	for i := int32(0); i < 4; i++ {
		f.Stations = append(f.Stations, Station{ID: fmt.Sprint(i)})
		f.Stops = append(f.Stops, Stop{Station: i, Platform: "1"})
		f.stopByID[fmt.Sprint("s", i)] = i
		tr.Stops = append(tr.Stops, StopTime{i + 1, i, first + i*600, first + i*600})
	}
	f.Stops = append(f.Stops, Stop{Station: 2, Platform: "7"}) // another platform at the third stop
	f.stopByID["s2b"] = 4
	return f, tr, day
}

func update(seq uint32, stop string, delay int32) *gtfs.TripUpdate_StopTimeUpdate {
	return &gtfs.TripUpdate_StopTimeUpdate{StopSequence: &seq, StopId: &stop, Departure: &gtfs.TripUpdate_StopTimeEvent{Delay: &delay}}
}

func TestDelays(t *testing.T) {
	f, tr, day := sample(12 * 3600)
	base := dayBase(day) + 12*3600
	tu := func(u ...*gtfs.TripUpdate_StopTimeUpdate) *gtfs.TripUpdate {
		return &gtfs.TripUpdate{Trip: &gtfs.TripDescriptor{}, StopTimeUpdate: u}
	}
	l := buildLive(f, tr, day, tu(update(1, "s0", 60)), nil, base-600)
	if fmt.Sprint(l.Dep) != "[60 60 60 60]" {
		t.Fatalf("a delay at the first stop must reach all others: %v", l.Dep)
	}
	// 15 min in, the bus has passed stop 2 and picks up a larger delay reported only at stop 1.
	l2 := buildLive(f, tr, day, tu(update(1, "s0", 300)), l, base+900)
	if fmt.Sprint(l2.Dep) != "[300 60 300 300]" {
		t.Fatalf("passed stops keep their delay unless corrected: %v", l2.Dep)
	}
	// An explicit correction of a passed stop wins.
	l3 := buildLive(f, tr, day, tu(update(1, "s0", 60), update(2, "s1", 200)), l2, base+960)
	if fmt.Sprint(l3.Dep) != "[60 200 200 200]" {
		t.Fatalf("explicit correction ignored: %v", l3.Dep)
	}
	// Platform change and skipped stop.
	skip := update(2, "s1", 0)
	skip.ScheduleRelationship = gtfs.TripUpdate_StopTimeUpdate_SKIPPED.Enum()
	l4 := buildLive(f, tr, day, tu(update(1, "s0", 60), skip, update(3, "s2b", 90)), nil, base)
	if l4.Plat[2] != "7" || fmt.Sprint(l4.Skip) != "[1]" || l4.Dep[3] != 90 {
		t.Fatalf("%+v", l4)
	}
	// Cancellation keeps what was recorded.
	c := tu()
	c.Trip.ScheduleRelationship = gtfs.TripDescriptor_CANCELED.Enum()
	if l5 := buildLive(f, tr, day, c, l3, base); !l5.Canceled || l5.Dep[1] != 200 {
		t.Fatalf("%+v", l5)
	}
}

func TestServiceDayAfterMidnight(t *testing.T) {
	f, tr, day := sample(24*3600 + 47*60) // 00:47, counted as 24:47 of the previous day
	next := time.Unix(int64(day+1)*86400, 0).UTC().Format("20060102")
	same := time.Unix(int64(day)*86400, 0).UTC().Format("20060102")
	for _, c := range []struct {
		start, date string
		ok          bool
	}{{"00:47:00", next, true}, {"24:47:00", same, true}, {"24:47:00", next, true}, {"09:00:00", next, false}, {"", next, true}} {
		d := &gtfs.TripDescriptor{StartDate: proto.String(c.date)}
		if c.start != "" {
			d.StartTime = proto.String(c.start)
		}
		got, ok := serviceDay(f, tr, d, at("2027-01-14 00:30"), true)
		if ok != c.ok || ok && got != day {
			t.Errorf("%s on %s: day %d %v, want %d %v", c.start, c.date, got, ok, day, c.ok)
		}
	}
}

func TestSearch(t *testing.T) {
	f := &Feed{}
	for n, w := range map[string]int64{"Genève": 100, "Genève, Bel-Air": 900, "Lausanne, gare": 500, "Zürich HB": 9000, "Unserved Genève": 0} {
		f.Stations = append(f.Stations, Station{Name: n, Weight: w, norm: " " + normalize(n)})
	}
	for q, want := range map[string]string{"geneve": "Genève", "GENEVE bel": "Genève, Bel-Air", "gare laus": "Lausanne, gare", "zuri": "Zürich HB"} {
		h := f.search(q, nil, nil, 5)
		if len(h) == 0 || f.Stations[h[0].idx].Name != want {
			t.Errorf("%q: %v", q, h)
		}
	}
	if len(f.search("xyz", nil, nil, 5)) != 0 {
		t.Error("unexpected match")
	}
}

// Full sign-in against a fake provider. Needs TEST_DATABASE_URL.
func TestLogin(t *testing.T) {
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
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	b64 := base64.RawURLEncoding.EncodeToString
	var challenge, nonce, issuer string
	idp := http.NewServeMux()
	idp.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	idp.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k", "n": b64(key.N.Bytes()), "e": "AQAB"}}})
	})
	idp.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		challenge, nonce = q.Get("code_challenge"), q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=c&state="+url.QueryEscape(q.Get("state")), 302)
	})
	idp.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		h := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if b64(h[:]) != challenge {
			http.Error(w, "pkce", 400)
			return
		}
		claims, _ := json.Marshal(map[string]any{"iss": issuer, "aud": "cid", "sub": "u1", "name": "Ada", "email": "ada@example.invalid", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()})
		p := b64([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + b64(claims)
		sum := sha256.Sum256([]byte(p))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		writeJSON(w, map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": p + "." + b64(sig)})
	})
	is := httptest.NewServer(idp)
	defer is.Close()
	issuer = is.URL

	var h http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	defer srv.Close()
	h = newApp(Config{PublicURL: srv.URL, Issuer: issuer, ClientID: "cid", ClientSecret: "s", Secret: []byte(strings.Repeat("x", 32)), History: time.Hour}, db).routes()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	code := func(method, path, origin string) int {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("[]"))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	want := func(what string, got, exp int) {
		t.Helper()
		if got != exp {
			t.Errorf("%s: %d, want %d", what, got, exp)
		}
	}
	want("before login", code("GET", "/api/me", ""), 401)
	res, err := c.Get(srv.URL + "/auth/callback?code=c&state=forged")
	if err != nil || res.Request.URL.Query().Get("login") != "expired" {
		t.Errorf("forged state accepted: %v %v", res.Request.URL, err)
	}
	want("login", code("GET", "/auth/login", ""), 200)
	want("after login", code("GET", "/api/me", ""), 200)
	for share, to := range map[string]string{"AAAAAAAAAAAAAAAAAAAA-_": "/s/AAAAAAAAAAAAAAAAAAAA-_", "//evil.example/aaaaaaaa": "/", "../../../../../../aaaa": "/"} {
		if res, err := c.Get(srv.URL + "/auth/login?share=" + url.QueryEscape(share)); err != nil || res.Request.URL.String() != srv.URL+to {
			t.Errorf("after signing in from %q: %v, want %s", share, res.Request.URL, to)
		}
	}
	want("own origin", code("PUT", "/api/favorites/order", srv.URL), 204)
	want("other origin", code("PUT", "/api/favorites/order", "https://evil.example"), 403)
	want("no origin", code("PUT", "/api/favorites/order", ""), 403)
	want("logout", code("POST", "/auth/logout", srv.URL), 204)
	want("after logout", code("GET", "/api/me", ""), 401)
}

func TestLooks(t *testing.T) {
	for _, c := range []struct {
		r    Route
		want Look
	}{
		{Route{ID: "91-1-X-j27-1", Line: "IC1", Mode: "train", AgencyID: "11"}, Look{Logo: "ic-1"}},
		{Route{ID: "x", Line: "RE33", Mode: "train", AgencyID: "11"}, Look{Logo: "re-33"}},
		{Route{ID: "x", Line: "S99", Mode: "train", AgencyID: "none"}, Look{Logo: "s-99"}},
		{Route{ID: "x", Line: "999", Mode: "bus", AgencyID: "801"}, Look{Bg: "#ffcc00", Fg: "#000000"}},
		{Route{ID: "x", Line: "nothing", Mode: "bus"}, Look{}},
	} {
		if got := *lookOf(&c.r); got != c.want {
			t.Errorf("%s: %+v", c.r.Line, got)
		}
	}
	if l := lookOf(&Route{ID: "none", Line: "21", Mode: "bus", AgencyID: "151"}); l.Bg == "" {
		t.Error("Lausanne line 21 has lost its colour")
	}
}
