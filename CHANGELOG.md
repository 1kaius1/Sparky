# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- `sparky-entra-probe`, a small program that checks the Entra sign-in code against a
  real tenant and writes a report that is safe to share by construction. Whoever has
  a tenant builds it from this repository's source and runs it with an app
  registration they create (`docs/ENTRA_PROBE.md`): it reads the tenant's discovery
  document and signing keys, requests an app-only token for Microsoft Graph, and
  signs one test account in through the browser with the same code the server will
  use. The report holds results, counts, yes or no answers and the names and types
  of claims and document members, so the fake tenant can be corrected where it
  differs from the real one. It never holds a token, the secret, the tenant ID, an
  application or object ID, a name, an address or a URL: it is built only from typed
  facts, shows non-standard names as `other-N`, and is refused entirely, writing
  nothing, if anything it handled that is sensitive or anything shaped like an
  identifier, token, address or URL would appear in it. A test plants known values
  in the fake tenant and fails if any reaches the report or the console. It makes
  only requests that succeed, which add one app-only token request and one sign-in
  to the tenant's logs. Version 1 covers the discovery document, signing keys, app
  token and interactive sign-in; the Microsoft Graph calls come with the Graph
  client. Verified against a mock only.
- Microsoft Entra ID sign-in, first part - groundwork only: nothing in the server
  uses it yet, so no behavior changes. A new package `internal/auth/entra` does
  the OpenID Connect authorization code sign-in with PKCE as a confidential client
  for one tenant: discovery, the address to send a person to, the code exchange,
  and ID-token verification (signature, RS256 only, with signing-key rotation;
  issuer; audience; expiry; the nonce; the tenant claim; one audience exactly),
  returning the person's object ID. It also provides the encrypted, ten-minute
  state a cookie will carry between leaving for Entra and coming back, and a
  client credentials token for Microsoft Graph. Secrets (the client secret,
  tokens, the PKCE verifier) print as "[redacted]" under every formatting verb
  and in JSON and structured logs. A strict fake Entra tenant for tests
  (`internal/auth/entra/fakeentra`), written from Microsoft's documentation,
  refuses what Entra would refuse and reproduces key rotation, clock skew, forged
  and other-tenant tokens, redirects and outages. Adds one Go module,
  `github.com/coreos/go-oidc/v3` (with `go-jose/v4` and `golang.org/x/oauth2`,
  which it requires), for ID-token verification only; approved for that purpose
  on 2026-10-27. Verified against a mock only: not yet compared with a real
  tenant. See `docs/ENTRA_DESIGN.md`.
- Model profiles: every engine accepts `extra_args` in its engine params, a list
  of command-line arguments added after the ones Sparky builds, exactly as written,
  so an engine flag without its own key is no longer out of reach (for example
  `{"extra_args": ["--enable-prefix-caching", "--attention-backend", "flashinfer"]}`).
  The model, port, host and served model name are set by Sparky and are refused there.
- Model profiles: environment variables and container options. The profile form
  is now in sections (General, Engine, Environment variables, Container). The
  environment is one `NAME=value` per line, passed to the engine on every kind of
  node. The Container section sets the equivalents of `docker run` / `podman run`
  flags on a Docker or Podman node: shared memory size, IPC and network namespace
  (host networking publishes no port), entrypoint (replace it, or clear the
  image's), memory and CPU limits, init, extra hosts and tmpfs mounts. Admins also
  get Host access: privileged mode, the host PID namespace, extra bind mounts,
  devices, added and dropped capabilities, security options and ulimits. Those
  reach into the node, so only an Admin can set them; a PowerDev can still edit
  the rest of a profile that has them and they stay as they were. They are refused
  for a bare-metal node, which has no container (the environment still applies).
  The settings reach the container through the Docker Engine API and, for a
  Podman node, through Podman's native API, and were checked against a real Podman
  4.9.3. Environment variable values are stored and shown in plain text for now
  (the audit log records only the names, never the values), so do not put a
  credential in one yet; redaction is planned once testing is done. They are kept
  in the new `env` and `container_options` columns (migration 000049). Agents must
  be upgraded before the server.
- Email: alerts can now be sent by email, through an SMTP relay only (a mail
  server that accepts mail from Sparky, with a login or by trusting its address;
  Sparky never delivers directly to recipients' mail servers). An Admin sets the
  relay on a new **Email** section of the Settings page: host, port, connection
  security (none, STARTTLS or TLS from the start), user name (empty for an
  anonymous relay), from address and name, and the time the daily digest goes
  out (default 08:00, in the site time zone). The relay's certificate is always
  verified, against the system authorities plus an optional extra CA file
  (`SMTP_CA_FILE`), and there is no option to skip that; STARTTLS never falls
  back to clear text, and a password is never sent unencrypted to another
  machine. The password comes from `SMTP_PASSWORD` in the server's environment,
  never the database, and `SPARKY_PUBLIC_URL` gives emails their links (without
  it emails carry none, and a person cannot add their own address). A **Send a
  test email** form shows the relay's own answer and works while email is off,
  and the section shows what is waiting, what was sent in the last day, what
  failed in the last week and the last error. Mail goes through a queue with
  retry (1 minute, 5 minutes, 30 minutes, 2 hours, 6 hours), so a mail outage
  never blocks or fails anything that wanted to send; a refusal the relay will
  not change its mind about, six failures, or a day's waiting makes it failed
  with the reason recorded, and records are kept 30 days.
- Email addresses: an AD account's address is the directory's `mail` attribute,
  refreshed at every sign-in and never edited in Sparky. A local account's is
  entered under **Email** on My account and used only after its owner opens the
  link sent to the new address and presses a button (the link changes nothing
  when merely opened, expires in 24 hours, works only for that account, and a
  second request within a minute is refused). An Admin can set or clear a local
  account's address from the Users page, and chooses whether the owner must
  confirm it (the default). The break-glass SuperAdmin has no address. Audited:
  `requested_email_confirmation`, `confirmed_email_address`,
  `cleared_email_address`, `set_user_email`, `updated_email_settings`,
  `sent_test_email`.
- Alert email: a new alert, or an open one that becomes more severe (never a
  repeat at the same severity), is emailed to the people it is addressed to who
  have an address. Each person chooses on My account how they get it: as each
  alert arrives, in an hourly digest (on the hour), in a daily digest (at the
  Admin-set time), or not at all, and the lowest severity they want (default:
  immediately, warning and above, so info alerts stay in the inbox). A digest
  lists only the alerts still open and not dismissed when it goes out, worst
  first, at most 50. An email carries the alert's title, severity, time, summary
  and a link, never log or prompt content. Changing the choices is audited as
  `updated_email_preferences`. New migrations `000046` to `000048`; run them with
  the server (`migrate -path migrations/ -database "$DATABASE_URL" up`). Server
  only: no agent or protocol change. `VERSION` bumped to `0.2.18`. This is PR 4
  of the series recorded in PLANNING.md (2026-10-26); the auditor capability and
  scheduled loads come later.
- Alerts: an in-app inbox for things that need a person's attention. A new
  **Alerts** entry at the top of the sidebar shows an unread count that
  refreshes live, and opens an inbox with Unread / All / Resolved tabs, a list
  with the open alert beside it, unread alerts in bold, and mark read, mark
  unread and dismiss (each also for several selected alerts at once) and "mark
  all read" actions. Marking an alert unread closes it, because an open unread
  alert marks itself read. An alert is
  addressed to users and tiers (a tier means that tier and above); each person
  sees only the alerts addressed to them, and an alert they may not see is
  simply not found. Read and dismissed state is per person; **dismiss** hides
  an alert for you only, **resolve** closes it for everyone and is allowed to
  an Admin or to the one person an alert is addressed to alone. A repeat of an
  open condition updates one alert (a count) instead of adding another, and a
  repeat at a higher severity makes it unread again. Opening an alert marks it
  read through a CSRF-protected POST, never a GET. The first producer: when an
  instance becomes dead, an alert goes to the person who started it and to
  every Admin, and closes itself when the instance recovers or is unloaded.
  Every person's action on an alert is audited (`read_alert`,
  `marked_alert_unread`, `dismissed_alert`, `resolved_alert`,
  `marked_all_alerts_read` as one entry with a count); listing alerts and the
  unread count are views and are not. An alert raised by the system, and its
  automatic close, are deliberately not audited (the alert is the record). The
  Settings page gains an **Alerts** section where an Admin sets how long alerts
  are kept (1 to 24 months, default 12, audited as `updated_alert_retention`);
  a daily job, started a minute after the server starts, deletes older ones and
  records each run that deleted something as `expired_alerts` by the system.
  New migration `000041_create_alerts`; SCHEMA.md, ARCHITECTURE.md and
  CLAUDE.md updated. The break-glass SuperAdmin is not a user, so it sees
  Admin-tier alerts but has no read state: its unread count is always 0 and
  read, unread and dismiss do nothing. Server only: no agent or protocol
  change. Run the migration with the server (`migrate -path migrations/
  -database "$DATABASE_URL" up`). `VERSION` bumped to `0.2.14`. This is PR 1 of
  the series recorded in PLANNING.md (2026-10-26); email delivery, application
  groups as an audience, and stale container monitoring come later.
- Application groups: a new **Groups** page (PowerDev and above) where you name
  a group of people and map it to one or more AD groups, for example
  "Data Analytics" = Team-Alpha plus Team-Bravo. You search the directory by
  name (at least 3 characters, at most 25 shown, nothing is listed unprompted),
  and the group you pick is confirmed to exist in AD before it is saved. A
  person is a member when they belong to any mapped AD group, nested groups
  included, and the group page shows which one they came in through. When an
  AD group is mapped, the people who have already signed in to Sparky are added
  at once; everyone else is added the next time they sign in. Membership is
  refreshed at sign-in and at the hourly session recheck, so it can lag a
  change in AD by up to an hour; a directory that cannot be reached never
  blocks a sign-in. Local-only accounts have no AD groups, so an Admin adds
  them to a group by hand (PowerDev cannot; an AD account cannot be added by
  hand). Deleting a group asks for confirmation and removes it from any alert
  audience that named it. An alert can now be addressed to an application
  group; nothing in the application does that yet, so this is groundwork for
  later steps. Every change is audited (`created_app_group`,
  `renamed_app_group`, `deleted_app_group`, `mapped_ad_group`,
  `unmapped_ad_group`, `added_group_member`, `removed_group_member`);
  searching and viewing are not. New migrations `000042_add_alert_audience_group_type`
  and `000043_create_app_groups`; run them with the server (`migrate -path
  migrations/ -database "$DATABASE_URL" up`). SCHEMA.md, ARCHITECTURE.md,
  CLAUDE.md and PLANNING.md updated; `VERSION` bumped to `0.2.16`. Server only:
  no agent or protocol change. This is PR 2 of the series recorded in
  PLANNING.md (2026-10-26). Tested against a stand-in LDAP server, not a real
  Active Directory - please try mapping and sign-in on your own directory.
- Stale container monitoring and the Container cleanup page: when an instance
  ends, its container can be left behind on the node. A new **Stale container
  monitoring** section on the Settings page (Admin) has three modes: **None**
  (the default, does nothing), **Report** (scan on a schedule and send the Admins
  an alert per node listing what was found) and **Prune** (scan on a schedule
  and remove what is stale, saving each container's log first). The schedule is
  either chosen weekdays at chosen times, or every N days starting when it is
  saved; a run missed while the server was down happens once, not once per
  miss. A container is stale when its instance is over, it is stopped, and it
  has been stopped for the **minimum age** (an Admin setting, default 24 hours).
  A container that is running, whose instance is still running, or that stopped
  more recently than that is never touched. A container Sparky started but has
  no record of is stale only once exited; a running one is reported in its own
  alert and never removed. A container whose log cannot be saved is kept, with a
  warning alert. Turning Prune on asks for an explicit confirmation each time it
  is switched on. A new **Container cleanup** page (Admin, under Models) scans
  every node when opened and lists what is stale, what is too recent and what
  is running without a record; each stale container has its own **Remove**
  button with a choice of how many log lines to save first, and a click checks
  again that the container is stale before removing it. The log is saved under
  Container logs (reason "removed as stale"). A removal is audited as
  `removed_stale_container`, naming the Admin who clicked, or the system for a
  scheduled run; changing the settings is audited as
  `updated_stale_container_settings`. A node that is offline or does not answer
  is reported as not scanned, never assumed to be empty. Alongside it is the
  shared scheduler and one **global time zone** (a Settings section, IANA name,
  default UTC; the zone database is built into the server) that every schedule is
  read in, audited as `updated_schedule_timezone`. New migrations
  `000044_create_schedule_settings` and `000045_create_stale_container_settings`;
  run them with the server (`migrate -path migrations/ -database "$DATABASE_URL"
  up`). **Upgrade the agents first, then the server**: this adds two agent
  messages (`list_containers`, `remove_container`); an older agent ignores them
  and its node is reported as not answering. SCHEMA.md, ARCHITECTURE.md,
  CLAUDE.md, docs/AGENT.md and PLANNING.md updated; `VERSION` bumped to
  `0.2.17`. This is PR 3 of the series recorded in PLANNING.md (2026-10-26). Tested
  against a real Podman 4.9.3 socket with a real agent; not yet on Docker or a real
  DGX Spark, and the pages have not been checked in a real browser.
- Live container logs and log retention: a **Logs** link on the Profiles page
  (for an active instance) and on the Dashboard's running instances (Developer
  and above) opens that instance's current output, read from its node on
  demand (100 to 5000 lines, with a Refresh link; nothing is stored, and logs
  can contain prompt content). If the node is offline, does not answer within
  15 seconds, or no longer has the container, the page says why and links the
  instance's newest saved log. The Settings page gains a **Container logs**
  section where an Admin sets how long saved logs are kept (1 to 24 months,
  default 12, audited); a daily job, started a minute after the server starts,
  deletes older ones and records each run that deleted something in the audit
  log as `expired_container_logs` by the system (a null actor that is not the
  break-glass account). New migration `000040_create_container_log_settings`;
  SCHEMA.md updated. New `fetch_logs` message, and `container_log_chunk` gained
  optional `fetch_id` and `error` fields. **Upgrade the agents first, then the
  server, and run the migration with the server:** an older agent ignores
  `fetch_logs`, so the live page times out for its nodes until it is upgraded.
  This is the first retention enforcement in the project; the audit log's own
  retention setting is displayed on the Settings page but is still not enforced.
- Agent: GPU passthrough is now verified instead of trusted, for Docker and
  Podman nodes. After every container start the agent checks what the daemon
  says the container actually received (injected devices on Podman, the GPU
  device request on Docker) and, on a definite "no GPU" verdict, fails the
  launch at once with a message naming the cause, instead of letting the
  engine fail minutes later with an error that never says why; the failed
  container is cleaned up like any other failed launch. A check that merely
  could not be made never fails a launch. New `sparky-agent check-gpu`
  command (new package `agent/gpucheck`): starts a short container with exactly
  the GPU request a model launch sends, runs `nvidia-smi -L` in it, and prints
  what it saw, with a hint for the causes it recognizes (unusable CDI spec,
  missing Docker NVIDIA runtime, unpullable image, inaccessible socket). Runs
  as the service account from `secrets.env` before the node is fully
  configured; exit 0 ok or not applicable, 1 failed, 2 configuration problem.
  The probe container is labelled `sparky.probe`, not `sparky.managed`. New
  optional `SPARKY_GPU_CHECK_IMAGE`. `sparky-agent setup` prints the command as
  a next step. Agent only: no protocol, server or schema change. The Docker
  branch of the launch check and `check-gpu` were run against a real Docker
  daemon on a DGX Spark (Docker 29.2.1, DGX OS 7.5.0) and passed; a full
  profile launch through the packaged agent and the Docker error-text hints
  have not been exercised. `VERSION` bumped to `0.2.12`.
- Failed launches and replace-on-launch (container lifecycle): a launch that
  fails to start, or starts and never becomes ready, no longer leaves a
  container behind. It is reported failed as before, then the container is
  stopped (a hung engine gives back its GPU memory and port), its log saved to
  the Container logs page, and it is removed only after the central app
  confirms it stored the log. Before a profile launches, the agent also stops,
  archives and removes every older container that profile left behind, so
  containers carrying a previous, now-stale command line no longer pile up.
  New `sparky.profile_id` container label and `profile_id` on `load_instance`.
  The Profiles page now shows each profile's last finished run - stopped or
  failed, with the first line of why it failed and, for Developer and above, a
  link to the saved log - the first place a failed launch's reason is visible.
  **Upgrade the agents first, then the server:** an older agent rejects the new
  `profile_id` field and drops the whole `load_instance`, leaving the instance
  stuck in `starting`. Containers started before this release carry no profile
  label and are not cleaned up by it; the scheduled and manual cleanup (still to
  build) is for those.
- Container log archive: when an instance is unloaded, the agent now saves the
  container's last 2000 lines of output and its exit reason (state, exit code,
  whether it was killed for running out of memory) on the central app before
  removing the container, so why an engine failed or died is no longer lost
  with it. New **Container logs** page (Models group in the sidebar, Developer
  and above) lists them, shows one with a download of the full text; viewing is
  not recorded in the audit log, and logs can contain prompt content. The
  agent removes the container only after the central app confirms it stored
  the log - if the upload fails or is not confirmed within 30 seconds the
  stopped container is kept and Unload still reports `stopped`. The log is
  uploaded as a series of small gzip chunks (new `container_log_chunk` /
  `container_log_ack` messages), because the WebSocket library closes the
  connection on any message over 32768 bytes. New migration
  `000039_create_container_log_archives`; SCHEMA.md updated. Not in this
  change: archiving a failed launch, replace-on-launch, a live log view and
  retention (the stored logs are not expired yet). **Upgrade the agents first,
  then the server, and run the database migration with the server:** an older
  server ignores the new message and never confirms, so an upgraded agent keeps
  every container it would have removed. The bare-metal backend can only save
  what its 16 KiB in-memory buffer still holds.
- Running instances: a new health state, **Dead**, for an instance whose
  container or process is not running although it is expected to be (exited,
  OOM-killed, or the container was removed by hand, a Docker data wipe, or a
  reimaged node). It is shown with the same red as Failed/Unhealthy and
  distinct from Unhealthy (running but not answering). Previously such an
  instance stayed `running` with a stale health value indefinitely, and
  because a profile with an active instance cannot be launched again, the
  profile was stuck. Reported by the agent's periodic health check (which now
  asks the runtime before probing the engine) and by the reconnect sweep,
  which used to either set the row `stopped` or, for a missing container,
  send nothing at all. New migration `000038_add_instance_health_dead` (adds
  `dead` to `instance_health_status`); SCHEMA.md updated. Upgrade the
  server's database migrations together with the server, and the agents
  before the server (see the health-resume entry under Fixed): a Dead report
  from a new agent is simply ignored by an older server, which logs it.

### Fixed
- Agent: a large model no longer fails to load on a DGX Spark just because it is
  slow to start. The default `SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS` is raised
  from 600 to 1800 (30 minutes). A 43 GB NVFP4 model needs about 10 minutes there
  (weights, `torch.compile`, CUDA graph capture), so the 10 minute default
  reported the load failed seconds before the engine came up. A crash or exit
  still fails the load at once, so only a hung engine takes longer to report.
  A value set in `secrets.env` still wins. `VERSION` bumped to `0.2.20`. The agent
  must be upgraded; the server is unchanged.
- Agent: a Podman node now actually gets its GPU. The agent asked Podman for a
  CDI GPU through the Docker-compatible API, which silently drops the request,
  so every container on a `podman` node started with no GPU and no error
  (verified on rootless Podman 4.9.3 with a valid CDI spec on an RTX 4090: the
  container saw no GPU and `podman inspect` listed no devices). A container
  that needs a CDI GPU is now created through Podman's native API, which
  resolves the CDI name exactly as `podman run --device nvidia.com/gpu=all`
  does; start, logs, stop, remove, list and pull still use the compat API, and
  Docker nodes are unchanged. The same create now omits the shm size when the
  IPC namespace is `host`, because Podman refuses that combination (a vLLM
  profile with `shm_size_gb` could not launch on Podman at all). New gated
  test `agent/runtime/containers/realdaemon_test.go` (build tag
  `realdaemon`) proves this against a real daemon and GPU.
  Note: `nvidia-ctk` 1.20.1 generates a CDI spec (`/var/run/cdi/nvidia.yaml`,
  `cdiVersion` 0.7.0, with an `additionalGids` field) that Podman 4.9.3
  rejects at debug level only; Podman then falls back to a spec in `/etc/cdi`.
  Verified on both the rootless and the rootful (system socket) Podman 4.9.3
  daemon. Not verified: a Podman other than 4.9.3, the packaged agent as
  `serviceloop`, Rocky/SELinux. The agent must be upgraded.
- Packaging: `VERSION` bumped to `0.2.11` so builds carrying the Podman GPU
  fix register as newer than the `0.2.10` packages.
- Agent: health reporting now resumes for an instance that was already running
  when the agent restarted. The agent only checked instances it had loaded
  itself in the current process, so after any agent upgrade or crash-restart
  a loaded model's health froze at its last value on the Dashboard and an
  engine that later hung or died was never noticed, although the container
  (deliberately) kept running. The central app's reconnect sweep
  (`check_instance`) now carries the instance's port and engine type, and the
  agent starts tracking an instance it finds running and checks it at once.
  This works for containers started by older agents too. **Upgrade the agents
  first, then the server:** an older agent rejects the new fields in
  `check_instance`, which would stop the reconnect sweep (including Dead
  detection) on that agent until it is upgraded.
