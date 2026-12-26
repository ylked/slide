package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Places a user goes to often, whether or not there is a stop. They are only used to plan
// a trip, and are sent to the app along with the favorites.

const maxPlaces = 30

type savedPlace struct {
	ID      int64  `json:"place"`
	Name    string `json:"name"`
	Address string `json:"address"`
	At      string `json:"at"` // as in /api/plan: s:<station> or g:<lat>,<lon>
}

func (a *App) savedPlaces(ctx context.Context, user int64) ([]savedPlace, error) {
	rows, err := a.db.Query(ctx, `SELECT id, name, address, at FROM places WHERE user_id=$1 ORDER BY id`, user)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]savedPlace{}, rows, pgx.RowToStructByPos[savedPlace])
}

// readPlace reads what the app sent. The name is what the user calls the place.
func readPlace(w http.ResponseWriter, r *http.Request) (p savedPlace, ok bool) {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&p)
	p.Name = strings.Join(strings.Fields(p.Name), " ")
	if err != nil || p.Name == "" || utf8.RuneCountInString(p.Name) > 60 || len(p.Address) > 300 || len(p.At) > 100 {
		writeError(w, 400, "bad request")
		return p, false
	}
	return p, true
}

func (a *App) addPlace(w http.ResponseWriter, r *http.Request, f *Feed) {
	p, ok := readPlace(w, r)
	if !ok {
		return
	}
	if _, ok := f.place(p.At); !ok {
		writeError(w, 400, "bad request")
		return
	}
	err := a.db.QueryRow(r.Context(), `INSERT INTO places (user_id, name, address, at)
		SELECT $1,$2,$3,$4 WHERE (SELECT count(*) FROM places WHERE user_id=$1) < $5 RETURNING id`,
		userOf(r).ID, p.Name, p.Address, p.At, maxPlaces).Scan(&p.ID)
	if isNoRows(err) {
		writeError(w, 409, "too many places")
	} else if err != nil {
		serverError(w, r, err)
	} else {
		writeJSON(w, p)
	}
}

func (a *App) renamePlace(w http.ResponseWriter, r *http.Request) {
	p, ok := readPlace(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	tag, err := a.db.Exec(r.Context(), `UPDATE places SET name=$1 WHERE id=$2 AND user_id=$3`, p.Name, id, userOf(r).ID)
	if err != nil {
		serverError(w, r, err)
	} else if tag.RowsAffected() == 0 {
		writeError(w, 404, "not found")
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *App) deletePlace(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if _, err := a.db.Exec(r.Context(), `DELETE FROM places WHERE id=$1 AND user_id=$2`, id, userOf(r).ID); err != nil {
		serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
