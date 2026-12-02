# AGENT.md - Sparky Agent (Service/Daemon, Go)

Companion to `CLAUDE.md` and `ARCHITECTURE.md`, scoped to `cmd/sparky-agent`. Read
this before touching anything under `agent/` or `cmd/sparky-agent/`. General Go style
and workflow rules still come from `CLAUDE.md` - this file covers what's specific
to running as a background daemon on compute hardware rather than a web app on
general-purpose infrastructure.

---

## Project Overview

The agent runs on every compute node - an NVIDIA DGX Spark or a generic GPU host,
using whichever runtime backend fits its own GPU-passthrough situation (`SCHEMA.md`
Nodes' `runtime_backend`: `docker` / `podman` / `bare-metal`) - and does four things
on the central app's behalf: manages the lifecycle of
inference engine processes, collects hardware telemetry, executes model transfers
(downloads and peer-to-peer replication), and reports its own health. It connects
*outbound* to the central app over a persistent WebSocket and never accepts inbound
connections itself - see `ARCHITECTURE.md` Protocol for why.

---

## Tech Stack

| Component       | Choice                                      | Reason                                   |
|------------------|------------------------------------------------|---------------------------------------------|
| Language        | Go                                             | Shared with the server; single toolchain |
| Config format   | Environment variables                          | Consistent with the server, not the generic Service-type default of `~/.app_name/config.yaml` - see Configuration below |
| Transport       | Agent-initiated persistent WebSocket, JSON     | See `ARCHITECTURE.md` Protocol             |
| Container mgmt  | `github.com/moby/moby/client` (Docker Engine API) | Targets Docker and Podman identically - see CLAUDE.md Tech Stack for the import-path rename note |
| GPU passthrough | `nvidia` mechanism (Docker) / CDI via Podman's native create API (Podman) - see `runtime.GPUDeviceMechanism` | Chosen per `runtime_backend`, not one mechanism standardized across both - Podman's Docker-compatible API silently drops a CDI request, so only the create call goes through its native API; everything else stays on the compat API (see `ARCHITECTURE.md` Runtime Backends) |

---

## Repository Layout

See `CLAUDE.md` for the full repo tree. Agent-specific code lives under:

```
agent/
- connection/          # Connection goroutine: dial, hello/auth handshake, heartbeat, reconnect-with-backoff
- provision/           # serviceloop account, model storage dir, GPU-group membership - see `sparky-agent setup` below
- runtime/
  - baremetal/      # Direct process exec, runs as `serviceloop` - for hosts without GPU passthrough, not specific to Spark
  - containers/      # Docker/Podman: shared Docker-Engine-API-compatible backend
- gpucheck/            # GPU passthrough probe behind `sparky-agent check-gpu` - see Verifying GPU passthrough below
- telemetry/          # nvidia-smi and /proc collectors
cmd/sparky-agent/      # Entry point; `setup` subcommand (agent/provision's only caller)
deploy/
- systemd/sparky-agent.service   # Unit file, shared by all three install methods below
- secrets.env.template            # Config template - see Configuration and Data Storage
scripts/
- install_agent.sh     # Tarball installer
- uninstall_agent.sh   # Tarball uninstaller (--purge to also remove serviceloop/secrets.env)
- build_packages.sh    # Builds all three artifacts (amd64 + arm64) into dist/ - maintainer-facing
- packaging/            # nfpm config, scriptlets, and the shared install logic they call -
                        # see Install (bare metal) below
```

---

## Build and Install

### Build

```bash
go build -o bin/sparky-agent ./cmd/sparky-agent
```

Cross-compilation for the Spark's ARM64 CPU and x86_64 workstations works with
standard `GOOS`/`GOARCH` - no special tooling needed even from within the monorepo:

```bash
GOOS=linux GOARCH=arm64 go build -o bin/sparky-agent-arm64 ./cmd/sparky-agent
GOOS=linux GOARCH=amd64 go build -o bin/sparky-agent-amd64 ./cmd/sparky-agent
```

### Install (bare metal)

Three install methods, all producing the same end state (binary, systemd unit,
`serviceloop` service account, GPU-group membership, an empty `secrets.env` to
fill in) - built by `scripts/build_packages.sh` via [nfpm](https://nfpm.goreleaser.com)
into `dist/` (see PLANNING.md Decisions Log for why nfpm over hand-rolled
`dpkg-deb`/`rpmbuild` or GoReleaser). All three land the binary at
`/opt/sparky/bin/sparky-agent`, with a `/usr/local/bin/sparky-agent` symlink for
convenience (`/opt/sparky/bin` isn't on any distro's default `$PATH`).

**.deb** (Debian/Ubuntu):

```bash
sudo apt install ./sparky-agent_<version>_<arch>.deb
```

**.rpm** (RHEL/Fedora/Rocky/Alma):

```bash
sudo dnf install ./sparky-agent-<version>-1.<arch>.rpm
```

RPM has no equivalent of `apt purge` - `%postun` scriptlets only ever receive a
numeric install-count, with no "and delete everything" signal the way dpkg's
`purge` argument provides. `dnf remove` stops and disables the service and
removes the binary, same as `apt remove`, but leaves `serviceloop` and
`/etc/sparky-agent` in place; a copy of `purge_rpm.sh` is left behind at
`/usr/local/sbin/sparky-agent-purge.sh` specifically so a full cleanup command is
always available on the box after removal:

```bash
sudo dnf remove sparky-agent
sudo /usr/local/sbin/sparky-agent-purge.sh   # optional - removes serviceloop + /etc/sparky-agent
```

**Tarball** (any systemd-based distro):

```bash
tar xzf sparky-agent-<version>-linux-<arch>.tar.gz
cd sparky-agent-<version>-linux-<arch>
sudo ./install_agent.sh
```

Not package-manager-owned, so the systemd unit installs to
`/etc/systemd/system/sparky-agent.service` instead of the `.deb`/`.rpm` packages'
`/usr/lib/systemd/system/sparky-agent.service`. `sudo ./uninstall_agent.sh
[--purge]` reverses it - a copy is also persisted at
`/opt/sparky/share/sparky-agent/uninstall_agent.sh` so it can be run later even if
the original tarball is gone.

All three methods invoke `sparky-agent setup` (see below) after placing the
binary, which:
- Creates the `serviceloop` service account (bare-metal hosts use this account -
  see SCHEMA.md Nodes), with its home directory at `/opt/sparky/serviceloop`
  (0750, owned by `serviceloop`) rather than the default `/home/serviceloop` -
  the systemd unit's `ProtectHome=true` makes `/home/*` inaccessible to the
  running process, so this sidesteps that entirely instead of needing an
  exception carved out. This is also the parent of
  `SPARKY_MODEL_STORAGE_PATH`'s default (see Configuration below) -
  a purge deliberately leaves its contents (real downloaded model data) in
  place, same reasoning as leaving `secrets.env` behind on a plain `remove`.
  Also joins the account to whichever of the `video`/`render` groups actually
  exist on this distro/driver combination (both are joined if both exist -
  which one actually gates GPU device access varies)
- On a `docker`-backend node, joins `serviceloop` to the `docker` group so the
  agent can reach the Docker socket. Unlike `video`/`render` this is gated on
  the node's configured backend (`SPARKY_RUNTIME_BACKEND` in the environment,
  else `/etc/sparky-agent/secrets.env`), not on the group merely existing:
  `docker` group membership is root-equivalent on the host, so a bare-metal
  node that happens to have Docker installed is never given it. A fresh
  install runs this before `secrets.env` is filled in, so setup reports it as
  "not needed yet"; after setting `SPARKY_RUNTIME_BACKEND=docker`, run
  `sudo sparky-agent setup` once more (every later upgrade re-runs it
  automatically) and restart `sparky-agent` if it is already running, since a
  group change only reaches new processes. Podman is not covered - its socket
  access is not governed by a `docker` group
- Generates the node's SSH identity for peer-to-peer model transfer if it has
  none yet (see SSH identity and network interfaces below) - never overwrites
  an existing key
- Install `/etc/sparky-agent/secrets.env` (0600, owned by `serviceloop`) from the
  packaged template, but only if it doesn't already exist - an upgrade never
  overwrites an already-configured secrets file
- Enable the systemd unit but deliberately do **not** start it - an unconfigured
  `secrets.env` would just crash-loop. Fill in the real values (see Configuration
  below), then:
  ```bash
  sudo systemctl start sparky-agent
  ```
- On an upgrade of an already-running install, safely restart the service onto
  the new binary automatically - see Signal Handling below for why an agent
  restart doesn't disrupt an already-loaded model on the container-runtime
  backend

Only the owning service account and root can read `secrets.env` - see
`ARCHITECTURE.md` Security Considerations for the reasoning.

#### `sparky-agent setup`

```bash
sudo sparky-agent setup
```

Creates/verifies the `serviceloop` system account, its model storage home
directory, and its GPU-passthrough group membership (`agent/provision`) -
idempotent, safe to re-run. Requires root; exits with a clear error otherwise
(no other subcommand in either binary self-checks this, but no other
subcommand needs `useradd`/`usermod` either). All three install methods above
call this automatically after placing the binary - running it by hand is only
needed for diagnostics or to repair an already-provisioned node.

Verified via `nfpm`-built packages installed/upgraded/removed/purged inside
disposable Debian and Rocky Linux podman containers running real systemd
(`--systemd=always /sbin/init`), covering both `video`-only and `video`+`render`
group-detection cases. Real GPU hardware, real Spark ARM64 execution, and true
bare-metal PID 1 behavior (journald integration, udev device-permission timing,
real boot ordering) remain unverified - a container's systemd is a reasonable
proxy, not identical to real hardware, same honest gap already on record for CDI
passthrough verification.

---

## Running the Service

```bash
sudo systemctl start sparky-agent
sudo systemctl stop sparky-agent
sudo systemctl status sparky-agent
journalctl -u sparky-agent -f
```

### Signal Handling

| Signal   | Behavior                                                        |
|----------|--------------------------------------------------------------------|
| SIGTERM  | Graceful shutdown - stop managed engine processes cleanly, close the WebSocket connection |
| SIGINT   | Graceful shutdown - same as SIGTERM                              |

No config-reload signal is defined - a config change requires a restart. Nothing in
the design calls for hot-reloading agent config, so this stays simple rather than
adding a SIGHUP handler for a need that hasn't come up.

"Stop managed engine processes cleanly" means different things per runtime backend.
For the Docker/Podman backend (`agent/runtime/containers`, built for the Docker/Podman
runtime backend work), a Running instance's container is managed by the container
runtime daemon via its API, not spawned as a child process of the agent - the
container keeps running fine independent of the agent's own process lifetime, the
same way it survives any other API client disconnecting. Sparky deliberately leaves
it running across an agent restart rather than tearing it down: a plain agent restart
(a deploy, a crash-restart) is not the same event as an operator-initiated unload, and
treating them the same would make a routine agent bounce needlessly disruptive to an
already-loaded model that may be serving real requests and took real time to load.
Graceful shutdown for this backend is limited to what Run's `sync.WaitGroup`s already
cover: letting an in-flight `load_instance`/`unload_instance`/transfer goroutine reach
a safe stopping point, then closing the WebSocket connection - see
`agent/connection.Conn.Run`. The bare-metal backend (`agent/runtime/baremetal`,
direct process exec) is where this row's literal meaning applies: an exec'd engine
process is a real child of the agent, so an unclean agent exit risks orphaning or
corrupting it. `Run`'s exit path calls the runtime backend's `Shutdown` method after
its in-flight `load_instance`/`unload_instance` goroutines finish (so a still-starting
load can't race a shutdown that's already stopping everything) - a no-op for
Docker/Podman (containers are deliberately left running, as above), but for
bare-metal this sends SIGTERM to every process it's still tracking, waits up to a
grace period for a clean exit, then escalates to SIGKILL for anything still running.
A crash or `kill -9` of the agent itself still orphans a bare-metal-managed process -
nothing short of a supervising process tree (out of scope here) closes that gap
entirely - but a normal SIGTERM/SIGINT-driven shutdown (a `systemctl stop`, a
deploy) does not.

---

### Per-profile environment and container options

A profile can carry environment variables (`env`) and container-runtime options
(`container_options`, SCHEMA.md Model profiles); the central app sends them in
`load_instance` as `env` and `container`. The agent validates both again with
the same rules the central app applies (`internal/launchopts`) and fails the
load, without starting anything, if they do not pass.

**Environment.** On either backend the profile's variables are added after the
ones the agent sets itself (`NVIDIA_VISIBLE_DEVICES=all` on Docker), so a repeated
name wins and a profile can deliberately override one - to give an engine a subset
of the GPUs, say. The bare-metal backend applies them to the exec'd process and
ignores everything below.

**Container options** are applied on the containers backend, the equivalents of the
matching `docker run` flags: `--shm-size`, `--ipc`, `--network`, `--pid`,
`--entrypoint`, `--memory`, `--cpus`, `--init`, `--add-host`, `--tmpfs`, `--privileged`,
`-v` (extra mounts, after the model directory's own read-only mount), `--device`,
`--cap-add`, `--cap-drop`, `--security-opt` and `--ulimit`. Notes that are not
obvious from the flag names:

- With `--network host` the agent publishes no port, since the engine listens on the
  node's own port directly (Docker discards published ports in that mode and Podman
  refuses them).
- A replaced entrypoint is used exactly as given, followed by the engine's arguments;
  the agent then does not prepend `vllm serve` itself. Clearing the entrypoint (a
  single empty entry) leaves the agent prepending the full `vllm serve`, even on the
  default image whose own entrypoint would otherwise have supplied it.
- Podman refuses a shared-memory size together with the host IPC namespace, so the
  native create path drops the size in that case (the container uses the host's
  `/dev/shm` anyway).
- A ulimit of `-1` means unlimited. A rootless daemon cannot raise a limit above its
  own hard limit, so `memlock=-1:-1` takes effect on a rootful Docker or Podman and is
  clamped on a rootless one.
- Over Podman's native API, `--security-opt` supports `seccomp=`, `label=`, `apparmor=`
  and `no-new-privileges`; any other value fails the launch rather than being dropped.

**Why Podman needs the native API for these.** Verified against Podman 4.9.3: its
Docker-compatible create call silently drops `Ulimits` (`podman run --ulimit` applies
them; the same request through the compatible API does not) - the same kind of silent
drop as the CDI one described in Verifying GPU passthrough. A Podman node always asks
for its GPU by CDI name, which already sends the create call through the native API
(`libpod.go`), so every launch on such a node gets every option; the native request
spells them the way Podman's own create call does (for example the ulimit type is
`memlock`, without the `RLIMIT_` prefix, which Podman adds itself). Only a Podman launch
with no GPU request would take the compatible path, and the agent never makes one.
`go test -tags realdaemon -run TestRealDaemon_ContainerOptions ./agent/runtime/containers`
checks the whole set against a real daemon (see realdaemon_test.go for the setup).