- Agent: Unload now clears a dead instance. `Stop` treats an already-exited or
  already-removed container as success (an exited container is still removed)
  instead of failing, and the bare-metal `Stop` no longer fails for an
  instance it does not track, so an operator can unload an instance reported
  Dead and its profile can be launched again. A container that no longer
  exists is now reported as "not running" rather than as an inspect error.
- Agent: `sparky-agent setup` now joins `serviceloop` to the `docker` group on
  a `docker`-backend node. Previously nothing did, so a freshly provisioned
  Docker node could not reach the Docker socket until an operator ran
  `usermod -aG docker serviceloop` by hand. It is gated on the configured
  backend (`SPARKY_RUNTIME_BACKEND` in the environment, else
  `/etc/sparky-agent/secrets.env`) rather than on the group existing, because
  `docker` group membership is root-equivalent and a bare-metal node with
  Docker installed must not receive it. A fresh install runs setup before
  `secrets.env` is filled in, so after setting the backend to `docker` re-run
  `sudo sparky-agent setup` and restart `sparky-agent`; later upgrades do it
  automatically. Podman is not covered.
- Agent: `SPARKY_MODEL_STORAGE_PATH` now defaults to
  `/opt/sparky/serviceloop/models` on every `runtime_backend`, not just
  `bare-metal`. A `docker`/`podman` node with the variable unset (the real
  Sparks) previously ended up with an empty path, so "Scan nodes for unknown
  models" failed with "model storage path is not configured", a download
  failed with an obscure `mkdir ... permission denied`, and a container launch
  built a malformed model mount. An explicitly configured value is unchanged,
  and `SPARKY_ENGINE_INSTALL_PATH` keeps its bare-metal-only default. The
  agent must be upgraded to pick this up.
- Server install: `sparky-server-db-setup.sh`'s podman path could write
  `DATABASE_URL` and run migrations against a Postgres container that was
  still in its transient first-run restart window, producing a
  connection-refused/"database system is starting up" error - the official
  postgres image starts a temporary instance to run init scripts, stops it,
  then starts the real one, and a single `pg_isready` check can observe the
  temporary instance's own ready state. Now waits for "ready to accept
  connections" to appear twice in the container's logs (the same fix
  `scripts/dev-server.sh`/`scripts/bootstrap_dev_env.sh` already had),
  plus a bounded retry around the migration step itself as a second layer
  of defense.
- Server install: local-database setup no longer requires setting
  `SPARKY_INSTALL_LOCAL_DB` before an unattended `apt`/`dnf install` - many
  organizations' sudo policy disallows an inline environment-variable
  assignment before a `sudo`'d command. Replaced with one standalone script,
  `sparky-server-db-setup.sh` (`scripts/packaging/lib/server-db-setup-cli.sh`),
  run manually after install, identical across `.deb`, `.rpm`, and the
  tarball (`install_server.sh`'s own `--db=`/interactive-prompt path is
  removed too, for the same single-path consistency). The script refuses to
  run against a `secrets.env` that still has the new
  `SPARKY_SETUP_UNACKNOWLEDGED=1` sentinel (`.env.example`) - a fail-fast
  guard against provisioning a real database against an unedited template -
  via a new `require_secrets_acknowledged` helper in `server-common.sh`. A
  `secrets.env` predating this change has no such line and is treated as
  already acknowledged, so an upgrade is never retroactively blocked.

### Changed
- Recorded a finding from real hardware in `PLANNING.md` Known Issues: the default
  `SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS` of 600 is too short for a large NVFP4
  model on a DGX Spark (a 43 GB checkpoint failed to load at 10 minutes though the
  engine came up shortly after; 1800 worked). Documentation only; the default is
  unchanged and the fix is left for a decision.
- Recorded the profile locks and scheduled rotation idea in `PLANNING.md` Future
  Ideas: a team requests a lock on a Model profile, an Admin approves it, and the
  profile loads on a schedule while the lock is active. Documentation only; nothing
  is scoped or built.
- Mechanical project rules are now enforced by a hook instead of only written down.
  `.claude/hooks/guard.py` (registered in the new `.claude/settings.json`, with tests
  in `.claude/hooks/guard_test.py`) runs before every Bash, Write and Edit call and
  blocks a commit or push on `master`, a push that targets `master`, AI-attribution
  text in commit and PR commands, any edit that adds a non-ASCII character to a
  project file, and a new Go file without the license header; a force push is put to
  the user. The `.env` file is denied to the Edit tool. The character rule in
  `CLAUDE.md` is now plain: ASCII only, everywhere, including user-facing strings
  (it previously allowed UTF-8 there), except in Go test files (`_test.go`), where
  fixtures that check Unicode handling may hold the literal characters. No code
  changed.
- Project instructions for AI-assisted work are restructured so a session no longer
  loads about 227 KB of reference text up front. `CLAUDE.md` is now a short core
  (non-negotiable rules, workflow, commands, code style); area rules load
  automatically from `.claude/rules/` when the matching files are touched, and
  `internal/db/CLAUDE.md` and `agent/CLAUDE.md` pull in `SCHEMA.md` and
  `docs/AGENT.md` only in those areas. Local build and run instructions moved to the
  new `docs/DEVELOPMENT.md`, and the bare-metal deployment reference moved to the end
  of `docs/SERVER.md`; the README and `ARCHITECTURE.md` pointers were updated. The
  versioning rule now says every code change gets a proposed version bump and a
  docs-only change is put to the maintainer first. No code changed.
- A vLLM profile's shared memory size is now a container option, not a vLLM
  engine parameter: `shm_size_gb` is no longer accepted in the engine params
  (it was always a `docker run` setting, not a `vllm serve` flag). Migration
  000049 moves each existing value into the profile's container options, paired
  with the host IPC namespace it always implied, so existing profiles launch as
  before. Rolling the migration back puts the value back where the old adapter
  reads it; every other container option and all environment variables are lost.
- The engine type list on the profile form offers only vLLM and llama.cpp.
  Aphrodite had no engine adapter and could not be launched, and support for it
  is deferred until after 1.0.0.
- The sidebar now shows who is signed in: a "Signed in as" line with the
  person's display name (the same one the Users & permissions page lists),
  above the My account link, so windows signed in as different people can be
  told apart. The break-glass SuperAdmin, which is not a user, shows as
  "Break-glass administrator". A long name is cut with an ellipsis (the full
  name is in the tooltip), the name is HTML-escaped, and if it cannot be
  looked up the line is simply left out. It is read when a full page loads, as
  the sidebar is never re-rendered by a section change, so a display name
  changed on the Account page shows after the next full reload. Server only;
  no schema or API change.
- Packaging: `VERSION` bumped to `0.2.15` so builds carrying the signed-in line
  register as newer than the `0.2.14` packages. Both packages move together
  because they share one `VERSION`.
- Packaging: `VERSION` bumped to `0.2.13` so builds carrying the live log view
  and log retention register as newer than the `0.2.12` packages. Both
  packages move together because they share one `VERSION`.
- Packaging: `VERSION` bumped to `0.2.10` so builds carrying failed-launch
  cleanup and replace-on-launch register as newer than the `0.2.9` packages.
  Both packages move together because they share one `VERSION`.
- Packaging: `VERSION` bumped to `0.2.9` so builds carrying the container log
  archive register as newer than the `0.2.8` packages. Both packages move
  together because they share one `VERSION`.
- Unload: the agent now halts the instance and reports `stopped` before it
  archives the log and removes the container, instead of stopping and removing
  in one step (`runtime.Backend` gained `Halt`, `Capture` and `Remove`; `Stop`
  remains as Halt plus Remove).
- Packaging: `VERSION` bumped from `0.2.5` to `0.2.8`, catching up three
  releases at once. Three code changes merged after `0.2.5` without bumping
  `VERSION`, because the automated workflow on the workstation they were
  written from was not configured to bump it per PR: the docker-group join in
  `sparky-agent setup` (should have been `0.2.6`), the Dead instance health
  state (`0.2.7`) and health reporting resuming after an agent restart
  (`0.2.8`). Packages built from master were therefore all `0.2.5`, which
  `apt`/`dnf` treat as no upgrade over the installed `0.2.5` ones. The
  documentation-only PRs in the same window (the container log archive design
  and the lifecycle resume checklist) do not change what is packaged and need
  no bump. The server and agent share one `VERSION`, so both packages move to
  `0.2.8` together. Upgrade the agents first, then the server (see the
  health-resume entry under Fixed).
- Reconnect sweep: an instance the agent finds not running is no longer
  silently set `stopped`; it is reported Dead (see Added) and left for the
  operator to Unload.
- Packaging: `VERSION` bumped from `0.2.4` to `0.2.5` so builds serving the
  model under the profile name register as newer than the `0.2.4` packages
  already installed. **Upgrade the agents first, then the server** (see the
  client-visible entry below). Both packages move together because they share
  one `VERSION`.
- **Client-visible:** the model id an engine serves - what an API client
  sees at `/v1/models` and must send as `model` in a request - is now the
  **profile's name** instead of the full local model path. The central app
  passes it to vLLM as `--served-model-name=<name>` and to llama.cpp as
  `--alias <name>`. Anything that hard-coded the old path as the model id
  (scripts, benchmark harnesses, client configuration) must switch to the
  profile name; vLLM's `model_name` metrics label changes with it. Because the
  name is now the model id, creating or renaming a profile requires a valid
  one: letters, digits and `. _ - :`, with `/` allowed between parts, each part
  starting with a letter or digit, at most 64 characters, no spaces or commas
  (llama.cpp splits `--alias` on commas), and unique across profiles (a
  duplicate now gets a clear message instead of a server error). A profile
  saved earlier with a name that breaks this rule keeps working in the list
  and editor but is refused at launch with a message to rename it. The profile
  form explains the rule and suggests self-describing names, since several
  profiles can load the same model. A `served_model_name` already
  saved in a vLLM profile's `engine_params` is still accepted but ignored (the
  profile name always wins; a note is logged at launch). Instances that are
  already running keep their old id until relaunched, and renaming a profile
  takes effect at its next launch. llama.cpp's `--alias` has not been
  verified against a real `llama-server` yet. **Upgrade the agents first, then
  the server**: an agent that still probes with the model path would see
  vLLM reject it as an unknown model and every load would time out.
- Agent: the load-time readiness probe now names the model by the id the
  engine itself reports at `/v1/models` (the first `data[].id`), falling back
  to the local model path when the engine reports none, instead of always
  sending the model path. Works against engines serving the path (today's
  behavior) and against engines serving a different id; the prerequisite for
  the profile name becoming the served model id (next entry).
- Packaging: `VERSION` bumped from `0.2.3` to `0.2.4` so builds carrying the
  descriptive container names register as newer than the `0.2.3` packages
  already installed. **Upgrade the agents first, then the server**: this adds a
  field to `load_instance`, and an agent that does not know it silently drops
  the command, leaving the instance stuck in `starting`. A new agent with an
  old server works.
- Containers (Docker/Podman backends): containers are now named
  `sparky-<profile name>-<UTC start time>`, for example
  `sparky-Qwen3-8B-FP8-20261008-100459`, instead of `sparky-instance-<id>`, so
  `docker ps` shows which profile a container belongs to and which of several
  is the newest. The profile name is sanitized for Docker. The agent now labels
  each container `sparky.instance_id=<id>` and finds it by that label for
  unload, logs and the post-reconnect `check_instance` sweep, since the new
  name cannot be recomputed from the id. Containers started by an older agent
  (legacy name, no label) are still found and stoppable. Renaming a profile
  does not rename a running container. New optional `load_instance` field
  `container_name`.
- Packaging: `VERSION` bumped from `0.2.2` to `0.2.3` so builds carrying the
  scan-page Select all and the fixed-width dashboard strips register as newer
  than the `0.2.2` packages already installed. The server and agent share one
  `VERSION`, so both packages move together even though only the server's
  web UI changed.
- Dashboard: the GPU utilization and GPU memory strips in the Running
  instances table are now a constant width (24 slots, 119px) instead of
  growing with each sample. The newest reading always fills the rightmost
  slot and older ones shift left, so a new instance's strip fills in from the
  right; with no data yet the empty track is drawn at the same width, so the
  column no longer jumps when the first sample arrives.
- Packaging: `VERSION` bumped from `0.2.1` to `0.2.2` so builds carrying the
  `SPARKY_MODEL_STORAGE_PATH` default fix (below) register as newer than the
  `0.2.1` packages already installed. Only the agent's behavior changes, but
  the server and agent share one `VERSION`, so both packages move together.
- Packaging: `VERSION` bumped from `0.2.0` to `0.2.1` so `.deb`/`.rpm`/tarball
  builds of `sparky-server` and `sparky-agent` that include the scan-and-import
  feature register as newer than the `0.2.0` packages already installed, and
  upgrade cleanly. The scan feature adds a protocol message pair and a
  migration (`000037`), so the server and every agent must be upgraded
  together. No version section is added to this file - cutting a release
  entry remains the maintainer's decision.

### Added
- Scan page: a "Select all" checkbox in each node's results table
  (`web/static/js/select_all.js`) ticks or clears every importable row of that
  table at once, and shows a mixed state when only some are ticked. Blocked
  rows stay unticked. It is only offered where at least one row can be
  imported. An import of more than 1000 selected models is now refused with a
  clear message instead of silently importing only the first 1000.
- Agent: `sparky-agent scan-models [--path DIR] [--json]`, a read-only,
  local listing of the model copies found under a node's model storage
  directory (`agent/modelscan`), first piece of importing models that were
  placed on a node outside Sparky. Format and quantization are inferred from
  file names (no marker files exist), a leftover rsync temp file flags a
  copy as possibly incomplete, and symlinks are never followed. Needs none
  of `secrets.env`'s variables, so it can be run by hand as the `serviceloop`
  account.
- Protocol: `scan_models` (central app to agent) and `scan_models_result`
  (agent to central app), asking a node to run the same scan. The command
  carries no path - the agent only ever scans its own configured
  `SPARKY_MODEL_STORAGE_PATH`. As with every protocol change, the agent and
  server must be upgraded together (`DecodePayload` rejects unknown fields).
- Inventory: scan and import service (`internal/inventory`). `StartScan`
  asks the chosen nodes for the model copies on their disk, the agent's
  `scan_models_result` is diffed against Node model inventory (present,
  stale and incomplete rows count as known; removed rows are offered for
  revival), and `Import` adds the chosen copies as `present` with no placing
  transfer. Admin and SuperAdmin only (`rbac.CanImportModels`, no
  `manage_model_store` grant path). Everything a node reports is
  re-validated; import takes size and file name from the stored scan, never
  the request. An entry whose later delete would remove its whole directory
  (whole-repo or `UNKNOWN` quantization) is refused while other models share
  that directory, and a gguf quantization override must pick out exactly its
  own file. Imports are audited (`imported_model`, against the node). Scan
  results live in memory for 15 minutes, with at most 100 live scans.
- Inventory page: an Admin-only "Scan nodes for unknown models" link to a
  new `/inventory/scan` page. Pick one or more nodes, the results appear as
  each node answers (the page polls `GET /inventory/scan/{id}`, no SSE),
  then tick the models to add and confirm (`POST /inventory/import`).
  gguf rows let the Admin correct the guessed quantization; rows that could
  not be imported safely are shown but cannot be ticked, with the reason.
  All three POST routes are CSRF-protected and body-limited.
- Docs: `docs/AGENT.md` (scan-models subcommand and what the scan can and
  cannot infer), `ARCHITECTURE.md` (the `scan_models` command pair and its
  trust model), `CLAUDE.md` (Inventory sidebar tiers), and a `PLANNING.md`
  Decisions Log entry for the scan and import design.
- Node model inventory: `placed_via` is now nullable (migration
  `000037_node_model_inventory_placed_via_nullable`, not yet applied to any
  environment by this change). `NULL` marks a copy imported from disk, which
  no transfer placed. `NodeModelInventoryRepository.Upsert` takes `""` for
  that case and `PlacedVia` reads back as `""`, the same empty-string
  convention `quantization` already uses.
