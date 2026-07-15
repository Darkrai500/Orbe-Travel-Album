# Orbe

A self-hosted, multiuser travel photo album. Orbe stores geotagged photos in PostgreSQL, renders them on an interactive 3D globe in the browser, and syncs automatically from each user's own Google Drive folder. Access is gated by a login; the album is **shared** (authenticated members see all trips and photos together) and every photo records who added it.

Three binaries: **`server`** runs the REST API, serves the embedded frontend, and runs a per-user Drive sync daemon. **`ingest`** is a CLI that walks a local directory and processes photos into the database. **`migrate`** is a one-time tool that imports a legacy single-user SQLite database into the new multiuser Postgres schema.

The fastest way to run it is `docker compose up` — it brings up Postgres and the server together.

![Orbe demo globe](docs/screenshots/orbe-demo.png)

_Deterministic demo mode using synthetic trip and photo data._

---

## Features

- **Interactive 3D globe** — Three.js globe with grab/pan/zoom; photos appear as dots at their GPS coordinates
- **Login + multiuser** — cookie-based sessions (bcrypt); a seeded account sets its password on first login. Shared album, per-photo authorship
- **"Living globe" login** — the globe spins, blurred, behind a glass card; on success the camera descends into the globe as the transition into the app
- **Per-user Google Drive sync** — each user connects their *own* Drive (OAuth web consent from the app); one independent polling loop per connected account. New photos appear in the browser in real time via SSE
- **Local ingestion CLI** — walk any directory tree, deduplicate by SHA-256 content hash, extract EXIF, generate WebP derivatives
- **HEIC/HEIF support** — iPhone photos decoded through vendorized libde265 + dav1d on Linux/Docker; see the macOS limitation below
- **Hybrid geocoding** — country always offline via point-in-polygon against Natural Earth 1:50m; fine-grained place names ("La Alhambra, Granada") via Nominatim, best-effort with offline fallback
- **WebP derivatives** — three sizes per photo (thumb 400px / medium 1200px / full), with blurhash placeholders

---

## Architecture

```
Browser  ──login/SSE/REST──►  cmd/server  ──►  internal/api       (HTTP handlers, auth middleware, SSE hub)
                                          ──►  internal/auth      (bcrypt, cookie sessions)
                                          ──►  internal/photosync (per-user Drive sync manager)
                                          ──►  internal/db        (PostgreSQL via pgx)
                                          ──►  internal/storage   (local filesystem)

cmd/ingest   ──►  internal/ingest  (shared pipeline: EXIF, WebP, geocode, DB insert)
cmd/migrate  ──►  one-time SQLite → Postgres import (attributes data to the primary user)
```

The album is shared, so authenticated requests are not scoped per user; auth is the access gate plus the `added_by` attribution. `server`, `ingest` and the image pipeline require CGO (WebP encoding via `chai2010/webp` + HEIC decoding via `jdeng/goheif`). `migrate` is pure Go.

---

## Quick start (Docker)

```sh
cp .env.example .env          # edit POSTGRES_PASSWORD, ORBE_PUBLIC_URL, etc.
docker compose up --build     # starts Postgres + server
# open http://localhost:8080
```

On first load the login screen appears for the seeded account **Album Owner** with "create your password". After that it asks for the password. Customize the account with `ORBE_PRIMARY_USER` and `ORBE_PRIMARY_NAME`. Connect Google Drive later from the account menu (top-right) → *Conectar Google Drive*.

