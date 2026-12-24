package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	PublicURL    string
	Listen       string
	DatabaseURL  string
	RTKey, SAKey string
	RTURL, SAURL string
	OJPKey       string // journey planner, for platform changes
	OJPURL       string
	StaticURL    string // permalink template, %d is the timetable year
	Issuer       string
	ClientID     string
	ClientSecret string
	Secret       []byte
	History      time.Duration
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func loadConfig() (Config, error) {
	c := Config{
		PublicURL:    strings.TrimRight(env("PUBLIC_URL", ""), "/"),
		Listen:       env("LISTEN", ":8090"),
		DatabaseURL:  env("DATABASE_URL", ""),
		RTKey:        env("OTD_GTFS_RT_TOKEN", ""),
		SAKey:        env("OTD_GTFS_SA_TOKEN", ""),
		RTURL:        env("OTD_GTFS_RT_URL", "https://api.opentransportdata.swiss/la/gtfs-rt"),
		SAURL:        env("OTD_GTFS_SA_URL", "https://api.opentransportdata.swiss/la/gtfs-sa"),
		OJPKey:       env("OTD_OJP_TOKEN", ""),
		OJPURL:       env("OTD_OJP_URL", "https://api.opentransportdata.swiss/ojp20"),
		StaticURL:    env("OTD_GTFS_STATIC_URL", "https://data.opentransportdata.swiss/en/dataset/timetable-%d-gtfs2020/permalink"),
		Issuer:       env("OIDC_ISSUER", ""),
		ClientID:     env("OIDC_CLIENT_ID", ""),
		ClientSecret: env("OIDC_CLIENT_SECRET", ""),
		Secret:       []byte(env("SESSION_SECRET", "")),
	}
	h, err := strconv.Atoi(env("HISTORY_HOURS", "48"))
	if err != nil || h < 1 {
		return c, fmt.Errorf("HISTORY_HOURS must be a positive number")
	}
	c.History = time.Duration(h) * time.Hour
	if c.PublicURL == "" || c.DatabaseURL == "" {
		return c, fmt.Errorf("PUBLIC_URL and DATABASE_URL are required")
	}
	if len(c.Secret) < 32 {
		return c, fmt.Errorf("SESSION_SECRET must be at least 32 characters (openssl rand -hex 32)")
	}
	return c, nil
}
