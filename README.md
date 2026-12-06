# ai-gateway

A Go implementation of the ai-gateway service: a single binary that fronts
multiple LLM providers behind OpenAI-, Anthropic-, and Responses-compatible
endpoints, with an admin API and an optional React console.

## Requirements

- Go 1.26+

## Getting started

```bash
go run ./cmd/server
```

The server listens on `0.0.0.0:8080` by default and creates `gateway.db` in the
working directory. Override with environment variables:

```bash
PORT=9090 GATEWAY_DB_PATH=/var/lib/ai-gateway/gateway.db go run ./cmd/server
```

## Configuration

Configuration is TOML, loaded from the path in `CONFIG_PATH`. When `CONFIG_PATH`
is unset the server starts from built-in defaults, so a config file is optional.
See `config.example.toml` for a commented starting point.

```bash
CONFIG_PATH=./config.toml go run ./cmd/server
```

Environment variables are applied **after** the file and take precedence over it,
uniformly for every variable in the table below:

| Variable | Overrides | Notes |
| --- | --- | --- |
| `CONFIG_PATH` | — | Path to the TOML file. |
| `HOST` | `server.host` | Bind address. |
| `PORT` | `server.port` | Must parse as an integer. |
| `LOG_LEVEL` | `log_level` | `debug`, `info`, `warn`, `error`. |
| `GATEWAY_CORS_ORIGINS` | `server.cors_origins` | Comma-separated list. |
| `GATEWAY_DB_PATH` | `server.db_path` | SQLite path or DSN (backward compat). |
| `GATEWAY_DB_DRIVER` | `server.db_driver` | Database driver: `sqlite` (default) or `postgres`. |
| `GATEWAY_DATABASE_URL` | `server.database_url` | Connection string/URL for the selected driver. |
| `GATEWAY_DB_HARDEN_READONLY_MAIN` | `server.harden_readonly_main` | See below. |
| `GATEWAY_TRUST_PROXY` | — | `1`/`true`/`yes` to trust `X-Forwarded-*`. |
| `STATIC_DIR` | — | Directory of the built SPA bundle. |

`GATEWAY_DB_HARDEN_READONLY_MAIN` accepts `true`/`false`/`1`/`0`/`yes`/`no`/
`on`/`off`/`enabled`/`disabled`. Like every other variable it overrides the
file, and a malformed value is a startup error.

### Database permissions

The SQLite file is created `0600` and its directory `0700` when the server
creates it. Pre-existing directories are never chmod-ed, since they may be
shared or owned by another user. The `-wal`, `-shm`, and `-journal` sidecars are
tightened to `0600` after WAL is enabled and again after migration.

A read-only DSN (`mode=ro`) never mutates the main database file, because a
snapshot may be intentionally world-writable so other processes can write to it.
Set `harden_readonly_main = true` to clear only the world-write bit on the main
file (`0666` → `0664`); group write is deliberately preserved so group-shared
databases keep working. Sidecar files are always tightened, since they are
transient artifacts of this connection.

Hardening failures are logged at `Warn` when hardening was requested and at
`Debug` otherwise. A read-only filesystem (`EROFS`) warns once per path rather
than on every startup, because the on-disk mode is unchanged and a later
read-write remount would re-expose the file.

### Request timeouts

`timeout_ms` bounds every upstream request. Streaming requests
(`"stream": true`) get **twice** that deadline so long-running streams stay
usable, but they are still bounded — an abandoned stream cannot hold a
connection and its goroutine indefinitely.

## Endpoints

### Operations

- `GET /health` — liveness, returns `{"status":"ok"}`.
- `GET /ready` — readiness; pings the database.
- `GET /metrics` — Prometheus text format (`ai_gateway_requests_total`,
  `ai_gateway_requests_by_status`, `ai_gateway_uptime_seconds`,
  `go_goroutines`).

### Inference

- `GET /v1/models` — list advertised models.
- `POST /v1/chat/completions` — chat completions (streaming supported).
- `POST /v1/embeddings` — embeddings.
- `POST /v1/messages` — Anthropic messages (native, or bridged over chat).
- `POST /v1/responses` — Responses API (native, or bridged over chat).
- `GET /v1/auth/whoami` — identity for the supplied API key.

`/v1/messages` and `/v1/responses` use a native provider when one is configured
with the matching `api_type`, and otherwise bridge to a chat-completions
provider.

### Admin

All admin routes require an authenticated admin session, except the setup and
login routes.

- `GET /api/admin/setup/status` — whether first-run setup is required.
- `POST /api/admin/setup` — create the initial admin (one-time).
- `POST /api/admin/auth/login` — log in, sets the session cookie.
- `GET /api/admin/auth/session` — current session.
- `POST /api/admin/auth/logout` — log out.
- `GET|PUT|DELETE /api/admin/runtime` — runtime settings (default model).
- `GET|POST|PUT|DELETE /api/admin/providers` — provider configuration.
- `POST /api/admin/providers/fetch-models` — probe a provider for its models.
- `GET /api/admin/sessions` — active admin sessions.
- `GET /api/admin/config` — effective configuration.
- `GET /api/admin/logs` — recent request logs.
- `GET /api/admin/usage` — usage counters.
- `GET /api/admin/audit` — audit trail.
- `GET|POST|DELETE /api/admin/models` — model catalog.
- `GET|POST|DELETE /api/admin/api-keys` — API keys.
- `GET|POST /api/admin/users` — list / create users.

