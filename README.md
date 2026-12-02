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
| `GATEWAY_DB_PATH` | `server.db_path` | SQLite path or DSN. |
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

## Tests

```bash
go test ./...
cd web && npm run test
```