An older central app sends a vLLM profile's shared memory as the flat `shm_size` and
`ipc_mode` fields; the agent still accepts them and treats them as container options.
**Upgrade the agents first, then the server:** an older agent rejects `env` and
`container` in `load_instance`.

### Container names and how containers are found

On the Docker and Podman backends the central app names each container
`sparky-<profile name>-<start time>`, for example
`sparky-Qwen3-8B-FP8-20261008-100459`, so `docker ps` shows which profile a
container belongs to and, when a profile has left several behind, which is the
newest. The start time is the instance's `started_at` in **UTC** (not the node's
local time, so a fleet across timezones or a DST change never makes two names
ambiguous) and sorts naturally. A profile name may contain `/` and `:`
(see Model id below), which Docker rejects, so it is
sanitized for Docker (anything outside `A-Za-z0-9_.-` becomes `-`, trimmed to
40 characters). A name the agent receives that Docker would reject, or none at
all (an older server), falls back to the legacy `sparky-instance-<instance id>`.

The name is display-only. The agent labels every container it starts with
`sparky.instance_id=<instance id>` (and `sparky.managed=true`, and
`sparky.profile_id=<profile id>` when the central app sends one) and finds it again
by that label - for an unload, a log tail, and the central app's `check_instance`
sweep after a reconnect or agent restart - so a container is found even though
its name cannot be recomputed from the instance id. A container with no label is
one an older agent started under the legacy name; that name is the fallback, so
such a container stays stoppable and checkable after an upgrade. Renaming a
profile later does not rename a running container (the label, not the name, is
the identity).

