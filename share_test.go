package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// However many people watch, a link is worked out once in a while, and survives a failure.
func TestSharedViewIsKept(t *testing.T) {
	s, n := &share{}, 0
	var fail error
	build := func() (*blob, error) { n++; return &blob{body: []byte("x")}, fail }
	for range 5 {
		if b, err := s.view(build); b == nil || err != nil {
			t.Fatal(b, err)
		}
	}
	s.at, fail = time.Time{}, errors.New("down")
	for range 5 {
		if b, err := s.view(build); b == nil || err != nil {
			t.Fatal("the last answer must stay", err)
		}
	}
	bad := &share{}
	for range 5 {
		if _, err := bad.view(build); err == nil {
			t.Fatal("no answer, no error")
		}
	}
	if n != 3 {
		t.Errorf("worked out %d times, want 3", n)
	}
}

func TestShares(t *testing.T) {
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
	f, trip, _ := sample(8 * 3600)
	f.Routes = []Route{{ID: "r", Line: "9", Mode: "tram", Look: &Look{}}}
	f.stationByID = map[string]int32{}
	for i := range f.Stations {
		f.Stations[i].ID = string(rune('a' + i))
		f.stationByID[f.Stations[i].ID] = int32(i)
	}
	a := newApp(Config{History: time.Hour}, db)
	a.feed.Store(f)
	k := tripKey{dayOf(time.Now()), 7}
	trip.JKey = 7
	a.rt.extras = map[tripKey]*Extra{k: {Trip: *trip, Live: &Live{}}}
	users := []*User{{}, {}}
	for i, u := range users {
		if err := db.QueryRow(ctx, `INSERT INTO users (sub, name, email) VALUES ($1,'secret name','secret mail') RETURNING id`, "share-"+string(rune('0'+i))).Scan(&u.ID); err != nil {
			t.Fatal(err)
		}
		defer db.Exec(ctx, `DELETE FROM users WHERE id=$1`, u.ID)
	}
	add := func(u *User, legs string) (int, string) {
		r := httptest.NewRequest("POST", "/api/shares", strings.NewReader(`{"legs":[`+legs+`]}`))
		w := httptest.NewRecorder()
		a.addShare(w, r.WithContext(context.WithValue(ctx, userKey{}, u)), f)
		_, rest, _ := strings.Cut(w.Body.String(), `"token":"`)
		token, _, _ := strings.Cut(rest, `"`)
		return w.Code, token
	}
	get := func(token string) (int, string) {
		r := httptest.NewRequest("GET", "/api/shared/x", nil)
		r.SetPathValue("token", token)
		w := httptest.NewRecorder()
		a.getShared(w, r)
		return w.Code, w.Body.String()
	}
	leg := `{"trip":"` + tripRef(k) + `","stop":0}`
	code, one := add(users[0], leg)
	if code != 200 || len(one) != 22 {
		t.Fatal(code, one)
	}
	if _, again := add(users[0], leg); again != one {
		t.Error("the same trip must give the same link")
	}
	if _, other := add(users[1], leg); other == one || other == "" {
		t.Error("another user must get another link")
	}
	for _, bad := range []string{``, `{"trip":"x","stop":0}`, `{"trip":"` + tripRef(tripKey{k.Day, 8}) + `","stop":0}`, `{"trip":"` + tripRef(k) + `","stop":99}`, `{"trip":"` + tripRef(k) + `","stop":0,"alight":"nowhere"}`} {
		if code, _ := add(users[0], bad); code != http.StatusBadRequest && !(code == 500 && strings.Contains(bad, tripRef(tripKey{k.Day, 8}))) {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, body := get(one); code != 200 || strings.Contains(body, "secret") || !strings.Contains(body, `"legs":[{"stop":0`) {
		t.Error(code, body)
	}
	if code, _ := get(tripRef(k)); code != 404 {
		t.Error("a trip is not a link", code)
	}
	// Links survive a restart, and go when their time has come.
	a.shares.m = nil
	if err := a.loadShares(ctx); err != nil || len(a.shares.m) != 2 {
		t.Fatal(len(a.shares.m), err)
	}
	if code, _ := get(one); code != 200 {
		t.Error("after a restart:", code)
	}
	past := time.Now().Add(-time.Minute)
	a.shares.m[one].until = past
	db.Exec(ctx, `UPDATE shares SET until=$2 WHERE token=$1`, one, past)
	if code, _ := get(one); code != 404 {
		t.Error("ended link:", code)
	}
	var left int
	if err := a.dropShares(ctx); err != nil {
		t.Fatal(err)
	}
	if db.QueryRow(ctx, `SELECT count(*) FROM shares`).Scan(&left); left != 1 || len(a.shares.m) != 1 {
		t.Error("left", left, len(a.shares.m))
	}
	// Nobody can make links without end.
	db.Exec(ctx, `INSERT INTO shares SELECT 'x' || n, $1, '[]', now() + interval '1 day' FROM generate_series(1,$2) n`, users[0].ID, maxShared)
	if code, _ := add(users[0], leg); code != http.StatusConflict {
		t.Error("too many:", code)
	}
}
