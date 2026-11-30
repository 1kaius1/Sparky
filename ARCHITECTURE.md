# Architecture

This document describes the technical architecture of Sparky. It is a stable
reference - update it when structural changes are made, not for every commit. It is
not loaded automatically: Claude Code reads the section for the area it is changing
(`grep -n '^## ' ARCHITECTURE.md` lists them), as `CLAUDE.md` instructs.

The full data model lives in the companion document `SCHEMA.md` - referenced
throughout this file rather than duplicated.

---

## Overview

Sparky gives AD-authenticated developers self-service control over loading LLM
inference engines onto a fleet of GPU hosts, with tiered permissions, full audit
logging, and live and historical hardware telemetry. It is two Go binaries: a central
web application (REST/JSON API, Server-Sent Events for live updates, htmx
server-rendered frontend) and a lightweight agent that runs on every compute node -
NVIDIA DGX Spark hardware and generic Docker/Podman GPU machines alike. The agent
dials out to the central app and holds a persistent WebSocket connection open; the
central app never initiates a connection into a compute node. Postgres is the single
source of truth for all persistent state. Hard constraints: compute nodes require
zero inbound network exposure - with one narrowly scoped, ephemeral, central-app-
brokered exception, peer-to-peer model transfer, whose full threat model is in
Security Considerations - and the application must run identically on bare-metal
Linux (systemd), Podman, and Kubernetes.

---

## Application Lifecycle

### Central app (`cmd/sparky-server`)

```
Start
 |
 v
[Entry Point]
 |
 v
[Config / Env Validation]      <-- fail fast if required env vars are missing
 |
 v
[Setup Check]                  <-- if minimal config doesn't exist, refuse to
 |                                  serve normal routes; direct operator to
 |                                  `sparky setup` (see Security Considerations)
 v
[Database Connection Pool]     <-- Postgres, verified before proceeding
 |
 v
[Middleware Stack Init]        <-- request ID, logging, recovery, auth, audit
 |
 v
[Route Registration]           <-- all routes registered before accepting traffic
 |
 v
[Start HTTP Listener]          <-- REST + SSE
 |
 v
[Block on Signal]              <-- SIGTERM / SIGINT triggers shutdown
 |
 v
[Graceful Shutdown]            <-- drain in-flight requests, close pool, exit
 |
 v
exit(0)
```

### Agent (`cmd/sparky-agent`)

```
Start
 |
 v
[Entry Point]
 |
 v
[Config / Env Validation]      <-- central app address, bearer token, node identity
 |
 v
[Runtime Backend Init]         <-- bare-metal exec, or Docker/Podman API client
 |
 v
[Telemetry Collector Init]     <-- nvidia-smi + /proc readers
 |
 v
[Dial Central App]             <-- opens persistent WebSocket, presents bearer token
 |
 v
[Command Loop]                 <-- receive commands, send telemetry/progress,
 |                                  reconnect with backoff on disconnect
 v
[Block on Signal]
 |
 v
[Graceful Shutdown]            <-- stop managed processes cleanly, close connection
 |
 v
exit(0)
```

### Signal Handling

| Signal  | Behavior                                                      |
|---------|----------------------------------------------------------------|
| SIGTERM | Graceful shutdown - drain in-flight work, then exit           |
| SIGINT  | Graceful shutdown - same as SIGTERM                            |

---

## Component Breakdown

### Central app

#### Entry Point
Reads environment, runs the setup check, initializes subsystems, registers routes,
starts the listener. No business logic - composition root only.

#### Configuration
Reads all config from environment variables, per twelve-factor convention. Validates
required values at startup; fails fast on anything missing or invalid. No other
package reads the environment directly.

#### Auth & Identity Provider
On-prem AD via LDAP bind today, behind an identity-provider interface so an OIDC/
Entra ID implementation can be added later without touching anything downstream of
"authenticated user + resolved group memberships." Login itself is gated by
membership in a dedicated AD group, separate from the tier-defining groups. Nested
group membership is resolved server-side via AD's `LDAP_MATCHING_RULE_IN_CHAIN`
extended match, not walked recursively in application code.

A session's own login-gate group membership is periodically re-verified against
LDAP while active, not just at login - `AUTH_RECHECK_INTERVAL_SECONDS` (default
1h) bounds how long a session is trusted before `RequireSession` re-checks it,
using the user's LDAP distinguishedName cached at login (`Users.ldap_dn`, see
`SCHEMA.md`) rather than requiring their password again. A definitive "no longer
a member" answer clears the session; LDAP itself being transiently unreachable
fails open instead, so an outage doesn't force every active session off mid-task
- see `PLANNING.md` Decisions Log for the full design and rejected alternatives
(a stateful session store with a kill switch, push-based revocation from AD).

Microsoft Entra ID sign-in is being built alongside this, as a required 1.0.0 item
(`docs/ENTRA_DESIGN.md` is the design, `PLANNING.md` the decisions). `internal/auth/
entra` is the sign-in half: OpenID Connect authorization code flow with PKCE as a
confidential client for one tenant, with ID-token verification done by
`go-oidc/v3` and the checks it does not do (nonce, tenant claim, a single audience)
done here. It is not wired into the server yet and is not an `IdentityProvider`:
a redirect-based sign-in cannot take a username and password, so the product wiring
(a later PR) reshapes the seam. It is tested against `internal/auth/entra/fakeentra`,
a strict fake tenant written from Microsoft's documentation, and checked against a
real tenant only through `cmd/sparky-entra-probe`; until a probe report has been
analysed it is "verified against a mock only".

#### RBAC & Permission Overrides
Resolves a session's tier (see `SCHEMA.md` Users), evaluates elevation rules, checks
Permission overrides for the download/delete grant, and short-circuits every check
for the SuperAdmin - the one identity in the system that bypasses authorization
entirely, the way root bypasses Unix permission bits.

#### Audit Middleware
Cross-cutting, not a service other components call directly. Wraps every
state-changing handler and writes to Audit log (`SCHEMA.md`) - including SuperAdmin
actions, which bypass the RBAC check but never bypass the audit write.

