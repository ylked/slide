package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// A shared link shows one trip to anyone who has it. Its address is random and only exists
// once a signed-in user asked for it, so no other trip can be reached by guessing. All links
// are known in memory: a made-up one costs nothing, and a real one is worked out at most
// every sharedEvery, however many people are watching.
const (
	sharedEvery = 20 * time.Second
	keepShared  = 7 * 24 * time.Hour // after the arrival
	maxShared   = 100                // links of one user at a time
)

// sharedLeg is a ride, described well enough to be found again in a newer timetable.
type sharedLeg struct {
	Station string `json:"station"`
	Line    string `json:"line"`
	Mode    string `json:"mode"`
	Head    string `json:"head"`
	Dep     int32  `json:"dep"`
	Alight  string `json:"alight,omitempty"`
	Day     int32  `json:"day"`
	JKey    int64  `json:"jkey"`
	Walk    int32  `json:"walk,omitempty"`  // seconds needed to change to it
	Whole   bool   `json:"whole,omitempty"` // no stop was chosen to board
}

type share struct {
	legs  []sharedLeg
	until time.Time
	mu    sync.Mutex
	at    time.Time
	body  *blob
	err   error
}

type shares struct {
	mu sync.RWMutex
	m  map[string]*share
}

func (s *shares) get(token string) *share {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if x := s.m[token]; x != nil && time.Now().Before(x.until) {
		return x
	}
	return nil
}

func (s *shares) put(token string, legs []sharedLeg, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*share{}
	}
	if s.m[token] == nil {
		s.m[token] = &share{legs: legs, until: until}
	}
}

func (a *App) loadShares(ctx context.Context) error {
	rows, err := a.db.Query(ctx, `SELECT token, legs, until FROM shares WHERE until > now()`)
	if err != nil {
		return err
	}
	var token string
	var legs []byte
	var until time.Time
	_, err = pgx.ForEachRow(rows, []any{&token, &legs, &until}, func() error {
		var l []sharedLeg
		if err := json.Unmarshal(legs, &l); err != nil {
			return err
		}
		a.shares.put(token, l, until)
		return nil
	})
	return err
}

// dropShares deletes the links whose trip is long over.
func (a *App) dropShares(ctx context.Context) error {
	now := time.Now()
	a.shares.mu.Lock()
	for token, x := range a.shares.m {
		if !now.Before(x.until) {
			delete(a.shares.m, token)
		}
	}
	a.shares.mu.Unlock()
	_, err := a.db.Exec(ctx, `DELETE FROM shares WHERE until <= $1`, now)
	return err
}

