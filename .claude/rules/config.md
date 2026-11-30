---
paths:
  - ".env.example"
  - "internal/config/**"
  - "cmd/sparky-server/**"
  - "deploy/**"
  - "scripts/packaging/**"
---

# Configuration and environment variable rules

Loaded when working on configuration, packaging or deployment files. Agent-only
variables are documented in `docs/AGENT.md`, not here.

## Configuration and Environment Variables

Configured exclusively via environment variables in production, per twelve-factor
convention. See `ARCHITECTURE.md` Security Considerations for exactly how these are
delivered on each deployment target (systemd `EnvironmentFile=`, Kubernetes Secrets
with `existingSecret` support, etc.). Agent-specific variables are documented in
`docs/AGENT.md`, not duplicated here.

| Variable                | Required | Default     | Description                                    |
|---------------------------|----------|-------------|--------------------------------------------------|
| `DATABASE_URL`           | Yes      | -           | Postgres connection string                       |
| `LDAP_SERVER_ADDR`       | Yes, as a group (see below) | - | On-prem AD server address                         |
| `LDAP_BIND_DN`           | Yes, as a group (see below) | - | Service account DN used to search for users       |
| `LDAP_BIND_PASSWORD`     | Yes, as a group (see below) | - | Service account password                          |
| `LDAP_BASE_DN`           | Yes, as a group (see below) | - | Search base for user/group lookups                |
| `LDAP_ACCESS_GROUP_DN`   | Yes, as a group (see below) | - | The dedicated AD group that gates login itself    |
| `SESSION_SECRET`         | Yes      | -           | Signing key for session cookies                   |
| `LISTEN_PORT`            | No       | `8080`      | Port to listen on                                 |
| `LOG_LEVEL`              | No       | `info`      | Log verbosity                                     |
| `LOG_FORMAT`             | No       | `json` (prod) / `text` (dev) | See `ARCHITECTURE.md` Logging   |
| `AUDIT_FORWARD_ENABLED`  | No       | `false`     | Enables the optional active syslog/GELF push - see `SCHEMA.md` Audit settings |
| `BREAKGLASS_ALLOWED_IPS` | No       | (empty, allow all) | IP/CIDR allowlist for the break-glass login route - see `.env.example` |
| `BREAKGLASS_LOGIN_PATH`  | No       | `/login/break-glass` | Path the break-glass login route is mounted at - see `.env.example` |
| `AUTH_RATE_LIMIT_MAX_ATTEMPTS` | No | `10`        | Per-source-IP attempt cap for `POST /login`/`POST /login/break-glass`, each throttled independently - see `.env.example` |
| `AUTH_RATE_LIMIT_WINDOW_SECONDS` | No | `300`     | Window (seconds) the above cap applies over before resetting |
| `SMTP_PASSWORD`          | No       | (empty)     | Password for the SMTP relay's user name (set on the Settings page); needed only for an authenticated relay - never stored in the database |
| `SMTP_CA_FILE`           | No       | (empty)     | Path to an extra PEM CA certificate to trust for the relay, beside the system roots (an internal CA) |
| `SPARKY_PUBLIC_URL`      | No       | (empty)     | The `http(s)://host[:port]` address people reach this server at; the links in emails use it, and a person cannot add their own email address without it |
| `AUTH_RECHECK_INTERVAL_SECONDS` | No | `3600`     | How long a session's AD login-gate group membership is trusted before it's re-verified against LDAP - see `PLANNING.md` Decisions Log |

The five `LDAP_*` variables above are validated as a single all-or-nothing
group, not individually required: either every one is set (AD login is
available, alongside local-only accounts) or none are (AD login is
unavailable - local-only accounts, created via the Users & permissions page
and bootstrapped by `sparky-server setup`, are the only way to sign in). A
partial set is a hard config error at startup - see `SCHEMA.md` Users' Local-
only accounts subsection.

Everything else that's user-configurable after first run (metrics export
destination, audit retention, permission overrides) lives in the database, set
through the UI or `sparky setup` - not as environment variables. See
`ARCHITECTURE.md` Security Considerations for why this split exists.

Rules governing configuration and secrets, for both binaries:
- Local config lives in `.env` (server) or a local secrets file (agent) - never
  committed
- `.env.example` is committed with all keys present and safe placeholder values; if a
  new environment variable is added, it must also be added to `.env.example` with a
  descriptive placeholder value and a comment explaining it
- Never hardcode any secret, key, token, or credential in source files
- Production secrets are managed by the deployment environment (systemd
  `EnvironmentFile=`, Kubernetes Secrets) - never in the repo
- Never hardcode platform-specific paths - `SPARKY_MODEL_STORAGE_PATH` and similar
  are always configurable, never assumed; use `filepath.Join`, never string
  concatenation, for path handling