#### Alerts
`internal/alerts`: the in-app inbox for things that need a person's attention - see
`SCHEMA.md` Alerts. Producers inside the server call `Raise` when a condition appears
(today only `lifecycle` does: an instance that goes Dead) and `ResolveCondition` when
it clears; a repeat of an open condition updates one alert rather than adding another
(its dedupe key). Each alert is addressed to users and tiers; read and dismissed state
is per user, resolving closes it for everyone. The package owns who may see and act on
what - an alert not addressed to a viewer is simply not found - and the audit of
those actions, so the HTTP handlers stay thin. `internal/events` carries only a signal
with no history, so it cannot hold alerts; the service publishes `alerts_changed` on it
and each open browser refetches its own unread count for the sidebar badge (events name
no user). A daily job expires old alerts per the Settings page's retention. A new alert, or
one that becomes more severe, is also handed to an optional `Notifier` - the email service,
see Email below - which decides who is emailed; a repeat at the same severity is not news.

#### Email
`internal/mailer` is the SMTP client alone - connect, upgrade to TLS as configured, authenticate
if a user name is set, send one message - on `net/smtp` (no new dependency). It verifies the
relay's certificate against the system roots plus an optional extra CA file and has no way to
skip that, never falls back to clear text after a failed STARTTLS, never sends a password
over a clear-text connection to another machine, and refuses an address or header that
contains a line break. It tells a permanent refusal (a 5xx answer to the recipient or to the
message) from a transient failure, which decides retry. `internal/email` is everything around
it - see `SCHEMA.md` Email settings, Email queue, Email confirmations and Email digest items:

- **Queue and worker.** Anything that wants to send writes a row to the queue (`Enqueue`) and
  returns; a worker started in `main` claims due rows with a lease, sends them through the
  mailer and records the result, with a growing delay between attempts, so a relay outage
  never slows or fails the thing that wanted to send. Mail a day old is given up on.
- **Addresses.** An AD account's address is the directory's `mail` attribute, stored at every
  sign-in through a narrow interface (so `auth` and `httpapi` do not import `email`) and
  never edited in Sparky. A local account's is entered on `/account` and used only after its
  owner opens an emailed link and presses a button, or set by an Admin, who chooses whether
  to require that. The break-glass SuperAdmin is not a user and has no address.
- **Alert email.** `internal/alerts` tells a `Notifier` (the email service) about each new or
  escalated alert after it is stored; the notifier can neither fail nor delay the raise
  beyond a short bound. The email service asks the database for the people the alert is
  addressed to (same visibility rules as the inbox) who have an address, have not turned
  email off, and want that severity, and then either queues one email per person or adds the
  alert to their hourly or daily digest.
- **Digests.** Two jobs on the shared scheduler (below): hourly on the hour, and daily at the
  Admin-set time in the global time zone. A digest lists only alerts still open and not
  dismissed, so an alert fixed before the digest goes out never appears.
- **What an email contains.** The alert's title, severity, time, short summary and a link
  (`SPARKY_PUBLIC_URL`; omitted if unset). Never log or prompt content, and control
  characters and lengths are bounded so alert text cannot add headers or lines.

Email is optional: with it off, or no relay, alerts remain in the inbox and nothing else changes.

#### Application groups
`internal/groups`: named groups of people, mapped to one or more AD groups - see
`SCHEMA.md` Application groups. A creator searches the directory by name (service
account, 3-character minimum, results capped, nothing listed unprompted) and the chosen
group is re-read from the directory before it is saved, so the stored distinguishedName
is the directory's own and never what a browser posted. Membership is never queried
live: the service keeps a small cache of which *mapped* AD groups each AD user is in
(`user_ad_group_membership`), refreshed at sign-in and at the hourly session recheck
(`httpapi`'s `recheckAccessGroup` and `LoginService` call `RefreshUser` through a narrow
interface, so `httpapi` does not import `groups`), and filled once for everyone
already known when a group is mapped. A directory failure is logged and leaves the cache as
it was: it never blocks a sign-in or a recheck, the same fail-open posture as the existing
gate recheck. The directory side is `auth.GroupDirectory` (search, verify one group,
list a group's members, and which of a batch of groups a user is in), implemented by the
LDAP provider; a deployment with no AD configured passes none, the search is hidden and only
manual membership of local accounts works. Application groups are an alert audience
(`internal/alerts`, `internal/db`'s visibility query), and the foundation for team-shared
scheduled loads later.

#### Scheduler
`internal/schedule`: when a recurring job is due, kept apart from what the job does - see
`SCHEMA.md` Schedule settings. A `Spec` is chosen weekdays at chosen times of day, or every
N days (no free-form cron: two forms cover the need and are easy to validate and to describe
on a page). `Spec.Latest` returns only the newest occurrence in a window, so a run missed
while the server was down is owed once, never once per miss; a weekly schedule ignores
occurrences from before it was saved, and an every-N-days schedule runs the moment it is
saved. Everything is read in one global IANA time zone, set by an Admin and defaulting to
UTC (`schedule.Service`; the zone database is embedded in the binary, and `Local` and the
empty name are refused so a schedule never depends on the host). A local time the clocks
skip (daylight saving starts) runs at the first valid minute after the gap, and a repeated
one runs once; Go's own `time.Date` resolves a skipped time an hour *early*, which is why the
package does it explicitly. A `Runner` checks each job every 30 seconds (after a minute's
grace at startup, so the agents have reconnected), re-reading the job's schedule and the zone
each time, so a settings change needs no restart. It records that a run began *before*
running it and skips the run if it cannot: for a job that removes things, never twice
matters more than never missed.

#### Stale container monitoring
`internal/stalecontainers`: finds the containers a node's runtime still holds for instances
that have ended, and reports or removes them - see `SCHEMA.md` Stale container settings.
The server decides and triggers every removal; the agent only describes what it holds and
acts on a named instance. `Classify` is the safety boundary and a pure function: a running,
paused or restarting container is never touched whatever the database says, nor one whose
instance is starting, running or stopping, nor one whose record names another node; only
exited, dead and created containers can be stale (an unlabelled legacy-named one only once
exited); and it must have been stopped for the minimum age, an unknown stop time counting as
recent. A scan asks every online container node (`list_containers`, concurrently), matches
what comes back to `running_instances` in one lookup, and classifies it. A node that is
offline, does not answer or answers badly is reported as such and its containers are
unknown - never assumed absent - and if the instance lookup fails nothing is stale. Answers
are believed only from the node that was asked. Three entry points use the scan: a scheduled
run (`Job`, run by the Scheduler; Report raises alerts, Prune also removes), the Container
cleanup page's preview, and its per-row removal, which re-scans the node and refuses unless
that container is stale *now*, so a stale page cannot get a live container removed. Removals
go through `remove_container` one at a time (serialized across the schedule and the page,
because each archives a log through an upload path that holds only a few unfinished uploads
per node). A removal is audited, with the Admin who asked or the system for a scheduled run;
a container whose log cannot be archived is kept and raises a warning alert instead.

#### Node & Fabric Registry
CRUD for Nodes and Fabric groups. Fabric group membership is an explicit, manually
declared Admin action (the app cannot sense physical cabling) - see `SCHEMA.md`
Fabric groups.

#### Model Profile Management
CRUD for Model profiles and Profile cluster nodes. Validates that a clustered
profile's node set actually belongs to its declared fabric group, and that
`engine_params` matches the shape the selected engine adapter expects. A
profile's model (`model_ref`/`quantization`/`format`) is chosen from the
target node's own Node model inventory, not free-typed - the create/edit
form offers only that node's present entries, and `Service.resolve` confirms
the choice still names a present entry before persisting, ahead of the
database's own `model_profiles_target_inventory_fkey` (`SCHEMA.md` Model
profiles).

A profile also carries the environment its engine runs in, separate from the
engine's own flags: environment variables (`env`) and container-runtime options
(`container_options`, the equivalents of `docker run` flags). `internal/launchopts`
validates both and decides which container options reach into the host - those are
Admin-only (`rbac.CanSetHostContainerOptions`), and a PowerDev edit leaves them as an
Admin set them. They travel to the agent in `load_instance` and are applied by the
containers backend, through Podman's native API on a Podman node (`docs/AGENT.md`
Per-profile environment and container options).

