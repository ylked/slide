package main

import (
	_ "embed"
	"encoding/csv"
	"io/fs"
	"regexp"
	"strings"
)

// Built by tools/linestyles.py.
//
//go:embed linestyles.csv
var lineStyleCSV string

// Look is how a line appears on signs: a colour, or an official logo in web/logos.
type Look struct {
	Bg    string `json:"bg,omitempty"`
	Fg    string `json:"fg,omitempty"`
	Shape string `json:"shape,omitempty"`
	Logo  string `json:"logo,omitempty"`
}

var (
	yearRe = regexp.MustCompile(`-j\d+-\d+$`)
	logoRe = regexp.MustCompile(`^([A-Z]+) ?(\d*)$`)
)

var lineStyles = func() map[string]Look {
	m := map[string]Look{}
	rows, err := csv.NewReader(strings.NewReader(lineStyleCSV)).ReadAll()
	if err != nil {
		panic(err)
	}
	for _, r := range rows {
		m[r[0]+","+r[1]] = Look{Bg: r[2], Fg: r[3], Shape: r[4]}
	}
	return m
}()

func lookOf(r *Route) *Look {
	l, ok := lineStyles["route,"+yearRe.ReplaceAllString(r.ID, "")]
	if !ok {
		l, ok = lineStyles["line,"+r.AgencyID+"|"+r.Line]
	}
	if r.Mode == "train" {
		if m := logoRe.FindStringSubmatch(r.Line); m != nil {
			// S and R lines are known by their network's colour, all others by their logo.
			if local := m[1] == "S" || m[1] == "R"; !local || !ok {
				name := strings.ToLower(strings.TrimSuffix(m[1]+"-"+m[2], "-"))
				if _, err := fs.Stat(webFS, "web/logos/"+name+".svg"); err == nil {
					return &Look{Logo: name}
				}
			}
		}
	}
	if !ok && r.AgencyID == "801" { // PostAuto yellow
		return &Look{Bg: "#ffcc00", Fg: "#000000"}
	}
	return &l
}
