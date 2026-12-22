# Slide

Next departures in Switzerland with live delays, as an installable web app (PWA).
Go and PostgreSQL, no frontend build step.

## Run

    cp .env.example .env   # then fill it in
    docker compose up -d --build

The app listens on `PORT` (8090). Point an HTTPS reverse proxy at it: iOS needs HTTPS
for location and installation. The first start downloads and imports the timetable,
which takes a minute or two. `/healthz` reports health.

Authentik: OAuth2/OpenID provider, confidential client, redirect URI
`<PUBLIC_URL>/auth/callback`. Use its application policies to choose who gets in.

## How it works

- **Timetable** (`importer.go`, `updater.go`): checked hourly. Each release is imported into its own
  database schema. The app switches when the realtime feed starts referring to it.
- **Delays** (`realtime.go`): polled every 31 s (the API allows two calls a minute per token, so do not
  run two instances with one token). Runs are keyed by a hash of the journey, not by trip id,
  because ids change with every release. Delays are kept for `HISTORY_HOURS`.
- **Departures** (`departures.go`): sorted by predicted time. A late vehicle stays listed until one minute
  after its predicted departure. No vehicle positions are published in Switzerland.
- **Disruptions** (`alerts.go`): polled every 5 minutes.
- **App** (`web/`): plain JavaScript embedded in the binary. Data is never served from cache by the service worker.

The GTFS-RT bindings are pinned to v1.0.0 on purpose; see `feedVersion` in `realtime.go`.

## Test

    go test ./...                                 # logic
    TEST_DATABASE_URL=postgres://… go test ./...  # also the sign-in flow; use an empty database

Data: [opentransportdata.swiss](https://opentransportdata.swiss)
