# Planning

This document tracks project goals, milestones, open questions, and design decisions.
It is a living document - update it as the project evolves. Claude Code should read
this file at the start of every session to understand current project state.

Companion documents: `ARCHITECTURE.md` (technical reference), `docs/AGENT.md` (agent-
specific conventions).

---

## Project Goal

Sparky gives a team of developers full, self-service control over loading and tuning
LLM inference workloads across a small cluster of NVIDIA DGX Spark nodes (and,
eventually, other GPU hosts), authenticated against Active Directory, with tiered
permissions, full audit visibility, and live and historical hardware telemetry.
Success looks like: a developer can load a model with a saved profile, see it running
and its GPU/CPU/memory usage, and an admin can see exactly who did what, when.

---

## Non-Goals

- Not a general-purpose container orchestrator - Sparky manages LLM inference
  workloads specifically, not arbitrary containerized applications. Kubernetes/Podman
  remain the orchestrator where used; Sparky sits on top for this one purpose.
- Not a training or fine-tuning platform - inference serving only.
- Not a metrics/observability platform - Sparky ships its own narrowly-scoped
  telemetry for its own dashboards; it deliberately does not attempt to replace or
  compete with Prometheus/Grafana-style general observability stacks.
- Not a multi-tenant SaaS product - single-organization internal tool.
- Does not administer Active Directory - reads group membership for authentication
  and the login gate; never creates, modifies, or manages AD users or groups.

---

## Current Status

Quick reference only - see Milestones below for the authoritative, phase-level
detail (PR references, design rationale, bugs found and fixed).

| Milestone | Status | Remaining |
|---|---|---|
| v0.1.0 - Core foundation | Substantially complete | Podman/CDI GPU passthrough is now verified at the backend level - rootless and rootful Podman 4.9.3, RTX 4090 laptop (2026-10-13 Decisions Log entries; see the 2026-11-17 correction entry). What remains, moved off Spark entirely (2026-08-19), is the full-stack run - the packaged agent as `serviceloop`, across Debian, Ubuntu, the RHEL family (Rocky/Alma/RHEL/Oracle Linux), and SUSE Linux Enterprise Server - waiting on the Dell Precision RTX 3080Ti coming online. Docker-native GPU passthrough on Spark itself is confirmed against real hardware (2026-08-20 Decisions Log entry) |
| v0.2.0 - Bare-metal backend + Spark validation | Well underway | Same Podman/CDI full-stack/cross-distro validation as v0.1.0, waiting on the same Dell Precision RTX 3080Ti - Docker-native GPU passthrough on Spark is confirmed (2026-08-20) |
| v0.3.0 - Multi-Spark clustering | Not started | Everything |
| v0.4.0 - Historical metrics | Not started | Everything |
| v0.5.0 - Deployment maturity | Not started | Everything |
| v1.0.0 - Production-ready release | In progress | Built toward it: alerts, application groups, stale container monitoring and the scheduler, email delivery, container log archive and viewer, bare-metal engine log retention, profile environment variables and container options, and the Entra ID sign-in client with a fake tenant and probe (not wired into the server). Open: Entra PRs 3 to 6 and real-tenant verification, responsive UI, relative timestamps and Level B live refresh, and the test-coverage, documentation, cross-platform and security-review passes |

**v0.1.0** - built and merged: AD/LDAP auth and session handling; Users/RBAC
tiers/SuperAdmin break-glass; the audit log; the node registry; the full agent
runtime/WebSocket stack; Model profiles; Model transfers; Running instances
(single-node load/unload); Metrics (live telemetry, no historical retention
yet); and the full 11-phase Dashboard UI (all eight sidebar sections, login/
logout, three write/action forms, SSE live updates).

**v0.2.0** - built and merged: bare-metal packaging (`.deb`/`.rpm`/tarball);
the bare-metal runtime backend, validated end-to-end on real GPU hardware (a
real inference engine loaded, served a request, and cleanly unloaded, not
just simulated); `sparky-agent setup`; engine-binary provisioning from GitHub
Releases; and per-profile engine version pinning.

---

## Milestones