#### Model Lifecycle Orchestrator
Owns "load" and "unload." Computes launch eligibility per node - Green (in cluster,
model present), Blue (in cluster, no model, but room to copy from another node -
offers a source list before proceeding), Red/Gray (not in cluster, or no model and no
room) - re-checking current Fabric group membership at launch time, not just at
profile-creation time. On a Red node, prompts rather than blocks: the operator can
choose to launch at reduced capacity (provided the head node specifically is not the
Red one) and relaunch at full capacity later once the missing node returns.
Translates the result into commands sent to the relevant agent(s) via the
agent-communication layer, and writes the outcome to Running instances and Running
instance nodes.

#### Model Transfer Orchestrator
Handles both Hugging Face downloads and peer-to-peer rsync replication, writing to
Model transfers and updating Node model inventory on completion. A peer transfer is
validated up front (both nodes connected, the source really has that inventory
entry, both have the SSH material the pull needs, a source interface resolved), then
brokered in two steps over the existing agent WebSocket: the source agent is asked
to authorize the destination's key for exactly this transfer, and only after it
accepts is the destination told to pull. Only the transfer's own destination may
report progress on it, and a terminal status revokes the source's authorization.
Also runs the destination-side "Check Destination" reachability test that gates
initiating a transfer. Computes the free-space side of the Blue-state eligibility
check.

#### Engine Provisioning
Dispatches a compiled-engine binary provisioning run to a node's Engine Transfer
Executor, writing to Engine transfers and updating Node engine inventory on
completion - the same shape as the Model Transfer Orchestrator above, but
Admin/SuperAdmin-gated (node-level infrastructure provisioning, not a PowerDev-
grantable capability like model store management). Backs two sidebar pages: "Engine
transfers" (the provisioning form and this history) and "Engine inventory" (a
Read-only view of Node engine inventory itself) - see `PLANNING.md`'s 2026-08-19
Decisions Log entries.

#### Metrics Ingestion & Retention
Polls agents for telemetry on an interval, writing one node-level row (Metrics - CPU,
system memory) plus one row per reported GPU (GPU metrics) per poll, and runs two
background jobs: downsampling raw data older than 6 months into aggregates, and
exporting those aggregates to the configured NFS or S3 destination (Metrics export
config).

#### Theme System
Resolves and lets a user customize their own color theme (`SCHEMA.md` Users'
`theme_preset`/`theme_custom_colors`/`theme_status_palette`), and lets an Admin
configure the system-wide default any viewer with no preference of their own
inherits (`SCHEMA.md` Theme settings) - either a built-in preset or a fully custom
theme uploaded as YAML, since the default row is the same three-column shape as a
user's own preference. Resolution happens once per full page render
(`internal/httpapi/render.go`'s `resolveTheme`), never on an htmx partial swap -
`<html>`'s `data-theme`/`data-status-palette` attributes and any custom-color
`<style>` override live in `base.html`, outside `#main-content`, so they survive a
swap untouched and the CSS variables they select cascade into whatever gets
swapped in regardless. All color/preset validation (the 8 preset names, the 15
whitelisted customizable CSS variables, `#RRGGBB` hex format) lives in one place,
`internal/rbac/theme.go`, shared by both the self-service path
(`rbac.Service.UpdateOwnTheme`) and the Admin-configured default's path
(`settings.Service.UpdateDefaultTheme`) - the latter is the Settings page's first
write path, everything else there having been read-only until this feature.

#### HTTP/API + Dashboard
REST/JSON for all actions, Server-Sent Events for live telemetry and transfer
progress push to the dashboard. Frontend is server-rendered Go templates with htmx
partial swaps - see Frontend section below. Two pages avoid a full-page htmx
refetch on every ~5s telemetry tick and instead patch themselves in place from a
small JSON endpoint: the Metrics page (`GET /metrics/chart-data`, chart data) and
the Dashboard's "Running instances" load strips (`GET /dashboard/live-data`,
per-instance recent GPU utilization/memory). Both are Read-only, unaudited, and
driven by `web/static/js/sse.js`'s `telemetry` listener calling each page's own
self-scoping updater.

