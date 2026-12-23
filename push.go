package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/jackc/pgx/v5"
)

// Push sends notifications to the phones of a user.
type Push struct {
	app              *App
	public, private  string
	client           *http.Client
	allowAnyEndpoint bool // tests only
}

// Note is one notification. Tag replaces an earlier one with the same tag.
type Note struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Tag   string `json:"tag"`
	URL   string `json:"url"`
}

// setup loads the signing keys, creating them once.
func (p *Push) setup(ctx context.Context) error {
	p.client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return err
	}
	if _, err = p.app.db.Exec(ctx, `INSERT INTO push_keys (id, private, public) VALUES (true, $1, $2) ON CONFLICT DO NOTHING`, private, public); err != nil {
		return err
	}
	return p.app.db.QueryRow(ctx, `SELECT private, public FROM push_keys`).Scan(&p.private, &p.public)
}

// The server posts to this address, so only real push services are accepted.
func validEndpoint(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil || len(s) > 1000 {
		return false
	}
	h := u.Hostname()
	return h == "fcm.googleapis.com" || h == "updates.push.services.mozilla.com" ||
		strings.HasSuffix(h, ".push.apple.com") || strings.HasSuffix(h, ".notify.windows.com")
}

// send delivers a note, written in each phone's language, and returns how many phones got it.
func (p *Push) send(ctx context.Context, user int64, life time.Duration, note func(lang string) Note) (int, error) {
	rows, err := p.app.db.Query(ctx, `SELECT endpoint, p256dh, auth, lang FROM push_subs WHERE user_id=$1`, user)
	if err != nil {
		return 0, err
	}
	type sub struct {
		webpush.Subscription
		lang string
	}
	var subs []sub
	var s sub
	if _, err = pgx.ForEachRow(rows, []any{&s.Endpoint, &s.Keys.P256dh, &s.Keys.Auth, &s.lang}, func() error {
		subs = append(subs, s)
		return nil
	}); err != nil {
		return 0, err
	}
	sent := 0
	var errs error
	for _, s := range subs {
		body, _ := json.Marshal(note(s.lang))
		res, err := webpush.SendNotificationWithContext(ctx, body, &s.Subscription, &webpush.Options{
			HTTPClient: p.client, Subscriber: p.app.cfg.PublicURL, VAPIDPublicKey: p.public, VAPIDPrivateKey: p.private,
			TTL: int(life.Seconds()), Urgency: webpush.UrgencyHigh})
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		res.Body.Close()
		switch {
		case res.StatusCode == 404 || res.StatusCode == 410: // uninstalled or turned off
			p.app.db.Exec(ctx, `DELETE FROM push_subs WHERE endpoint=$1`, s.Endpoint)
		case res.StatusCode >= 300:
			errs = errors.Join(errs, errors.New(res.Status+" "+string(msg)))
		default:
			sent++
		}
	}
	return sent, errs
}

// deliver sends in the background and logs failures.
func (p *Push) deliver(user int64, life time.Duration, note func(lang string) Note) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := p.send(ctx, user, life, note); err != nil {
			log.Printf("notification: %v", err)
		}
	}()
}

func (p *Push) subscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint, Lang string
		Keys           struct{ P256dh, Auth string }
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Keys.P256dh == "" || in.Keys.Auth == "" ||
		len(in.Keys.P256dh)+len(in.Keys.Auth) > 400 || !(p.allowAnyEndpoint || validEndpoint(in.Endpoint)) {
		writeError(w, 400, "bad subscription")
		return
	}
	if in.Lang != "fr" {
		in.Lang = "en"
	}
	if _, err := p.app.db.Exec(r.Context(), `INSERT INTO push_subs (endpoint, user_id, p256dh, auth, lang) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (endpoint) DO UPDATE SET user_id=$2, p256dh=$3, auth=$4, lang=$5`,
		in.Endpoint, userOf(r).ID, in.Keys.P256dh, in.Keys.Auth, in.Lang); err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *Push) unsubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct{ Endpoint string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, 400, "bad request")
		return
	}
	if _, err := p.app.db.Exec(r.Context(), `DELETE FROM push_subs WHERE endpoint=$1 AND user_id=$2`, in.Endpoint, userOf(r).ID); err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *Push) test(w http.ResponseWriter, r *http.Request) {
	n, err := p.send(r.Context(), userOf(r).ID, time.Minute, func(lang string) Note {
		if lang == "fr" {
			return Note{Title: "Slide", Body: "Les notifications fonctionnent.", Tag: "test", URL: "/#/"}
		}
		return Note{Title: "Slide", Body: "Notifications are working.", Tag: "test", URL: "/#/"}
	})
	if err != nil {
		log.Printf("test notification: %v", err)
	}
	if n == 0 {
		writeError(w, 502, "not delivered")
		return
	}
	writeJSON(w, map[string]int{"sent": n})
}