### Container log archive

A container's output is saved on the central app before the container is
removed, so why an engine failed or died is not lost with it. On an Unload the
agent now halts the instance without removing it (`runtime.Backend.Halt`),
reports `stopped` at once - the engine is down and its GPU memory and port are
free - and then, in the same goroutine, reads the container's last 2000 lines
and its exit reason (`Capture`: state, exit code, whether the runtime reports
it was killed for running out of memory), gzips the text, and uploads it.

An upload is a series of `container_log_chunk` messages, because the WebSocket
library closes the connection on any message over 32768 bytes and nothing
raises that limit. Each chunk carries at most 16 KiB of the gzip stream
(`agentproto.ContainerLogChunkSize`, about 22 KiB after base64); the first
carries a description of the container, the last carries the total size and a
SHA-256. The central app reassembles and verifies the series, stores it, and
answers `container_log_ack`. **The agent removes the container only on a
confirmed ack.** If the upload fails, the central app refuses it, or no
confirmation arrives within 30 seconds, the stopped container is left in place
and the agent logs a warning; the Unload still reports `stopped`. The same
happens against an older central app, which ignores the new message type and
never confirms, so containers pile up exactly as before until the server is
upgraded - **upgrade the agents first, then the server.** An upload that is
interrupted (a reconnect mid-way) is not resumed.