#### Agent-Communication Layer
The only component that speaks the agent protocol (see Protocol below). Every other
central-app component that needs something to happen on hardware goes through this
layer rather than managing WebSocket connections itself.

### Agent

#### Runtime Backends
Pluggable, selected by a node's `runtime_backend` (`SCHEMA.md` Nodes) - not tied to
any particular hardware class:
- **Bare-metal**: execs the engine process directly, running as the `serviceloop`
  system account for direct filesystem access to model storage. Used when GPU
  passthrough isn't viable - e.g. a single-GPU workstation already using that GPU
  for its own host session, not something specific to DGX Spark hardware. A
  Spark's GB10 GPU supports passthrough to a container without affecting a
  display connected to it (NVIDIA's supported use case for that hardware), so a
  Spark can use the Docker/Podman backend below just as well.
- **Docker/Podman**: targets the standard Docker Engine API against either runtime's
  socket - Podman exposes a Docker-Engine-API-compatible socket, so one
  implementation serves both. GPU passthrough mechanism is chosen per
  `runtime_backend`, not standardized on one mechanism across both: Docker
  requests GPU access via `DeviceRequests{Driver: "nvidia"}` (the same mechanism
  `docker run --gpus all` uses, confirmed working against real production
  Docker/DGX Spark hardware), while Podman uses CDI (`nvidia.com/gpu=all`).
  Podman's Docker-compatible API cannot carry a CDI request - it silently drops
  it - so a container that needs a CDI GPU is created through Podman's native
  API (`agent/runtime/containers/libpod.go`) and then driven through the compat
  API like any other; see `agent/runtime/containers`' own doc comment for the
  empirical findings and `PLANNING.md`'s 2026-10-13 Decisions Log entry for the
  full history. Because a daemon can drop a GPU request without any error, the
  agent verifies passthrough rather than trusting the start: a per-launch check
  of what the container actually got, and `sparky-agent check-gpu` for an
  operator (`docs/AGENT.md` Verifying GPU passthrough).

#### Telemetry Collector
Reads `nvidia-smi` and `/proc/stat`, `/proc/meminfo`, `/proc/diskstats` directly -
the same technique proven by existing Spark-hardware Prometheus exporters, and one
that generalizes to any Linux box with an NVIDIA GPU without modification.
`nvidia-smi` is queried with an explicit GPU index field and reports one reading per
physical GPU it lists, not an aggregated value across all of them - NVIDIA-only by
design, since Sparky's engine adapters are CUDA-first and could never schedule
inference onto a non-NVIDIA GPU anyway. CPU and system memory stay node-level,
regardless of GPU count - including a node with no GPU at all (a CPU-only
inference engine): `nvidia-smi` not being present is detected once and logged
once, not treated as a per-tick failure, and never blocks CPU/memory telemetry
from being collected and sent.

#### Transfer Executor & Local Store Manager
Executes downloads and rsync replications, writing to node-local storage
(`/opt/sparky/serviceloop/models/` on a bare-metal host; a per-`runtime_backend`
configurable path on Docker/Podman hosts). Deletion of a local model copy to free
space is a distinct action from unloading a running instance - see `SCHEMA.md`
Permission overrides. Peer transfer is `agent/peertransfer`: the destination side
runs `rsync` over `ssh` as an outbound connection; the source side writes
per-transfer grant files and provides the two small commands sshd invokes (see
Peer-to-peer model transfer under Security Considerations).

#### Engine Transfer Executor
Bare-metal only. Downloads a maintainer-built compiled-engine release tarball
(`llamacpp` today) and its checksum from Sparky's own GitHub Releases, verifies it,
and extracts into a versioned install directory under `SPARKY_ENGINE_INSTALL_PATH`,
atomically repointing a `latest` symlink at the newly-installed version - see
`docs/AGENT.md` Engine binary provisioning and `SCHEMA.md` Engine transfers / Node
engine inventory. A separate component from the Transfer Executor above: different
source, mandatory checksum verification, and a versioned-install destination shape
rather than a plain downloaded file tree.

---

## Protocol

| Boundary | Protocol | Notes |
|---|---|---|
| Browser <-> Central app | REST/JSON + Server-Sent Events | SSE chosen over WebSocket - updates flow server-to-client only; actions are ordinary REST calls |
| Central app <-> Agent | Agent-initiated persistent WebSocket, JSON messages | Agent dials out and holds the connection open; central app never connects inbound to a compute node. Bearer token presented by the agent at connect time. Request-ID field on messages provides correlation over the shared channel |

REST/JSON was chosen over gRPC for both boundaries: consistency with vLLM's own
OpenAI-compatible convention, and approachability for an open-source audience (no
protobuf toolchain required to inspect traffic).

The agent WebSocket endpoint is `GET /agent/connect` - deliberately outside
`/api/v1` (`.claude/rules/http-api.md` API Conventions), since it's a WebSocket upgrade
authenticated by the node's own bearer token, not a REST call authenticated by a
session cookie. This is what `SPARKY_CENTRAL_URL` (docs/AGENT.md Configuration)
resolves to. The first message the agent sends after the upgrade must be a
`hello` envelope (`internal/agentproto`) carrying its node name and bearer
token; the central app replies with a `hello_ack` either way, using the same
generic rejection reason for an unknown node name and a wrong token, so the
handshake can't be used to enumerate registered node names.

Finding model copies that are on a node's disk but not in Node model inventory
uses one more command pair, `scan_models` / `scan_models_result`. An Admin
starts a scan from the Inventory page (`rbac.CanImportModels`, Admin and
SuperAdmin only); the command carries a scan id and no path, so an agent only
ever lists its own configured storage root. The result is matched to the scan
and to the sending node's authenticated identity, accepted once, and every
field in it is re-validated before it is shown. Nothing is imported until the
Admin ticks it; `inventory.Service.Import` then takes size and file name from
the stored result rather than the request, refuses an entry whose later delete
would remove neighbouring models in the same directory, and records the import
as `imported_model` in the audit log. The copy is stored as `present` with a
`NULL` `placed_via` - no transfer placed it (`SCHEMA.md` Node model inventory).
Scan results are held in memory for 15 minutes.

Saving a container's log before the agent removes the container uses another
pair, `container_log_chunk` (agent to central app) and `container_log_ack`
(central app to agent). The agent gzips the log and sends it as ordered chunks
of at most 16 KiB under one upload id, because a message over 32768 bytes
closes the connection; the central app (`internal/containerlogs`) rejects an
upload that is out of order, over 16 MiB compressed, over 64 MiB expanded, not
valid gzip, or whose size or SHA-256 does not match, and allows a node at most
four unfinished uploads. It takes the node from the authenticated connection
and links the log to a profile only through an instance that belongs to that
node. The chunk handler only buffers (it runs on the node's read loop); the
database write and the ack run off it. The agent removes the container only on
a stored ack. See `docs/AGENT.md` Container log archive.

Reading an instance's current output uses `fetch_logs` (central app to agent)
and the same `container_log_chunk` series back, tagged with the request's
`fetch_id`. The central app accepts such a series only from the node the
request went to and only while the page that asked is still waiting; the text
is shown and discarded, never stored. It waits up to 15 seconds and allows at
most two requests per node and eight overall. Saved logs expire after the
retention period in `container_log_settings` (Settings page, Admin): a daily
job deletes older ones and records the run in the audit log as the system.

Stale container monitoring uses two more command pairs. `list_containers` /
`list_containers_result` asks a node what Sparky containers its runtime holds, running or
not, and only describes: the answer is a numbered series of at most 30 containers a part
(a long list does not fit one 32768-byte message), with every string printable ASCII and
length-clipped so a part's size is bounded whatever a runtime reports. `remove_container` /
`remove_container_result` asks a node to remove one named stopped container. The agent
refuses unless the instance is not one it is running, the container is Sparky's (exact
uuid, never a looser pattern), and its state is exited, dead or created; then it archives
the log through the `container_log_chunk` series above and removes the container only on
a stored ack, without forcing, so a container that started in the instant after the check
is refused by the runtime itself. An older agent ignores both messages, so the scan reports
it as not answering. See `docs/AGENT.md` Stale container cleanup.

---

## Request Lifecycle

### Browser to central app

```
Browser -> Reverse Proxy (TLS termination) -> HTTP Listener
        -> Middleware Chain (request ID, logging, recovery, auth, audit)
        -> Router -> Handler -> Service Layer -> Repository -> Postgres
        -> (response flows back) -> HTTP Response
```

### Central app to agent

```
Service Layer -> Agent-Communication Layer -> WebSocket message (JSON, request ID)
              -> Agent Command Loop -> Runtime Backend / Transfer Executor /
                 Engine Transfer Executor / Telemetry
              -> WebSocket response/stream -> Agent-Communication Layer -> Service Layer
```

---

## Logging

- stderr; `text` in development, `json` in production
- Every log line within a request includes the request/correlation ID
- Never log: passwords, tokens, the break-glass credential, full request bodies with
  sensitive fields

---

## Error Handling

- Unhandled errors caught by recovery middleware; logged at CRITICAL; return 500
- 4xx logged at INFO; 5xx logged at ERROR with full context
- Raw database errors never exposed to the client
- Agent-side failures (e.g. a launch that doesn't fit in available memory) surface
  through Running instances' `error_message` field, not a generic 500 - the operator
  needs to know *why*, since resolving it means editing the profile's parameters

### HTTP Status Code Conventions

| Situation                               | Status Code |
|-----------------------------------------|-------------|
| Success (with body)                     | 200         |
| Created                                 | 201         |
| Success (no body)                       | 204         |
| Validation error                        | 400 / 422   |
| Unauthenticated                         | 401         |
| Unauthorized (no permission)            | 403         |
| Not found                               | 404         |
| Conflict (duplicate, constraint)        | 409         |
| Internal server error                   | 500         |
| First-run setup not complete            | 503         |

---

## Security Considerations

- Login gated by a dedicated AD group, separate from tier-defining groups; nested
  membership resolved via `LDAP_MATCHING_RULE_IN_CHAIN`
- Permission tiers are internal app state, not derived live from AD on every request
- SuperAdmin (break-glass) credential is isolated - stored so only the application
  process can read or validate it, set via an interactive CLI subcommand
  (`sparky set-superadmin-password`), never through the web UI
- `/login/break-glass` (both its browser form and its JSON API contract) can
  optionally be restricted to a configured IP/CIDR allowlist
  (`BREAKGLASS_ALLOWED_IPS`) - off by default, allowing from anywhere, same as every
  other optional security control in this project
- Every state-changing action is audited with no exceptions, including SuperAdmin's
- Agent authentication: bearer token, presented by the agent when it dials out.
  Chosen over mTLS for simplicity, consistent with the secret-handling approach below
- Secrets are read exclusively from environment variables everywhere - never a
  product-specific secret-store SDK compiled into the app. This is what makes every
  deployment target below work identically and what makes the app compatible with
  any external secret manager (Vault, cloud KMS-backed secrets) without any
  Vault-specific code: those tools all ultimately materialize a secret as something
  that looks like a normal environment source
  - **Bare metal**: a restrictive-permission env file (`chmod 0600`, owned by a
    dedicated service account), loaded via systemd's `EnvironmentFile=`. Root and the
    owning service account can read it; nothing else can
  - **Podman/Kubernetes**: Kubernetes Secrets, or Podman's equivalent. The Helm chart
    supports an `existingSecret` value so anyone running Vault, External Secrets
    Operator, or similar can point the chart at a Secret their own tooling manages,
    rather than only supporting inline values
- First-run setup is CLI-only (`sparky setup`), not a web wizard - avoids exposing an
  unauthenticated configuration surface on the network before setup completes.
  Requires shell access, matching the trust boundary ops already operates in via SSH
- GPU passthrough: Docker's native `nvidia` mechanism, and CDI on Podman (created
  through Podman's native API, see Runtime Backends) - known gotcha: CDI hooks can
  behave differently on Podman when writing to a read-only-mounted filesystem. The
  model-storage mount is always read-only, and a real run with it worked on rootless
  Podman 4.9.3 (2026-10-13); other Podman versions and hosts remain to be verified.
  Also: `nvidia-ctk` 1.20.1 writes CDI specs Podman 4.9.3 cannot parse (see
  `PLANNING.md` Known Issues)
- Model file lifecycle stays inside the app - sysadmin SSH access is for host-level
  concerns outside the app's managed storage, not for manually touching model files,
  so the database can stay authoritative without filesystem-reconciliation logic

### Peer-to-peer model transfer: the scoped exception to zero inbound exposure

Copying a model node to node needs a real data path between two hosts, and the
central app never proxies model bytes. That necessarily means one node accepts an
inbound connection from another - a genuine, deliberate exception to "compute nodes
require zero inbound network exposure". It is confined as narrowly as OpenSSH allows,
and this section is the complete statement of what is exposed and why it is
acceptable. It was security-reviewed as a merge gate (see `PLANNING.md` Decisions
Log).

**Shape.** The destination pulls (an outbound connection, like a Hugging Face
download); the source briefly accepts one inbound SSH connection. Real OpenSSH and
`rsync --server` are used - there is no custom transfer daemon and no `rsync --daemon`
(a standalone network service) anywhere.

**Persistent identity, ephemeral authorization.** Each node has a persistent SSH
client keypair generated locally by `sparky-agent setup` (only the public half is
ever reported; the private key never leaves the node), the same per-node,
never-shared shape as the bearer token. Authorization to use it is not persistent:
for each transfer the central app - over the already-authenticated agent WebSocket -
asks the source agent to authorize the destination's public key for exactly that
transfer.

**Mechanism.** The source agent writes a small grant file (transfer id, the
destination's public key and addresses, the model directory and file list the agent
itself resolved, an expiry) into a serviceloop-owned directory. sshd, through a
`Match User sparky-peer` block in a drop-in Sparky installs, calls
`AuthorizedKeysCommand` (`sparky-agent peer-authkeys`), which turns each unexpired,
unused grant into one authorized_keys line computed on demand:
`restrict,from="<destination addresses>",command="/opt/sparky/bin/sparky-agent
peer-serve <id>" <key>`. No authorized_keys file exists for the account, so no
shared file can be corrupted, and an expired grant stops working by itself - the
lines are computed at connect time, so expiry needs no cleanup to be effective and a
crashed agent can never leave a live authorization behind.

**Controls, in the order a connection meets them.**

1. *Network*: it is the distribution's own sshd, already present on the host
   (`openssh-server` is a package dependency). Sparky adds no listener. Only the
   `sparky-peer` account is affected by the drop-in; every other account's login is
   unchanged.
2. *Dedicated account*: the destination authenticates as `sparky-peer`, not
   `serviceloop`. It has a locked password, an empty root-owned home, group access to
   read downloaded models, and no access to serviceloop's private key (`.ssh` is
   0700), the agent's secrets, or the grant directory (it cannot create or alter
   grants). serviceloop keeps its `nologin` shell.
