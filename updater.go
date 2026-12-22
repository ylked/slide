package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// timetableYear returns the timetable year of a date. It changes on the Sunday
// after the second Saturday of December.
func timetableYear(t time.Time) int {
	t = t.In(zurich)
	first := time.Date(t.Year(), 12, 1, 0, 0, 0, 0, zurich)
	secondSat := 1 + (6-int(first.Weekday()))%7 + 7
	if t.Before(time.Date(t.Year(), 12, secondSat+1, 0, 0, 0, 0, zurich)) {
		return t.Year()
	}
	return t.Year() + 1
}

var keyRe = regexp.MustCompile(`^gtfs_fp\d{4}_\d{8}$`)

// updateLoop keeps the timetable current. New files appear on Mondays and Thursdays.
func (a *App) updateLoop(ctx context.Context) {
	for {
		wait := time.Hour
		if err := a.update(ctx); err != nil {
			log.Printf("timetable update: %v", err)
			a.setImport("error")
			if a.feed.Load() == nil {
				wait = time.Minute
			}
		} else {
			a.setImport("")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (a *App) update(ctx context.Context) error {
	now := time.Now()
	years := []int{timetableYear(now)}
	if y := timetableYear(now.AddDate(0, 0, 3)); y != years[0] {
		years = append(years, y)
	}
	var firstErr error
	for _, y := range years {
		if err := a.updateYear(ctx, y); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	a.chooseFeed(ctx, a.rt.version())
	a.prune(ctx)
	return firstErr
}

func (a *App) updateYear(ctx context.Context, year int) error {
	link := a.cfg.StaticURL
	if strings.Contains(link, "%d") {
		link = fmt.Sprintf(link, year)
	}
	// The permalink redirects to a dated file; its name tells whether it is new.
	noFollow := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return err
	}
	res, err := noFollow.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	loc := link
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		u, err := res.Location()
		if err != nil {
			return err
		}
		loc = u.String()
	} else if res.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", link, res.StatusCode)
	}
	u, err := url.Parse(loc)
	if err != nil {
		return err
	}
	key := strings.ToLower(strings.TrimSuffix(path.Base(u.Path), ".zip"))
	if !keyRe.MatchString(key) {
		return fmt.Errorf("unexpected timetable file name %q", key)
	}
	var have bool
	if err := a.db.QueryRow(ctx, `SELECT EXISTS (SELECT FROM feeds WHERE key=$1)`, key).Scan(&have); err != nil || have {
		return err
	}

	log.Printf("downloading timetable %s", key)
	a.setImport("downloading")
	req, _ = http.NewRequestWithContext(ctx, "GET", loc, nil)
	res, err = (&http.Client{Timeout: 30 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("timetable download: HTTP %d", res.StatusCode)
	}
	tmp, err := os.CreateTemp("", "gtfs-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, res.Body)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	a.setImport("importing")
	return importFeed(ctx, a.db, tmp.Name(), key)
}

// chooseFeed activates the timetable the realtime feed refers to. A new release is
// published hours before realtime switches to it, so newest is not always right.
func (a *App) chooseFeed(ctx context.Context, rtVersion string) {
	a.feedMu.Lock()
	defer a.feedMu.Unlock()
	cur := a.feed.Load()
	today := dayOf(time.Now())
	if cur != nil && cur.Version == rtVersion && today <= cur.End {
		return
	}
	rows, err := a.db.Query(ctx, `SELECT key, version FROM feeds WHERE start_day <= $1 AND end_day >= $1 ORDER BY version DESC, key DESC`, today)
	if err != nil {
		log.Printf("choosing timetable: %v", err)
		return
	}
	pick, newest := "", ""
	var key, version string
	if _, err = pgx.ForEachRow(rows, []any{&key, &version}, func() error {
		if newest == "" {
			newest = key
		}
		if version == rtVersion && pick == "" {
			pick = key
		}
		return nil
	}); err != nil {
		log.Printf("choosing timetable: %v", err)
		return
	}
	if pick == "" {
		// Stay on the current one while realtime runs on a version we do not have.
		if cur != nil && today <= cur.End && rtVersion != "" && rtVersion < cur.Version {
			return
		}
		pick = newest
	}
	if pick == "" || (cur != nil && cur.Key == pick) {
		return
	}
	f, err := loadFeed(ctx, a.db, pick)
	if err != nil {
		log.Printf("loading timetable %s: %v", pick, err)
		return
	}
	a.feed.Store(f)
	log.Printf("timetable %s active (%d stations)", pick, len(f.Stations))
}

func (a *App) prune(ctx context.Context) {
	cur := a.feed.Load()
	if cur == nil {
		return
	}
	rows, err := a.db.Query(ctx, `SELECT key FROM feeds WHERE key <> $1 AND version < $2 AND end_day >= 0`, cur.Key, cur.Version)
	if err != nil {
		return
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, k := range keys {
		if a.oldKey[k]++; a.oldKey[k] < 2 {
			continue // one more round, in case requests still read from it
		}
		if _, err := a.db.Exec(ctx, `DROP SCHEMA IF EXISTS `+pgx.Identifier{k}.Sanitize()+` CASCADE`); err != nil {
			log.Printf("removing %s: %v", k, err)
			continue
		}
		a.db.Exec(ctx, `DELETE FROM feeds WHERE key=$1`, k)
		log.Printf("removed old timetable %s", k)
	}
}
