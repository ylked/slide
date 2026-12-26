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
ALTER TABLE users ADD COLUMN IF NOT EXISTS quiet boolean NOT NULL DEFAULT true;
CREATE TABLE IF NOT EXISTS push_keys (
  id boolean PRIMARY KEY CHECK (id), private text NOT NULL, public text NOT NULL);
CREATE TABLE IF NOT EXISTS push_subs (
  endpoint text PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  p256dh text NOT NULL, auth text NOT NULL, lang text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS push_subs_user ON push_subs (user_id);
CREATE TABLE IF NOT EXISTS follow_trips (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  station text NOT NULL, name text NOT NULL, line text NOT NULL, mode text NOT NULL, head text NOT NULL,
  dep int NOT NULL, weekdays int NOT NULL, lead int NOT NULL, alight text NOT NULL,
  day int NOT NULL, jkey bigint NOT NULL, state jsonb NOT NULL DEFAULT '{}');
ALTER TABLE follow_trips ADD COLUMN IF NOT EXISTS skip int NOT NULL DEFAULT 0;
ALTER TABLE follow_trips ADD COLUMN IF NOT EXISTS chain text NOT NULL DEFAULT '';
ALTER TABLE follow_trips ADD COLUMN IF NOT EXISTS walk int NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS journeys (
  chain text PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  from_name text NOT NULL, from_at text NOT NULL, to_name text NOT NULL, to_at text NOT NULL,
  walk_in int NOT NULL, walk_out int NOT NULL);
CREATE TABLE IF NOT EXISTS follow_lines (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  station text NOT NULL, name text NOT NULL, line text NOT NULL, mode text NOT NULL, routes text[] NOT NULL,
  UNIQUE (user_id, station, line, mode));
CREATE TABLE IF NOT EXISTS sent (
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE, key text NOT NULL,
  at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (user_id, key));
CREATE TABLE IF NOT EXISTS shares (
  token text PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  legs jsonb NOT NULL, until timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS shares_user ON shares (user_id);
CREATE TABLE IF NOT EXISTS places (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  name text NOT NULL, address text NOT NULL, at text NOT NULL);
CREATE INDEX IF NOT EXISTS places_user ON places (user_id);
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