3. *sshd drop-in*: public-key only, no password or keyboard-interactive, no TTY, no
   TCP/stream-local/agent/X11 forwarding, no tunnels, no user rc. Validated with
   `sshd -t` at setup and rolled back if sshd rejects it.
4. *Key possession*: the destination's key must match a live grant. The key is
   validated as a bare `<type> <base64>` line on receipt by the central app and again
   by the source agent before it is written (`agentproto.ValidSSHPublicKey` - no
   comment, options, or newline can be smuggled into an authorized_keys line).
5. *`from=`*: the connection must come from one of the destination's known
   addresses. This is an additional restriction, never the only one - the key is the
   credential; addresses can be shared behind NAT.
6. *Forced command*: whatever the client asked to run is replaced by
   `peer-serve <id>`. It re-validates the grant, requires the connecting address
   (from sshd's `SSH_CONNECTION`, not the client) to be one the grant covers, and
   requires the client's command to be exactly `rsync --server --sender` with a
   short-flag cluster of plain options (no `-L`/`-k`/`-K` symlink following, no other
   long options beyond `--timeout=N` and `--safe-links`) and source path `.`. The
   command string is only pattern-matched, never given to a shell; the client's path
   is ignored. What is served comes from the grant: rsync runs with its working
   directory set to the model directory and relative sources only (named files as
   `./<name>`), so no absolute path from any input reaches rsync. For a GGUF entry
   with a concrete quantization only the matching file(s) are served, never sibling
   quantizations. File names come from third-party repositories, so a matching name
   that could be parsed as an rsync option or contains anything outside a
   conservative character set is refused when the grant is created and again when it
   is served (found by the security review; without it a repo could ship a file named
   like `--files-from=...-Q4_K_M.gguf` and have it read as an option).
7. *Single use*: `peer-serve` records the grant as used with an atomic `O_EXCL`
   marker before exec'ing rsync, so of two simultaneous connections one wins and a
   second finds nothing; the marker also makes `peer-authkeys` stop offering the key
   immediately. (The marker directory is the one place `sparky-peer` can write; it
   can only add markers.)
8. *Lifetime*: a grant expires after `SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS` (default
   2 hours) whether or not anything else happens; the central app also revokes it
   the moment the transfer reaches any terminal status; the agent sweeps stale
   grants at startup. Expiry is enforced at use, so a lost revoke or a stopped agent
   is never the only thing between a stale grant and abuse.

**Destination side.** The destination pins the source's sshd host key (reported at
its connect time) in a per-transfer `known_hosts` with `StrictHostKeyChecking=yes` and
`HostKeyAlgorithms` restricted to the pinned key's type, so there is no trust-on-
first-use window; a mismatch fails the transfer. It offers only its own identity
(`IdentitiesOnly`), `BatchMode`, no forwarding, dials a validated literal IP (never a
resolved name), and runs rsync with `--safe-links` so a symlink pointing outside the
transferred tree is never recreated. The destination directory is resolved locally
from the model reference and confined to model storage.