- Nodes: a free-text `comment` field (migration `000036_add_nodes_comment`)
  for recording which team/model is currently using a node, ahead of the
  future profile-locking/scheduling system (see PLANNING.md Future Ideas).
  Editable by Admin and PowerDev (`rbac.CanEditNodeComment`, broader than the
  rest of the Nodes page's Admin-only edit floor) from a new
  `/nodes/{id}/comment` page, separate from the existing Admin-only node edit
  page. `comment_updated_by`/`comment_updated_at` record who last changed it
  and when, including clearing it. Always audited (`set_node_comment`), same
  pattern as `set_default_transfer_interface`.
- `docs/SERVER.md`: a linear, zero-to-running walkthrough for standing up
  `sparky-server` for the first time (install, database, first-run setup,
  first node registration), ending where `docs/AGENT.md` picks up - a
  shortcut through `CLAUDE.md`'s own Build and Run section, not a
  replacement for it. Linked from `README.md`'s Quick Start and
  Documentation table, and `CLAUDE.md`'s Bare-metal deployment section.
- Models redesign cleanup: trued up stale documentation left behind across
  the ten-PR effort - CLAUDE.md's sidebar-tier sentence (Models group is now
  Inventory + Profiles, not Profiles + a sidebar-level Transfers entry) and
  its repo-layout tree (`internal/inventory`, `internal/modelsource`, and
  `internal/transfers`' updated description), docs/AGENT.md's "SSH identity
  and network interfaces" section (dropped a leftover "the transfer itself is
  not built yet" sentence from before peer-to-peer transfer existed), and
  ARCHITECTURE.md's Manual Tests checklist and PLANNING.md's Future Ideas
  (both still named the redesign as in-flight work). No code changes.
- Model profiles: the create/edit form's model_ref/quantization/format are no
  longer free-typed - a target node is chosen first, then the form offers only
  that node's own present Inventory entries as a picker, encoded as one
  `entry` value (`internal/httpapi`'s `encodeEntry`/`decodeEntry`, reused from
  the transfer form). Saving now requires the chosen (node, model_ref,
  quantization, format) triple to actually be present on that node -
  `internal/profiles.Service.resolve` checks via `internal/inventory` ahead of
  persistence (a friendly "not present in the target node's inventory" error),
  and the database itself now also enforces it: `model_profiles.quantization`
  is `NOT NULL` (migration `000034`, historical rows backfilled to the
  sentinel `UNKNOWN`) and a new composite foreign key,
  `model_profiles_target_inventory_fkey` (migration `000035`), ties
  `(target_node_id, model_ref, quantization, format)` to Node model
  inventory's own primary key - deleting an inventory entry a profile still
  references now fails cleanly instead of silently orphaning the profile.
- Model profiles: deletion is wired up end to end -
  `internal/profiles.Service.DeleteProfile` already existed, fully
  `rbac.CanManageProfiles`-gated and audited (`deleted_profile`), but had no
  route; `POST /profiles/{id}/delete` and a confirm-then-POST Delete action
  on the Profiles page are new.
- Documented a pending pre-release task: a full manual test plan for the GUI
  must be written once it reaches its final release-candidate state, tracked as
  an unchecked item in ARCHITECTURE.md's Manual Tests checklist and in
  PLANNING.md's Future Ideas.
- Go module and repository skeleton: `cmd/sparky-server` and `cmd/sparky-agent`
  entry points that load and validate their environment configuration and fail
  fast on startup, per ARCHITECTURE.md Application Lifecycle. No routes or
  agent protocol handling yet.
- `.gitignore`
- Database layer: `internal/db` connection pool (pgx/v5), verified with a
  ping before `sparky-server` proceeds past startup, per ARCHITECTURE.md
  Application Lifecycle. First migration (`000001_create_users`) creates the
  `users` table per SCHEMA.md.
- Documented the `golang-migrate` CLI install step (CLAUDE.md, CONTRIBUTING.md)
  now that `migrations/` actually exists and Database Setup/Migrations depend
  on it.
- `sparky-server` now actually loads `.env` on startup (`godotenv`), so
  CLAUDE.md's documented `cp .env.example .env` workflow works as written. A
  missing `.env` is treated as expected (production never has one); a
  present-but-malformed one logs a non-fatal warning. `sparky-agent` is
  unaffected - its local dev convention is a secrets file, not `.env`.
- CLAUDE.md: a disposable-Postgres-via-podman recipe in Database Setup, and a
  warning against `apt install python3-migrate` - an unrelated package Debian/
  Ubuntu's command-not-found hook suggests for the same `migrate` command
  name.
- `internal/db`'s `UserRepository`: create, find-by-AD-SID, update last
  login, and update tier (elevation), matching the `users` table per
  SCHEMA.md. Covered by integration tests against a real Postgres instance,
  per ARCHITECTURE.md Testing Strategy - they skip cleanly if `DATABASE_URL`
  is unset rather than failing.
- `internal/auth`: the `IdentityProvider` interface and its on-prem AD
  implementation (`LDAPProvider`, `go-ldap/v3`) - service-account bind, user
  search by `sAMAccountName`, and login-gate group membership resolution via
  `LDAP_MATCHING_RULE_IN_CHAIN`, per ARCHITECTURE.md Auth & Identity
  Provider. Password verification uses a dedicated connection so a user's
  own directory permissions never replace the service account's for the
  group-membership lookup, and explicitly guards against LDAP's
  unauthenticated-bind pitfall (a bind with a valid DN and an empty password
  otherwise succeeds without checking the password). No HTTP or session
  wiring yet. Unit-tested against a fake LDAP connection.
- `internal/session`: hand-rolled HMAC-SHA256 signed cookie sessions (no
  server-side store), matching the "own it, don't add dependencies you
  don't need" reasoning already on record for `chi`.
- `internal/httpapi`: the `chi` router, `POST /login` and `POST /logout`
  handlers, and `RequireSession` middleware for future protected routes.
  `LoginService` wires `internal/auth`'s identity provider and
  `internal/db`'s Users repository together - it enforces the login-gate
  group check (`AuthenticatedUser.InAccessGroup`), provisions first-time
  users at `TierReadOnly`, and updates `last_login_at` on repeat logins.
  `sparky-server` now runs a real HTTP listener with graceful shutdown on
  SIGTERM/SIGINT, completing ARCHITECTURE.md's Application Lifecycle up
  through routes and the listener (the Setup Check step is still not
  implemented). Verified with a real `httptest` browser round trip
  (cookiejar, actual `Set-Cookie` parsing) against a fake identity
  provider, and the compiled binary was smoke-tested end-to-end against a
  real Postgres instance.
- Migrations `000002_create_permission_overrides` and
  `000003_create_break_glass_credential`, with `internal/db`'s
  `PermissionOverrideRepository` (grant/get/revoke the `manage_model_store`
  capability) and `BreakGlassRepository` (get/set the isolated break-glass
  credential row). The break-glass table can hold at most one row by
  construction - a boolean primary key fixed to `true` plus a matching
  CHECK constraint, verified empirically by attempting a second insert and
  confirming Postgres rejects it. This is Phase A of the "Users, RBAC
  tiers, SuperAdmin break-glass" work (PLANNING.md v0.1.0); no RBAC logic
  or SuperAdmin login yet, just the storage layer. Covered by integration
  tests against a real Postgres instance, same pattern as the Users
  repository.
- `.gitignore`: `.claude/settings.local.json`, so contributors without a
  personal global git ignore for it (Claude Code's own local-override
  settings file) can't accidentally commit it.
- `internal/rbac`: `CanElevate` and `CanManageModelStore`, pure functions
  implementing SCHEMA.md Users' Elevation rules and the
  `manage_model_store` permission override, plus `Service.ElevateTier` as
  the single sanctioned path to a tier change - it fetches the target's
  current tier fresh, checks the rule, and only then persists via
  `UserRepository.UpdateTier`. This is Phase B of the "Users, RBAC tiers,
  SuperAdmin break-glass" work; no SuperAdmin login yet. `CanElevate` is
  exhaustively table-tested across all 16 tier-pair combinations.
- SuperAdmin break-glass login - Phase C, and the last phase, of "Users,
  RBAC tiers, SuperAdmin break-glass". `sparky-server set-superadmin-password`
  is a new interactive CLI subcommand (no terminal echo, via
  `golang.org/x/term`) that hashes the password with a hand-rolled Argon2id
  wrapper (`internal/auth`) and stores it via `BreakGlassRepository`.
  `POST /login/break-glass` is a separate endpoint from the regular AD
  login, not a special case inside it, since the SuperAdmin is not an
  LDAP/AD identity. `internal/session` and `internal/httpapi`'s
  `RequireSession` now carry `IsSuperAdmin` alongside `UserID`, matching
  `internal/rbac.Actor`'s existing shape. Verified as a genuine end-to-end
  flow: the interactive CLI ran through a real pseudo-terminal (required,
  since `x/term`'s no-echo behavior doesn't work over a plain pipe), the
  resulting hash was confirmed in Postgres, and the compiled server was
  then started for real and logged into against that exact stored
  credential over HTTP.
- `sparky setup` CLI first-run wizard (`cmd/sparky-server/setup.go`), and
  `internal/httpapi`'s `setupGate` middleware that enforces it: every
  route responds 503 `SETUP_REQUIRED` until the break-glass password has
  been set. The gate checks the database only until it first observes
  setup complete, then caches that forever - a `sparky-server setup` run
  in another terminal takes effect on the running server's very next
  request, no restart needed, which was verified live against a real
  running server, not just asserted. `setup` shares its prompt/hash/store
  logic with `set-superadmin-password`, adds a database-readiness check
  (a clear `migrate ... up` hint if the schema isn't there), and is safely
  re-runnable.
- Audit log: migration `000004_create_audit_log` creates the `audit_log`
  table per SCHEMA.md, `internal/db.AuditRepository` is its append-only
  writer, and `internal/audit.Recorder` is the single sanctioned path to
  it - it writes the authoritative Postgres record, then additionally
  emits a structured JSON line to a configured stream (stdout in
  production), per ARCHITECTURE.md Audit Log's always-on, shipper-friendly
  stream. Wired into `internal/rbac.Service.ElevateTier` (`elevated_user`),
  covering both a regular Admin actor and the SuperAdmin -
  `is_superadmin_action` and a nil `actor_id` for the latter, since the
  SuperAdmin is not a `Users` row - in the same code path, so there is no
  separate branch that could accidentally skip the audit write.
  `audit_settings` (retention, syslog/GELF forwarding) and the generic
  HTTP audit middleware ARCHITECTURE.md describes are deferred - see
  PLANNING.md Decisions Log 2026-08-10. Covered by integration tests
  against a real Postgres instance (including that the migration's `down`
  reverses cleanly), same pattern as the Users and Permission overrides
  repositories.
- Node registry: migration `000005_create_nodes` creates the `nodes`
  table per SCHEMA.md - `node_type`, `container_runtime`, and
  `agent_status` as Postgres enums, `gpu_memory_gb`/`cpu_memory_gb` split
  from the start, and a `CHECK` constraint enforcing that
  `container_runtime` is set if and only if `node_type = docker-gpu`.
  `fabric_group_id` is not part of this migration - it references
  `fabric_groups`, which doesn't exist until v0.3.0 - and `registered_by`
  is nullable, since the break-glass SuperAdmin can register a node too
  and is not a `Users` row. `internal/db.NodeRepository` covers Create,
  FindByID, and List. `rbac.CanManageNodes` (Admin or SuperAdmin only, no
  permission-override path) and `internal/nodes.Service.RegisterNode` are
  the single sanctioned path to a new node - RBAC check, parameter
  validation, persist, then audit (`registered_node`, the audit log's
  second real caller after `elevated_user`). No HTTP handler yet, same
  precedent as RBAC Phase B and the audit log itself. Covered by
  integration tests against a real Postgres instance, including that the
  `CHECK` constraint rejects a mismatched `node_type`/`container_runtime`
  pair and that the migration's `down` reverses cleanly.
- `agent/runtime/containers`: the Docker/Podman runtime backend - Phase 1
  of the agent runtime/WebSocket work. `Backend.StartContainer`/
  `StopContainer`/`IsRunning` via `github.com/moby/moby/client` (the
  upstream project renamed from `docker/docker`), including pull-if-missing
  (the raw Engine API does not auto-pull like the `docker run` CLI does)
  and CDI GPU device requests. Non-GPU container lifecycle fully verified
  against a real local Podman daemon - create, pull, start, inspect, stop,
  remove. CDI GPU passthrough itself has a documented open gap: neither
  Docker API mechanism for requesting a CDI device triggered CDI
  resolution through Podman 4.9.3's compat socket in testing, even though
  Podman's own CLI resolves CDI names correctly - see PLANNING.md's
  2026-08-10 Decisions Log entry and Known Issues table. Retry/CDI-request
  construction logic unit-tested against a fake client.
- `internal/agentproto`: the shared WebSocket/JSON protocol message types
  used by both binaries - Phase 2 of the agent runtime/WebSocket work.
  `Envelope{Type, RequestID, Payload}` per ARCHITECTURE.md Protocol's
  request-ID correlation field, plus `Hello`/`HelloAck`/`Heartbeat`/
  `ErrorPayload` payload types and `NewEnvelope`/`DecodePayload` helpers.
  `DecodePayload` rejects unknown JSON fields, so decoding a payload with
  the wrong Go type for its `Envelope.Type` fails loudly rather than
  silently zero-filling fields that don't overlap. Pure types - no
  networking, bearer-token enforcement, or connection lifecycle yet;
  covered entirely by marshal/unmarshal round-trip tests.
- Node bearer token issuance and storage - Phase 3 of the agent runtime/
  WebSocket work. Migration `000006_add_node_bearer_token` adds
  `nodes.bearer_token_hash`. `internal/auth`'s `GenerateNodeToken` makes a
  `spk_`-prefixed 256-bit random token; `HashNodeToken`/`VerifyNodeToken`
  use plain SHA-256, not Argon2id like the break-glass credential -
  deliberately, since a memory-hard KDF only helps against a low-entropy
  human-chosen secret, not an already-random 256-bit token, and would add
  needless latency to every agent reconnect. `nodes.Service.RegisterNode`
  now returns the plaintext token once, alongside the created node; only
  its hash is ever persisted, and that hash is excluded from `Node`/
  `FindByID`/`List` so it can't leak through the future Nodes dashboard.
  Migration verified up and down against a real local Postgres instance.
- `internal/agentconn`: the server-side Agent-Communication Layer - Phase 4
  of the agent runtime/WebSocket work, ARCHITECTURE.md's "only component
  that speaks the agent protocol." `Handler`, mounted at `GET
  /agent/connect`, uses `github.com/coder/websocket` to accept the
  connection and run the hello/auth handshake (`internal/agentproto`)
  against new `internal/nodes.AuthService` - the first real caller of Phase
  3's stored bearer token hash (new `db.NodeCredential`/
  `FindCredentialByName`/`SetAgentStatus`). A rejected handshake (unknown
  node name or wrong token) gets the same generic reason either way, so it
  can't be used to enumerate node names. The success ack is sent only after
  the node is marked `online` in `agent_status` and added to `Registry`
  (which just tracks live connections for now - no command dispatch yet),
  so the agent can never observe acceptance before the central app's own
  state reflects it. `agent_status` only ever reaches `online`/`offline` for
  now, not `unreachable` - that needs a heartbeat timeout with nothing to
  time out yet, since the agent doesn't send heartbeats until Phase 5; see
  PLANNING.md Known Issues. Verified end-to-end through the real compiled
  `internal/httpapi` router with a real Postgres-issued token and a real
  WebSocket client, in addition to the committed fake-based unit tests.
- `agent/connection`: the agent-side Connection goroutine - Phase 5, and
  the last phase, of the agent runtime/WebSocket work. `Conn.Run` dials
  `SPARKY_CENTRAL_URL`, presents `SPARKY_BEARER_TOKEN`/`SPARKY_NODE_NAME`
  in the same hello/auth handshake `internal/agentconn` expects, and
  reconnects with exponential backoff (1s-30s, equal jitter, reset after
  any accepted handshake) on disconnect - per docs/AGENT.md Service
  Architecture Notes. Also sends a `heartbeat` envelope every 30s over an
  established connection. `agent/runtime/containers.Backend` (Phase 1) is
  wired in as a field, ready for a real command type to dispatch to once
  Model profiles/Running instances define one - `dispatch` today only
  recognizes `heartbeat`/`error`, logging anything else, since no command
  message type exists yet. `cmd/sparky-agent` now actually starts the
  connection loop on `SIGTERM`/`SIGINT`-cancellable context instead of
  just validating config and exiting. Verified end-to-end (ad hoc, not
  committed) with the real compiled `sparky-server`/`sparky-agent`
  binaries over a real TCP socket: connect, `agent_status` -> `online`,
  `SIGTERM` -> clean shutdown -> `offline`, and a second run with the
  server killed mid-connection showing real backoff growth and a
  successful reconnect once the server came back.
- Model profiles schema + `internal/db.ProfileRepository` - Phase 1 of
  the Model profiles work (PLANNING.md). Migration
  `000007_create_model_profiles` matches SCHEMA.md's Model profiles,
  single-node only for v0.1.0: `topology` is declared with both enum
  values up front, but a `model_profiles_single_node_only` CHECK
  constraint is what actually enforces the scope (rejects `clustered`
  or a null `target_node_id`) - `fabric_group_id` itself isn't part of
  this migration at all, same reasoning as `nodes.fabric_group_id`.
  `ProfileRepository` covers Create/FindByID/List/Update/Delete;
  `engine_params` is `jsonb NOT NULL DEFAULT '{}'::jsonb`. Verified up
  and down against a real local Postgres instance, plus integration
  tests confirming the CHECK constraint rejects both violations via a
  direct `INSERT`, not just that the Go API happens to never construct
  one.
- `internal/engines` - Phase 2 of the Model profiles work. The `Adapter`
  interface and a `Registry` mapping `db.ProfileEngineType` to it, plus
  vLLM and llama.cpp-style adapters (Aphrodite is v0.3.0 scope). An
  adapter reports its engine's fixed `requires_full_gpu_residency` and
  validates the handful of `engine_params` keys Sparky recognizes when
  present, passing everything else through unvalidated - `engine_params`
  stays deliberately opaque beyond that, per SCHEMA.md Model profiles.
  llama.cpp's recognized keys (`n_gpu_layers`, `ctx_size`, `threads`)
  were confirmed against a real `llama-server --help`, not guessed;
  vLLM's reflect well-established, stable CLI arguments but weren't
  verified against a live install (impractical here - vLLM's CUDA/torch
  dependency chain). Pure validation logic, no networking or container
  calls - no database dependency either, unlike most of this project's
  other packages.
- `internal/profiles.Service` - Phase 3, and the last phase, of the
  Model profiles work: RBAC-gated (new `rbac.CanManageProfiles` -
  PowerDev, Admin, or SuperAdmin) `CreateProfile`/`UpdateProfile`/
  `DeleteProfile`. `RequiresFullGPUResidency` is deliberately absent
  from the input params - it's derived from the resolved engine adapter
  (Phase 2), not caller-supplied, so it can never disagree with the
  chosen `EngineType`. Validates `engine_params` through the adapter
  registry and confirms `target_node_id` refers to a real registered
  node (`internal/nodes`) before persisting (Phase 1) and auditing
  every create/update/delete. No HTTP handler yet, same precedent as
  the node registry. All three Model profiles phases are now done -
  the top-level checklist item is checked off in PLANNING.md.
- `model_transfers` and `node_model_inventory` schema and repositories -
  Phase 1 of the Model transfers work. Migrations `000008`/`000009` per
  SCHEMA.md Model transfers and Node model inventory; `source_type`/
  `source_node_id` get the same CHECK pairing as `nodes.container_runtime`/
  `node_type`, enforced now even though nothing produces `peer_node` yet
  (v0.3.0 rsync work). `node_model_inventory` has no separate `id` -
  `(node_id, model_ref)` is the composite primary key, and
  `NodeModelInventoryRepository.Upsert` replaces the existing row rather
  than inserting a new one per transfer, the same `ON CONFLICT` pattern as
  `PermissionOverrideRepository.Grant`. `ModelTransferRepository` covers
  `Create`, `FindByID`, `UpdateProgress`, and `SetStatus` (which stamps
  `completed_at` only for the three terminal statuses). Covered by
  integration tests against a real Postgres instance, including both
  directions of the CHECK constraint violation and a verified up/down/up
  migration cycle.
- Model transfers Phase 2: protocol extension and dispatch capability.
  `internal/agentproto` gains `TypeStartTransfer` (central -> agent) and
  `TypeTransferProgress` (agent -> central) message types - the latter's
  `Status` field is a plain string, not `db.TransferStatus`, since this
  package has no dependency on `internal/db`. `internal/agentconn.Registry`
  gains its first real send capability, `Send(ctx, nodeID, envelope)
  error`, returning the new `ErrNodeNotConnected` when the target node has
  no live connection; it only holds its mutex for the map lookup, not the
  network write, since `coder/websocket` supports concurrent writes on one
  connection. `Handler` gains a pluggable `OnMessageFunc` callback (a new
  required `NewHandler` parameter, nil-able) for message types it doesn't
  handle internally - `hello`/`hello_ack`/`heartbeat` stay silently
  internal, `error` is logged, everything else is forwarded. `readLoop` now
  actually decodes every message instead of discarding it unread.
  `cmd/sparky-server` currently passes `nil` for `onMessage` - nothing
  dispatches a real command until Phase 3 exists. Pure types/plumbing,
  covered by unit tests using real `coder/websocket` connections, no actual
  download involved.
- `agent/transfer.Executor` - Model transfers Phase 3, the agent-side
  Transfer Executor. Downloads a Hugging Face model repository over plain
  `net/http` - no `huggingface_hub`/Python, no `git`/`git-lfs` on the
  agent host, see PLANNING.md's Decisions Log. Lists a repo's files via
  `GET /api/models/{repo}`, HEAD-requests each file's size up front so
  `BytesTotal` is accurate from the first progress report, then downloads
  each via `GET /{repo}/resolve/{revision}/{file}`. A file already present
  at its full remote size is skipped; a partial file is resumed via a
  `Range` request when the server honors it - a `200` response to a
  resumed request (some small, non-LFS Hugging Face files silently ignore
  `Range` despite advertising `Accept-Ranges: bytes`, confirmed against a
  real repo) is treated as "start this file over," never appended to
  blindly. Progress is throttled by a byte threshold (4 MiB default), not
  wall-clock time. Wired into `agent/connection.Conn`'s dispatch on
  `TypeStartTransfer`: one goroutine per active transfer, pushing
  `TypeTransferProgress` back over the connection via Phase 2's plumbing.
  `Conn` gained a `sync.WaitGroup` around transfer goroutines and `Run`
  now waits on it before returning, so a graceful shutdown lets an
  in-flight transfer reach a safe stopping point instead of killing it
  mid-write - the behavior docs/AGENT.md already documented but nothing
  built until now. 9 new unit tests in `agent/transfer` (full download,
  periodic progress, real resume, a server that ignores `Range`,
  skip-if-complete, list/download error handling, a canceled context, a
  nested file path) plus 2 new tests in `agent/connection`. Manually
  verified end to end against the real Hugging Face Hub
  (`hf-internal-testing/tiny-random-bert`): a full download landed
  byte-correct files, a re-run skipped every file, and resuming a
  truncated file produced output `md5sum`-identical to a fresh
  independent download.
- `internal/transfers.Service` - Model transfers Phase 4, the last of the
  four, completing the milestone item. RBAC-gated with the existing
  `rbac.CanManageModelStore`; `Service.canManageModelStore` resolves its
  `hasOverride` argument itself, only querying
  `PermissionOverrideRepository.Get` for a PowerDev actor (Admin/SuperAdmin
  already have the capability implicitly, and no other tier can have it
  regardless). `InitiateTransfer` checks `agentconn.Registry.Connected` and
  returns the new `ErrDestNodeOffline` before creating the `model_transfers`
  row, so an unreachable destination never leaves behind a queued transfer
  nothing will pick up; only then does it persist (`queued`,
  `TransferSourceInternet` - v0.1.0 has no peer-replication source yet) and
  dispatch `TypeStartTransfer`. `HandleTransferProgress` is `Service`'s
  `agentconn.OnMessageFunc` for `TypeTransferProgress` - trusts the
  connection's own authenticated `nodeID` rather than a value out of the
  transfer row, updates `bytes_transferred`/`status`, and upserts
  `node_model_inventory` (`present`) once status is `completed`, looking up
  the transfer's `model_ref` via `FindByID` since the wire payload doesn't
  carry it. As an `OnMessageFunc` with no return value, failures are logged
  through a `*log.Logger` dependency, the same shape as `agentconn.Handler`'s
  own. No HTTP handler yet, same precedent as the node registry and Model
  profiles. 17 unit tests against fakes, covering RBAC denial (including the
  PowerDev-with/without-override split), an offline destination node, and
  the happy path through to a completed transfer; `go test -race` clean.
- Running instances: single-node load/unload, completing that v0.1.0
  milestone item - the Model Lifecycle Orchestrator (ARCHITECTURE.md
  Component Breakdown). Migration `000010_create_running_instances` and
  `internal/db.RunningInstanceRepository` (Create, FindByID,
  FindActiveByProfileID, SetStatus - COALESCE-preserves `actual_port`
  across a status transition with nothing new to report).
  `internal/engines.Adapter` gained `BuildLaunchSpec(params)
  (LaunchSpec, error)`, translating each engine's recognized
  `engine_params` into an image and command-line flags (`--gpu-layers`/
  `--ctx-size`/`--threads` for llama.cpp; `--tensor-parallel-size`/
  `--gpu-memory-utilization`/`--dtype`/`--quantization`/`--max-model-len`
  for vLLM) - deliberately excludes `--model`/`--port`, which only the
  agent (local storage layout) and the profile itself (a fixed value, not
  engine-specific) can supply. `agentproto` gained
  `TypeLoadInstance`/`TypeUnloadInstance` (central to agent) and
  `TypeInstanceResult` (agent to central). `agent/connection.Conn.dispatch`
  gained matching cases (a new `instanceWG`, separate from `transferWG`),
  `resolveModelPath` (the model's whole directory for a full-GPU-residency
  engine, a single `.gguf` file for a partial-offload one - see
  PLANNING.md's Known Issues for the multi-quantization gap this creates),
  and `sendInstanceResult`. `agent/runtime/containers.Spec` gained
  `Cmd`/`Port`/`Mounts`, wired into `container.Config`/`HostConfig` -
  `Port` publishes the identical port number on host and container;
  `Mounts` bind-mounts the agent's model storage root read-only at the
  same path inside the container, so a resolved `--model` path needs no
  translation. `InstanceContainerName` (`sparky-instance-{id}`) is a new
  deterministic container-naming helper, letting `UnloadInstance`'s wire
  payload carry only an instance ID rather than the central app tracking
  a live container ID of its own. `rbac.CanLaunchInstances` (Developer,
  PowerDev, Admin, or SuperAdmin - CLAUDE.md's already-documented
  "Developer launch" sidebar tier) guards both load and unload, the same
  one-function-covers-both shape as `CanManageModelStore`.
  `internal/lifecycle.Service` ties it together: `LoadInstance` refuses a
  second concurrent load for the same profile (`ErrAlreadyRunning`) and an
  offline target node (`ErrTargetNodeOffline`) before persisting anything,
  resolves the launch spec, creates the `running_instances` row,
  dispatches, and audits (`loaded_model` - SCHEMA.md's own audit log
  example); `UnloadInstance` requires the instance to currently be
  `running` (`ErrInstanceNotRunning`), transitions it to `stopping`,
  dispatches, and audits (`unloaded_model`); `HandleInstanceResult` is the
  `agentconn.OnMessageFunc` that updates `running_instances` from whatever
  the agent reports. No `running_instance_nodes` table, Green/Blue/Red
  eligibility, or reduced-capacity launch handling - all v0.3.0 clustering
  scope. No HTTP handler yet, same precedent as the node registry, Model
  profiles, and Model transfers. Verified with real integration tests
  against Postgres (including a migration up/down/up cycle) and unit
  tests against fakes across every touched package; `go test -race`
  clean.
- Metrics: live telemetry collection, completing that v0.1.0 milestone
  item (ingestion only - "and dashboard" in the item's name is the
  eventual consumer, built separately by the still-unstarted Dashboard UI
  item; retention/downsample/export are the separate v0.4.0 Historical
  metrics milestone). New `agent/telemetry.Collector` (ARCHITECTURE.md's
  Telemetry Collector component) reads `nvidia-smi` (aggregated across
  however many GPUs it reports - averaged utilization, summed memory,
  unverified against real GPU hardware, an honest gap logged in
  PLANNING.md's Known Issues) and `/proc/stat`/`/proc/meminfo` directly
  (confirmed against this dev machine's real files). CPU utilization is a
  stateful delta between successive `Read` calls - the first reading
  after agent startup is always 0, with nothing yet to diff against.
  `agentproto` gained `TypeTelemetry` (agent to central, unprompted) and
  its `Telemetry` payload, `RecordedAt` trusted from the agent the same
  way `Heartbeat.SentAt` already is. Migration `000011_create_metrics`
  creates the `metrics` table per SCHEMA.md - no separate `id` column,
  `(node_id, recorded_at)` is the composite primary key.
  `internal/db.MetricsRepository` is write-only for now, same precedent
  as `AuditRepository`. `RunningInstanceRepository` gained
  `FindActiveByNode` (status = `running` specifically) so ingestion can
  resolve `running_instance_id` server-side, from the connection's own
  authenticated node identity - the agent is never asked to track its own
  Running-instance state. `agent/connection.Conn` gained a telemetry
  goroutine (own ticker, `Config.TelemetryPollInterval` -
  `SPARKY_TELEMETRY_POLL_INTERVAL`, parsed and validated fail-fast by
  `cmd/sparky-agent`) alongside the existing heartbeat goroutine; a
  zero/negative interval is guarded against inside `sendTelemetry` itself
  (logs and disables telemetry for that connection) since
  `time.NewTicker` panics on one and an unrecovered goroutine panic would
  take the whole agent process down over what should only disable one
  feature. `internal/metrics.Service.HandleTelemetry` is the
  `agentconn.OnMessageFunc` that persists a reading - unlike
  `internal/transfers.Service`/`internal/lifecycle.Service`, no RBAC
  check or audit record, since a telemetry push is agent-initiated
  observational data, not a human actor's state-changing action. No HTTP
  handler yet, same precedent as every other v0.1.0 service so far.
  Verified with real integration tests against Postgres (including a
  migration up/down/up cycle) and unit tests against fakes/real `/proc`
  fixtures across every touched package; `go test -race` clean.
- Dashboard UI Phase 1: base layout/sidebar shell, session-gated routing,
  and three working read-only pages (Dashboard overview, Nodes, Model
  profiles) - the first real frontend code in the repo, and the first
  HTTP wiring for `internal/nodes.Service`/`internal/profiles.Service`/
  `internal/lifecycle.Service`. New `web` package (`web.FS`,
  `//go:embed templates static`) holds the templates and static assets
  (htmx 2.0.10 vendored, plain CSS - CLAUDE.md Tech Stack). Each page is
  parsed together with the base layout into its own isolated
  `*template.Template` (`internal/httpapi.loadPageTemplates`) rather than
  one combined `ParseGlob`, since every page defines a block also named
  `"content"` and a shared template set would make the last-parsed page
  silently win for all of them. `render` serves the full document or just
  the `"content"` block depending on htmx's own `HX-Request` header - one
  template serves both a full page load and an
  `hx-get`/`hx-target="#main-content"` partial swap. `internal/nodes.Service`,
  `internal/profiles.Service`, and `internal/lifecycle.Service` each
  gained an unguarded `List*` method (viewing is available at the lowest
  RBAC tier and is never audited); `httpapi.New` now also takes
  `nodeLister`/`profileLister`/`instanceLister` and a `*log.Logger`, and
  returns `(*API, error)` - a template parse failure is now a
  startup-time failure, not a broken page on first request.
  `RunningInstanceRepository` gained `List` for the Dashboard's fleet
  summary. `RequireSession` (defined during the AD/LDAP auth work, unused
  until now) gates the three new routes; `/` redirects to `/dashboard`,
  `/static/*` stays public. No write/action forms and no HTML login page
  yet - both are Dashboard UI Phase 2, along with the remaining five
  sidebar sections (Transfers, Metrics, Users & permissions, Audit log,
  Settings). Verified with unit tests against fakes for every new
  handler, and a genuine end-to-end pass against the actual compiled
  `sparky-server` binary: real Postgres, a real `set-superadmin-password`
  run over a real pty, a real `POST /login/break-glass`, then
  `curl`+cookiejar against every new route, an `HX-Request: true` partial
  fetch, both static assets, and an unauthenticated request confirming
  the existing JSON 401 - not just asserted, actually run. No visual
  browser check was possible in this sandboxed environment (no display) -
  confirmed with the user as the verification approach for this phase.
- Dashboard UI Phase 2: a real HTML login page (`GET /login`,
  `web/templates/pages/login.html`) and a logout control in the sidebar.
  `POST /login` now serves both the existing JSON API contract and the
  login page's own `application/x-www-form-urlencoded` submission,
  branching on `Content-Type` (`isFormRequest`/`handleLoginFormSubmit` in
  the new `login_page.go`) - ordinary content negotiation, not a second
  endpoint, since it's the same identity source and login flow as the
  JSON contract, just two response formats. A failed submission
  re-renders the login page in place with an error message (no
  flash-message mechanism exists to carry one across a redirect); a
  successful one redirects to `/dashboard`. `GET /login` redirects an
  already-authenticated request straight to `/dashboard`. `handleLogout`
  now sets `HX-Redirect: /login` so the sidebar's new logout control (an
  `hx-post` to `/logout`) drives a full client-side navigation back to
  the login page. `RequireSession`'s unauthenticated response is
  deliberately left as its existing JSON 401, not changed to redirect -
  an htmx partial fetch following a redirect would land the login page's
  full standalone document inside `#main-content`. Neither CSRF
  protection nor auth-endpoint rate limiting was added - both are
  pre-existing, app-wide gaps spanning every POST route already built,
  not specific to this page - see PLANNING.md Known Issues. Verified with
  8 new unit tests and a genuine end-to-end pass against the actual
  compiled `sparky-server` binary: the unauthenticated form, a failed
  submission against a real (dial-failing, no AD server in this
  environment) LDAP provider, a real break-glass session, the
  already-authenticated redirect, the sidebar's real logout markup,
  `POST /logout` clearing the cookie and setting `HX-Redirect`, and a
  post-logout request actually getting 401 again.
- Dashboard UI Phase 3: the Transfers sidebar section as a fourth read-only
  page, following Phase 1's exact pattern. `db.ModelTransferRepository`
  gains `List` (every transfer across every node, most recently requested
  first); `internal/transfers.Service` gains `ListTransfers`, unguarded by
  RBAC like every other `List*` method. New `internal/httpapi/transfers.go`
  resolves each transfer's `dest_node_id` to a node name the same way
  `handleModelProfiles` resolves `target_node_id`, and formats
  `bytes_transferred`/`bytes_total` as plain `"N.N MB / N.N MB"` text - no
  smart unit-scaling, matching `nodes.html`'s own minimal `{{.GPUMemoryGB}}
  GB` formatting. New CSS status classes for
  `queued`/`transferring`/`completed`/`cancelled`. `internal/transfers.Service`
  is now constructed in `cmd/sparky-server/main.go` for the first time -
  Model transfers Phase 4 built it but nothing had an HTTP-facing caller
  for it until this page. `HandleTransferProgress` is still not wired as
  `agentconn`'s `onMessage` callback - `ListTransfers` is a pure read path
  that doesn't need it; that consolidation stays a separate, explicitly
  deferred unit of work. Verified with new unit tests (dest-node-name
  resolution, empty state, list-failure handling, unauthenticated gating),
  a new `ModelTransferRepository.List` integration test against a real
  Postgres instance, and a genuine end-to-end pass against the actual
  compiled `sparky-server` binary with a real node/transfer row inserted
  directly via SQL (no write path exists yet to create one through the
  app itself).
- Dashboard UI Phase 4: the Audit log sidebar section as a fifth read-only
  page - the first whose sidebar tier floor is Admin, not Read-only, so
  the first needing a real RBAC check rather than just a session check.
  `rbac.CanViewAuditLog` (Admin/SuperAdmin only, no override path).
  `db.AuditRepository` gains `List` (most recently created first) and
  `db.UserRepository` gains `List` (ordered by display name) - the latter
  resolves both the viewer's own tier for the RBAC check and each audit
  record's `actor_id` to a display name. `audit.Recorder`'s internal
  `writer` dependency is renamed `store` and widened to cover both `Write`
  and the new `List(ctx, actor rbac.Actor)`, which checks
  `CanViewAuditLog` and returns `rbac.ErrNotPermitted` internally - the
  RBAC decision lives in the Service-layer method itself, not only at the
  HTTP layer, matching `transfers.Service.InitiateTransfer`'s own
  internal-check precedent. New `internal/httpapi/audit.go` resolves the
  viewer's tier via a new `actorFromIdentity` helper (the session cookie
  deliberately carries no tier) and maps `rbac.ErrNotPermitted` to a 403.
  The sidebar's `Audit log` link is shown to every authenticated viewer
  regardless of tier, same as every other nav link - a non-Admin who
  clicks it gets a JSON 403, not a hidden link or a friendlier page; see
  PLANNING.md Known Issues. Verified with new unit tests across
  `internal/rbac`, `internal/audit`, and `internal/httpapi` (permit/deny,
  actor-name resolution, empty state, list failure, forbidden,
  unauthenticated), new `AuditRepository.List`/`UserRepository.List`
  integration tests against a real Postgres instance, and a genuine
  end-to-end pass against the actual compiled `sparky-server` binary with
  a real Admin user, a real Developer (non-Admin) user, and a real audit
  record inserted directly via SQL.
- Dashboard UI Phase 5: the Users & permissions sidebar section as a sixth
  read-only page, same Admin sidebar tier floor as Audit log.
  `rbac.CanViewUsers` (Admin/SuperAdmin only, no override path, same shape
  as `CanViewAuditLog`). Unlike Audit log, this page exposes the full
  roster itself rather than resolving an already-permitted record's
  `actor_id`, so the RBAC check lives in `rbac.Service.ListUsers` instead
  of a new package - `rbac.Service` already wraps `UserRepository` via its
  `userStore` interface (widened with `List`) for `ElevateTier`, so this
  keeps every RBAC-gated `Users` action in one place. `rbac.Service` is
  constructed in `cmd/sparky-server/main.go` for the first time this
  phase, ahead of `ElevateTier` having any HTTP caller. New
  `internal/httpapi/users.go` reuses the existing `actorFromIdentity`
  helper and maps `rbac.ErrNotPermitted` to a 403; each row's
  `elevated_by` resolves to a display name via the same map-of-names
  pattern already used for Audit log's actor names. The sidebar's `Users &
  permissions` link is shown to every authenticated viewer regardless of
  tier, same known gap as the `Audit log` link - see PLANNING.md Known
  Issues. Verified with new unit tests across `internal/rbac` and
  `internal/httpapi` (permit/deny, elevated-by-name resolution, empty
  state, list failure, forbidden, unauthenticated, HX-Request partial),
  and a genuine end-to-end pass against the actual compiled
  `sparky-server` binary with a real Admin user, a real Developer
  (non-Admin) user with `elevated_by`/`elevated_at` set, and the
  break-glass SuperAdmin session, against a real Postgres instance.
- Dashboard UI Phase 6: the Settings sidebar section as a seventh
  read-only page, same Admin sidebar tier floor as Audit log and Users &
  permissions. Discovered along the way that the two singleton config
  tables SCHEMA.md already documented - `metrics_export_config` and
  `audit_settings` - had never actually been migrated; migrations
  000012/000013 create them, each seeded with exactly one default row at
  creation time (same `id boolean PRIMARY KEY DEFAULT true` plus
  `CHECK (id)` singleton pattern as `break_glass_credential`, but with an
  `INSERT` in the same migration rather than left absent - neither table
  has a real "not configured yet" state distinct from "configured to do
  nothing"). `audit_settings.retention_months` had no default decided
  anywhere before this phase; confirmed with the user as 12 months, a
  middle value between the Metrics table's own 6-month retention window
  and this column's 24-month ceiling, now enforced with a CHECK
  constraint. New `internal/db` repositories
  (`MetricsExportConfigRepository`, `AuditSettingsRepository`), each with
  a read-only `Get`. `rbac.CanViewSettings` (Admin/SuperAdmin only, no
  override path, same shape as `CanViewAuditLog`/`CanViewUsers`, but a
  distinct function - three capabilities that happen to share a tier
  floor today). New `internal/settings` package wraps both repositories
  behind one RBAC-gated `Service.Get(ctx, actor)` - neither
  `internal/metrics.Service` (scoped to telemetry ingestion only) nor
  `internal/audit.Recorder` (scoped to `audit_log`, not the separate
  `audit_settings` table) was the right home for this read. New
  `internal/httpapi/settings.go` reuses `actorFromIdentity` and resolves
  each row's `updated_by` via a single `FindByID` lookup, simpler than the
  Audit log/Users pages' list-and-map pattern since at most two IDs ever
  need resolving here. SCHEMA.md updated in the same change: both tables'
  `updated_by` notes corrected to nullable (the break-glass SuperAdmin
  case) and their seeded-default behavior documented. The sidebar's
  `Settings` link is shown to every authenticated viewer regardless of
  tier, same known gap as `Audit log`/`Users & permissions` - see
  PLANNING.md Known Issues. Verified with new unit tests across
  `internal/rbac`, `internal/settings`, and `internal/httpapi`
  (permit/deny, updated-by-name resolution, empty-state placeholders,
  forbidden, unauthenticated, HX-Request partial), new
  `MetricsExportConfigRepository`/`AuditSettingsRepository` integration
  tests confirming the migrations' seeded rows against a real Postgres
  instance (including a full down/up migration round-trip), and a genuine
  end-to-end pass against the actual compiled `sparky-server` binary with
  a real Admin user, a real Developer (non-Admin) user, the break-glass
  SuperAdmin, and both config rows updated directly via SQL to
  non-default values.
- Dashboard UI Phase 7: the Metrics sidebar section as the eighth and
  final sidebar page - every section now has a working read-only view.
  Unlike every page since Phase 4, this one's floor is Read-only, same as
  Dashboard/Nodes/Model profiles/Transfers - no RBAC check. `internal/db`'s
  `MetricsRepository` (previously write-only) gains `LatestByNode` (one
  most-recent row per node, via `DISTINCT ON`) and `Recent` (the 200 most
  recent rows across every node combined, most-recently-recorded first -
  a recent-window chart data source, not full historical retention, which
  stays the separate v0.4.0 Historical metrics milestone).
  `internal/metrics.Service` gains `ListLatestByNode`/`ListRecent`,
  unguarded by RBAC like `nodes.Service.ListNodes`, and is constructed in
  `cmd/sparky-server/main.go` for the first time - it existed as a type
  before this phase but nothing had ever instantiated it in production.
  Chart.js 4.4.4 (MIT license) vendored at
  `web/static/js/chart.umd.min.js` per ARCHITECTURE.md's no-CDN
  static-asset policy, loaded unconditionally in `base.html`'s `<head>`
  alongside a new small `web/static/js/metrics.js`
  (`initMetricsChart`) - loading both unconditionally, rather than only
  from inside the Metrics page's own content block, sidesteps depending
  on an unverifiable (no browser in this environment) assumption about
  htmx's execution order for dynamically swapped external `<script src>`
  tags. `internal/httpapi/metrics.go` builds the chart's series data as
  JSON server-side and embeds it via `template.JS` inside an inline
  `<script>` in `metrics.html`'s content block, relying on
  `encoding/json`'s default HTML-safe escaping for safe embedding.
  Verified with new unit tests across `internal/metrics` and
  `internal/httpapi` (node-name resolution in both the table and the
  embedded chart JSON, empty state, both list-failure paths,
  unauthenticated, HX-Request partial), new
  `MetricsRepository.LatestByNode`/`Recent` integration tests against a
  real Postgres instance, and a genuine end-to-end pass against the
  actual compiled `sparky-server` binary with a real Developer
  (non-Admin) user, two real nodes, and nine real metrics rows across a
  20-minute window inserted directly via SQL. The chart's actual visual
  rendering in a real browser remains unverified - see PLANNING.md Known
  Issues.
- Dashboard UI Phase 8: the Users & permissions tier-change form, the
  Dashboard UI's first write/action form. No changes needed in
  `internal/rbac` - `rbac.CanElevate` and `rbac.Service.ElevateTier` were
  both already fully built and tested before this milestone started; this
  phase only gave `ElevateTier` its first HTTP caller. New
  `internal/httpapi`: `userElevator` interface, satisfied by the same
  `*rbac.Service` value as `userRoster` (now passed twice into
  `httpapi.New`); `reachableTiers`, which derives the tier-change
  dropdown's offered options by calling `rbac.CanElevate` per candidate
  rather than a hand-written approximation, so the UI can never offer an
  option the server-side check would then refuse; `handleElevateUser`
  (`POST /users/{id}/tier`), validating the posted tier against the four
  known values before calling `ElevateTier`, and responding with
  `HX-Redirect: /users` on success - the same pattern `handleLogout`
  already established. `users.html` gained a per-row tier `<select>` +
  submit button, shown only when a row has at least one reachable tier
  (an Admin viewing another Admin's row, or their own, correctly gets no
  form). This is also the first new state-changing endpoint added since
  the app-wide CSRF gap was documented - deliberately left unprotected
  consistent with every other write route, rather than retrofitted for
  one endpoint in isolation; see PLANNING.md Known Issues, now corrected
  to accurately list which write routes actually exist. Verified with new
  unit tests (`reachableTiers`'s tier-matrix coverage mirroring
  `rbac.CanElevate`'s own exhaustive test, `handleElevateUser`'s
  success/forbidden/not-found/invalid-tier/missing-tier/generic-failure/
  unauthenticated paths) and a genuine end-to-end pass against the actual
  compiled `sparky-server` binary against a real Postgres instance - a
  real Admin elevating a real Developer to PowerDev (confirmed in the
  database and via a real `elevated_user` audit row), that Admin then
  correctly refused a skip-a-step promotion to Admin, a Developer session
  refused any elevation at all, an unknown target user ID getting 404, an
  invalid tier value getting 400, and finally the break-glass SuperAdmin
  session successfully performing the exact skip-a-step promotion the
  regular Admin had just been refused.
- Dashboard UI Phase 9: the node registration form, the Dashboard UI's
  second write/action form. No changes needed in `internal/nodes` -
  `nodes.Service.RegisterNode` and `RegisterNodeParams.validate()` were
  both already fully built and tested before this milestone started, same
  shape as Phase 8's `ElevateTier` discovery; this phase only gave
  `RegisterNode` its first HTTP caller. New `internal/httpapi`:
  `nodeRegistrar` interface, referencing `nodes.RegisterNodeParams`
  directly (the one interface in this package that can't avoid importing
  a domain package's exported type, since that struct is
  `RegisterNode`'s real parameter type); `handleRegisterNodeForm` (`GET
  /nodes/register`) and `handleRegisterNode` (`POST /nodes/register`).
  Unlike Phase 8's tier-change form, a successful submission here cannot
  use the blunt `HX-Redirect`-to-the-list pattern - `RegisterNode`'s
  plaintext bearer token is returned exactly once and would be lost on an
  immediate redirect - so success instead renders a dedicated
  confirmation page (`node_registered.html`) showing the token with an
  explicit one-time warning, and the whole flow uses a plain `<form
  method="post">` full-page navigation rather than an `hx-post` partial
  swap. A validation failure (`nodes.ErrInvalidNode`) re-renders the form
  with the specific reason and every previously-typed field preserved.
  The Nodes list page gained a `CanRegister`-gated "Register node" link,
  resolved the same non-security-boundary way as the Users page's
  per-row `ReachableTiers`. This is the second new state-changing
  endpoint added since the app-wide CSRF gap was documented - joins it
  the same way Phase 8's did, not retrofitted in isolation; PLANNING.md
  Known Issues extended accordingly. Verified with new unit tests
  (`CanRegister` shown/hidden by tier, the form's own 403/401 gating,
  successful registration with correct `RegisterNodeParams` construction
  including the spark-vs-docker-gpu `ContainerRuntime` nil/non-nil cases,
  forbidden, invalid-node re-display with preserved field values,
  non-numeric memory input rejected before the Service call,
  unauthenticated) and a genuine end-to-end pass against the actual
  compiled `sparky-server` binary against a real Postgres instance - a
  real Admin registering a real spark node (confirmed in the database:
  only `bearer_token_hash` persisted, never the plaintext; `registered_by`
  set to the Admin; a real `registered_node` audit row) with the real
  plaintext token rendered on the confirmation page, a Developer session
  correctly refused both the form and the submission, a missing-hostname
  submission correctly re-shown with its specific validation message, a
  docker-gpu submission missing `container_runtime` correctly refused
  with the matching message, and an unauthenticated request getting 401.
- Dashboard UI Phase 10: the model profile create/edit form, the
  Dashboard UI's third write/action form. `internal/profiles.Service`
  gains `GetProfile` (wrapping `ProfileRepository.FindByID`, already
  exported at the repository layer but not previously exposed through
  the Service), unguarded by RBAC like `ListProfiles`, backing the edit
  form's own prefill read; `CreateProfile`/`UpdateProfile` themselves
  needed no changes, same "already fully built and tested" shape as
  Phase 8/9's discoveries. New `internal/httpapi`: `profileEditor`
  interface, referencing `profiles.CreateParams`/`UpdateParams` directly
  (the second interface in this package, after `nodeRegistrar`, that
  can't avoid importing a domain package's exported type);
  `handleNewProfileForm`/`handleCreateProfile` and
  `handleEditProfileForm`/`handleUpdateProfile` share one template
  (`profile_form.html`, an `IsEdit` flag picking title/button/POST
  target) and one field-parsing helper. Unlike node registration, a
  successful submission has no one-time secret, so it uses a standard
  Post/Redirect/Get (`http.Redirect` to `/profiles`) rather than a
  dedicated confirmation page. A validation failure
  (`profiles.ErrInvalidProfile`, already carrying the specific
  engine-adapter-level reason) re-renders the form with that message and
  every previously-typed value preserved, including the raw
  `engine_params` JSON text. A blank `engine_params` submission defaults
  to `"{}"` before validation, since every `internal/engines` adapter
  treats an empty params object as valid. The engine-type dropdown
  includes `aphrodite` even though it has no registered adapter until
  v0.3.0 - selecting it fails through the same validation path as any
  other invalid submission rather than the UI maintaining a separate
  notion of availability. The Model profiles list page gained a
  `CanManage`-gated "New profile" link and per-row "Edit" links, resolved
  the same non-security-boundary way as the Nodes/Users pages' own gated
  affordances. This is the third new state-changing endpoint pair added
  since the app-wide CSRF gap was documented - joins it the same way
  Phases 8 and 9 did; PLANNING.md Known Issues extended accordingly.
  Verified with new unit tests (`GetProfile` found/not-found/
  store-failure, `CanManage` shown/hidden by tier, both forms' own
  403/401/404 gating, the edit form's prefill including a real JSON
  `engine_params` round-trip, successful create/update with correct
  params construction, forbidden, invalid-profile re-display with
  preserved field values, non-numeric port rejected before the Service
  call) and a genuine end-to-end pass against the actual compiled
  `sparky-server` binary against a real Postgres instance - a real
  PowerDev creating a real vLLM profile with real `engine_params`
  (confirmed in the database: `requires_full_gpu_residency = true`, the
  exact submitted params, a real `created_profile` audit row), the edit
  form correctly prefilling every field including the JSON textarea, a
  real edit changing the port and persisting `updated_by`, a Developer
  session correctly refused both the new-profile form and its
  submission, an adapter-rejected `engine_params` value correctly
  re-shown with vLLM's own specific validation message, an unknown
  profile ID on the edit form getting 404, and an unauthenticated
  request getting 401.
- Dashboard UI Phase 11, completing the milestone item: the OnMessage
  dispatcher consolidation, the instance load/unload controls (the fourth
  and last Dashboard UI write/action form this milestone scoped), and SSE
  wiring for live telemetry/transfer progress/instance results, per
  ARCHITECTURE.md's Server-Sent Events commitment. `cmd/sparky-server/main.go`
  no longer passes `nil` for `agentconn.NewHandler`'s `onMessage` -
  `internal/transfers.Service.HandleTransferProgress`,
  `internal/lifecycle.Service.HandleInstanceResult`, and
  `internal/metrics.Service.HandleTelemetry` were all already fully built
  and tested with no caller; a new dispatch closure switches on the
  envelope's own `Type` to route to the right one. Without this, a
  Load/Unload click left a `running_instances` row stuck in
  `starting`/`stopping` forever, since nothing processed the agent's
  response - fixed and verified against real binaries (see below), not
  just asserted.

  New `internal/events` package: an in-process, non-persisted
  publish/subscribe broker (`Broker.Publish`/`Subscribe`) - SSE per
  ARCHITECTURE.md is explicitly "internal use only" live signaling, not a
  durable log like the audit log. `Publish` drops rather than blocks for a
  subscriber whose buffer is full, so one slow or abandoned browser tab
  can never back-pressure the agent's own WebSocket read loop - the same
  "don't block the real work over a side channel" reasoning
  `agentconn.Registry.Send`'s own doc comment already documents for its
  mutex scope. The consolidated onMessage dispatch closure publishes an
  `events.Event{Type: ...}` after handling each of the three message
  types. New `internal/httpapi/events.go`: `GET /events`, session-gated
  like every other Dashboard UI page (no RBAC beyond that - the events
  carry nothing more than a type). New `web/static/js/sse.js`: a small
  vanilla-JS `EventSource` client (CLAUDE.md Frontend Conventions'
  "minimal vanilla JS - no framework" rule - no htmx SSE extension added,
  since that would be a new JS library beyond Chart.js's already-discussed
  carve-out) that triggers a debounced htmx refetch of whatever page is
  currently visible on a relevant event, rather than patching individual
  DOM nodes - confirmed with the user as this phase's intended scope, see
  PLANNING.md's Decisions Log.

  New `internal/httpapi/instances.go`: `instanceLauncher` interface over
  `lifecycle.Service.LoadInstance`/`UnloadInstance` - both were already
  fully built and tested before this phase, same "already built, just
  needed an HTTP caller" shape as Phases 8/9/10's own discoveries.
  `handleLoadInstance` (`POST /profiles/{id}/load`) and
  `handleUnloadInstance` (`POST /instances/{id}/unload`) - the RBAC
  decision (`rbac.CanLaunchInstances`) is not re-checked in the handler,
  it lives entirely inside the Service methods themselves, matching every
  other write path in this codebase; `rbac.ErrNotPermitted` -> 403,
  `db.ErrProfileNotFound`/`db.ErrRunningInstanceNotFound` -> 404,
  `lifecycle.ErrAlreadyRunning`/`ErrTargetNodeOffline`/`ErrInstanceNotRunning`
  -> 409. Both use the same `hx-post`/`hx-swap="none"`/`HX-Redirect`
  pattern `handleElevateUser` established - a one-click action with no
  fields to preserve on failure. The controls live on the **Model
  profiles** page, not a new sidebar section - matching CLAUDE.md Frontend
  Conventions' existing tier note for that section ("PowerDev create /
  Developer launch") directly. `internal/httpapi/model_profiles.go` now
  also lists running instances (`instances.ListInstances`, already
  unguarded) and folds them into a `profileID -> active instance` map,
  keeping only the three non-terminal statuses
  (`starting`/`running`/`stopping`) - a `stopped`/`failed` instance leaves
  its profile eligible to load again rather than showing a stale status.

  This is the fourth write route pair added since the app-wide CSRF gap
  was documented (PLANNING.md Known Issues) - joins it the same way
  Phases 8, 9, and 10 did, not retrofitted here; that Known Issues row's
  route list and its now-stale "Instance load/unload remains a
  Service-layer method only" note are both updated.

  Verified with new unit tests across `internal/events` (publish/
  subscribe/cancel, buffered-drop behavior) and `internal/httpapi`
  (`handleLoadInstance`/`handleUnloadInstance`'s RBAC/not-found/conflict/
  unauthenticated paths, `handleEvents` against a real `httptest.Server`
  and a real `http.Client` - a streaming handler and a concurrently-read
  response body over a plain `httptest.NewRecorder` would race on its
  unsynchronized `bytes.Buffer`, which a real connection doesn't have -
  confirming a real SSE-framed event is delivered and that a client
  disconnect actually releases the handler goroutine/subscription, not
  just that the route returns 200, and the Model profiles page's new
  status/Load/Unload rendering), and `go test -race` clean across every
  touched package. Also verified end to end against the real compiled
  `sparky-server`/`sparky-agent` binaries, a real Postgres instance, and a
  real local Podman daemon: registered a real node, connected a real
  agent, created a real profile, Loaded it through the real form, and
  confirmed the `running_instances` row actually left `starting` (a real
  agent error - no `.gguf` file present, an expected outcome in this
  sandbox with no real model on disk - transitioned it to `failed`,
  proving OnMessage consolidation processes the agent's response rather
  than leaving the row stuck) while a real `curl -N /events` connection
  concurrently received the matching `event: instance_result` SSE frame;
  a subsequent Unload attempt against that non-running instance correctly
  got a real 409 `NOT_RUNNING`, and the Model profiles page correctly
  re-offered Load once the instance reached its terminal `failed` state.
- A browser-usable break-glass (SuperAdmin) login page (`GET
  /login/break-glass`, `web/templates/pages/breakglass_login.html`, a
  single password field - no username, since the SuperAdmin is not an AD
  identity), gated by a new `breakGlassIPWhitelist` middleware
  (`internal/httpapi/breakglass_ip_whitelist.go`). `POST /login/break-glass`
  now serves both the existing JSON API contract and the new form's own
  submission, branching on `Content-Type` via the same `isFormRequest`/
  `handleBreakGlassLoginFormSubmit` pattern the regular login page already
  established. Both verbs sit behind the new middleware equally - the JSON
  API path is gated the same as the browser form, since both check the
  identical sensitive credential; `internal/config` gains an optional
  `BREAKGLASS_ALLOWED_IPS` (comma-separated IPs/CIDR ranges, parsed once at
  `httpapi.New()` construction time, empty means allow from anywhere, same
  off-by-default shape as `AUDIT_FORWARD_ENABLED`). Client IP is
  `r.RemoteAddr`, not `X-Forwarded-For` - see PLANNING.md's Decisions Log
  for both of these confirmed design choices. A rejection gets the existing
  JSON error envelope (403 `IP_NOT_ALLOWED`) regardless of caller type,
  plus a plain log line - no DB audit write, since login events remain
  outside `internal/audit`'s scope, unchanged from every prior login phase.
  No CSRF or rate limiting added - both are pre-existing, app-wide gaps
  affecting every form in this codebase equally, not specific to this page.
  Verified with new unit tests across `internal/config` and
  `internal/httpapi` (whitelist parsing/matching for a single IP, a CIDR
  range, IPv6, a malformed-`RemoteAddr` fallback, and empty-allows-all; the
  page's render/redirect/re-render paths; and that a wrong-password attempt
  from a non-whitelisted IP gets 403 `IP_NOT_ALLOWED` before the credential
  check ever runs, not 401).
- Bare-metal packaging for `sparky-agent` (v0.1.0's "Bare-metal install
  script" item) - agent-only, built via `nfpm` into a `.deb`, an `.rpm`, and
  a tarball with `install_agent.sh`, covering both `amd64` and `arm64`
  (`scripts/build_packages.sh`). Binary installs to
  `/opt/sparky/bin/sparky-agent` for all three methods, with a
  `/usr/local/bin/sparky-agent` convenience symlink since `/opt/sparky/bin`
  isn't on any distro's default `$PATH`. New `deploy/systemd/sparky-agent.service`
  and `deploy/secrets.env.template` - both long referenced by `docs/AGENT.md`
  but never actually committed until now. `scripts/packaging/lib/agent-common.sh`
  is the single implementation of the idempotent `serviceloop` account
  creation and `video`/`render` GPU-group detection, shared by all three
  install methods. Fresh installs are enabled but never auto-started (an
  unconfigured `secrets.env` would crash-loop); an already-running agent is
  safely restarted on upgrade. `apt remove`/`dnf remove` stop and disable
  the service and remove the binary but leave `serviceloop`/`secrets.env`
  in place; `apt purge` removes both. RPM has no native purge concept at
  all (confirmed, not assumed) - `scripts/packaging/purge_rpm.sh` is copied
  to `/usr/local/sbin/sparky-agent-purge.sh` just before removal so a real
  cleanup command survives on the box, and `docs/AGENT.md` documents
  running it by hand. No CI wiring and no signed package repository -
  both explicitly deferred. `ARCHITECTURE.md`'s Deployment Model and
  `README.md`'s Quick Start, which both implied a single unified installer
  for both binaries, are corrected in the same change - the central app has
  no packaged bare-metal installer at all. Verified via `nfpm`-built
  packages installed/upgraded/removed/purged inside disposable Debian and
  Rocky Linux podman containers running real systemd (`--systemd=always
  /sbin/init`) - install, start against a syntactically valid but
  unreachable `secrets.env` (confirmed the agent retries with backoff
  rather than crash-looping), upgrade a running install (confirmed restart
  and an untouched `secrets.env`), `remove`, and `purge`/`purge_rpm.sh`
  (confirmed full cleanup - this caught a real bug during development,
  where `purge_rpm.sh` was initially ordinary package content and got
  deleted by a plain `dnf remove` before it could ever run). Real GPU
  hardware, real Spark ARM64 execution, and true bare-metal PID 1 behavior
  remain unverified - a container's systemd is a reasonable proxy, not
  identical to real hardware.
- Agent bare-metal runtime backend (`agent/runtime/baremetal`) - direct
  process exec for hosts where GPU passthrough isn't viable, per
  ARCHITECTURE.md Runtime Backends. Introduced a shared `agent/runtime`
  package (`Spec`, `Backend` interface with `Start`/`Stop`/`Shutdown`) so
  `agent/connection` no longer branches on which concrete runtime backend
  it holds; the existing `agent/runtime/containers` backend was refactored
  onto this interface with no behavior change. `cmd/sparky-agent` now
  actually branches on `SPARKY_RUNTIME_BACKEND` (`docker`/`podman` ->
  containers, `bare-metal` -> the new backend), failing fast on an
  unrecognized value - previously loaded but never validated or dispatched
  on. `agentproto.LoadInstance` gained an `EngineType` field so the agent
  can resolve a local executable per engine type via two new optional env
  vars, `SPARKY_LLAMACPP_BINARY_PATH`/`SPARKY_VLLM_BINARY_PATH` (only
  `vllm`/`llamacpp` have adapters today) - a load for an engine type with
  no configured path fails clearly via the existing `InstanceResult`
  `status=failed` path. `SPARKY_MODEL_STORAGE_PATH`'s documented
  bare-metal default (`/opt/sparky/serviceloop/models`) is now actually
  applied in `agent/config.Load` when unset - `serviceloop`'s home
  directory moved there from `/home/serviceloop` (packaging's `useradd`
  gained `--home-dir`, plus a new idempotent directory-creation step) after
  real-hardware validation prep found the original path unreachable under
  the systemd unit's `ProtectHome=true`, confirmed via a disposable
  podman-plus-real-systemd install. On agent shutdown (SIGTERM/SIGINT),
  every process the bare-metal backend is still tracking is sent SIGTERM,
  given a grace period, then SIGKILLed if still running - closing the gap
  docs/AGENT.md's Signal Handling section previously described only as a
  statement of intent; the containers backend's own `Shutdown` stays a
  no-op, since a Running instance's container is deliberately left running
  across an agent restart. `deploy/systemd/sparky-agent.service` gained
  `KillMode=mixed` after real-hardware validation found the unit's default
  `control-group` mode double-signals a tracked bare-metal child (once from
  systemd directly, once from the agent's own shutdown logic), which made a
  real llama.cpp server abort instead of exiting cleanly on a second
  SIGTERM arriving mid-shutdown - `mixed` leaves the agent's own per-child
  signaling as the only path during a normal stop, confirmed by
  reproducing and then re-verifying the exact same scenario against the
  rebuilt package on real hardware. Verified via `go test -race` across every
  touched package, including new tests exercising real process lifecycle
  (SIGTERM, SIGKILL escalation, concurrent multi-process shutdown) against
  harmless real binaries - no GPU or real engine binary needed for that.
  Validated against this project's own RTX 4090 laptop: a real `llamacpp`
  profile loaded as an actual child of `sparky-agent` running as
  `serviceloop`, `nvidia-smi` attributing real GPU memory directly to that
  process, a real inference request against it succeeding, and unload/
  shutdown both exiting the child cleanly. Confirms an engine adapter's
  existing launch arguments are correct as a raw bare-metal command line
  for llama.cpp; vLLM's half of that question was deliberately not
  attempted this pass and remains open, tracked in PLANNING.md.
- `sparky-agent setup` subcommand (`agent/provision`) - creates/verifies the
  `serviceloop` system account, its model storage home directory, and
  GPU-passthrough group membership, replacing the equivalent bash in
  `scripts/packaging/lib/agent-common.sh` with a fakeable, unit-tested
  implementation (mirroring `agent/telemetry`'s `commandRunner` seam).
  Requires root, exits with a clear error otherwise. All three install
  methods now call it automatically after placing the binary; also safe to
  run by hand for diagnostics or to repair an already-provisioned node.
- Agent: compiled-engine binary provisioning from GitHub Releases
  (`agent/enginetransfer`, `internal/engineprovision`) - self-service
  download/install of a maintainer-built engine release (`llamacpp` today)
  onto a bare-metal node, mirroring the Transfer Executor's download/
  progress-reporting pattern. Downloads the release tarball and its sibling
  `.sha256` checksum from the main Sparky repo's own GitHub Releases,
  verifies it (mandatory here, unlike the Hugging Face downloader's own
  precedent, since these bundles are maintainer-built and always come with a
  checksum), and installs into a versioned directory under the new
  `SPARKY_ENGINE_INSTALL_PATH` (default `/opt/sparky/serviceloop/engines` on
  bare-metal), atomically repointing a `latest` symlink at each successful
  install - multiple versions deliberately coexist on disk rather than being
  overwritten, so a later profile-level version-pinning feature can select
  between them. Extraction shells out to the system `tar` (no new Go
  dependency). New `internal/agentproto` message types
  (`TypeStartEngineTransfer`/`TypeEngineTransferProgress`); new
  `engine_transfers`/`node_engine_inventory` tables and repositories
  (migrations `000015`/`000016`); new RBAC-gated (`CanManageNodes` -
  Admin/SuperAdmin only, no PowerDev-override path) `internal/engineprovision.
  Service`, mirroring `internal/transfers`' shape. `agent/connection` gained
  a dispatch case and its own `engineTransferWG`, separate from the existing
  `transferWG`. No HTTP handler or dashboard form yet - logic and agent-side
  mechanics only, matching this project's own repeated "logic before HTTP
  wiring" precedent. See PLANNING.md's 2026-08-15 Decisions Log entries for
  the full design.
- Per-profile engine version pinning - a new, optional `model_profiles.
  engine_version` column (migration `000017`) lets a Model profile pin its
  launch to a specific installed engine binary version instead of whatever
  a node's `latest` symlink currently points to, so two otherwise-identical
  profiles can each pin a different version for direct output/timing/tuning
  comparison. Threaded through `internal/db`, `internal/profiles`,
  `internal/lifecycle`, and a new `agentproto.LoadInstance.EngineVersion`
  field; resolved agent-side by the new
  `agent/connection.resolveEngineBinaryPath`, which reuses the filename of
  the already-configured `SPARKY_<ENGINE>_BINARY_PATH` under the pinned
  version's own directory - no new per-version agent configuration needed,
  and zero behavior change for any profile that leaves it unset. The
  profile create/edit form gained a plain optional text field next to
  engine type; a pin is not validated against `node_engine_inventory` at
  save time - a bad pin fails clearly at launch time instead, matching
  `required_memory_gb`'s own precedent. See PLANNING.md's per-profile
  engine version pinning Decisions Log entry for the full design.
- The Metrics page now shows true per-GPU telemetry - GPU utilization and GPU
  memory are tracked one row per (node, GPU index) instead of a single
  aggregated reading per node, in a new `gpu_metrics` table (migration
  `000023_split_gpu_metrics`). CPU and system memory stay node-level. Four
  chart panels (GPU utilization, GPU memory, system memory, CPU utilization)
  replace the single GPU-utilization-only chart; each line now shows a
  hover tooltip with the precise value at that point. The memory panels plot
  used MB, not a percentage of total, since an absolute value is more
  directly useful for capacity planning. The per-node summary
  table gained `GPU #`, `Running model`, and `Port` columns. New
  `GET /metrics/chart-data` JSON endpoint backs the page's live updates. See
  PLANNING.md's Decisions Log for the full design, including the honest gap
  that this has never run against a real multi-GPU node.
- `scripts/dev-server.sh`: automates CLAUDE.md's disposable-Postgres-via-podman
  recipe end to end - starts a throwaway Postgres container, runs migrations,
  sets a throwaway SuperAdmin break-glass password, builds and starts
  `sparky-server`, and opens the break-glass sign-in page
  (`/login/break-glass`) in your browser with the password copied to your
  clipboard. Ctrl-C stops the server and tears down the Postgres container -
  nothing persists between runs, and `.env` / any real database are never
  touched. Waits for two "ready to accept connections" log lines rather than
  a single `pg_isready` check, since the official postgres image restarts
  once during first-run initdb and `pg_isready` alone can observe that
  transient restart window as ready; `migrate` is retried briefly against
  the same window as a belt-and-suspenders measure, since the exact log
  wording/count isn't guaranteed stable across postgres image versions.
- `scripts/bootstrap_dev_env.sh`: prepares a virgin Ubuntu/Debian x86_64
  workstation to work on Sparky - installs the Go toolchain (matching
  go.mod's minimum version, downloaded from go.dev with its published
  checksum verified), the golang-migrate CLI, nfpm, and rootless podman's
  real prerequisites (`uidmap`/`slirp4netns`/`fuse-overlayfs`/
  `dbus-user-session`, plus a `/etc/subuid`/`/etc/subgid` range if the
  user doesn't already have one). Idempotent - safe to re-run. Proves
  each piece actually works rather than just checking it's present: a
  real rootless container pull/run, a real arm64 cross-compile of
  `sparky-agent` (matching `scripts/build_packages.sh`'s own step), and a
  full pass through CLAUDE.md's disposable-Postgres-via-podman recipe
  (real migrations, then the entire `go test ./...` suite with
  `DATABASE_URL` set so the Postgres-gated integration tests run too).
  Written for setting up a second workstation to run `sparky-server`
  alongside a DGX Spark agent node that can't share a LAN with the
  primary dev machine.
- vLLM profiles' `engine_params` now recognize seven more launch
  parameters - `served_model_name`, `kv_cache_dtype`,
  `max_num_batched_tokens`, `max_num_seqs`, `enable_chunked_prefill`,
  `enable_auto_tool_choice`, and `tool_call_parser` - confirmed against a
  real production vLLM launch log on real DGX Spark hardware, the same
  way `max_model_len` was confirmed for the first time by this pass too.
  Setting `tool_call_parser` without `enable_auto_tool_choice: true` now
  fails at profile-save time rather than silently never reaching `vllm
  serve` - vLLM itself rejects that combination. See PLANNING.md's
  2026-08-19 Decisions Log entry for the full design, including which
  vLLM params still have no real-launch evidence either way.
- Engine binary provisioning now has an HTTP handler and UI form -
  `internal/engineprovision.Service` (build/tested since 2026-08-15) had no
  caller until now. New "Engine transfers" sidebar page: a Read-only list of
  every engine transfer (destination node, engine type, version, status,
  progress, error), and an Admin/SuperAdmin-only "Provision engine" form
  (`GET`/`POST /engine-transfers/new`) that dispatches a real
  `start_engine_transfer` to the target node via
  `engineprovision.Service.ProvisionEngine`, gated by the same
  `rbac.CanManageNodes` rule node registration uses. The form's engine type
  is fixed to `llamacpp`, not a free choice - `vllm`/`aphrodite` are not
  realistic through this path (SCHEMA.md Engine transfers). Live progress
  updates reuse the existing SSE `engine_transfer_progress` event, which was
  already being published but had no page listening for it.
- New "Engine inventory" page (`GET /engine-inventory`) - a Read-only list of
  `node_engine_inventory`, which engine binary versions are actually
  installed on each node right now, distinct from Engine transfers'
  provisioning history. `internal/db.NodeEngineInventoryRepository` gained a
  cross-node `List`; `engineprovision.Service` gained
  `ListNodeEngineInventory`, unguarded by RBAC like the page's Engine
  transfers/Model transfers counterparts.
- Metrics page charts gain a vertical crosshair line on hover, tracking the
  cursor across every series in a panel - paired with the existing
  synchronized tooltip, which showed values but drew no line of its own.
- Producer-side tooling for compiled-engine release bundles -
  `scripts/build_engine_release.sh` compiles a pinned upstream llama.cpp tag
  and packages it into the exact `<engine>-<version>-<arch>.tar.xz` +
  `.sha256` shape `agent/enginetransfer` already expects to download;
  `scripts/publish_engine_release.sh` publishes an already-built bundle as a
  GitHub Release on this repo, re-verifying checksums locally first and
  refusing a partial (single-architecture) publish unless explicitly
  overridden. Engine-specific build knowledge lives in a small per-engine
  recipe file (`scripts/packaging/engine_recipes/llamacpp.sh` today), so
  adding koboldcpp later is a config addition, not a rewrite of either
  script. Both are manually-invoked maintainer tools for now - a scheduled
  CI pipeline that reuses them unchanged is designed but not yet built, see
  PLANNING.md's Decisions Log and Future Ideas. Closes the producer half of
  a gap `agent/enginetransfer` has had since it was built: nothing in this
  repo could actually create the release assets it downloads.
- A new manual-checklist item (ARCHITECTURE.md Testing Strategy) covering
  verification that a freshly built/published engine-release bundle actually
  boots and serves real inference on real target hardware - a clean build
  proves the artifact shape is right, not that the binary runs.
- `PLANNING.md` Future Ideas gains a feature note for local-only accounts,
  created by the SuperAdmin, participating in the existing RBAC tier system -
  a real, confirmed future need (this project's own primary deployment
  environment has no AD/LDAP infrastructure and isn't getting one just to run
  Sparky), recorded now with no design decisions made yet. Docs only, no code
  touched.
- Local-only accounts, closing out the feature note above: a SuperAdmin/Admin
  can create a username+password account (Users & permissions page's new
  "Create local account" form) that participates in the exact same RBAC tier
  system as an AD-backed account, and `LDAP_*` becomes optional as a group -
  either all five variables are set or none are, a partial set stays a hard
  config error. `sparky-server setup` now also bootstraps a default local
  `admin` account (tier Admin, display name `Admin`) idempotently, with a
  system-generated password printed once - this is what makes the SuperAdmin
  break-glass credential a true recovery-only mechanism day to day rather
  than the account anyone signs in with. The login page gains a method
  picker (`<select>`, one deliberate exception to its otherwise-zero-JS
  shape) driven by a `?method=` query param, posting to `/login` (AD) or the
  new `/login/local`; a lone available method (the common no-LDAP case)
  renders directly with no picker at all. Local users can update their own
  display name and change their own password (current + new + confirmation)
  via a new self-service `/account` page; an Admin can reset a local
  account's password directly from an inline per-row form on the Users &
  permissions page for a user who forgets theirs. A new `users_identity_
  mechanism_check` CHECK constraint (migration `000024`) enforces exactly
  one identity mechanism per `Users` row at the database level. Real
  self-service "forgot password" (a token/email flow) is explicitly out of
  scope - flagged as a Future Ideas item only, per PLANNING.md's Decisions
  Log.
- `scripts/repackage_koboldcpp_release.sh` - maintainer tooling that
  repackages koboldcpp's own official pre-built `koboldcpp-linux-x64`
  release binary into the same checksummed tarball shape
  `agent/enginetransfer`'s Executor already knows how to download, rather
  than building koboldcpp from source: koboldcpp's real build pipeline
  bootstraps its own conda/micromamba Python environment, builds several
  `.so` variants via a hand-written Makefile, then bundles a Python
  interpreter plus those `.so` files into one PyInstaller executable - a
  fundamentally different, much heavier process than llama.cpp's plain
  CMake build (`scripts/build_engine_release.sh`), and not something this
  repo re-implements. Integrity is verified against the SHA-256 digest
  GitHub's own Release API already records for the asset at upload time,
  not just a bare download over TLS. amd64 only - koboldcpp has no official
  Linux ARM64 build (their only ARM64 CI job is explicitly labeled
  unofficial, CPU-only, and cross-compiled). Verified for real: downloaded
  and repackaged the actual `v1.119` release, confirmed the resulting
  tarball's checksum, and confirmed the extracted binary runs standalone
  from a location with no trace of the original download. Publishing this
  bundle still goes through the existing, unchanged
  `scripts/publish_engine_release.sh` (its own `ALLOW_PARTIAL=1` escape
  hatch, built for exactly this kind of single-architecture gap, confirmed
  against the real bundle with a stubbed `gh`) - this and its own doc
  comment now describe both a compiled bundle and a repackaged one, not
  assuming every bundle came from `build_engine_release.sh`. No schema, no
  Go code, no `internal/engines` adapter - this is producer-side tooling
  only, deliberately scoped narrower than the still-deferred koboldcpp
  `engine_type`/adapter work (PLANNING.md Future Ideas).
- Model transfers page: a "New transfer" form (`GET`/`POST /transfers/new`)
  to actually initiate an internet-sourced model download from the
  Dashboard UI, closing the gap CLAUDE.md's own sidebar tier note flagged
  ("Read-only view / Admin+grant initiate" - only the read-only half
  existed until now). `internal/transfers.Service.InitiateTransfer` and its
  agent-dispatch/progress-handling path were already built and unit-tested;
  this is the missing HTTP form/route layer on top of them, mirroring the
  Engine transfers page's own provisioning-form shape exactly. Gated by
  `rbac.CanManageModelStore` (Admin/SuperAdmin always, PowerDev only with
  the `manage_model_store` permission override) - checked directly in the
  GET handler to decide whether to show the form at all, and again inside
  `InitiateTransfer` itself as the real enforcement boundary, same
  "never trust what the GET rendered" pattern as node registration and
  engine provisioning. New exported `transfers.Service.CanInitiateTransfer`
  lets `internal/httpapi` make that display-only decision without
  bypassing the repository layer for the permission-override lookup.
- Fixed a real silent-failure bug in `load_instance`: the agent reported a
  load successful the moment `runtime.Backend.Start` returned, which only
  means the process/container itself launched - not that the engine inside
  it ever came up. A model that failed to load (a bad path, a corrupted
  quantization, a first-request crash) still reported `running`, with
  nothing short of an operator noticing no answer on the port. Confirmed on
  real DGX Spark hardware before and after: a profile pointed at a
  nonexistent model now correctly reports `failed` with the engine's own
  real crash output attached, instead of silently claiming success.
  `agent/connection.Conn.waitForReady` (new) polls after `Start` succeeds -
  `runtime.Backend.IsRunning` for a fast-fail on an early exit (attaching a
  tail of the new `runtime.Backend.Logs` as `error_message`), then a cheap
  `GET /v1/models` followed by one real, minimal chat-completion probe
  (structurally checked - non-empty, non-error - not against any "known
  good" content, since a profile can name any model) before reporting
  success; a load that never becomes reachable within
  `SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS` (default 600s, generous since a
  large model can legitimately take minutes to load) reports failed rather
  than hanging or silently succeeding. `runtime.Backend` gains `Logs` in
  both backends - the containers backend via `ContainerLogs`/`stdcopy`
  demuxing; bare-metal via a new bounded in-memory ring buffer
  (`logbuffer.go`) capturing the same output already going to journald.
- Added a periodic per-instance liveness/load check, confirmed with the
  user directly: once a minute (`SPARKY_HEALTH_CHECK_INTERVAL_SECONDS`) the
  agent - not the server, preserving the "central app never dials into
  compute hardware" design - re-checks every instance its own load-time
  readiness check above has confirmed running, and reports back over the
  existing persistent connection (`instance_health`, a new protocol message
  type). Populates `running_instances.health_status`/
  `last_health_check_at`, real schema columns nothing wrote to before this.
  A cheap `GET /v1/models` reachability check decides healthy/unhealthy - no
  repeated real completion, unlike the one-time load check, since a
  synthetic generation every minute forever for every active instance is
  real GPU-cycle overhead nothing needs once an instance has already proven
  once that it can generate. A best-effort read of the engine's own
  Prometheus-format `/metrics` endpoint (new `health_detail jsonb` column,
  migration `000025`) is attached on a healthy check - vLLM/Aphrodite's own
  `num_requests_running`/`num_requests_waiting`, a flexible blob rather than
  fixed columns since different engine types expose different metrics, or
  none at all. Confirmed for real against the Spark fleet, including a real
  bug this same pass caught and fixed: real vLLM `/metrics` output carries
  a `{labels}` segment (`engine="0",model_name="..."`) on these two
  metrics, which the first version of the parser's exact-string match
  missed entirely - `health_detail` came back empty until the parser was
  fixed to strip labels before matching, confirmed with real, correctly
  populated values afterward. Both checks share one small per-`engine_type`
  table (`vllm`/`aphrodite`/`llamacpp`, all OpenAI-API-compatible so all
  three share one definition today) naming the API paths to probe - the
  `llamacpp` entry is correct in principle, not verified against real
  hardware, since no llama.cpp launch has ever been tested through Sparky
  end to end.
- Model profiles page shows a running instance's health status alongside
  its lifecycle status, once it reaches `running` - directly surfaces what
  the readiness/health-check work above now tracks, addressing the actual
  motivating complaint ("Sparky says it's running but nothing answers the
  port") with a visible signal rather than just a fixed detection path.
- Dashboard: a "Running instances" table replaces the old capped "Recent
  running instances" list. One row per non-terminal instance
  (running/starting/stopping) showing the model (from its profile), engine
  type, node, start time, a coarse uptime, status and health, plus two
  per-row rolling "load strips" - recent GPU utilization and GPU memory as
  small inline-SVG bar runs (~2 min of history) with a numeric readout, for
  an at-a-glance sense of how hard each model is pushing its node without
  opening the Metrics page. The strips update in place on each telemetry
  tick from a new `GET /dashboard/live-data` endpoint (Read-only, no
  audit), the same way the Metrics charts already do - no full-page refetch
  every 5s. Note: GPU load is attributed per node, so on a node running
  more than one instance every row would show that node's total (the fleet
  runs one instance per node today) - see PLANNING.md Known Issues.

### Changed
- Live SSE-driven page refreshes now morph the new HTML into `#main-content`
  instead of replacing its innerHTML wholesale. Adds a vendored copy of
  idiomorph 0.8.0 bundled with its htmx `morph` swap extension
  (`web/static/js/idiomorph-ext.min.js`, 0BSD, loaded in `base.html` after
  htmx and enabled by `hx-ext="morph"` on `<body>`); `web/static/js/sse.js`'s
  `scheduleRefresh` now uses `swap: "morph:innerHTML"`. A refetch triggered
  by a live event keeps scroll position, focus, text selection, and open
  `<details>` / `<select>` state rather than destroying and rebuilding the
  subtree - no visible flash on the ~5s telemetry-adjacent update cadence.
  Slice 2 of the "Level A + Tier 0" live-refresh work - see PLANNING.md's
  2026-09-08 Decisions Log entry. First vendored JS beyond htmx and Chart.js,
  approved with the user per CLAUDE.md Frontend Conventions.
- `scripts/packaging/lib/agent-common.sh`, `scripts/packaging/postinstall.sh`,
  and `scripts/install_agent.sh`: account/group/model-storage-directory
  provisioning moved into `sparky-agent setup` (see above) - the shell
  library now only handles `secrets.env` materialization.
- `internal/db`'s `UserRepository.UpdateTier` now takes a nullable
  `elevatedBy *string` instead of a required `string`, since a
  SuperAdmin-made change has no `Users` row to reference and
  `elevated_by` must be able to store `NULL`. Added `FindByID` for
  `internal/rbac`'s use. No other callers existed yet to migrate.
- `internal/httpapi.New` now also takes a `*BreakGlassLoginService`
  parameter. `UserIDFromContext` is replaced by `IdentityFromContext`,
  returning an `Identity{UserID, IsSuperAdmin}` instead of a bare string -
  no other callers existed yet to migrate.
- `internal/httpapi.New` takes a fourth parameter, the break-glass store
  the setup gate checks - no other callers existed yet to migrate.
- `internal/httpapi.New` takes a fifth parameter, an `http.Handler` for
  `internal/agentconn`'s WebSocket endpoint, mounted at `GET
  /agent/connect` via chi's `Method` (not `Get`) so a nil handler - as in
  this package's own login/logout tests, which never exercise that route -
  doesn't panic building the router at all.
- `CLAUDE.md` fully absorbs `.clauderules`' content and now `@import`s
  `ARCHITECTURE.md`, `SCHEMA.md`, and `docs/AGENT.md` directly, so project
  conventions and behavioral rules are guaranteed present in context every
  session rather than depending on a prose pointer to a second file being
  acted on - see PLANNING.md's 2026-08-11 Decisions Log entry for the full
  reasoning and the tradeoffs knowingly accepted (`CLAUDE.md` now exceeds
  Claude Code's own ~200-line size guidance; `PLANNING.md` stays
  unimported).
- `PLANNING.md`'s Current Status, Current Sprint / Active Work, Open
  Questions, and Dependencies and Blockers sections corrected for
  staleness - several described pre-implementation state, referenced the
  wrong milestone version, or duplicated an entry now tracked in Known
  Issues and Technical Debt.
- Nodes' `node_type` (`spark` / `docker-gpu`) and `container_runtime`
  (`docker` / `podman`, CHECK-constraint-paired) collapsed into a single
  `runtime_backend` enum (`docker` / `podman` / `bare-metal`) - migration
  `000014_nodes_collapse_runtime_backend`, backfilling existing rows
  (`docker-gpu`+`container_runtime` -> the matching value, `spark` ->
  `bare-metal`) and verified up/down/up against a real Postgres instance.
  The original design conflated a hardware label with a runtime-mechanism
  choice, backwards: a DGX Spark's GB10 GPU supports passthrough to a
  container without affecting a display connected to it (NVIDIA's
  supported use case for that hardware), so CDI GPU passthrough into a
  Docker/Podman container should work fine there, while a single-GPU
  workstation (e.g. this project's own RTX 4090 dev laptop) is the case
  that actually needs the bare-metal backend, since its GPU is already
  claimed by the host OS's own session and can't be passed through at
  all - see PLANNING.md's 2026-08-13 Decisions Log entry for the full
  correction. `internal/db.RuntimeBackend` replaces `NodeType`/
  `ContainerRuntime`; `Node.RuntimeBackend` is a single non-nullable field
  (was two, one nullable); `NodeRepository.Create` takes one parameter
  instead of two. `internal/nodes.RegisterNodeParams.RuntimeBackend`
  replaces its two fields, and `validate()`'s pairing logic (spark must
  have a nil `container_runtime`, docker-gpu must have a non-nil one)
  simplifies to a plain known-value check, since a mismatched pairing is
  no longer constructible at the Go type level - the integration test
  that existed specifically to prove the database's CHECK constraint
  rejected such a mismatch is removed, not updated, since there is
  nothing left to mismatch. The node registration form
  (`web/templates/pages/register_node.html`) now offers one "Runtime
  backend" dropdown (`docker` / `podman` / `bare-metal`) instead of two
  linked fields. `agent/config`'s `SPARKY_NODE_TYPE`/
  `SPARKY_CONTAINER_RUNTIME` collapse to one required
  `SPARKY_RUNTIME_BACKEND`, matching the schema - the agent doesn't
  branch on this value for backend selection yet either way, that
  remains real v0.2.0 work. SCHEMA.md, ARCHITECTURE.md, CLAUDE.md, and
  docs/AGENT.md updated to match; PLANNING.md's v0.2.0 milestone entry
  and Dependencies and Blockers section corrected to stop describing the
  bare-metal backend as Spark-specific. Already-completed Phase
  write-ups describing the old schema as it was actually built at the
  time are deliberately left unedited, matching this project's existing
  never-rewrite-history discipline.
- The Metrics page's chart no longer visibly redraws on every ~5s telemetry
  tick. `web/static/js/metrics.js`'s chart panels now update their data in
  place (`Chart.js`'s own `.update("none")`) via a new
  `sparkyMetricsLiveUpdate` fetch against `GET /metrics/chart-data`, instead
  of every other page's "SSE event triggers a full htmx page refetch"
  pattern (`web/static/js/sse.js`), which was tearing down and recreating
  the chart's canvas element on every tick. Every other page's live-update
  behavior (Dashboard, Nodes, Profiles, Transfers) is unchanged.
- Docs (`PLANNING.md`, `README.md`) corrected: DGX Spark's GPU passthrough
  validation is a Docker runtime-backend question, not "Docker/Podman" as
  previously stated - the fleet's Spark workstations ship with Docker and
  stay on it deliberately, matching NVIDIA's own Spark workflow
  assumptions, with no desire to switch to Podman there. CDI/Podman GPU
  passthrough validation is unaffected by Spark hardware access at all and
  now waits on a separate machine, a Dell Precision RTX 3080Ti, coming
  online. See `PLANNING.md`'s 2026-08-19 Decisions Log entry.
- Sidebar link and page title for the existing Transfers page relabeled
  "Model transfers" - now that the new Engine transfers page sits directly
  below it, "Transfers" alone was ambiguous about which kind. No route,
  behavior, or `ActiveSection` value changed - label text only.
- Sidebar restructured into a two-level tree: a "Models" group (Profiles,
  Transfers) and an "Engines" group (Inventory, Transfers), using native
  `<details>/<summary>` - no JS, both groups default open. The parent group
  now supplies the context the previous "Model transfers"/"Engine transfers"
  labels spelled out, so the sublinks read as short "Profiles"/"Transfers"/
  "Inventory"/"Transfers" - each page's own `<h1>`/title stays fully
  descriptive for anyone arriving via a direct link. URLs for the existing
  pages are unchanged; only the new Engine inventory page adds a route.
- `CLAUDE.md`/`PLANNING.md` corrected: a Windows build of `cmd/sparky-agent` is
  now a confirmed post-v1.0.0 goal (x64 first, ARM64 only if/when
  Windows-on-ARM hardware with a real discrete NVIDIA GPU exists), reversing
  the prior flat "Linux only, macOS/Windows not targeted" statement for the
  agent specifically. `cmd/sparky-server` remains out of scope - it was never
  in question. Docs-only change, no code touched; see `PLANNING.md`'s
  2026-08-19 Decisions Log entry for the full viability discussion and why
  post-1.0 is the right timing.
- Metrics page charts no longer grow without bound. `MetricsRepository.Recent`/
  `GPUMetricsRepository.Recent` changed from "the most recent N rows across
  the whole fleet" (`recentMetricsLimit`/`recentGPUMetricsLimit`, decoupled
  from real elapsed time) to "every row since a caller-supplied cutoff,"
  with `internal/metrics.Service` defaulting that cutoff to the last hour -
  the actual bound a chart should show, not an arbitrary row count. Nothing
  is deleted; the full history a node has ever reported remains queryable,
  this only changes what the chart's default view fetches. On top of that,
  `metrics.js` now fits each panel's points to its own canvas width with
  reasonable spacing (roughly one point per 6px, clamped to a 20-180 point
  range) - decimating evenly when there's more data than fits, and
  right-justifying (padding only the left with blank slots) when there's
  less, so a freshly-connected node's still-sparse line sits flush against
  the newest/right edge instead of stretched thin across the full panel.

### Deprecated

### Removed
- `.clauderules` - fully merged into `CLAUDE.md`. Its two real remaining
  references (`docs/AGENT.md`, a code comment in
  `internal/auth/ldap.go`) now point at `CLAUDE.md` instead.

### Added
- SSE connection-status indicator in the sidebar footer (Connecting / Live /
  Reconnecting / Disconnected), driven by the `EventSource`'s own connection
  state (`web/static/js/sse.js`), so a dropped live-updates connection is
  visible instead of the page silently going stale.
- Toast notifications (`web/static/js/toast.js`) for htmx actions that use
  `hx-swap="none"` and otherwise give no visible feedback: the Model profiles
  Load/Unload controls and the Users & permissions tier-change and
  password-reset forms opt in with a `data-toast` message, and any failed
  *mutating* (non-GET) htmx request raises a generic error toast. GET
  requests - sidebar navigation and `sse.js`'s own live refetch - are
  ignored, so a server blip during a refetch never spams toasts. Part of the
  "Level A + Tier 0" live-refresh work (PLANNING.md 2026-09-08 Decisions Log).
- Per-user color themes: 8 built-in presets (4 light - `slate-light` (the
  previous unnamed default look, unchanged), `linen-light`, `arctic-light`,
  `sand-light` - and 4 dark - `carbon-dark` (the new system-wide shipped
  default, neutral/unthemed), `matrix-dark`, `tron-dark`, `amethyst-dark`, the
  latter three deliberately iconic), selectable at `/account` alongside a
  Slack-style customization option: layer arbitrary `#RRGGBB` overrides for
  15 whitelisted UI-chrome CSS variables on top of a chosen base preset.
  Semantic status colors (online/offline/healthy/failed) are locked out of
  that customization entirely - there are exactly two fixed status-color
  palettes (`light`/`dark`), auto-selected from the active preset's family,
  with an explicit override toggle for a customizing user independent of
  their base preset. The system-wide default (used by any viewer with no
  personal preference) is Admin-configurable on the Settings page, either by
  picking a built-in preset or by uploading a small YAML file describing a
  fully custom default theme (same base-preset-plus-overrides shape, applied
  fleet-wide) - see SCHEMA.md Theme settings for the file format and
  `internal/rbac/theme.go` for the color/preset whitelist. New migrations
  `000026_create_theme_settings`/`000027_add_users_theme_columns`. New
  dependency: `gopkg.in/yaml.v3`, for parsing the uploaded theme file.
- Packaged bare-metal deployment for `sparky-server`, mirroring
  `sparky-agent`'s existing three-install-method story: `.deb`/`.rpm`
  packages and a tarball (`scripts/build_packages.sh`, `scripts/packaging/
  nfpm-server.yaml`, `scripts/install_server.sh`/`uninstall_server.sh`), a
  new systemd unit (`deploy/systemd/sparky-server.service`), and a dedicated
  unprivileged `sparky` service account. See ARCHITECTURE.md Deployment
  Model and CLAUDE.md Build and Run for the full install sequence -
  `createdb`/`migrate`/`sparky-server setup` remain separate manual steps
  after any install method completes.
- Optional local database provisioning for the `sparky-server` bare-metal
  installers above (`--db=podman`/`--db=native` for the tarball,
  `SPARKY_INSTALL_LOCAL_DB=podman`/`native` for `.deb`/`.rpm`): a persistent,
  systemd-managed Postgres container (new `deploy/systemd/sparky-local-postgres.service`)
  or the distro's own `postgresql-server` package, either way with a
  randomly-generated password, `DATABASE_URL` written into
  `/etc/sparky-server/secrets.env` automatically, and migrations applied
  immediately using a `migrate` binary and `migrations/` copy now bundled
  into the package itself (`scripts/packaging/lib/server-db-setup.sh`) - no
  separately-installed `migrate` CLI needed on the target host. Opt-in only;
  never touches `sparky-server setup` itself, and never torn down by
  `--purge` since it may hold real data.
- Schema groundwork for the Models redesign (Inventory + Profiles +
  peer-to-peer transfer, `PLANNING.md` Decisions Log) - PR 1 of 10.
  Migrations `000028`-`000031`: SSH-identity and default-transfer-interface
  columns on `nodes`; a new `node_network_interfaces` table; a new
  `model_format` enum (`safetensors`/`gguf`) added to both `model_profiles`
  and `node_model_inventory`, backfilled from each row's existing
  quantization; `node_model_inventory`'s primary key extended to include
  `format`; a `source_interface` column on `model_transfers`. Historical
  empty-quantization rows on `node_model_inventory` are relabeled to the
  literal sentinel `'UNKNOWN'` rather than a guessed value - real Hugging
  Face repos commonly carry no reliable precision label at all, so guessing
  one (e.g. defaulting to `FP16`) was rejected as worse than admitting it's
  unknown. No user-visible behavior change yet - this is the schema layer
  only; the UI/orchestration PRs land later in the same sequence.
- `agentproto` additions for the Models redesign (`PLANNING.md` Decisions
  Log) - PR 2 of 10. `Hello` gains optional `SSHPublicKey`/`SSHHostPublicKey`
  fields (omitted from the wire when unset, so an already-upgraded central
  app still accepts a not-yet-upgraded agent). New message types and payload
  structs for interface reporting (`TypeReportInterfaces`/
  `TypeRescanInterfaces`), peer-to-peer transfer authorization and initiation
  (`TypeAuthorizePeerPull`/`TypePeerAuthorizeResult`/`TypeStartPeerTransfer`/
  `TypeRevokePeerPull`), destination connectivity checking
  (`TypeCheckPeerConnectivity`/`TypeConnectivityCheckResult`), transfer
  cancellation (`TypeCancelTransfer`), and inventory deletion
  (`TypeDeleteModel`/`TypeDeleteModelResult`). Pure vocabulary - no dispatch
  wiring, no behavior change; the agent/server implementations land in later
  PRs in the same sequence.
- New Inventory page (`GET /inventory`) - PR 3 of 10 in the Models redesign
  (`PLANNING.md` Decisions Log). `node_model_inventory` (SCHEMA.md Node model
  inventory) has been write-only since it was created - `internal/transfers`
  upserts into it, but nothing has ever read it back. New `internal/inventory`
  package (`ListGrouped`/`ListGroupedSimple`/`ListByNode`/`Get`) is that
  missing read side, unguarded by RBAC same as the Nodes/Model transfers
  pages' own Read-only floor. The page has a Simple/Advanced toggle
  (`?view=simple`/`?view=advanced`, plain links, no client JS): Advanced
  groups by model + quantization + format with one row per node (status,
  size on disk, placed-at); Simple collapses to one row per model, listing
  every known quantization and the total size across every placement.
  Sidebar's Models group is now Inventory (listed first) and Profiles -
  Model transfers is un-navved, not deleted; `GET /transfers` still works,
  reachable via a "View transfer history" link on the Inventory page. No
  add/remove actions yet - those land in later PRs in the same sequence.
- Model deletion - PR 4 of 10 in the Models redesign. The Inventory page's
  Advanced view has a per-row Delete action (confirm dialog, shown only to
  actors holding `manage_model_store`, the capability SCHEMA.md already
  documented as covering "download and delete") backed by
  `inventory.Service.Delete`, which dispatches a new `delete_model` command
  to the node holding the copy. The agent resolves the path itself, refuses
  any `model_ref` that would escape `SPARKY_MODEL_STORAGE_PATH`, and removes
  the model directory (or, for a GGUF quantization, just the matching
  file(s) so sibling quantizations survive), then replies
  `delete_model_result`; the entry is marked `removed` (kept for history,
  hidden from the Inventory page) only on confirmed success. Refused with a
  clear error if a Model profile still targets that model on that node, or
  if the node is offline. Audited as `deleted_model_copy`.
- Node SSH identity, network-interface reporting, and a Node edit page -
  PR 5 of 10 in the Models redesign; groundwork for peer-to-peer model
  transfer (not built yet). `sparky-agent setup` now generates the node's
  ed25519 keypair (never overwriting an existing one); the agent reports its
  public key and its sshd host public key in the `hello` handshake, and its
  network interfaces with link speeds via `report_interfaces` after every
  connect (also on demand via `rescan_interfaces`). The central app stores
  the keys only if each is a bare `<type> <base64>` line
  (`agentproto.ValidSSHPublicKey`, shared by both binaries) - a stricter check
  than the wire needs, because the client key will later be written into a
  peer's `authorized_keys` - and never lets an absent or invalid value clear
  or fail anything. New Admin-only page `/nodes/{id}/edit` shows the SSH public
  keys and reported interfaces, has a Rescan action, and sets the node's
  default transfer interface (must be a currently-reported interface, or
  "Fastest"); the change is audited as `set_default_transfer_interface`.
  New env vars `SPARKY_SSH_KEY_PATH` / `SPARKY_SSH_HOST_KEY_PATH`; the
  `.deb`/`.rpm` now depend on `openssh-client`/`openssh-clients` (for
  `ssh-keygen`) and `openssh-server` (so every node has an sshd and host key
  and can be a transfer source), and the tarball installer checks for both. Central app must be
  deployed before upgraded agents (an old central app rejects the extended
  `hello`).
- Peer-to-peer model transfer core - PR 6 of 10 in the Models redesign; the
  scoped exception to "zero inbound network exposure", documented in full in
  `ARCHITECTURE.md` Security Considerations and security-reviewed before merge.
  The central app can now move a model between two nodes (`InitiateTransfer`
  with `source_type = peer_node`; the initiation UI is a later PR): both nodes
  must be connected, the source must have a present inventory entry, and both
  must have reported their SSH material. The source agent authorizes the
  destination's key for that one transfer through a grant file that sshd turns
  into a restricted authorized_keys line on demand (`restrict`, `from=`, forced
  command); the destination then pulls with `rsync` over `ssh`, pinning the
  source's host key. New `sparky-peer` account and an sshd `Match User`
  drop-in installed by `sparky-agent setup`; two new agent subcommands sshd
  invokes (`peer-authkeys`, `peer-serve`); new `SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS`.
  A grant is single-use, expires (default 2h), and is revoked when the transfer
  ends. Also: a destination-side "Check Destination" reachability check
  (service level only), source-interface resolution (per-transfer override,
  then node default, then fastest link), and a peer transfer's inventory entry
  reuses the source's exact format via new `model_transfers.format`
  (migration `000032`). Hardening found on the way: only a transfer's own
  destination node may report progress on it (previously any connected node
  could), and the security review's finding - model file names from
  third-party repos are refused if they could be parsed as rsync options.
  Packages now also depend on `rsync`; uninstall removes the drop-in.
- Inventory-driven transfer initiation - PR 7 of 10 in the Models redesign.
  The model transfer form moves to `/inventory/transfer/new` (the old
  `/transfers/new` is gone) and now starts either an internet download or a
  peer-to-peer copy from another node. Peer mode picks a source node, then one
  of the models that node actually has (or arrives preselected from the
  Inventory page's new per-row "Replicate to..." link), then which of the
  source's network interfaces to pull from (node default, else fastest). A
  "Check Destination" button tests, from the destination, whether it can reach
  the source's sshd, and the Start button stays disabled until it passes;
  changing the source, destination, model or interface invalidates the check.
  This gate is a convenience, not a guarantee - a passed check proves only that
  a TCP path was open at that moment. Admins also get a Rescan button to refresh
  the source's reported interfaces. Internet mode shows an estimated download
  size before you start (`internal/modelsource`, from the Hugging Face Hub API's
  per-file sizes, LFS sizes preferred, counting only the matching `.gguf` when a
  quantization is given); any failure quietly shows "size unknown". The
  Inventory page gains a "Download or copy a model" link. New htmx fragment
  templates under `web/templates/partials/`.
- A **Retry** button on the Model transfers page for a failed transfer. It
  starts a new transfer with the same parameters (internet or peer, including
  the quantization, format and any explicit source interface) and leaves the
  failed row untouched as history; the new transfer's audit record carries
  `retry_of`. A retry is re-validated against the current state like any new
  request, so retrying a peer copy whose source has since gone offline or lost
  the model is refused with the reason. Only failed transfers can be retried
  (not running, completed, or deliberately cancelled ones), and the button is
  shown only to viewers who can start transfers.

- Transfer cancellation - PR 8 of 10 in the Models redesign. A **Cancel**
  button (with a confirm dialog) on queued and running rows of the Model
  transfers page stops an internet download or a peer-to-peer copy: the row is
  marked cancelled at once, the destination node - the one doing the work for
  either kind - is told to stop (`cancel_transfer`), and for a peer copy the
  source drops its SSH authorization right away. Data already transferred is
  kept, so a new transfer of the same model resumes from it rather than
  starting over - and it is listed on the Inventory page as an **incomplete**
  entry under the node it landed on (marked as partial data, counted apart in
  the Simple view, never offered as a copy source or a profile's model), with a
  Delete button, so an aborted download of the wrong model cannot leave tens of
  gigabytes on a node's disk that nobody can see or free. A failed transfer that
  moved data is listed the same way; a working copy of the same model is never
  downgraded by a failed re-download; and a later completed transfer replaces
  the incomplete entry (migration `000033` adds the `incomplete` status). Late reports from the node can never overwrite a cancelled
  (or otherwise finished) transfer - previously any stray progress message
  could rewrite a finished row - and a node that was offline when the cancel
  was sent is told again as soon as it reports the transfer as running. Audited
  as `cancelled_transfer`. Cancelling a peer copy kills rsync and everything it
  started (SIGTERM to the whole process group, so rsync saves its partial file,
  then SIGKILL after 10 seconds): killing only the top process left rsync's
  helpers and the ssh session running in the background, which a real run
  showed (the copy carried on writing to disk after "cancelled").

### Fixed
- Pages that update themselves live no longer get stuck showing stale data when
  the update happens while the page is loading or the tab is in the background.
  The live-update script only reacted to events that arrived while its
  connection was open, so anything that happened between the server rendering a
  page and the browser's connection opening (a node confirming a model delete a
  few milliseconds after the redirect rendered the row as "removing") was lost,
  and the page stayed stale until a manual reload. It now refetches once
  whenever the connection opens (including after a reconnect), and makes up for
  a refresh it skipped because the tab was hidden when the tab returns.
  Reproduced deterministically (a delayed live connection plus a briefly paused
  node: 3 of 3 attempts left the deleted row on the page) and verified fixed
  (0 of 3).
- Deleting a model no longer looks like nothing happened. The removal is
  confirmed by the node asynchronously, so after clicking OK the page reloaded
  to a row that looked untouched until the node answered (noticeable for a
  large model, on a slow or busy node). The row now shows "removing..." at once,
  with its Delete button replaced by a note that it is waiting for the node, and
  disappears when the node confirms. A second delete of the same entry while one
  is in flight is refused. If the node reports it could not remove the files,
  the row says so (with the node's reason, shown only to viewers who can manage
  models, since it can contain a filesystem path) and offers "Retry delete" -
  previously such a failure was only written to the server log. A delete that is
  never answered stops showing as pending after 15 minutes. Deleting is also now
  idempotent on the node: a model whose files are already gone (removed by hand,
  a lost disk) counts as successfully deleted instead of failing forever, which
  left an inventory entry that could never be cleared; a genuine failure to
  remove files still fails.
- The Inventory page's Simple/Advanced choice no longer resets to Advanced
  whenever a transfer makes progress. The live-refresh script re-requested only
  the page's path, dropping the query string that holds `?view=simple`, so the
  first progress event after switching views snapped it back. It now refetches
  the path plus its query string (`sse.js`, and the same latent bug in
  `dashboard.js`).
- The Nodes and Dashboard pages now update without a manual reload when a
  node's agent connects, disconnects, or goes unreachable. `internal/agentconn`
  wrote `agent_status` transitions straight to the database and broadcast
  nothing - `cmd/sparky-server` only emitted SSE events for agent *messages*
  (transfers, instances, telemetry), never for connection lifecycle - so no
  page could react to a node coming online. `agentconn.Handler` now fires an
  `OnStatusChangeFunc` after each of its four `SetAgentStatus` transitions
  (mirroring the existing `OnConnectFunc`/`OnMessageFunc`), which
  `cmd/sparky-server` turns into a `node_status` SSE event; `nodes.html`
  declares `data-sse-topics="node_status"` and `dashboard.html` adds it
  alongside `instance_result`. Part of the "Level A + Tier 0" live-refresh
  work - see PLANNING.md's 2026-09-08 Decisions Log entries.
- Live SSE-driven page refreshes are now scoped to the page being viewed.
  `web/static/js/sse.js` previously wired `transfer_progress`,
  `engine_transfer_progress`, and `instance_result` straight to an
  unconditional htmx refetch that replaced all of `#main-content` on any such
  event from anywhere in the fleet - which, on a form page, closed an open
  `<select>`, discarded unsaved input, and reset scroll (found during
  two-Spark live testing, 2026-09-08, and since a transfer reports progress
  periodically the next tick within the 500ms debounce always eventually
  landed). Each page now declares the live-event types it displays in a
  `data-sse-topics` marker inside its own `content` block (Dashboard:
  `instance_result`; Model profiles: `instance_result`, `instance_health`;
  Model transfers: `transfer_progress`; Engine transfers / Engine inventory:
  `engine_transfer_progress`), and `sse.js` only refetches when an incoming
  event's type is in that set - a page with no marker (every create/edit
  form, and the static pages) never auto-refetches. `scheduleRefresh` also
  now drops - rather than reschedules - a refetch while focus is in an
  `INPUT`/`SELECT`/`TEXTAREA` inside `#main-content`, matching
  `internal/events.Broker`'s own drop-rather-than-block behavior. Also adds
  the `instance_health` browser listener that `cmd/sparky-server`'s
  `onMessage` has published since 2026-08-13 with nothing consuming it, so a
  live health-status change now shows on the Profiles page without a manual
  reload. See PLANNING.md's 2026-09-08 Decisions Log entry ("Level A + Tier
  0").
- CLAUDE.md's Current Focus section no longer states stale v0.1.0/v0.2.0
  status: v0.1.0's remaining item was described as blocked on DGX Spark
  hardware "not yet in hand" (that hardware has been in hand since
  2026-08-19) and as a combined "Docker/Podman" CDI item (Spark validates
  Docker's native GPU passthrough only - CDI/Podman moved to the Dell
  Precision RTX 3080Ti, see PLANNING.md's 2026-08-19 Decisions Log entry);
  v0.2.0's engine-binary provisioning was described as "not started" when
  it (and per-profile engine version pinning) has been done since
  2026-08-15. Brought in line with PLANNING.md, the authoritative source
  for milestone status.
- A docker-runtime-backend vLLM `load_instance` using a per-profile `image`
  override no longer produces an invalid container command. `agent/connection`'s
  `buildEngineLaunchArgs` previously prepended the `vllm serve` subcommand
  only for the bare-metal backend, assuming every containers-backend image
  behaves like the hardcoded default (`vllm/vllm-openai:latest`, whose
  `ENTRYPOINT` already bakes in `["vllm","serve"]`) - but a real per-profile
  image override, such as the NGC vLLM build the Spark fleet actually runs,
  is not guaranteed to. Confirmed empirically against real DGX Spark
  hardware while validating Docker GPU passthrough (PLANNING.md Decisions
  Log): `nvcr.io/nvidia/vllm:26.06-py3`'s `ENTRYPOINT` is a generic
  `/opt/nvidia/nvidia_entrypoint.sh` wrapper that execs its command verbatim,
  so the old logic's "prepend nothing" produced a container crash trying to
  exec a flag as a binary name. `buildEngineLaunchArgs` now decides based on
  the actual image in play, not just `runtime_backend`: the default image
  still gets nothing prepended, and any other containers-backend image gets
  the full `vllm serve`, two tokens, prepended - matching what a generic
  wrapper entrypoint actually needs.
- Commits and pull requests going forward no longer include AI-attribution
  text (a `Co-Authored-By` trailer, a "Generated with" footer) - this
  violated `.clauderules`' explicit prohibition throughout the session,
  because `.clauderules` was never actually being read: `CLAUDE.md` only
  mentioned it in prose, and nothing auto-loads an arbitrary filename.
  Already-merged history is not rewritten - see PLANNING.md's Decisions
  Log for why.
- `running_instances` no longer stays stale at `status = running` after an
  ungraceful agent stop (a crash, `kill -9`, or a `systemctl stop` that
  raced an engine's own shutdown handling) - the Dashboard used to keep
  reporting a model as loaded indefinitely with nothing to reconcile it.
  `agent/runtime.Backend` gained `IsRunning`; `internal/agentconn.Handler`
  gained an `OnConnectFunc` hook fired on every fresh agent connection;
  new `internal/lifecycle.Service.ReconcileNode` (wired as that hook)
  asks the agent, via a new `check_instance` protocol message, to confirm
  each `running`-status instance it still believes is loaded on that
  node - reusing the existing `instance_result` response path with no new
  response type needed. Works correctly for both runtime backends with no
  special-casing: a Docker/Podman container survives an agent restart by
  design, so `IsRunning` querying the daemon directly still confirms it;
  a bare-metal process's tracking is pure in-memory state, so a genuine
  crash-and-restart correctly reports "not running" for anything the
  agent no longer remembers starting. Verified with a real end-to-end
  pass: a real compiled agent and server, a real `SIGKILL` crash and
  restart, confirming the stale row flips to `stopped` within about a
  second of reconnecting with zero operator action. See PLANNING.md's
  2026-08-16 Decisions Log entry for the full design.
- A `load_instance`/`unload_instance` dispatch failure (the WebSocket send
  itself erroring right after a `running_instances` row was already
  persisted) no longer leaves that row stuck at `starting`/`stopping`
  forever with no way to retry. `LoadInstance` now moves the row to
  `failed` with the dispatch error recorded, since the agent was never
  actually told to start anything; `UnloadInstance` now reverts the row
  back to `running`, since the instance is presumably still fine and this
  is also what unblocks a retry (`UnloadInstance` requires `status =
  running` before it will act). See PLANNING.md's Decisions Log for the
  full rationale.
- `agent_status` now actually reaches `unreachable` - a node whose agent has
  gone silent (hung process, network partition) for longer than 90s (3x its
  heartbeat interval) while its WebSocket connection stays technically open
  no longer shows as `online` indefinitely. `internal/agentconn` gained a
  per-connection liveness watchdog that never touches the connection
  itself, only the DB status - a read-deadline-based approach was
  considered and rejected, since `coder/websocket` closes the connection
  outright when a read's context is canceled, which would have produced
  `offline` instead. Recovers back to `online` on the next received
  message; a genuine disconnect still always ends at `offline`. See
  PLANNING.md's Decisions Log for the full design, including a real
  ordering race identified and closed during implementation.
- An unauthenticated request to any Dashboard UI page or action now
  redirects to `/login` instead of returning a raw JSON 401 - most
  commonly hit when an ordinary session expires mid-browse, previously
  left the user staring at an unstyled error blob. A real browser
  navigation gets a plain HTTP redirect; an htmx-originated request (`hx-get`
  page navigation, `hx-post` action) gets an `HX-Redirect` response header
  instead, the same mechanism `handleLogout` and friends already use,
  reused rather than reinvented - `HX-Redirect` navigates the whole page
  itself instead of swapping `/login`'s full document into a small partial
  target. See PLANNING.md's Decisions Log for the full design.
- A vLLM profile launched on the bare-metal runtime backend no longer fails
  immediately - `agent/connection` was building `vllm --model ... --port ...`
  for every engine type unconditionally, but vLLM's CLI is subcommand-only
  (`vllm serve [model_tag] [options]`), confirmed against a real install.
  New `buildEngineLaunchArgs` prepends `serve` only for bare-metal vLLM
  loads; the Docker/Podman containers path needed no change, confirmed via a
  real `podman inspect` against `vllm/vllm-openai:latest` that its own
  `ENTRYPOINT` already supplies `serve`. See PLANNING.md's Decisions Log for
  the full empirical findings.
- A non-Admin who clicks `Audit log`/`Users & permissions`/`Settings` in the
  sidebar now gets a real "access denied" page instead of a raw JSON 403 -
  new `forbidden.html` template and `renderForbidden` helper, costing no
  extra DB lookup since the tier was already resolved for the RBAC check
  itself. The sidebar links remain visible to every tier; see PLANNING.md's
  Decisions Log for why that half was scoped out.
- `rbac.Service.ElevateTier` no longer leaves a tier change unaudited if its
  audit-log write fails right after a successful update - the elevation is
  now reverted instead, the same compensating-action approach already used
  for the `LoadInstance`/`UnloadInstance` dispatch-recovery fix.
  `UserRepository.UpdateTier`'s `elevatedAt` parameter is now nullable so a
  revert can restore the exact prior state, including `NULL` for a user who
  was never previously elevated. See PLANNING.md's Decisions Log for the
  full design.
- The sidebar's `Audit log`, `Users & permissions`, and `Settings` links no
  longer appear for a viewer below Admin/SuperAdmin - previously shown to
  every authenticated viewer regardless of tier, relying solely on the
  friendly "access denied" page (above) if clicked. New `pageData.ShowAdminNav`,
  computed once per full page load (never on an htmx partial swap, which
  never re-renders the sidebar at all) via the existing `actorFromIdentity` +
  `rbac.CanViewAuditLog`. See PLANNING.md's Decisions Log for the full design.
- A Model profile whose GGUF (llama.cpp) repo contains more than one
  quantization no longer fails to load - `resolveModelPath` used to require
  exactly one `.gguf` file on disk and error otherwise. New optional
  `quantization` field on Model profiles (e.g. `Q4_K_M`) lets a profile name
  which file to use; when set, the download path (`agent/transfer.Executor
  .Download`) now fetches only that one matching file instead of every file
  in the repo, and the load path resolves directly to it - no exactly-one
  requirement needed once the value disambiguates. A value matching no file
  fails fast with the repo's actual `.gguf` filenames listed; a value
  matching more than one fails with an ambiguous-match error. Leaving the
  field blank preserves today's exact behavior for every existing profile
  and for vLLM/Aphrodite profiles (unaffected - they already handle
  quantization via `engine_params`). See PLANNING.md's Decisions Log for
  the full design, including the UI/protocol options considered.
- `engine_params` now rejects a key an engine adapter doesn't recognize,
  instead of silently accepting and ignoring it - a mistyped or
  engine-mismatched flag (e.g. a vLLM-only key set on a llama.cpp profile)
  previously saved without error and simply never took effect. The error
  names the exact rejected key (`json: unknown field "X"`) and surfaces
  through the existing profile-form error display with no new UI code.
  Applies to every registered engine adapter. See PLANNING.md's Decisions
  Log for the full design.
- Model profiles can now override the engine type's own default container
  image (a new optional `image` field, e.g. `nvcr.io/nvidia/vllm:26.06-py3`
  instead of the hardcoded `vllm/vllm-openai:latest`). Containers
  (Docker/Podman) runtime backend only - ignored for bare-metal launches,
  which never use a container image at all. Leaving the field blank
  preserves today's exact default-image behavior for every existing
  profile. See PLANNING.md's Decisions Log for the full design.
- `agent/telemetry.Collector`'s `nvidia-smi` CSV parsing and `/proc/stat`/
  `/proc/meminfo` parsing are now verified against real hardware for the
  first time (new `TestCollector_Read_RealHardware`, skipped on any
  environment without a `nvidia-smi` binary) - the real single-GPU CSV
  shape and real `/proc` field layout matched what the parser already
  assumed, so no parsing logic changed. Multi-GPU aggregation remains
  unverified - no multi-GPU node has ever been available to test against -
  see PLANNING.md's Known Issues, narrowed to that specifically.
- Sidebar's `Logout` control (`base.html`) now renders as a real button
  (solid `--color-primary` background, rounded corners, matching the
  login form's own submit button) instead of unstyled inline text - found
  during the first real-browser pass over the Dashboard UI (PLANNING.md
  Known Issues), which every prior verification of these pages had done
  via `curl` only. `.logout-link`/`.sidebar-footer` in `main.css` are the
  only changes; the `hx-post="/logout"` behavior itself is unchanged.
- `agent/telemetry.Collector` no longer loses an entire telemetry
  reading - GPU utilization, CPU, and system memory included, not just
  GPU memory - when `nvidia-smi` reports its own literal `"[N/A]"`
  instead of a number for `memory.used`/`memory.total`. Confirmed on a
  real DGX Spark: its GB10 reports GPU memory as flatly "Not Supported"
  due to Grace-Blackwell's unified CPU/GPU memory architecture.
  `memory.total` now falls back to system `MemTotal`; `memory.used`
  falls back to summing real per-process usage via `nvidia-smi
  --query-compute-apps`. No behavior change on hardware where the
  aggregate query already works (RTX 4090, RTX 3080Ti). See
  PLANNING.md's 2026-08-19 Decisions Log entry for the full design.
- A `load_instance` on the containers (Docker/Podman) runtime backend now
  actually requests GPU access - `agent/runtime.Spec.CDIDevices` used to be
  unpopulated scaffolding in every real code path. Docker and Podman use
  genuinely different mechanisms through the same Engine API: Docker gets
  `DeviceRequests{Driver: "nvidia", Count: -1, Capabilities: [["gpu"]]}`
  (the same request `docker run --gpus all` makes, confirmed against real
  production Docker/DGX Spark hardware) plus `NVIDIA_VISIBLE_DEVICES=all`
  in the container env; Podman keeps its existing CDI mechanism
  (`nvidia.com/gpu=all`), now actually populated for the first time
  instead of always empty. Third of the four vLLM-script fixes approved
  2026-08-17 - only `--shm-size`/`--ipc=host` support remains. See
  PLANNING.md's 2026-08-19 Decisions Log entry for the full design.
- `internal/engines/vllm_test.go`'s map literal alignment - `gofmt` drifted
  out of sync after a merge on another system; no behavior change.
- A vLLM profile can now set `shm_size_gb` in `engine_params`, the last of
  the four vLLM-script fixes approved 2026-08-17. Setting it always implies
  container IPC host mode too - the two are never used independently, so
  there is no separate `ipc_mode` key - addressing Docker's 64MB default
  `/dev/shm` being too small for a multi-GPU tensor-parallel launch's NCCL
  communication. Neither becomes a `vllm serve` flag; both are
  container-runtime-level settings (`engines.LaunchSpec.ShmSizeBytes`/
  `IPCMode`, threaded through `agentproto.LoadInstance` and
  `runtime.Spec` to the containers backend's `HostConfig.ShmSize`/
  `IpcMode`), so bare-metal and llama.cpp profiles are unaffected. Unlike
  the other three script fixes, this one can never be confirmed against
  vLLM's own startup log the way they were - `--shm-size`/`--ipc=host` are
  `docker run` flags, not `vllm serve` arguments - so it reflects
  well-documented vLLM/NCCL guidance instead. See PLANNING.md's 2026-08-19
  Decisions Log entry for the full design.
- ARCHITECTURE.md's manual test checklist no longer claims Docker's native
  GPU passthrough request "has not itself been confirmed against real
  hardware" - it has, as of 2026-08-20 (see PLANNING.md's Decisions Log
  entry): a real container launched with Sparky's exact request contract,
  GPU visible inside it, a real completion served, GPU utilization measured
  rising during inference. The checklist item is updated to describe what's
  actually confirmed (`DeviceRequests{Count:-1, Capabilities:[["gpu"]]}`,
  `NVIDIA_VISIBLE_DEVICES=all`) versus the one narrower sub-question still
  open (the literal `Driver: "nvidia"` string itself, as opposed to the
  `Driver: ""` every real test so far has actually exercised via `docker
  run --gpus all`'s own CLI translation).
- `PLANNING.md`/`ARCHITECTURE.md` corrected: both still said engine-binary
  provisioning (`internal/engineprovision`) had "no HTTP handler or
  dashboard form yet" - stale since PRs #92/#94 shipped the Engine
  transfers and Engine inventory sidebar pages. Docs only, no code touched.
- `scripts/build_engine_release.sh` produced a tarball that failed to run
  once actually relocated off the build machine - found via a real build
  against a real CUDA toolchain, not theorized. Two compounding bugs: the
  packaged `llama-server` carried CMake's default build-tree `RUNPATH`
  (the literal build directory's absolute path, meaningless anywhere else),
  and the packaging step's `find -type f` silently dropped every SONAME
  symlink (`libfoo.so` -> `libfoo.so.N` -> `libfoo.so.N.N.N`) the dynamic
  linker actually needs, copying only the fully-versioned real file. Fixed:
  `-DCMAKE_BUILD_WITH_INSTALL_RPATH=ON -DCMAKE_INSTALL_RPATH='$ORIGIN'` makes
  the build produce a relocatable RUNPATH from the start (no `patchelf` or
  new tool dependency needed); the lib-copying `find` now matches symlinks
  too (`-type f -o -type l`) and uses `cp -P` to preserve them as symlinks
  rather than dereferencing them into duplicate full copies.
- Metrics page chart: with more than one node reporting telemetry, each
  node's line rendered as its own contiguous, non-overlapping block along
  the x-axis instead of interleaving on one shared timeline - found during
  a real two-node fleet-testing pass. The x-axis was a Chart.js `category`
  scale, and each series was independently padded/right-justified against
  its own literal formatted-timestamp string; two nodes polling telemetry
  on independent intervals almost never produce identical timestamp
  strings, so the category scale laid their real, non-coincident readings
  out end to end rather than overlaid by actual time. Fixed by sending each
  point's real Unix-millisecond timestamp instead of a pre-formatted
  string, and switching the x-axis to a real linear time scale - every
  series now plots against one shared, continuous timeline regardless of
  whether nodes' poll ticks ever coincide. The tooltip/crosshair
  interaction mode also changed from `index` to `x` accordingly, since a
  sparse series is no longer padded to share an identical point count with
  other series. Chart labels now render in the viewer's own local
  timezone rather than the server's - a deliberate, acknowledged behavior
  change.
- The load-time readiness check (`agent/connection.Conn.waitForReady`) no
  longer reports a genuinely healthy reasoning-tuned model (e.g. Qwen3's
  thinking mode) as failed. Its completion probe used a small `max_tokens`
  and only checked the response's `content` field for non-empty text; a
  reasoning model can spend that entire budget on its chain-of-thought
  preamble, which llama.cpp/vLLM/Aphrodite surface in a separate field
  (`reasoning_content` or, on current vLLM/Aphrodite, `reasoning`) rather
  than `content` - so the probe looped until timeout and reported the
  instance failed even though it was correctly generating the whole time.
  Found via the first real llama.cpp launch through Sparky end to end.
  Non-empty text in `content`, `reasoning`, or `reasoning_content` now all
  count as ready.
- `sparky-agent`'s telemetry collector no longer reports total failure on a
  CPU-only node (no NVIDIA GPU). `Collector.Read` previously called
  `readMemory`, then `readGPU`, then `readCPU`, returning immediately on any
  GPU error - so a missing `nvidia-smi` meant no telemetry was ever sent at
  all, not even CPU/memory, on top of logging "nvidia-smi not found" every
  `SPARKY_TELEMETRY_POLL_INTERVAL` tick forever. `readGPU` now detects
  `exec.ErrNotFound` specifically, logs it once, and short-circuits on every
  later call (no repeated process spawn); `Read` collects CPU/memory before
  GPU and no longer lets any GPU error - not-found or otherwise - block
  them.
- `sparky-server setup`'s documented invocation (`sudo -u sparky sh -c 'set
  -a && . /etc/sparky-server/secrets.env && set +a && ...'`) failed with
  "command not found" on any `secrets.env` value containing an unquoted
  space, e.g. `.env.example`'s own example `LDAP_BIND_DN` -
  `/etc/sparky-server/secrets.env` is written in systemd's
  `EnvironmentFile=` format, not shell syntax, so `.`/`source`-ing it
  directly broke on exactly the kind of value that format is meant to
  support unquoted. Found during real bare-metal verification. New bundled
  `run-with-secrets-env.sh` (`scripts/packaging/lib/`) parses the file
  itself (reading each line with `IFS="="` rather than word-splitting) and
  execs the given command with the environment loaded correctly -
  `setup_local_database` also now refuses to run unless actually invoked as
  root, rather than failing confusingly partway through when `sudo` is
  accidentally dropped.

### Security
- CSRF protection on every state-changing endpoint (`/login`,
  `/login/break-glass`, `/logout`, `/nodes/register`, `/profiles/new`,
  `/profiles/{id}/edit`, `/profiles/{id}/load`, `/instances/{id}/unload`,
  `/users/{id}/tier`) - closes an app-wide gap on record since Dashboard UI
  Phase 2, per CLAUDE.md Security Considerations. New
  `internal/httpapi/csrf.go`: a hand-rolled double-submit-cookie token
  (`sparky_csrf`, `HttpOnly`/`Secure`/`SameSite=Lax`, matching the session
  cookie's own attributes), a global `ensureCSRFToken` middleware that
  guarantees a token exists before any page renders, and a per-route
  `RequireCSRF` middleware wired explicitly alongside `RequireSession` on
  each write route. The four classic `<form method="post">` writes (login,
  break-glass login, node registration, profile create/edit) embed the
  token as a hidden `csrf_token` field; the four htmx `hx-post` writes
  (logout, tier-change, load, unload) pick it up from a single `hx-headers`
  attribute on `base.html`'s `<body>`. Skips enforcement for non-form
  (JSON API) requests, which aren't triggerable by a naive cross-site form
  submission in the first place. See PLANNING.md's 2026-08-16 Decisions Log
  entry for the full design and the choices confirmed with the user.
- Rate limiting on `POST /login` and `POST /login/break-glass`, closing the
  gap on record since CLAUDE.md Security Considerations first called for it.
  New `internal/httpapi/rate_limit.go`: a hand-rolled, fixed-window, per-
  source-IP limiter (`loginRateLimiter`) - two independent instances, one
  per endpoint, so a burst against one credential can't exhaust the other's
  budget. Thresholds are configurable via two new optional env vars,
  `AUTH_RATE_LIMIT_MAX_ATTEMPTS` (default 10) and
  `AUTH_RATE_LIMIT_WINDOW_SECONDS` (default 300); exceeding the limit
  returns `429 RATE_LIMITED` until the window rolls over on its own, with no
  manual unlock needed. See PLANNING.md's 2026-08-16 Decisions Log entry for
  the full design, including why per-IP was chosen over per-account
  lockout.
- The break-glass login route's path is now configurable via
  `BREAKGLASS_LOGIN_PATH` (default `/login/break-glass`, unchanged from
  before) - security-through-obscurity layered on top of (not instead of)
  `BREAKGLASS_ALLOWED_IPS` and the rate limiting above, since an attacker who
  doesn't know the URL can't reach either check to begin probing. The
  rendered page's form and `sparky-server setup`'s operator-facing messages
  both reflect whatever path is actually configured. See PLANNING.md's
  2026-08-16 Decisions Log entry for the full design.
- Active sessions now periodically re-verify their AD login-gate group
  membership instead of trusting it for the full 24h session lifetime - a
  user removed from the access group is logged out within
  `AUTH_RECHECK_INTERVAL_SECONDS` (default 1 hour, configurable) instead of
  staying signed in until natural expiry. Uses the user's LDAP
  distinguishedName, cached at login (new `Users.ldap_dn` column) and
  refreshed on every subsequent one, to re-verify without needing their
  password again. An LDAP recheck that itself fails (e.g. transiently
  unreachable) fails open - the session stays valid rather than forcing
  every active user off mid-task over a blip; a definitive "no longer a
  member" answer clears the session immediately. SuperAdmin (break-glass)
  sessions are never rechecked - they aren't AD-backed. See PLANNING.md's
  Decisions Log for the full design, including the options considered and
  why DN-based re-lookup was chosen over a binary `objectSid` LDAP filter.
- `RequireCSRF` silently skipped enforcement entirely for a
  `multipart/form-data` request - `isFormRequest` only recognized
  `application/x-www-form-urlencoded`, so a plain `<form
  enctype="multipart/form-data">` submission (just as naively
  cross-site-forgeable as a urlencoded one) fell into the same
  "not a form request" branch meant only for the login page's JSON API
  client. Found while adding the Settings page's theme-file upload form,
  the first multipart route in this codebase. `isFormRequest` now also
  matches multipart, and `RequireCSRF`'s own form-parsing fallback calls
  `ParseMultipartForm` for that content type instead of `ParseForm` (which
  never reads a non-urlencoded body at all, leaving the real `csrf_token`
  field permanently unreachable). The upload route also gets its own
  request-size cap (`limitBody` middleware, ahead of `RequireCSRF` in the
  chain, since `RequireCSRF` itself must parse the body to find the token).

---

## [0.1.0] - YYYY-MM-DD

### Added
- Initial release

[Unreleased]: https://github.com/1kaius1/Sparky/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/1kaius1/Sparky/releases/tag/v0.1.0