The same archive-then-remove rule covers two more paths. **A failed launch**: if
the engine cannot be started, or starts and never becomes ready, the agent
reports the load failed first, then stops the container (a hung engine gives
back its GPU memory and port), archives its log with reason `failed_launch`,
and removes it. **Replace-on-launch**: every container the agent starts is
labelled `sparky.profile_id` (the central app sends `profile_id` with
`load_instance`), and before it creates a profile's new container it stops,
archives (reason `replaced`) and removes every older container carrying the
same label - a container's command line, image and mounts are fixed when it is
created, so one left over from before the profile was edited would otherwise
look current and run stale settings. It skips the instance being launched and
any instance the agent is itself tracking as running, and a failure there
never blocks the launch (a container whose log could not be stored is kept).
Containers started before the label existed, and those of a profile that was
deleted or renamed, are not found by this; the scheduled and manual cleanup is
for them. **Upgrade the agents first, then the server:** an older agent
rejects `profile_id` in `load_instance`.

**Live view.** A Developer or above can also read an instance's current output
from the Profiles or Dashboard page. The central app sends `fetch_logs` (an
instance id and a line count); the agent reads that many trailing lines
(clamped to 1 to 5000, default 500) with the same `Capture` and answers with
the same `container_log_chunk` series, tagged with the request's `fetch_id`.
Nothing is stopped, archived or removed, and no confirmation is expected. An
instance whose container or process is gone, or a runtime that cannot be read,
is answered with a single error chunk so the page says why instead of timing
out; an agent too old to know `fetch_logs` ignores it and the page times out
after 15 seconds. Saved logs are deleted after the retention period set on the
Settings page (default 12 months, 1 to 24).

An instance whose container is already gone has nothing to archive and is just
cleared; one that exited or was OOM-killed (a Dead instance) is archived with
its exit reason. On the bare-metal backend the log is a real file under
`SPARKY_ENGINE_LOG_PATH` (`<instance id>.log`), not an in-memory buffer - it
survives an agent restart, and `Capture` can read it even for an instance this
agent process has no memory of (the file is still there even though the map
entry is gone), reporting an unknown process state in that case rather than
failing. The file rotates to a single retained predecessor
(`<instance id>.log.1`) once it reaches 64 MiB - the same size the central app
accepts for an archived log's expanded content (Capture's own `Truncated` flag
is set once a predecessor exists, meaning something older was dropped). `Halt`
stops the process but leaves the file in place so it can still be read;
`Remove` deletes both segments, since the archived copy already lives
server-side in Postgres by the time `Remove` is ever called; a failed archive
leaves the file on disk untouched. Viewing archives is on the Container logs
page (Developer and above).

### Stale container cleanup

Stale container monitoring on the central app (`ARCHITECTURE.md` Stale container
monitoring) uses the agent in two ways, both on the Docker and Podman backends. The
agent never decides to remove anything by itself.

**Listing.** On `list_containers` the agent describes every container its runtime
holds that Sparky started (`runtime.Backend.ListManaged`): those carrying the
`sparky.managed` label with an instance id, and those found only by the legacy
`sparky-instance-<uuid>` name an older agent gave them (reported as unlabelled).
A name or label must match exactly: a container someone else named
`sparky-instance-<uuid>-backup` is not listed, and neither is the `check-gpu` probe
container. It reports each container's state, exit code, out-of-memory flag and when
it finished, in parts of at most 30 containers so the answer fits the WebSocket message
limit, and changes nothing. A bare-metal node has no containers and lists none.

**Removing.** On `remove_container` (an instance id and a number of log lines, 0 meaning
all) the agent refuses unless the instance is not one it is itself running, the
container is in the listing, and its state is `exited`, `dead` or `created` (an
unlabelled one: `exited` only). It then archives the log with reason `stale_cleanup`
exactly as for an unload, and removes the container only once the central app confirms
it stored the log; if the upload fails, is refused or is not confirmed within 30
seconds, the container is kept and the answer says so. It never forces the removal, so a
container that started between the check and the removal is refused by the runtime.
The answer to the central app is one of `removed`, `gone`, `refused`, `kept` or `failed`.

**Upgrade the agents first, then the server.** An agent older than this ignores both
messages, so the central app's scan reports that node as not answering (and removes
nothing from it).

## Configuration and Data Storage

Deliberately deviates from the generic Service-type default
(`~/.app_name/config.yaml` with CLI-flag and env-var overrides) in favor of
environment-variables-only, matching the central server's convention - see
`ARCHITECTURE.md` Security Considerations for why consistency across both binaries
mattered more here than following the generic per-type default.

On bare metal, these are delivered via systemd's `EnvironmentFile=` pointing at the
`0600` secrets file created during install. On Podman/Kubernetes, the same variables
come from Secrets, identically to the server.