- [ ] **v0.1.0** - Core foundation (non-Spark first: laptop RTX 4090 / Dell Precision RTX 3080Ti as primary dev and test hardware)
  - [x] AD/LDAP bind auth (login-gate group), session handling
    - [x] Phase 1: Users repository (`internal/db`) - create, find-by-AD-SID,
          update last login, update tier (elevation), matching SCHEMA.md's
          `users` table. Complete when covered by integration tests against a
          real Postgres instance. Done - PR #5.
    - [x] Phase 2: LDAP identity provider (`internal/auth`) - service-account
          bind, user search within `LDAP_BASE_DN`, `LDAP_ACCESS_GROUP_DN`
          membership check via `LDAP_MATCHING_RULE_IN_CHAIN`, behind the
          identity-provider interface ARCHITECTURE.md describes, using
          `go-ldap/v3` per PLANNING.md's 2026-08-09 decision. Complete when a
          user's credentials can be verified and their login-gate group
          membership resolved, independent of any HTTP or session code.
          Done - login matches on `sAMAccountName`. Password verification
          uses a dedicated connection, separate from the service-account
          search connection, so a user's own (potentially more limited)
          directory permissions never replace the service account's for the
          group-membership lookup. Guards explicitly against LDAP's
          unauthenticated-bind pitfall (RFC 4513 SS5.1.2: a bind with a valid
          DN and an empty password succeeds without checking the password).
          Unit-tested against a fake LDAP connection, since standing up a
          real AD-compatible server isn't practical to do disposably.
    - [x] Phase 3: Session handling and HTTP wiring - `chi` router, login/logout
          handlers, signed-cookie session middleware, wiring Phase 1 and Phase 2
          together. Complete when a browser can complete a full login
          round-trip against a real (or fake) LDAP server and receive a valid
          session cookie.
          Done - `internal/session` is a hand-rolled HMAC-SHA256 signed
          cookie (no server-side store), matching the "own it, don't add
          dependencies you don't need" reasoning already on record for
          `chi`. `internal/httpapi` holds the router, `RequireSession`
          middleware (unused by any route yet - nothing to protect until
          RBAC/Dashboard UI land), and `LoginService`, which enforces the
          login-gate group check and provisions first-time users at
          `TierReadOnly`. Verified with a real `httptest` browser round
          trip (cookiejar, real Set-Cookie parsing) against a fake
          `IdentityProvider`, and separately smoke-tested the actual
          `sparky-server` binary end-to-end (real Postgres, unreachable
          LDAP, graceful SIGTERM shutdown) - login against a real AD/LDAP
          server itself is still unverified, same caveat as Phase 2.
  - [x] Users, RBAC tiers (Read-only/Developer/PowerDev/Admin), SuperAdmin break-glass
    - [x] Phase A: Permission overrides + break-glass storage (`internal/db`) -
          migration and repository for the `manage_model_store` capability
          grant (SCHEMA.md Permission overrides), and for the isolated
          break-glass credential row (SCHEMA.md Break-glass credential -
          password hash only, never a `Users` row). Complete when both are
          migrated and covered by integration tests, matching the Users
          repository's pattern from the auth work's Phase 1.
          Done - PR #10. This checkbox was left unchecked when that PR
          merged (its branch predated PR #9's Phase A/B/C text, so it
          couldn't touch this line, and the follow-up noted in the PR
          description never happened) - caught and fixed while syncing
          state against work done on another workstation.
    - [x] Phase B: `internal/rbac` - elevation-rule enforcement (who can
          promote whom, per SCHEMA.md Users Elevation rules), permission-
          override checks, and the SuperAdmin bypass short-circuit. Pure
          logic, testable without a database. Complete when tier changes go
          through rule checks instead of calling `UserRepository.UpdateTier`
          directly.
          Done - `CanElevate` and `CanManageModelStore` are pure functions
          (exhaustively table-tested across all tier pairs); `Service.
          ElevateTier` is the only sanctioned path to a tier change, since
          it looks up the target's current tier fresh, checks the rule,
          and only then persists. Resolved one real ambiguity in the
          Elevation rules text (demotion range) with the user: Admin
          demotion is single-step, symmetric with promotion. Also
          discovered and fixed a gap from the auth work's Phase 1:
          `UserRepository.UpdateTier`'s `elevatedBy` was a required
          `string`, which can't represent a SuperAdmin-made change (the
          SuperAdmin is not a `Users` row, so `elevated_by` must be able to
          store `NULL`) - changed to `*string`, verified the `NULL` actually
          persists against real Postgres.
    - [x] Phase C: SuperAdmin break-glass login - the
          `sparky set-superadmin-password` CLI subcommand, and a distinct
          login path in `internal/httpapi` for the SuperAdmin identity,
          which is not an LDAP/AD user and cannot go through the existing
          `LoginService.Login`. Complete when the manual test checklist
          item "Break-glass SuperAdmin login and first-Admin bootstrap flow"
          (ARCHITECTURE.md Testing Strategy) can actually be exercised.
          Done - `POST /login/break-glass` is a separate endpoint, not a
          special case inside the regular login handler, per the user's
          confirmed choice. Password hashing is a hand-rolled Argon2id
          wrapper (PHC-string-like encoding) around `golang.org/x/crypto/argon2`
          (already indirect via `go-ldap`); the CLI subcommand reads the
          password with no terminal echo via the newly-added
          `golang.org/x/term`. `internal/session` and `internal/httpapi`'s
          `RequireSession` now carry an `IsSuperAdmin` flag alongside
          `UserID`, matching `internal/rbac.Actor`'s existing shape.
          Verified as a genuine end-to-end flow, not just unit tests: ran
          the interactive CLI subcommand through a real pseudo-terminal
          (`golang.org/x/term`'s no-echo behavior needs a real tty, not a
          pipe), confirmed the hash actually persisted in Postgres, then
          started the real compiled server and logged in against that
          exact stored credential over HTTP - correct password, wrong
          password, and missing password all behaved correctly.
  - [x] `sparky setup` CLI first-run wizard
        Done - completion is inferred from whether the break-glass password
        has been set (`internal/db.BreakGlassRepository`), not a dedicated
        setup-state table - it was already exactly this codebase's one
        piece of database-resident, first-run-relevant state, and every
        other setting is already an env var validated on every boot.
        `internal/httpapi`'s `setupGate` middleware blocks every route with
        503 `SETUP_REQUIRED` until then; it checks the database only until
        it first observes setup complete, then caches that forever, so a
        `sparky-server setup` run in another terminal takes effect on the
        very next request with no restart needed - verified live, not just
        asserted: started the server unset-up (confirmed 503 on every
        route), ran `setup` interactively over a real pty against the
        still-running server, and confirmed the very next request passed
        the gate without a restart. `setup` and `set-superadmin-password`
        share the same prompt/hash/store logic; `setup` adds onboarding
        messaging and a database-readiness check (fails with a clear
        `migrate ... up` hint if the schema isn't there) and is safely
        re-runnable (resets the password, with a message noting it was
        already configured, rather than refusing).
  - [x] Audit log covering all state-changing actions, including SuperAdmin
        Done - migration `000004_create_audit_log` creates the `audit_log`
        table per SCHEMA.md; `internal/db.AuditRepository` is its
        append-only writer (no Update or Delete). `internal/audit.Recorder`
        is the single sanctioned path to it - writes the authoritative
        Postgres record, then additionally emits a structured JSON line
        (marked `"type":"audit"`) to a configured stream (stdout in
        production), matching ARCHITECTURE.md's always-on shipper-friendly
        stream. Wired into `internal/rbac.Service.ElevateTier` - the one
        state-changing action that already existed in the codebase and
        that SCHEMA.md itself uses as the audit log's own example
        (`elevated_user`) - covering both a regular Admin actor and the
        SuperAdmin (nil `actor_id`, `is_superadmin_action` true) in the
        same code path, so there is no separate SuperAdmin-only branch to
        accidentally exempt. Verified with real integration tests against
        Postgres (`internal/db`), including that the `000004` migration's
        `down` reverses cleanly, not just `up`.

        Deliberately out of scope for this pass, to keep it to what
        currently has a real caller rather than speculative plumbing: the
        `audit_settings` table (retention/forwarding config) and the
        active syslog/GELF push - see Decisions Log 2026-08-10. Also not
        audited: authentication events themselves (login, first-login
        user provisioning) - SCHEMA.md's own examples
        (`loaded_model`/`elevated_user`/`deleted_model_copy`) are all
        administrative actions on domain objects, not session/auth
        bookkeeping, and `last_login_at` already covers "did this user
        authenticate." The generic HTTP "Audit Middleware" ARCHITECTURE.md
        describes has no concrete shape yet either, since no
        state-changing HTTP handler exists to wrap - `internal/audit.
        Recorder` is the writer such a middleware (or any direct service
        call, as `rbac.Service` does today) would use once one exists.
  - [x] Node registry with `node_type` and the `gpu_memory_gb` / `cpu_memory_gb` split from the start
        Done - migration `000005_create_nodes` creates the `nodes` table
        per SCHEMA.md, with `node_type`/`container_runtime`/`agent_status`
        as Postgres enums and a `CHECK` constraint
        (`nodes_container_runtime_matches_type`) enforcing that
        `container_runtime` is set if and only if `node_type = docker-gpu`
        - database-level, not just application-level, matching the
        `break_glass_credential` singleton `CHECK` precedent.
        `fabric_group_id` is deliberately not part of this migration -
        Fabric groups doesn't exist until v0.3.0, so there is nothing yet
        for it to reference; it lands via an `ALTER TABLE` alongside that
        table. `registered_by` was made nullable from the start (unlike
        `elevated_by`, which needed a follow-up fix - see the Phase B
        entry above) since the same SuperAdmin-is-not-a-`Users`-row gap
        was obvious going in this time.

        `internal/db.NodeRepository` covers Create, FindByID, and List -
        List because a "registry" that cannot be enumerated isn't really
        one, unlike the audit log's Write-only scope. `rbac.CanManageNodes`
        (Admin or SuperAdmin, no permission-override path - node
        registration is infrastructure-level, not a per-user grantable
        exception) and `internal/nodes.Service.RegisterNode` are the
        single sanctioned path to a new node: RBAC check, then parameter
        validation (duplicating the database's `CHECK` constraint in Go
        for a specific error message instead of an opaque constraint
        violation), then persist, then audit (`registered_node` - the
        audit log's second real caller, after RBAC's `elevated_user`).
        No HTTP handler yet - same "logic layer ahead of HTTP wiring"
        precedent as RBAC Phase B and the audit log itself. Verified with
        integration tests against real Postgres, including that the
        `CHECK` constraint actually rejects a mismatched
        `node_type`/`container_runtime` pair and that the migration's
        `down` reverses cleanly.
  - [ ] Agent: Docker/Podman runtime backend (Docker-Engine-API-compatible), agent-initiated WebSocket, bearer token, CDI GPU passthrough
    - [x] Phase 1: Docker/Podman runtime backend (`agent/runtime/containers`) -
          `docker/docker/client` integration targeting either runtime's
          Docker-Engine-API-compatible socket, CDI GPU passthrough
          (`--device nvidia.com/gpu=all`), a start/stop container primitive.
          Self-contained - no protocol dependency on later phases, testable
          against a real local Docker/Podman daemon. Complete when a
          container can actually be started and stopped with GPU access
          via CDI, verified against real Podman, not just mocked.
          Done. Originally shipped with one honest exception - the
          non-GPU container lifecycle (create, pull-if-missing, start,
          inspect, stop, remove) was fully verified against a real local
          Podman daemon, but CDI GPU passthrough itself was not, see the
          2026-08-10 Decisions Log entry. That exception closed 2026-10-13:
          CDI GPU passthrough is now verified against a real rootless and
          rootful Podman 4.9.3 daemon on the RTX 4090 laptop (see that
          date's two Decisions Log entries and the updated Known Issues
          row) - the remaining gap is the full-stack/cross-distro run, not
          the mechanism itself.
          The actual import is `github.com/moby/moby/client` - the
          upstream project renamed from `docker/docker`, `go get
          github.com/docker/docker/client` fails outright now (also
          recorded in the Decisions Log and fixed in CLAUDE.md/
          docs/AGENT.md). `pullImage`'s not-found-then-retry logic and
          the CDI `DeviceRequests` construction are unit-tested against a
          fake client; the CDI request shape itself was confirmed correct
          against `moby/moby`'s own `daemon/cdi.go` source before being
          written, not guessed.
    - [x] Phase 2: `internal/agentproto` - shared WebSocket/JSON protocol
          message types (envelope with request ID per ARCHITECTURE.md
          Protocol, hello/auth handshake, heartbeat, error), used by both
          binaries. Pure types, no networking - testable via marshal/
          unmarshal round-trips alone.
          Done - `Envelope{Type, RequestID, Payload}` plus `Hello`/
          `HelloAck`/`Heartbeat`/`ErrorPayload` payload types and
          `NewEnvelope`/`DecodePayload` helpers. `DecodePayload` rejects
          unknown fields (`json.Decoder.DisallowUnknownFields`) so decoding
          a payload as the wrong type fails loudly instead of silently
          zero-filling non-overlapping fields - a real footgun for a
          multiplexed channel where `Type` and the Go type used to decode
          `Payload` can drift apart. No networking, bearer-token
          enforcement, or connection lifecycle yet - that's Phases 3-5.
    - [x] Phase 3: Node bearer token issuance and storage - extends the
          `nodes` schema with a hashed token column (same pattern as the
          break-glass credential: only the hash is stored). `RegisterNode`
          generates a random token at registration time and returns the
          plaintext once, for the Admin to put into that node's
          `SPARKY_BEARER_TOKEN` - standard API-token UX, confirmed with the
          user 2026-08-10 since nothing in the docs specified this before.
          Done - migration `000006_add_node_bearer_token` adds
          `nodes.bearer_token_hash text NOT NULL` (verified up and down
          against a real local Postgres instance, including the fresh
          `up` applying cleanly with zero existing rows to backfill).
          `internal/auth`'s new `GenerateNodeToken`/`HashNodeToken`/
          `VerifyNodeToken` use a `spk_`-prefixed 256-bit random token and
          plain SHA-256, not Argon2id - a memory-hard KDF defends against
          brute-forcing a low-entropy human password, which buys nothing
          against an already-uniformly-random 256-bit token, and would
          only add latency to every agent reconnect handshake. `Service.
          RegisterNode` now returns `(*db.Node, string, error)`, the
          string being the plaintext token shown this once.
          `NodeRepository.Create` takes the hash but `bearer_token_hash`
          is deliberately excluded from `nodeColumns`/`Node`, so it can
          never flow out through `FindByID`/`List` once those eventually
          back a Nodes dashboard. No token-verification lookup yet - that
          belongs to Phase 4, which is the first actual caller.
    - [x] Phase 4: Server-side Agent-Communication Layer - the WebSocket
          endpoint ARCHITECTURE.md's Component Breakdown describes as "the
          only component that speaks the agent protocol." Accepts inbound
          connections, validates the bearer token against Phase 3's stored
          hash, associates the connection with its node, tracks
          `agent_status` (`online`/`offline`/`unreachable`) against
          connection lifecycle. Uses `github.com/coder/websocket`
          (formerly `nhooyr.io/websocket`) - confirmed with the user
          2026-08-10 over `gorilla/websocket`, since it's actively
          maintained and minimal, matching the "own it, don't add
          dependencies you don't need" pattern already on record for
          `chi`/`internal/session`.
          Done - new `internal/agentconn` package: `Handler` (mounted at
          `GET /agent/connect`, outside `/api/v1` since it's a WebSocket
          upgrade, not REST) runs the hello/auth handshake against
          `internal/nodes.AuthService` (new - `db.NodeCredential`/
          `FindCredentialByName`/`SetAgentStatus`, the first real caller
          of Phase 3's stored hash), and `Registry` tracks which node
          owns which live connection (bookkeeping only - no send/dispatch
          API yet, since nothing generates real commands until Model
          profiles/Running instances exist). The success `hello_ack` is
          sent only after the node is registered and marked online, so
          the agent can never observe acceptance before this layer's own
          state reflects it - verified directly with a race-detector test
          that awaits the status-store call before asserting on it, not
          a sleep. A rejected handshake (unknown node name or wrong
          token) gets the same generic `hello_ack` reason either way, so
          it can't be used to enumerate node names. `agent_status` only
          tracks `online`/`offline` for now - `unreachable` (a connection
          that's open but has gone silent) needs a heartbeat timeout
          mechanism that has nothing to detect yet, since the agent side
          doesn't send heartbeats until Phase 5; tracked as a real,
          explicit gap below, not silently treated as covered. One-off
          verified end-to-end (then removed, not kept as a permanent
          test - the unit/integration tests already cover this logic in
          isolation) through the actual compiled `internal/httpapi`
          router: a real `RegisterNode` call issuing a real token against
          a real Postgres instance, dialed with a real `coder/websocket`
          client, confirming `agent_status` flips `online` then `offline`
          in the real database across connect/disconnect.
    - [x] Phase 5: Agent-side connection goroutine - dial
          `SPARKY_CENTRAL_URL`, present `SPARKY_BEARER_TOKEN`, reconnect
          with backoff on disconnect, per docs/AGENT.md Service
          Architecture Notes. Wires Phase 1's runtime backend to commands
          received over Phase 2's protocol. No real command payloads exist
          yet beyond a stub - Model profiles and Running instances (later,
          separate v0.1.0 items) are what will actually generate
          container-start commands; this phase makes the connection itself
          real, the same "logic layer ahead of its eventual caller"
          precedent already used for RBAC Phase B, the audit log, and the
          node registry.
          Done - new `agent/connection.Conn`: dial (with a 10s per-attempt
          timeout), the same hello/auth handshake internal/agentconn
          expects, a read loop, and reconnect with exponential backoff
          (1s to 30s, equal jitter, reset to 1s after any handshake that
          got accepted). Also sends a `heartbeat` envelope every 30s over
          the established connection - closing the loop this package's
          own Phase 4 Known Issues note committed to, though the
          server-side `unreachable` detection that would actually consume
          those heartbeats is still open (updated below). `dispatch`
          recognizes `heartbeat`/`error` (the only message types that
          exist today beyond `hello`/`hello_ack`) and logs anything else -
          `agent/runtime/containers.Backend` is wired in as a field ready
          for a real command type to call into, but nothing routes to it
          yet, matching the phase's stated scope. Verified end-to-end
          (ad hoc, not committed) with the real compiled `sparky-server`
          and `sparky-agent` binaries over a real TCP socket: connect,
          `agent_status` -> `online` in real Postgres, `SIGTERM` ->
          clean shutdown -> `agent_status` -> `offline`, then a second run
          with the server killed mid-connection showing real backoff
          growth (768ms, 1.2s, 2.6s, 4.4s, 15.3s) and a successful
          reconnect once the server came back.

    This top-level item stays unchecked even with all five phases done:
    its own stated scope includes CDI GPU passthrough, and that specific
    piece was never verified working (Phase 1's gap - see the 2026-08-10
    Decisions Log entry and Known Issues). As of 2026-08-19, CDI itself is
    understood to no longer be the piece that closes this item for DGX
    Spark nodes specifically - the fleet's Spark workstations ship with
    Docker, deliberately kept rather than switched to Podman (matching
    NVIDIA's own Spark workflow assumptions), so what actually needs
    validating there is Docker's native GPU passthrough mechanism
    (`DeviceRequests{Driver:"nvidia"}`, `--gpus all`), not CDI at all -
    see that date's Decisions Log entry. CDI/Podman validation itself
    still applies to this item in general (Podman remains a supported
    `runtime_backend` for non-Spark nodes) but is no longer blocked on
    Spark access - it now waits on the Dell Precision RTX 3080Ti coming
    online. Check this off once whichever piece a given real node
    actually needs is resolved, not before.
  - [x] Model profiles: single-node only; vLLM (full-residency) and llama.cpp-style (partial-offload) adapters both from the start, with `requires_full_gpu_residency` - the laptop's 32GB RAM budget makes partial offload immediately relevant, not a later nice-to-have
    - [x] Phase 1: `model_profiles` schema + `internal/db.ProfileRepository` -
          matching SCHEMA.md Model profiles, Create/FindByID/List/Update/Delete.
          `fabric_group_id` is not part of this migration, same reasoning as
          `nodes.fabric_group_id` (Fabric groups doesn't exist until v0.3.0).
          Unlike that precedent, `topology` is declared with both
          `single_node` and `clustered` values up front (cheap - it's just an
          enum, not a FK to a nonexistent table, same reasoning as
          `agent_status` shipping `unreachable` before anything produces it) -
          a `CHECK` constraint (`model_profiles_single_node_only`) is what
          actually enforces v0.1.0's single-node-only scope, rejecting any row
          where `topology <> 'single_node'` or `target_node_id IS NULL`. A
          future v0.3.0 migration relaxes that constraint once
          `fabric_group_id` exists to hold the alternative. Complete when
          covered by integration tests against a real Postgres instance,
          including that the `CHECK` constraint rejects a `clustered`
          topology and that the migration's `down` reverses cleanly.
          Done - migration `000007_create_model_profiles`, verified up and
          down against a real local Postgres instance. `engine_params` is
          `jsonb NOT NULL DEFAULT '{}'::jsonb` (not nullable - it always
          represents real launch configuration, unlike `audit_log.detail`,
          which may legitimately be absent). `Update` takes the same
          mutable fields as `Create` (name, model_ref, engine_type,
          engine_params, requires_full_gpu_residency, required_memory_gb,
          target_node_id, port) - `topology` isn't updatable in v0.1.0,
          matching the CHECK constraint. `FindByID`/`Update`/`Delete`
          return `ErrProfileNotFound` unwrapped (not `fmt.Errorf("...: %w"`),
          matching `NodeRepository.FindByID`'s style, since it's an
          expected outcome calling code compares against directly, not an
          edge case. 13 integration tests, including that the CHECK
          constraint rejects both a `clustered` topology and a null
          `target_node_id` by direct `INSERT` (bypassing the repository
          entirely, to confirm the database enforces this regardless of
          caller discipline, not just that the Go API happens to never
          construct such a row).
    - [x] Phase 2: `internal/engines` - the adapter interface and registry
          (CLAUDE.md: "engines/ - Pluggable adapters"), plus two concrete
          adapters, vLLM and llama.cpp-style (Aphrodite is v0.3.0 per this
          milestone file's own split - see the v0.3.0 section below). An
          adapter validates `engine_params` for its `engine_type` and reports
          `requires_full_gpu_residency` (`true` for vLLM, `false` for
          llama.cpp) - see SCHEMA.md Model profiles. Deliberately does not
          translate a profile into an actual launch command yet - that's the
          Model Lifecycle Orchestrator's job (ARCHITECTURE.md Component
          Breakdown), which belongs to the separate "Running instances"
          v0.1.0 item below, not this one. Pure validation logic, no
          networking or container calls - testable via unit tests against
          valid/invalid `engine_params` payloads for both adapters.
          Done - `Adapter{RequiresFullGPUResidency() bool,
          ValidateParams(json.RawMessage) error}`, a `Registry` mapping
          `db.ProfileEngineType` to its `Adapter`
          (`db.ProfileEngineAphrodite` has none, returns
          `ErrUnknownEngineType`). Each adapter validates only the
          handful of keys Sparky recognizes when present (type/range
          checks) and passes everything else through unvalidated -
          `engine_params` stays deliberately opaque beyond that, per
          SCHEMA.md. llama.cpp's recognized keys (`n_gpu_layers`,
          `ctx_size`, `threads`) were confirmed against a real
          `llama-server --help` (the same
          `ghcr.io/ggml-org/llama.cpp:server` image `agent/runtime/
          containers` was verified against), not guessed. vLLM's
          (`tensor_parallel_size`, `gpu_memory_utilization`, `dtype`,
          `quantization`, `max_model_len`) reflect well-established,
          long-stable vLLM CLI arguments but were not verified against a
          live install here - vLLM's CUDA/torch dependency chain wasn't
          practical to install in this environment - an honest
          confidence gap between the two adapters, not glossed over.
    - [x] Phase 3: `internal/profiles.Service` - RBAC-gated (new
          `rbac.CanManageProfiles`: PowerDev, Admin, or SuperAdmin: see
          CLAUDE.md Frontend Conventions, Model profiles' sidebar tier
          "PowerDev create" - no permission-override path, same precedent as
          `CanManageNodes`) CRUD orchestration: validate params via Phase 2's
          adapter registry, confirm `target_node_id` refers to a real node
          (`internal/nodes`), persist via Phase 1, audit every create/update/
          delete. No HTTP handler yet, same precedent as the node registry
          and RBAC Phase B. Complete when covered by unit tests against fakes
          for the repository, adapter registry, node lookup, and audit
          dependencies, exercising RBAC denial, adapter validation failure,
          and the happy path for both engine types.
          Done - `CreateProfile`/`UpdateProfile`/`DeleteProfile`, all
          RBAC-gated the same way. `RequiresFullGPUResidency` is
          deliberately absent from `profiles.Fields` (the input struct) -
          it's derived from the resolved adapter, not caller-supplied,
          so it can never disagree with `EngineType`. A shared `resolve`
          step (field validation, adapter lookup + `ValidateParams`,
          target-node existence check) backs both Create and Update,
          since the same checks apply either way. `UpdateProfile`/
          `DeleteProfile` propagate `db.ErrProfileNotFound` unwrapped,
          matching `ProfileRepository`'s own style. 18 unit tests against
          fakes, including one using the real `engines.Registry` (not a
          fake) for both vLLM and llama.cpp end to end through the
          service, per this phase's own completion bar.

    All three phases done - checking off the top-level "Model profiles"
    item above. Unlike the agent runtime/WebSocket item, there's no
    similar functional gap blocking this: the vLLM adapter's parameter
    validation wasn't verified against a live install (Phase 2's honest
    confidence-level note), but that's a depth-of-verification caveat on
    a working adapter, not a missing capability the checklist item
    actually claims.
  - [x] Model transfers: Hugging Face download only (no peer replication yet)
    - [x] Phase 1: `model_transfers` + `node_model_inventory` schema and
          repositories - matching SCHEMA.md Model transfers and Node model
          inventory. `source_type`/`source_node_id` gets the same CHECK
          pairing as `nodes.container_runtime`/`node_type`
          (`source_node_id` required when and only when `source_type =
          'peer_node'`) - a real invariant worth enforcing at the database
          level even though nothing produces `peer_node` yet (that's
          v0.3.0's rsync work); `requested_by` is nullable, same reasoning
          as `nodes.registered_by` (the break-glass SuperAdmin can initiate
          a transfer too). `node_model_inventory` has no separate `id` -
          SCHEMA.md doesn't list one, so `(node_id, model_ref)` is the
          natural composite primary key, and the repository upserts on it
          rather than inserting a new row per transfer. Complete when
          covered by integration tests against a real Postgres instance,
          including that the CHECK constraint rejects both pairing
          violations and that both migrations' `down` reverse cleanly.
          Done - migrations 000008/000009, `internal/db/transfers.go`
          (`ModelTransferRepository`: `Create`, `FindByID`,
          `UpdateProgress`, `SetStatus`, `ListByDestNode`) and
          `internal/db/node_model_inventory.go`
          (`NodeModelInventoryRepository`: `Upsert`, `Get`, `ListByNode`).
          `SetStatus` stamps `completed_at` only for the three terminal
          statuses. 13 new integration tests, including both directions of
          the CHECK constraint violation and that `Upsert` replaces rather
          than duplicates a `(node_id, model_ref)` row. SCHEMA.md's Model
          transfers table updated in the same change to mark
          `requested_by` nullable, matching what this phase actually
          built.
    - [x] Phase 2: Protocol extension + dispatch capability -
          `internal/agentproto` gains `TypeStartTransfer` (central -> agent:
          transfer ID, model ref) and `TypeTransferProgress` (agent ->
          central: bytes transferred/total, status, error message).
          `internal/agentconn`'s `Registry` gains its first real send
          capability (`Send(nodeID, envelope) error`) - up to now it has
          only tracked which node owns which connection (Phase 4 of the
          agent runtime work), never actually written to one. `Handler`
          gains a pluggable `OnMessage` callback for message types it
          doesn't handle internally (hello/heartbeat/error stay internal),
          so this package stays generic - it does not need to know
          anything about transfers specifically, matching ARCHITECTURE.md's
          framing of it as the only component that speaks the agent
          protocol, not a place for feature-specific logic. Pure
          types/plumbing, testable the same way Phase 2 and Phase 4 of the
          agent runtime work were - real `coder/websocket` test
          connections, no actual download involved.
          Done - `TransferProgress.Status` is a plain string, not
          `db.TransferStatus`, since `agentproto` has no dependency on
          `internal/db` (it's shared by both binaries, and
          `sparky-agent` has no database access at all).
          `Registry.Send` only holds its mutex for the map lookup, not
          the network write - `coder/websocket` supports concurrent
          writes on one connection (confirmed against its own doc
          comments and `AGENTS.md`, not assumed), and holding the lock
          across a write would block every other node's `Send`/
          `Register`/`Unregister` on it. `NewHandler` takes the new
          `OnMessageFunc` as a required (but nil-able) parameter, same
          as its other dependencies - `cmd/sparky-server` currently
          passes `nil`, since nothing dispatches a real command until
          Phase 3+ exists. `readLoop` now decodes every message instead
          of discarding it unread; `hello`/`hello_ack`/`heartbeat` stay
          silently internal, `error` is logged, everything else goes to
          `onMessage`.
    - [x] Phase 3: Agent-side Transfer Executor (`agent/transfer`) - a
          native Go Hugging Face downloader, no external tool dependency
          (no Python/`huggingface_hub`, no `git`/`git-lfs`) - see this
          date's Decisions Log entry for why, and for the real HF Hub API
          behavior this was verified against (not assumed) before writing
          it: `GET /api/models/{repo}` lists files (`siblings`, no sizes),
          and `GET /{repo}/resolve/{revision}/{file}` - Go's `net/http`
          follows the redirect automatically - lands on a response with a
          real `Content-Length` and `Accept-Ranges: bytes`, confirmed
          against a real Hugging Face repo. v0.1.0 downloads every file in
          the repo's default revision - correct for a vLLM/full-residency
          model (which needs the whole HF Transformers-format directory
          anyway) but wasteful for a multi-quantization GGUF repo (only one
          `.gguf` file is actually needed) - a known, deliberate
          simplification, not silently assumed to be fine. Wired into
          `agent/connection.Conn`'s dispatch on `TypeStartTransfer`: one
          goroutine per active transfer, per docs/AGENT.md Service
          Architecture Notes, pushing `TypeTransferProgress` back
          periodically via Phase 2's plumbing. Complete when covered by
          unit tests against a local HTTP test server standing in for the
          Hugging Face API (for deterministic behavior - progress
          reporting, resume-via-Range, error handling), plus one real,
          ad hoc download against an actual small public Hugging Face repo
          verified manually, matching this project's empirical-verification
          discipline.
          Done - re-verified the real API shapes above against
          `Qwen/Qwen2.5-0.5B-Instruct-GGUF` before writing any code, plus
          one new finding neither PLANNING.md nor its Decisions Log had
          previously recorded: a small, non-LFS file served directly from
          `huggingface.co` (e.g. `LICENSE`) advertises `Accept-Ranges:
          bytes` but silently ignores a `Range` header and returns `200`
          with the full body anyway - only large LFS-tracked files
          (redirected to a CDN) actually honor it with a real `206`. A
          resumed request that comes back `200` is therefore treated as
          "the server is sending the whole file, start over," not
          appended to blindly - see the new Decisions Log entry.
          `agent/transfer.Executor` HEAD-requests every file's size up
          front (so `BytesTotal` is accurate from the first progress
          call, not discovered file by file) and reports progress
          throttled by a byte threshold (4 MiB default), not wall-clock
          time, so tests stay deterministic without a sleep-based poll.
          `Conn` gained a `sync.WaitGroup` (`transferWG`) around the
          goroutine `dispatch` spawns on `TypeStartTransfer`, and `Run`
          now waits on it before returning - the graceful-shutdown
          behavior docs/AGENT.md already documented but nothing built
          until this phase. 9 new unit tests in `agent/transfer` (full
          download, periodic progress, real resume, a server that ignores
          Range, skip-if-complete, list/download error handling, a
          canceled context, a nested file path) plus 2 new tests in
          `agent/connection` (`TypeStartTransfer` dispatch delivering
          `TypeTransferProgress` back over the connection, and `Run`
          provably blocking on an in-flight transfer until it finishes).
          Manually verified end to end against the real Hugging Face Hub
          (`hf-internal-testing/tiny-random-bert`, ~27 MB, 10 files
          including one nested path): full download landed byte-correct
          files; a re-run skipped every file (no GET calls, only HEAD);
          truncating the largest file and re-running resumed and produced
          output `md5sum`-identical to a fresh independent download.
    - [x] Phase 4: `internal/transfers.Service` - RBAC-gated with the
          existing `rbac.CanManageModelStore` (no new RBAC function needed:
          CLAUDE.md's sidebar tier note, "Transfers... Admin+grant
          initiate", already matches `CanManageModelStore`'s exact shape -
          Admin/SuperAdmin implicit, PowerDev only with the
          `manage_model_store` override). `InitiateTransfer` confirms the
          destination node has a live connection (Phase 2's `Registry`),
          creates the `model_transfers` row (`queued`), and dispatches
          `TypeStartTransfer`. A handler registered via Phase 2's
          `OnMessage` receives `TypeTransferProgress` and updates
          `bytes_transferred`/`status`, upserting `node_model_inventory` on
          completion. No HTTP handler yet, same precedent as the node
          registry and Model profiles. Complete when covered by unit tests
          against fakes for the repository, registry/dispatch, and audit
          dependencies, exercising RBAC denial, an offline destination
          node, and the happy path through to a completed transfer.
          Done - `Service.canManageModelStore` resolves
          `CanManageModelStore`'s `hasOverride` argument itself, querying
          `PermissionOverrideRepository.Get` only when actor is PowerDev
          (Admin/SuperAdmin already have the capability implicitly, and no
          other tier can have it regardless of `hasOverride`, so there is
          no reason to hit the overrides table for them).
          `InitiateTransfer` checks `Registry.Connected` and returns the
          new `ErrDestNodeOffline` before ever calling `Create` - an
          unreachable destination never leaves behind a queued transfer
          nothing will ever pick up, matching this phase's stated
          ordering. v0.1.0 only ever creates a `TransferSourceInternet`
          row (`InitiateTransferParams` has no source-node field), per
          this milestone item's "no peer replication yet" scope.
          `HandleTransferProgress` is `Service`'s `agentconn.OnMessageFunc`
          - it takes `nodeID` from the authenticated connection itself,
          not a value out of the transfer row, and only upserts
          `node_model_inventory` (`InventoryStatusPresent`) once status is
          `completed`, looking up the transfer's `model_ref` via
          `FindByID` since `TransferProgress`'s wire payload doesn't carry
          it. As an `OnMessageFunc`, it has no return value to propagate
          an error through, so it logs failures instead, the same
          `*log.Logger` dependency shape as `agentconn.Handler`'s own.
          17 unit tests against fakes, covering RBAC denial (including the
          PowerDev-with/without-override split), invalid params, an
          offline destination node, `Create`/`Send`/audit failures each
          left unrolled-back per this codebase's established precedent
          (`rbac.Service.ElevateTier`), and `HandleTransferProgress`'s
          progress/status/completion/failure/malformed-payload/
          wrong-message-type paths. `go test -race` clean.

    All four phases done - checking off the top-level "Model transfers"
    item above.
  - [x] Running instances: single-node load/unload
        Done - migration `000010_create_running_instances` creates the
        `running_instances` table per SCHEMA.md; `running_instance_nodes`,
        Green/Blue/Red eligibility, and reduced-capacity launches are all
        v0.3.0 clustering scope and do not exist yet (2026-08-12 Decisions
        Log). `internal/db.RunningInstanceRepository` covers Create,
        FindByID, FindActiveByProfileID (the non-terminal-status lookup
        `LoadInstance` uses to refuse a second concurrent load for the
        same profile), and SetStatus (COALESCE-preserves `actual_port`
        across a status transition that has nothing new to report, e.g.
        running -> stopping).

        `internal/engines.Adapter` gained `BuildLaunchSpec(params)
        (LaunchSpec, error)` - both adapters now translate their
        recognized `engine_params` keys into image + command-line flags
        (`llamaCPPImage` is the same `ghcr.io/ggml-org/llama.cpp:server`
        image already verified serving real inference; `vllmImage` is
        `vllm/vllm-openai:latest`, unverified against a live install, same
        honest gap as `vllmParams` already carried). Deliberately excludes
        `--model`/`--port` - see the 2026-08-12 Decisions Log entry on the
        server/agent split.

        `agentproto` gained `TypeLoadInstance`/`TypeUnloadInstance`
        (central -> agent) and `TypeInstanceResult` (agent -> central,
        `running`/`failed`/`stopped`). `agent/connection.Conn.dispatch`
        gained matching cases, following `TypeStartTransfer`'s goroutine-
        per-command pattern with its own `instanceWG` (separate from
        `transferWG` - unrelated operations, no reason to block each
        other's shutdown wait). `resolveModelPath` locates a model already
        on local storage - the whole directory for a full-GPU-residency
        engine, a single `.gguf` file for a partial-offload one (see this
        pass's new Known Issues row for the multi-quantization gap that
        creates). `agent/runtime/containers.Spec` gained `Cmd`/`Port`/
        `Mounts` fields (previously only `Image`/`Name`/`Env`/`CDIDevices`
        existed - nothing had needed them before now, per the 2026-08-11
        manual-fallback-check Decisions Log entry); `StartContainer` wires
        `Port` into `ExposedPorts`/`PortBindings` (host and container
        always the same port number - SCHEMA.md's `actual_port` has no
        separate host/container pair to reconcile) and `Mounts` into
        `HostConfig.Binds`, mounting the agent's whole model storage root
        read-only at the identical path inside the container, so a
        `--model` path resolved against the host needs no translation.
        `InstanceContainerName` (`sparky-instance-{id}`) is the
        deterministic name both load and unload key off of - see the
        2026-08-12 Decisions Log entry on why no `container_id` column
        exists.

        `rbac.CanLaunchInstances` (Developer, PowerDev, Admin, or
        SuperAdmin) matches CLAUDE.md's already-documented sidebar tier
        note ("Developer launch") - deliberately a lower bar than
        `CanManageProfiles`, since a Developer may launch a profile
        someone else created but not edit it. One function guards both
        load and unload, same reasoning as `CanManageModelStore` guarding
        both download and delete.

        `internal/lifecycle.Service` (the Model Lifecycle Orchestrator)
        ties it together: `LoadInstance` checks the rule, confirms no
        active instance already exists for the profile
        (`ErrAlreadyRunning`) and the target node is connected
        (`ErrTargetNodeOffline`) before ever persisting a row, resolves
        the engine adapter's `LaunchSpec`, creates the `running_instances`
        row, dispatches `TypeLoadInstance`, and audits (`loaded_model` -
        SCHEMA.md's own audit log example). `UnloadInstance` requires the
        instance to currently be `running` (`ErrInstanceNotRunning`),
        transitions it to `stopping`, dispatches `TypeUnloadInstance`, and
        audits (`unloaded_model`). `HandleInstanceResult` is `Service`'s
        `agentconn.OnMessageFunc` for `TypeInstanceResult`, updating
        `running_instances` status/`actual_port`/`error_message` from
        whatever the agent actually reports. No HTTP handler yet, same
        precedent as the node registry, Model profiles, and Model
        transfers.

        Verified with real integration tests against Postgres (migration
        up/down/up cycle, `internal/db`) and unit tests against fakes for
        `internal/engines`, `agent/runtime/containers`,
        `agent/connection` (including a real in-process WebSocket
        round-trip through `httptest`, and a shutdown-wait test for the
        new `instanceWG`), `internal/rbac`, and `internal/lifecycle`.
        `go test -race` clean across every touched package.
  - [x] Metrics: live telemetry collection and dashboard (no historical retention yet)
        Done, ingestion only - "and dashboard" in this item's own name is
        the eventual consumer of this data, not something built here; the
        actual UI/SSE wiring belongs to the separate, still-unstarted
        "Dashboard UI" item directly below, matching ARCHITECTURE.md's own
        component split (Metrics Ingestion & Retention is distinct from
        HTTP/API + Dashboard). Retention/downsampling and NFS/S3 export
        are also out of scope here - both are the separate v0.4.0
        Historical metrics milestone, and this item's own name says "no
        historical retention yet".

        `agent/telemetry.Collector` (new package, ARCHITECTURE.md's
        Telemetry Collector component) reads `nvidia-smi` (aggregated
        across however many GPUs it reports - averaged utilization,
        summed memory, matching Nodes' existing single `gpu_memory_gb`
        scalar per node; untested against a real multi-GPU node, an
        honest gap, not empirically verified, same standard as the vLLM
        adapter's launch spec) and `/proc/stat`/`/proc/meminfo` directly,
        confirmed against this dev machine's real files, not assumed. CPU
        utilization is a stateful delta between successive `Read` calls
        (a cumulative counter, not an instantaneous value) - the first
        reading after agent startup is always 0, with no prior sample to
        diff against.

        `agentproto` gained `TypeTelemetry` (agent -> central, unprompted
        - the central app never requests a reading) and its `Telemetry`
        payload; `RecordedAt` is the agent's own timestamp, the same
        trust level already extended to `Heartbeat.SentAt`. Migration
        `000011_create_metrics` creates the `metrics` table per
        SCHEMA.md - no separate `id` column, `(node_id, recorded_at)` is
        the composite primary key, same reasoning as
        `node_model_inventory`. `internal/db.MetricsRepository` is
        write-only for now, same precedent as `AuditRepository` - nothing
        yet reads metrics back. `RunningInstanceRepository` gained
        `FindActiveByNode` (status = `running` specifically, narrower
        than `FindActiveByProfileID`'s starting/running/stopping) so
        ingestion can resolve `running_instance_id` server-side - the
        agent has no reason to track its own Running instance state, so
        it isn't asked to.

        `agent/connection.Conn` gained a telemetry goroutine (own ticker,
        `Config.TelemetryPollInterval` - `SPARKY_TELEMETRY_POLL_INTERVAL`,
        parsed and validated fail-fast by `cmd/sparky-agent`, per the
        existing config precedent) alongside the existing heartbeat
        goroutine - "does not wait on the command loop" per docs/AGENT.md
        Service Architecture Notes. A zero/negative interval is guarded
        against inside `sendTelemetry` itself (logs and disables
        telemetry for that connection) rather than trusted blindly from
        config, since `time.NewTicker` panics on one and an unrecovered
        goroutine panic would take the whole agent process down over what
        should only ever disable one feature.

        `internal/metrics.Service.HandleTelemetry` is the
        `agentconn.OnMessageFunc` that persists an incoming reading -
        unlike `internal/transfers.Service`/`internal/lifecycle.Service`,
        there is no RBAC check or audit record, since a telemetry push is
        agent-initiated observational data, not a human actor's
        state-changing action (SCHEMA.md Audit log's own examples are all
        administrative actions on domain objects). A `FindActiveByNode`
        lookup failure (not "not found," an actual infrastructure error)
        does not drop the reading - it persists with a nil
        `running_instance_id` rather than losing a data point over a
        correlation lookup's own trouble. No HTTP handler yet, same
        precedent as every other v0.1.0 service so far.

        Verified with real integration tests against Postgres (including
        the migration's up/down/up cycle) and unit tests against fakes/
        real `/proc` fixtures across every touched package; `go test
        -race` clean.
  - [x] Dashboard UI (htmx), sidebar nav, Read-only through Admin views
    - [x] Phase 1: base layout/sidebar shell, session-gated routing, and
          three working read-only pages (Dashboard overview, Nodes,
          Model profiles) - establishing the htmx/template/handler
          pattern end to end, per the user's chosen scope (shell + core
          read views first, remaining sections as later phases, same
          phased-delivery precedent as Model transfers/Model profiles).
          No write/action forms yet (no launch/create/edit routes exist)
          and no HTML login page - see this phase's Known Issues rows.
          Complete when the compiled binary, driven with real HTTP
          requests against a real Postgres instance, serves all three
          pages with real data and correctly gates them behind a session.
          Done - new `web` package (`web.FS`, `//go:embed
          templates static`) holds `web/templates/layouts/base.html`
          (sidebar + main pane, per CLAUDE.md Frontend Conventions),
          `web/templates/pages/{dashboard,nodes,profiles}.html`, and
          `web/static/{css/main.css,js/htmx.min.js}` - htmx 2.0.10
          vendored (not CDN-loaded, matching the single-binary
          `embed.FS` deployment story), plain CSS as CLAUDE.md's Tech
          Stack table already defaulted to.
          `internal/httpapi.loadPageTemplates` parses each page together
          with the base layout into its *own* isolated
          `*template.Template` (base+one-page per entry, not one
          combined `ParseGlob`) - every page defines a block also named
          `"content"`, so parsing them all into one shared template set
          would make the last-parsed page's content block silently win
          for every page. `render` picks `"base"` (full document) or
          `"content"` (just the inner block) depending on whether the
          request carries htmx's own `HX-Request` header - one page
          template serves both the full-page load and the
          `hx-get`/`hx-target="#main-content"` partial swap, no
          duplicate markup between a `pages/` and `partials/` file for
          content that's identical either way.
          `internal/nodes.Service`/`internal/profiles.Service`/
          `internal/lifecycle.Service` each gained a `List*` method
          (`ListNodes`/`ListProfiles`/`ListInstances`) - unguarded by
          RBAC, since viewing is available at the lowest tier
          (CLAUDE.md Frontend Conventions) and read/view actions are
          never audited (ARCHITECTURE.md Audit Log). `httpapi.New` now
          also takes `nodeLister`/`profileLister`/`instanceLister`
          (narrow interfaces over those three `List*` methods) and a
          `*log.Logger`, and returns `(*API, error)` - a template parse
          failure is a build-time bug, caught at startup rather than
          surfacing as a broken page on first request. This is also the
          first time `internal/nodes.Service`, `internal/profiles.Service`,
          and `internal/lifecycle.Service` are wired into
          `cmd/sparky-server/main.go` at all - every prior phase that
          built one left it unwired pending exactly this. `RequireSession`
          (defined back in the AD/LDAP auth work, unused until now) gates
          `/dashboard`, `/nodes`, `/profiles`; `/`, redirecting to
          `/dashboard`, and `/static/*` stay public.
          `RunningInstanceRepository` gained `List` (Dashboard's fleet
          summary needed one; nothing had before). Verified two ways: unit
          tests against fakes for every new handler (full page vs. htmx
          partial, RBAC/session gating, list-failure handling, target-node
          name resolution), and a genuine end-to-end pass through the
          actual compiled `sparky-server` binary - real Postgres, a real
          `set-superadmin-password` run over a real pty, a real
          `POST /login/break-glass`, then `curl`+cookiejar against
          `/`, `/dashboard`, `/nodes`, `/profiles`, an `HX-Request: true`
          partial fetch, both static assets, and an unauthenticated
          request confirming the existing JSON 401 - not just asserted,
          actually run. No visual/browser check was possible in this
          environment (no display) - see this phase's Known Issues row.
    - [x] Phase 2: a real HTML login page and a logout control - the
          first slice of "Phase 2 and beyond," scoped down from that
          whole bundle the same way Phase 1 was scoped down from the
          full 8-section dashboard (confirmed with the user rather than
          assumed - see this date's Decisions Log entry). Complete when
          the compiled binary, driven with real HTTP requests against a
          real Postgres instance, serves a real login form, authenticates
          through it, and a logout control actually clears the session.
          Done - `GET /login` serves `web/templates/pages/login.html`, a
          standalone document (no sidebar - there's no session yet to
          show one for), parsed on its own rather than with
          `base.html` per `loadPageTemplates`' existing per-page-isolation
          reasoning. `POST /login` now serves two callers at the same URL:
          the existing JSON contract, unchanged, and the login page's own
          `application/x-www-form-urlencoded` submission
          (`isFormRequest`/`handleLoginFormSubmit` in the new
          `login_page.go`) - branching on Content-Type within one handler,
          not a separate endpoint, since (unlike break-glass vs AD) this
          is the same identity source and flow, just two response
          formats. A failed form submission re-renders the login page
          in place with an error message rather than redirecting back to
          `GET /login`, since no flash-message/session mechanism exists
          to carry an error across a redirect. `GET /login` redirects an
          already-authenticated request straight to `/dashboard`. The
          sidebar (`base.html`) gains a `Logout` control, `hx-post`ing to
          `/logout`; `handleLogout` now also sets `HX-Redirect: /login`
          (inert for a plain API caller, read by htmx to drive a full
          client-side navigation to the login page on success).
          `RequireSession`'s unauthenticated response is deliberately
          left as its existing JSON 401, not changed to redirect to
          `/login` - an htmx partial (`HX-Request`) fetch following a
          redirect would swap the login page's full standalone document
          into `#main-content`, which is broken - see this phase's Known
          Issues row. Verified two ways: 8 new unit tests (form rendering,
          already-authenticated redirect, successful submission setting
          the cookie and redirecting, each failure mode re-rendering with
          its error message, the JSON contract unaffected, logout's
          `HX-Redirect` header) and a genuine end-to-end pass through the
          actual compiled `sparky-server` binary - real Postgres, a real
          `set-superadmin-password` run over a real pty, then `curl`
          (no cookiejar needed - manual `-b`/`-c` cookie-file handling)
          through: the unauthenticated form, a failed submission against
          a real (dial-failing, since no real AD server exists in this
          environment) LDAP identity provider, a real
          `POST /login/break-glass` session, the already-authenticated
          `/login` redirect, the sidebar's real logout control markup,
          `POST /logout` clearing the cookie and setting `HX-Redirect`,
          and a post-logout request actually getting 401 again. Neither
          CSRF protection nor auth-endpoint rate limiting exist anywhere
          in this app yet, despite CLAUDE.md's Security Considerations
          calling for both - both are pre-existing, app-wide gaps
          spanning every POST route already built, not something specific
          to this page, so neither was added here; see this phase's Known
          Issues rows.
    - [x] Phase 3: the Transfers sidebar section as a fourth read-only
          page, following Phase 1's exact pattern - the first slice of
          "Phase 3 and beyond," scoped down the same way Phase 2 was
          (confirmed with the user via an explicit multi-option choice -
          see this date's Decisions Log entry). Complete when the
          compiled binary, driven with real HTTP requests against a real
          Postgres instance, serves a real Transfers page with real
          data, gated the same way Nodes/Model profiles already are.
          Done - `db.ModelTransferRepository` gained `List` (every
          transfer across every node, most recently requested first -
          distinct from the existing `ListByDestNode`'s per-node view);
          `internal/transfers.Service` gained `ListTransfers`, unguarded
          by RBAC like every other `List*` method Phase 1 added. New
          `internal/httpapi/transfers.go` resolves each transfer's
          `dest_node_id` to a node name the same way `handleModelProfiles`
          already resolves `target_node_id`, and formats
          `bytes_transferred`/`bytes_total` as simple `"N.N MB / N.N MB"`
          text - no smart unit-scaling, matching nodes.html's own
          `{{.GPUMemoryGB}} GB` precedent of plain, minimal formatting
          over a general-purpose byte-formatting helper. New CSS status
          classes for `queued`/`transferring`/`completed`/`cancelled`
          (reusing existing color tokens - grey/amber/green/grey;
          `failed` already existed). This is also the first time
          `internal/transfers.Service` is constructed in
          `cmd/sparky-server/main.go` at all - Model transfers Phase 4
          built it but never wired it in, since nothing had an
          HTTP-facing caller for it yet. `HandleTransferProgress` is
          deliberately still not wired as `agentconn`'s `onMessage`
          callback - `ListTransfers` is a pure read path that doesn't
          need it, and combining it with `HandleInstanceResult`/
          `HandleTelemetry` is its own explicitly-declined-for-now
          option (OnMessage dispatcher consolidation), not a side effect
          of this one. Verified two ways: new unit tests (dest-node-name
          resolution, empty state, list-failure handling, unauthenticated
          gating) plus integration tests for `ModelTransferRepository.List`
          against a real Postgres instance, and a genuine end-to-end pass
          through the actual compiled `sparky-server` binary - a real
          node and transfer row inserted directly via SQL (no write path
          exists yet to create one through the app itself), then
          `curl` confirming the full page renders the model ref, resolved
          node name, status badge, and formatted progress; the `HX-Request`
          partial correctly omits the sidebar; and the sidebar's own
          `Transfers` link renders correctly from another authenticated
          page.
    - [x] Phase 4: the Audit log sidebar section as a fifth read-only
          page - the first slice of "Phase 4 and beyond," scoped down
          the same way Phases 2 and 3 were (confirmed with the user via
          an explicit multi-option choice - see this date's Decisions
          Log entry). Unlike the four prior read-only pages, Audit log's
          sidebar tier floor is Admin, not Read-only (CLAUDE.md Frontend
          Conventions), so this phase is also the first Dashboard UI
          page needing a real RBAC check, not just a session check.
          Complete when the compiled binary, driven with real HTTP
          requests against a real Postgres instance, serves a real Audit
          log page gated by actual tier, not just session presence.
          Done - `rbac.CanViewAuditLog` (Admin/SuperAdmin only, no
          override path, same shape as `CanManageNodes`).
          `db.AuditRepository` gained `List` (most recently created
          first - the `created_at` index already existed for exactly
          this query, added back when `audit_log` was first migrated).
          `db.UserRepository` gained `List` too, ordered by display
          name - the future Users & permissions page's roster, and in
          the meantime this page's source for resolving each record's
          `actor_id` to a display name (the by-now-familiar
          map-of-names pattern from Model profiles/Transfers, applied to
          users instead of nodes). `audit.Recorder` (renamed internal
          `writer` dependency to `store`, since it now covers both the
          append and list paths to `audit_log`) gained `List(ctx, actor
          rbac.Actor)`, checking `CanViewAuditLog` and returning the
          existing `rbac.ErrNotPermitted` internally - the RBAC decision
          lives in the Service-layer method itself, not only at the HTTP
          layer, matching `transfers.Service.InitiateTransfer`'s own
          internal-check precedent, so the guarantee travels with the
          method regardless of caller. New `internal/httpapi/audit.go`
          resolves the viewer's own tier via a new `actorFromIdentity`
          helper (the session cookie deliberately carries no tier - see
          `internal/session`'s own doc comment - so every RBAC-gated
          handler resolves it fresh via `FindByID`), and maps
          `rbac.ErrNotPermitted` to a 403. The sidebar's `Audit log` link
          is shown unconditionally to every authenticated viewer, same
          as every other nav link - a non-Admin who clicks it gets a
          JSON 403, not a friendlier redirect or a hidden link; see this
          phase's Known Issues row for why that gap was deliberately not
          closed here. Verified two ways: new unit tests (RBAC
          permit/deny in `internal/rbac` and `internal/audit`, actor-name
          resolution/empty-state/list-failure/forbidden/unauthenticated
          handling in `internal/httpapi`) plus integration tests for
          `AuditRepository.List`/`UserRepository.List` against a real
          Postgres instance, and a genuine end-to-end pass through the
          actual compiled `sparky-server` binary - a real Admin user, a
          real Developer (non-Admin) user, and a real audit record
          inserted directly via SQL (no write path exists yet to
          produce a session for either user through the app itself, so
          a session cookie was signed directly via `internal/session`
          with the running process's own `SESSION_SECRET`), confirming
          the Admin session gets a real 200 with the record's action and
          resolved actor name, the Developer session gets a real 403,
          the break-glass SuperAdmin session gets 200 without needing a
          tier lookup at all, an unauthenticated request gets 401, and
          the `HX-Request` partial correctly omits the sidebar.
    - [x] Phase 5: the Users & permissions sidebar section as a sixth
          read-only page - the first slice of "Phase 5 and beyond", scoped
          down the same way Phases 2-4 were (confirmed with the user via
          an explicit multi-option choice - see this date's Decisions Log
          entry). Same Admin sidebar floor as Audit log, so the second
          Dashboard UI page needing a real RBAC check, not just a session
          check. Complete when the compiled binary, driven with real HTTP
          requests against a real Postgres instance, serves a real roster
          gated by actual tier, not just session presence. Done -
          `rbac.CanViewUsers` (Admin/SuperAdmin only, no override path,
          same shape as `CanViewAuditLog`). Unlike Audit log, whose RBAC
          check lives in `internal/audit.Recorder.List`, this page's full
          roster is exposed (not just an already-permitted record's
          `actor_id` resolved to a name), so the check lives in
          `rbac.Service.ListUsers` instead - `rbac.Service` already wraps
          `UserRepository` via its `userStore` interface (gained `List`)
          for `ElevateTier`, so this is the natural home rather than a new
          package. `rbac.Service` is wired into `cmd/sparky-server/main.go`
          for the first time this phase - `ElevateTier` itself still has
          no HTTP caller, since no write/action forms exist yet. New
          `internal/httpapi/users.go` resolves the viewer's own tier via
          the existing `actorFromIdentity` helper (shared with Audit log)
          and maps `rbac.ErrNotPermitted` to a 403; each row's
          `elevated_by` resolves to a display name via the same
          map-of-names pattern already used for actor names on Audit log
          and node names on Model profiles/Transfers - built from the
          roster response itself, not a second query. Verified two ways:
          new unit tests (RBAC permit/deny in `internal/rbac`,
          elevated-by-name resolution/empty-state/list-failure/
          forbidden/unauthenticated/HX-Request handling in
          `internal/httpapi`) plus a genuine end-to-end pass through the
          actual compiled `sparky-server` binary against a real Postgres
          instance - a real Admin user, a real Developer (non-Admin) user
          with `elevated_by`/`elevated_at` set to the Admin, and the
          break-glass SuperAdmin, following the same session-cookie-signed-
          out-of-band approach Phase 4 established (no write path exists
          yet to produce a session through the app itself) - confirming
          the Admin session gets a real 200 with both users and the
          elevator's name resolved, the Developer session gets a real 403,
          the SuperAdmin session gets 200 without a tier lookup, an
          unauthenticated request gets 401, and the `HX-Request` partial
          correctly omits the sidebar.
    - [x] Phase 6: the Settings sidebar section as a seventh read-only
          page - the first slice of "Phase 6 and beyond", scoped down the
          same way Phases 2-5 were (confirmed with the user via an
          explicit multi-option choice - see this date's Decisions Log
          entry). Same Admin sidebar floor as Audit log and Users &
          permissions. Complete when the compiled binary, driven with
          real HTTP requests against a real Postgres instance, serves the
          two singleton config rows (Metrics export config, Audit
          settings) gated by actual tier. Done - this phase discovered
          neither singleton table SCHEMA.md already documented
          (`metrics_export_config`, `audit_settings`) had ever been
          migrated; building the page required creating both first.
          Migrations 000012/000013 seed exactly one row each at creation
          time (`id boolean PRIMARY KEY DEFAULT true` plus a `CHECK (id)`
          singleton constraint, same pattern as `break_glass_credential`)
          rather than leaving them absent until first configured - unlike
          the break-glass credential, there is no real "not configured
          yet" state to represent for a setting the app reads on every
          page load. `audit_settings.retention_months` had no default
          decided anywhere before this phase (unlike
          `forwarding_protocol`, whose `syslog` default SCHEMA.md already
          stated) - confirmed with the user: 12 months, a middle value
          between the Metrics table's own 6-month raw-resolution window
          and this column's 24-month ceiling, which is now enforced with
          a CHECK constraint rather than left as an application-level-only
          convention. `rbac.CanViewSettings` (Admin/SuperAdmin only, no
          override path, same shape as `CanViewAuditLog`/`CanViewUsers`,
          but a distinct function rather than reusing either - three
          capabilities that happen to share a tier floor today, not one).
          Neither singleton row belongs to an existing Service's domain
          (`internal/metrics.Service` is scoped to telemetry ingestion
          only; `internal/audit.Recorder` is scoped to `audit_log`, not
          the separate `audit_settings` table), so this phase adds a new
          `internal/settings` package - `Service.Get` checks
          `CanViewSettings` and returns both rows as plain `*db` types
          (not a wrapping struct), so `internal/httpapi` doesn't need to
          import the new package at all, matching how
          `auditLister`/`transferLister`/`userRoster` are already defined
          there against `db` types alone. New `internal/httpapi/settings.go`
          reuses `actorFromIdentity` and resolves each row's `updated_by`
          via a single `FindByID` lookup rather than the audit/users pages'
          list-and-map pattern, since at most two IDs ever need resolving
          here. SCHEMA.md updated in this same change: both tables'
          `updated_by` notes corrected to nullable (the SuperAdmin case,
          same reasoning as Nodes' `registered_by`), and both tables'
          seeded-default behavior documented. Verified two ways: new unit
          tests (`rbac.CanViewSettings`'s tier matrix,
          `settings.Service.Get` permit/deny/store-failure,
          `internal/httpapi` handler tests covering updated-by-name
          resolution, empty-state placeholders, forbidden, unauthenticated,
          HX-Request partial), new `MetricsExportConfigRepository`/
          `AuditSettingsRepository` integration tests confirming the
          migrations' seeded rows against a real Postgres instance
          (including a full down/up migration round-trip), and a genuine
          end-to-end pass through the actual compiled `sparky-server`
          binary - a real Admin user, a real Developer (non-Admin) user,
          the break-glass SuperAdmin, and both config rows updated
          directly via SQL to non-default values (backend `nfs`,
          forwarding to a GELF host with TLS) to confirm the page reflects
          real data, not just the seeded defaults.
    - [x] Phase 7: the Metrics sidebar section as the eighth and final
          sidebar page - the first slice of "Phase 7 and beyond", scoped
          down the same way Phases 2-6 were (confirmed with the user via
          an explicit multi-option choice - see this date's Decisions Log
          entry). Unlike every prior read-only page, this one's floor is
          Read-only (CLAUDE.md Frontend Conventions, Metrics' sidebar
          tier), same as Dashboard/Nodes/Model profiles/Transfers - no
          RBAC check, only `RequireSession`. Complete when the compiled
          binary, driven with real HTTP requests against a real Postgres
          instance, serves both a per-node latest-reading table and a
          GPU-utilization chart backed by real telemetry rows. Done -
          `internal/db/metrics.go` (previously write-only, per its own
          prior doc comment - "nothing yet reads metrics back") gained
          `LatestByNode` (`SELECT DISTINCT ON (node_id) ... ORDER BY
          node_id, recorded_at DESC`, one row per node) and `Recent`
          (most recent `recentMetricsLimit` = 200 rows across every node
          combined, most-recently-recorded first - a recent-window chart
          data source, not full historical retention, which stays the
          separate v0.4.0 Historical metrics milestone).
          `internal/metrics.Service` gained `ListLatestByNode`/`ListRecent`,
          unguarded by RBAC like `nodes.Service.ListNodes`, and is
          constructed in `cmd/sparky-server/main.go` for the first time -
          it existed as a type before this phase but nothing had ever
          instantiated it in production. Chart.js 4.4.4 (MIT license)
          vendored at `web/static/js/chart.umd.min.js` per
          ARCHITECTURE.md's "no CDN" static-asset policy - loaded
          unconditionally in `base.html`'s `<head>` alongside a new small
          `web/static/js/metrics.js` (defines `initMetricsChart`,
          CLAUDE.md's "minimal vanilla JS" allowance), so both are already
          present by the time any page's content - including an htmx
          partial swap into Metrics from elsewhere - needs them, without
          depending on the relative execution order of dynamically
          swapped `<script src>` tags (verified by reading the vendored
          htmx source's `allowScriptTags:true` default, not assumed).
          `internal/httpapi/metrics.go` builds the chart's series data as
          JSON server-side (one series per node, points sorted
          chronologically) and embeds it via `template.JS` inside an
          inline `<script>` in `metrics.html`'s own content block -
          `encoding/json`'s default HTML-safe escaping is what makes that
          embedding safe without a separate sanitization step. Verified
          two ways: new unit tests (`internal/metrics.Service`'s two new
          read methods, `internal/httpapi` handler tests covering
          node-name resolution in both the table and the embedded chart
          JSON, empty state, both list-failure paths, unauthenticated,
          HX-Request partial), new `MetricsRepository.LatestByNode`/
          `Recent` integration tests against a real Postgres instance,
          and a genuine end-to-end pass through the actual compiled
          `sparky-server` binary - a real Developer (non-Admin) user (no
          Admin needed, confirming the Read-only floor), two real nodes,
          and nine real metrics rows across a 20-minute window inserted
          directly via SQL, confirming the table shows the correct
          latest-per-node values, the embedded chart JSON contains both
          nodes' points in chronological order with correctly resolved
          names, both vendored scripts serve with 200, an unauthenticated
          request gets 401, and the `HX-Request` partial correctly omits
          the sidebar. The chart's actual visual rendering in a real
          browser remains unverified, same accepted gap as every other
          Dashboard UI page's own CSS/layout/real-DOM behavior - see
          PLANNING.md Known Issues.
    - [x] Phase 8: the Users & permissions tier-change form - the
          Dashboard UI's first write/action form, the first slice of
          "Phase 8 and beyond", scoped down the same way Phases 2-7 were
          (confirmed with the user via an explicit multi-option choice -
          see this date's Decisions Log entry). Complete when the
          compiled binary, driven with real HTTP requests against a real
          Postgres instance, actually changes a real user's tier, writes
          a real audit record, and correctly refuses a transition the
          acting viewer isn't permitted to make. Done - no changes needed
          to `internal/rbac` at all: `rbac.CanElevate` and
          `rbac.Service.ElevateTier` were both already fully built and
          tested from before this Dashboard UI milestone even started;
          this phase only had to give `ElevateTier` its first HTTP
          caller. New `internal/httpapi`: `userElevator` interface
          (`ElevateTier`), a narrow interface distinct from `userRoster`
          even though the same `*rbac.Service` value satisfies both in
          production (`cmd/sparky-server/main.go` now passes `rbacService`
          twice to `httpapi.New`, once per interface); `reachableTiers`,
          a pure helper that asks `rbac.CanElevate` about every candidate
          tier rather than reimplementing its rules, so the dropdown
          offered can never drift from what the server-side check
          actually permits; `handleElevateUser` (`POST
          /users/{id}/tier`), which validates the posted tier against
          the four known values before calling `ElevateTier` (input
          validation happening ahead of the Service call, not relied on
          to reject bad input) and, on success, responds with
          `HX-Redirect: /users` - the same blunt full-navigation pattern
          `handleLogout` already established, chosen over a new
          per-row-partial-render path for the very first write action in
          the app. `users.html` gained a per-row `<select>` + submit
          button, shown only when `ReachableTiers` is non-empty for that
          row (an Admin viewing another Admin's row, or their own row,
          correctly gets no form at all, since `CanElevate` refuses both
          cases). This is also the first new state-changing endpoint
          added since the app-wide CSRF gap was documented (PLANNING.md
          Known Issues) - deliberately left unprotected consistent with
          that existing, already-accepted gap rather than retrofitted
          for one endpoint in isolation; the Known Issues row is extended
          to name it explicitly rather than left silently exposed to a
          reader of that row. Verified two ways: new unit tests
          (`reachableTiers`'s tier-matrix coverage mirroring
          `rbac.CanElevate`'s own exhaustive test, `isKnownTier`,
          `handleElevateUser`'s success/forbidden/not-found/invalid-tier/
          missing-tier/generic-failure/unauthenticated paths) and a
          genuine end-to-end pass through the actual compiled
          `sparky-server` binary against a real Postgres instance - a
          real Admin elevating a real Developer to PowerDev (confirmed
          in the database: new tier, `elevated_by`/`elevated_at` set,
          and a real `elevated_user` audit row with the correct
          `from_tier`/`to_tier` detail), that same Admin then correctly
          refused a skip-a-step promotion to Admin, a Developer session
          refused any elevation at all, an unknown target user ID
          getting 404, an invalid tier value getting 400, an
          unauthenticated request getting 401, and finally the
          break-glass SuperAdmin session successfully performing the
          exact skip-a-step promotion the regular Admin had just been
          refused, with `elevated_by` correctly left `NULL` and the
          audit row correctly marked `is_superadmin_action`.
    - [x] Phase 9: the node registration form - the second write/action
          form, the first slice of "Phase 9 and beyond", scoped down the
          same way Phases 2-8 were (confirmed with the user via an
          explicit multi-option choice - see this date's Decisions Log
          entry). Complete when the compiled binary, driven with real
          HTTP requests against a real Postgres instance, actually
          registers a real node, persists only its bearer token's hash
          (never the plaintext), writes a real audit record, and
          correctly refuses a non-Admin's attempt. Done - no changes
          needed to `internal/nodes` at all: `nodes.Service.RegisterNode`
          and `RegisterNodeParams.validate()` were both already fully
          built and tested well before this Dashboard UI milestone even
          started (this phase only had to give `RegisterNode` its first
          HTTP caller), same shape as Phase 8's `ElevateTier` discovery.
          New `internal/httpapi`: `nodeRegistrar` interface
          (`RegisterNode`), referencing `nodes.RegisterNodeParams`
          directly rather than a primitives-only method signature -
          unlike every other narrow interface in this package, this one
          genuinely can't avoid importing a domain package's exported
          type, since `*nodes.Service`'s real method takes that struct
          and a differently-shaped interface method wouldn't be
          structurally satisfied by it at all; `handleRegisterNodeForm`
          (`GET /nodes/register`) and `handleRegisterNode` (`POST
          /nodes/register`). Unlike Phase 8's tier-change form, this
          POST's successful response cannot use the blunt
          `HX-Redirect`-back-to-the-list pattern, since
          `RegisterNode`'s plaintext bearer token is returned exactly
          once and would be lost on an immediate redirect - success
          instead renders a dedicated confirmation page
          (`node_registered.html`) showing the token with an explicit
          warning it will never be shown again, and the whole flow (form
          submission included) deliberately uses a plain `<form
          method="post">` full-page navigation rather than an
          `hx-post` partial swap, avoiding any need to reason about
          htmx's swap semantics for a page whose entire point is
          something the user must actually read before navigating away.
          A validation failure (`nodes.ErrInvalidNode`) re-renders the
          form with the specific reason and every previously-typed field
          value preserved, rather than a blank form or a raw JSON error.
          The Nodes list page gained a `CanRegister`-gated "Register
          node" link, resolved the same non-security-boundary way as the
          Users page's per-row `ReachableTiers` - the real enforcement is
          `rbac.CanManageNodes` inside both new handlers, checked
          directly (not via a Service call, since a `GET` has no
          mutation to gate through one) for the form's visibility and
          indirectly via `RegisterNode` itself for the actual write.
          This is the second new state-changing endpoint added since the
          CSRF gap was documented, and joins it the same way Phase 8's
          did - see that phase's own Decisions Log entry, extended here
          rather than repeated. Verified two ways: new unit tests
          (`CanRegister` shown/hidden by tier, the registration form's
          own 403/401 gating, successful registration with correct
          `RegisterNodeParams` construction including the
          spark-vs-docker-gpu `ContainerRuntime` nil/non-nil cases,
          forbidden, invalid-node re-display with preserved field
          values, non-numeric memory input rejected before the Service
          call, unauthenticated) and a genuine end-to-end pass through
          the actual compiled `sparky-server` binary against a real
          Postgres instance - a real Admin registering a real spark
          node (confirmed in the database: only `bearer_token_hash`
          persisted, never the plaintext token; `registered_by` set to
          the Admin; a real `registered_node` audit row) with the
          real plaintext token rendered on the confirmation page, a
          Developer session correctly refused (403) both the form and
          the submission, a missing-hostname submission correctly
          re-shown with `"invalid node: hostname is required"`, a
          docker-gpu submission missing `container_runtime` correctly
          refused with the matching validation message, and an
          unauthenticated request to the form getting 401.
    - [x] Phase 10: the model profile create/edit form - the third
          write/action form, the first slice of "Phase 10 and beyond",
          scoped down the same way Phases 2-9 were (confirmed with the
          user via an explicit multi-option choice - see this date's
          Decisions Log entry). Complete when the compiled binary,
          driven with real HTTP requests against a real Postgres
          instance, actually creates and edits a real profile - with its
          `requires_full_gpu_residency` correctly derived from the
          selected engine adapter, its `engine_params` validated through
          that same adapter, and a real audit record - and correctly
          refuses a non-PowerDev's attempt. Done - `profiles.Service`
          needed one small, genuinely new addition unlike Phases 8/9's
          "no changes needed" discovery: `GetProfile` (wrapping the
          already-existing but previously Service-unexposed
          `ProfileRepository.FindByID`), added so the edit form has a
          single-record read to prefill itself from, unguarded by RBAC
          like `ListProfiles` for the same reason (a read, with the real
          authorization check on the write that follows). `CreateProfile`/
          `UpdateProfile` themselves needed no changes at all - both were
          already fully built and tested, same shape as `ElevateTier`/
          `RegisterNode` before them. New `internal/httpapi`:
          `profileEditor` interface, referencing
          `profiles.CreateParams`/`UpdateParams` directly - the second
          interface in this package (after `nodeRegistrar`) that can't
          avoid importing a domain package's exported type, for the same
          structural reason. `handleNewProfileForm`/`handleCreateProfile`
          (`GET`/`POST /profiles/new`) and
          `handleEditProfileForm`/`handleUpdateProfile`
          (`GET`/`POST /profiles/{id}/edit`) share one template
          (`profile_form.html`, an `IsEdit` flag picking the title,
          submit-button label, and POST target) and one field-parsing
          helper (`fieldsFromForm`) - the same shape of form either way,
          differing only in whether a `GetProfile` prefill happens first.
          Unlike node registration's confirmation page, a successful
          submission here has no one-time secret to protect, so it uses
          the standard Post/Redirect/Get pattern (a real
          `http.Redirect` to `/profiles`, not `HX-Redirect`, since
          this form - like node registration's - is a plain `<form
          method="post">` full-page navigation, not `hx-post`) rather
          than needing a dedicated confirmation view. A validation
          failure (`profiles.ErrInvalidProfile`, which already carries
          the specific engine-adapter-level reason inside its wrapped
          message - e.g. "invalid engine params: tensor_parallel_size
          must be positive") re-renders the same form with that message
          and every previously-typed value preserved, including the raw
          `engine_params` JSON text so a malformed submission never loses
          what was typed. A blank `engine_params` submission defaults to
          `"{}"` before reaching `Fields.validate`/the adapter, since
          every `internal/engines` adapter treats an empty params object
          as valid and typing `{}` by hand for every profile would be
          needless friction. The engine-type dropdown includes
          `aphrodite` even though it has no registered adapter until
          v0.3.0 - selecting it correctly fails through the same
          validation path as any other invalid submission, rather than
          the UI maintaining its own separate notion of which enum
          values are "really" available yet. The Model profiles list
          page gained a `CanManage`-gated "New profile" link and a
          per-row "Edit" link, resolved the same non-security-boundary
          way as the Nodes and Users pages' own gated links/forms - the
          real enforcement is `rbac.CanManageProfiles`, checked directly
          in the GET handlers and internally inside
          `CreateProfile`/`UpdateProfile` on every submission. This is
          the third new state-changing endpoint pair added since the
          CSRF gap was documented, and joins it the same way Phases 8
          and 9 did - see those phases' own Decisions Log entries,
          extended here rather than repeated. Verified two ways: new
          unit tests (`profiles.Service.GetProfile` found/not-found/
          store-failure, `CanManage` shown/hidden by tier, both forms'
          own 403/401/404 gating, the edit form's prefill including a
          real JSON `engine_params` round-trip, successful create with
          correct `CreateParams` construction and the blank-params-
          defaults-to-`{}` behavior, successful update targeting the
          right profile ID, forbidden, invalid-profile re-display with
          preserved field values including the raw JSON text,
          non-numeric port rejected before the Service call) and a
          genuine end-to-end pass through the actual compiled
          `sparky-server` binary against a real Postgres instance - a
          real PowerDev creating a real vLLM profile with real
          `engine_params` (confirmed in the database:
          `requires_full_gpu_residency = true`, the exact submitted
          params, a real `created_profile` audit row), the edit form
          correctly prefilling every field including the JSON textarea
          (HTML-escaped by `html/template`, confirmed safe and correct),
          a real edit changing the port and persisting `updated_by`, a
          Developer session correctly refused (403) both the new-profile
          form and its submission, a submission with an
          adapter-rejected `engine_params` value
          (`tensor_parallel_size: -1`) correctly re-shown with vLLM's
          own specific validation message, an unknown profile ID on the
          edit form getting 404, and an unauthenticated request getting
          401.
    - [x] Phase 11: the instance load/unload form, SSE wiring for live
          telemetry/transfer progress, and combining
          `internal/transfers.Service.HandleTransferProgress`/
          `internal/lifecycle.Service.HandleInstanceResult`/
          `internal/metrics.Service.HandleTelemetry` into the single
          `agentconn.OnMessageFunc` `cmd/sparky-server/main.go` previously
          passed `nil` for. Completes all four Dashboard UI write/action
          forms this milestone scoped.
          Done - `cmd/sparky-server/main.go` builds `transferService`/
          `lifecycleService`/`metricsService` before `agentConnHandler`
          now (previously the reverse) and passes a dispatch closure that
          switches on the envelope's own `Type` to route to the right
          handler, rather than calling all three unconditionally. New
          `internal/events` package: a non-persisted, in-process
          publish/subscribe `Broker` (`Publish` drops rather than blocks
          for a full subscriber buffer, so one slow browser tab can never
          back-pressure the agent's own WebSocket read loop, same
          reasoning as `agentconn.Registry.Send`'s own mutex scope) fed by
          the dispatch closure and consumed by new
          `internal/httpapi/events.go`'s `GET /events` (session-gated, no
          RBAC beyond that - the events carry nothing more than a type).
          New `web/static/js/sse.js` is a small vanilla-JS `EventSource`
          client that triggers a debounced htmx refetch of whatever page
          is visible on a relevant event, rather than patching individual
          DOM nodes or a server-only stub with no client - confirmed with
          the user as this phase's scope (see this date's Decisions Log
          entry). New `internal/httpapi/instances.go`:
          `handleLoadInstance`/`handleUnloadInstance`
          (`POST /profiles/{id}/load`, `POST /instances/{id}/unload`) -
          `lifecycle.Service.LoadInstance`/`UnloadInstance` needed no
          changes, same "already built, just needed an HTTP caller" shape
          as Phases 8/9/10's own discoveries. The controls live on the
          Model profiles page (not a new sidebar section), matching
          CLAUDE.md's existing "PowerDev create / Developer launch" tier
          note for that section directly;
          `internal/httpapi/model_profiles.go` now also lists running
          instances and folds them into a `profileID -> active instance`
          map (non-terminal statuses only, so a stopped/failed instance
          leaves its profile eligible to load again). Fourth write route
          pair added since the app-wide CSRF gap was documented - joins it
          the same way Phases 8, 9, and 10 did (Known Issues updated
          below). Verified with new unit tests (`internal/events`
          publish/subscribe/cancel/buffered-drop behavior;
          `internal/httpapi`'s RBAC/not-found/conflict/unauthenticated
          paths for both new routes; `handleEvents` against a real
          `httptest.Server`/`http.Client`, not `httptest.NewRecorder` - a
          streaming handler and a concurrently-read response body over a
          plain recorder's unsynchronized `bytes.Buffer` would race under
          `-race`, which a real connection doesn't have) and `go test
          -race` clean, plus a genuine end-to-end pass against the real
          compiled `sparky-server`/`sparky-agent` binaries, a real
          Postgres instance, and a real local Podman daemon: registered a
          real node, connected a real agent, created a real profile,
          Loaded it through the real form, and confirmed the
          `running_instances` row actually left `starting` (a real agent
          error - no `.gguf` file present, expected in this sandbox with
          no real model on disk - transitioned it to `failed`, proving
          OnMessage consolidation processes the agent's response instead
          of leaving the row stuck) while a real `curl -N /events`
          connection concurrently received the matching
          `event: instance_result` SSE frame; a subsequent Unload attempt
          against that non-running instance correctly got a real 409
          `NOT_RUNNING`, and the Model profiles page correctly re-offered
          Load once the instance reached its terminal `failed` state.

    All eleven phases done - checking off the top-level "Dashboard UI"
    item above.
  - [x] Bare-metal install script (apt + dnf) - agent-only; the central app has
        no packaged installer (see this date's Decisions Log entry and
        ARCHITECTURE.md Deployment Model, corrected in this same change).
        Complete when a `.deb`, an `.rpm`, and a tarball each independently
        produce the same end state (binary, systemd unit, `serviceloop`
        account, GPU-group membership, an unconfigured `secrets.env` ready to
        fill in), and remove/upgrade/purge all behave correctly. Done -
        packaged via `nfpm` (single static Go binary, one YAML config
        produces both `.deb` and `.rpm`, never touches `go.mod`) into
        `scripts/build_packages.sh`'s `dist/` output; binary at
        `/opt/sparky/bin/sparky-agent` for all three methods (the user's
        explicit choice, see this date's Decisions Log entry), with a
        `/usr/local/bin/sparky-agent` convenience symlink since `/opt` isn't
        on any distro's default `$PATH`. New `deploy/systemd/sparky-agent.service`
        and `deploy/secrets.env.template` - both long referenced by
        `docs/AGENT.md` but never actually committed until now.
        `scripts/packaging/lib/agent-common.sh` is the single implementation
        of the idempotent `serviceloop` account creation and `video`/`render`
        GPU-group detection, shared by all three methods (shipped as real
        package content at `/opt/sparky/share/sparky-agent/agent-common.sh`
        for the `.deb`/`.rpm` paths, since nfpm reads script files at build
        time and embeds them into the package - a raw path reference to a
        repo checkout that won't exist on the target host wouldn't work).
        Fresh installs are enabled but never auto-started (an unconfigured
        `secrets.env` would crash-loop); an already-running agent is safely
        restarted on upgrade, relying on nothing more than a
        `systemctl is-active` check rather than parsing either package
        manager's differing upgrade-vs-install argument conventions.
        `apt remove`/`dnf remove` stop and disable the service and remove the
        binary, but deliberately leave `serviceloop` and
        `/etc/sparky-agent/secrets.env` in place; `apt purge` removes both.
        RPM has no native purge concept at all - confirmed by reading its
        actual scriptlet argument semantics, not assumed - so
        `scripts/packaging/purge_rpm.sh` is copied out to
        `/usr/local/sbin/sparky-agent-purge.sh` by the `preremove` scriptlet
        just before removal deletes everything else the package owns, and
        `docs/AGENT.md` documents running it by hand as the RPM equivalent.
        No CI wiring and no signed package repository - both explicitly out
        of scope for this pass (see this date's Decisions Log entry).
        Verified two ways: `dpkg-deb`/`rpm -qlp` inspection of both packages'
        contents and embedded control scripts against what was actually
        written, byte-for-byte where checkable, plus a genuine end-to-end
        pass inside disposable Debian and Rocky Linux podman containers
        running real systemd (`--systemd=always /sbin/init`, not a faked
        init) - install, start with a syntactically valid but unreachable
        `secrets.env` (confirmed the agent retries the WebSocket dial with
        backoff and stays `active (running)` rather than crash-looping),
        upgrade a running install (confirmed the PID changed and
        `secrets.env` was byte-identical before and after), `remove`
        (confirmed `serviceloop`/`secrets.env` survived, everything else
        didn't), and `purge`/`purge_rpm.sh` (confirmed full cleanup, no
        stray files anywhere - this specific check caught a real bug during
        development: `purge_rpm.sh` was initially just ordinary package
        content, so a plain `dnf remove` deleted it before it could ever be
        run; fixed by having `preremove.sh` copy it out to a
        package-unowned path first). The Debian container naturally only has
        a `video` group and the Rocky container naturally has both `video`
        and `render`, so both branches of the group-detection loop were
        exercised without needing to fabricate either. Real GPU hardware,
        real Spark ARM64 execution, and true bare-metal PID 1 behavior
        (journald integration, udev device-permission timing, real boot
        ordering) remain unverified - a container's systemd is a reasonable
        proxy, not identical to real hardware, same honest gap already on
        record for CDI passthrough.

- [ ] **v0.2.0** - Bare-metal runtime backend, and Spark hardware validation
  - [x] Agent: bare-metal runtime backend (`serviceloop`, direct process exec) -
        for hosts where GPU passthrough isn't viable (e.g. a single-GPU
        workstation already using that GPU for its own host session), not
        specific to DGX Spark hardware. Validated against this project's own RTX
        4090 laptop, the concrete hardware in hand for this case - see
        PLANNING.md's 2026-08-13 Decisions Log entry
    - [x] The backend itself (`agent/runtime/baremetal`) - a shared
          `agent/runtime.Backend` interface (`Start`/`Stop`/`Shutdown`)
          introduced so `agent/connection` no longer branches on which
          concrete backend (containers or bare-metal) it holds, satisfied by
          both `agent/runtime/containers` (refactored onto it, no behavior
          change) and the new `agent/runtime/baremetal` (`exec.Command`,
          a mutex-guarded `instanceID -> process` map, SIGTERM-then-
          grace-period-then-SIGKILL stop, `Shutdown` stopping every tracked
          process concurrently on agent exit - see docs/AGENT.md Signal
          Handling, now updated from "statement of intent" to describe
          this). `cmd/sparky-agent` picks the concrete backend once at
          startup from `SPARKY_RUNTIME_BACKEND`, also closing a real,
          separately-discovered gap: that value was loaded but never
          validated against its enum or dispatched on anywhere before this.
          Since an engine adapter's `LaunchSpec.Image` is a Docker image
          reference with no bare-metal meaning, `agentproto.LoadInstance`
          gained an `EngineType` field (server already has
          `profile.EngineType` in scope where it builds this payload) and
          the agent resolves a local executable via one new optional env
          var per engine type (`SPARKY_LLAMACPP_BINARY_PATH` /
          `SPARKY_VLLM_BINARY_PATH` - only `vllm`/`llamacpp` have adapters
          today) - both design forks confirmed with the user before
          building, see the 2026-08-13 Decisions Log entries below.
          `SPARKY_MODEL_STORAGE_PATH`'s bare-metal default
          (`/opt/sparky/serviceloop/models` - corrected from an initial
          `/home/serviceloop/models`, see the dated Decisions Log entry
          below for why) is now actually implemented in `agent/config.Load`,
          closing the Known Issues row that named this exact gap. Verified via `go test -race` across every
          touched package, including new `agent/runtime/baremetal` tests
          exercising real process lifecycle (SIGTERM, SIGKILL escalation
          on a SIGTERM-ignoring process, `Shutdown` stopping multiple
          tracked processes concurrently) against harmless real binaries
          (`/bin/sh`) already present on any Linux box - no GPU or real
          engine binary needed for that.
    - [x] Real hardware validation against the RTX 4090 laptop - done, run
          directly on that machine (confirmed real GPU: an NVIDIA GeForce
          RTX 4090 with 16GB VRAM, the mobile/laptop variant, already
          driving the host's own Xorg session - exactly the "GPU already
          claimed by the host OS" case bare-metal exists for). Two real
          bugs found and fixed in the same pass, neither guessed at -
          both confirmed via direct reproduction before and after the fix:
          (1) the default model storage path (`/home/serviceloop/models`)
          was unreachable under `ProtectHome=true` and never created by
          `useradd --no-create-home` in the first place - see this date's
          separate Decisions Log entry for the `/opt/sparky/serviceloop`
          fix; (2) `systemctl stop` while an instance was loaded (skipping
          an explicit unload) crashed the real `llama-server` child instead
          of stopping it cleanly - the unit's default `KillMode` double-
          signals a tracked child (once from systemd's cgroup-wide kill,
          once from the agent's own per-child `Shutdown` logic), and
          llama.cpp's own signal handler aborts on a second interrupt
          arriving mid-shutdown; fixed with `KillMode=mixed`, see that
          date's own Decisions Log entry. With both fixed: a real
          `llamacpp` profile (a 3.6GB GGUF, `n_gpu_layers=99`) loaded
          through the real dashboard flow, confirmed as an actual child
          process of `sparky-agent` running as `serviceloop`, with
          `nvidia-smi` and `--query-compute-apps` both attributing real
          GPU memory (~4.5GB) directly to that PID - genuine offload, not
          a CPU fallback - and a real `/v1/chat/completions` request
          against it returned a real completion. Unload sent SIGTERM,
          confirmed via the process's own log line
          ("cleaning up before exit...") and freed GPU memory. The
          KillMode-fixed shutdown path was re-verified by reproducing the
          exact same load-then-abrupt-`systemctl stop` sequence and
          confirming the same clean exit. Live telemetry (`nvidia-smi`-
          derived) tracked the real VRAM climb (152 -> 3846 -> 4742 MiB)
          in the `metrics` table in real time during the load, closing the
          separate, previously-unverified `nvidia-smi` telemetry Known
          Issues row as a byproduct - visual chart rendering itself
          remains unverified, consistent with this project's existing,
          already-accepted no-browser-available gap for that page. One
          real gap surfaced and left deliberately unfixed, matching what
          the runbook expected going in: `running_instances` stays stale
          (`running`) in the database after an ungraceful agent stop, with
          no real process behind it and nothing to reconcile it on
          restart - a new Known Issues row records this precisely. The
          engine-adapter-argument-shape question is now fully closed for
          llama.cpp (`--model`/`--port`/`--host`/`--gpu-layers`/
          `--ctx-size`/`--threads` all confirmed directly against
          `llama-server --help` and a real successful load) - vLLM's half
          of that question was deliberately not attempted this pass
          (confirmed with the user) and remains open, tracked in Known
          Issues.
  - [x] Agent: compiled-engine provisioning from GitHub Releases - self-service
        download/deploy of maintainer-built x86_64/arm64 engine release tarballs
        (llama.cpp to start, matching this project's own amd64/arm64 agent-
        packaging convention), reusing the Transfer Executor's download/progress-
        reporting pattern rather than a new mechanism. Distributed like models
        are today - the agent pulls directly from GitHub over HTTPS, no new
        central-server-side hosting required. Hosted on github.com to start,
        migrating to a dedicated repo later if warranted - see the 2026-08-15
        Decisions Log entry for the full design discussion (why a prebuilt
        binary rather than an agent-side source build; why GitHub Releases first)

        Done - new `agent/enginetransfer` package (mirroring `agent/transfer`'s
        Executor pattern): downloads a release tarball plus its sibling
        `$ENGINE-$VERSION-$ARCH.tar.xz.sha256` from the main Sparky repo's own
        GitHub Releases, verifies the SHA256 (mandatory here, unlike the
        Hugging Face Transfer Executor's own downloads, which have none - the
        user confirmed these bundles are maintainer-built and always come with
        a checksum), extracts via a shelled-out system `tar -xJf` (no new Go
        dependency - stdlib `compress/*` has no xz support, and every
        bare-metal target already has `tar`), and installs into a versioned
        directory (`$SPARKY_ENGINE_INSTALL_PATH/<engine_type>/<version>/`),
        atomically repointing a `latest` symlink at each successful install.
        Multiple versions deliberately coexist on disk and in the new
        `node_engine_inventory` table (composite-keyed on `(node_id,
        engine_type, version)`, unlike `node_model_inventory`'s
        `(node_id, model_ref)`) - a real design constraint surfaced by the
        user during this pass: they want to eventually pin two otherwise-
        identical profiles to two different engine versions for direct
        output/timing comparison, so provisioning a new version must never
        delete an old one. That specific pinning mechanism (a new
        `model_profiles.engine_version` column and launch-time resolution) is
        intentionally deferred - see the new follow-up item below - but this
        pass's on-disk and schema layout is built to support it without
        rework.

        New `internal/agentproto` message types (`TypeStartEngineTransfer`/
        `TypeEngineTransferProgress`, distinct from the Model transfers ones -
        different semantics, no HF-style `resolve/{revision}` URL scheme,
        checksum verification instead of none). New migrations
        `000015_create_engine_transfers`/`000016_create_node_engine_inventory`,
        reusing `model_profiles`' own `profile_engine_type` enum for
        `engine_type` rather than minting a new one. New `internal/db`
        repositories (`EngineTransferRepository`, `NodeEngineInventoryRepository`)
        and `internal/engineprovision.Service`, directly mirroring
        `internal/transfers`' shape (`ProvisionEngine`/
        `HandleEngineTransferProgress`) but gated by `rbac.CanManageNodes` -
        Admin/SuperAdmin only, no PowerDev-override path, confirmed with the
        user: this is node-level infrastructure provisioning, not a
        per-user-grantable capability like `manage_model_store`.
        `agent/connection.Conn` gained a new dispatch case and its own
        `engineTransferWG`, separate from `transferWG` (same reasoning as the
        existing `instanceWG`/`transferWG` split - unrelated operations,
        no reason to block each other's shutdown wait). New optional
        `SPARKY_ENGINE_INSTALL_PATH` agent env var, defaulting to
        `/opt/sparky/serviceloop/engines` on bare-metal, mirroring
        `SPARKY_MODEL_STORAGE_PATH`'s own default-path convention -
        `SPARKY_LLAMACPP_BINARY_PATH`/`SPARKY_VLLM_BINARY_PATH` themselves are
        deliberately unchanged (still a static, operator-set path to one
        executable); the operator points that path at
        `.../latest/llama-server` once, and re-provisioning a new version
        just swaps what the symlink resolves to, requiring only the existing
        "config change needs a restart" step, not a fresh config edit.

        Matching this project's own repeated precedent (RBAC Phase B, the
        audit log, the node registry, and `internal/transfers.InitiateTransfer`
        itself all shipped their logic layer before any HTTP handler or UI
        existed), this pass deliberately stops at the logic and agent layer -
        `internal/engineprovision.Service` is constructed in
        `cmd/sparky-server/main.go` and wired into the `onMessage` dispatch
        (the progress-reporting direction is real infrastructure regardless of
        whether anything can trigger a run via HTTP yet) but is not yet passed
        to `httpapi.New` - no HTTP handler or dashboard form exists to call
        `ProvisionEngine` from. Verified with real `go test` coverage
        throughout (unit tests for `agent/enginetransfer` against an
        `httptest.Server` plus a faked `tar` shell-out, covering checksum-
        mismatch, extraction failure, and same-version re-provisioning/
        different-version-coexistence branches; `internal/engineprovision`
        against fakes, mirroring `internal/transfers/service_test.go`'s RBAC/
        offline-node/dispatch-failure coverage; `agent/connection` dispatch
        and shutdown-wait tests for the new message type) and integration
        tests for both new repositories against a real local Postgres
        instance, including that both migrations' `down` reverse cleanly.
        Not yet done, and explicitly out of scope for this pass: an actual
        published release tarball to provision against on real hardware (the
        `httptest.Server`-based tests stand in for that), and any HTTP/UI
        surface.
  - [x] `sparky-agent setup` subcommand - creates/verifies the `serviceloop` system
        account and its GPU-passthrough group membership (`video`/`render`,
        distro-dependent), idempotent, supports both environment-variable-driven and
        interactive invocation; `scripts/install.sh` is trimmed to placing the binary
        and systemd unit and delegates account provisioning to this subcommand rather
        than running `useradd`/`usermod` itself.
        Done - new `agent/provision` package (`Provisioner.EnsureServiceloopUser`/
        `EnsureModelStorageDir`/`EnsureGPUGroupMembership`), a direct 1:1
        translation of the three bash functions it replaces onto a fakeable
        `runner` seam (mirroring `agent/telemetry`'s `commandRunner` idiom) -
        real `go test` coverage this logic never had as bash, including branches
        (user exists/missing, each GPU group present/absent independently,
        command failures) the podman-based verification pass could only exercise
        in combination, not in isolation. `cmd/sparky-agent setup` is the sole
        caller: an explicit `os.Getuid() != 0` check (no existing Go code in
        either binary had this precedent, though `install_agent.sh` already
        checks this for itself) before calling into `agent/provision`, dispatched
        in `main()` *before* `config.Load()` - `setup` needs none of the normal
        agent env vars, and requiring them valid first would be circular, since
        an operator typically hasn't gotten a bearer token to put in
        `secrets.env` yet at the point they'd run this. `scripts/packaging/lib/agent-common.sh`
        trimmed to keep only `ensure_secrets_file` (a different concern -
        materializing a config file, never part of this migration);
        `postinstall.sh`/`install_agent.sh` now call `/opt/sparky/bin/sparky-agent
        setup` instead of the three removed bash functions. Verified two ways,
        not just reasoned about: first, ran the compiled subcommand directly
        against this project's own RTX 4090 laptop (no `serviceloop` account
        existed at the time, having been fully purged after the earlier
        hardware-validation pass) - confirmed it created the account, directory,
        and group membership correctly, and that a second run was a true no-op.
        Second, rebuilt the `.deb` with the wired-up packaging scripts and
        re-ran the same disposable-Debian-podman-plus-real-systemd pass the
        original packaging PR used, this time confirming `sparky-agent setup`'s
        own banner actually appears in the install log, both `video`-only and
        `video`+`render` group-detection branches still work (added a `render`
        group mid-test, reinstalled, confirmed it joined), a reinstall stays
        idempotent, and `apt purge` (untouched by this change) still behaves
        exactly as before - `serviceloop` removed, `/opt/sparky/serviceloop`
        deliberately left in place.
  - [x] Per-profile engine version pinning - a new `model_profiles.engine_version`
        column (nullable, null meaning "latest") plus launch-time resolution to a
        specific installed version under `SPARKY_ENGINE_INSTALL_PATH` instead of
        always the `latest` symlink, so two otherwise-identical profiles can each
        pin a different installed engine version for direct output/timing/tuning
        comparison. Deliberately scoped out of the engine-binary-provisioning item
        above rather than bundled into it (confirmed with the user) - the
        provisioning mechanism is a full-sized piece of work on its own, and this
        is a separate, cleanly-reviewable follow-up now that versioned installs
        actually exist to pin against (`node_engine_inventory`'s composite
        `(node_id, engine_type, version)` key was deliberately built to support
        this, not a v0.3.0-only precedent). No other blockers.

        Done - migration `000017_add_model_profiles_engine_version` adds a
        single nullable `engine_version text` column, no `CHECK` constraint
        (any non-empty string accepted). Threaded mechanically through the
        full existing chain: `internal/db.ProfileRepository`'s `Profile`
        struct/`Create`/`Update`; `internal/profiles.Fields`/`Service`
        (no new validation - a pin is accepted as-is and forwarded, the
        same "attempt and report failure" philosophy `required_memory_gb`'s
        own SCHEMA.md doc comment already states, confirmed with the user
        over validating against `node_engine_inventory` at save time);
        `internal/lifecycle.Service.LoadInstance`, which now sends
        `agentproto.LoadInstance.EngineVersion` (empty string for an
        unpinned profile - the wire field carries plain values, not
        pointers, same convention as `EngineType`); the profile create/edit
        form (`web/templates/pages/profile_form.html`) gained a plain
        optional free-text input next to `engine_type`, not a dropdown
        populated from `node_engine_inventory` (confirmed with the user -
        matches this item's own scope, defers a picker UX).

        The actual resolution happens agent-side in the new
        `agent/connection.resolveEngineBinaryPath`: an unpinned load
        returns exactly what today's flat `EngineBinaryPaths[engineType]`
        lookup already resolves to (zero behavior change for any profile
        that doesn't set `engine_version`); a pinned load reuses the
        *filename* of the operator's static `SPARKY_<ENGINE>_BINARY_PATH`
        config (already pointing through the `latest` symlink) under the
        pinned version's own directory instead -
        `SPARKY_ENGINE_INSTALL_PATH/<engine_type>/<version>/<same
        filename>` - so provisioning this feature needed zero new
        per-version agent configuration. `agent/runtime`/
        `agent/runtime/baremetal` needed no changes at all -
        `runtime.Spec.BinaryPath` was already opaque to `Start`, so a bad
        pin surfaces as the same `exec.Command` "no such file or
        directory" failure any other misconfigured binary path already
        produces, reported back as a failed `instance_result` - the
        confirmed "fail clearly at launch time, don't pre-validate"
        design.

        Verified with real `go test` coverage throughout: integration
        tests for the new column against a real local Postgres instance
        (set/unset round-trip on both `Create` and `Update`, including
        that clearing a pin back to `NULL` actually clears it, and that
        the migration's `down` reverses cleanly); unit tests for
        `internal/profiles.Service` confirming a pin passes straight
        through with no adapter/node-lookup involvement;
        `internal/lifecycle.Service` confirming a pinned profile's version
        reaches the dispatched envelope and an unpinned one sends empty;
        `internal/agentproto` round-trip coverage for the new field;
        `agent/connection.resolveEngineBinaryPath` unit tests (unpinned
        passthrough, pinned reconstruction, and two degraded-config cases -
        no binary configured, no install path configured) plus a
        dispatch-level test confirming a pinned `LoadInstance` produces a
        `runtime.Spec.BinaryPath` under the versioned directory; and unit
        tests for the two pure form-handling functions the field touches
        in `internal/httpapi` (`fieldsFromForm`/
        `profileFormValuesFromProfile`) - noting as a pre-existing, not
        newly-introduced gap that this package has no HTTP-level test
        coverage for the profile create/edit handlers themselves for any
        field, not just this one.
  - [x] Validate the Docker runtime backend's native GPU passthrough
        (`DeviceRequests{Count:-1}`, `Capabilities:[["gpu"]]`, `--gpus all` -
        not CDI) against real DGX Spark hardware, now in hand. The GB10 GPU
        supports passthrough to a container without affecting a display
        connected to it (NVIDIA's supported use case for that hardware),
        unlike the dev laptop. Confirmed 2026-08-19: the fleet's Spark
        workstations ship with Docker and stay on it deliberately - no
        desire to switch to Podman there, matching NVIDIA's own Spark
        workflow assumptions - so CDI/Podman is not this item's path for
        Spark at all; see that date's Decisions Log entry. Confirmed
        end-to-end against real hardware 2026-08-20 - see that date's
        Decisions Log entry for the full run
  - [x] Validate the Podman runtime backend's CDI GPU passthrough mechanism
        against real hardware - moved off Spark per the above. Done
        2026-10-13 against the RTX 4090 laptop: verified against a real
        rootless Podman 4.9.3 daemon, then re-verified the same way against
        the rootful system socket - see that date's two Decisions Log
        entries and the 2026-11-17 correction entry (this item had been
        left reading "waiting on the Dell Precision" after that work
        landed).
  - [ ] Validate the full stack on the Podman runtime backend - the
        packaged agent reaching a Podman socket as the `serviceloop`
        service account (not yet provisioned by `sparky-agent setup`), a
        real model, GPU utilization rising - across the distributions the
        fleet is meant to run: Debian, Ubuntu, the RHEL family (Rocky
        Linux, AlmaLinux, Red Hat Enterprise Linux, and Oracle Linux, which
        is RHEL-binary-compatible and needs no separate pass), and SUSE
        Linux Enterprise Server. Waits on the Dell Precision RTX 3080Ti
        coming online - see the 2026-11-17 Decisions Log entries for why
        these specific distributions, and for Fedora and Amazon Linux,
        which are expected to work but are not part of this required pass
        (low priority to test, not excluded as unsupported)

- [ ] **v0.3.0** - Multi-Spark clustering
  - [ ] Fabric groups, physical linkage tracking
  - [ ] Clustered model profiles (Profile cluster nodes: head/worker/rank)
  - [ ] Node model inventory, Green/Blue/Red launch eligibility
  - [ ] Peer-to-peer rsync replication over the cluster link
  - [ ] Reduced-capacity launch prompt and relaunch-at-full-capacity flow
  - [ ] Running instance nodes (actual runtime topology, may differ from profile intent)
  - [ ] Aphrodite engine adapter
  - [ ] Agent: Python-engine provisioning (vLLM now, Aphrodite once its adapter
        above exists) - self-service clone-and-provision for engines that
        install via pip into a venv rather than a compiled binary: clone the
        engine's repo pinned to an exact commit (resolved from an operator-
        chosen tag/release/branch - never left floating on "latest"), then
        `pip install` its `requirements.txt` into a venv under the engine's own
        directory. A distinct trust/complexity profile from the compiled-engine
        track (v0.2.0): arbitrary third-party package install code runs on the
        node, not just a maintainer-built blob, and matching the installed CUDA
        wheel to the node's actual driver is the real hard problem, not the venv
        mechanics themselves - see the 2026-08-15 Decisions Log entry

- [ ] **v0.4.0** - Historical metrics
  - [ ] Metrics retention: 6 months raw, configurable downsampled aggregate window
  - [ ] NFS/S3 export configuration for aggregates
  - [ ] Historical trend charts in the dashboard
  - [x] Per-user PowerDev download/delete grant in active use - the Users &
    permissions page's capability grant/revoke UI, built for the
    image-permission-gating milestone item (see the 2026-12-02 Decisions Log
    entry), covers this capability too
  - [ ] Configurable audit log retention (up to 24 months) and optional syslog/GELF forwarding (Graylog-compatible)

- [ ] **v0.5.0** - Deployment maturity
  - [ ] Helm chart (Kubernetes), `existingSecret` support
  - [ ] Podman-native deployment path for the central app
  - [ ] OIDC/Entra ID identity provider - moved to v1.0.0 and widened on
        2026-10-26 (sign-in and group membership, alongside AD rather than
        replacing it); see "Microsoft Entra ID" under v1.0.0. The Helm chart's
        `existingSecret` support above is where the Entra client secret is
        delivered on Kubernetes.

- [ ] **v1.0.0** - Production-ready release
  - [ ] Full test coverage
  - [ ] Complete documentation
  - [ ] Cross-platform verification (Debian/Ubuntu + RHEL/Fedora)
  - [ ] Security review pass
  - [x] Live-page data-refresh UX, "Level A + Tier 0" (2026-09-08 Decisions Log) -
        morph-swap the SSE-triggered `#main-content` refetch via a vendored
        idiomorph (preserve scroll/focus/selection/`<details>` state), scope
        refetches to per-page SSE topics declared inside each page's own
        `{{define "content"}}` block, add a `document.activeElement` focus guard,
        add the missing `instance_health` listener, an SSE connection-status
        indicator, and toasts for `hx-swap="none"` actions. Also adds a
        `node_status` SSE event so the Nodes and Dashboard pages live-update
        on agent connect/disconnect (see the 2026-09-08 Decisions Log
        entry). Fixes the 2026-09-08 open-control-destroyed bug (Known
        Issues). Landed across PRs #120 (topic scoping + focus guard), #121
        (idiomorph morph swap), #122 (`node_status`), and the connection
        indicator + toasts. Client-updated relative timestamps split into
        their own follow-up (below) - they touch ~7 `internal/httpapi`
        view-model handlers, a different kind of change from the rest.
        Reconfirmed in a real browser 2026-12-01 (see Known Issues).
  - [ ] Client-updated relative timestamps (split from "Level A + Tier 0"
        above) - render machine-readable timestamps in a `<time datetime>`
        wrapper on the transfer / instance / audit / inventory / metrics
        rows and let a small vanilla updater rewrite "3s ago" style text on
        an interval and after each htmx swap. Touches every
        `internal/httpapi` handler that currently pre-formats a `time.Time`
        into a display string (audit, engine_inventory, engine_transfers,
        dashboard, metrics, transfers, users). Own design questions: which
        timestamps get it, the "just now" threshold, whether to keep the
        absolute value on hover.
  - [ ] Live-page data-refresh, "Level B" (2026-09-08 Decisions Log) - per-row
        fragment endpoints so only the changed `<tr>` / progress bar swaps, and
        generalize `internal/events.Event` from `{Type}` to
        `{Type, ObjectType, ObjectID}` (mirrors the audit log's columns; makes
        the v2.0.0 non-LLM-container work an `object_type` addition, not a
        rewrite of the live-update layer). Plus a single shared short-TTL (1-2s)
        cache on `GET /metrics/chart-data`. Committed; pre- vs post-1.0.0 timing
        still open.
  - [x] Running-instance lifecycle correctness (2026-10-08 Decisions Log; three
        Known Issues, all required for 1.0.0): an instance whose container or
        process is not running when it is expected to be shows the health
        state Dead (red) and Unload cleans it up (done 2026-10-08, migration
        `000038`); health reporting resumes for
        instances that survive an agent restart (done 2026-10-08); stale and failed containers
        are cleaned up without ever touching a live instance (that third
        part is the "Container log archive and cleanup" item below, done in
        0.2.17).
  - [x] Container log archive and cleanup (2026-10-08 Decisions Log, "container
        cleanup and log archive"; archive built in 0.2.9 and 0.2.10, the
        scheduled and manual cleanup as stale container monitoring in 0.2.17)
        - every container removal first archives the
        container's log (last N lines, N from 1 to ALL, default 2000) to
        Postgres and removes the container only after the central app confirms
        the archive; a server-driven scheduled cleanup with preview, and a
        manual cleanup where the operator picks lines per container. Replaces
        the "stale and failed containers are cleaned up" clause of the
        lifecycle-correctness item above: the cleanup design is decided there.
  - [x] GUI container/process log viewer (2026-10-08 Decisions Log; done 2026-10-09
        in 0.2.9 to 0.2.13: saved logs, the last-run line on the Profiles page and
        the live per-instance view) - from the
        UI, for a particular profile, view the log of its instance so a
        failed load or a crash (OOM and similar) can be debugged and
        troubleshot without shell access to the node. Must work for a
        running, failed, or crashed instance, show the exit reason, and
        work on both runtime backends. Reads a live container's log directly
        and an already-removed container's from the log archive above, so a
        failed container no longer has to be kept alive for it. Visible to
        Developer and above. Remaining design questions (size limits, live
        tailing) are in the Decisions Log entry.
  - [x] Bare-metal engine log retention (2026-10-08 Decisions Log; built -
        see the later Decisions Log entry) - the bare-metal agent now writes
        engine output to a durable, rotating file under `SPARKY_ENGINE_LOG_PATH`
        instead of an in-memory byte-capped buffer, so it survives an agent
        restart. The existing archive-before-remove, 1-to-ALL line choice, and
        log viewer machinery (`agent/connection/logarchive.go`) already worked
        through the backend-agnostic `runtime.Backend` interface and needed no
        change; scheduled/manual cleanup does not apply to bare-metal the way
        it does to containers, since a bare-metal instance is always
        archived-then-removed synchronously and never piles up as a leftover.
  - [x] Alerts and stale container monitoring (2026-10-26 Decisions Log) -
        replaces the "scheduled and manual cleanup" step of the container
        lifecycle work. An in-app alerts inbox with an unread badge (user,
        tier and application-group audiences); stale container monitoring
        with None / Report / Prune modes on a configured schedule, a manual
        cleanup page, and a shared scheduler with one global IANA timezone.
        Required for 1.0.0 for the same reason the cleanup is. Built as PRs 1
        to 3 of the ordered series listed under Current Sprint; PR 1 (the
        alerts core) is done in 0.2.14, PR 2 (application groups) in 0.2.16
        and PR 3 (stale container monitoring, the scheduler and the Container
        cleanup page) in 0.2.17, which completes this item's code; what was and
        was not verified is in the 2026-10-26 "Stale container monitoring built"
        Decisions Log entry.
  - [ ] Microsoft Entra ID sign-in and group membership, as the alternative
        to Active Directory (maintainer, 2026-10-26: almost all organizations
        authenticate with Entra ID rather than an on-prem AD, so a deployment
        that can only use AD cannot be adopted by most of them). Status:
        PRs 1 and 2 of the six are merged (#176, #179) and nothing is wired
        into the server; PRs 3 to 6 are not built, and a real-tenant probe
        run gates PR 3. Required for
        1.0.0 and part of the MVP. Replaces the v0.5.0 line "OIDC/Entra ID
        identity provider (migration path activated)", which was authentication
        only and framed as a later migration away from AD; the requirement is
        now both sign-in and groups, with an Administrator choosing AD or Entra
        as the one directory provider (decided 2026-10-26, see "Choosing the
        directory provider" below). Scope:
        - **Sign-in** through OpenID Connect against Entra ID (authorization
          code flow with PKCE, the redirect address built from
          `SPARKY_PUBLIC_URL`), with the same session cookie, tiers, audit
          entries and local-only accounts as today. A deployment with no
          directory provider still works with local accounts only, as it
          does now.
        - **The login gate.** Today only members of one AD group
          (`LDAP_ACCESS_GROUP_DN`) may sign in, re-verified at the hourly
          recheck (`AUTH_RECHECK_INTERVAL_SECONDS`). Entra needs the same:
          an equivalent gate on an Entra group (or an Entra app-role
          assignment, which is the usual Entra way to say "who may use this
          application" - choose in the design pass), with the same mid-session
          recheck and the same fail-open behavior when the directory cannot be
          reached.
        - **Group membership for application groups** (built in 0.2.16 against
          AD only: a group is mapped to AD group DNs, found by a directory
          search, and a person's membership is cached at sign-in and at the
          hourly recheck). Entra groups must be searchable, verifiable and
          mappable the same way, nested membership included. Only the chosen
          provider's groups are offered, so an application group never mixes
          the two. This goes through the Microsoft Graph API with an app
          registration's own credentials; the
          sign-in token's group claim is not enough on its own because Entra
          stops listing groups in the token when a person belongs to too many
          (about 200 in a JWT) and sends a pointer to Graph instead.
        - **Choosing the directory provider** (maintainer, 2026-10-26). An
          Admin chooses, on the Settings page, which one directory provider
          signs people in: Active Directory, Entra ID, or neither (local
          accounts only, as when no directory is configured today). Never
          both at once. Changing the choice needs an explicit confirmation,
          because it is not a harmless toggle: people are keyed by their
          directory identity, so a switch changes who everyone is to
          Sparky, and the maintainer wants it deliberate because of the extra
          work of a clean transition and the support cost of an Admin who
          switches without thinking it through. Audited like the other
          settings. What each provider needs to connect (the `LDAP_*` group
          today; for Entra, the app registration and its client secret) stays
          in the environment, since those hold secrets; the Admin chooses
          among the providers that are configured. Today AD is on exactly
          when all the `LDAP_*` variables are set, with no switch. Rules to
          settle in the design pass:
          - What the confirmation says and demands: spell out what will
            happen (how many people sign in through the current provider, and
            that they cannot sign in once it is off), and require something
            more deliberate than a click, such as typing the new provider's
            name. Showing the effect before the change is made (a preview),
            not after, is the way to cut support load.
          - The transition itself, the "clean" part: people are linked across
            the switch so that they keep their tier, audit attribution,
            profile and instance ownership, group membership and permission
            overrides, rather than becoming new rows. Linking is an
            Admin-run, audited step and is never automatic by email address or
            user name, which are not proof of identity; Entra can expose the
            on-prem SID of an account synced from AD (Graph
            `onPremisesSecurityIdentifier`, general knowledge, not tried),
            which would allow an exact match. What happens to a person who
            cannot be linked, and to the old provider's mapped groups (every
            application group's mappings name the old provider's groups), are
            design questions.
          - A switch deletes nothing: the old provider's people stay as rows,
            unable to sign in, and its sessions end at the next recheck, so
            switching back restores them.
          - The break-glass SuperAdmin credential is never subject to the
            choice; a change that would leave nobody able to sign in as an
            Admin is refused, so a mistaken switch cannot lock everyone out;
            and whether local-only accounts can also be turned off once
            single sign-on works (a reasonable hardening step) is for the
            design pass.
        - **Identity and addresses.** The `Users.entra_object_id` column has
          existed unused since the first migration for this; an Entra person
          is keyed by their object id the way an AD person is by SID, so a
          renamed or re-mailed account keeps its row. The identity-mechanism
          `CHECK` (exactly one of AD, local-only) and the email-source `CHECK`
          (`directory` only with an AD SID) need a third form. The person's
          address is taken from the token or Graph at each sign-in, like AD's
          `mail` attribute, and stays out of Sparky's own editing.
        - **Interfaces.** `auth.IdentityProvider` is a username-and-password
          call, which a redirect-based login is not, so it needs reshaping
          rather than a second implementation behind it; `auth.GroupDirectory`
          is already written to be implemented by an OIDC provider, but it
          addresses groups by LDAP DN, and mapped groups are stored as DNs
          (`App group AD groups`, `User AD group membership`), so those need
          a provider and a neutral group identifier.
        Open design questions for the design pass, deliberately not decided
        here: the points listed under "Choosing the directory provider"
        above; Graph permissions (application permissions such as
        `GroupMember.Read.All` or `Group.Read.All` need a tenant admin to
        consent, and which is the least that works); a single Entra tenant
        versus several; the gate as a group or an app role; whether to support
        Entra's guest (B2B) users; and a certificate rather than a client
        secret for the app registration. Built against a fake tenant and
        verified against a real one only through a probe that whoever has a
        tenant builds and runs from the public source, sharing sanitized
        output - see Dependencies and Blockers. The design,
        the PR order and the decisions it needs are in `docs/ENTRA_DESIGN.md`
        (2026-10-27). Sequencing: it builds on the
        application-groups and email-address work already merged and has no
        dependency on clustering, historical metrics or the Helm chart, so it
        can be built ahead of v0.3.0; do it before the security review pass
        and the documentation pass above, which both need to cover it.
  - [ ] Responsive web UI for different screen sizes, especially portrait
        devices such as phones and tablets (maintainer, 2026-10-26, found
        while testing application groups). Today the layout assumes a wide
        window: the sidebar is a fixed width with no collapsed form, only the
        Alerts page has a media query, and wide data tables are not
        contained, so most pages overflow horizontally on a narrow screen
        (measurements in Known Issues). Scope: every page, not only Groups -
        a collapsible navigation (the sidebar currently takes about 220px
        before any content), tables that scroll or reflow inside their panel,
        forms and the Alerts list/detail layout that stack, touch-sized
        targets, and the sidebar's live-connection and "Signed in as" block
        still reachable. Keeps the existing constraints: server-rendered
        templates with htmx, plain CSS, no JS framework and no build step
        (see CLAUDE.md Frontend Conventions), and no inline styles. Needs a
        design pass before building (navigation pattern for small screens,
        which tables reflow and which scroll) and real-device or
        browser-emulation checks at phone and tablet widths in portrait and
        landscape, in both light and dark themes; add a narrow-width pass to
        the full GUI manual test plan (Future Ideas). Whether this lands
        before or after 1.0.0 is not decided; until then, new pages should
        avoid making it worse (wrap long values, keep tables inside their
        panel).

- [ ] **v2.0.0** - Image-generation workload support (post-1.0, not yet scoped in detail)
  - [ ] Additional model download sources beyond Hugging Face - Civit.ai named
        specifically (2026-08-17), for LoRA/checkpoint/embedding weights used by
        image-generation workloads
  - [ ] ComfyUI and RuinedFooocus as new workload types Sparky can load and manage,
        alongside the existing LLM inference engines (vLLM/Aphrodite/llama.cpp)
  - [ ] The 2026-09-08 live-refresh "Level B" work generalizes
        `internal/events.Event` to `{Type, ObjectType, ObjectID}` specifically so
        a non-LLM container workload here is a new `object_type` value plus a
        row-fragment template, not a rewrite of the live-update layer - see that
        Decisions Log entry.
  - [ ] Reconcile with PLANNING.md's own Non-Goals ("Sparky manages LLM inference
        workloads specifically, not arbitrary containerized applications") - this
        milestone is a deliberate, explicit expansion of that boundary, not an
        oversight; the actual Project Goal/Non-Goals wording update, and how far
        "image-generation workload" extends (just these two tools? a general
        adapter model?), needs its own design pass when this milestone is actually
        scoped, not decided now while v1.0.0 work is still ahead of it

---

## Current Sprint / Active Work

The original bootstrap tasks this section once tracked (compiling `ARCHITECTURE.md`
and `CLAUDE.md` from the completed design, writing `docs/AGENT.md`/`README.md`/
`.env.example`) are all long done - `.clauderules` was also written as part of that
pass, then later retired and fully merged into `CLAUDE.md`. Active work now tracks
at the phase level in Milestones above, which is more precise than a separate list
here can stay in sync with; this section exists for a one-line pointer, not a
duplicate checklist.

- **Alerts and related work, agreed 2026-10-26.** Designed with the maintainer;
  the reasoning is in the four 2026-10-26 Decisions Log entries. Items 1 to 4
  are built (0.2.14 to 0.2.18); items 5 and 6 are not. Ordered, each as its
  own PR:
  1. **Alerts core** - tables, inbox, unread badge, deduplication and
     automatic resolve, user and tier audiences, retention, audit of user
     actions, and one real producer (an instance going Dead). Built in 0.2.14
     (migration 000041); see the 2026-10-26 "Alerts core built" Decisions Log
     entry for what was verified and what was not.
  2. **Application groups** - named groups mapped to AD groups, plus manual
     membership for local accounts; adds the group audience. Built in 0.2.16
     (migrations 000042 and 000043); see the 2026-10-26 "Application groups
     built" Decisions Log entry for what was verified and what was not.
  3. **Stale container monitoring and the scheduler** - None / Report / Prune,
     the shared `internal/schedule` component, the manual cleanup page. This
     replaces step 2 of the lifecycle checklist below. Built in 0.2.17
     (migrations 000044 and 000045, plus two new agent messages: upgrade the
     agents first, then the server); see the 2026-10-26 "Stale container
     monitoring built" Decisions Log entry for what was verified and what was
     not.
  4. **Email delivery** - SMTP relay only, a queue with retry, user email
     addresses and preferences. Built in 0.2.18 (migrations 000046 to
     000048); see the 2026-10-26 "Email delivery built" Decisions Log entry
     for what was verified and what was not.
  5. **Auditor capability** - read-only access to the audit evidence pages,
     with an optional expiry; opening or exporting the audit log is audited.
  6. **Scheduled loads and reminders** - later; needs profile scheduling
     designed and "token" defined first.
  Of these, only 1 to 3 are tied to a 1.0.0 milestone item today (above);
  where 4 to 6 land is not decided.

- **Profile tuning (approved 2026-10-30).** Phase 1 part 1 (profile
  environment variables, container options, `extra_args`, the restructured
  profile form) is merged (#178, 0.2.19) and validated on rootless and rootful
  Podman (#193). Image-permission gating is built (2026-12-02 Decisions Log).
  The vLLM flag catalog is built (the second 2026-12-02 entry, below the
  image-permission-gating one), and so is the llama.cpp flag catalog (the
  2026-12-03 entry) - both MVP engines now have a real flag catalog, closing
  this phase's "every engine we'll support" scope; Aphrodite stays deferred
  past 1.0.0. Next and last in this phase: Spark Arena recipe import. See the
  2026-10-30 and 2026-11-04 Decisions Log entries.

- **Entra ID sign-in and groups.** PR 1 (design, #176) and PR 2 (sign-in
  client, fake tenant, probe v1; #179) are merged; nothing is wired into the
  server yet and PRs 3 to 6 are not built. Verified against a mock only; per
  #179's description, running the probe against a real tenant is the gate
  before PR 3 (Graph client and groups) starts. See `docs/ENTRA_DESIGN.md`
  section 9 for the PR order.

- **Container lifecycle work (complete as of 2026-12-02; the checklist below is
  kept as the record of the 2026-10-08 plan).** Done and merged:
  the docker-group join in `sparky-agent setup` (#154), the Dead instance
  health state (#156), health reporting resuming after an agent restart
  (#157). The remaining steps were built in this order, each as its own PR -
  the full design and the reasons are in the 2026-10-08 "container cleanup and
  log archive" Decisions Log entry:
  1. **Archive before remove.** (Done: the Unload path in 0.2.9, failed launches
     and replace-on-launch in 0.2.10 - see the 2026-10-09 Decisions Log entries;
     the live viewer and retention are the next PR.) New migration and table for archived logs (one
     row per container: instance, node, profile, container name, state, exit
     code, OOM flag, lines requested and kept, gzip body; update SCHEMA.md in
     the same change). The agent captures the log (`runtime.Backend.Logs`
     takes a tail count today and `containers.Backend.Stop` removes the
     container with no capture), uploads it, and removes the container only
     after the central app confirms it stored it; a failed archive leaves the
     container. Covers a normal Unload and replace-on-launch. Needs: chunked
     upload, because nothing in the code raises the WebSocket read limit
     (`SetReadLimit` is not called anywhere), so a large log cannot go in one
     message; a `sparky.profile_id` container label and a `profile_id` field on
     `load_instance` for replace-on-launch (strictly decoded, so agents are
     upgraded before the server); the archive's own retention period (proposed:
     follow the audit log's, default 12 months, up to 24 or keep forever -
     still to confirm with the maintainer); viewing at Developer and above.
  2. **Scheduled and manual cleanup.** (Redesigned 2026-10-26 as "Stale
     container monitoring" - see the Alerts bullet above and that date's
     Decisions Log entry; what follows is the original outline.) A singleton
     Admin settings row (enabled,
     schedule, default lines 1 to ALL with 2000 as the default, minimum age), a
     server-side scheduler that sends the agent a sweep naming only containers
     whose instance is not `starting`/`running`/`stopping`, a preview of what
     would be removed, and a manual cleanup page where the operator picks lines
     per container (Admin-gated, audited per container). Needs a "system"
     actor in the audit log for scheduled runs (a small schema addition - the
     existing nullable actor plus `is_superadmin_action` flag would record it as
     the break-glass account). Safety rules from the Known Issues row still
     apply: never touch a container whose instance is live, never touch a
     container that is not Sparky's, and decide how to treat legacy
     `sparky-instance-<id>` containers with no label (proposed: only if exited).
  3. The GUI log viewer is built (saved logs in 0.2.9, the Profiles last-run line
     in 0.2.10, the live view and retention in 0.2.13). The file-backed
     bare-metal engine logs were built 2026-12-01 (#192).

- The live-page data-refresh "Level A + Tier 0" fix (2026-09-08 Decisions
  Log) landed the same day it was approved - morph-swap, per-page topic
  scoping, the focus guard, and the `instance_health` listener are all in
  `web/static/js/sse.js`; reconfirmed in a real browser 2026-12-01 (Known
  Issues). "Level B" is committed with its pre- vs post-1.0.0 timing still
  open - the next real decision point in this area, not yet started; "Level
  C" is deferred to Future Ideas.
- Dashboard UI is fully done as of Phase 11 (the instance load/unload
  form, the `OnMessage` dispatcher consolidation it depended on, and SSE
  wiring) - see that phase's own entry above for detail. Phases 1 (base
  layout, session-gated routing, Dashboard/Nodes/Model profiles read
  views), 2 (login page, logout control), 3 (Transfers read view), 4
  (Audit log read view, the first Admin-tier-gated page), 5 (Users &
  permissions read view), 6 (Settings read view, which also migrated the
  two singleton config tables SCHEMA.md had documented but never
  created), 7 (Metrics read view + chart, back at the Read-only floor,
  which also gave `internal/metrics.Service` its first production
  caller), 8 (the Users & permissions tier-change form, the Dashboard
  UI's first write/action form, giving `rbac.Service.ElevateTier` its
  first HTTP caller), 9 (the node registration form, giving
  `nodes.Service.RegisterNode` its first HTTP caller), and 10 (the model
  profile create/edit form, giving `profiles.Service.CreateProfile`/
  `UpdateProfile` their first HTTP callers, and adding the new
  `GetProfile` read method the edit form's own prefill needed) were
  already done.
- The bare-metal install script (apt + dnf) is done - see that item's own
  entry above. Agent-only; the central app has no packaged bare-metal
  installer (`ARCHITECTURE.md` Deployment Model and `README.md` Quick Start
  corrected to match, in the same change).
- v0.1.0's "Agent: Docker/Podman runtime backend... CDI GPU passthrough"
  item's Docker half is done - confirmed against real DGX Spark hardware
  2026-08-20 (see that date's Decisions Log entry): a real container
  launched with Sparky's exact `DeviceRequests`/`NVIDIA_VISIBLE_DEVICES`
  contract, the GPU visible and claimed inside it, a real completion served,
  and GPU utilization measured rising from 0% to 96% for the duration of the
  inference burst. The item's only remaining half is Podman/CDI, moved off
  Spark entirely (2026-08-19 Decisions Log) and now blocked on the Dell
  Precision RTX 3080Ti coming online - see Dependencies and Blockers below,
  not something to pick up as "next up" in the usual sense.
- v0.2.0's bare-metal runtime backend (`agent/runtime/baremetal`) is fully
  done, including real-hardware validation against the RTX 4090 laptop -
  see that item's own entry above for the two real bugs found and fixed in
  the process (`/opt/sparky/serviceloop`, `KillMode=mixed`). The
  `sparky-agent setup` subcommand is also done (`agent/provision`, real
  `go test` coverage, verified both directly on that same laptop and via
  the disposable-podman-plus-real-systemd technique - see that item's own
  entry above). Engine-binary provisioning from GitHub Releases is also
  done (`agent/enginetransfer`, `internal/engineprovision` - see the
  2026-08-15 Decisions Log entries for the design and the concrete choices
  settled while building it), with real `go test` coverage throughout
  (including integration tests for the two new repositories against a real
  local Postgres instance). Its HTTP handler and dashboard form landed later
  (the "Engine transfers" sidebar page, 2026-08-19), followed by a dedicated
  "Engine inventory" read-only page for `node_engine_inventory` itself (same
  date) - see those two items' own Decisions Log entries. Still not yet
  exercised against a real published release tarball on real hardware -
  explicitly out of scope for all of that work so far, tracked as its own
  Known Issues row. Per-profile
  engine version pinning - the follow-up deliberately scoped out of that
  provisioning work - is also done (`model_profiles.engine_version`,
  `agent/connection.resolveEngineBinaryPath` - see that item's own entry
  above and its dated Decisions Log entry). v0.2.0's only remaining open
  item is the same Podman/CDI validation as v0.1.0 above - blocked on the
  Dell Precision RTX 3080Ti, not something to pick up as "next up" in the
  usual sense; see Dependencies and Blockers below. The Docker half both
  milestones shared is done, confirmed against real DGX Spark hardware
  2026-08-20.

---

## Open Questions

| # | Question | Raised | Notes |
|---|----------|--------|-------|
| 1 | Exact default for the configurable downsampled-aggregate retention window (raw window is fixed at 6 months). | 2026-08-06 | No default chosen yet - needs a decision before v0.4.0 (Historical metrics), not v0.3.0 as originally noted here - Metrics retention is a v0.4.0 milestone item. |

Two questions originally tracked here have moved on, not been deleted outright:
- "What happens to an active session when a user is removed from the AD access
  group mid-session?" is now tracked in Known Issues and Technical Debt below,
  since the auth work it concerns is actually built now - that table is the more
  current record.
- "Does CDI GPU-passthrough behave identically on Podman across target
  distros/hardware?" has been substantially answered, not left open in its
  original vague form: see the 2026-08-10 Decisions Log entry and the CDI row in
  Known Issues and Technical Debt for the actual empirical finding (which
  Docker API mechanism fails, and how), which is far more specific than this
  question originally anticipated. What remains genuinely open is narrower -
  real target hardware/Podman version - and that's what the Known Issues row
  now tracks.

---

## Decisions Log

This table holds the decisions from 2026-10-01 on. The 171 rows from 2026-08-06
to 2026-09-26 (about 314 KB) are in
[docs/planning/decisions-log-2026-08-to-09.md](docs/planning/decisions-log-2026-08-to-09.md),
word for word and in their original order. Nothing was changed or dropped. To find
a decision, search both files: `grep -n '^| 2026-08-15' PLANNING.md docs/planning/*.md`.
Source comments that cite an entry dated before 2026-10-01 point into that archive.
Add a new row at the end of this table, not in the archive.

| Date | Decision | Rationale | Alternatives Considered |
|------|----------|-----------|-------------------------|
| 2026-10-01 | Models redesign PR 9 of 10 - Profiles' Inventory-driven picker, plus wiring up Profile deletion (both deferred from PR 1's original migration plan to land here, where the picker's own presence check needs them). | Migration `000034` makes `model_profiles.quantization` `NOT NULL` (historical `NULL` rows backfilled to the sentinel `UNKNOWN`, the same one Node model inventory already uses, since the real value genuinely isn't known for a pre-picker row); migration `000035` adds `model_profiles_target_inventory_fkey`, tying `(target_node_id, model_ref, quantization, format)` to Node model inventory's own primary key, RESTRICT, so deleting an entry a profile still references now fails cleanly instead of orphaning it. The FK enforces existence only, not `status = 'present'` - `internal/profiles.Service.resolve` adds a Go-level check via a new `inventoryLookup` dependency (`internal/inventory.Service.Get`, satisfied through a narrow interface to avoid coupling the two packages), returning a friendly "not present in the target node's inventory" error ahead of the raw FK violation. The form's `model_ref`/`quantization` free-text inputs are replaced by a single `entry` value, reusing `internal/httpapi`'s existing `encodeEntry`/`decodeEntry` from the transfer form rather than inventing a second encoding; a new `GET /profiles/inventory-options` partial (same `hx-trigger="load, change from:#target_node_id"` pattern the peer-transfer form already uses for its own cascading picker) lists only that node's present entries. Profile deletion needed no new service logic - `DeleteProfile` was already implemented, `rbac.CanManageProfiles`-gated, and audited as `deleted_profile` since the original Dashboard UI work - only `POST /profiles/{id}/delete` and a confirm-then-POST Delete action on the Profiles page were ever missing. Verified for real against a disposable Postgres and a running server: creating a profile from a present inventory entry succeeds; creating one against a model absent from the target node's inventory is rejected with the friendly error, not a raw FK crash; deleting a profile removes it and writes the audit row; a Developer-tier actor gets 403 from both the form and the new delete route. Two unrelated pre-existing issues found incidentally while verifying against a real database, out of scope for this PR: `TestRunningInstanceRepository_UpdateHealth_HealthyWithDetail` compares `HealthDetail` by raw byte string instead of JSON-semantic equality (`assertJSONEqual`, already used elsewhere in this test package) and is spuriously broken by Postgres's own jsonb whitespace reformatting; `node_network_interfaces_test.go`'s two `ReplaceForNode` tests never clean up the `node_network_interfaces` rows they insert, only the parent node, so `createTestNode`'s own cleanup silently fails on the FK and the node leaks - invisible the first time a fresh disposable database runs the suite, but a reliable `nodes_name_key` collision on a second run against the same database | A fixed enum for quantization instead of the inherited free-text-with-sentinel convention (rejected - breaks from Node model inventory's own established shape for no real benefit); validating the FK triple only in Go, skipping the database constraint (rejected - the FK is what stops a future direct-DB or bypassing caller from producing an orphaned profile, not just the httpapi form path) |
| 2026-10-01 | Models redesign PR 10 of 10 - cleanup, closing out the ten-PR effort. | Dead-reference sweep: `CLAUDE.md`'s sidebar-tier sentence described the pre-redesign Models group (Profiles plus a sidebar-level Transfers entry) - updated to Inventory + Profiles, with a note that the flat transfer-history page is reachable from Inventory's own header link rather than being a sidebar item; its repo-layout tree was missing `internal/inventory` and `internal/modelsource` entirely (both created during this effort, PRs 3 and 7) and still described `internal/transfers` as also owning "node model inventory," which moved to `internal/inventory` in PR 3. `docs/AGENT.md`'s "SSH identity and network interfaces" section (written in PR 5) still said peer-to-peer transfer "is not built yet," true when written but stale since PR 6; reworded to point at the Peer-to-peer model transfer section below it, and corrected the sshd-is-unrestricted claim, since the `Match User sparky-peer` drop-in PR 6 added does restrict it. `ARCHITECTURE.md`'s Manual Tests checklist and `PLANNING.md`'s own Future Ideas entry (both added by the manual-test-plan-followup PR between PR 8 and PR 9) named the redesign's Profiles work and this cleanup PR as still in flight - reworded now that both are done, keeping the broader point (the GUI will keep changing - v0.3.0 clustering is next) since that part was never specific to this redesign. Found but deliberately left alone, out of scope for this PR: `PLANNING.md`'s "Current Sprint / Active Work" section and a Known Issues row both still describe the 2026-09-08 "Level A + Tier 0" live-refresh fix as upcoming work, but that same date's own Decisions Log entries show it was actually completed that day - a pre-existing inconsistency unrelated to the Models redesign, predating it by over two weeks, not touched here. No code changes in this PR - `go build`/`go vet`/`gofmt`/`go test ./...` unaffected | Also updating the unrelated "Level A + Tier 0" staleness found during the sweep in this same PR (rejected - out of scope, a pre-existing issue with its own, unrelated history; flagged to the user instead of fixed unilaterally, per this project's scope discipline) |
| 2026-10-08 | Scan nodes for models on disk that the inventory does not know, and import them (`agent/modelscan`, `sparky-agent scan-models`, `scan_models`/`scan_models_result`, `inventory.Service.StartScan`/`Import`, Inventory page's `/inventory/scan`). | Decisions: (1) the minimum deliverable is the local `sparky-agent scan-models` subcommand, which shares its scanner with the UI flow - it cannot know what the central app knows, so the diff against inventory lives server-side; (2) review-then-import, never auto-import: the agent writes no marker files, a partial download sits under its final name, and format/quantization are guessed from file names (`agent/modelinspect`, planned but never built, would read real file headers), so a human confirms each row and may correct a gguf quantization; (3) migration `000037` makes `node_model_inventory.placed_via` nullable - NULL honestly means "imported, no transfer placed it" - rather than inserting synthetic `completed` rows into Model transfers (which would need a new `transfer_source_type` value and would pollute transfer history); `Upsert` keeps its `placedVia string` signature and maps `""` to NULL, the same empty-string convention `quantization` uses, to avoid touching every caller and fake; (4) Admin and SuperAdmin only (`rbac.CanImportModels`) with no `manage_model_store` grant path, since an import vouches for files nobody has checked; (5) a safety rule found while reading `removeModel`: deleting an entry with whole-repo or `UNKNOWN` quantization removes its entire directory, so an import is refused while such an entry shares a directory with other scanned models, and a gguf quantization must match exactly its own file name - otherwise a later in-app delete would silently remove neighbours; (6) scan results are in memory (15 minute TTL, at most 100 live scans) and the page polls, like the connectivity check, rather than using SSE; per-node in-flight dedupe was dropped in favour of matching a result to scan id plus the sender's authenticated node identity; (7) `scripts/dev-test.targets` (untracked, real LAN addresses, not actually gitignored despite its header) was noticed and deliberately left alone. | Letting an Admin import over an `incomplete` row (rejected for now - the Inventory page already offers delete or resume for those); auto-importing everything found (rejected - wrong guesses would go straight into the profile picker); a standalone bash `find` script (rejected - cannot detect format or quantization reliably and cannot compare against inventory); gating import behind `manage_model_store` like delete (rejected, see 4) |
| 2026-10-08 | `SPARKY_MODEL_STORAGE_PATH` now defaults to `/opt/sparky/serviceloop/models` for every `runtime_backend`, not only `bare-metal` (`agent/config`'s `defaultModelStoragePath`, renamed from `bareMetalDefaultModelStoragePath`). | Found when an Admin scanned the two real Sparks (both `docker` backend, variable unset) and got "model storage path is not configured on this node"; the user's stated expectation was that this optional value defaults. Resolves the Known Issues entry of the same subject, which had framed the choice as either giving `docker`/`podman` the same default or failing fast with a clear startup error - the user chose the default. Reverses the original design comment ("no such default exists for docker/podman, where the value is always operator-configured") and the `TestLoad_NonBareMetalRuntimeBackend_NoModelStoragePathDefault` test that enforced it. The directory exists on every install because `sparky-agent setup` creates `serviceloop`'s home for all backends. Beyond the scan, an empty path also made a docker/podman download fail with an obscure `mkdir ... permission denied` and produced a malformed `":"` container mount on launch, so this fixes those too. `SPARKY_ENGINE_INSTALL_PATH` deliberately keeps its bare-metal-only default: container nodes get engine software from images, not that mechanism. An explicitly set value is never overridden. | Failing fast at startup with a clear "SPARKY_MODEL_STORAGE_PATH is required for this runtime_backend" error (rejected by the user - the value is meant to be optional); defaulting only inside the scan code path (rejected - leaves downloads and container launches broken for the same reason) |
| 2026-10-08 | Containers started by the Docker/Podman backend are now named `sparky-<profile name>-<REF>` (e.g. `sparky-Qwen3-8B-FP8-20261008-100459`) instead of `sparky-instance-<instance id>`, and are found again by a `sparky.instance_id` label instead of by recomputing the name. | Decisions: (1) REF is the instance's `started_at` in UTC (`YYYYMMDD-HHMMSS`) - sortable and readable in `docker ps`, so which container is newest is visible at a glance, and it matches the start time shown in the UI; UTC rather than node-local so a multi-timezone fleet and DST never make names ambiguous. Collisions are not a practical concern: `FindActiveByProfileID` allows one active instance per profile and a relaunch follows the previous one by seconds at the least. (2) The name is built on the server (`internal/lifecycle.containerName`, which has the profile name and the instance row) and sent as the new optional `LoadInstance.ContainerName`; the profile name is sanitized to Docker's `[A-Za-z0-9][A-Za-z0-9_.-]*` and truncated to 40 characters, falling back to `profile` if nothing survives. The agent validates what it receives and falls back to the legacy name rather than failing a launch over a cosmetic name. (3) This revises the 2026-08-12 decision that named a container deterministically from the instance id so nothing had to track a container id: a name containing a profile name and a timestamp cannot be recomputed from the instance id (and the profile can be renamed meanwhile), so Stop/IsRunning/Logs and the `check_instance` reconciliation now resolve the container by the `sparky.instance_id` label (`ContainerList` with a label filter, `All: true` so exited containers are found). The spirit of the old decision holds - neither the agent nor the server tracks a container id of its own. (4) Backward compatibility: a container with no label (started by an older agent) is found under the legacy name, so containers still running across an upgrade stay manageable; a new agent with an old server works (empty name, legacy fallback); an old agent with a new server drops the load (unknown field) - upgrade agents before the server. (5) Verified against a real Podman 4.9.3 API socket with the real backend (not just fakes): the container is created with the descriptive name and both labels, the label filter is honored, an exited container is still found, an unrelated instance id does not match, and a legacy-named container is stopped via the fallback. Docker itself and a GPU engine image were not available to test. | Timestamp plus a short instance id suffix and a short instance id alone (rejected for the user's stated goal: the id says nothing about recency); an in-memory name map in the agent (lost on restart, which defeats the survive-restart design); a `running_instances.container_id` column (rejected on 2026-08-12 and still unnecessary); making the server resend the name on unload/check (it would have to remember it, and the profile may have been renamed) |
| 2026-10-08 | Three container/instance lifecycle problems found while testing and reviewing PR #150 are recorded as Known Issues and made required for the **1.0.0** release (the maintainer's term was initially "MVP"; clarified the same day as minimally viable product, and since all three can happen through normal use they gate 1.0.0, not an earlier milestone): stale containers are never cleaned up, an instance whose container is gone stays `running` and blocks a relaunch, and health reporting is lost for instances that survive an agent restart. | Two product decisions came with them. (1) **Dead health state.** An instance the central app expects to be running whose container or process is not running (exited, OOM-killed, removed) shows health **Dead**, with a red background, instead of being left silently `running`. The row's status stays `running` until the operator clicks **Unload**, which cleans up: `Stop` treats an exited or missing container as success, removes it if present, and the row becomes `stopped`. Dead is distinct from `unhealthy` (the engine is running but its API is not answering). Implications to design for: a new `dead` value for the `instance_health_status` enum (a migration; `ALTER TYPE ... ADD VALUE` has transaction caveats on older Postgres, and SCHEMA.md and `db.InstanceHealthStatus` change in the same PR); a `.status-dead` style reusing the failed red; the periodic health check consulting the runtime (`IsRunning`) when the engine's HTTP check fails, to tell Dead from unhealthy; and the reconnect sweep (`check_instance`) reporting Dead instead of sending nothing, which needs only a runtime check and so works even before the restart-tracking issue is fixed. (2) **GUI log viewer** as a separate 1.0.0 requirement: view, from the UI and for a particular profile, the log of its container or process, including a launch that failed to load and a crash such as an OOM kill, so these can be debugged without shell access. Open design questions: whether the agent fetches the tail on demand over a new request/response command (bounded size; a running instance), whether a bounded tail plus exit reason (exit code, `OOMKilled`, finished-at from the container's state) is also persisted when a launch fails or an instance dies so it survives container removal and an offline node, or both; how this constrains the stale-container cleanup (the container of a failed or crashed instance must be kept, or its log captured, before it is removed); which tier may view logs, since logs can contain prompts, paths and tokens, and whether viewing is audited (reads are not audited by default); size and rate limits, since each view asks a node for data; escaping and ANSI handling of engine output; and covering the bare-metal backend's captured output as well as container logs. | Auto-correcting a gone instance to `stopped` (the first idea, rejected by the maintainer in favour of making the failure visible and letting Unload clean up); leaving the three issues for after 1.0.0 (rejected: each can occur in ordinary use); a log viewer limited to load-time failures (rejected: crashes and OOM kills later in an instance's life need the same visibility) |
| 2026-10-08 | The model id an engine serves - what `/v1/models` reports and what a request's `model` field must be - is now the profile's name instead of the full local model path. The central app passes it to vLLM as `--served-model-name=<name>` and to llama.cpp as `--alias <name>` (`engines.Adapter.BuildLaunchSpec` gained a `servedModelName` argument, supplied by `internal/lifecycle` from `profile.Name`), and the agent's load-time readiness probe now discovers the id from the engine's own `/v1/models` instead of sending the model path. | Requested by the maintainer: the full path is cumbersome to type and looks bad in clients that display the discovered model ids. Decisions: (1) the profile name always wins - a `served_model_name` in a vLLM profile's `engine_params` stays accepted (existing profiles still save and launch) but is ignored, with a log line at launch; chosen by the maintainer over rejecting the key or letting it override. (2) The name must be a valid model id, checked when a profile is created or renamed (`engines.ValidModelID`, trimmed of surrounding whitespace first): segments separated by `/`, each starting with a letter or digit and made of letters, digits and `. _ - :`, at most 64 characters, no spaces or commas. The maintainer asked for this after pointing out spaces are a poor fit for editor extensions such as Cline and Copilot, and chose to allow `:` and `/` as well. Research (engine source and client code) found no evidence that Cline, Continue or Copilot reject spaces, `/` or `:` - they pass the id through - so the rule rests on typing and copy-paste, safe use in command lines, URLs and metrics labels, llama.cpp splitting `--alias` on commas (a comma in a name would have silently become several ids), and Copilot composing its own identifier as vendor/group/id; the `/` and `:` are allowed but the form warns that some clients treat them specially. A profile saved before the rule keeps its row and is refused at launch with a message to rename it (the same check, run again at launch, replacing the earlier dash-only check); no migration rewrites names. Names are unique (the existing constraint), now reported as a clear message rather than a server error, because several profiles of one model need distinguishable ids. The form carries a hint to make names self-describing (model, quantization, engine, what differs) and to avoid ids that some clients treat as OpenAI model names. (3) The agent learns the id by asking the engine (`data[0].id`, falling back to the model path when none is reported) rather than from a new wire field: it needs no protocol change, works against an old or new central app, and stays correct whatever produced the name. (4) A hard break was avoided: the probe used to send the model path as the request's `model`, which vLLM rejects as an unknown model once it serves the profile name, so every load would have timed out; the existing fake engines ignored the field and would not have caught it, so the new tests use a strict fake that returns 404 for a wrong id, with a negative control proving it can fail. (5) Rollout: a new agent works with an old central app; a new central app with an old agent breaks loads, so upgrade agents first. (6) Consequences: it is client-visible (anything hard-coding the old path breaks, and vLLM's `model_name` metrics label changes), running instances keep their old id until relaunched, and renaming a profile applies at its next launch. (7) Not verified: llama.cpp's `--alias` is not confirmed against a real `llama-server` (none was available), and the vLLM `=` form relies on argparse behavior; both need a check on a Spark. (8) Follow-up, not built: a Suggest name button that composes a name from the profile's model, quantization, engine and key parameters, and a same-model view (other profiles of the same model, grouping on the Profiles page, the served id shown on the Profiles page and Dashboard); recorded in Future Ideas. | A new `LoadInstance` field carrying the served name to the agent (rejected: needs both sides upgraded in lockstep and is unnecessary when the engine can be asked); rejecting a saved `served_model_name` (rejected by the maintainer: would break existing profiles until edited); letting an explicit `served_model_name` override the profile name (rejected by the maintainer: the id would not always be the profile name); sanitizing the name into a slug (rejected: the maintainer wants the exact profile name); free-text names with only a dash check (the first version of this change, replaced after the maintainer's objection to spaces); a narrower character set without `:` and `/` (offered, the maintainer chose to allow them); launching a legacy name with a cleaned-up id (rejected: the id would no longer equal the profile name); a migration rewriting legacy names (rejected: can collide and silently changes ids clients use). |
| 2026-10-08 | `sparky-agent setup` joins `serviceloop` to the `docker` group on a docker-backend node, closing the Known Issues row that recorded it (`agent/provision.EnsureContainerRuntimeGroupMembership`). The backend is read from `SPARKY_RUNTIME_BACKEND` in the environment, else from `/etc/sparky-agent/secrets.env`; only the value `docker` triggers the join. | The earlier Known Issues text said to key off `SPARKY_RUNTIME_BACKEND`, but setup runs at package install while `secrets.env` is still the template placeholder, so on a fresh install the backend is not yet known; the operator re-runs `sudo sparky-agent setup` after configuring (every upgrade re-runs it automatically) and setup prints exactly that hint. Chosen by the maintainer over joining whenever the group exists, because `docker` group membership is root-equivalent and a bare-metal node that merely has Docker installed must not hand the agent that. A missing docker group on a docker node is a skipped step with a message, not a failure, so a package install is never blocked. Podman is out of scope: its socket access is not governed by a docker group. | Join whenever the docker group exists, mirroring video/render (rejected: grants root-equivalent access to nodes that do not need it); an explicit `--docker` flag (rejected: easy to forget, which is how the gap arose); making setup fail when the group is missing (rejected: would block installing the package on a host where Docker is installed afterward). |
| 2026-10-08 | Container cleanup and log archive design, settled with the maintainer after three options were weighed for the stale-container Known Issue. (1) **Archive, confirm, then remove**: every path that removes a container - a normal Unload, replace-on-launch of the same profile, a scheduled cleanup, a manual cleanup - first captures the container's log and exit reason (state, exit code, OOM-killed), sends it to the central app, and removes the container only after the central app confirms it stored it; if archiving fails the container stays. (2) **Lines 1 to ALL**: the last N lines, N from 1 to ALL, default 2000; a singleton Admin settings row holds the default (and the schedule), and the manual cleanup overrides it per container. (3) **Scheduled cleanup is server-driven**: the central app, which holds the authoritative list of live instances, sends the agent a sweep naming only containers whose instance is not `starting`/`running`/`stopping`, subject to a configurable minimum age; a preview of what would be removed comes first and doubles as the dry run. (4) **Manual cleanup** is a page listing a node's stale containers (state, exit reason, age) where the operator picks lines per container or one value for all; Admin-gated and audited per container. (5) **Storage**: Postgres, gzip-compressed, one row per archived container (instance, node, profile, container name, state, exit code, OOM flag, lines requested and kept, body); a new migration plus SCHEMA.md. Archives expire on their own retention period (proposed: follow the audit log's, default 12 months, up to 24 or keep forever - to confirm when built). (6) **Viewing**: Developer and above, chosen by the maintainer; engine logs can contain prompt or request content, so this is wider exposure than the audit log's Admin floor and is worth revisiting. (7) **Bare-metal**: archive what the in-memory buffer holds and document the gap (Known Issues); a file-backed, rotated bare-metal log is its own required 1.0.0 milestone item. (8) **Consequences found while designing**: a log can be larger than one WebSocket frame, so ALL needs chunked upload (real protocol work); Docker's `json-file` driver may have rotated old output away, so ALL means everything Docker still holds; a scheduled run has no human actor, so the audit log needs a "system" actor (a small schema addition) rather than recording it as the break-glass account. (9) **Order, each its own PR**: the Dead instance state; archive-before-remove with its storage table, covering Unload and replace-on-launch; health-reporting resume after an agent restart (shares the new `sparky.profile_id`/`sparky.engine_type`/`sparky.port` container labels); scheduled and manual cleanup with the settings and UI. | The stale-container row needed a decision on what happens to a failed launch's container, which the future log viewer also depends on; archiving the log before removal removes the conflict and satisfies the maintainer's audit interest in retaining the full output. Archive-first on every path keeps one rule instead of per-path exceptions. | Replace-on-launch only, agent-side (rejected as the whole answer: misses renamed or deleted profiles and anything never relaunched, but kept as one of the removal paths); a central-app sweep with no preview (rejected: deletes real containers on the server's word, dangerous after a restored backup); report-only with a manual button and no schedule (rejected: accumulation between clicks); log files on the server host or a configurable backend (rejected for now: a second path to back up, and Postgres matches the audit log's retention story); defaulting to ALL or to 200 lines (rejected: 2000 covers load failures and crashes, and ALL stays selectable); file-backed bare-metal logs in the first version (deferred to its own milestone item). |
| 2026-10-08 | Dead instance health state built (`instance_health_status` gained `dead`, migration `000038`), closing the "running instance whose container no longer exists" Known Issues row. The agent reports `dead` when the runtime says an instance's container or process is not running: from the periodic health check (which now calls `runtime.Backend.IsRunning` before probing the engine) and from the reconnect sweep (`check_instance`), which no longer sets the row `stopped`. A missing container now reports `(false, nil)` from `IsRunning`, not an error. `Stop` treats an exited or missing container as success (still removing an exited one), and the bare-metal `Stop` no longer errors for an untracked instance, so Unload clears a dead instance. The row's lifecycle status stays `running`; only the health value changes. | Behavior decided by the maintainer in the Known Issues row (show the instance as Dead in red instead of silently correcting it) so the operator sees a vanished or crashed instance. Unload had to be made reliable for a dead instance or the new state would be a dead end: `Stop` previously failed on a missing container. Dead reuses the existing red status colour (the status palette is locked to the theme system), distinguished by its label from Unhealthy. Verified against a real Podman daemon (exited and removed containers, `IsRunning` and `Stop`) and a real Postgres (`up`, `down` converting a dead row to unhealthy, `up` again); not verified against a real Docker daemon, which the Sparks run. | Setting the row `stopped` on the sweep (the previous behavior, rejected: hides the event); a new lifecycle status instead of a health value (rejected: Dead is an observation about a row the operator still has to unload, and `UnloadInstance` requires `running`); distinguishing exited from gone, or carrying the exit code and OOM flag in the report (deferred: the health detail is numeric-only today; the log viewer and log archive will carry the exit reason); a server-side timeout for a `check_instance` that gets no answer at all, e.g. an unreachable daemon (deferred, still worth considering). |
| 2026-10-08 | Health reporting now resumes for an instance that survived an agent restart, closing that Known Issues row. `agentproto.CheckInstance` gained optional `port` and `engine_type`; `lifecycle.ReconcileNode` fills them from the row's actual port and the profile's engine type; when the agent's `check_instance` handler finds an instance running that it is not tracking, it tracks it and runs the first health check immediately (`agent/connection.resumeHealthTracking`). | The agent's tracking map is in memory only and filled solely by a successful local load, so every agent upgrade or crash-restart froze `health_status`/`last_health_check_at` for whatever was loaded. Chosen: carry the facts in the existing sweep message, over the alternative the Known Issues row offered (recover them from container labels). Reason found while designing: the instance a user has loaded when they upgrade the agent was started by the old agent and carries no `sparky.engine_type`/`sparky.port` label, so labels would fix every restart except the first, and the first is the one that matters; the central app already knows both facts and they work for bare-metal too. Rollout consequence: an older agent rejects the two new fields (payloads are decoded strictly), which stops its reconnect sweep, so upgrade agents first and the server second. Not verified end to end with a real agent restart; the logic is covered by tests including a mutation check, and the daemon calls it relies on were verified for the Dead state. | Container labels (`sparky.engine_type`, `sparky.port`) read back at sweep time, with an inspect-based fallback for unlabelled containers (rejected: more code, two code paths, and the fallback must carry the whole case anyway; the labels remain wanted for replace-on-launch, which needs `sparky.profile_id`); persisting the agent's tracking map to disk (rejected: a second source of truth that can disagree with the central app after a long outage); having the agent ask the central app for its instances (rejected: a new request/response pair for facts the sweep already delivers). |
| 2026-10-09 | Cold storage design for aged audit and metrics data, discussed and decided in outline only; a future feature that is not built yet and is deliberately not tied to the container log archive or any work in progress. Name: **cold storage** (not "archive", which already means the container log archive); a later backend may offer S3 buckets. Decided: (1) the high-volume time-ordered tables (`audit_log`, `metrics`, `gpu_metrics`) move to Postgres native range partitioning by month, so a closed month can be detached and dropped instantly instead of deleted row by row; the maintainer approved partitioning and left the best-practice details to the implementer (the partition key must join each table's primary key, so `audit_log`'s uuid key becomes uuid plus `created_at`). (2) Cold storage copies a closed month out first, verifies the copy (row count and checksum), and only then, if the job's remove flag is set, detaches and drops the live partition - the same copy, confirm, then remove rule as the container log archive; the run itself is recorded in the audit log before anything is removed, and data newer than a minimum age is never touched. (3) Metrics are downsampled on the way out into fixed time buckets whose width is configurable between 30 seconds (minimum) and 5 minutes (maximum), and no bucket may be narrower than the node's telemetry poll interval; the default width is not chosen yet. One row per node, GPU, running instance and bucket, storing the minimum and maximum of each reading (utilization and memory) so spikes and the instance correlation survive. The maintainer decided the average is not stored: it is computed when displayed, on the grounds that it never changes. Caveat recorded for review: a mean cannot be recovered from a minimum and a maximum (their midpoint is not the average of a spiky signal), and once the raw rows are dropped it cannot be recomputed, so keeping the sum and the sample count per bucket (two small columns) is the only way to display an exact average after the remove flag has run; the decision stands as the maintainer stated it unless they choose to add them. Estimated sizes, not measured: at the 5 second poll interval one series is 535,680 raw rows in 31 days, against 89,280 rows at 30 second buckets (6 times fewer) and 8,928 at 5 minute buckets (60 times fewer); a worst-case fleet of 5 nodes with 8 GPUs each is about 21 million raw `gpu_metrics` rows a month (roughly 2 to 3 GB with indexes), about 3.6 million at 30 seconds and about 360 thousand at 5 minutes. Audit rows and container logs are never downsampled, only moved. (4) Nothing enforces retention today: `audit_settings.retention_months` is only displayed on the Settings page (nothing can change it, and no job deletes anything), and metrics retention is the unbuilt v0.4.0 item, so this feature or a plain expiry job would be the first enforcement. Still open, deferred with the feature: whether cold-stored data must be searchable in the GUI or only restorable on request; where it lives (files on disk or NFS, an `archive` schema in the same database, later S3) - a separate Postgres database per period was weighed and not recommended; which datasets are in scope beyond audit and metrics; and whether the remove flag is Admin-only or SuperAdmin-only. | The stated goal is to keep the live tables small and fast for day-to-day queries without losing history; partition detach does that with no large DELETE, no table bloat and no vacuum pressure, and the copy-first rule protects an audit log that is meant to be append-only. Downsampling with min and max keeps the facts an operator investigates (a utilization spike, a memory peak before an out-of-memory kill) that a plain average would hide; a configurable bucket lets an installation trade detail against size. | A new Postgres database per period (rejected: needs the CREATEDB privilege, cannot be queried across databases from the GUI, and adds another thing to back up); an `archive` schema as the only destination (kept as an option, since it does not shrink the database or its backups); deleting aged rows with a plain scheduled DELETE (rejected: bloat and vacuum cost on tables this large, and no copy); a single fixed hourly average (rejected: hides spikes, and the maintainer wants a 30 second to 5 minute bucket); storing the average as well as min and max (not chosen by the maintainer, see the caveat in the decision); calling the feature archive (rejected: collides with the container log archive). |
| 2026-10-09 | Container log archive built for the Unload path (step 1 of the lifecycle checklist; failed launches, replace-on-launch, the live log view and retention are the next two PRs). On Unload the agent halts the instance, reports `stopped`, then reads the container's last 2000 lines and exit reason, gzips them, uploads them in chunks, and removes the container only after the central app confirms it stored the log. Decisions: (1) `runtime.Backend` gained `Halt` (stop, keep), `Capture` (log plus state, exit code, OOM flag, times; `Tail: all` when lines is 0, capped at 32 MiB keeping the newest) and `Remove`; `Stop` stays as Halt plus Remove. Bare-metal keeps the process record on Halt so Capture can read the 16 KiB buffer, and drops it on Remove. (2) Two new message types rather than new fields on existing ones, so an older peer ignores them instead of rejecting a payload: `container_log_chunk` (agent to server, at most 16 KiB of gzip per chunk, about 22 KiB on the wire, with the container description on the first chunk and total size plus SHA-256 on the last) and `container_log_ack` (server to agent). Chunking, not raising the read limit, because the limit is per direction and an older server would still close the connection on a large message. (3) The server (`internal/containerlogs`) only buffers on the node's read loop, rejects out-of-order, oversize (16 MiB compressed, 64 MiB expanded), non-gzip or mismatched uploads, allows four unfinished uploads per node and drops idle ones after two minutes, and stores and acks off the read loop; the stored size is measured by decompressing, not the agent's claim. The node comes from the authenticated connection and a log is linked to a profile only through an instance that belongs to that node. (4) Maintainer decision: if the upload is not confirmed within 30 seconds, is refused, or fails, the stopped container is kept and Unload still reports `stopped` (the engine really is down); against an older server nothing is ever confirmed, so containers pile up as before until it is upgraded (agents first, then server). (5) Maintainer decision: viewing logs is not audited (the policy that reads are never recorded); Developer and above can view (`rbac.CanViewInstanceLogs`). (6) The table `container_log_archives` (migration 000039) has no inbound foreign keys and plain uuids for instance and profile so it can be moved or expired on its own, matching the cold storage outline; retention (mirroring the audit log, 12 months default up to 24) and its first-ever enforcement job are in the third PR, so for now stored logs are not expired. (6b) Known limits: an interrupted upload is not resumed; a failed archive on bare-metal leaves a small in-memory record. | The stale-container Known Issue and the maintainer's wish to debug a failed or crashed engine both depend on keeping the log; archiving before removal makes removal safe on every path, and halting before capturing gives a complete log of a container that was still running. Reporting `stopped` before archiving keeps the operator's view honest and prompt: the GPU and port are free as soon as the engine is down. New message types are the only change that keeps old and new agents and servers from breaking each other during a rolling upgrade. | Raising the WebSocket read limit with `SetReadLimit` (rejected: only helps the side that sets it, and an older server would close the connection on the first large message); failing the Unload when the archive is not confirmed (rejected by the maintainer: the Dashboard would say something untrue about a model that is stopped); removing the container after a timeout anyway (rejected by the maintainer: gives up the no-removal-without-a-stored-log rule whenever the server is slow or old); writing chunks to Postgres as they arrive (rejected for now: more writes on a small, rare path, and an in-memory cap bounds the cost); foreign keys to instances and profiles (rejected: instance rows and profiles can be removed and the archive must outlive them); auditing log views (rejected by the maintainer). |
| 2026-10-09 | Failed-launch cleanup and replace-on-launch built (the second step of the container lifecycle checklist; the live log view and retention are the third PR). A launch that fails to start, or starts and never becomes ready, is reported failed first and then its container is stopped (a hung engine gives back its GPU memory and port), archived with reason `failed_launch`, and removed only after the central app confirms it stored the log. Before a profile's new container is created, the agent finds every container labelled with the same `sparky.profile_id`, stops it, archives it with reason `replaced`, and removes it. Decisions: (1) the launch is reported failed before the cleanup starts, so the operator is not kept waiting on a container stop and an upload; the cleanup then runs in the same goroutine so shutdown waits for it. (2) `LoadInstance` gained `profile_id` (strictly decoded, so agents are upgraded before the server); an empty one (an older server) skips replacement. The label value is checked before it becomes a label or a daemon filter. (3) Replacement skips the instance being launched and any instance the agent itself tracks as running; it does not block the launch if the lookup, the stop or the archive fails, and a stale container whose log could not be stored is kept (stopped), never removed. (4) Only containers carrying the new label can be found, so containers from before it existed and containers of a profile that was deleted or renamed are left for the scheduled and manual cleanup (step 2); a container on a different node than the profile's current target is likewise out of reach. (5) New `runtime.Backend.InstancesForProfile` (containers lists by label including stopped; bare-metal returns none, since its processes are tracked in memory and cleared by Remove). (6) The Profiles page shows each profile's last finished instance (stopped or failed, with the first line of its failure message and a link to its archived log) when it has no active instance - the first place an instance's `error_message` is displayed anywhere; the link is shown only to viewers allowed to read logs. Known limits: a profile launched on a new node leaves the old node's containers behind; two launches of the same profile cannot overlap (the central app refuses the second), so replacement never races a live engine. | A failed launch's container was the reason the stale-container issue could not simply be fixed by removing it (the log is the evidence), and archiving first resolves that for every path. Replace-on-launch is the cheapest answer to the maintainer's concern that older containers keep stale command lines: it needs no schedule and no preview, because the central app has already guaranteed nothing is running for the profile. Showing the last run closes the gap that a failed launch was invisible after the instance row stopped being active. | Removing a failed launch's container immediately without archiving (rejected: loses the evidence the log viewer exists for); waiting for the failed result until the cleanup finishes (rejected: a hung engine's stop alone can take ten seconds, and a slow server up to thirty more); a server-directed cleanup command per failed instance (rejected: the agent already holds everything needed, and a new message pair would need its own acknowledgement); labelling every container with its profile name instead of its id (rejected: names change and are free-form). |
| 2026-10-09 | Live container log view, container log retention and its expiry job built (the third and last of the planned container log PRs; scheduled and manual cleanup and file-backed bare-metal logs remain). (1) **Live view**: `GET /instances/{id}/logs?lines=N` for Developer and above asks the instance's node for its current output over a new `fetch_logs` message and shows the reply (HTML-escaped, ANSI stripped, last 5000 lines at most, 100 to 5000 lines selectable, a Refresh link). The node answers with the same `container_log_chunk` series an archive uses, tagged with the request's `fetch_id` (an optional field added to the chunk), so the reassembly, size caps and verification are shared; nothing is stored and no confirmation is sent. The page waits up to 15 seconds; a request a node never answers (an older agent ignores `fetch_logs`) times out with a clear message. At most two live requests per node and eight overall are in flight. A reply is accepted only from the node the request went to and only while someone is waiting. When the live read fails (node offline, container gone, agent silent) the page says why and links the instance's newest saved log. Logs links appear on the Profiles page (active instances) and the Dashboard's running instances, only for viewers allowed to read logs; viewing is still not audited (maintainer decision). (2) **Retention**: new singleton table `container_log_settings` (migration 000040, retention months 1 to 24, default 12, mirroring the audit log's range as the maintainer chose), editable by an Admin on the Settings page and audited as `updated_container_log_retention` (a failed audit write reverts the change); a daily job, started one minute after the server starts, deletes archives older than the period. A run that deletes anything is audited as `expired_container_logs` with a null actor that is not the break-glass account, which this change defines to mean the system itself (SCHEMA.md Audit log); the record follows the delete because the count is not known before, and a failure to write it is logged and returned. This is the first retention enforcement in the project: the audit log's own retention is only displayed and is still not enforced, and metrics retention is still the unbuilt v0.4.0 item. (3) **Correction**: an earlier entry (the cold storage outline) said the audit retention setting is saved by the Settings page; it is displayed read-only, with no write path anywhere. Known limits: a live read of a bare-metal instance returns only what the 16 KiB in-memory buffer holds; the live page is read on demand and does not tail; an older agent makes the live page time out rather than fail fast. | The maintainer asked for the log viewer to cover running instances as well as removed ones, and chose the audit log's retention behaviour for saved logs. Reusing the archive's chunk framing for the live reply avoids a second reassembly path and its caps; an on-demand read with a short timeout and in-flight limits keeps a refreshed page from piling work onto a node; a system audit record for expiry satisfies the rule that no state change goes unaudited without inventing a new actor table. | Streaming a live tail over the WebSocket or SSE (deferred: not needed to debug a failed or crashed instance, and every open tail would hold an agent request); a separate message type for the live reply (rejected: a second reassembly path with the same limits); raising the WebSocket read limit (rejected, as for the archive); no retention enforcement until the cold storage feature (rejected: saved logs would grow without bound in the meantime); auditing expiry with the break-glass flag (rejected: it would misattribute a scheduled job to a person's emergency account); keep-forever as a retention choice (rejected by the maintainer: mirror the audit log, 1 to 24 months). |
| 2026-10-13 | Podman CDI GPU passthrough: root cause found and fixed at the backend level; the broader validation continues. (1) The maintainer's `podman run --device nvidia.com/gpu=all` worked on the RTX 4090 laptop once a parseable CDI spec was in `/etc/cdi`; the earlier failure was configuration, not Podman. `nvidia-ctk` 1.20.1's auto-generated 0.7.0 spec in `/var/run/cdi` contains `additionalGids`, which Podman 4.9.3 rejects (debug-level log only), so Podman ignores that file. (2) The agent's request through the Docker-compatible API was nonetheless dropped: with the working spec present, `DeviceRequests{Driver:"cdi"}` gave a container with no GPU, no error and no injected devices; `HostConfig.Devices` with the CDI name still fails a `stat()`; two further `DeviceRequests` variants were also dropped. This reverses the 2026-08-10 note's uncertainty: that finding was made with no GPU and no spec and could not be proven then; it is now proven. (3) Podman's native libpod create call resolves the CDI name (`devices:[{"path":"nvidia.com/gpu=all"}]`, API path `/v4.0.0/libpod/containers/create`; the unversioned path 404s on 4.9.3): the GPU is visible and inspect lists 7 injected devices. Chosen by the maintainer: create a container that needs a CDI GPU through the native API (`agent/runtime/containers/libpod.go`, plain HTTP over the same socket, no new dependency), keep everything else on the compat API (verified to work on a natively created container), leave Docker untouched. (4) Podman rejects a shm size under host IPC in both APIs; the native create drops the size then. (5) Verified through the real `Backend` against a real rootless Podman 4.9.3 daemon: GPU visible, read-only bind mount enforced, image ENTRYPOINT preserved with Sparky's args replacing CMD, env and labels applied, port mapping, host IPC with shm size, Stop leaves nothing and `IsRunning` then reports not running; negative control sees no GPU. The same four tests were then run as root against the rootful system socket (`/run/podman/podman.sock`) with identical results (the image-entrypoint test took 91s only because the rootful image store had to pull nginx); the rootful CLI baseline shows the same CDI spec behavior. Not verified: other Podman versions, packaged agent as `serviceloop`, SELinux, full stack. (6) Open design work approved but not yet built: agent-side GPU checks (per-launch guard, node-level probe reported to the server, `sparky-agent check-gpu`) and Podman provisioning in `sparky-agent setup` for rootless and rootful. Rollout: the agent must be upgraded; the server is unaffected. | The 2026-08-10 conclusion that the compat API could not do CDI looked likely but had never been shown on a host with a GPU and a spec; showing it was necessary before building a workaround, and the same test found the host-IPC refusal and the spec-version pitfall. The native-API create was chosen because it is the only path that worked, keeps Docker and every non-create call on one code path, and adds no dependency. Inspect-reported devices are a reliable signal for the planned per-launch guard (Docker's inspect reports `DeviceRequests` instead, to be confirmed on the Sparks). | Shelling out to `podman run` (rejected: abandons the one-API design, needs the binary on the agent's PATH, brittle ports and errors); waiting to test Podman 5.x (rejected for now: untestable on this host, would not help nodes on 4.x); reimplementing CDI by reading the spec and passing concrete `/dev/nvidia*` and mounts through the compat API (rejected: fragile, duplicates the toolkit); the Podman bindings module (rejected: large new dependency for one call). |
| 2026-10-13 | GPU passthrough is verified, not trusted: a per-launch guard and `sparky-agent check-gpu` (new `agent/gpucheck`), for Docker and Podman nodes, agent only. (1) `runtime.GPURequest(backend)` is now the single definition of the GPU request (moved out of `agent/connection`), shared by launches, the guard and the probe, so the diagnostic sends exactly what a launch sends. (2) Per-launch guard: after `Start`, `runtime.GPUVerifier.VerifyGPU` (implemented by the containers backend only) inspects the container - Podman's injected `HostConfig.Devices` must be non-empty (found on a real daemon: 7 devices for `nvidia.com/gpu=all`, none when the request was dropped), Docker's `DeviceRequests` must hold a GPU request. A definite verdict (`runtime.ErrNoGPU`) fails the launch before readiness with a message naming `check-gpu`, and the container is cleaned up by the existing failed-launch path; any other error (daemon unreachable) is logged and never fails a launch. (3) `check-gpu` runs a short container with `nvidia-smi -L`, always removes it, maps failures it has seen to hints, and reads the backend, `DOCKER_HOST` and `SPARKY_GPU_CHECK_IMAGE` from the environment or `secrets.env` so it runs as the service account before the node is configured (exit 0 ok or not applicable, 1 failed, 2 configuration). The probe is labelled `sparky.probe`, not `sparky.managed`, so the container cleanup design cannot sweep it. (4) Verified on a real rootless and a real rootful Podman 4.9.3 daemon through the real backend and the built binary: ok on a working node; a Docker-style request sent to a Podman daemon fails with a hint (negative control); an unprivileged user pointed at the rootful socket fails with the permission error and the socket hint, which reproduces exactly what `serviceloop` hits today and is the case the planned Podman provisioning must fix. An attempt to simulate a missing CDI spec through `CONTAINERS_CONF` did not take effect, so the "unresolvable CDI devices" hint is covered by a unit test on the real error text (confirmed on a real daemon: it appears when the container is started), not through the CLI. Not built yet from the approved plan: the node-level probe reported to the server (protocol message, migration, Nodes page badge and Re-check), and Podman provisioning in `setup`. | The silent GPU-less start was the real defect behind the Podman CDI work, and a check that sends a different request than a launch could pass while launches fail. Failing on a verdict only, never on an inability to check, keeps a flaky daemon from turning a good launch into a failure; it is the same rule as the Dead state. Putting the probe in its own label keeps a diagnostic container from being treated as an engine container by cleanup. | Probing with an in-container `nvidia-smi` exec on every launch (rejected: heavier, needs exec attach, and inspect already gives a reliable signal); having the daemon-side probe block loads when it failed (rejected by the maintainer: warn only); running `check-gpu` from `setup` (rejected: the secrets file is not filled in yet at install time; `setup` prints the command instead). |
| 2026-10-23 | The Docker side of the GPU passthrough guard and `sparky-agent check-gpu` is verified on a real DGX Spark, closing the Known Issues row that tracked it. Run by hand with a build of this branch's agent (the installed service was not touched): NVIDIA DGX Spark, GB10, aarch64, Ubuntu 24.04.4, DGX OS 7.5.0 (OTA 2026-07-16, software build 7.2.3), Docker server 29.2.1. `SPARKY_RUNTIME_BACKEND=docker sparky-agent check-gpu --image nvcr.io/nvidia/vllm:26.06-py3` (the Sparks are airgapped, so the probe used an image already on the node instead of the default `ubuntu:24.04`) printed `OK: a container started the way Sparky starts engines sees 1 GPU(s)` and listed `GPU 0: NVIDIA GB10`. That container is created through Sparky's own Docker code path, and the per-launch guard runs before the probe, so the guard's Docker branch accepted a real container. The image's entrypoint printed its banner ahead of the `nvidia-smi -L` line; the GPU count was still parsed correctly. `docker inspect` of a `docker run --gpus all` container showed `HostConfig.DeviceRequests` = `[{"Driver":"","Count":-1,"DeviceIDs":null,"Capabilities":[["gpu"]],"Options":{}}]` - an empty driver, unlike the `Driver: "nvidia"` Sparky's own request produced on 2026-08-30. The guard accepts either a `nvidia` driver or a `gpu` capability, so both shapes pass. `docker info` on this Spark lists only the `runc` runtimes, with no `nvidia` runtime registered, and GPU passthrough works anyway (Docker's built-in `--gpus` handling). Not verified: a real profile launch through the packaged agent (the optional second stage was not run); the `docker inspect` of a container the agent itself created on this run (the guard accepting it is the evidence); the Docker error-text hints in `gpucheck.hintFor`, which stay documentation-derived because the failure cases are not provoked on a working node - and the "unknown or invalid runtime name: nvidia" hint in particular may not match how this Spark is configured, since it has no registered `nvidia` runtime. | Closing the row on the pasted output rather than on a full launch: the risk the row tracked was the guard failing every good Docker launch, and a probe created through the agent's own code path passing the guard on real hardware answers that directly. A real launch is still worth doing in the next fleet pass. | Running the optional second stage first (deferred: it touches a node that may be in use, and the guard's verdict is already observed); rewriting the `nvidia` runtime hint now (deferred: the handoff rule is to change hints only on observed error text, so it is left for the maintainer to decide); recording the verification as VERSION-neutral docs only (chosen: no agent behavior changed) |
| 2026-10-26 | Alerts: an in-app inbox for things that need a person's attention, designed with the maintainer and built as PR 1 of an ordered series (see Current Sprint). (1) **Model**: `alerts` rows (kind, severity info/warning/critical, title, body, optional object link, a `dedupe_key`, first and last raised times, occurrence count, resolved time and resolver), `alert_audiences` (each row is a user or a tier, where a tier means "this tier and above" as everywhere else; an application group is added by PR 2), `alert_user_state` (per-user read and dismissed times, created lazily) and a singleton `alert_settings` (retention 1 to 24 months, default 12, the same range as the audit log and the container logs, enforced by a daily job on the container log retention pattern). A partial unique index on the dedupe key among unresolved alerts makes a repeat bump the count instead of adding a row; a repeat after resolution is a new alert; a severity increase makes the alert unread again. (2) **Dismiss and resolve**: dismiss hides an alert for one user; resolve closes it for everyone and is allowed to an Admin, or to the sole addressee of an alert addressed to exactly one user. A condition clearing resolves its alert automatically. (3) **UI**: an Alerts entry at the top of the sidebar with an unread badge (hidden at zero), and an inbox page with Unread / All / Resolved tabs and a list/detail layout like a mail client, repeats collapsed into one row with a count, and select-many mark read and dismiss. Opening the detail pane marks the alert read through a CSRF-protected POST, never through a GET with a side effect. The badge refreshes on an `alerts_changed` server event; events carry no user, so each browser refetches its own count. The break-glass SuperAdmin has no user row, so it sees Admin-tier alerts with no stored read state. (4) **Audit** (maintainer decisions): every user action on an alert is audited - `read_alert` (only the unread-to-read transition), `marked_alert_unread`, `dismissed_alert`, `resolved_alert`, `marked_all_alerts_read` (one entry carrying a count), `updated_alert_retention`, and the system's `expired_alerts`. Listing alerts and the unread badge are not audited: like reading a mail subject line without opening the message. A system-raised alert and its automatic resolve are also NOT audited - the alert row is the record and the triggering event is usually audited already; this is an explicit exception to "every state change is audited", approved by the maintainer. Separately, opening or exporting the Audit log page is to be audited (built with the auditor work, PR 5), a deliberate exception to "viewing is not logged". (5) **First producer**: an instance going Dead raises an alert to the user who started it and to the Admin tier, resolved when the instance is unloaded, so PR 1 exercises user and tier audiences and automatic resolution end to end. | Operators need a durable, addressable record of problems that nobody was watching the Dashboard for; the in-process events broker is a signal with no history, so it cannot hold one. One shared alert with per-user state lets a team alert be read or dismissed per person but resolved once for everyone. Deduplication keeps a recurring scan result from flooding the inbox. Auditing the user's actions on alerts (reads included) serves the maintainer's "track when users take any action" requirement without logging every inbox refresh. | One alert row per recipient (rejected: a team alert would be duplicated per Admin and could not be resolved once); marking read on a GET (rejected: a state change on a GET bypasses the CSRF rule and fires on prefetch); auditing system-raised alerts (rejected by the maintainer); letting any audience member resolve for everyone (rejected: a Read-only user could close a tier-wide alert); delivering alerts only by email (rejected: no durable in-app record, and email is optional per deployment). |
| 2026-10-26 | Application groups (PR 2 of the alerts series): an Admin or PowerDev creates a named application group and maps it to one or more specific AD groups; a user is a member when they belong to any of the mapped groups (for example "Data Analytics" = Team-Alpha plus Team-Bravo). The maintainer rejected a catalog of every AD group users belong to, because a large organization has hundreds and listing them would expose group names to everyone who manages groups. Instead the creator searches AD by name (service account, results capped, nothing listed unprompted) and the chosen group is confirmed to exist before it is saved. Membership is evaluated only for mapped AD groups, at login and at the existing hourly recheck, using the same matching-rule-in-chain check the login gate uses. Accepted limits: a user who left an AD group and is inactive keeps stale membership until their next recheck, and a person who has never logged in has no user row and cannot be addressed. A background directory sync is a possible later addition. Local-only accounts have no AD groups, so an Admin may add them to an application group manually. Creating, editing, mapping, unmapping and every membership edit are audited. The group becomes the third alert audience type and is the foundation for team-shared scheduled loads. | Mapping several AD groups to one application group lets the team structure in the application differ from the directory's, which is what the maintainer asked for. Evaluating only mapped groups stores the least directory data and reuses a check that already exists. | Discovering and cataloging every group at login (rejected by the maintainer: hundreds of names, privacy exposure); a one-to-one alias for an AD group (superseded by the many-to-many mapping); a live directory lookup at every send (deferred: an LDAP query per alert); a background membership sync now (deferred: more code and LDAP load for a small gain); excluding local accounts entirely (rejected by the maintainer: deployments without AD still need groups). |
| 2026-10-26 | Stale container monitoring (replaces step 2 of the 2026-10-08 lifecycle checklist; PR 3) and the shared scheduler. (1) A new Admin setting, **Stale container monitoring**, with three modes: **None** (the default), **Report** (scan on a schedule and raise alerts) and **Prune** (scan on a schedule and remove stale containers). Report and Prune require a schedule, either chosen weekdays at chosen times, or every N days where the first scan runs when the settings are saved. Enabling Prune requires an explicit confirmation in the UI the first time. The manual cleanup page (preview, lines chosen per container, Admin only, audited per container) stays as designed on 2026-10-08. (2) The server triggers every removal; the agent never decides alone. The safety rules are unchanged: never touch a container whose instance is starting, running or stopping, and never touch a container that is not Sparky's. A legacy `sparky-instance-<id>` container with no label is removed only if it has exited. (3) A container whose log cannot be archived is retained for manual inspection and raises a warning alert per container. Report raises one summary alert per node per scan with a link to the preview; Prune raises an info alert summarizing what it removed. (4) **Scheduler**: a small shared component (`internal/schedule`) built here and reused for scheduled model loads later. There is one global timezone, set by an Admin as an IANA name and defaulting to UTC, used to interpret every schedule and to show times in emails; this suits organizations that standardize on one timezone for syslog and other messages. A run missed because the server was down runs once at startup if it is less than one interval overdue, and never twice; a local time that does not exist (a daylight saving gap) runs at the next valid minute, and a repeated time runs once. | Seeing what would be removed before trusting automatic deletion is the safe order, so Report precedes Prune and None is the default. One scheduler avoids a second ad hoc timer for scheduled loads. Keeping a container whose log was not saved honors the earlier rule that a container is removed only after its log is stored. | Agent-decided removal (rejected by the maintainer: the server triggers all removals); removing a container whose archive failed (rejected: the log would be lost); a per-user display timezone (not now: one global setting is enough); a free-form cron expression (not offered: the two schedule forms cover the stated need and are easier to validate); removing legacy unlabeled containers regardless of state (rejected: could touch a live engine from an older agent). |
| 2026-10-26 | Email delivery, auditor access, scheduled loads, and the build order for this series. (1) **Email** (PR 4) supports only a properly configured SMTP relay, either with authentication or an anonymous relay that whitelists the server's address. Sending directly to recipients' mail servers was considered and rejected: deliverability needs SPF, DKIM and reverse DNS, the standard library cannot DKIM-sign, outbound port 25 is commonly blocked, and a local MTA such as postfix or msmtp on localhost covers the homelab case. TLS modes are none (for a relay on localhost or an internal network), STARTTLS and implicit TLS, with an optional custom CA file and no skip-verification option; Go's `net/smtp` is enough, so no new dependency. Host, port, TLS mode and from-address live in the Admin settings; the SMTP password comes from an environment variable and is never stored in the database; a new `SPARKY_PUBLIC_URL` gives emails their links. Delivery goes through a queue with retry and recorded failures, so a mail outage never blocks the application. Users get an email address (the AD `mail` attribute cached at login, or entered by a local user) and preferences (minimum severity, immediate or digest); the default is warning and critical by email with info alerts in-app only. Emails carry a summary and a link, never log or prompt content. (2) **Auditor access** (PR 5): Read-only is not enough for an independent auditor, because the Audit log, Users & permissions and Settings pages are Admin-only, and Admin would breach least privilege and segregation of duties. A per-user capability granted to a Read-only user (the existing permission override pattern; working name `view_audit_evidence`) gives read-only access to those pages plus an audit log export, with an optional expiry date on the grant, no container log contents and no changes. Opening or exporting the audit log is itself audited. This is access design, not a compliance guarantee: what a SOC 2 or ISO 27001 auditor asks for depends on the auditor and the scope. (3) **Scheduled loads and reminders** (PR 6, later) depend on the not-yet-designed profile scheduling feature. The maintainer wants a team's scheduled loads to use a pool of tokens shared only with members of an application group; what a "token" is has not been defined yet and must be settled before that item. (4) **Order, one PR each**: 1 alerts core, 2 application groups, 3 stale container monitoring and the scheduler, 4 email delivery, 5 auditor capability, 6 scheduled loads and reminders. Email is not a prerequisite for any earlier step, because alerts are useful in-app alone. | A relay is the standard way for an application to send mail from an organization, and a local MTA gives a single-host deployment the same path. A capability matches the existing per-user grant pattern and fits a role that sits beside the tier ladder, not above or below a rung of it. | Sending directly to recipients' mail servers (rejected, reasons above); OAuth-based SMTP such as Exchange Online or Google Workspace (not supported: it needs more than the standard library and would be a separate dependency decision); a new Auditor tier (rejected: tiers are an ordered ladder and an auditor is parallel to it); giving auditors Admin (rejected: breaks least privilege and segregation of duties); a skip-certificate-verification option (rejected: removes the point of TLS). |
| 2026-10-26 | Alerts core built (PR 1 of the series above; 0.2.14, migration 000041). Package `internal/alerts` (service, retention), repositories `db.AlertRepository` and `db.AlertSettingsRepository`, the Alerts pages and Settings section in `internal/httpapi`, the sidebar badge, and the first producer in `internal/lifecycle`. Choices settled while building, beyond the design entry: (1) the unread badge counts alerts that are open and unread; a resolved alert leaves the badge and moves to the Resolved tab; the Unread tab is the same set, All is everything not dismissed, Resolved is the resolved ones. (2) Dismiss is permanent for that person and hides the alert in every view; there is no un-dismiss screen (the repository can undo one only to revert a failed audit write). (3) A repeat of an open alert updates its title and body, adds any new audiences, and only a higher severity makes it unread again; a same-severity repeat never does. (4) The break-glass SuperAdmin sees Admin-tier alerts and can resolve them (audited as the SuperAdmin), but has no read state: its badge is 0, its Unread tab is empty, and read, unread, dismiss and mark-all do nothing and are not audited. (5) The "instance is dead" alert is raised on the transition into Dead, found by reading the instance's previous health before the new report overwrites it, not on each minute-by-minute report that follows; it goes to the person who started the instance and to the Admin tier, is critical, and is closed by any later non-dead health report or by a stopped or failed instance result. If raising it fails at that moment it is logged and not retried, because the instance's next report finds it already dead; the Dashboard still shows it dead. (6) Opening an alert in the page marks it read through a CSRF-protected POST that the opened pane fires on load (only while the alert is unread, so it does not loop with the refresh it causes), never through the GET; the POST answers 204 and the `alerts_changed` event it publishes refreshes the page and the badge. Because an open unread alert marks itself read, Mark unread closes the pane instead of reopening it. (7) `New` in `internal/httpapi` and `lifecycle.NewService` each gained one parameter, and the events broker is now created earlier in `main.go`, because the alerts service publishes through it and the lifecycle service raises through the alerts service. **Verified**: unit tests with fakes for the service rules (audit only on a real change, revert when the audit write fails, who may resolve, the SuperAdmin's no-ops, retention) and for the producer; repository tests against a real Postgres 16 (visibility by user and tier, dedupe and escalation, read and dismiss, cascades, the CHECK constraints), with all 41 migrations applied and migration 000041 rolled back and re-applied; handler tests; `go test -race ./...` with a database; then a real `sparky-server` against that database, driven over HTTP as a local Admin, a local Developer and the break-glass account: the inbox and badge, an alert body containing a `<script>` tag shown inert, a GET changing nothing, one audit row and one `alerts_changed` event for the first read and none for a repeat, dismiss, resolve, bulk and mark-all (one audit entry with the count), a Developer unable to see, dismiss or resolve alerts not addressed to them and unable to change retention, requests without a valid CSRF token refused with no audit row, the retention job removing an aged alert and recording `expired_alerts` with no actor, and a headless Firefox loading the real page where the pane's own htmx request fired the mark-read with its CSRF header (one `read_alert` row), plus a screenshot of the layout. **Found and fixed in manual testing afterwards (a first pass that only requested pages by URL had missed both)**: the inbox's row links sat inside the bulk form, whose `hx-swap="none"` they inherited, so clicking an alert fetched it and showed nothing; and Mark unread reloaded the page with the alert still open, which re-fired the pane's mark-read and undid it, so Mark unread now closes the pane. A select-many Mark selected unread was added at the same time. Both are covered by regression tests, and a click-through in a real headless Firefox (23 checks: open, live badge and list refresh from another session, mark read and unread, dismiss, resolve, tabs, select-many read and unread, mark all read, with audit rows counted) and a second run with a real agent, a stand-in engine process killed with SIGKILL and a browser watching (the badge rose on its own, only the starter and the Admin tier received it, it stayed one occurrence while dead, and unloading cleared it) both pass. **Not verified**: behavior on a narrow screen and with a real container runtime and a real engine rather than a stand-in process; concurrent users beyond two sessions of one account. | The design called for one real producer so the whole path is exercised; the Dead state already existed and is the cheapest one that needs no new agent or protocol work. Reading the previous health before the update is the smallest way to raise once per death without a new column. Keeping the pane's mark-read a POST is what the CSRF rule and the maintainer's decision to audit reads require. | Raising the dead alert on every health report and relying on the dedupe key alone (rejected: it would bump the occurrence count every minute and write a row per minute for as long as the instance stays dead); recording the SuperAdmin's read state somewhere (rejected: it has no user row, and the SuperAdmin is a recovery account, not a day-to-day inbox); an un-dismiss screen (deferred: not in the agreed scope); making a resolved alert count toward the badge (rejected: the badge means something needs attention); a separate `GET /alerts/{id}` partial for the detail pane (rejected: the page refetch the live updates use would then drop the open alert, so the selection lives in the URL instead). |
| 2026-10-26 | Application groups built (PR 2 of the series above; 0.2.16, migrations 000042 and 000043). Packages `internal/groups` (service), `internal/auth` (`GroupDirectory`, implemented by the LDAP provider), `db.AppGroupRepository`, the Groups pages in `internal/httpapi`, and a `group` alert audience in `internal/alerts` and `internal/db`. Choices settled while building, beyond the design entry: (1) **Who may do what**: PowerDev and above create, rename and delete groups and map or unmap AD groups (`rbac.CanManageGroups`); only an Admin or the SuperAdmin adds or removes a local account by hand (`rbac.CanManageGroupLocalMembers`), because that is a grant of access to people, not a change to a group's shape. A tier below PowerDev does not see the Groups entry and gets 403 on the pages. (2) **Backfill at mapping**: mapping an AD group reads its members from the directory once and records the ones who already have a Sparky user row, so the group is not empty until each person next signs in; the notice says how many were found. If that read fails the mapping is still saved and the notice says members will appear as people sign in. (3) **Deleting a group** removes it from the audiences of alerts that named it (the foreign key cascades); an alert left with no audience is seen by nobody and ages out with retention. (4) **AD account rules**: an AD-backed account can only be a member through AD; adding one by hand is refused, since the directory would never remove it. A local account can only be a member by hand. (5) **Directory safety**: the stored DN and name are what the directory returned for the chosen group, never what the browser posted; DNs compare case-insensitively (`lower()` in every unique index and join); the group search needs 3 characters, escapes the term as an LDAP filter, caps at 25 results with a "more matched" hint, and only accepts a group under the search base. A directory failure never blocks sign-in or a recheck (fail open, as the existing gate recheck does) and is logged. (6) **Reads cost no directory query**: the membership cache holds only mapped groups, and `MemberOf` asks about up to 50 mapped group DNs per query. (7) **Errors the person can act on** (duplicate name, group gone, directory unreachable) are shown on the page through a fixed whitelist of notice codes passed in the redirect, never the raw error text; deleting a group needs a ticked confirm box. (8) Migration 000042 only adds the `group` enum value, because PostgreSQL cannot use a new enum value in the transaction that adds it; its down migration is a no-op, since an enum value cannot be dropped. (9) No "my groups" page yet, and nothing in the application addresses an alert to a group yet - the first producer to do so arrives with a later step; until then a group audience is exercised only through the repository and by hand. **Verified**: unit tests for the directory layer (a fake LDAP connection), the service, RBAC and handlers; repository tests against a disposable PostgreSQL 16, including group-audience visibility; both migrations down 2 and up again; mutation checks on the new tests; and a real headless Firefox click-through (27 checks: create, duplicate name, search with the too-short, capped and empty cases, map with backfill, a person in two mapped groups listed once, unmap, Admin-only local add and remove, rename, delete with confirm, the audit trail) plus sign-in and recheck refreshing the cache and a group-addressed alert showing in members' badges and nobody else's, all against a small stand-in LDAP server. **Not verified**: anything against a real Active Directory. The stand-in answers the specific queries Sparky makes; it does not implement the filter language, so nested-group behavior, the in-chain matching rule, directory size limits and referrals are untested. An attempt to run a Samba AD domain controller in a rootless container for a real check failed (its ACL storage needs privileges that rootless Podman does not give) and was abandoned rather than worked around. The maintainer should test mapping, backfill and sign-in on their own directory before relying on this. Also noticed, not changed: the layout is not responsive - the sidebar is a fixed width, so most pages (Users and Settings worse than Groups) overflow horizontally on a phone-sized window. | A group of people defined once, from the directory's own groups plus a hand-kept list for accounts the directory does not know, is what a team-addressed alert and later a team's scheduled loads need. Caching membership at the events that already contact the directory (sign-in and the hourly recheck) keeps every other use free of LDAP traffic and keeps the stored directory data to the mapped groups only. Splitting hand-added from directory-derived membership means each kind has exactly one source of truth and can never drift against the other. | Letting any tier manage groups (rejected: a group can address alerts to people, so shaping one is a PowerDev-level act); letting PowerDev add local accounts by hand (rejected by the maintainer: Admin only); a live directory query per membership check (rejected: an LDAP round trip on every alert list); refusing to save a mapping when the backfill read fails (rejected: the directory being briefly unavailable should not stop an administrator, and the cache heals at the next sign-in); allowing AD accounts to be added by hand (rejected: the directory would never take them back out); one migration for the enum value and the tables (impossible: PostgreSQL refuses it in one transaction). |
| 2026-10-26 | Stale container monitoring built (PR 3 of the series above; 0.2.17, migrations 000044 and 000045). Packages `internal/schedule` (scheduler, global time zone), `internal/stalecontainers` (rules, scan, scheduled run, manual removal), `db.StaleContainerSettingsRepository` and `db.ScheduleSettingsRepository`, two new agent command pairs (`list_containers`, `remove_container`) with `runtime.Backend.ListManaged`, the Settings sections and the Container cleanup page in `internal/httpapi`. Choices settled with the maintainer while building: (1) **minimum age** is an Admin setting, default 24 hours, applying to Report, Prune and the cleanup page alike, so evidence of a crash stays in place for whoever is investigating; (2) a container Sparky started with **no instance record** is stale only once exited, and a *running* one is never removed by any mode or by the page - it raises one warning alert per node; (3) the cleanup page has a **per-row Remove** with its own log-lines choice (1 to all), not a batch button, and re-scans the node on every click, refusing unless the container is stale *now*; (4) one PR in four commits. Choices made without a separate question: switching Prune on needs the confirmation **each time** it is switched on from another mode, which is stricter than the agreed "the first time"; editing a running schedule does not restart it, but a different schedule, or switching on from None, does (so an every-N-days schedule's first scan is when it is saved and editing the minimum age never triggers a scan); a missed run is owed **once**, never once per miss (the rule "less than one interval overdue" is always true of the newest occurrence, so it reduces to that); a manual removal is audited with the Admin, a scheduled one with the system actor, and only a removal that happened is audited. **Verified**: unit tests with fakes (the rules, the scan against a fake agent that lies, goes silent, answers out of order or claims too much, the scheduled run in each mode, the manual page, settings validation), mutation checks on every safety rule (each deliberate break was caught), repository tests against Postgres 16 including migrations 000044 and 000045 rolled back and forward, `go test -race ./...`; a Go test against a **real Podman 4.9.3 daemon** (rootless socket) showing the listing finds exactly Sparky's containers and that an unforced removal of a running container is refused by the daemon; and a real `sparky-server` with a real `sparky-agent` on that socket, driven over HTTP as a local Admin: the scan, a refused removal of a running container (still up afterwards), a manual removal (log archived as `stale_cleanup` with the chosen line count, audited with the Admin), a real scheduled Report run (two alerts, nothing removed), Prune refused without the confirmation, and a real scheduled Prune run (legacy-named container removed with a system audit entry, the running container and a lookalike named `sparky-instance-<uuid>-backup` untouched, the stale alert closed, an info summary raised). **Found and fixed while building**: the first pattern for "is this a Sparky container" accepted `sparky-instance-<uuid>-backup`, a container Sparky does not own, which a stale cleanup could then have removed (a unit test caught it; the match is now an exact uuid); and a node with hundreds of leftovers could not answer in one message, because the WebSocket library closes the connection over 32768 bytes (the list is now a numbered series of up to 30 containers a part, strings are clipped to printable ASCII, and a size test measured the worst case at about 24 KB, after 40 a part came to 31.5 KB, too close). **Not verified**: Docker on a real DGX Spark (only Podman 4.9.3, rootless, was run; rootful and newer Podman are untested, and the Docker listing is only unit-tested against a fake); the pages in a real browser (they were requested and read over HTTP, so the htmx swap of a removed row, the confirm dialog and the layout have not been seen); a node holding hundreds of containers on a real daemon; a daylight saving change in a real run (covered by unit tests of the schedule only); and an agent older than this server, which should simply be reported as not answering. | Operators need leftovers cleared without a shell on every node, and an unattended delete is only acceptable if it cannot touch anything live, cannot lose the log that explains a failure, and can be turned off or watched first. The pure rules in one function, believed answers only from the node asked, a re-scan on every manual click and a never-forced removal each close a different way a stale page, a lying node or a race could remove a live engine; reporting first (Report) lets an Admin see what Prune would do before trusting it. | A batch Remove selected on the page (rejected by the maintainer: one slow archive holds the whole request and the line count would be per batch, not per container); leaving a no-record container alone entirely (rejected: it could never be cleaned up short of a shell); removing a container whose log could not be archived (rejected: the log would be lost, so it is kept and raises a warning); letting the agent decide what is stale (rejected by the maintainer earlier: the server triggers every removal); a repeating cron expression (not offered: the two schedule forms cover the need). |
| 2026-10-26 | Email delivery built (PR 4 of the series above; 0.2.18, migrations 000046 to 000048). Packages `internal/mailer` (SMTP client only), `internal/email` (settings, queue and worker, addresses and confirmation links, alert email, digests), `db.EmailSettingsRepository`, `db.EmailQueueRepository` and `db.UserEmailRepository`, `alerts.Service.WithNotifier`, the Settings Email section, My account's Email and alert email sections and the Users page address control, in `internal/httpapi`. Choices settled with the maintainer: (1) **digest**: each person picks off, immediately, an hourly digest or a daily digest; (2) **a local account's address**: if the person sets it they must open a confirmation link; if an Admin sets it the Admin chooses whether to require that; (3) **what sends**: a new alert, or an open one that becomes more severe, never a repeat at the same severity; (4) one PR in four commits, pushed after each. Choices made without a separate question: the daily digest goes out at **one Admin-set time** (default 08:00) in the global time zone, not a per-person time, and the hourly one on the hour; "off" is offered as a delivery choice; the default is **immediately, warning and above**, so info alerts are in the inbox only; the SMTP password and an extra CA file come from `SMTP_PASSWORD` and `SMTP_CA_FILE` and the link base from `SPARKY_PUBLIC_URL`, never the database; retries after 1 minute, 5 minutes, 30 minutes, 2 hours and 6 hours, a sixth failure or mail a day old is failed, and records are kept 30 days; a confirmation link works 24 hours, shows a page on GET and confirms only on a POST by the signed-in owner (so a mail scanner opening it changes nothing), and a link opened as anyone else gets the same answer as an unknown one; an Admin may send a test email to any address, even while email is off; the break-glass SuperAdmin has no address and gets no email; a digest lists only alerts still open and not dismissed, drops items older than 48 hours and lists at most 50; an AD account's address is refreshed at each sign-in without an audit entry (it is the directory's data arriving, like the display name), while every person-driven change is audited; the Admin set-address form leaves "ask them to confirm" ticked by default. **Verified**: unit tests with fakes for the queue, retry and lease, the address and confirmation rules, recipient handling, preferences and digests; a fake SMTP relay in Go tests speaking real TLS (STARTTLS, implicit TLS, certificate refused, no downgrade, password never sent in clear text, permanent versus transient answers); repository tests against Postgres 16 including migrations 000046 to 000048 rolled back and forward and the recipient query against the inbox's visibility rules (user, tier, group); mutation checks on the guarantees (certificate verification, no downgrade, clear-text password refusal, retry versus permanent failure, link binding to the owner and expiry, open-only digests, items kept when a digest cannot be queued, control characters in a subject, revert when the audit write fails, the notifier called only for new and escalated alerts) - one mutation survived at first (control characters other than line breaks in a subject) and the test was strengthened; `go test -race -p 1 ./...`; and by hand against a real server and database with a throwaway Python SMTP sink: a test email, the confirmation flow, immediate alert email, an escalation (and no email for a same-severity repeat), the minimum-severity filter, "off", and a **daily digest fired by the scheduler** at a time set two minutes ahead through the real Settings form (one email, the resolved alert left out, sent once, items cleared). The alerts in that run were raised through the real `alerts.Service` by a throwaway harness, not by a real instance going Dead. **Not verified**: any real relay (postfix, Exchange or Microsoft 365, Gmail or a Workspace relay), including STARTTLS and implicit TLS against a real certificate and an anonymous relay that whitelists the server's address; a real AD `mail` attribute (the LDAP request and parsing are tested against a fake); the pages in a real browser (requested and read over HTTP only); how real mail clients render the messages; the hourly digest firing on the hour in a live run (its content path was run by hand and its schedule is unit-tested); a time zone other than UTC or a daylight saving change in a real run; and a large mailing (hundreds of recipients or a long relay outage). | A relay is the standard way for an application to send mail from an organization, and a queue means a mail outage can never block or fail what wanted to send. Choosing the recipients in SQL with the inbox's own rules means nobody is emailed about an alert they could not open. Confirming an address by a link only its owner can use, on a button that needs a signed-in POST, stops one person pointing alert email (even a harmless one) at someone else's mailbox. A digest that consults the alert at send time never reports a problem that has been fixed. | A per-person daily digest time (not offered: one Admin-set time covers the need with far less to configure); confirming an address on GET (rejected: mail scanners and previews open links); storing the relay password in the database (rejected: every other secret is an environment variable); emailing every repeat (rejected: a flapping condition would flood a mailbox); an option to skip certificate verification (rejected: removes the point of TLS); a hard dependency on a mail library (not needed: `net/smtp` is enough). |
| 2026-10-26 | Microsoft Entra ID sign-in and group membership becomes a required 1.0.0 (MVP) item, supported alongside Active Directory. The maintainer's reason: almost all organizations authenticate with Entra ID rather than an on-prem AD, so an AD-only Sparky could not be adopted by most of them. This replaces the v0.5.0 line "OIDC/Entra ID identity provider (migration path activated)" in two ways: the scope is both **authentication and group membership** (the old line covered sign-in only), and Entra and AD are **supported side by side** (the 2026-08-06 decision treated Entra as a later migration that replaces AD). Recorded now, before any design, so it is not lost; this entry settles what is required and where it sits, and nothing about how. Placement: under v1.0.0 beside the other identity-related work (application groups in 0.2.16, user email addresses in 0.2.18), ahead of the security review and documentation items that must cover it. It depends on nothing in v0.3.0, v0.4.0 or v0.5.0, so it can be built before them; whether it actually is, is the maintainer's call and is not decided here. Known shape of the work, from reading the code: `auth.IdentityProvider` takes a username and password and so needs reshaping for a redirect-based login; `auth.GroupDirectory` was written so an OIDC provider could implement it, but addresses groups by LDAP DN, and mapped groups and cached memberships are stored as DNs; the identity and email-source `CHECK`s on Users allow only AD or local-only; `Users.entra_object_id` already exists, unused; and Entra omits a person's groups from the token when there are too many, so membership has to come from the Microsoft Graph API. Not verified: all of this is reading and planning, nothing was built or tried against Entra. The design questions left open are listed in the v1.0.0 item. | One identity provider is not enough for the organizations this is built for, and putting the requirement in the roadmap now means the later items (security review, documentation, the Helm chart's secret handling) are planned around it instead of finding it afterwards. Keeping AD supported rather than replaced matches the original hybrid-environment reasoning of 2026-08-06, and the maintainer asked for support "as well as" AD, not instead of it. | Leaving it as the v0.5.0 deployment line (rejected: that line was sign-in only, and it sat behind clustering and historical metrics that it does not depend on); Entra instead of AD (rejected: AD remains in use); reading groups only from the sign-in token (rejected: Entra's overage behavior makes it unreliable for exactly the people in the most groups); a separate user table or login path per provider (not considered in detail: the existing identity-provider interface and the `entra_object_id` column suggest a single Users table with a third identity form, which the design pass should confirm). |
| 2026-10-26 | Entra ID entry, continued: an Administrator can turn each sign-in provider on or off, and whether both AD and Entra may be on at once is left open with a recommendation. The maintainer asked for the enable and disable control and asked whether there is a compelling reason not to force the Administrator to choose between AD and Entra for the one non-local provider. This entry refines the earlier one: its "supported side by side" is not settled, and the v1.0.0 item no longer assumes it. **Recommendation, not a decision: one directory provider at a time** (local accounts and break-glass unaffected). For one at a time: a person who exists in both directories would otherwise be two rows with two tiers, and linking them automatically by email or user name is unsafe because an email attribute is not proof of identity (a known way to take over accounts in OIDC login); one login gate, one set of mapped groups per application group, one recheck and one set of failure modes; and it removes the case of an application group mixing AD and Entra groups. There is also an asymmetry: starting with one and later allowing both needs no data migration, because the identity and the group mappings must record which provider they came from either way, whereas starting with both and tightening it afterwards means untangling duplicate people. **The one compelling reason against** is a switch, not coexistence: users are keyed by AD SID, so a person who signs in through Entra after a switch is a new row and loses their tier, audit attribution, profile and instance ownership, group membership and permission overrides. That calls for a deliberate, Admin-run, audited step that links each person across the switch, not for running both providers forever. Entra can expose the on-prem SID of an account synced from AD (the Graph `onPremisesSecurityIdentifier` property, from general knowledge, not tried), which would allow an exact match rather than a guess. **What would change the recommendation**: a genuinely split population that lasts (employees only in AD, contractors or partners only in Entra), or a migration long enough that people must sign in either way for months; the maintainer would know whether either applies, and the code does not. Turning a provider off must delete nothing, so switching it back on restores everyone. Not verified: this is design reasoning only, nothing was built or tried against Entra. | A hard-to-reverse choice (how identities are keyed) is cheaper to get right before building, and the Administrator-facing switch is a small, well-bounded feature once the identity model is settled. | Both providers on at once from the start (not rejected, kept open: it is the right answer if the split-population case applies, and costs the duplicate-person and cross-provider group-mapping work); a fixed choice made at install time and never changed (rejected: it makes the switch above impossible without database surgery); linking people across providers automatically by email or user name (rejected: not safe). |
| 2026-10-26 | Entra ID entry, decided: an Administrator chooses **one directory provider, Active Directory or Entra ID (or neither), never both at once**, and changing the choice requires an explicit confirmation. This settles the question the two entries above left open, and replaces their "supported side by side": AD and Entra are alternatives, local accounts and the break-glass credential stay separate from the choice. The maintainer's reasoning is support load: someone who switches without thinking through the consequences is the case that would need the most hand-holding, and a clean transition is extra work, so the change should be deliberate. What this settles: exclusivity, the confirmation, and that the transition (linking people across the switch so nothing about them is lost) is part of the feature. What it does not settle, and the v1.0.0 item lists as design-pass questions: the wording and strength of the confirmation (the preview of who is affected, and whether the Admin must type the new provider's name), how people are linked and what happens to anyone who cannot be, and what becomes of application-group mappings that name the old provider's groups. Consequences already clear: application groups never mix providers; one login gate and one recheck apply at a time; the identity and the group mappings still record which provider they came from, so the stored data does not change shape from the earlier recommendation. Not verified: design only, nothing built or tried against Entra. | A hard-to-reverse choice made deliberately, by the person who will be supporting it. One provider removes the duplicate-person and cross-provider-mapping problems and keeps the failure modes of sign-in simple. | Both providers at once (rejected by the maintainer for the support cost; it would have been right only for a lasting split population, which the maintainer has not described); a bare toggle with no confirmation (rejected: the exact case the maintainer wants to avoid); a choice fixed at install time (rejected earlier: it makes a later switch impossible without database surgery). |
| 2026-10-27 | Entra ID is built against a **fake tenant written from Microsoft's documentation**, and verified against a real tenant only through a **probe program that whoever has a tenant builds and runs from the public source**, sharing sanitized output. There is no tenant available to the development machine, so nothing can be run against a real tenant from here. The maintainer declined to share code from another project as a reference. Decisions: (1) the fake tenant is strict (rejects what Entra would reject) and reproduces the awkward cases, and every endpoint cites the documentation page it came from; (2) one contract suite runs against the fake always and against a real tenant only when `SPARKY_ENTRA_REAL_*` is set; (3) `cmd/sparky-entra-probe` is source only, built by whoever runs it, with a report that contains no token, secret, tenant ID, object ID, name or address (stable per-run pseudonyms relate identifiers to each other) and a **leak test** that runs it against the fake tenant's known canary values and fails if any appears; (4) the probe ships in the **first** Entra PR, not the last, so a real run corrects the fake before more is built on it; (5) the wording is fixed: "verified against a mock only" until a probe report has been analysed. The design, PR order and eight decisions needed from the maintainer are in `docs/ENTRA_DESIGN.md`. Not verified: design only, nothing built. | A mock written by the same reader as the code can share a misreading with it; a real run early, with output that can safely be shared, is the only check against that. No identifier from a tenant may appear in what is shared, so the safe-by-construction report is a requirement, not a convenience. | Waiting for a tenant before building (rejected by the maintainer: proceed with a mock); a probe shipped as a binary (rejected: whoever runs it should build it from source they can read); sharing raw output after the runner's own redaction (rejected as the only protection: too easy to miss a field, so redaction is built in and tested); reference code from another project (declined by the maintainer). |
| 2026-10-27 | The eight decisions the Entra design needed (`docs/ENTRA_DESIGN.md` section 11) are accepted as recommended. **D1:** `github.com/coreos/go-oidc/v3` is approved as a Go module dependency, for ID-token verification only (discovery, signing keys, signature, issuer, audience, expiry); it brings `github.com/go-jose/go-jose/v4` and `golang.org/x/oauth2` with it, and everything else (the code exchange, PKCE, the saved sign-in state, Microsoft Graph) stays standard library. **D2:** the login gate is membership of a group, the same mechanism and the same hourly recheck as application groups; Entra's own "assignment required" setting may be switched on in addition but is not what Sparky relies on. **D3:** one tenant only, and a token from any other tenant is refused. **D4:** security groups only at first, widened on request. **D5:** a person's address comes from Graph's `mail` property only; the token's `email` claim is neither requested nor used. **D6:** after a provider switch, sessions of the old provider end at once, by a cheap cached check on every request rather than at the next recheck; this changes the session format once, so everyone signs in again after the upgrade that adds it. **D7:** a switch that would leave no Admin able to sign in is refused, not merely warned about. **D8:** the probe is delivered as source only, built by whoever runs it. Not verified: these are decisions about a design, nothing built on them is verified yet. | Each was recommended with its reason in the design document and accepted unchanged, so the document's last section is now a record and not a question. D1 is the only one that needed approval under the project's dependency rule: ID-token validation is the part of this work where a subtle mistake costs most, and a maintained library that does the signature, key-rotation, issuer, audience and expiry checks is a smaller risk than a hand-written version. | D1: hand-written verification with the standard library (rejected: the risk above). D2: Entra's "assignment required" with an app role as the only gate (rejected: a different mechanism from application groups, with its own recheck). D3: several tenants (rejected: a different product). D4: Microsoft 365 groups from the start (deferred, not refused). D5: the token's `email` claim as a fallback (rejected: optional, and Microsoft says it is not guaranteed correct and may change). D6: ending sessions at the next recheck (rejected: matters most when the switch answers a compromise). D7: warn only (rejected). D8: a prebuilt binary (rejected: the person running it should be able to read what they run). |
| 2026-10-27 | Entra ID PR 2 of the six built (no migration, no version bump, nothing wired into the server). `internal/auth/entra`: the authorization code flow with PKCE (S256), a confidential client, one tenant; discovery; the encrypted ten-minute sign-in state a cookie will carry (AES-GCM, key derived from `SESSION_SECRET` by HKDF, because it holds the PKCE verifier); the code exchange with the standard library; ID-token verification by `go-oidc` (RS256 only) plus the nonce, the tenant claim, exactly one audience and a GUID object ID; a client credentials token for Graph. `internal/auth/entra/fakeentra`: the strict fake tenant, its authority half. The contract suite, which runs against the fake always and against a real tenant only when `SPARKY_ENTRA_REAL_*` is set and makes no request that would fail. `cmd/sparky-entra-probe` version 1 (steps 1, 2, 3 and 5; step 4 is shown as skipped until the Graph client exists) with its leak test, and `docs/ENTRA_PROBE.md`. Choices made while building: the tenant must be configured by its GUID, not a domain name, because Entra puts the GUID in the issuer and the issuer is compared exactly; sign-in asks for `openid profile` only (Microsoft documents that `oid` and `name` need `profile`), so no email claim is issued and no refresh token exists; the discovery document is not trusted to move the token endpoint (it must be on the authority's own origin, since the client secret is sent there) and a redirect from Entra's endpoints is never followed; the secret types redact themselves under every `fmt` verb, because for a string-kind type a wrong verb such as `%d` prints the raw value; `go-oidc` keeps the context given to it for every later key fetch, so the client hands it one without the caller's cancellation; its refetch of the key set for an unknown key ID is only reachable after Entra has issued the token, because the code exchange comes first; the probe's report is built from typed facts only, shows non-standard names as `other-N`, uses pseudonyms numbered in order of first sight (no salt is needed), and is refused outright if it holds anything sensitive or shaped like an identifier; the probe makes only requests that succeed, so a run adds one app-only token request and one sign-in to the tenant's logs and no failed attempts. The localhost redirect address to register is `http://localhost/sparky-probe/callback` under the Web platform (Microsoft ignores the port of a localhost address, the portal rejects `http://127.0.0.1`, and `[::1]` is unsupported). **Verified against a mock only.** Tested: `go test -race` on the new packages and the whole suite in a clean environment; fifteen deliberate breakages of the sign-in checks and ten of the probe's leak protection each made a test fail. **Not verified:** everything against a real tenant. Where the fake could not be sourced from a page that was read it says UNVERIFIED: the shape of the signing-key document, the discovery members that Microsoft's sample leaves out (`issuer`, the supported algorithms), the AADSTS numbers for a code that was never issued, one issued to another client, a redirect mismatch at the token endpoint and an unsupported grant type, the claims of a real Graph app-only token, whether `state` comes back on an error redirect, whether a real tenant's token endpoint and key set are on the same host as its sign-in host, and whether `.default` works for an app with no permissions granted. The first probe run is how those get settled. | The design asks for the probe in the first Entra PR so a real run corrects the fake before more is built on it; the choices above are the ones a reviewer would otherwise have to rediscover from the code. | Hand-written token validation (decided against in D1). A probe that provokes failures on purpose to record Entra's error shapes (rejected: it would put failed sign-ins in someone's tenant logs; if the real error shapes turn out to matter, that can be a separate, opt-in step later). Shipping the probe's report with the real values behind a flag (not built: nothing needs it). A salt-based pseudonym scheme (replaced: numbering in order needs no secret). |
| 2026-10-30 | Model profiles become fully tunable: everything about running an inference engine, and the environment it runs in, must be settable from the profile form. Researched first: Spark Arena (a DGX Spark benchmark leaderboard whose recipes are `sparkrun` YAML: a container image, a map of engine flags, environment variables, container options, and sometimes patch "mods" and hooks) and the full flag lists of vLLM, llama.cpp and Aphrodite (roughly 280 flags each). The maintainer's order of priority: (1) every engine flag, (2) environment variables, (3) the `docker run` / `podman run` flags; importing a Spark Arena recipe is a last, nice-to-have item that must not drive the design. **Design**: engine flags will come from a per-engine embedded flag catalog that drives validation, argument building and the form (phases 2 and 3, not built yet); `engine_params` stays opaque JSONB keyed by flag name. Environment variables and container options are their own columns, `env` and `container_options` (migration 000049), not part of `engine_params`, because they are not engine flags and have different permission floors. **Built now (phase 1)**: those two columns, an `extra_args` escape hatch on both engines, the new `internal/launchopts` package, the options carried to the agent in `load_instance` and applied by both container paths, and a restructured profile form. **Permissions (maintainer)**: the host-level container options (extra mounts, devices, privileged, capabilities, security options, ulimits, host PID namespace) are Admin and SuperAdmin only, with no grant path; a PowerDev editing such a profile keeps them. **Deferred**: Aphrodite is dropped until after 1.0.0 (the maintainer's reading is that the project has been acquired and now runs its owner's production fleet; 1.0.0 covers vLLM and llama.cpp) and is no longer offered on the form; the database enum is untouched. Free-typed container images are to be restricted to Admins and selected PowerDev users, and once the engine inventory is complete only engines in it will be selectable (the next PR). **Environment variable values are stored and shown in plain text** by the maintainer's decision for now, to be redacted once testing is done; the audit log records names only. **`shm_size_gb` moved** from vLLM `engine_params` to container options (it was always a `docker run` flag), the migration pairing it with the host IPC namespace it implied. **Found by testing against a real Podman 4.9.3**: its Docker-compatible create call silently drops `Ulimits` (the CLI honors them); its native create call wants an rlimit type without the `RLIMIT_` prefix; and a rootless daemon cannot raise memlock above its own hard limit. A Podman node always requests its GPU by CDI name, which already routes the create through the native API, so every launch there gets every option. The agent re-validates what the central app sends; an older central app's flat `shm_size` and `ipc_mode` are still accepted. Agents must be upgraded before the server. |
| 2026-11-04 | Container options validated on real hardware (rootful Podman, security options, real engine launches). **Policy (maintainer)**: models used for testing come only from approved primary maintainers - organizations such as Qwen, nvidia and RedHatAI, named by the maintainer - and a community fine-tune is not approved however popular (a 4B coder GGUF from an unapproved maintainer was refused). No approved organization publishes a 4B coder GGUF (Qwen's coder line is 0.5B, 1.5B, 3B, 7B and larger), so the llama.cpp test used `Qwen/Qwen2.5-Coder-7B-Instruct-GGUF` at Q8_0, the single file (7.54 GiB; the split copies in the repo are skipped because the Inventory scan would list them twice), verified by size and SHA-256 against the repository's published hash; it fits entirely in the 4090's 16 GiB. **Method**: the disposable dev stack (`scripts/dev-server.sh`), a node registered over HTTP, and the built agent run as root in the foreground with `DOCKER_HOST` pointing at the rootful Podman socket, no package installed. **Results**: the rootful and rootless native-API tests all pass; seccomp, AppArmor, device passthrough and unlimited memlock each change against a control container; and a vLLM launch and a llama.cpp launch each went through import, profile, Load, readiness, a real completion, Unload and log archive with every configured setting read back from the running container (details in the Known Issues row on container options). Unload removed each container after archiving its log and returned the GPU to idle. **Found**: the `/etc/cdi` copy of the CDI spec goes stale at a driver update and broke every Podman GPU launch until regenerated; the llama.cpp adapter's default image is the CPU build; and quantization matching is case sensitive - each recorded in Known Issues. Still open: the Docker daemon path and a DGX Spark launch. |
| 2026-11-17 | Correcting two stale status claims about Podman/CDI GPU passthrough, and naming the operating systems the remaining validation must cover. **The correction**: the 2026-08-13 Dependencies and Blockers claim that the RTX 4090 laptop's GPU "can't be passed through to a container at all" was superseded on 2026-10-13 - a parseable CDI spec in `/etc/cdi` was all that was missing, and the backend-level CDI mechanism is verified on that same laptop against both a real rootless and a real rootful Podman 4.9.3 daemon (see that date's two Decisions Log entries). The Current Status table, the v0.1.0 Milestones checklist item, the Dependencies and Blockers CDI bullet, and the Known Issues row had not been updated since that work landed and still read "waiting on the Dell Precision" a month later - they are corrected in this change to say the mechanism is proven and only the full-stack run remains. **The distributions**: the maintainer named the baseline the Dell Precision RTX 3080Ti full-stack run must cover once it is online: Debian, Ubuntu, the RHEL family (Rocky Linux, AlmaLinux, Red Hat Enterprise Linux), and SUSE Linux Enterprise Server. Oracle Linux is RHEL-binary-compatible (the Red Hat Compatible Kernel by default, the same RPM/dnf tooling) and so is covered by the RHEL-family pass rather than needing its own. Each of the four covers something the others don't: Debian/Ubuntu the apt-installed path and AppArmor; the RHEL family the rpm-installed path and SELinux (the always-read-only model mount's label option, already flagged in the Known Issues row); SUSE a third packaging/init/MAC combination (zypper-installed rpm, its own AppArmor profile set) untouched by anything built so far. **Noted, not included**: Amazon Linux 2/2023 is also widely run in enterprise settings and is RPM-based, but AL2023 tracks Fedora rather than RHEL and is maintained on AWS's own branch, so it does not fold into the RHEL-family pass the way Oracle Linux does; it is also officially AWS-first - AWS Support does not cover running it outside EC2, even though AWS does publish on-prem KVM/VMware/Hyper-V images for it - so it is left out of the required baseline rather than silently assumed covered. | An inaccurate "still blocked on hardware" status, left unmaintained for a month, produced a wrong answer to "what's blocking this" this session; naming the exact distributions up front, not just "the Dell Precision," keeps the validation pass from quietly narrowing to whatever OS happens to get installed on it first. | Silently fixing the stale sections with no log entry (rejected: this file's own convention is that a status claim is traceable to when and why it changed, which is what caught this in the first place); including Amazon Linux in the required baseline (deferred, not rejected: see the entry below); treating openSUSE Leap as sufficient in place of SUSE Linux Enterprise Server (rejected: Leap is a community distribution, not the enterprise one the fleet would actually run). |
| 2026-11-17 | The distribution entry above is amended the same day, before any of it is built: the maintainer wants Sparky to work on Fedora and Amazon Linux too, but put testing either one very low on the priority list. Neither joins the required Dell Precision baseline (Debian, Ubuntu, the RHEL family, SUSE Linux Enterprise Server) - both are expected to work (Fedora and Amazon Linux 2023 are both RPM/dnf, the same packaging shape as the RHEL family and SUSE's own zypper-on-rpm already exercise), not verified on their own, and are tested only if and when priority allows. This settles the open question the entry above left about Amazon Linux: not excluded as unsupported, just not part of the required pass. | The two differ from the required four for different reasons - Fedora's six-month release cycle makes it a moving target rather than a baseline to pin against; Amazon Linux is officially AWS-first, and AWS Support does not cover its on-prem KVM/VMware/Hyper-V images - but the maintainer wants both to work regardless, just not at the cost of Dell Precision time before 1.0.0. | Adding either to the required baseline now (rejected by the maintainer: priority, not feasibility, is the reason they're out); dropping either as unsupported (rejected: the maintainer wants them to work, just not to test first). |
| 2026-11-30 | The default `SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS` is raised from 600 to 1800 (10 to 30 minutes), in `agent/config` and `agent/connection` (the two constants are kept equal), `docs/AGENT.md` and `deploy/secrets.env.template`. Found on real hardware 2026-09-10: a 43 GB NVFP4 checkpoint (`gdubicki/Qwen3-Coder-Next-NVFP4-GB10`, vLLM) on a DGX Spark spent about 5 minutes loading weights and several more on `torch.compile` fusions and CUDA graph capture, so the load was reported failed ("did not become ready within 10m0s") seconds before vLLM came up; 1800 set per node worked. The 2026-08-30 entry called 600 a generous safety net, which holds for small models and not for this model class on this hardware | The timeout only matters when an engine neither comes up nor crashes: a crash or exit fails the load at once and a successful completion probe ends the wait at once, so a larger value costs nothing on a healthy load or a crash and only delays the failure report for a hung engine. An operator can still set a shorter value per node. Recorded as a Known Issue first (PR #183) and fixed here once the maintainer chose to raise the default | Documenting the override in `docs/AGENT.md` and keeping 600 (rejected: every new GPU node would hit the same failure on its first large model); deriving the timeout from the model's size on disk (rejected for now: more code and tests for a case one larger constant covers, and size alone does not predict compile and graph-capture time) |
| 2026-11-30 | The Decisions Log rows dated before 2026-10-01 (171 rows, about 314 KB) move to `docs/planning/decisions-log-2026-08-to-09.md`, and the `CHANGELOG.md` entries from before `0.2.1` (about 146 KB) move to `docs/changelog/archive-before-0.2.1.md`. Both move word for word, in their original order, with an index paragraph left in the original file and a pointer in `CLAUDE.md`. Nothing is deleted | `PLANNING.md` had grown to 624 KB and `CHANGELOG.md` to 187 KB, and both were read, grepped and edited on every task. After the move they are 310 KB and 40 KB. The cut is a date for the log (a contiguous run of rows) and a version for the changelog (the `0.2.1` entry is where the version-tagged entries end and the original milestone entries begin). About 70 source comments cite a dated entry; they still resolve by searching `PLANNING.md` and `docs/planning/` together. The move was done by line range and checked byte for byte: the archive plus what remained rebuilt both original files exactly | Deleting the old rows (rejected: the rationale in them is the project's memory); archiving by milestone or by section instead of by date (rejected: the Decisions Log is one table and Milestones carry their own status); splitting the archive per month (rejected for now: more files and more pointers for no gain at this size) |
| 2026-12-01 | `RequireCSRF`'s non-form bypass (Known Issues, found 2026-10-26) is fixed, with the maintainer's explicit go-ahead to change CSRF behavior. The gap: any request whose Content-Type was not `application/x-www-form-urlencoded` or `multipart/form-data` skipped the CSRF check entirely, not just a JSON one - a cross-site HTML form using `enctype="text/plain"`, or omitting the attribute, produced exactly that shape, and every write route is addressed by its URL path alone (Load, Unload, alert read/dismiss, ...), so a bare forged form needed no fields to be a complete attack. The fix, exactly as the Known Issue row proposed: `RequireCSRF` now skips the check only for a JSON request (`isJSONRequest`, new), not for anything that merely isn't a recognized form; every other Content-Type, including a missing one, now must present a valid token via the `X-CSRF-Token` header or a parsed form field, or is refused. `VERSION` bumped to `0.2.21` | A plain HTML form cannot set Content-Type: application/json without JavaScript and a CORS preflight the server does not answer with the forging origin allowed, so JSON is the one case still safe to exempt; everything else must be checked because a browser form can produce it with no script at all. Verified as a no-op for every real caller: htmx sends the CSRF header unconditionally and defaults to a recognized form Content-Type, and a classic form is always urlencoded or multipart - two new regression tests (`text/plain` and no Content-Type at all, both with no token) prove the gap is closed, and the existing CSRF test suite (JSON skip, multipart, matching/mismatched/missing token) passes unchanged | Exempting `text/plain` too since some real client might send it (rejected: nothing in this codebase does, and it is exactly the shape a forged form produces); requiring every request to be JSON or carry a token with no exemption at all (rejected: would break the login/break-glass JSON branch's own stated design); fixing this by tightening `SameSite` further instead (rejected: `SameSite=Lax` was never the intended CSRF defense, only an incidental backstop, and the Known Issue already named the real fix) |
| 2026-12-01 | First real-browser verification pass, using `geckodriver` (installed from Mozilla's GitHub releases to `~/.local/bin` - the `firefox-geckodriver` apt package is a transitional, empty package on Debian/Ubuntu-family distros, including Linux Mint) driving the system's already-installed headless Firefox. Closed two Known Issues rows that had been waiting on exactly this since the two-Spark fleet used to find each original bug was torn down: the Metrics chart multi-node timeline alignment, and "Level A + Tier 0" of the live-page data-refresh fix. Method for both: a disposable Postgres (the same `podman run postgres:16` recipe as `docs/DEVELOPMENT.md`/`scripts/bootstrap_dev_env.sh`), all 49 migrations applied, a real `sparky-server` built and run against it, a local admin account and a valid signed session cookie created directly via the repository layer and `internal/session.Sign` (bypassing the interactive `setup` CLI's `term.ReadPassword`, which needs a real TTY), and the cookie placed into the browser via WebDriver's cookie API - no UI login flow needed for this. For the chart: two synthetic nodes seeded with 60 metrics/GPU-metrics readings each on independent, deliberately non-coincident timestamps (mimicking two real nodes' independent polling ticks), confirmed by screenshot to overlay correctly across the whole time range with no abutting-blocks artifact. For the live-refresh fix: one real Admin-tier alert raised directly via the repository, the Alerts page opened with the real session cookie, a checkbox given focus, then the real `POST /alerts/{id}/read` route hit directly (triggering a genuine `alerts_changed` publish through the live server's own event broker, not a bypassed one) while focused - confirmed dropped entirely (a `window` marker set before the event stayed unchanged, and the checkbox kept focus) - then the same mechanism exercised again via `POST .../dismiss` after moving focus away, confirming a real in-place morph (the row disappeared, the marker still unchanged, so no full page reload happened either time). Everything - the Postgres container, the server process, `geckodriver`, and two throwaway seeding programs under `cmd/` - was torn down and deleted afterward; none of it is committed. Not closed by this pass: `instance_health` updating a Profile row specifically, which needs a real running instance, not just a browser | Pure confirmation that already-fixed, already-unit-tested code behaves correctly in an actual browser - the thing a unit test cannot exercise (real Chart.js rendering, a real EventSource connection, real DOM focus) - closing two Known Issues at effectively zero marginal risk, since no application code changed | A committed, repeatable `realbrowser`-tagged test harness (deferred, not rejected: see the geckodriver-bootstrap memory note from this session - planned as its own follow-up, reusing this same seed-a-disposable-Postgres-and-drive-geckodriver method); bypassing the repository layer with raw SQL to seed data faster (rejected: the project rule against bypassing the repository layer applies here too, and the real repository calls are barely slower to write); treating the one-off manual run as sufficient to also close the `instance_health`/Profile-row gap (rejected: that part was never exercised, so the row says so) |
| 2026-12-01 | Follow-up to the entry above: `instance_health` updating a Profile row, the one gap the first real-browser pass left open, is also now confirmed, using a genuinely running instance - a real `sparky-agent`, a real `sparky-server`, and a real `llama-server` serving a real small model (`Qwen/Qwen2.5-0.5B-Instruct-GGUF`, Q4_K_M, downloaded from Hugging Face), not a stand-in process. Two real findings on the way, both worth recording: (1) the podman runtime backend cannot launch on a GPU-less host at all as the code stands today - `agent/connection.go`'s `gpuPassthrough` requests a CDI GPU device unconditionally for any podman-backend launch, with no config path to skip it, confirmed by reading the code and by a real failed launch ("unresolvable CDI devices nvidia.com/gpu=all") - bare-metal is the correct backend for a host with no GPU, exactly as `SCHEMA.md` already says, not a workaround; (2) the official `ghcr.io/ggml-org/llama.cpp:server` image's binary cannot be extracted and run directly on the host - it needs a newer glibc/OpenSSL than this host has, since the image's base OS is newer. The real fix for (2), used here: `cmake` installed and `llama.cpp` built from source (CPU-only, `-DGGML_NATIVE=ON`, no CUDA), producing a binary native to this host. With that, and a bare-metal node/profile seeded the same way as the first pass (repository layer, no raw SQL), a real `load_instance` started a real `llama-server` process, which answered five real chat completions, then the agent's own periodic health check (`SPARKY_HEALTH_CHECK_INTERVAL_SECONDS=5`) reported it healthy, both confirmed server-side (`status-running`/`status-healthy` in the rendered page) and incidentally confirming the llama.cpp adapter's `--alias` flag works correctly against a real `llama-server` (`internal/engines/llamacpp.go`'s own doc comment says this "has NOT been confirmed against a real llama-server" - it now has; the comment itself is unchanged by this docs-only pass, flagged instead of edited unilaterally, since fixing it means touching code, not `PLANNING.md`). The actual verification: the `llama-server` process was killed outright while a real headless Firefox sat on the Profiles page with a window marker set; the agent's next health tick reported the instance dead, and the page's status badge flipped from `healthy` to `dead` live, the marker unchanged throughout (no full reload) - exactly the `instance_health`-updates-a-Profile-row-without-a-manual-reload case the Known Issues row named. Everything used - the agent, the server, the real `llama-server` process, the downloaded model, the disposable Postgres, and two more throwaway seeding programs under `cmd/` - was torn down afterward; none of it is committed. The llama.cpp source checkout and its CPU-only build are kept (not deleted) for a planned follow-up: compiling it again with CUDA support (`-DGGML_CUDA=ON`) against this workstation's real GTX 1070, a separate task from this one | Confirms the exact scenario the Known Issues row named, with no part of it simulated or bypassed: a real agent, a real engine process, a real crash, a real health transition, a real live page update. The two findings (podman's unconditional GPU request, the image binary's glibc mismatch) are recorded because they would otherwise surprise the next person who tries this same kind of test | Patching `agent/connection.go` to make the podman GPU request conditional, to unblock a podman-backend test on this host (rejected: a real feature change with real design questions - e.g., should a podman node ever be allowed to run without GPU at all - well outside this docs-only verification pass's scope); extracting the full container image filesystem to run the official binary via a manual chroot-like setup instead of building from source (rejected: running a foreign container's entire rootfs unsandboxed on the host is a meaningfully different and riskier action than compiling trusted public source with the normal toolchain, for no real benefit here); using a stand-in/mock process instead of a real engine (rejected: the whole point of this pass was to stop simulating and use something real) |
| 2026-12-01 | The `realbrowser`-tagged test harness both entries above called a planned follow-up is built: `go test -tags realbrowser ./tests/realbrowser/...` (`docs/DEVELOPMENT.md`'s new Real-Browser Tests section), mirroring `agent/runtime/containers/realdaemon_test.go`'s own `-tags realdaemon` convention - opt-in, not CI-gated (this repo has no CI workflow), a clear per-tool skip rather than a hard failure when `podman`, `migrate` or `geckodriver` aren't on `PATH`. `tests/realbrowser/harness.go` builds a real `sparky-server` fresh from the current source tree against a disposable Postgres (the same recipe as `scripts/bootstrap_dev_env.sh`) and seeds through the real `internal/db` repository layer only (admin account plus signed session cookie, nodes, inventory, profiles, metrics/GPU-metrics rows, alerts); `browser.go` is a from-scratch WebDriver client over stdlib `net/http`/`encoding/json` only, no new Go dependency, driving the exact call set (new session, navigate, execute/sync, cookie get/set, screenshot, delete session) both manual passes above used by hand. The one design choice beyond reusing the manual method: `instance_health` needed a real running instance, but not a real `llama-server` every run - `tests/realbrowser/fakeengine` is a tiny from-scratch OpenAI-API-compatible stand-in (its own `go build`-able `package main`, no internet, no compiler toolchain, starts in milliseconds), the same kind of thing the 2026-10-26 "Alerts core built" entry already used by hand ("a stand-in engine process killed with SIGKILL and a browser watching") for this exact purpose. All three checks - the Metrics chart, the SSE focus-guard-drops/morph-updates pair, and a real bare-metal `sparky-agent` running `fakeengine`, SIGKILLed to produce a real dead transition the Profiles page picks up live - are now committed tests, run twice in a row (`-count=1`) to confirm genuine repeatability, not test-cache reuse, and leave no container or process behind either time. Test code and one tiny helper `main` package only; no production code changed | A one-off manual pass proves a fix once; a committed test proves it stays fixed, and gives every future Known Issue of this same shape (the responsive-UI redesign, `instance_health` once a real fleet exists) a harness to land a test in instead of another throwaway script. A hermetic stand-in engine keeps the suite fast and independent of network access or a model download, which a real `llama-server` run every time would not be | A Go WebDriver client library (`tebeka/selenium` or similar) instead of a hand-written one (rejected: the W3C protocol is a handful of HTTP+JSON calls, already proven out by hand twice this session - a new dependency buys nothing here, same reasoning already on record for chi/internal/session/the websocket library); wiring this suite into a CI workflow (not applicable: this repo has none); reusing a real `llama-server` build for `instance_health` to stay maximally faithful (rejected: correct once, as the prior entry's own manual pass showed, but wrong for something meant to run repeatedly - cmake, a compile, and a 500MB download on every run) |
| 2026-12-01 | Bare-metal engine log retention (Known Issues; v1.0.0 milestone item) is built. The bare-metal backend's engine output (`agent/runtime/baremetal`) now goes to a real, durable file under `SPARKY_ENGINE_LOG_PATH` (default `/opt/sparky/serviceloop/engine-logs`), replacing the old 16 KiB in-memory `logBuffer` ring that was lost on an agent restart - the new `engineLog` type (`logfile.go`) rotates to exactly one retained predecessor segment at 64 MiB (matching `SCHEMA.md`'s own cap on an archived log's expanded size, so a segment is never larger than what the central app would accept anyway), and `Capture`/`Logs` do a real line-aware tail read spanning both segments instead of a byte-cap. A deliberate, reasoned extension beyond the literal Known Issue wording: `Capture` now also answers for an instance this agent process has lost track of entirely (a prior run's file is still on disk after a restart, read with an "unknown" process state, no PID, no exit code) rather than requiring the in-memory map entry to still exist - the bare-metal equivalent of the containers backend asking its daemon rather than its own memory, and directly closes the gap an agent crash (not a graceful restart, which still kills every bare-metal process per `docs/AGENT.md` Signal Handling) previously left: an orphaned instance's log was unreadable forever once the map entry was gone. Investigating the fix surfaced that the rest of the Known Issue's wording ("process it the way container logs are processed: archive-before-remove, the 1-to-ALL line choice, scheduled and manual cleanup, and the log viewer") was already true before this change - `agent/connection/logarchive.go`'s archive-then-remove flow, and the Container logs page/`fetch_logs` live viewer, already call the backend-agnostic `runtime.Backend` interface and needed no change at all; "scheduled and manual cleanup" does not apply to bare-metal the way it does to containers, since `ListManaged` already returns nothing for it (a bare-metal instance is always archived-then-removed synchronously in the same flow that stops it, so it never becomes a stale leftover a sweep would need to find). Verified with a real agent and a real server as two separate host processes, not just the unit tests above: a real bare-metal instance was loaded, its log file read directly off disk, the agent process `SIGKILL`ed outright (confirming the Signal Handling doc's own documented orphaning trade-off along the way - the child engine process survived the kill, as expected), a second independent agent process started against the same log directory with no memory of the first, and the log content confirmed byte-identical afterward; the instance was then unloaded through the real server, and the real archive-then-remove wire protocol (capture, gzip, chunked upload, server-side storage, ack, local delete) confirmed to run to completion and delete the file. This run surfaced a real regression in the already-committed `realbrowser` harness: `tests/realbrowser/agent.go`'s `StartAgent` had no way to override `SPARKY_ENGINE_LOG_PATH`, so `instance_health_test.go`'s bare-metal agent fell back to the new production default (`/opt/sparky/serviceloop/engine-logs`), which does not exist and is not writable in a test environment - fixed by adding an `EngineLogPath` field to `AgentOptions` (set to a `t.TempDir()` in that test) and returning the started `*exec.Cmd` from `StartAgent` so a test can kill it to simulate a real crash. The one-off verification program itself was not committed, per this session's established manual-pass convention. No migration, no server or UI change to the feature itself - fully contained to `agent/runtime/baremetal`, `agent/config` (the new env var), `cmd/sparky-agent/main.go` (threading it through to `baremetal.New`), and the `tests/realbrowser` regression fix. `VERSION` bumped to `0.2.22` | The old ring's real bug was not only "lost on restart" but "silently truncated to the last 16 KiB regardless," which a verbose engine could already exceed well within a single run; a file removes both problems at once. One retained predecessor is the simplest bound that still lets a segment be large (64 MiB) without unbounded growth, and reusing the central app's own existing archive-size cap as the rotation threshold means a segment is never "too big to archive" by construction. Extending `Capture` to read from disk regardless of in-memory tracking state was judged in scope rather than a separate feature, since it is the direct, natural consequence of "write to a durable file so it survives a restart" - a durable write whose read path still depends on volatile state would not actually deliver what was asked for | A multi-generation rotation scheme (more than one predecessor) (rejected: container logs are bounded by the daemon's own log driver, not by Sparky, so matching that loosely with "current plus one predecessor" is enough, and more generations is complexity this project's "no premature abstraction" precedent argues against); a seek-based tail reader instead of reading whole segments into memory (rejected: a segment is already bounded to 64 MiB by construction, the same size the system elsewhere accepts for a whole archived log, so a straightforward full read costs nothing a seek-based one would meaningfully save); leaving `Capture` requiring a tracked process, matching the old behavior exactly (rejected: see the reasoning above - it would leave the orphaned-process case, the most realistic way a restart actually bites, unsolved); building a scheduled bare-metal log sweep to mirror container stale-cleanup (not built: nothing piles up for bare-metal to sweep, confirmed by reading `ListManaged`'s own doc comment) |
| 2026-12-02 | Image-permission gating (Current Sprint, Profile tuning) is built: a Model profile's free-typed container `image` override is now Admin and SuperAdmin only, with a PowerDev grant path - a second `permission_overrides` capability, `manage_profile_image` (migration `000050_add_permission_capability_manage_profile_image`, `ALTER TYPE permission_capability ADD VALUE`, same pattern as `000042`'s `group` audience value), mirroring `manage_model_store`'s existing shape exactly (`rbac.CanFreeTypeProfileImage`, `profiles.Service`'s own `overrideStore`/`canFreeTypeImage`/`CanSetProfileImage`, copied from `internal/transfers.Service`'s `canManageModelStore`/`CanInitiateTransfer`). An ungranted PowerDev's image field renders disabled: showing the profile's actual stored image if it already has one (an edit, same "field isn't rendered, service keeps the stored value" pattern `rbac.CanSetHostContainerOptions` already uses), or the engine type's own default image otherwise (a new `Adapter.DefaultImage()` method, `internal/engines`) - a tampered submission (a non-empty image differing from what is kept) is refused by `profiles.Service.resolve`, not just hidden by the form. Building this surfaced that no capability in `permission_overrides` had ever had an Admin-facing grant/revoke UI at all - only the repository and the `Get`-only read path existed for the original `manage_model_store` capability (PLANNING.md's own v0.4.0 checklist still listed "Per-user PowerDev download/delete grant in active use" as unbuilt). Built here instead of deferred again: a generic grant/revoke UI on the Users & permissions page covering both capabilities together - a new `rbac.Service.overrideStore` (the one place that writes a grant, via `Grant`/`Revoke`; every consuming package elsewhere only ever reads one back with `Get`), `ListCapabilityGrants`/`SetCapabilityGrants`, a new `PermissionOverrideRepository.ListGrants`, and a "Capabilities" column (one checkbox per `rbac.KnownCapabilities`, Admin/SuperAdmin shown as "implicit", audited as `granted_capability`/`revoked_capability` with the same look-up-fresh-then-diff-before-writing and revert-on-audit-failure pattern `rbac.Service.ElevateTier` already uses, so resubmitting the same checked state produces no audit entries). This closes the v0.4.0 checklist item too, as a side effect, since the UI it needed is the same one this milestone item needed. `VERSION` bumped to `0.2.23`. Verified: new `rbac`/`profiles`/`httpapi` unit tests (the gating branch in `resolve`, the grant/revoke diff-and-audit-and-revert logic, the three form-render sites' new disabled/editable/default-image behavior, the new route); new `internal/db` integration tests for `ListGrants` and the new capability value against a real disposable Postgres (`migrate up`/`down 1`/`up` round-tripped cleanly); full `go build`/`go vet`/`gofmt -l`/`go test`/`go test -race` pass. Not done as a separate real-browser pass: this feature is standard CRUD/permission logic already exercised end-to-end through the real chi router and real `html/template` rendering by the httpapi-layer tests (no DOM/JS/async behavior a unit test structurally cannot reach, unlike the bare-metal crash test above) | The existing `manage_model_store` pattern was the exact template needed, down to the overrides-table lookup living behind an exported service method because `internal/httpapi` has no direct DB access (CLAUDE.md: never bypass the repository layer) - reusing it kept this additive rather than inventing a second shape for the same kind of grant. Building the grant/revoke UI generically now, rather than narrowly for just the new capability, was judged worth the larger diff: a second one-off UI later for `manage_model_store` would have meant building this exact page twice | A narrow grant UI for just `manage_profile_image`, leaving `manage_model_store`'s own grant UI for a separate future PR (rejected: two different UI patterns for the same underlying mechanism would exist meanwhile, for no real savings now); a CLI subcommand (`sparky-server grant-capability`) instead of a web UI (rejected: granting access is an in-app Admin action everywhere else in this codebase, and an Admin without host/CLI access to the server could never use it); bundling `engine_version` into the same new capability (rejected: `engine_version`'s own inventory-backed restriction is a separate, still-unbuilt follow-up - PLANNING.md's 2026-10-30 entry already treats it that way, and the Current Sprint wording says "image-permission gating" specifically); a real-browser click-through pass for this change (not done: no part of this feature is the kind of thing only a real browser can exercise, unlike SSE/focus/Chart.js rendering above) |

| 2026-12-02 | The vLLM flag catalog (Current Sprint, Profile tuning) is built: a vLLM profile's `engine_params` is now set from a typed catalog of vLLM's own `vllm serve` flags - 234 entries, pinned to vLLM v0.34.0 - driving validation, argument building, and the profile form together, replacing the hand-written `vllmParams` struct and the raw JSON `engine_params` textarea for vLLM profiles specifically (llama.cpp keeps its own raw textarea; its catalog is the next PR). **Correcting the 2026-10-30 entry's estimate**: investigating against the real, current release found 234 usable engine-config flags, not "roughly 280" - the earlier number was a rough estimate against an older vLLM version, and vLLM's own config surface (18 dataclass groups: `ModelConfig`, `ParallelConfig`, `CacheConfig`, `SchedulerConfig`, `CompilationConfig`, and more) has grown since. **Scope boundary (confirmed with the maintainer)**: the catalog covers every engine/model-tuning flag `vllm serve` exposes, explicitly excluding the separate OpenAI-server-process flags (`--api-key`, `--ssl-*`, `--allowed-origins`/CORS, uvicorn logging, `--root-path`) - server-process/security concerns, not engine-tuning ones, several of which intersect with CLAUDE.md's rule against touching CORS/CSP/CSRF without discussion. A flag whose value is a genuinely nested object (`CompilationConfig`'s pass list, `SpeculativeConfig`, `--hf-overrides`, and 34 others) is deliberately left out of the typed catalog - it stays reachable only through `extra_args`, same as before this change, now closing a real gap where `extra_args` could silently duplicate a flag that already had a typed key (`extra_args` can no longer repeat any of the 234 cataloged flags, not just the 4 Sparky always owned). The two pre-existing, real-launch-confirmed keys that are not EngineArgs flags at all (`enable_auto_tool_choice`, `tool_call_parser` - part of `vllm serve`'s own OpenAI-server CLI, used for tool-calling behavior) are carried forward by hand as a narrow, documented exception to that same boundary, since this project already relies on them with real launch-log confirmation. **Generation**: a new, reusable script, `scripts/gen_vllm_catalog.py` (pure Python stdlib, no new dependency, the first non-Go tooling in this repo beyond `.claude/hooks/guard.py`), scrapes vLLM's own published docs page (sphinx-generated directly from its `EngineArgs`/`AsyncEngineArgs` dataclasses) into `internal/engines/vllm_catalog.go`'s `vllmCatalog` table and `vllmParams` struct, generated in lockstep so the two can never drift; the output is hand-reviewed before each commit (a documented checklist in the script's own module docstring), not run via `go:generate`, since regeneration is meant to be followed by hand-fixes, not silently clobber them. Real vLLM docs surfaced several type-inference edge cases fixed during review: `gpu_memory_utilization`'s real bound is asymmetric (exclusive at zero, inclusive at one) and stays a named special case in `ValidateParams`, not a catalog field; `max_model_len`/`max_num_batched_tokens`/`max_num_seqs` now describe an optional human-readable magnitude suffix in vLLM's own docs that this catalog does not expose, kept as plain integers to match this project's own historical, real-launch-confirmed usage; and `enable_chunked_prefill: false` now correctly emits the real `--disable-chunked-prefill` form vLLM's current docs confirm, rather than being omitted as if unset (the old doc comment's "no `--no-enable-chunked-prefill` form confirmed to exist" is now out of date - vLLM added one). **Confidence, stated plainly** in the generated file's own header comment: most of the 234 entries have zero real-hardware confirmation, transcribed from vLLM's own docs (reliable for a flag's existence and shape, not a substitute for having run it) - the dozen pre-existing keys remain the only ones with real production launch-log confirmation (2026-08-17/2026-08-19 entries). No database or `SCHEMA.md` change - `engine_params` stays opaque JSONB; this is a Go validation/build-logic and form change only. `VERSION` bumped to `0.2.24`. Verified: new `internal/engines` structural tests (`vllm_catalog_test.go`, generated by iterating the real catalog rather than hand-typed per flag - no duplicate keys, every `Key` matches the mechanical transform of its `Flag`, every numeric/choice field set only for its matching type, a regression table pinning the dozen pre-existing keys' exact shape) plus golden `BuildLaunchSpec`/`ValidateParams` tests for one real catalog entry per field type; a new hermetic `scripts/gen_vllm_catalog_test.py` (`python3 -I`, no live fetch, matching `guard_test.py`'s own precedent) covering the HTML parsing, type inference, the negation-pair heuristic, and ASCII sanitization; updated `internal/httpapi` tests for the new catalog-driven form section and its htmx-loaded partial/route; full `go build`/`go vet`/`gofmt -l`/`go test`/`go test -race` pass. Two pre-existing `vllm_test.go` fixtures needed literal-value updates, not behavior changes: `dtype`/`quantization`/`kv_cache_dtype`/`tool_call_parser` now reach the CLI as one `--flag=value` token instead of two (vLLM's argparse reads both forms identically); the `extra_args` examples that used to be "a flag with no typed key yet" (`--enable-prefix-caching`, `--attention-backend`) are now genuinely cataloged and so correctly rejected there, replaced with real still-uncataloged examples (`--speculative-config`, `--compilation-config`). Not done as a real-browser pass: loading the profile form, picking vLLM, and confirming the 18 groups render and save/prefill correctly is standard CRUD/form rendering already exercised through the real router and real `html/template` rendering by the httpapi tests. | Scraping vLLM's own published docs (reviewed by hand, not blindly trusted) over installing vLLM to run `vllm serve --help` directly - installing vLLM's CUDA/torch dependency chain was already noted as impractical in this environment back when `vllmParams` was first written, and the docs page is generated from the exact same argparse metadata `--help` would read, just pre-rendered with types, defaults and choices already spelled out, which turned out more practical than parsing argparse output or dataclass source directly. Committing the generation script as reusable tooling, even though Python is a new category for this otherwise Go-only repo, over a one-off throwaway script - the next PR (llama.cpp's own catalog) needs the same capability, and a future vLLM version bump should regenerate, not hand-edit 234 entries again. | A curated subset of the ~234 flags instead of the full catalog (rejected - the maintainer's explicit priority order already named "every engine flag" first, and the catalog structure extends the same way either way, so there was no real savings in scope-limiting this PR specifically); exposing the OpenAI-server-process flags too (rejected - security/CORS-adjacent flags like `--api-key`/`--ssl-*`/`--allowed-origins` are a different kind of concern than engine tuning, and CLAUDE.md already asks for explicit discussion before touching CORS/CSP/CSRF); adding a "JSON object" field type for the 37 nested-object-shaped flags so they would still appear in the catalog/form (rejected - keeps the form within today's established scalar/enum/list complexity ceiling, matching `env`/`container_options`; those flags stay reachable through `extra_args`, same as before); a `//go:generate` directive over the generated file (rejected - the file is meant to be hand-edited after generation, and a directive implying safe blind re-runs would be misleading). |

| 2026-12-03 | The llama.cpp flag catalog (Current Sprint, Profile tuning) is built, the same way the vLLM one was: a llama.cpp profile's `engine_params` is now set from a typed catalog of 146 real `llama-server` flags (pinned to llama.cpp commit `59b71652`), replacing the old hand-written 3-key `llamaCPPParams` struct and raw JSON textarea. **This closes "every engine we'll support" for the flag-catalog work** - vLLM and llama.cpp are confirmed as the only two MVP engines (Aphrodite stays deferred past 1.0.0), so this is the last engine in this phase, not just the next one. **Source**: llama.cpp's own `tools/server/README.md` embeds a `<!-- HELP_START -->`/`<!-- HELP_END -->` block generated by its own `llama-gen-docs` tool directly from the CLI's argument definitions - three Markdown tables (Common params, Sampling params, Server-specific params) rather than vLLM's separate HTML page per config group, so the exclusion boundary here is a hand-maintained flag list plus two generic textual rules, not a page-level split. **Excluded, matching vLLM's own boundary categories**: server-process/security/diagnostic flags (`--api-key`, `--ssl-*`, `--cors-*`, `--ui*`/`--webui*`, `--tools*`, `--mcp-*`, logging/verbosity flags, and more); the whole speculative-decoding family (`--spec-*`, ~30 flags, detected generically by prefix) since it depends on `--spec-draft-model`, a second model file Sparky's one-model-per-profile data model has no field for (the same reasoning as vLLM's `--speculative-config` exclusion); the multi-model "router" mode (`--models-dir` and siblings) - a different llama-server architecture than Sparky's one-profile-one-instance model; the `*-default`/`*-spec` convenience presets that download and run a specific hardcoded model themselves; and every model-sourcing alternative to Sparky's own Inventory-resolved path (`--model`, `--hf-repo`, `--hf-file`, `--docker-repo`, `--shard`, and more), extending the pre-existing owned-flags set rather than introducing new behavior. `--lora`/`--lora-scaled`/`--control-vector*` stay in the catalog as ordinary string/list fields - legitimate tuning flags that happen to take a file path, the same way `env`/`container_options` already let an operator reference an arbitrary path on the node. **One required legacy-key override**: `-ngl, --gpu-layers, --n-gpu-layers N` lists `--gpu-layers` first, so the mechanical "first long alias" rule would pick `Key="gpu_layers"` - but the column has stored `n_gpu_layers` since before this catalog existed. Renaming it would make `unmarshalParamsObject`'s `DisallowUnknownFields` reject every existing stored profile's `engine_params` on its very next launch, not just its next edit (`BuildLaunchSpec` never re-validates before a plain relaunch) - worse than vLLM's "breaks on next edit-save" caveat. The override keeps `Key="n_gpu_layers"` while `Flag` stays `"--gpu-layers"` (zero CLI-visible change); llama.cpp's current docs also now describe this flag accepting `'auto'`/`'all'` as well as a number, which the override forces back to the historical `FieldInt` shape for the same backward-compatibility reason, not just the key. **A real correctness finding, caught in review before this ever reached a commit**: llama.cpp's own `common/arg.cpp` parser looks up each `argv[i]` as a whole string in a fixed flag table - it never splits on `=` anywhere in that lookup, unlike vLLM's argparse. vLLM's `--flag=value` single-token convention would have silently broken every string/enum/list-valued flag here; every value-carrying type instead emits as two argv tokens (`"--flag", "value"`), confirmed directly against llama.cpp's own source rather than assumed from the vLLM precedent. **HTTP/template layer generalized, not duplicated**, now that a second engine has a catalog: `profileFormValues.VLLMParams` is now `EngineParams` (one shared map); `vllm_params_form.go` is now `engine_catalog_form.go` with `catalogParamsFromForm`/`applyCatalogParamsToForm` taking the catalog as a parameter and a new `catalogForEngineType` lookup (vllm/llamacpp today, `ok=false` - the real "no catalog yet" fallback to the raw textarea - for anything else); `profile_engine_params_section.html`'s top-level branch changed from `{{if eq .EngineType "vllm"}}` to `{{if .Groups}}`, needing no other template change since the per-entry rendering was already catalog-agnostic. One small, deliberate shared-code extraction touches already-merged `vllm.go`: the identical reflection helper (`vllmParamsField`) and enum-membership helper (`stringSliceContains`) moved to `engines.go` as `catalogParamsField`/`stringSliceContains`, used by both adapters - a pure rename-and-move, not a refactor of either adapter's own validation/build logic, which stay separate and hand-written (vLLM's `served_model_name` position-preserving splice has no llama.cpp equivalent, so a single shared generic loop covering both was not attempted). `VERSION` bumped to `0.2.25`. Verified: new `internal/engines` structural tests (`llamacpp_catalog_test.go`, mirroring vLLM's own, with the one documented `n_gpu_layers` key exception) and golden `BuildLaunchSpec`/`ValidateParams` tests per field type (confirming the two-token form directly); a new hermetic `scripts/gen_llamacpp_catalog_test.py` (29 tests, `python3 -I`, no live fetch) covering Markdown-table parsing, the three enum-bracket styles (`{a,b,c}`/`[a\|b\|c]`/`<a\|b>`, the last only when it contains `\|`, since angle brackets are also used for non-enum placeholders like `<dev1,dev2,..>`), an escaped-pipe-in-cell parsing bug and a curly-brace-enum comma-splitting bug both found and fixed during this review, and the `--spec-*`/"has been removed" exclusion rules; updated `internal/httpapi` tests for both engines' coverage through the generalized functions; full `go build`/`go vet`/`gofmt -l`/`go test`/`go test -race` pass. Two pre-existing `llamacpp_test.go` fixtures needed literal-value updates: argument order now follows the catalog's own (llama.cpp's docs table order, functionally irrelevant to its own order-independent parser); the `extra_args` examples that used to be "flags with no typed key yet" (`--jinja`, `--flash-attn`, `--cache-type-k`) are now genuinely cataloged, replaced with real still-excluded examples (`--api-key`, `--spec-draft-n-max`). Manual: reused the disposable stack from the vLLM PR's own review (real server, agent, and running model) to confirm the llama.cpp catalog section renders, saves, and prefills correctly, and that a relaunch with newly-cataloged fields set still comes up healthy. | Finding the `=`-joined-token bug by reading llama.cpp's real parser source before writing `BuildLaunchSpec`, rather than assuming vLLM's convention carried over - the two engines' CLI parsers are different enough (a custom C++ table lookup vs. Python's argparse) that an assumption here would have shipped a catalog that silently breaks every string/enum/list flag at launch. Generalizing the httpapi/template layer now, on this second cataloged engine, rather than adding a second vLLM-shaped parallel path - the vLLM-only names (`VLLMParams`, `vllmParamsFromForm`, the hardcoded `engine_type == "vllm"` template branch) would have been actively misleading once llama.cpp used the same mechanism, and the generalization touches only the dispatch points, not either engine's own validation/build logic. | A curated llama.cpp subset instead of the full 146-flag catalog (rejected - same reasoning as vLLM's own "every engine flag" priority, and the maintainer confirmed treating llama.cpp as the last MVP engine makes completeness here worth the same weight vLLM's got); keeping the speculative-decoding family's non-model-path tuning knobs in the catalog even though they do nothing without `--spec-draft-model` (rejected - confirmed with the maintainer up front, matching vLLM's `--speculative-config` precedent exactly: most of the catalog's speculative section would be inert for anyone not also hand-writing `extra_args`, for little real benefit); a shared generic `ValidateParams`/`BuildLaunchSpec` loop across both adapters instead of the small helper-only extraction (rejected - vLLM's `served_model_name` position-preserving splice and llama.cpp's two-token-vs-`=`-joined difference are real, adapter-specific shape differences that a forced shared loop would have had to special-case anyway, for no real line-count savings and real risk to vLLM's already-shipped, tested behavior). |
| 2026-12-03 | Unified-memory node reservation, raised by the maintainer as an exploratory question (what unified memory - Spark-class hardware where `gpu_memory_gb` and `cpu_memory_gb` describe the same physical pool, not two independent ones - implies for Sparky's RAM/VRAM model and live metrics) and then turned into a concrete feature: flag a node as unified-memory, let an Admin reserve part of its shared pool, and stop a container launch from using the whole thing. Migration `000051` adds two `nodes` columns with deliberately different lifecycles: `is_unified_memory boolean NOT NULL DEFAULT false` is a hardware fact, set once at registration like `gpu_memory_gb`/`cpu_memory_gb` themselves, with no edit path; `memory_reserved_gb numeric NOT NULL DEFAULT 0` is an operational tuning knob, editable afterward on the existing Admin-only `/nodes/{id}/edit` page (`nodes.Service.SetMemoryReservedGB`, audited as `set_node_memory_reservation`, `rbac.CanManageNodes`-gated) since the right value depends on real workload behavior an operator only learns once the node is in use. **Enforcement is deliberately two layers, not one**: `internal/profiles.Service.resolve` rejects a profile save whose explicit `container_options.memory_gb` already exceeds `gpu_memory_gb - memory_reserved_gb` at save time; `internal/lifecycle.Service.LoadInstance` (given a new `nodeLookup` dependency) checks again at launch time, because a node's reservation can drift after a profile was last saved, and - the part that actually delivers "containers can only use the remaining memory" - auto-injects `MemoryGB` as the real cap when a profile never sets it at all, rather than merely validating an opt-in setting. Both checks are containers-backend only; a bare-metal profile can never carry a non-zero `container_options` under the existing save-time rule, so a bare-metal unified-memory node (a Spark run bare-metal) gets no real enforcement - Sparky has no mechanism to cap a plain process's memory, and this change does not invent one, documented in `SCHEMA.md` and in code rather than silently assumed. **Chart design, confirmed with the maintainer**: keep the Metrics dashboard's existing GPU-memory and system-memory panels rather than merging them into a new panel type; relabel a unified node's series in both (`internal/httpapi/metrics.go`, `" (unified)"` suffix) and overlay the reservation as a dashed reference line (`web/static/js/metrics.js`'s `buildDatasets`, matched by a `" reserved threshold"` label suffix rather than a new typed field, to avoid widening the chart-data wire shape). One refinement made during implementation, not literally spelled out when the chart design was agreed and confirmed by a dedicated test pair: the `" (unified)"` label suffix applies whenever `IsUnifiedMemory` is true (a hardware fact, independent of reservation state), while the threshold line only appears when `MemoryReservedGB > 0` (nothing to draw otherwise). Verified: new/updated unit tests in `internal/nodes`, `internal/db`, `internal/httpapi` (registration, node edit, metrics chart data), `internal/profiles` (save-time rejection), and `internal/lifecycle` (launch-time reject and auto-inject, via a new `fakeNodeLookup` test fake); full `go build`/`go vet`/`gofmt -l`/`go test`/`go test -race` pass. Manual, against the disposable dev Postgres and a second real bare-metal agent (`dev-node-2`, 64 GB GPU memory, 16 GB reservation set through the real edit form with a real CSRF-protected POST): confirmed the real audit row, the real persisted `memory_reserved_gb`, and the live Metrics page's own embedded chart JSON showing `"dev-node-2 (unified)"` for the real reading and `"dev-node-2 reserved threshold"` as a flat 49152 MB line in both panels. **Not verified**: the launch-time cgroup enforcement itself (`profiles`/`lifecycle` reject-and-auto-inject) against a real Docker/Podman container launch - confirmed only through automated service-layer tests with exact numeric assertions, not a live container runtime, given the disproportionate setup a third, container-backed, GPU-passthrough node would need here; left as an acknowledged gap rather than claimed as done. | A hardware-fact/tuning-knob split for the two new columns mirrors the project's existing precedent (`gpu_memory_gb`/`cpu_memory_gb` frozen at registration, `comment` editable afterward) rather than inventing a third edit-lifecycle shape. Two enforcement layers catch two different gaps a single layer cannot: save-time catches an operator setting too high a `memory_gb` by hand; launch-time catches reservation drift and is the only layer that can auto-fill a cap for a profile that never mentions `memory_gb`. A label suffix plus a specially-named series, rather than new typed fields on `chartSeries`, keeps the existing Go/JS chart wire shape unchanged, matching how the metrics panels already distinguish series purely by label today | Merging GPU-memory and system-memory into one new unified panel for a unified node (rejected, maintainer's explicit call - the two existing panels relabeled plus an overlay keeps today's dashboard layout stable for every node, unified or not); enforcing `gpu_memory_gb == cpu_memory_gb` for a unified node at the database or save-time level (rejected - real hardware can report a visible-to-GPU total slightly below system RAM via firmware reservation, so this stays a documented expectation, consistent with how `required_memory_gb`/`engine_version` already fail clearly at launch rather than being guessed or enforced at save time); a typed reservation-threshold field on `metricsChartData` instead of a label-suffix convention (rejected - a second series with a recognizable label needed no change to the Go struct, the JSON wire shape, or every existing consumer of it); enforcing the reservation for bare-metal too by inventing a new process-memory-capping mechanism (rejected as out of scope for this feature - flagged as a known, documented limitation instead) |

---

## Known Issues and Technical Debt

| Issue | Severity | Deferred Because |
|-------|----------|-------------------|
| CDI GPU passthrough on Podman is verified at the backend level on one host only: Podman 4.9.3, rootless and rootful, on the RTX 4090 laptop, driving the real `containers.Backend` against a real daemon (2026-10-13; see that date's Decisions Log entry for what was found and fixed). The rootful system socket (`/run/podman/podman.sock`) was then verified the same way on 2026-10-13 - all four gated tests in `agent/runtime/containers/realdaemon_test.go` pass as root, and the rootful CLI shows the same CDI behavior (including the same rejected 0.7.0 spec). Still unverified: the packaged agent running as `serviceloop`, which cannot reach either Podman socket as shipped (no `DOCKER_HOST` anywhere, `ProtectHome=true` hides `/run/user`, `/run/podman` is root-only, `sparky-agent setup` does not provision Podman); a Podman other than 4.9.3; and the full stack (server, agent, real model, GPU utilization rising) across each distribution the fleet is meant to run - Debian, Ubuntu, the RHEL family (Rocky/Alma/RHEL; Oracle Linux is covered by the same family, being RHEL-binary-compatible), where the always-read-only model mount probably needs a SELinux label option, and SUSE Linux Enterprise Server, an AppArmor/zypper combination not yet touched at all. See the 2026-11-17 Decisions Log entries for why these distributions specifically, and for Fedora and Amazon Linux, which are expected to work but are not part of this required pass (low priority to test, not excluded as unsupported). | Medium | Fixed in code and proven at the backend level; the remaining items are the approved Podman validation plan's later stages (agent-side GPU checks, Podman provisioning in `setup`, then a full-stack run in each mode and distribution), which cannot be shortened by the backend test alone |
| A profile's shared memory size (`shm_size_gb`: a vLLM engine parameter until 2026-10-30, a container option since; fourth and last of the four vLLM-script fixes approved 2026-08-17, landed 2026-08-19 - see that date's Decisions Log entry) sets `HostConfig.ShmSize`/`IpcMode` on the containers backend, but what value is actually right for a given real multi-GPU tensor-parallel workload has never been confirmed - unlike the other three fixes, this one was never itself a literal flag in a vLLM startup log to begin with (`--shm-size`/`--ipc=host` are `docker run` flags, not `vllm serve` arguments), so it reflects well-documented vLLM/NCCL guidance rather than a specific confirmed number | Low | Needs a real multi-GPU tensor-parallel launch under real NCCL load to tune/confirm against, which this project does not have access to (every node available, Spark included, has exactly one GPU - same access gap as the multi-GPU telemetry row below). The request-shape itself (`HostConfig.ShmSize`, `HostConfig.IpcMode` reaching the Docker Engine API correctly) is fully verified via the existing `fakeDockerClient` capture pattern in `containers_test.go` |
| `agent/telemetry.Collector`'s per-GPU write path (schema, protocol, collection, ingestion) is real end-to-end and confirmed against real single-GPU hardware (`gpu_metrics` rows landing with values matching a direct `nvidia-smi` query exactly - see the 2026-08-18 Decisions Log entry), but a genuine multi-line/multi-index `nvidia-smi` invocation has never executed against real hardware - every node available to this project (the RTX 4090 laptop, the Dell Precision RTX 3080Ti) has exactly one GPU | Low | Requires a real multi-GPU node to close, which this project does not have access to; the per-GPU parsing/write logic itself is unit-tested (a fake command runner exercising a realistic two-line multi-GPU CSV shape; a synthetic two-`gpu_index` Postgres integration test proving the schema disambiguates), so the gap is specifically "does a real multi-GPU `nvidia-smi` invocation actually emit one CSV line per GPU, in the order assumed," not "is the write path correct for the shape it's given" |
| **Verified** (see the 2026-12-01 Decisions Log entry below) - Metrics page chart's multi-node timeline-alignment bug was fixed in code (2026-09-08: category x-axis replaced with a real linear time scale, real Unix-millisecond timestamps instead of pre-formatted/bucketed strings) and covered by unit tests proving the server-side contract, but had not been visually reconfirmed in a real browser against two concurrently-reporting nodes since the two-Spark fleet used to find and screenshot the original bug was torn down before this fix was written. Confirmed against a real headless Firefox with two synthetic nodes reporting on independent, non-coincident ticks - no abutting-blocks artifact, both series correctly overlaid by real time | Low | Was a "look at it" gap until geckodriver became available this session; now closed |
| `agent/enginetransfer`'s download/checksum-verify/extract/symlink-swap flow is verified only against an `httptest.Server` and a faked `tar` shell-out (gzip standing in for xz in tests, since Go's stdlib has no xz support) - it has never downloaded a real GitHub Release asset or extracted a real `.tar.xz` on real hardware, since no engine release tarball has actually been published to the main Sparky repo's Releases yet | Medium | Requires a first real maintainer-built `llamacpp-<version>-<arch>.tar.xz` (+ `.sha256`) to actually exist as a published release before an end-to-end pass is possible - same "logic and tests first, real artifact later" gap as `internal/engines`' unverified-against-a-live-install vLLM adapter. `runCommand` itself (the real, non-faked shell-out) is exercised against the real system `tar` binary (`TestRunCommand_RealTarBinary`), so only the specific `-xJf`/`.xz` combination and a real GitHub download are unverified, not the shell-out mechanism itself |
| **Verified** (see the 2026-12-01 Decisions Log entries below) - "Level A + Tier 0" of the live-page data-refresh fix (2026-09-08 Decisions Log - morph-swap the SSE-triggered refetch via a vendored idiomorph, scope refetches to per-page SSE topics, a `document.activeElement` focus guard, the `instance_health` listener) was fixed in code but had not been reconfirmed in a real browser; the two-Spark fleet used to find the original open-control-destroyed bug was torn down before this fix was verified against it. Confirmed against a real headless Firefox: a real SSE event fired while a checkbox had focus was dropped entirely (no reload, focus and DOM untouched), and the same event fired after the checkbox lost focus morph-updated the page in place (the dismissed row disappeared) with no full page reload either time. `instance_health` specifically, including a real running instance going from healthy to dead, is also now confirmed - see the second 2026-12-01 entry | Low | Was a "look at it" gap until geckodriver became available this session; now closed in full, including the `instance_health`/Profile-row case |
| The Dashboard's per-instance "load strips" (2026-09-10 Decisions Log entry) source their GPU utilization/memory from `gpu_metrics` rows correlated to a running instance by `internal/metrics.Service.HandleTelemetry`, which attributes a telemetry tick to at most **one** active instance per node (`FindActiveByNode`). On a node running more than one instance concurrently, every such instance's strip would show the same node-total load rather than that instance's own share | Low | The fleet runs one instance per node today, so per-node load == per-instance load and the strips are exact. True per-instance GPU attribution would need the agent to break telemetry down per running engine (a bigger agent + protocol + ingestion change); `buildDashboardLiveData` already averages multiple GPU indices per reading, so the remaining gap is specifically multiple *instances* sharing one node, not multiple GPUs |
| Containers the Docker/Podman backend creates are only ever removed by a normal unload (`containers.Backend.Stop`, called from `agent/connection`'s `runUnload`); nothing else cleans them up, so stale containers accumulate and are never reconciled against what the central app thinks is running. Leftovers come from: (a) a launch that fails after its container exists - `runLoad` reports `failed` both when `Start` errors (a `ContainerStart` failure after a successful create leaves a created-but-never-started container) and when the load-time readiness check fails, but in neither case stops or removes the container, so a hung engine keeps holding its GPU memory and host port (a relaunch then fails with a bind error) and a crashed one leaves an exited container; (b) an engine that exits or is OOM-killed later (no `AutoRemove` is set, deliberately, since the failure report needs the container's logs); (c) a failed unload. The user's concern, found during PR #150's manual testing on the Sparks: a container's command line, image, environment and mounts are fixed at create time, so as a profile is edited and relaunched (engine params, image, model or quantization, port) the older containers keep the previous, now-static configuration - they pile up, are easily mistaken for the current one, and would run the stale configuration if anyone ran `docker start` on one. | Medium - required for the 1.0.0 release | Not fixed in PR #150 (descriptive container names), which was kept scoped to naming and label-based lookup; recorded here at the user's request to be fixed in its own change, which the maintainer has made a requirement for the 1.0.0 release (2026-10-08). Needs decisions before building: (1) what happens to the container of a failed or crashed launch - it must stay available for the 1.0.0 GUI log viewer (its own v1.0.0 milestone item) until the operator unloads it or the profile is launched again, or its log tail and exit reason must be captured and stored before it is removed, so removing it the moment it fails is no longer an option; (2) before creating a container for a profile, remove that profile's earlier containers - this needs a `sparky.profile_id` label (PR #150 sets only `sparky.instance_id` and `sparky.managed`); (3) a sweep at agent start/reconnect that removes `sparky.managed=true` containers whose instance the central app does not list as `starting`/`running` (the reconnect reconciliation, `lifecycle.ReconcileNode`, today only asks about rows it already believes are `running`, so it would need an authoritative list); (4) how to treat containers from before the label existed (legacy `sparky-instance-<id>` names, no label) without ever touching a still-running engine from an older agent; (5) whether the agent decides alone or the central app directs removal. Safety rules for whatever is built: never touch a container whose instance is `starting`/`running`/`stopping` per the central app, never touch a container that is not Sparky's (`sparky.managed` label or the legacy name prefix), and consider a report-only first pass since this deletes real containers. **Design decided 2026-10-08** - see that date's "container cleanup and log archive" Decisions Log entry: archive the log before any removal, a server-driven scheduled sweep with a preview, and a manual cleanup with a per-container line count; it replaces decision (1) above, since an archived log means a failed container no longer has to stay alive. **Progress, 2026-10-09:** the container's log is now archived before removal on Unload (0.2.9), a failed launch (never started or never ready) is stopped, archived and removed, and every older container the same profile left behind is stopped, archived and removed before the profile launches again (0.2.10, new `sparky.profile_id` label and `profile_id` on `load_instance`; decisions (1) and (2) above are done). **Still open:** decisions (3) to (5) - a sweep for containers nothing else reaches (an archive that did not go through, an engine that died while the instance row still says running and is never unloaded, a profile that was deleted or renamed, containers started before the label existed, which replace-on-launch cannot find) - which is step 2 of the lifecycle checklist (scheduled and manual cleanup). **Built 2026-10-26 (0.2.17)** as stale container monitoring (None / Report / Prune on a schedule, plus the Container cleanup page): decisions (3) to (5) are done, the central app directs every removal, and legacy unlabelled containers are removed only once exited. What remains unverified there (Docker on a real Spark, Podman other than 4.9.3, a real browser) is in the "Stale container monitoring built" Decisions Log entry. |
| **Fixed** (see the Decisions Log entry below) - bare-metal engine output used to be kept only in an in-memory, byte-capped ring (`agent/runtime/baremetal` `logBuffer`), not line-aware and lost when the agent restarted. Anything that archived a bare-metal instance's log (the 2026-10-08 container log archive) could therefore save only what the buffer still held, so "ALL lines" meant "everything in the buffer" there, and a crashed agent lost the log entirely | Medium - required for the 1.0.0 release | Was accepted for the first version of the log archive by the maintainer (2026-10-08); the v1.0.0 "Bare-metal engine log retention" milestone item is now built - see the Decisions Log entry below for what changed |
| Not verified on real hardware or in a browser, for the three 2026-10-08 lifecycle fixes: (a) the docker-group join (`EnsureContainerRuntimeGroupMembership`) was only unit-tested, never run through a real `usermod` on a Docker host - re-run `sudo sparky-agent setup` on a Spark with `SPARKY_RUNTIME_BACKEND=docker` and confirm `serviceloop` is in the `docker` group and the agent reaches the socket; (b) the Dead state and `Stop` on an exited or missing container were verified against a real Podman daemon and a real Postgres but not a real Docker daemon, and the red Dead badge was not looked at in a browser; (c) health-resume was never exercised with a real agent restart against a real server and container (kill or upgrade the agent with a model loaded and confirm the Dashboard health keeps updating). | Low | Found while closing the three fixes; the logic is covered by tests (with mutation checks) and the daemon calls were checked on Podman, but each needs a human with the Sparks. Fold into the next real fleet-testing pass. |
| A `check_instance` that gets no answer at all - the agent is up but its runtime daemon is unreachable, so `runCheckInstance` logs and sends nothing - leaves the row exactly as it was, with no timeout, so a node whose Docker daemon is down shows its instances as healthy or running at their last values indefinitely. Related and also deferred: the Dead report carries no exit code or OOM flag (the health detail is numeric-only), so the operator sees that an instance is dead but not why until the log viewer and archive exist. | Low | Left out of the Dead-state change to keep it scoped (2026-10-08 Decisions Log); the exit reason is expected to arrive with the log archive. A server-side timeout would need a decision on what the central app should show when an agent is connected but silent. |
| `nvidia-ctk` 1.20.1 generates CDI specs that Podman 4.9.3 cannot parse: the auto-generated `/var/run/cdi/nvidia.yaml` (`cdiVersion` 0.7.0, written by `nvidia-cdi-refresh.service` on boot and on driver or toolkit changes) contains an `additionalGids` field, and Podman 4.9.3 rejects the whole file with "json: unknown field" - visible only at `--log-level=debug`, never in normal output. A node then works only if a parseable spec exists in `/etc/cdi` (on the 4090 laptop a hand-downgraded `cdiVersion: 0.6.0` copy), and can break silently when the refresh service regenerates the newer one. | Medium | Operational, not a Sparky code defect, found 2026-10-13. Needs documenting in `docs/AGENT.md` and, once built, surfacing in the agent-side `check-gpu` and node-level GPU probe (the approved validation plan) with the exact remediation, since the failure otherwise looks like a GPU-less container |
| On Podman the Docker-compatible create call refuses a shm size together with the host IPC namespace ("cannot set shmsize when running in the host IPC Namespace"). The agent sends both for a vLLM profile with `shm_size_gb`. Fixed for GPU launches (they go through the native API, which now drops the size under host IPC); a Podman profile with no GPU that sets `shm_size_gb` still goes through the compat API and would fail the same way. | Low | A GPU-less vLLM profile on a Podman node is not a realistic configuration, so the compat path was left as is; the fix is the same one-line drop in `Start` if it ever matters. Docker was not tested for this combination |
| **Fixed** (see the Decisions Log entry below) - `RequireCSRF` (`internal/httpapi/csrf.go`) used to only check a request whose Content-Type was `application/x-www-form-urlencoded` or `multipart/form-data` (`isFormRequest`) and pass every other request through unchecked, by design, for the JSON login API. Noticed 2026-10-26 while testing the alerts POST routes (a POST with no Content-Type was not rejected for a missing token). A cross-site HTML form can send `enctype="text/plain"`, which was also not a form request by that test, so on any state-changing route whose handler takes its input from the URL path (Load, Unload, Cancel, alert read and dismiss) the CSRF token check was not what stopped a forged cross-site POST. What stopped it in a current browser was that the session cookie is `SameSite=Lax` (`setCSRFCookie` mirrors `setSessionCookie`'s attributes), so it was not sent on a cross-site POST and `RequireSession` refused the request. That reliance on `SameSite` alone had not been tested against a real cross-site form in a browser here. | Low | Was not touched for a while: the project rules forbid changing CSRF configuration without explicit instruction. Fixed once the maintainer gave that instruction - see the Decisions Log entry below for what changed |
| The web UI is not responsive and is unusable on a phone or a portrait tablet. Found 2026-10-26 while testing the Groups page in a real browser; the viewport meta tag is present, but the layout (`web/static/css/main.css`) keeps the sidebar at a fixed width beside the content at every window size, and the only media query in the stylesheet is the Alerts page's `max-width: 900px` stacking. Measured in headless Firefox at the narrowest window it allowed (a 500px-wide viewport), as the width the page needed versus the 500px available: Users 1040px, Settings 1032px, Nodes 862px, Dashboard 826px, Groups 578px; only the Audit log page fit. The cause is the fixed sidebar plus wide data tables that are not contained in their panel, so the page scrolls sideways and some controls, such as a table's action buttons, end up off-screen. Not measured: a real phone or tablet, landscape, or tablet portrait widths (600px and up), which fall between this and the desktop layout the pages were built for | Medium - tracked in the v1.0.0 milestone list; whether it lands before or after 1.0.0 is not decided | Not fixed in the application groups PR (#171), which was kept to that feature and made its own page no worse than the existing ones (long DNs wrap); it is a layout change touching every page and needs a design pass first (navigation pattern for small screens, which tables reflow and which scroll) |
| Profile environment variable values are stored in plain text, shown in plain text on the profile form, and sent to the node in `load_instance`. A token placed in one (a Hugging Face token, an API key) is readable by anyone who can open the profile's edit page and by anyone with access to the database. The audit log records variable names only, never values. | Medium | The maintainer's decision (2026-10-30) to accept this while the feature is tested, and redact for proper security of sensitive credentials afterward. The design question to settle then: mask on display, or keep secrets out of the database altogether (a reference to a secret held on the node or in the server's environment) |
| The new container options are verified on real Podman 4.9.3, rootless and rootful, over its native API (`TestRealDaemon_ContainerOptions_*`, build tag `realdaemon`; seccomp, AppArmor, a device, unlimited memlock and privileged mode each compared with a control container), and by two real launches through the whole stack on the rootful daemon on the RTX 4090 laptop (2026-11-04), with every setting read back from the running container: vLLM serving Qwen2.5-0.5B (env, `extra_args`, shared memory, memlock, nofile, init, `IPC_LOCK`, `seccomp=unconfined`, memory and CPU limits) and llama.cpp serving Qwen2.5-Coder-7B-Instruct Q8_0 on the `server-cuda` image (`LLAMA_ARG_N_PARALLEL` seen by the engine itself, host networking, an extra read-only mount, a dropped capability, `no-new-privileges`, `apparmor=unconfined`). Not verified: the Docker Engine path against a real Docker daemon (only the `fakeDockerClient` capture tests, so every field name is checked against the library's types but not against dockerd), the effect of `label=` (SELinux is off on this host), a device passthrough inside an engine launch (checked only in the GPU-free test, with `/dev/fuse`), and a launch on a DGX Spark. | Medium | This host has Podman but no Docker daemon, and the maintainer's DGX Spark and Dell Precision nodes were not used for this change. Run the realdaemon tests against a Docker socket and launch a profile with env and container options on a Spark (Docker) before relying on it |
| The llama.cpp adapter's default image, `ghcr.io/ggml-org/llama.cpp:server`, is by upstream's tag naming the CPU-only build (the CUDA build is `server-cuda`); not run here. On a GPU node with the default image, `--gpu-layers` would be accepted and the model would run on the CPU, slowly, with no error, because the GPU is injected into the container either way. A GPU launch needs the profile's image override: observed 2026-11-04, `server-cuda` served the 7B Q8_0 model at about 47 tokens/s generation with 8 GiB of VRAM in use. | Medium | The image field is the existing mechanism, and what the default should be belongs with the engine-inventory work (the maintainer's plan is that profiles can only pick engines in the inventory). Until then a llama.cpp profile on a GPU node should set the image |
| The agent picks a GGUF file for a quantization with a case-sensitive substring match on the file name (`agent/connection` `resolveModelPath`), and Qwen's official GGUF files are lowercase (`qwen2.5-coder-7b-instruct-q8_0.gguf`). An inventory entry whose quantization is typed in the usual uppercase (`Q8_0`) finds no file and the launch fails with "expected exactly one .gguf file matching quantization". Found 2026-11-04. The Inventory scan and import avoid it because the scan derives the label from the file name. | Low | Not yet reached by a normal flow; a model download requested with a typed quantization would hit it. A case-insensitive match is the likely fix, but it needs a decision on two files that differ only by case |
| The hand-downgraded CDI copy in `/etc/cdi/nvidia.yaml` that Podman 4.9.3 needs (see the `nvidia-ctk` 1.20.1 row above) goes stale at every NVIDIA driver update, because `nvidia-cdi-refresh` regenerates only `/var/run/cdi`. Hit 2026-11-04 on the RTX 4090 laptop after the driver moved from 580.178.04 to 580.196.07: every Podman GPU launch, rootless and rootful, failed with "cannot stat .../libEGL_nvidia.so.580.178.04". Fixed by regenerating the copy from `/var/run/cdi` (version set to 0.6.0, the `additionalGids` blocks removed). | Medium | Operational, not a Sparky code defect. `sparky-agent check-gpu` was not run while the spec was stale, so what it reports for this case is unchecked; its hint should name the library the runtime could not find and say to regenerate the `/etc/cdi` copy |
| Podman's Docker-compatible create call silently drops `Ulimits` (verified on 4.9.3), so a launch that took that path on Podman would run without the limits and say nothing. Today none does: a Podman node always requests its GPU by CDI name, which routes the create through the native API. | Low | Only a Podman launch with no GPU request would take the compatible path, and the agent never makes one. If a GPU-less Podman launch is ever added, route it through the native API too, or have `Start` refuse options the compatible API is known to drop |
| Container options are accepted for any Docker or Podman node but are not checked against what that node can do: a `--device` path that does not exist, a `--cpus` above the core count, or an unsupported `--security-opt` fails at container create time, reported as a failed launch with the runtime's message. The form also always shows the Container section, even for a bare-metal node (where the service refuses it with a clear message). | Low | Matches the existing "attempt and report failure" approach for `image`/`engine_version`. Hiding the section by the chosen node's runtime backend is a UI refinement, planned with the flag-catalog form work |
---

## Dependencies and Blockers

- Microsoft Entra ID sign-in and group membership (v1.0.0 item) can only be
  verified against a real Entra tenant, where someone can create an app
  registration, grant it Microsoft Graph permissions with tenant admin
  consent, and create test users and groups. None is usable from the
  development machine, and as of 2026-10-27 the position is: the build uses a
  fake tenant, and real-tenant verification is a probe program that whoever has
  a tenant builds and runs from the public source, sharing a report that is
  safe to share by construction (`docs/ENTRA_DESIGN.md` section 8). Until a
  probe report has been analysed the work is "verified against a mock only",
  never "verified". The AD path has the same gap: it has only been tested
  against a fake directory.
- Budget approval for a 4-node, 200GB/s switch is pending - blocks true 4-node
  clustering, but 2-3 node direct-cable clustering is unblocked and can proceed.
- CDI/Podman GPU passthrough verification is what's actually blocking the v0.1.0
  "Agent: Docker/Podman runtime backend" item's top-level checkbox, not v0.4.0
  (Historical metrics, an unrelated milestone - this line originally misstated
  that). The laptop (RTX 4090) and Dell Precision (RTX 3080Ti) are both already in
  hand and in active use as this project's primary dev/test hardware. The
  2026-08-13 note that the laptop's GPU "can't be passed through to a
  container at all" was superseded on 2026-10-13: a parseable CDI spec in
  `/etc/cdi` was all that was missing, and the backend-level mechanism is now
  verified on that same laptop against both a real rootless and a real
  rootful Podman 4.9.3 daemon (see that date's two Decisions Log entries and
  the 2026-11-17 correction entry). What still validates the Docker/Podman
  backend's CDI passthrough for this checkbox, now that the mechanism itself
  is proven, is the full-stack run named in the 2026-11-17 entry - the
  packaged agent as `serviceloop`, across Debian, Ubuntu, the RHEL family,
  and SUSE Linux Enterprise Server - which is what actually waits on the
  Dell Precision. It's similarly unconfirmed whether the "separate laptop GPU"
  the 2026-08-11 Decisions Log entry describes (nvidia drivers not loaded, a
  different blocker than the RTX 4090's) refers to the same machine or a third
  one - this environment's own dev sandbox has no GPU at all either way - see
  the CDI Known Issues row.
- Real DGX Spark hardware was needed for v0.2.0's Docker runtime-backend GPU
  passthrough validation (not, as previously stated here, the bare-metal
  backend - see the 2026-08-13 Decisions Log entry). As of 2026-08-19, that
  hardware was in hand and being actively used; as of 2026-08-20, the
  validation itself is done - see that date's Decisions Log entry. Also as
  of 2026-08-19, this was a Docker-only item, not "Docker/Podman" as
  previously stated here - the fleet's Spark workstations ship with Docker
  and stay on it deliberately, matching NVIDIA's own Spark workflow
  assumptions, with no desire to switch to Podman there. CDI/Podman
  validation itself moves entirely to the Dell Precision RTX 3080Ti bullet
  above instead, since Spark will never run Podman - that bullet's "already
  in hand" describes physical possession, not that the machine is currently
  racked/configured/online for active testing the way the RTX 4090 laptop
  is; per the user directly, Podman/CDI validation specifically waits until
  the Dell
  Precision is brought online, a distinct blocker from simply possessing
  it.
- The bare-metal runtime backend's real-hardware validation blocker is
  resolved as of 2026-08-14 - done directly against the RTX 4090 laptop,
  see that date's Decisions Log entries and the milestone item's own
  writeup above. The only piece of it still open is the vLLM
  CLI-argument-shape question, tracked in Known Issues, not blocked on
  hardware access (a real vLLM install was simply not attempted this
  pass, by choice).

---

## Future Ideas

- **Write the full GUI manual test plan at release-candidate time** - a
  complete, step-by-step manual test plan for the web GUI, written once the
  GUI reaches its final release-candidate state and not before: the interface
  is still changing (the Models redesign completed 2026-10-01, but v0.3.0
  clustering and other work ahead will change the GUI again), and a plan
  written against a moving target goes stale before it is used. Scope: every page and
  flow reachable at each permission tier, in a real browser, executed and
  recorded as a new ARCHITECTURE.md Manual Tests gate before a version is
  tagged. Starting material: the real-browser checks done ad hoc during the
  Models redesign (Inventory Simple/Advanced, download and peer copy, cancel
  and resume, incomplete-download cleanup, delete, live refresh).
- Native Vault sidecar/CSI integration in the Helm chart, if a concrete user need
  emerges (deliberately deferred - see Decisions Log)
- Additional engine adapters beyond vLLM/Aphrodite/llama.cpp as the ecosystem evolves
- **koboldcpp as a second real `engine_type`** - the 2026-08-20 engine-release
  bundle tooling (`scripts/build_engine_release.sh` and friends) was
  deliberately designed generically (a per-engine recipe file) so onboarding
  koboldcpp onto the same build/publish tooling is a small config addition,
  not a rewrite - but it also needs its own, separate work first: a new
  `profile_engine_type` enum value, a migration, and an `internal/engines`
  adapter, none of which exist today. koboldcpp's own build system (likely
  not the same CMake-based one llama.cpp uses) needs its own investigation
  whenever this is actually picked up.
- **Automate the engine-release bundle pipeline** - `scripts/build_engine_release.sh`/
  `scripts/publish_engine_release.sh` (2026-08-20 Decisions Log) are manually
  invoked today by design, as a deliberate first increment. The next step is
  a GitHub Actions workflow (this repo's first) that checks upstream llama.cpp
  daily for a new release, and if found, runs both scripts unchanged - a
  matrix job per architecture on GitHub-hosted runners (`ubuntu-latest` for
  amd64, `ubuntu-24.04-arm` for arm64 - confirmed free for this public repo),
  installing NVIDIA's CUDA toolkit at build time (no self-hosted runner or
  owned ARM64/CUDA hardware needed, since `nvcc` cross-compiles device code
  without a physical GPU present) - then auto-publishes with no approval
  gate. Before building this: confirm real `CMAKE_CUDA_ARCHITECTURES` values
  against the actual fleet (`nvidia-smi --query-gpu=compute_cap`), and get at
  least one real bundle manually built, published, and verified on real
  hardware first (see `ARCHITECTURE.md` Testing Strategy's manual checklist
  and the 2026-08-20 Decisions Log entry).
- Cross-node comparison views in the historical metrics dashboard
- **`cmd/sparky-agent` Windows build (post-v1.0.0)** - x64 first, ARM64 later if/when
  Windows-on-ARM hardware with a real discrete NVIDIA GPU exists (not the case today -
  see 2026-08-19 Decisions Log entry). Scoped narrowly to the bare-metal runtime
  backend with llama.cpp only, not full parity with the Linux agent's containers
  backend, `agent/provision` service-account setup, or systemd-equivalent lifecycle -
  those need real Windows-specific design work (a Windows service account/ACL model,
  a Windows Service wrapper in place of systemd, GPU passthrough for the containers
  backend is questionable on native Windows containers at all). `cmd/sparky-server`
  itself has no OS-specific coupling and isn't part of this - only the agent.
- **Real self-service "forgot password" for local-only accounts** - local-only
  accounts (built 2026-08-25, see Decisions Log) intentionally ship without
  this: today, a local user who forgets their password has no self-service
  recovery path at all - only an Admin/SuperAdmin resetting it directly via
  the Users & permissions page's per-row reset form. A real forgot-password
  flow needs an out-of-band delivery channel (email, most likely) this
  project has never needed before - `internal/auth`'s Argon2id `HashPassword`/
  `VerifyPassword` already exist and are reusable as-is, but a token-issuing
  mechanism, a token store or signed-token scheme, and an actual mail-sending
  integration are all new surface, flagged by the user as real roadmap but
  distant enough not to design now.
- **Live-refresh "Level C"** (2026-09-08 Decisions Log) - per-resource SSE
  channels plus client-side rate/ETA interpolation, on top of Level B. Wanted by
  the user but not needed at current or near-term scale; revisit when the user
  base crosses roughly 150 people (about 75+ concurrent SSE connections) or node
  count goes from a handful to hundreds. The one piece with value independent of
  scale - interpolating a progress bar smoothly between sparse server updates -
  can be pulled into Level B early if the snapping looks bad.

- **Help distinguishing profiles of one model** - several profiles can load
  the same inventory model with different engines or parameters, and since a
  profile's name is the model id clients see (2026-10-08 Decisions Log), each
  needs a distinguishable one; more models will share the same GPUs over time.
  The name field's hint and the clear duplicate-name message exist; still to
  build: a "Suggest name" button composing a name from the profile's model,
  quantization, engine and key parameters (within the model-id rule and its
  64-character limit, always editable), and a same-model view - other profiles
  of the same model on the profile form, grouping on the Profiles page, and the
  served model id shown on the Profiles page and the Dashboard.

- **Cold storage for aged audit and metrics data** - move closed months of
  `audit_log`, `metrics` and `gpu_metrics` out of the live tables so day-to-day
  queries stay fast, on demand or on a schedule, with an optional remove-live-data
  flag; metrics are downsampled on the way out into 30 second to 5 minute buckets
  that store min and max (the average is computed when displayed - see the caveat
  in the Decisions Log row). Built on
  monthly Postgres partitions. Outline decided 2026-10-09 (Decisions Log); the
  searchable-or-restorable question, the storage location (disk, NFS, an
  `archive` schema, later S3), dataset scope and who may remove live data are
  still open. Not tied to the container log archive and not scheduled.

- **Profile locks and scheduled rotation** - a user or team requests a lock on a
  Model profile, an Admin approves or denies it, and while the lock is active that
  profile loads on a schedule and keeps running until the next locked profile is
  due to rotate in. Raised 2026-10-07 next to the free-text `comment` field on
  Nodes, which is interim tooling (operators note by hand which team is using a
  node today) and not part of this feature. Not scoped, not tied to a version, and
  not decided; the sketch below is starting material only.
  - A `profile_locks` entity: who or which team asked, the requested window or
    recurring schedule, a status (`pending`, `approved`, `denied`, `active`,
    `expired`) and the approving Admin.
  - An approval workflow: who may request, and who may approve (likely Admin and
    above, mirroring the other approval-shaped gates in `SCHEMA.md`).
  - A rotation mechanism: what triggers the unload of the current instance and the
    load of the next scheduled one, and how that works with the existing
    `internal/lifecycle` orchestration and the Green/Blue/Red eligibility checks.
  - Open questions: whether a lock stops manual loads and unloads by anyone who
    does not hold it or only warns them; what happens when a rotation is missed
    (node offline, out of memory); whether the feature needs its own audit
    actions.
