package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
)

const sessionLife = 90 * 24 * time.Hour

type Auth struct {
	app      *App
	secure   bool
	mu       sync.Mutex
	conf     *oauth2.Config
	verifier *oidc.IDTokenVerifier
	failed   error
	retry    time.Time
	known    sync.Map // hashes of the sessions in the database, so that made-up ones cost nothing
}

type User struct {
	ID          int64
	Name, Email string
}

func randToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// setup discovers the provider on first use, so the app starts even if Authentik is down.
func (a *Auth) setup(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conf != nil {
		return a.conf, a.verifier, nil
	}
	if time.Now().Before(a.retry) { // do not pester a provider that is down
		return nil, nil, a.failed
	}
	c := a.app.cfg
	if c.Issuer == "" || c.ClientID == "" || c.ClientSecret == "" {
		return nil, nil, errors.New("OIDC_ISSUER, OIDC_CLIENT_ID and OIDC_CLIENT_SECRET are not set")
	}
	// The provider keeps this context to refresh signing keys later on.
	p, err := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), &http.Client{Timeout: 10 * time.Second}), c.Issuer)
	if err != nil {
		a.failed, a.retry = err, time.Now().Add(5*time.Second)
		return nil, nil, err
	}
	a.conf = &oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: c.PublicURL + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "profile", "email"}}
	a.verifier = p.Verifier(&oidc.Config{ClientID: c.ClientID})
	return a.conf, a.verifier, nil
}

func (a *Auth) cookie(name, value string, life time.Duration) *http.Cookie {
	if a.secure {
		name = "__Host-" + name
	}
	return &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode, MaxAge: int(life.Seconds())}
}

func (a *Auth) read(r *http.Request, name string) string {
	c, err := r.Cookie(a.cookie(name, "", 0).Name)
	if err != nil {
		return ""
	}
	return c.Value
}

var shareToken = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

type loginState struct {
	State, Nonce, Verifier string
	Share                  string // the shared link to go back to
	Expires                int64
}

func (a *Auth) sign(b []byte) []byte {
	m := hmac.New(sha256.New, a.app.cfg.Secret)
	m.Write([]byte("login|"))
	m.Write(b)
	return m.Sum(nil)
}