**Trust model and what is deliberately not defended.** The central app and its
WebSocket to each agent are trusted for authorization: whoever can make the central
app authorize a transfer can move a model between two nodes. That is the same trust
already placed in the central app to start any model, so this adds no new party. A
compromised destination node can pull only what a live, granted transfer covers and
only from an address the grant allows. A compromised *source* node can only refuse or
serve wrong bytes to its own transfers; it is not given any credential for the
destination. Model bytes travel over SSH (encrypted); their integrity is rsync's, not
a separate signature. Not defended: a hostile local user on the source host reading
world-readable model files (model storage is group/world readable by design), and
denial of service against sshd itself (an ordinary sshd exposure that exists with or
without Sparky).

**Operational notes.** A host whose sshd has `AllowUsers`/`AllowGroups` must permit
`sparky-peer`. A host whose `sshd_config` has no `Include` for
`/etc/ssh/sshd_config.d/` fails `sparky-agent setup` with a clear error rather than
silently running unrestricted. Removing the package removes the drop-in; purging also
removes the account.

---

## Deployment Model

Three supported targets, one binary each, sharing the same environment-variable
configuration surface:

- **Bare metal**: a packaged installer for the central app itself, mirroring the
  node agent's own install story - `.deb`/`.rpm` (built via `nfpm`) or a tarball
  with `install_server.sh` - see `docs/SERVER.md` for the full sequence.
  A dedicated `sparky` service account runs the process under systemd
  (`deploy/systemd/sparky-server.service`); Postgres is installed locally or
  pointed at a remote instance via config, unaffected by this packaging.
  Package installation only provisions the OS-level pieces (binary, unit,
  service account, an unfilled `secrets.env`) - `createdb`/`migrate`/
  `sparky-server setup` remain separate manual steps afterward, since those
  need a reachable database and interactive break-glass credential entry that
  an unattended package install can't provide. The node agent's own
  independent packaged install path - `.deb`/`.rpm` or a tarball with
  `install_agent.sh` - see `docs/AGENT.md` Build and Install - stays a
  separate build/package, not a shared one: agents and the central app never
  run on the same host anyway (see below), so nothing is gained by unifying
  them beyond the already-shared `/opt/sparky` prefix and nfpm tooling
