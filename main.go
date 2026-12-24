package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type App struct {
	cfg    Config
	db     *pgxpool.Pool
	feed   atomic.Pointer[Feed]
	feedMu sync.Mutex
	rt     *Realtime
	plat   *Platforms
	asked  answers
	tiles  *tiles
	alerts *Alerts
	auth   *Auth
	push   *Push
	occ    occCache
	demo   atomic.Pointer[map[string]*blob]
	shares shares
	dbDown atomic.Bool
	oldKey map[string]int
	imp    atomic.Pointer[string]
}

func (a *App) setImport(s string) { a.imp.Store(&s) }

func (rt *Realtime) version() string {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	// After a long outage, stop waiting for realtime to name a version.
	if time.Now().Unix()-rt.status.Header > 8*3600 {
		return ""
	}
	return rt.status.Version
}

type feedInfo struct {
	Timetable string `json:"timetable"`
	Import    string `json:"import,omitempty"`
	Realtime  bool   `json:"realtime"` // a key is configured
	RTTime    int64  `json:"rtTime"`   // when the realtime data was produced
}

func (a *App) info() feedInfo {
	i := feedInfo{Realtime: a.cfg.RTKey != ""}
	if f := a.feed.Load(); f != nil {
		i.Timetable = f.Version
	}
	if s := a.imp.Load(); s != nil {
		i.Import = *s
	}
	a.rt.mu.RLock()
	i.RTTime = a.rt.status.Header
	a.rt.mu.RUnlock()
	return i
}

func newApp(cfg Config, db *pgxpool.Pool) *App {
	a := &App{cfg: cfg, db: db, oldKey: map[string]int{}, tiles: newTiles()}
	a.rt = newRealtime(a)
	a.plat = newPlatforms(a)
	a.alerts = &Alerts{app: a}
	a.push = &Push{app: a}
	a.auth = &Auth{app: a, secure: strings.HasPrefix(cfg.PublicURL, "https://")}
	return a
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		res, err := http.Get("http://127.0.0.1:8090/healthz")
		if err != nil || res.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := openDB(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer db.Close()
	a := newApp(cfg, db)
	if err := a.push.setup(ctx); err != nil {
		log.Fatalf("notification keys: %v", err)
	}
	if err := a.auth.loadSessions(ctx); err != nil {
		log.Fatalf("sessions: %v", err)
	}
	if err := a.loadShares(ctx); err != nil {
		log.Fatalf("shared links: %v", err)
	}
	a.chooseFeed(ctx, "")

	var wg sync.WaitGroup
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() { defer wg.Done(); fn(ctx) }()
	}
	start(a.updateLoop)
	start(a.runDemo)
	start(a.runShares)
	if cfg.RTKey != "" {
		start(a.rt.run)
	} else {
		log.Print("OTD_GTFS_RT_TOKEN is empty: scheduled times only")
	}
	if cfg.OJPKey == "" {
		log.Print("OTD_OJP_TOKEN is empty: most platform changes will be missing")
	}
	if cfg.SAKey != "" {
		start(a.alerts.run)
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: time.Minute}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	log.Printf("listening on %s", cfg.Listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	wg.Wait()
}