func (a *App) runShares(ctx context.Context) {
	for {
		if err := a.dropShares(ctx); err != nil && ctx.Err() == nil {
			log.Printf("shared links: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// shareLeg checks a ride, and tells when it ends.
func (a *App) shareLeg(ctx context.Context, f *Feed, l journeyLeg) (s sharedLeg, end int64, err error) {
	k, err := parseTripRef(l.Trip)
	if err != nil {
		return s, 0, errBadLeg
	}
	trip, extra, err := a.runOf(ctx, f, k)
	if isNoRows(err) {
		return s, 0, errBadLeg
	} else if err != nil {
		return s, 0, err
	}
	last := len(trip.Stops) - 1
	if extra == nil && !f.active(trip.Service, k.Day) || last < 1 || l.Stop > int32(last) || l.Walk < 0 || l.Walk > 20000 {
		return s, 0, errBadLeg
	}
	if s.Whole = l.Stop < 0 || int(l.Stop) == last; s.Whole {
		l.Stop = 0
	}
	to := last
	if l.Alight != "" {
		dest, ok := f.stationByID[l.Alight]
		if !ok {
			return s, 0, errBadLeg
		}
		if to = goesTo(f, trip.Stops, l.Stop, dest); to < 0 {
			return s, 0, errBadLeg
		}
	}
	r, from := &f.Routes[trip.Route], trip.Stops[l.Stop]
	s.Station, s.Line, s.Mode, s.Head = f.Stations[f.Stops[from.Stop].Station].ID, r.Line, r.Mode, trip.Head
	s.Dep, s.Alight, s.Day, s.JKey, s.Walk = from.Dep, l.Alight, k.Day, k.JKey, l.Walk
	return s, dayBase(k.Day) + int64(trip.Stops[to].Arr), nil
}

// addShare makes the link of a trip, or gives the one this user already has for it.
func (a *App) addShare(w http.ResponseWriter, r *http.Request, f *Feed) {
	ctx, user := r.Context(), userOf(r).ID
	var in struct{ Legs []journeyLeg }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Legs) == 0 || len(in.Legs) > 10 {
		writeError(w, 400, "bad request")
		return
	}
	var legs []sharedLeg
	var end int64
	for _, l := range in.Legs {
		s, e, err := a.shareLeg(ctx, f, l)
		if errors.Is(err, errBadLeg) {
			writeError(w, 400, "bad ride")
			return
		} else if err != nil {
			serverError(w, r, err)
			return
		}
		legs, end = append(legs, s), max(end, e)
	}
	until := time.Unix(end, 0).Add(keepShared)
	if !until.After(time.Now()) {
		writeError(w, 400, "too old")
		return
	}
	data, _ := json.Marshal(legs)
	b := make([]byte, 16)
	rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		// One at a time for each user, so that two taps get the same link.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, user); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT token FROM shares WHERE user_id=$1 AND legs=$2::jsonb AND until > now()`, user, string(data)).Scan(&token)
		if !isNoRows(err) {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM shares WHERE user_id=$1 AND until > now()`, user).Scan(&n); err != nil {
			return err
		}
		if n >= maxShared {
			return errBusy
		}
		_, err = tx.Exec(ctx, `INSERT INTO shares (token, user_id, legs, until) VALUES ($1,$2,$3,$4)`, token, user, string(data), until)
		return err
	})
	if errors.Is(err, errBusy) {
		writeError(w, 409, "too many")
		return
	} else if err != nil {
		serverError(w, r, err)
		return
	}
	a.shares.put(token, legs, until)
	writeJSON(w, map[string]any{"token": token, "until": until.Unix()})
}

func (a *App) getShared(w http.ResponseWriter, r *http.Request) {
	s := a.shares.get(r.PathValue("token"))
	if s == nil {
		writeError(w, 404, "no such link")
		return
	}
	f := a.feed.Load()
	if f == nil {
		writeError(w, http.StatusServiceUnavailable, "timetable loading")
		return
	}
	b, err := s.view(func() (*blob, error) {
		// For everyone who waits, so it goes on if the first one leaves.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		return a.buildShared(ctx, f, s.legs)
	})
	if isNoRows(err) {
		writeError(w, 404, "trip not found")
	} else if err != nil {
		serverError(w, r, err)
	} else {
		w.Header().Set("Cache-Control", "no-store")
		b.serve(w, r)
	}
}

// view gives the last answer, renewed if it is old. What was known stays when that fails.
func (s *share) view(build func() (*blob, error)) (*blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.at) >= sharedEvery {
		b, err := build()
		if s.at, s.err = time.Now(), err; err == nil {
			s.body = b
		}
	}
	if s.body != nil {
		return s.body, nil
	}
	return nil, s.err
}

type sharedRide struct {
	Stop int32     `json:"stop"` // -1 if none was chosen
	To   int       `json:"to"`
	Walk int32     `json:"walk"`
	Trip *TripView `json:"trip"`
	// For those who are signed in and want to follow it. Without a session it opens nothing.
	Ref    string `json:"ref"`
	Alight bool   `json:"alight"` // "to" was chosen

}

func (a *App) buildShared(ctx context.Context, f *Feed, legs []sharedLeg) (*blob, error) {
	rides := make([]sharedRide, 0, len(legs))
	now := time.Now().Unix()
	for _, l := range legs {
		o, err := a.resolve(ctx, f, &followTrip{Station: l.Station, Line: l.Line, Mode: l.Mode, Head: l.Head, Dep: l.Dep, JKey: l.JKey}, l.Day)
		if err != nil {
			return nil, err
		}
		if o == nil {
			return nil, pgx.ErrNoRows
		}
		x := sharedRide{Stop: o.stop, To: len(o.trip.Stops) - 1, Walk: l.Walk, Ref: tripRef(o.key)}
		if dest, ok := f.stationByID[l.Alight]; ok {
			if i := goesTo(f, o.trip.Stops, o.stop, dest); i >= 0 {
				x.To, x.Alight = i, true
			}
		}
		// Platforms are asked for like any background work, and only around the ride.
		base := dayBase(l.Day)
		if l.Mode == "train" && now > base+int64(l.Dep)-3600 && now < base+int64(o.trip.Stops[x.To].Arr)+1800 {
			patient(ctx, a.plat.run(f, o.key, 2*time.Minute, true))
		}
		if x.Trip, err = a.trip(ctx, f, o.key); err != nil {
			return nil, err
		}
		if l.Whole {
			x.Stop = -1
		}
		rides = append(rides, x)
	}
	return pack(map[string]any{"legs": rides, "feed": a.info()})
}