| Variable                        | Required | Default | Description                                         |
|-----------------------------------|----------|---------|---------------------------------------------------------|
| `SPARKY_CENTRAL_URL`             | Yes      | -       | WebSocket URL of the central app to dial                |
| `SPARKY_BEARER_TOKEN`            | Yes      | -       | Presented at connect time - see `ARCHITECTURE.md` Protocol |
| `SPARKY_NODE_NAME`               | Yes      | -       | Must match this node's registered name in the central app |
| `SPARKY_RUNTIME_BACKEND`         | Yes      | -       | `docker`, `podman`, or `bare-metal` - see `SCHEMA.md` Nodes |
| `SPARKY_MODEL_STORAGE_PATH`      | No       | `/opt/sparky/serviceloop/models` (every `runtime_backend`) | Where model files live on this node. On `docker`/`podman` nodes it is also mounted read-only into the engine container at the same path. Configurable, never assumed |
| `SPARKY_LLAMACPP_BINARY_PATH`    | No       | -       | Bare-metal only - local `llama.cpp` server executable for a `llamacpp` `load_instance`. Unset means this node doesn't run that engine type |
| `SPARKY_VLLM_BINARY_PATH`        | No       | -       | Bare-metal only - local vLLM executable/entrypoint for a `vllm` `load_instance`. Unset means this node doesn't run that engine type |
| `SPARKY_ENGINE_INSTALL_PATH`     | No       | `/opt/sparky/serviceloop/engines` on a bare-metal host | Bare-metal only - root directory a `start_engine_transfer` provisioning run installs into. See Engine binary provisioning below |
| `SPARKY_ENGINE_LOG_PATH`         | No       | `/opt/sparky/serviceloop/engine-logs` on a bare-metal host | Bare-metal only - where each instance's durable, rotating combined stdout/stderr log is written. See Engine readiness and health checks below for how Capture/Logs read it |
| `SPARKY_SSH_KEY_PATH`            | No       | `/opt/sparky/serviceloop/.ssh/id_ed25519` | This node's own SSH client private key (generated by `sparky-agent setup`) - only the adjacent `.pub` is ever read and reported. See SSH identity below |
| `SPARKY_SSH_HOST_KEY_PATH`       | No       | `/etc/ssh/ssh_host_ed25519_key.pub` | The node's system sshd host public key, reported so a peer can pin trust instead of trust-on-first-use. Not universal across distros - override if yours differs. A missing file is fine (a destination-only node needs no sshd) |
| `SPARKY_GPU_CHECK_IMAGE`         | No       | `docker.io/library/ubuntu:24.04` | Image `sparky-agent check-gpu` runs its probe in; any image works (the runtime injects `nvidia-smi`). Set it for a node that cannot pull the default. Read only by `check-gpu`. See Verifying GPU passthrough below |
| `SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS` | No | `7200` | How long a source-side peer-transfer authorization stays usable if never revoked; non-positive means the default. See Peer-to-peer model transfer below |
| `SPARKY_TELEMETRY_POLL_INTERVAL` | No       | `5s`    | How often telemetry is collected and pushed              |
| `SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS` | No | `1800` | How long a `load_instance`'s readiness check waits for the engine to prove it can genuinely serve before giving up and reporting the load failed - see Engine readiness and health checks below |
| `SPARKY_HEALTH_CHECK_INTERVAL_SECONDS` | No | `60` | How often each running instance's liveness/load is re-checked and reported back - see Engine readiness and health checks below |
| `LOG_LEVEL`                      | No       | `info`  | |
| `LOG_FORMAT`                     | No       | `json`  | |

### SSH identity and network interfaces

The persistent per-node identity backing peer-to-peer model transfer (see
Peer-to-peer model transfer below for the transfer itself, including the
scoped, per-transfer authorization and its `ARCHITECTURE.md` security
review). `sparky-agent setup` generates an
ed25519 keypair (no passphrase, owned by `serviceloop`, private key `0600`,
under `/opt/sparky/serviceloop/.ssh`) if one doesn't already exist - it never
overwrites an existing key, so re-running setup on upgrade never rotates the
identity. It needs `ssh-keygen` (`openssh-client`/`openssh-clients`, a declared
dependency of the `.deb`/`.rpm`; the tarball installer checks for it). The
packages also depend on `openssh-server`, so every node has an sshd and host
key and can be the source of a peer-to-peer transfer; installing that package
starts the distribution's own sshd as usual, restricted to exactly what a
peer pull needs by the `Match User sparky-peer` drop-in described below. At
startup the agent reads the public key and the system sshd host public key
(both best-effort - absent means "no SSH identity", and the node works
normally without peer transfer) and reports them in the `hello` handshake;
the private key never leaves the node. The central app validates each
reported key is a bare `<type> <base64>` line before storing it.

Right after every successful handshake the agent also sends `report_interfaces`
- each up, non-loopback interface with a usable address and its link speed
from `/sys/class/net/<name>/speed` (nil when unknown, never 0), skipping
container/VM plumbing (`docker*`, `veth*`, `br-*`, ...). A `rescan_interfaces`
command from the central app (the Node edit page's Rescan) triggers the same
report on demand.

### Scanning for models not in the inventory

A model copy put on a node outside Sparky (copied by hand, or placed before
the central app tracked it) is invisible to the central app, so it cannot be
launched from a profile. `agent/modelscan` finds such copies by walking
`SPARKY_MODEL_STORAGE_PATH`. It runs two ways, both read-only:

```bash
sudo -u serviceloop sparky-agent scan-models [--path DIR] [--json]
```

lists what is on disk. It reads no `secrets.env` variables (it is dispatched
before config loading, like `setup`), so it works from a plain shell; the path
defaults to `$SPARKY_MODEL_STORAGE_PATH`, then `/opt/sparky/serviceloop/models`. It cannot
say which copies the central app already knows - for that, an Admin uses the
Inventory page's "Scan nodes for unknown models", which sends the agent a
`scan_models` command and answers with `scan_models_result`. The command
carries no path: the agent only ever scans its own configured storage root.

What the scan infers, and what it cannot: a directory that directly holds
`.safetensors` or `.gguf` files is a model, with its path relative to the root as
the `model_ref`. Safetensors is reported as one whole-repo entry (quantization
empty). Each `.gguf` file (a split `-0000N-of-0000M` set counts as one) is its
own entry, with the quantization label read from the file name (`Q4_K_M`,
`IQ3_XS`, `BF16`, ...) or `UNKNOWN`. Nothing marks a copy complete - the agent
writes no marker files and a partly downloaded file sits under its final name -
so a leftover rsync temp file is the only incompleteness signal, and an Admin
must decide whether to import. Hidden entries and symlinks are skipped, so a
link cannot lead the scan outside the storage root.

### Verifying GPU passthrough

A container runtime can accept a GPU request and silently ignore it: the
container starts with no GPU and no error, and the engine inside fails minutes
later with an error that never says why. This is not hypothetical - Podman's
Docker-compatible API did exactly that for CDI until the agent started creating
such containers through Podman's native API (`PLANNING.md` 2026-10-13 Decisions
Log). Two checks make it visible, for both Docker and Podman nodes (bare-metal
has no passthrough boundary and is not checked):

**Per launch.** After every container start, the agent asks the runtime what the
container actually got (`runtime.GPUVerifier`, from the container's own
`inspect` data: the injected devices on Podman, the recorded GPU device request
on Docker). A definite "no GPU" verdict fails the launch at once, reports why
(naming `sparky-agent check-gpu`), and cleans the container up like any other
failed launch - instead of waiting out the readiness timeout. A check that
merely could not be made (the daemon went away between start and inspect) never
fails a launch.