### Static console

When `STATIC_DIR` is set, or `web/dist` exists relative to the working
directory, the built SPA is served at `/` with an `index.html` fallback for
client-side routes. Otherwise `/` is not registered.

## Admin persistence

Admin users, the setup-complete flag, the model catalog, and API keys are stored
in SQLite and survive restarts. Admin sessions, request logs, usage counters, and
the audit trail are held in memory and reset on restart.

Admin accounts are created through the first-run setup flow at `/admin`. Once an
admin exists, setup is disabled. `GATEWAY_ADMIN_USERNAME` and
`GATEWAY_ADMIN_PASSWORD` are not supported.

## Build

```bash
go build -o bin/ai-gateway ./cmd/server
```

## Test

```bash
go test ./...
```

## Frontend

The `web/` directory is a Vite + React 19 app built on the Astryx design system,
with client-side data fetching (TanStack Query) against the Go API.

```bash
cd web
npm install
npm run dev   # http://localhost:5173, proxies /health, /v1, /api to :8080
npm run build # outputs to web/dist
```

The Go server stays a pure JSON API; run it separately (`go run ./cmd/server`)
during development. To serve the built bundle from the Go server, run
`npm run build` and start the server from the repo root, or point `STATIC_DIR` at
`web/dist`.

## Docker

Two compose files are provided:

| File | Purpose | Image | Database | Config | Restart |
|------|---------|-------|----------|--------|---------|
| `docker-compose.yml` | **Development** — builds from source, live-reload, debug logging | built from `Dockerfile` (`dev` target) | Ephemeral (`/tmp/gateway.db`) | `config.example.toml` | `no` |
| `docker-compose.prod.yml` | **Production** — pre-built image, PostgreSQL backend | `ghcr.io/devstroop/ai-gateway:<pinned tag>` | Postgres volume (`ai-gateway-postgres-data`) | mounted read-only from the host | `unless-stopped` |

> ⚠️ **The default `docker-compose.yml` is for development only.** It stores the
> database in the container's ephemeral `/tmp`, mounts your source tree
> read-write, forces `debug` logging, and disables auto-restart. Running it in
> a production-like environment silently loses all gateway data on every
> restart. Production deployments must use `docker-compose.prod.yml`.

### Configuration variable semantics

The two files take their inputs from differently-named host variables because
they mount the config file in different ways. `CONFIG_PATH` is always the path
*inside the container* for the application itself; the host-side variable you
set differs per file, and the two are **not** interchangeable:

| File | Host variable | Refers to | Default | Container `CONFIG_PATH` |
|------|---------------|-----------|---------|-------------------------|
| `docker-compose.yml` | `GATEWAY_CONFIG_CONTAINER_PATH` | path **inside** the container (must start with `/app/`) | `/app/config.example.toml` | same as `GATEWAY_CONFIG_CONTAINER_PATH` |
| `docker-compose.prod.yml` | `CONFIG_PATH` | path **on the host** to the TOML file | *required* | `/etc/ai-gateway/config.toml` |

A value that is valid for one file is invalid for the other — do not copy
values between them.

### Migrating from the previous compose layout

Before this change, `docker-compose.yml` *was* the production file: it ran a
container named `ai-gateway`, stored the database on the `ai-gateway-data`
volume, and restarted automatically. It is now the development file.

**Existing deployments must switch to `docker-compose.prod.yml`.** Running
`docker compose up -d` against the new default file is not a safe upgrade — it
starts an empty database, and it can fail outright:

- the old container is still named `ai-gateway` and holds port `8080`, so the
  new dev container (`ai-gateway-dev`) cannot bind the port until the old one
  is removed
- the `ai-gateway-data` volume is no longer mounted by the dev file, so the
  existing database would look "lost" while the volume still exists
- `docker-compose.prod.yml` also uses the container name `ai-gateway`, so it
  cannot start while the old container exists

Migration steps:

```bash
# 1. Stop and remove the old stack. This leaves named volumes untouched.
docker compose down

# The old production container may have a different service name
# (ai-gateway vs ai-gateway-dev) and may not be removed by `docker compose down`.
# If it persists, remove it manually:
docker rm -f ai-gateway 2>/dev/null || true

# 2. Start the production stack.
# CONFIG_PATH is a path ON THE HOST — use a relative path from the project
# directory or an absolute path. This example uses a local config.toml.
AI_GATEWAY_VERSION=1.2.3 CONFIG_PATH=./config.toml \
  docker compose --env-file stack.env -f docker-compose.prod.yml up -d
```

`docker compose down` removes containers and networks but **not** named
volumes. Because `docker-compose.prod.yml` lives in the same directory, it
resolves the same project name and therefore reattaches the very same
`ai-gateway-data` volume — the database is preserved.

