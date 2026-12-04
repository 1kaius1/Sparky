# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Dev tooling: `scripts/bootstrap_dev_env.sh` installs `geckodriver` (signature-verified
  against Mozilla's own release key, pinned by fingerprint - `firefox-geckodriver` is a
  dead, transitional apt package on Debian/Ubuntu-family distros, including Linux Mint)
  for the `-tags realbrowser` test suite, and the CUDA toolkit when the workstation has
  a real NVIDIA GPU (skipped cleanly otherwise). Both idempotent, safe to re-run, like
  every other step in that script.
- Tests: a `-tags realbrowser` suite (`go test -tags realbrowser ./tests/realbrowser/...`,
  `docs/DEVELOPMENT.md`) drives a real headless Firefox (via `geckodriver`) against a
  real `sparky-server` built fresh and a disposable Postgres, committing the manual
  real-browser verification method used for the Metrics chart, SSE live-refresh and
  `instance_health` checks (PLANNING.md's 2026-12-01 Decisions Log) as repeatable
  tests. Opt-in and local, like the existing `-tags realdaemon` suite - not CI-gated,
  since this repo has no CI workflow. Test code only; the shipped binaries are
  unchanged.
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
- Model profiles: a profile's container image override is now Admin and
  SuperAdmin only, with a PowerDev-specific grant (`manage_profile_image`,
  migration `000050`) the same shape as the existing model-store download/delete
  grant - a PowerDev without it sees the field disabled, showing the engine
  type's own default image (or the profile's existing custom image, if an Admin
  already set one), and submitting the form never changes it. This also builds
  the Users & permissions page's first capability grant/revoke UI, which now
  covers both `manage_model_store` and `manage_profile_image` together - closing
  the long-standing "Per-user PowerDev download/delete grant in active use" gap
  as a side effect, since no grant UI existed for either capability before this.
  Granting or revoking a capability is audited (`granted_capability`/
  `revoked_capability`). `VERSION` bumped to `0.2.23`.
- Model profiles: a vLLM profile's `engine_params` is now set from a typed
  catalog of vLLM's own `vllm serve` flags (234 of them, pinned to vLLM
  v0.34.0), not a raw JSON textarea - one labeled field per flag, grouped
  into collapsible sections matching vLLM's own config groups (ModelConfig,
  ParallelConfig, CacheConfig, and so on), with real validation (type,
  choices, and the handful of numeric ranges confirmed against a real
  launch) at profile-save time instead of only at launch. llama.cpp
  profiles are unaffected - they keep the existing raw JSON textarea; their
  own flag catalog is a separate, later PR. The catalog is generated from
  vLLM's own published docs by a new script, `scripts/gen_vllm_catalog.py`
  (reviewed by hand before each commit, not run automatically), reusable
  for a future vLLM version bump or as the template for llama.cpp's own
  catalog. **Behavior changes for an existing vLLM profile, on its next
  edit and save only** (an already-running or already-saved profile is
  untouched): `extra_args` can no longer repeat a flag that now has its own
  typed key (closing the "two conflicting values, the later one silently
  wins" footgun that already existed for the handful of flags with a typed
  key before this); `dtype`, `quantization`, `kv_cache_dtype` and
  `tool_call_parser` now reach the engine as `--flag=value` (one argument)
  instead of two, which vLLM's own CLI parser reads identically; and
  `enable_chunked_prefill: false` now emits the real `--disable-chunked-prefill`
  vLLM's current docs confirm exists, rather than being silently omitted as
  if unset. No database or `SCHEMA.md` change - `engine_params` is already
  opaque JSONB; this is a Go validation/build-logic and form change only.
  `VERSION` bumped to `0.2.24`.
- Model profiles: the same flag-catalog treatment the previous entry gave
  vLLM now covers llama.cpp too - 146 of llama.cpp's own `llama-server`
  flags (pinned to a recent `llama.cpp` commit), replacing its old 3-key
  hand-written params with the same typed, validated, form-driven catalog.
  Excluded the same way as vLLM's own boundary: server-process/security
  flags (`--api-key`, `--ssl-*`, `--cors-*`, and more), the whole
  speculative-decoding family (it needs a second model file Sparky's
  profile has no field for), the multi-model "router" mode, and the model
  download shortcuts incompatible with Sparky's own Inventory-driven model
  selection - all still reachable via `extra_args`. The profile form's
  catalog section now works the same way for either engine type; picking
  llama.cpp shows its own 3 flag groups instead of vLLM's 18. This is the
  last MVP engine - Aphrodite stays deferred past 1.0.0, so every engine
  Sparky supports today now has a real flag catalog instead of a handful of
  typed keys plus `extra_args`. A new script, `scripts/gen_llamacpp_catalog.py`,
  generates the catalog from llama.cpp's own published docs, the same
  reviewed-by-hand, not-`go:generate` approach `gen_vllm_catalog.py` already
  established. **Behavior changes for an existing llama.cpp profile, on its
  next edit and save only**: `extra_args` can no longer repeat a flag that
  now has its own typed key. No database or `SCHEMA.md` change.
  `VERSION` bumped to `0.2.25`.