func (a *Auth) fail(w http.ResponseWriter, r *http.Request, code string, err error) {
	log.Printf("login failed (%s): %v", code, err)
	http.Redirect(w, r, "/?login="+url.QueryEscape(code), http.StatusFound)
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	conf, _, err := a.setup(r.Context())
	if err != nil {
		a.fail(w, r, "unavailable", err)
		return
	}
	s := loginState{State: randToken(), Nonce: randToken(), Verifier: oauth2.GenerateVerifier(), Expires: time.Now().Add(15 * time.Minute).Unix()}
	if x := r.URL.Query().Get("share"); shareToken.MatchString(x) {
		s.Share = x
	}
	b, _ := json.Marshal(s)
	enc := base64.RawURLEncoding
	http.SetCookie(w, a.cookie("login", enc.EncodeToString(b)+"."+enc.EncodeToString(a.sign(b)), 15*time.Minute))
	http.Redirect(w, r, conf.AuthCodeURL(s.State, oidc.Nonce(s.Nonce), oauth2.S256ChallengeOption(s.Verifier)), http.StatusFound)
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var s loginState
	p, sig, _ := strings.Cut(a.read(r, "login"), ".")
	b, _ := base64.RawURLEncoding.DecodeString(p)
	mac, _ := base64.RawURLEncoding.DecodeString(sig)
	http.SetCookie(w, a.cookie("login", "", -time.Second))
	if !hmac.Equal(mac, a.sign(b)) || json.Unmarshal(b, &s) != nil || time.Now().Unix() > s.Expires ||
		!hmac.Equal([]byte(s.State), []byte(r.URL.Query().Get("state"))) {
		a.fail(w, r, "expired", errors.New("state missing, expired or not matching"))
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		a.fail(w, r, "denied", errors.New(e+" "+r.URL.Query().Get("error_description")))
		return
	}
	conf, verifier, err := a.setup(ctx)
	if err != nil {
		a.fail(w, r, "unavailable", err)
		return
	}
	tok, err := conf.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(s.Verifier))
	if err != nil {
		a.fail(w, r, "failed", err)
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := verifier.Verify(ctx, raw)
	if err != nil || id.Nonce != s.Nonce {
		a.fail(w, r, "failed", errors.Join(err, errors.New("id token rejected")))
		return
	}
	var cl struct {
		Name     string `json:"name"`
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
	}
	if err = id.Claims(&cl); err != nil {
		a.fail(w, r, "failed", err)
		return
	}
	for _, alt := range []string{cl.Username, cl.Email, id.Subject} {
		if cl.Name == "" {
			cl.Name = alt
		}
	}
	var uid int64
	if err = a.app.db.QueryRow(ctx, `INSERT INTO users (sub, name, email) VALUES ($1,$2,$3)
		ON CONFLICT (sub) DO UPDATE SET name=$2, email=$3 RETURNING id`, id.Subject, cl.Name, cl.Email).Scan(&uid); err != nil {
		a.fail(w, r, "failed", err)
		return
	}
	token := randToken()
	if err = a.createSession(ctx, uid, token); err != nil {
		a.fail(w, r, "failed", err)
		return
	}
	http.SetCookie(w, a.cookie("session", token, sessionLife))
	to := "/"
	if s.Share != "" {
		to = "/s/" + s.Share
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// Only a hash of the token is stored.
func tokenHash(t string) []byte { h := sha256.Sum256([]byte(t)); return h[:] }

func (a *Auth) createSession(ctx context.Context, uid int64, token string) error {
	if _, err := a.app.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := a.app.db.Exec(ctx, `INSERT INTO sessions (token, user_id, expires_at) VALUES ($1,$2,$3)`, tokenHash(token), uid, time.Now().Add(sessionLife))
	if err == nil {
		a.known.Store(string(tokenHash(token)), true)
	}
	return err
}

func (a *Auth) loadSessions(ctx context.Context) error {
	rows, err := a.app.db.Query(ctx, `SELECT token FROM sessions WHERE expires_at > now()`)
	if err != nil {
		return err
	}
	var h []byte
	_, err = pgx.ForEachRow(rows, []any{&h}, func() error { a.known.Store(string(h), true); return nil })
	return err
}

func (a *Auth) isKnown(token string) bool { _, ok := a.known.Load(string(tokenHash(token))); return ok }

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if token := a.read(r, "session"); a.isKnown(token) {
		if _, err := a.app.db.Exec(r.Context(), `DELETE FROM sessions WHERE token=$1`, tokenHash(token)); err != nil {
			serverError(w, r, err)
			return
		}
		a.known.Delete(string(tokenHash(token)))
	}
	http.SetCookie(w, a.cookie("session", "", -time.Second))
	w.WriteHeader(http.StatusNoContent)
}

type userKey struct{}

func userOf(r *http.Request) *User { return r.Context().Value(userKey{}).(*User) }

func (a *Auth) require(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := a.read(r, "session")
		var u User
		var seen time.Time
		if !a.isKnown(token) {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		h := tokenHash(token)
		err := a.app.db.QueryRow(r.Context(), `SELECT u.id, u.name, u.email, s.seen_at FROM sessions s JOIN users u ON u.id=s.user_id
			WHERE s.token=$1 AND s.expires_at > now()`, h).Scan(&u.ID, &u.Name, &u.Email, &seen)
		if isNoRows(err) {
			a.known.Delete(string(h))
			writeError(w, http.StatusUnauthorized, "login required")
			return
		} else if err != nil {
			serverError(w, r, err)
			return
		}
		if time.Since(seen) > 24*time.Hour { // sliding expiry
			if _, err := a.app.db.Exec(r.Context(), `UPDATE sessions SET seen_at=now(), expires_at=$2 WHERE token=$1`, h, time.Now().Add(sessionLife)); err == nil {
				http.SetCookie(w, a.cookie("session", token, sessionLife))
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, &u)))
	}
}
