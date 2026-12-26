# Slide

Next departures in Switzerland with live delays, as an installable web app (PWA).
Go and PostgreSQL, no frontend build step.

## Run

    cp .env.example .env   # then fill it in
    docker compose up -d --build

The app listens on `PORT` (8090). Point an HTTPS reverse proxy at it: iOS needs HTTPS
for location and installation. The first start downloads and imports the timetable,
which takes a minute or two. For uptime
monitors, `/health` needs no login and answers 200, or 503 with the reasons when the database is down, the timetable is
missing or expired, or live data is over 10 minutes old. (`/healthz` is the container's own check.)

Authentik: OAuth2/OpenID provider, confidential client, redirect URI
`<PUBLIC_URL>/auth/callback`. Use its application policies to choose who gets in.

## How it works

- **Timetable** (`importer.go`, `updater.go`): checked hourly. Each release is imported into its own
  database schema. The app switches when the realtime feed starts referring to it.
- **Delays** (`realtime.go`): polled every 31 s (the API allows two calls a minute per token, so do not
  run two instances with one token). Runs are keyed by a hash of the journey, not by trip id,
  because ids change with every release. Delays are kept for `HISTORY_HOURS`.
- **Platform changes** (`platforms.go`): GTFS-RT practically never has them at Swiss stations, so trains
  are also looked up in the journey planner (OJP 2.0, `OTD_OJP_TOKEN`). Stations being viewed are asked
  for about once a minute and followed trains up to twice a minute, shared between users and capped at
  40 calls a minute and 18,000 a day (the key allows 50 and 20,000). Kept in memory only.
- **Journeys** (`plan.go`): door-to-door search and addresses, also from OJP and under the same limits.
  Rides are matched to the timetable so that they can be opened and followed. Following a journey follows
  each ride, and warns when a delay makes a change tight or impossible. Any ride can be taken sooner or
  later; when the rest no longer fits, the app proposes a new way and asks before changing the journey. Start, destination (or the phone's
  position, to about 10 m) and typed addresses are sent to opentransportdata.swiss, without anything about
  the user; they are not logged.
- **Maps** (`map.go`, `web/map.js`): swisstopo's light base map (no key needed) drawn by MapLibre, which is only
  loaded when a map is opened. The server fetches and caches all map files, so phones never contact swisstopo.
  Ways on foot come from OJP, between the coordinates that the timetable gives for each platform.
- **On trains**: how full 2nd class is expected to be, and services on board, come with the same answers.
- **Departures** (`departures.go`): sorted by predicted time. A late vehicle stays listed until one minute
  after its predicted departure. No vehicle positions are published in Switzerland.
- **Disruptions** (`alerts.go`): polled every 5 minutes.
- **App** (`web/`): plain JavaScript embedded in the binary. Data is never served from cache by the service worker.

The GTFS-RT bindings are pinned to v1.0.0 on purpose; see `feedVersion` in `realtime.go`.

## Line colours and logos

`linestyles.csv` holds line colours, matched to timetable route ids by `tools/linestyles.py` from
[Träwelling line-colors](https://github.com/Traewelling/line-colors) (CC0) and
[OpenStreetMap](https://www.openstreetmap.org/copyright) (ODbL, credited in Settings). Lines without a known
colour get a neutral one per vehicle type. Re-run it after a new timetable year.

`web/logos` and `web/modes` are SBB's timetable logos and public transport pictograms, fetched by
`tools/fetchlogos.py`. [SBB's terms](https://digital.sbb.ch/en/foundation/brand/copyrights) allow them for Swiss
public transport projects, unmodified and non-commercial. Ask marke@sbb.ch before any other use.

The home screen icon is drawn in `tools/touchicon.svg` and exported to `web/icons` as `touch.png` (1024 px), `512.png`
and `192.png`. Keep its background one flat colour and its shapes solid: iOS 26 needs that to tell them apart for its
clear and tinted looks. The browser tab uses `favicon.svg` and
`favicon.png`, with the corners already cut as iOS does. iOS only reads the icon when the app is added to the home screen.

## Demo

`/demo` shows live departures from a few stops (`demoStops` in `demo.go`) without signing in. The server prepares them
every 30 seconds whether or not anyone is watching, and visitors only get those bytes from memory, so they add no
database or API work. Apart from shared links, nothing else is open without a session, and made-up session cookies are refused before reaching
the database. `robots.txt` asks crawlers to leave the API and the sign-in alone.

## Shared links

"Copy link" on a trip or a planned journey makes a public address, `/s/` and 128 random bits (`share.go`). It shows
that trip with live times to anyone who has it, and nothing about who made it or where they walk from. Trips cannot be
reached any other way without a session: an address exists only once a signed-in user asked for it. Links are deleted
a week after the arrival (`keepShared`), and a user can have 100 at a time.

All links are known in memory, so made-up ones never reach the database, and a real one is worked out at most every
20 seconds however many people are watching. For trains, that can include one platform request every two minutes
around the ride, out of the half of the limit left to background work.

Whoever is signed in is taken to the same trip in the app (`#/l/`), where it can be followed. On iPhone a link opens in
Safari, which does not share its session with the installed app, so the public page offers to sign in and comes back.

## How the app is laid out

One tab for each question, and nothing in two places:

- **Departures**: when does it leave? Search, trips under way, stops nearby, favorites.
- **Directions**: how do I get there? Saved places (home, work: any address, `places.go`) are one tap away, and
  the trip starts where the user is. They are not favorites, which are stops whose departures are shown.
- **My trips**: how is my trip going? A single ride and a journey with changes look and work the same
  (`journey` in `web/app.js`); line alerts are below.

Blue is for what can be done, green and red for live times. On the sky, secondary buttons are translucent.

## Following and notifications

Users can follow a trip (once, or on chosen weekdays) and a line. The server checks followed trips after every
realtime update and followed lines after every update of the disruption messages, then sends Web Push
notifications. A followed trip can be swapped for the previous or next run to the same stop; for a weekly one this
only applies that day. Single trips are removed 30 minutes after they arrive. It adds no calls to the open data API. No setup is needed: the signing keys are created on first
start and kept in the database, so losing the database means every phone must turn notifications on again.

The server needs outgoing HTTPS to the push services (`*.push.apple.com`, `fcm.googleapis.com`,
`updates.push.services.mozilla.com`, `*.notify.windows.com`). On iPhone, notifications only work once the app is on
the home screen.

## Test

    go test ./...                                 # logic
    TEST_DATABASE_URL=postgres://… go test ./...  # also the sign-in flow; use an empty database

Data: [opentransportdata.swiss](https://opentransportdata.swiss)

## License

The code is under the [MIT license](LICENSE). It does not cover material from others, which keeps its own terms:

- `web/logos` and `web/modes`: SBB's logos and pictograms, for Swiss public transport projects only, unmodified and
  non-commercial ([terms](https://digital.sbb.ch/en/foundation/brand/copyrights)).
- `linestyles.csv`: line colors from Träwelling's [line-colors](https://github.com/Traewelling/line-colors) and
  [OpenStreetMap](https://www.openstreetmap.org/copyright) (ODbL).
- `web/maplibre*`: [MapLibre GL JS](https://github.com/maplibre/maplibre-gl-js), BSD-3-Clause ([text](web/maplibre-license.txt)).
- Maps shown in the app are © swisstopo.