> **Note on Go cache volumes:** The old `docker-compose.dev.yml` used volumes
> named `go-mod-cache` and `go-build-cache`. The new `docker-compose.yml`
> uses `ai-gateway-go-mod-cache` and `ai-gateway-go-build-cache`. The old
> volumes will be orphaned (they persist but are no longer mounted), and the
> new ones start empty. To clean up the old volumes:
> ```bash
> docker volume rm ai-gateway_go-mod-cache ai-gateway_go-build-cache 2>/dev/null || true
> ```
> (The prefix `ai-gateway_` is the default Compose project name; adjust if you
> used a custom project name.)

If the old stack was started outside Compose, remove the container manually so
the port and the name are released first:

```bash
docker rm -f ai-gateway
```

### Development

> **Requires `DEV_MODE` to be set** — the development compose file hard-fails
> at parse time without it. The Makefile `check-dev` target enforces the
> documented convention `DEV_MODE=1` specifically, but the compose file itself
> accepts any non-empty value. All examples below use the convention.

```bash
DEV_MODE=1 docker compose --env-file stack.env up --build
# or with custom port:
DEV_MODE=1 PORT=9090 docker compose --env-file stack.env up --build
```

- Source code is mounted at `/app` for live editing
- Go module/build caches are persisted in named volumes
- Database is ephemeral — data is **lost on container restart**
- Log level is hardcoded to `debug`
- Config defaults to `config.example.toml` (tracked in git). To use your own
  local config instead, copy it and point the container at it — `config.toml`
  is already gitignored:

  ```bash
  cp config.example.toml config.toml
  DEV_MODE=1 GATEWAY_CONFIG_CONTAINER_PATH=/app/config.toml docker compose --env-file stack.env up --build
  ```

  `GATEWAY_CONFIG_CONTAINER_PATH` is the path **inside** the container; the
  whole repo is mounted at `/app`, so it must start with `/app/`. Because the
  config lives inside the repository mount, edits made on the host are picked
  up on restart regardless of how your editor writes the file.

### Production

```bash
AI_GATEWAY_VERSION=1.2.3 CONFIG_PATH=./config.toml \
  docker compose --env-file stack.env -f docker-compose.prod.yml up -d
```

> ⚠️ **The version format is only validated by `make check-prod`.** Running
> `docker compose -f docker-compose.prod.yml up` directly will accept any
> non-empty `AI_GATEWAY_VERSION` (including `latest`, `main`, or `1.2`).
> Always run the pre-flight check before deploying.

Both variables are **required** — Compose fails fast with an explanatory
message if either is missing, rather than starting with an empty image tag or
a malformed volume mount.

- `AI_GATEWAY_VERSION` — pins the image to an immutable release tag. There is
  deliberately no `latest` fallback, so production deployments are
  reproducible. Use a full release tag such as `1.2.3` (a `-suffix`
  pre-release such as `1.2.3-dev` is allowed; the `v` prefix is **rejected**
  because the release workflow publishes tags without it). Floating tags —
  `latest`, `main`, or a bare minor tag such as `1.2` — are rejected by
  `make check-prod`.
- `CONFIG_PATH` — path **on the host** to the production config file, mounted
  read-only at `/etc/ai-gateway/config.toml`. A relative path is resolved
  against the **Compose project directory** — the directory containing
  `docker-compose.prod.yml` — *not* the shell's working directory. Both
  relative and absolute paths must resolve (after symlink resolution) to a
  location inside the project directory; absolute paths outside the project are
  rejected. Use a path within the project to avoid ambiguity.
- Uses `ghcr.io/devstroop/ai-gateway` image
- Persistent named volume for database
- Configurable log level via `LOG_LEVEL` env var (defaults to `info`)
- Auto-restarts on failure or host reboot

Pre-flight the required values before deploying:

```bash
make check-prod AI_GATEWAY_VERSION=1.2.3 CONFIG_PATH=./config.toml
```

`make check-prod` also runs `make check-stack`, which validates that
`stack.env` exists and defines the required database variables (including
`GATEWAY_DB_DRIVER`) with a consistent `POSTGRES_PASSWORD` /
`GATEWAY_DATABASE_URL`. Running `docker compose ... up` directly does **not**
re-validate `stack.env`, so always run the pre-flight check first.

This verifies that `AI_GATEWAY_VERSION` is set and is a pinned release tag,
that `CONFIG_PATH` points to an existing readable file (inside the project
directory, with symlinks resolved for both relative and absolute paths),
and that the image tag exists in the registry. **A missing tag is a hard
failure** (matched by registry-specific error codes: `MANIFEST_UNKNOWN`,
`NAME_UNKNOWN`, `manifest unknown`, etc.); **registry authentication
issues are also treated as hard failures** (on private registries, missing
images often return 403/denied). Only architecture mismatches or transient
network errors are downgraded to warnings. If the registry cannot be
reached or returns an unexpected error, the check reports a warning and
does not guarantee the tag exists — a green run does not replace
`docker pull` verification. The image reference is read back from the
compose file itself, so the check always validates exactly the image that
would be deployed.

## Tests

```bash
go test ./...
cd web && npm run test
```
