package main

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS feeds (
  key text PRIMARY KEY, version text NOT NULL,
  start_day int NOT NULL, end_day int NOT NULL,
  imported_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS users (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  sub text NOT NULL UNIQUE, name text NOT NULL, email text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS sessions (
  token bytea PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  seen_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS favorites (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  station text NOT NULL, name text NOT NULL,
  line text NOT NULL DEFAULT '', head text NOT NULL DEFAULT '',
  pos int NOT NULL DEFAULT 0,
  UNIQUE (user_id, station, line, head));
CREATE TABLE IF NOT EXISTS live (
  day int NOT NULL, jkey bigint NOT NULL, data json NOT NULL,
  PRIMARY KEY (day, jkey)) WITH (fillfactor = 70);
`

func openDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 12
	// Generic plans are pointless here and custom plans suit the ANY($1) lookups better.
	cfg.ConnConfig.RuntimeParams["plan_cache_mode"] = "force_custom_plan"
	cfg.ConnConfig.RuntimeParams["jit"] = "off"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		if _, err = pool.Exec(ctx, schemaSQL); err == nil {
			return pool, nil
		}
		if i > 30 || ctx.Err() != nil {
			return nil, err
		}
		time.Sleep(time.Second)
	}
}