**On demand: `sparky-agent check-gpu`.** Starts a short container with exactly
the GPU request a model launch sends, runs `nvidia-smi -L` in it, prints what it
saw, and removes it. Run it as the service account so it sees the same socket
and settings the service does:

```bash
sudo -u serviceloop sparky-agent check-gpu
```

It reads `SPARKY_RUNTIME_BACKEND`, `DOCKER_HOST` and `SPARKY_GPU_CHECK_IMAGE`
from the environment, else from `/etc/sparky-agent/secrets.env` (`--env-file` to
read another), so it works before the node is fully configured and needs no
central URL or token. Exit status is 0 for ok or not applicable, 1 when the GPU
check failed, 2 for a configuration problem. On a failure it prints a hint for
the causes Sparky recognizes: an unusable CDI spec, a missing Docker NVIDIA
runtime, an image that cannot be pulled, an unreachable or inaccessible socket.
`sparky-agent setup` prints the command as a next step.

The probe container is labelled `sparky.probe`, not `sparky.managed`, and is
removed immediately, so nothing that sweeps managed containers can mistake it
for an engine container.

**A common Podman pitfall.** `nvidia-ctk` 1.20.x generates the CDI spec in
`/var/run/cdi/nvidia.yaml` (refreshed by `nvidia-cdi-refresh.service`) with an
`additionalGids` field that Podman 4.9.x rejects - visibly only at
`podman run --log-level=debug` ("failed to parse CDI Spec ... unknown field").
Podman skips the unparseable file, so a node works only if a spec it can read
exists in `/etc/cdi` (a `cdiVersion: 0.6.0` copy without that field), and can
break silently when the refresh service rewrites the newer one. If
`check-gpu` fails on Podman, run the debug command above first.

### Peer-to-peer model transfer

A node can copy a model another node already has, by `rsync` over OpenSSH,
pulled by the destination. The full threat model - this is the one scoped
exception to "no inbound network exposure" - is in `ARCHITECTURE.md`
Security Considerations; this section is the operator view.

