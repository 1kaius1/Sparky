# DEVELOPMENT.md - Local Development: Build and Run

Moved out of `CLAUDE.md` so it is read only when someone is setting up or running
a development environment, not at the start of every session. Former
`CLAUDE.md` sections "Build and Run", "Prerequisites", "Environment Setup",
"Database Setup", "First Run", "SuperAdmin Break-Glass Credential", "Backend"
and "Frontend" live here. For installing `sparky-server` as a packaged systemd
service, see `docs/SERVER.md`; for the agent, `docs/AGENT.md`.

---

## Prerequisites

```bash
# Go 1.26+
# PostgreSQL 14+
# No Node.js required - there is no frontend build step

# golang-migrate CLI, built with the postgres driver tag - required for
# Database Setup and Database Migrations below
go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
```

`go install` places the binary in `$(go env GOPATH)/bin` (commonly `~/go/bin`) -
make sure that directory is on `PATH`, or invoke it by full path.

Do not run `apt install python3-migrate` if your shell suggests it after a
`command not found` on `migrate` - that is an unrelated Python package with a
same-named but incompatible command. Only the `go install` command above
provides the real `golang-migrate` CLI these docs assume.

## Environment Setup

```bash
cp .env.example .env
# Edit .env with local development values - never commit .env
```

Production deployments never use a `.env` file - see "Configuration and Environment
Variables" below and `ARCHITECTURE.md` Security Considerations for how secrets are
actually delivered on bare metal, Podman, and Kubernetes.

## Database Setup

```bash
createdb sparky_dev
migrate -path migrations/ -database "${DATABASE_URL}" up
```

For a quick, disposable database instead of a persistent local install - useful for
testing a migration or a one-off run without touching a real dev database:

```bash
podman run --rm -d \
  --name sparky-postgres-test \
  -e POSTGRES_USER=sparky \
  -e POSTGRES_PASSWORD=sparky \
  -e POSTGRES_DB=sparky_dev \
  -p 5432:5432 \
  docker.io/library/postgres:16

# matches .env.example's DATABASE_URL exactly - no config changes needed
migrate -path migrations/ -database "postgres://sparky:sparky@localhost:5432/sparky_dev?sslmode=disable" up

# tear down when done - no volume is mounted, so nothing persists
podman stop sparky-postgres-test
```

## First Run

```bash
go run ./cmd/sparky-server setup
# Interactive CLI wizard - required before the server will serve normal routes.
# See ARCHITECTURE.md Security Considerations for why this is CLI-only, not a web wizard.
# Whether setup has run is inferred from whether the SuperAdmin break-glass
# password has been set (internal/httpapi's setupGate) - there is no separate
# setup-state flag. Until it has, every route responds 503 SETUP_REQUIRED;
# the running server picks up completion on the next request, no restart
# needed. This wizard does two things: sets that break-glass password - see
# "SuperAdmin Break-Glass Credential" below, whose prompt/hash/store logic it
# shares - and then, idempotently (skipped on a rerun if it already exists),
# bootstraps a default local-only "admin" account (tier Admin, display name
# "Admin") with a system-generated password printed once in plaintext. This
# is what makes break-glass a true recovery-only mechanism day to day - see
# SCHEMA.md Users' Local-only accounts subsection.
```

## SuperAdmin Break-Glass Credential

**Development**

```bash
go run ./cmd/sparky-server set-superadmin-password
# Interactive - prompts for a new password (with confirmation), no echo.
# Always overwrites unconditionally: shell access to run this already implies
# enough trust to reset it, which is the point of a break-glass credential.
# Never available through the web UI - see SCHEMA.md Break-glass credential
# and ARCHITECTURE.md Security Considerations.
```

**Production (systemd deployment)**

```bash
sudo -u sparky /opt/sparky/share/sparky-server/run-with-secrets-env.sh /opt/sparky/bin/sparky-server set-superadmin-password
# Same interactive behavior as development, but runs as the sparky service account
# with the full environment from /etc/sparky-server/secrets.env
```

## Backend

```bash
go run ./cmd/sparky-server
go run ./cmd/sparky-agent --config <path>   # see docs/AGENT.md
```

## Frontend

Nothing to build - templates and static assets are served directly by the Go binary
via `embed.FS`. Editing a template or a static file just requires a server restart
(or a dev-mode hot-reload flag, if added later) - no separate compile step.

## Real-Browser Tests

```bash
go test -tags realbrowser ./tests/realbrowser/...
```

Opt-in, local, not CI-gated (this repo has no CI workflow) - mirrors
`agent/runtime/containers/realdaemon_test.go`'s own `-tags realdaemon` convention:
skipped entirely without the tag, and skipped with a clear message (not a hard
failure) if a prerequisite tool isn't on `PATH`. Builds a real `sparky-server` (and,
for the `instance_health` test, a real `sparky-agent`) fresh from the current source
tree against a disposable Postgres, and drives a real headless Firefox over it -
closing the Known Issues rows that previously needed a one-off manual pass to verify
(see `PLANNING.md`'s 2026-12-01 Decisions Log entries for the manual passes this
replaces).

Prerequisites, beyond the `migrate` CLI already required above:

```bash
# podman - for the suite's disposable Postgres, same recipe as Database Setup above

# geckodriver - driven directly, not through a Selenium/WebDriver client library.
# Install from Mozilla's GitHub releases (the firefox-geckodriver apt package is a
# dead, transitional package on Debian/Ubuntu-family distros, including Linux Mint):
# https://github.com/mozilla/geckodriver/releases - extract the single binary to
# ~/.local/bin/geckodriver (or anywhere on PATH)
```

---

