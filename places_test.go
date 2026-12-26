package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSavedPlaces(t *testing.T) {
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
	a, f := newApp(Config{}, db), &Feed{Stations: []Station{{ID: "x", Name: "X"}}, stationByID: map[string]int32{"x": 0}}
	users := []*User{{}, {}}
	for i, u := range users {
		if err := db.QueryRow(ctx, `INSERT INTO users (sub, name, email) VALUES ($1,'','') RETURNING id`, fmt.Sprint("places-", i)).Scan(&u.ID); err != nil {
			t.Fatal(err)
		}
		defer db.Exec(ctx, `DELETE FROM users WHERE id=$1`, u.ID)
	}
	call := func(u *User, method string, id int64, body string) int {
		r := httptest.NewRequest(method, "/api/places", strings.NewReader(body)).WithContext(context.WithValue(ctx, userKey{}, u))
		r.SetPathValue("id", fmt.Sprint(id))
		w := httptest.NewRecorder()
		switch method {
		case "POST":
			a.addPlace(w, r, f)
		case "PUT":
			a.renamePlace(w, r)
		case "DELETE":
			a.deletePlace(w, r)
		}
		return w.Code
	}
	list := func(u *User) []savedPlace {
		l, err := a.savedPlaces(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	for body, code := range map[string]int{
		`{"name":"  My  home ","address":"Road 1","at":"g:46.5,6.6"}`: 200,
		`{"name":" ","at":"g:46.5,6.6"}`:                             400,
		`{"name":"` + strings.Repeat("é", 61) + `","at":"s:x"}`:      400,
		`{"name":"Paris","at":"g:48.8,2.3"}`:                         400,
		`{"name":"Unknown stop","at":"s:y"}`:                         400,
		`nonsense`: 400,
	} {
		if got := call(users[0], "POST", 0, body); got != code {
			t.Errorf("%s: %d, want %d", body, got, code)
		}
	}
	l := list(users[0])
	if len(l) != 1 || l[0].Name != "My home" || l[0].Address != "Road 1" || l[0].At != "g:46.5,6.6" {
		t.Fatalf("saved: %+v", l)
	}
	// Somebody else neither sees it nor changes it.
	if len(list(users[1])) != 0 || call(users[1], "PUT", l[0].ID, `{"name":"Mine"}`) != 404 {
		t.Error("open to another user")
	}
	call(users[1], "DELETE", l[0].ID, "")
	if call(users[0], "PUT", l[0].ID, `{"name":"Home"}`) != 204 || list(users[0])[0].Name != "Home" {
		t.Error("not renamed")
	}
	for range maxPlaces - 1 {
		call(users[0], "POST", 0, `{"name":"X","at":"s:x"}`)
	}
	if got := call(users[0], "POST", 0, `{"name":"X","at":"s:x"}`); got != 409 {
		t.Errorf("over the limit: %d", got)
	}
	call(users[0], "DELETE", l[0].ID, "")
	if got := len(list(users[0])); got != maxPlaces-1 {
		t.Errorf("%d left after deleting", got)
	}
}