`sparky-agent setup` prepares a node to be a *source*: it creates the
`sparky-peer` account (locked password, empty home `/var/lib/sparky-peer`, real
`/bin/sh` because sshd runs a forced command through the account's shell, member of
`serviceloop`'s group so it can read downloaded models), the grant directories
`/opt/sparky/serviceloop/peer-grants` and `peer-used`, and an sshd drop-in
`/etc/ssh/sshd_config.d/50-sparky-peer.conf` whose only content is a
`Match User sparky-peer` block (public-key only, no TTY, no forwarding, keys supplied
by `sparky-agent peer-authkeys`). It runs `sshd -t` and rolls the drop-in back if sshd
rejects it, then reloads sshd if systemd is present. It fails with a clear error if
the host's `sshd_config` has no `Include /etc/ssh/sshd_config.d/*.conf`; a host that
restricts logins with `AllowUsers`/`AllowGroups` must also allow `sparky-peer`.
Model storage must be readable by `serviceloop`'s group - the default location is;
a custom `SPARKY_MODEL_STORAGE_PATH` elsewhere needs the same.

Per transfer, the central app asks the source agent to authorize the destination's
public key; the agent writes a grant file, and sshd computes one restricted
authorized_keys line from each live grant on demand. A grant works for exactly one
connection, expires after `SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS`, and is revoked when
the transfer ends. The destination pins the source's sshd host key. A node that has not
re-run `setup` since this shipped refuses a source role cleanly (the source reports the
reason back), and a node without sshd can still be a destination.

The `.deb`/`.rpm` depend on `rsync`, `openssh-server`, and the OpenSSH client; removing
the package removes the drop-in and grant state, purging also removes the account.

### Cancelling a transfer

`cancel_transfer` from the central app stops a running model transfer, internet
download or peer pull. Every transfer runs under its own context, registered
before its goroutine starts (so a cancel arriving right behind the start cannot
be lost); cancelling it aborts the HTTP download, or for a peer pull signals
rsync's whole process group - SIGTERM first so rsync saves its partial file
under the final name (`--partial`), SIGKILL after a 10 second grace - and the
transfer's last report is `cancelled` (not `failed`). Data already transferred
stays on disk so a later transfer of the same model resumes it. A cancel for a
transfer this agent is not running (it just finished) is ignored.

### Engine binary provisioning

Self-service download/install of a maintainer-built compiled-engine release
(`llamacpp` today - see PLANNING.md's 2026-08-15 Decisions Log entry for why Python-
based engines like vLLM use a different v0.3.0 mechanism instead), triggered by an
Admin/SuperAdmin from the central app's "Engine transfers" UI page
(`internal/engineprovision.Service.ProvisionEngine`, gated by `rbac.CanManageNodes` -
see CLAUDE.md Frontend Conventions) and executed
by `agent/enginetransfer` on the target node: download the release tarball and its
sibling `.sha256` checksum file from Sparky's own GitHub Releases, verify the
checksum, extract into a versioned install directory, and atomically repoint a
`latest` symlink at it:

```
$SPARKY_ENGINE_INSTALL_PATH/
  llamacpp/
    b4523/              # a previously-installed version - left in place, not
      llama-server       # deleted, when a newer one is provisioned
      lib*.so
    b4610/              # most recently provisioned version
      llama-server
      lib*.so
    latest -> b4610/    # symlink, repointed atomically on each successful run
```

Multiple versions coexist on disk by design, not as a transient state - this is what
lets a future Model profile pin a specific engine version for side-by-side comparison
against another (not yet built - see `PLANNING.md`'s deferred `engine_version`
follow-up item). `SPARKY_LLAMACPP_BINARY_PATH`/`SPARKY_VLLM_BINARY_PATH` semantics
are unchanged by any of this - still a static, operator-set path to one executable,
per docs/AGENT.md Configuration above. The one-time setup step after a version is
first provisioned: point `SPARKY_LLAMACPP_BINARY_PATH` at
`$SPARKY_ENGINE_INSTALL_PATH/llamacpp/latest/llama-server` and restart the agent
(`systemctl restart sparky-agent`) - provisioning a later version only swaps the
symlink target, so no further config edit is needed, though a restart is still
required to pick up the new binary for the agent's next `load_instance`, matching
this file's existing "config change requires a restart" policy.

Checksum verification is mandatory here, unlike the Hugging Face Transfer Executor's
own model-weight downloads (`agent/transfer`), which perform none - see
`SCHEMA.md` Engine transfers.

**Producing these release bundles.** This section covers the consumer side -
how `agent/enginetransfer` downloads and installs a bundle once one exists. The
bundle itself is built and published with `scripts/build_engine_release.sh`
(compiles the pinned upstream tag, packages the exact `<engine>-<version>-
<arch>.tar.xz` + `.sha256` shape this consumer expects) and
`scripts/publish_engine_release.sh` (publishes an already-built bundle as a
GitHub Release on this repo, matching `agent/enginetransfer`'s hardcoded
source). Both are maintainer-invoked today, not wired into CI - see
`PLANNING.md`'s Decisions Log for the full design and the planned follow-up
automation.

**Per-profile pinned versions.** A Model profile may pin a specific installed
version instead of leaving a `load_instance` to resolve through the `latest`
symlink - see `SCHEMA.md` Model profiles' `engine_version` column. This changes
nothing about the on-disk layout or the `SPARKY_<ENGINE>_BINARY_PATH`-points-at-
`latest` convention above; at load time, `agent/connection`'s
`resolveEngineBinaryPath` reuses the *filename* of the operator's static
`SPARKY_<ENGINE>_BINARY_PATH` config under the pinned version's own directory
instead of `latest` - `$SPARKY_ENGINE_INSTALL_PATH/<engine_type>/<version>/<same
filename>` - so no additional per-version configuration is needed on the node. An
unpinned profile (the common case) resolves exactly as it always has. A pin that
doesn't correspond to an actually-installed version is not validated centrally
before dispatch - it fails clearly at launch time via the same "no such file or
directory" error path any other misconfigured `SPARKY_<ENGINE>_BINARY_PATH`
already produces, reported back as a failed `instance_result`.

---

## Engine readiness and health checks

`agent/runtime.Backend.Start` returning successfully only means the process
(bare-metal) or container (Docker/Podman) itself launched - it says nothing
about whether the engine inside it ever came up and started genuinely serving.
Reporting `load_instance` success at that point is a real silent-failure bug: a
model that fails to load (a bad path, a corrupted quantization, a first-request
CUDA OOM) still reports `running` to the central app, which has no way to learn
otherwise short of an operator noticing nothing answers the port. Two related,
but distinct, checks close this gap - see `PLANNING.md`'s Decisions Log for the
full design discussion.

**Load-time readiness check** (`agent/connection.Conn.waitForReady`, one-shot,
runs once per `load_instance` before the first `instance_result` is ever sent).
Polls, up to `SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS`:

1. `runtime.Backend.IsRunning` - if the process/container has already exited,
   fails immediately (no reason to wait out the rest of the timeout), attaching
   a tail of `runtime.Backend.Logs`' captured output as `error_message` when
   available.
2. Once alive, a cheap `GET` to the engine's own OpenAI-compatible `/v1/models`
   - confirms the API layer itself is up before spending a real generation on a
   check that would just fail anyway. The first model `id` in its answer is
   kept for step 3 (see "Model id" below).
3. Once that responds, one real, minimal `POST /v1/chat/completions` (a fixed
   prompt, `temperature: 0`, a small `max_tokens`), naming the model by that
   id - confirms the engine can
   actually generate, not just that its HTTP server answers. Checked
   structurally (a well-formed, non-empty, non-error response), not against any
   particular "known good" content - a profile can name any model, so there is
   no way to know in advance what a "correct" answer to any prompt looks like.
   "Non-empty" accepts text in the response message's `content` field or either
   of two reasoning-tuned-model fields, `reasoning`/`reasoning_content` -
   confirmed against real hardware that a reasoning model (e.g. Qwen3's
   thinking mode) can spend this probe's whole small `max_tokens` budget on
   its chain-of-thought preamble and never reach `content` at all, which a
   `content`-only check reads as "not ready," looping until timeout despite
   the engine genuinely generating the whole time. The two field names split
   by engine and by version, not by engine alone: llama.cpp uses
   `reasoning_content` by default; current vLLM/Aphrodite use `reasoning`,
   having renamed it from `reasoning_content` - and an older pinned
   `engine_version` (`SCHEMA.md` Model profiles) can still be on the
   pre-rename name.

A load that never becomes reachable before the timeout elapses is reported
failed, timeout or not - "gave up waiting" is still an honest failure to
report, not a success to assume. The timeout is generous by design (default 30
minutes) since it only matters for the rare "never comes up, never crashes"
case - a real load usually resolves via outcome 1 or 3 long before it, however
long a large model legitimately takes to load from disk. The earlier 10 minute
default was too short on real hardware: a 43 GB NVFP4 model on a DGX Spark
needs about 10 minutes (weights, `torch.compile`, CUDA graph capture) and was
reported failed seconds before vLLM came up.

**Model id.** The central app launches every engine with the *profile's name*
as the id it serves its model under (vLLM `--served-model-name=<name>`,
llama.cpp `--alias <name>`), so what an API client sees at `/v1/models` - and
must send as `model` in a request - is that short name rather than the full
local model path the engine would use by default. A `served_model_name` in a
vLLM profile's `engine_params` is still accepted but ignored (the profile name
always wins; the server logs a note at launch). Because of this, the readiness
probe must not name the model by its path: vLLM answers an unknown model id
with 404, which would make every load time out. It asks the engine instead
(the id from `/v1/models` in step 2) and falls back to the model path only
when the engine reports no usable id - which is also what an engine started
without a served name (an older central app) uses, so the probe works against
both. The periodic health check below never sends a model id. The name must
be a valid model id (letters, digits and `. _ - :`, with `/` allowed between
parts, each part starting with a letter or digit, at most 64 characters, no
spaces or commas - `internal/engines.ValidModelID`): the central app checks it
when a profile is created or renamed, and again at launch, because a profile
saved before the rule existed keeps its row but is refused at launch with a
message to rename it. The comma rule exists because llama.cpp splits `--alias`
on commas, which would turn one name into several ids. Two profiles cannot
share a name, since the name is the id clients see. Renaming a profile does not
change the id of an instance that is already running; it applies at the next
launch.