- Nodes: a node can now be registered as unified-memory (GPU and system
  memory are the same physical pool, e.g. a Spark) and, once registered,
  given a memory reservation on its Edit page - how much of that shared
  pool a container launch must leave for other GPU-using applications on
  the node (managing those applications stays a separate concern). A
  profile's container `memory_gb` above the amount left after the
  reservation is refused, both when the profile is saved and again at
  launch (the reservation can change in between); a profile that never
  sets `memory_gb` at all is capped to the remaining amount automatically,
  rather than left uncapped. Containers (Docker/Podman) backend only - a
  bare-metal unified-memory node gets no real enforcement, since nothing
  in this codebase can cap a plain process's memory. The Metrics page's
  GPU-memory and system-memory charts now label a unified-memory node's
  series "(unified)" in both panels, since they are the same pool, not two
  independent ones, and a unified-memory node with a reservation draws a
  dashed reference line on both panels at the amount left after it.
  `is_unified_memory`/`memory_reserved_gb` added to Nodes (migration
  `000051`). Audited: `set_node_memory_reservation`. `VERSION` bumped to
  `0.2.26`.

### Fixed
- Agent: a bare-metal engine's output is now a durable, rotating file
  (`SPARKY_ENGINE_LOG_PATH`, default `/opt/sparky/serviceloop/engine-logs`)
  instead of a 16 KiB in-memory ring that was lost on an agent restart. A
  verbose engine could already silently lose its earliest output before an
  Unload ever archived it; now the file survives a restart, and `Capture` can
  read it even for an instance this agent process has lost track of. Rotates
  to one retained predecessor at 64 MiB per segment, matching the size the
  central app already accepts for an archived log's expanded content.
  Resolves a Known Issue and the v1.0.0 "Bare-metal engine log retention"
  milestone item; no server or UI change needed, since the existing
  archive-before-remove/log-viewer machinery was already backend-agnostic.
  Verified against a real agent process `SIGKILL`ed and replaced by a fresh
  one, and a real archive-then-remove through the actual agent/server wire
  protocol (see `PLANNING.md`'s 2026-12-01 Decisions Log entry); this also
  caught and fixed a regression the change introduced in the `realbrowser`
  test harness's bare-metal support (`tests/realbrowser/agent.go` now takes
  an `EngineLogPath` option). `VERSION` bumped to `0.2.22`. Agent-only
  change, no wire protocol change - the server is unaffected and there is
  no upgrade-order requirement.
- Security: a state-changing request whose `Content-Type` wasn't a recognized
  form (`application/x-www-form-urlencoded` or `multipart/form-data`) skipped
  CSRF validation entirely instead of failing it - a cross-site HTML form using
  `enctype="text/plain"`, or omitting the attribute altogether, produces exactly
  that shape, and since every write route (`Load`, `Unload`, alert read/dismiss,
  and others) is addressed by its URL path alone, a bare form with no fields was
  a complete forged request. `RequireCSRF` now skips the check only for a JSON
  request (the one case a plain HTML form cannot produce without JavaScript and
  a CORS preflight); every other content type, including one with no
  `Content-Type` header at all, must now present a valid token. `VERSION`
  bumped to `0.2.21`. No behavior change for any real caller: htmx sends the
  CSRF header unconditionally and a classic form is always urlencoded or
  multipart. `SameSite=Lax` on the session cookie was the only thing stopping
  this in a current browser before now.
- Tests: the agent's config tests no longer depend on the developer's shell.
  `TestLoad_DefaultsApply` failed whenever `LOG_FORMAT` (or any other optional
  setting) was exported, because the config treats an empty value as unset and the
  tests only set the required variables. The shared test helper now clears every
  optional variable. Test code only; the shipped binaries are unchanged.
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
- Moved the oldest documentation history into archive files so `PLANNING.md` and
  `CHANGELOG.md` stay cheap to read. The Decisions Log rows from before 2026-10-01
  are in `docs/planning/decisions-log-2026-08-to-09.md`, and the changelog entries
  from before `0.2.1` are in `docs/changelog/archive-before-0.2.1.md`. They are
  word for word and in their original order, with an index in each original file and
  a pointer in `CLAUDE.md`. Documentation only; nothing was deleted.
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

Older entries, from before `0.2.1` (the original milestone work, with its own Added,
Changed, Removed, Fixed and Security blocks), are in
[docs/changelog/archive-before-0.2.1.md](docs/changelog/archive-before-0.2.1.md),
word for word and in their original order. Nothing was changed or dropped. New entries
go in this file, under the headings above.

---

## [0.1.0] - YYYY-MM-DD

### Added
- Initial release

[Unreleased]: https://github.com/1kaius1/Sparky/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/1kaius1/Sparky/releases/tag/v0.1.0