- **Podman**: preferred runtime for compute nodes using the Docker/Podman backend
  (`SCHEMA.md` Nodes' `runtime_backend`); Docker-Engine-API compatibility means the
  agent's container-management code does not fork per runtime
- **Kubernetes**: Helm chart controlling the same parameters `sparky setup` would
  prompt for interactively; `existingSecret` support for bring-your-own secret
  management

Central app and its database always run on separate infrastructure from the compute
nodes - never on a Spark - so the break-glass recovery path stays independent of the
hardware it might be needed to fix, and so ops's SSH access to the control plane isn't
also SSH access to a GPU node mid-workload.

---

## Testing Strategy

Tests are categorized as automated (CI-gated) or manual (required sign-off before
release tagging). This split exists because several critical paths - multi-node GPU
coordination, CDI passthrough - cannot be exercised without real hardware and aren't
safe to fake convincingly in CI.

### Automated Tests (CI-gated)

All automated tests must pass before a merge or a release tag. This is a hard gate -
never suggest a PR or a tag with a failing automated test.

#### Unit Tests
Service layer with mocked repositories and a mocked agent-communication layer; no
real database or network.

#### Feature / Integration Tests
Full request path against a real test database. Agent-protocol tests run against a
fake agent implementation that speaks the WebSocket protocol without touching real
hardware.

### Manual Tests (required before release tagging)

Not run in CI, and not implied by automated tests passing. Each item below must be
explicitly confirmed by the releasing operator before a version is tagged.

- [x] Docker's native GPU passthrough (`DeviceRequests{Count:-1,
      Capabilities:[["gpu"]]}`, `NVIDIA_VISIBLE_DEVICES=all` - not CDI)
      confirmed against real DGX Spark hardware (2026-08-20): a real
      container launched with this exact contract, the GPU visible and
      claimed inside it, a real completion served, and GPU utilization
      measured rising during inference - see `PLANNING.md`'s 2026-08-20
      Decisions Log entry. The one narrower sub-question that entry left
      open - whether `containers.go`'s literal `DeviceRequests.Driver:
      "nvidia"` (as opposed to `docker run --gpus all`'s own CLI
      translation, which produces `Driver: ""`) actually works on this
      daemon - is now closed too, confirmed 2026-08-30 via Sparky's real
      HTTP-driven launch path end to end: see that date's Decisions Log
      entry
- [ ] CDI GPU passthrough full-stack run verified on Podman - the packaged agent
      as `serviceloop`, across Debian, Ubuntu, the RHEL family (Rocky/Alma/RHEL;
      Oracle Linux needs no separate pass), and SUSE Linux Enterprise Server -
      including the known read-only-filesystem hook behavior. The backend-level
      mechanism itself is already verified (rootless and rootful Podman 4.9.3,
      RTX 4090 laptop, 2026-10-13) - see `PLANNING.md`'s 2026-11-17 Decisions Log
      entries, which also cover Fedora and Amazon Linux (expected to work, not
      part of this required pass)
- [ ] Multi-node NCCL/MPI launch verified on physically linked Sparks (2+ nodes)
- [ ] Peer-to-peer rsync replication verified over the real cluster link (the
      mechanism itself - real sshd, forced command, grant lifecycle, host-key
      pinning, refusal of every off-script command, Debian and Rocky, mixed
      rsync versions - was verified between podman containers on 2026-09-25, see
      `PLANNING.md`; what remains is a real two-node run over the physical link,
      including transfer throughput on the chosen interface)
- [ ] Partial-GPU-offload engine (llama.cpp) verified on memory-constrained hardware
      (the 32GB RAM laptop target)
- [ ] Break-glass SuperAdmin login and first-Admin bootstrap flow
- [ ] `sparky setup` CLI wizard verified end-to-end on a fresh host, both apt and dnf
      targets
- [ ] Reduced-capacity launch and relaunch-at-full-capacity flow verified on real
      hardware
- [ ] A freshly built/published engine-release bundle
      (`scripts/build_engine_release.sh` + `scripts/publish_engine_release.sh`)
      actually boots and serves real inference on real target hardware -
      required for the first bundle of a given engine type, and again
      whenever the CUDA toolkit version or `CMAKE_CUDA_ARCHITECTURES` values
      change. A clean build proves the artifact shape is right; it does not
      prove the binary runs (wrong compute-capability target, glibc/ABI
      mismatch, missing runtime library are all real risks a successful
      compile doesn't rule out). Download the published tarball,
      independently re-verify its SHA-256, extract it, launch the engine
      against a real model, confirm it serves a real request, and confirm
      via `nvidia-smi` that GPU utilization actually rises during inference -
      on both real target architecture classes this tooling builds for, not
      just one. See `PLANNING.md`'s 2026-08-20 Decisions Log entry

- [ ] **Full GUI manual test plan written and executed.** Not yet written, on
      purpose: the GUI is still changing (the Models redesign - Inventory,
      Profiles, and peer-to-peer transfer - completed 2026-10-01, but v0.3.0
      clustering and other work ahead will change the GUI again), and a plan
      written against a moving interface goes stale before it is used. Once
      the GUI reaches its final
      release-candidate state, write a complete, step-by-step manual test plan
      covering every page and flow a user can reach (sign-in paths, Dashboard,
      Nodes, Inventory, Profiles, Transfers, Engines, Metrics, Users &
      permissions, Audit log, Settings, Account, theming) at each permission
      tier, in a real browser, then execute it and record the result here.
      Source material already exists from the Models redesign's ad hoc
      real-browser verification: Inventory Simple/Advanced toggle, download
      and peer copy, cancel and resume, incomplete-download cleanup, model
      delete, and live page refresh after each. See `PLANNING.md` Future Ideas

---

## Audit Log

Every state-changing action taken by any user - including the SuperAdmin - appends a
record to the audit log. Records are immutable. See `SCHEMA.md` Audit log for the
exact column layout.

Not recorded: read/view actions (dashboard polling, listing resources). This was a
deliberate scope decision - logging every dashboard refresh would drown out
meaningful signal for no real accountability benefit.

Alerts follow the same line, with the maintainer's decisions of 2026-10-26: listing
the inbox and the sidebar unread count are views and not recorded - like seeing a
mail's subject line without opening it. Opening an alert marks it read, which is a
state change and is recorded (`read_alert`, only on the unread-to-read transition),
as are marking it unread, dismissing it, resolving it and "mark all read" (one entry
with a count). Two exceptions are deliberate: an alert raised by the system, and its
automatic resolve when the condition clears, are not recorded (the alert row is the
record, and the triggering event is usually audited already). Email follows the same line:
changing relay settings, sending a test email, requesting, confirming or clearing an address,
an Admin setting someone's address and changing one's own delivery preferences are recorded
(`updated_email_settings`, `sent_test_email`, `requested_email_confirmation`,
`confirmed_email_address`, `cleared_email_address`, `set_user_email`,
`updated_email_preferences`), while the emails themselves, the directory refreshing an AD
account's address at sign-in, and digests are not - the queue is the record of what was sent. And, once the auditor
access work lands, opening or exporting the Audit log page will itself be recorded.

Retention: configurable, up to 24 months of local storage in Postgres (see
`SCHEMA.md` Audit settings).

### Long-Term Forwarding

Every audit record is emitted as a structured JSON log line (distinguishable from
general app logs) to the same stdout stream the app already writes JSON logs to in
production. This costs nothing extra to implement and needs no configuration: it
means a log shipper already watching that output - Filebeat via journald on bare
metal, via container log tailing on Podman, or via its standard DaemonSet pattern on
Kubernetes - picks up every audit record automatically, and ships it onward to
Elasticsearch, OpenSearch, Graylog, or anything else, without Sparky knowing or
caring which. Shipping, buffering, retry, and backpressure stay the shipper's job,
not the app's - Sparky's responsibility stops at writing well-structured logs.

Optionally, Audit settings can additionally enable active network-push forwarding
(syslog by default, GELF as an alternate) directly to a configured destination - for
environments that want Sparky to push straight to something like Graylog without
running a shipper at all. This is the secondary path, not the default; the stdout
stream above already covers the common case.

Forwarding is fire-and-forget and additive either way - it never gates or delays the
local write to Postgres, which remains authoritative. A forwarding failure is logged
but does not fail the action being audited.

---

## Deployment Topology

### Tenancy Model

- Model: single-tenant - one Sparky instance per organization
- Data isolation: not applicable - there is no cross-tenant concern by design (see
  Non-Goals in `PLANNING.md`)

### Scaling Model

- Horizontal scaling: not supported - single central-app instance. At the scale this
  is designed for (a handful of compute nodes), this is not a constraint
- Shared state: Postgres is the only shared state; no cache layer
- Static assets: embedded in the binary via `embed.FS`, served directly - no CDN

---

## Extension and Integration Points

- Public API: internal only at this time - the REST API serves the htmx frontend and
  is not currently published as a versioned external contract
- Event stream: Server-Sent Events for live telemetry and transfer progress, internal
  use only
- **Engine adapters**: the primary extension mechanism for what Sparky can run.
  vLLM and Aphrodite (full GPU residency) and llama.cpp-style engines (partial
  offload) ship first; adding another engine is implementing the adapter interface,
  not a schema change
- **Runtime backends**: the second extension mechanism, for what Sparky can run
  *on*. Bare-metal and Docker/Podman ship first; both speak to the same
  agent-communication layer
- Inbound/outbound webhooks: none

---

## Known Limitations

- No caching layer - all reads hit Postgres directly. Acceptable at the target scale
- No historical metrics until v0.3.0 - only live telemetry in earlier milestones
- CDI GPU passthrough on Podman is verified on one host only (Podman 4.9.3, rootless
  and rootful sockets, RTX 4090 laptop, 2026-10-13, at the backend level); the
  packaged agent as `serviceloop`, other Podman versions, and the full stack
  across Debian, Ubuntu, the RHEL family (SELinux), and SUSE Linux Enterprise
  Server are not yet verified - see `PLANNING.md`'s 2026-11-17 Decisions Log
  entries, which also cover Fedora and Amazon Linux (expected to work, not
  part of this required pass)

---

## Future Architectural Considerations

- OIDC/Entra ID as a second identity provider, activating the migration path the
  identity-provider interface was built for
- Additional engine adapters as the inference-serving ecosystem evolves
- Native Vault integration in the Helm chart, if a concrete need emerges (see
  `PLANNING.md` Future Ideas - deliberately not built speculatively)