**Ongoing health check** (`agent/connection.Conn.sendInstanceHealth`, a
goroutine alongside the heartbeat/telemetry senders - see Service Architecture
Notes below - re-checking every instance the load-time check above has already
confirmed running, once per `SPARKY_HEALTH_CHECK_INTERVAL_SECONDS`). Reported
back as `instance_health` (`SCHEMA.md` Running instances' `health_status`/
`last_health_check_at`, unpopulated by anything before this). Deliberately
cheap, not a repeated real completion - a synthetic generation request every
interval, forever, for every active instance, is real GPU-cycle overhead this
periodic check has no need to pay once an instance has already proven at
launch that it can generate:

- Before probing the engine, the runtime is asked whether the instance's
  container or process is still running (`runtime.Backend.IsRunning`). If it
  is not - exited, OOM-killed, or the container was removed behind Sparky's
  back - the instance is reported `dead` and the engine is not probed at all.
  `dead` is distinct from `unhealthy`: unhealthy is "running but not
  answering", dead is "not running". A runtime that cannot be asked at all
  (for example an unreachable Docker daemon) reports nothing rather than a
  guess. A container that no longer exists counts as not running, not as an
  error. The central app leaves such an instance `running` and shows it as
  dead (red); Unload then clears it - `Stop` treats an already-exited or
  missing container as success, still removes an exited container, and on the
  bare-metal backend an instance the agent no longer tracks (it restarted
  since) is likewise nothing left to stop.
- The set of instances being checked is held in memory, so it is empty after
  an agent restart even though a container (managed by the runtime daemon)
  survives one. The central app's reconnect sweep (`check_instance`) therefore
  carries each running instance's port and engine type, and when the agent
  finds an instance running that it is not tracking, it starts tracking it and
  runs the first check at once. Without this, every agent upgrade or
  crash-restart froze the health of whatever was loaded at its last value. It
  works for every container, including ones started by an agent old enough to
  have labelled them with nothing, because the facts come from the central app,
  not from the container. An older central app that sends neither leaves the
  instance untracked, as before.
- The same `dead` report answers the central app's reconnect sweep
  (`check_instance`): an instance that is not running is reported dead via
  `instance_health` instead of being silently set `stopped`.
- A `GET /v1/models` reachability check decides `healthy`/`unhealthy`.
- A best-effort read of the engine's own Prometheus-format `/metrics` endpoint
  (today: `vllm:num_requests_running`/`vllm:num_requests_waiting`, vLLM and
  Aphrodite's own metric names) is attached as `health_detail` when the check
  is healthy - a flexible blob (`SCHEMA.md` Running instances' `health_detail`
  column), not fixed fields, since different engine types expose genuinely
  different metric names, or none at all. Nothing is read when unhealthy - an
  unreachable engine has no metrics endpoint to read either.

Both checks share one small per-`engine_type` table
(`agent/connection`'s `engineProbes`) naming the API paths to use - `vllm`,
`aphrodite`, and `llamacpp` all share one definition today, since vLLM,
Aphrodite, and llama.cpp's server mode are all OpenAI-API-compatible; the
llama.cpp entry specifically is correct in principle, not empirically confirmed
against real hardware the way vLLM's is, since no llama.cpp launch has ever
been tested through Sparky end to end - see `PLANNING.md` Known Issues. An
engine type with no entry in this table can't be confirmed ready and so can't
be reported running either - same "can't confirm it, can't claim it" reasoning
throughout this feature.

---

## Service Architecture Notes

The agent runs a small set of long-lived goroutines rather than a single blocking
loop:

- **Connection goroutine**: owns the WebSocket lifecycle - dial, handshake with the
  bearer token, read loop, and reconnect-with-backoff on disconnect. Every other
  goroutine sends outbound messages through this one rather than managing the socket
  itself.
- **Command loop**: reads incoming messages, dispatches to the appropriate runtime
  backend (start/stop an engine) or transfer executor (start a download/replication),
  and writes the result back.
- **Telemetry goroutine**: polls `nvidia-smi` and `/proc` on `SPARKY_TELEMETRY_POLL_INTERVAL`
  and pushes readings over the same connection - does not wait on the command loop.
  A node with no `nvidia-smi` at all (a CPU-only inference engine, no NVIDIA GPU)
  reports CPU/memory telemetry only - detected and logged once on the first poll,
  never repeated on every subsequent tick.
- **Instance health-check goroutine**: re-checks every instance the load-time
  readiness check has confirmed running, once per
  `SPARKY_HEALTH_CHECK_INTERVAL_SECONDS`, pushing an `instance_health` message
  per instance - see Engine readiness and health checks above. Not tied to the
  command loop either.
- **Transfer goroutines**: one per active transfer, so a long-running download or
  rsync replication never blocks command handling. Progress is streamed back
  periodically, not just on completion.
- **Engine transfer goroutines**: one per active engine binary provisioning run
  (`agent/enginetransfer`), tracked in their own `sync.WaitGroup` separate from
  Transfer goroutines' - a model-weight download and an engine provisioning run are
  unrelated operations with no reason to block each other's shutdown wait. See Engine
  binary provisioning above.

`context.Context` is propagated through all of these for cancellation on shutdown;
`sync.WaitGroup` tracks in-flight transfers so graceful shutdown can wait for them to
reach a safe stopping point rather than killing a transfer mid-write.

---

## Init and Service Manager Files

```
deploy/
- systemd/sparky-agent.service
- secrets.env.template
```

When agent startup, shutdown, or dependency behavior changes, update
`sparky-agent.service` in the same change - do not let it drift from what the
binary actually does. When a configuration environment variable is added, removed,
or changes its default, update `secrets.env.template` in the same change too - see
Configuration and Data Storage below for the full variable list this template
must stay in sync with.

---

## Code Style

Same rules as the rest of the repo - see `CLAUDE.md`'s Code Style and Conventions
section. Nothing agent-specific to add beyond what's already in this file.