Override defaults via `.env` (compose loads it automatically). See [Configuration](#configuration).

### Explicit demo mode

Open `http://localhost:8080/?demo=1` to explore the interface with a deterministic synthetic dataset. A visible **Modo demo** badge identifies it. Normal mode never silently replaces an API failure with sample trips or photos; it displays an error and offers the demo as an explicit choice.

---

## Prerequisites (building without Docker)

| Requirement | Version | Notes |
|---|---|---|
| Go | 1.25.8 | Pinned by `go.mod` and CI |
| PostgreSQL | 14+ | `docker compose` provides one; or run your own |
| C/C++ toolchain | any recent | Required for `server` and `ingest` (shared cgo pipeline) |
| libwebp | — | macOS: `brew install webp` · Linux: `apt install libwebp-dev` |

HEIC decoding (libde265 + dav1d) is vendorized in `jdeng/goheif` — no system HEIF library needed.

> **Known macOS limitation (verified 2026-07-14):** the current
> `jdeng/goheif`/libde265 CGo wrapper does not compile with Apple Clang
> (`must use 'struct' tag to refer to type 'de265_image'`). Use the Docker
> build for `server` and `ingest` until that dependency is upgraded or patched.

**Build:**

```sh
# Linux
go build -o server ./cmd/server
go build -o ingest ./cmd/ingest
go build -o migrate ./cmd/migrate   # pure Go, no cgo

# macOS: the pure-Go migration tool can be built natively.
go build -o migrate ./cmd/migrate
# Build server/ingest with Docker because of the goheif limitation above.
docker build -t orbe .
```

> Building `server`/`ingest` on a small VPS can be slow or run out of RAM because goheif compiles C/C++ from source. Prefer building in Docker/CI and deploying the image/binary.

**Run against a Postgres you provide:**

```sh
export ORBE_DATABASE_URL="postgres://orbe:YOUR_PASSWORD@localhost:5432/orbe?sslmode=disable"
./server -addr :8080 -images ./data/images
```

---

## Authentication & users

- The primary account (default username `owner`, display "Album Owner") is **seeded on every startup**; its password is `NULL` until the first login sets it. Configure with `ORBE_PRIMARY_USER` / `ORBE_PRIMARY_NAME`.
- **First login** (seeded account, no password) → the setup form creates the password and logs in.
- **Subsequent logins** → password only.
- Sessions are opaque tokens stored in Postgres (`sessions`), carried in an httpOnly `orbe_session` cookie (`Secure` when `ORBE_SECURE_COOKIES=true`, i.e. behind TLS).
- Adding another member later: seed another account (e.g. run `ingest -user member2 ...`, or insert a `users` row) — the login screen shows a user picker automatically when more than one account exists.

> Note: the app is private and meant to run behind your own deployment. Pre-auth `/api/auth/status` lists account display names so the login screen can render the picker; the very first visitor can claim a not-yet-set-up account's password, so set yours promptly after deploying.

---

## Per-user Google Drive sync

Each user connects **their own** Drive from the account menu → *Conectar Google Drive*:

1. In Google Cloud Console, create an **OAuth 2.0 Web application** credential. Add the redirect URI `…/api/drive/oauth/callback` (matching `ORBE_PUBLIC_URL`). Download the `client_secret.json`.
2. In the panel, upload that JSON and paste the **folder ID** (from the Drive folder URL `…/folders/<FOLDER_ID>`).
3. Click *Conectar con Google*, grant read-only access, and you're returned to the app — syncing starts immediately.

Each connected account gets its own polling loop and incremental Drive Changes cursor (`drive_accounts.page_token`); ingested photos are attributed to that user and broadcast over SSE. Tokens auto-refresh and are persisted.

---

## Migrating an existing SQLite database

If you ran the old single-user SQLite build, import it once with `migrate`. It seeds the primary user, copies all trips/photos (preserving IDs) attributed to that user, resets the identity sequences, copies the derived images, and migrates the old global Drive connection into that user's `drive_accounts` row.

```sh
# with docker compose (the migrate service is under the "tools" profile):
docker compose run --rm migrate \
  -sqlite            /import/orbe.db \
  -images-src        /import/images \
  -images-dst        /data/images \
  -drive-credentials /import/client_secret.json \
  -drive-token       /import/gdrive_token.json \
  -drive-folder-id   YOUR_FOLDER_ID

# or directly:
ORBE_DATABASE_URL=postgres://… ./migrate -sqlite ./data/orbe.db \
  -images-src ./data/images -images-dst /var/orbe/images
```

---

## API

All data endpoints require a valid session (cookie). The frontend shell and the auth endpoints are public.

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| `GET` | `/api/auth/status` | public | `{authenticated, user, users:[{display_name, needs_setup}]}` |
| `POST` | `/api/auth/setup` | public | `{username|user_id, password}` → set password (first login) + start session |
| `POST` | `/api/auth/login` | public | `{username|user_id, password}` → start session |
| `POST` | `/api/auth/logout` | session | end session |
| `GET` | `/api/auth/me` | session | current user |
| `GET` | `/trips` | session | list all trips |
| `GET` | `/photos` | session | `trip_id`, `country`, `bbox=minLat,minLng,maxLat,maxLng` |
| `PATCH` | `/photos/{id}` | session | update `lat`, `lng`, `caption` |
| `GET` | `/events` | session | SSE; emits `{"type":"photo_added","photo":{…}}` |
| `GET` | `/images/{key}` | session | WebP derivatives (private) |
| `GET` | `/api/drive/status` | session | current user's Drive connection state |
| `POST` | `/api/drive/credentials` | session | upload OAuth client JSON + folder id |
| `GET` | `/api/drive/connect` | session | start Google OAuth consent (redirect) |
| `GET` | `/api/drive/oauth/callback` | session | OAuth callback (stores token, starts sync) |
| `POST` | `/api/drive/disconnect` | session | disable this user's Drive sync |
| `GET` | `/` | public | embedded frontend (login lives here) |

---

## CLI reference

### `server`

```
-database-url       PostgreSQL DSN     [env: ORBE_DATABASE_URL / DATABASE_URL]   (required)
-addr               HTTP listen addr   [env: ORBE_ADDR,           default: :8080]
-images             WebP derivatives   [env: ORBE_IMAGES_DIR,     default: ./data/images]
-base-url           image URL prefix   [env: ORBE_BASE_URL,       default: /images]
-public-url         external base URL for the Drive OAuth redirect  [env: ORBE_PUBLIC_URL]
-secure-cookies     Secure flag on session cookies (prod/TLS)       [env: ORBE_SECURE_COOKIES, default: false]
-primary-user       seeded primary username                        [env: ORBE_PRIMARY_USER,  default: owner]
-primary-name       seeded primary display name                    [env: ORBE_PRIMARY_NAME,  default: Album Owner]
-sync-interval      Drive polling interval                         [env: ORBE_SYNC_INTERVAL, default: 5m]
-geocode            online reverse geocoding                       [env: ORBE_GEOCODE,       default: true]
-geocode-endpoint / -geocode-user-agent / -geocode-lang            [env: ORBE_GEOCODE_*]
-regeocode          re-geocode all photos at startup, then keep serving
```

### `ingest`

```
-database-url  PostgreSQL DSN   [env: ORBE_DATABASE_URL / DATABASE_URL]   (required)
-dir           directory to walk (required unless -regeocode)
-images        WebP derivatives [env: ORBE_IMAGES_DIR, default: ./data/images]
-user          attribute ingested photos to this username (created if missing)  [default: owner]
-geocode*      same geocoding flags as server
-regeocode     re-geocode existing DB photos and exit (skips -dir)
```

### `migrate`

```
-sqlite             path to the old SQLite database          [default: ./data/orbe.db]
-database-url       PostgreSQL DSN                           [env: ORBE_DATABASE_URL / DATABASE_URL]
-user / -name       primary account to attribute data to
-drive-credentials / -drive-token / -drive-folder-id   old Drive connection to import (optional)
-images-src / -images-dst   copy derived images between directories (optional)
```

---

## Data model

```sql
users (
  id, username UNIQUE, display_name,
  password_hash,            -- NULL until first-login setup
  is_admin, created_at
)
sessions      (token PK, user_id → users, created_at, expires_at)
drive_accounts(user_id PK → users, credentials_json, token_json, folder_id,
               page_token, enabled, last_sync_at, last_error)

trips  (id, name, start_date, end_date, cover_photo_id → photos, added_by → users)
photos (id, source_id UNIQUE, filename, taken_at, lat, lng, alt, country_iso,
        place, caption, trip_id → trips, blurhash, width, height,
        url_thumb, url_medium, url_full, added_by → users, created_at)
metadata (key PK, value)
```

`source_id` (SHA-256[:32 hex] of file content) prevents duplicate ingestion. `lat`/`lng`/`alt` are `double precision`; identity columns are `bigint GENERATED BY DEFAULT AS IDENTITY`. Timestamps stay ISO-8601 `Z` text so the JSON shape matches the frontend. Migrations live in `internal/db/migrations/*.sql` and are applied on startup (tracked in `_migrations`).

---

## Configuration

Copy `.env.example` to `.env` (git-ignored). Key variables:

```sh
POSTGRES_PASSWORD=change_me_to_a_local_database_password
ORBE_DATABASE_URL=postgres://orbe:YOUR_PASSWORD@db:5432/orbe?sslmode=disable
ORBE_PUBLIC_URL=http://localhost:8080      # must match the Drive OAuth redirect URI host
ORBE_SECURE_COOKIES=false                  # true behind TLS in production
ORBE_PRIMARY_USER=owner
ORBE_PRIMARY_NAME="Album Owner"
ORBE_GEOCODE_USER_AGENT="orbe/1.0 (you@example.com)"   # Nominatim policy
ORBE_SYNC_INTERVAL=5m
```

---

## Testing

```sh
# Provide a throwaway Postgres for the DB/integration tests (they skip if unset).
export ORBE_TEST_DATABASE_URL="postgres://orbe:orbe@localhost:5432/orbe_test?sslmode=disable"

# On macOS, run the complete CGo-dependent suite in Linux CI/Docker while the
# goheif limitation documented above remains unresolved.
go test ./internal/api ./internal/db ./internal/geo ./internal/storage
```

Each DB test runs in its own isolated Postgres schema (so the suite is parallel-safe) and skips automatically when `ORBE_TEST_DATABASE_URL` is unset. Covered: GPS conversion, point-in-polygon geocoding, blurhash, HEIC decode, EXIF orientation, the full ingest pipeline, and the auth/login flow. CI (GitHub Actions) runs `go vet` + `go test` against a Postgres service and builds all three binaries.

---

Released under the [MIT License](LICENSE).

---

## Deployment

```
dev   → docker compose up   (Postgres + server, ORBE_SECURE_COOKIES=false)
prod  → small Linux VPS; Caddy/nginx terminating TLS in front of the server.
        Set ORBE_SECURE_COOKIES=true and ORBE_PUBLIC_URL=https://your.domain
```

Backups: `pg_dump` the Postgres volume (the legacy `VACUUM INTO` advice was SQLite-only). Keep secrets (`.env`, OAuth client JSON, Drive tokens) out of the image and out of git.
