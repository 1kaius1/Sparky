# Schema

Full data model reference for Sparky. Referenced from `ARCHITECTURE.md` and
`PLANNING.md`. Update this file whenever the schema changes - it should always
reflect what the migrations in `migrations/` actually produce.

Database: PostgreSQL. `JSONB` columns are native, no extension required.

---

## Users

Keyed by an internal UUID rather than an AD-specific identifier, so the LDAP-to-Entra
ID migration and any future username change never breaks a foreign key elsewhere in
the schema.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | Internal identity, stable across AD changes |
| `ad_sid` | text, nullable, unique | AD SID - external identity reference for LDAP lookup. Nullable since a local-only account (below) has no AD identity at all; the `UNIQUE` constraint already permits multiple `NULL`s in Postgres, so this needs no partial-index workaround |
| `entra_object_id` | text, nullable | Reserved for the future Entra ID / OIDC migration |
| `display_name` | text | Cached from AD at login for an AD-backed account; directly editable by the user themselves for a local-only account (below) - see Local-only accounts |
| `tier` | enum | `read_only` / `developer` / `power_dev` / `admin` |
| `created_at` | timestamptz | First login |
| `last_login_at` | timestamptz | |
| `elevated_by` | uuid, nullable, FK -> Users.id | Who last changed this user's tier |
| `elevated_at` | timestamptz, nullable | |
| `ldap_dn` | text, nullable | The user's LDAP distinguishedName, cached and refreshed at every login (same "cached from AD" reasoning as `display_name`) - lets a mid-session AD group-membership recheck (PLANNING.md Decisions Log) re-verify against LDAP without needing the user's password again. Nullable: a user who hasn't logged in since this column was added has no cached value yet - a recheck treats that the same as no longer being a member, which self-heals on the user's next real login. Always `NULL` for a local-only account - see Local-only accounts, which is never subject to this recheck at all |
| `local_username` | text, nullable, unique | The login identifier for a local-only account - `NULL` for an AD-backed row. Kept distinct from `display_name` (which a local user can freely rename) for the same reason `ad_sid` and `display_name` are already two separate concerns for an AD-backed row - what you log in with, versus what you're called |
| `local_password_hash` | text, nullable | Argon2id-encoded, same format and helper (`auth.HashPassword`) as the Break-glass credential below - `NULL` for an AD-backed row |
| `theme_preset` | enum, nullable | `slate-light` / `linen-light` / `arctic-light` / `sand-light` / `carbon-dark` / `matrix-dark` / `tron-dark` / `amethyst-dark` - see Theme settings below. `NULL` means this user has never picked one - they inherit the *entire* system-wide default triple (preset, custom colors, and status palette together, not just the bare preset), since an Admin's uploaded custom default (Theme settings) is itself a full triple. Set only via self-service (`/account`, `internal/rbac.Service.UpdateOwnTheme`) - any tier, AD-backed or local-only alike, since this is a preference, not an identity/credential action the way `local_username`/`local_password_hash` are |
| `theme_custom_colors` | jsonb, `NOT NULL DEFAULT '{}'` | Sparse map of CSS custom-property name -> `"#RRGGBB"` string, layered on top of `theme_preset` (or the inherited system default) - deliberately opaque to the database, validated against a fixed 15-key whitelist at the service layer (`internal/rbac/theme.go`, the single source of truth for that whitelist), same "validated in Go, not SQL" precedent as Model profiles' `engine_params`. Never includes a `--color-status-*` key - status colors are locked, never part of arbitrary customization, see `theme_status_palette` below. Empty object means no customization is active |
| `theme_status_palette` | enum, nullable | `light` / `dark`. `NULL` means auto-derive from the resolved preset's own family (each of the 8 presets belongs to exactly one); non-null is an explicit override, letting a customizing user pair either status-color palette with either preset independent of its family - only ever meaningful once `theme_custom_colors` is non-empty |

| `email` | text, nullable | Where this person's alert email goes - `NULL` means none, and a person with no address gets no alert email whatever they choose below. Not unique: several accounts may share a team mailbox. Migration `000047_add_user_email` |
| `email_source` | enum, nullable | `directory` / `self` / `admin`, `NULL` exactly when `email` is. `directory`: read from AD's `mail` attribute at every sign-in, only for an AD-backed row, never edited in Sparky (a person's address changes in the directory; a value that is not a plain address is stored as none). `self`: a local-only account's own address, in use only after its owner opened the confirmation link sent to it. `admin`: set by an Admin on a local-only account, with or without the confirmation step (the Admin chooses). Two `CHECK`s keep the pair consistent and tie `directory` to `ad_sid` and the other two to a local-only row |
| `email_delivery` | enum, `NOT NULL DEFAULT 'immediate'` | `off` / `immediate` / `hourly` / `daily`: no alert email at all, one email per alert as it is raised, or one email listing what arrived in an hourly or daily digest. Set by the person at `/account` (`internal/email.Service.SetMyPreferences`), any tier. Moving to `off` or `immediate` drops that person's waiting digest items. Migration `000048_email_preferences_and_digests` |
| `email_min_severity` | `alert_severity`, `NOT NULL DEFAULT 'warning'` | The lowest severity this person wants by email. The defaults mean warning and critical alerts by email at once, with info alerts in the inbox only. The Alerts inbox is unaffected by either column |

`tier` is a plain enum column, not a normalized roles table - four fixed values with
no per-tier metadata does not justify the extra join.

A `CHECK` constraint enforces exactly one identity mechanism per row: either
`ad_sid` is set and both `local_username`/`local_password_hash` are `NULL` (an
AD-backed row), or `ad_sid` is `NULL` and both of the other two are set (a
local-only row) - see migration `000024_add_local_accounts`.

Elevation rules (enforced in the RBAC component, not the database): SuperAdmin can
set any user to any tier. Admins can promote Read-only -> Developer and Developer ->
PowerDev, and may demote within that same range. Only the SuperAdmin can promote to
Admin. The SuperAdmin is not a row in this table - see Break-glass credential below.
These rules apply identically to a local-only account - elevation has no concept of
where an account's identity came from, only its current tier.

### Local-only accounts

For a deployment with no AD/LDAP infrastructure at all (`internal/config`'s
`LDAP_*` variables are optional as a group - either all four are set, enabling AD
login, or none are, leaving local-only accounts as the only path). Created by an
Admin/SuperAdmin via the Users & permissions page (`internal/rbac.Service.
CreateLocalAccount`), with one exception: `sparky-server setup` also creates a
default `admin` local account (tier Admin) itself, idempotently, with a
system-generated password revealed once in the setup wizard's own output -
specifically so the Break-glass credential can stay what its name always implied,
a rarely-touched recovery mechanism, rather than the account actually used day to
day. A local user can update their own `display_name` and change their own
password (current + new + confirmation) at `/account`; an Admin can reset a local
account's password directly when a user forgets it. Real self-service "forgot
password" (a token/email-based reset with no Admin involved) is a real future
idea, not built yet - see `PLANNING.md`.

---

## Nodes

One row per compute host - a Spark or a generic Docker/Podman GPU machine.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `name` | text | Human label, e.g. `spark-1` |
| `hostname` / `ip_address` | text | Where the agent's WebSocket connection originates from |
| `runtime_backend` | enum | `docker` / `podman` / `bare-metal` - selects how the agent runs the inference engine: inside a container with GPU passthrough via CDI, or (`bare-metal`) as a direct child process when passthrough isn't viable (e.g. a single-GPU workstation already using that GPU for its own host session). Not tied to any particular hardware class - a DGX Spark's GB10 GPU supports passthrough to a container without affecting a display connected to it (NVIDIA's supported use case for that hardware), so a Spark can use any of the three depending on its own setup |
| `gpu_memory_gb` | numeric | VRAM. Equal to `cpu_memory_gb` for a Spark's unified memory - a Spark is the degenerate case of this same model, not a special case |
| `cpu_memory_gb` | numeric | System RAM |
| `is_unified_memory` | boolean, `NOT NULL DEFAULT false` | True when `gpu_memory_gb`/`cpu_memory_gb` describe the same physical pool (a Spark or similar device), not two independent ones. A hardware fact, set at registration like the two memory totals themselves - no edit path, since changing it means re-registering the node. Not used to enforce `gpu_memory_gb == cpu_memory_gb`: real hardware can report a visible-to-GPU total a little below system RAM (firmware reservation), so that equality stays a documented expectation (see `gpu_memory_gb` above), not a validated invariant |
| `memory_reserved_gb` | numeric, `NOT NULL DEFAULT 0` | Only meaningful when `is_unified_memory` is true - how much of the shared pool a container launch must leave for other GPU-using applications on the node (managing those applications is a separate concern, outside this field's scope). Unlike the two memory totals and `is_unified_memory`, this is an operational tuning knob, not a hardware fact, so it is editable after registration (`internal/nodes.Service.SetMemoryReservedGB`, Admin only, same `rbac.CanManageNodes` floor as the rest of this table) rather than frozen at registration time. Rejected as positive on a node that is not `is_unified_memory`, and rejected at or above `gpu_memory_gb` (reserving the whole pool leaves nothing to launch into). Enforced at Model profile save time and again at launch time (`internal/lifecycle.Service.LoadInstance`) against the target node's container options' `memory_gb` - see Model profiles' `container_options` row; a `memory_gb` left unset is auto-filled to the remaining amount rather than left uncapped. Containers (Docker/Podman) backend only - a bare-metal node (including a Spark run bare-metal) gets no real enforcement, since nothing in this codebase can cap a plain process's memory |
| `fabric_group_id` | uuid, nullable, FK -> Fabric groups.id | Physical cluster linkage, if any. Null for any node incapable of clustering. Not present until the v0.3.0 migration that introduces Fabric groups - there is nothing for it to reference before then |
| `agent_status` | enum | `online` / `offline` / `unreachable`, derived from the persistent WebSocket connection state |
| `last_heartbeat_at` | timestamptz | |
| `registered_by` | uuid, nullable, FK -> Users.id | Null when the break-glass SuperAdmin registered the node - same reasoning as Users' `elevated_by`, since the SuperAdmin is not a `Users` row |
| `registered_at` | timestamptz | |
| `bearer_token_hash` | text | SHA-256 hash of the node's bearer token (`ARCHITECTURE.md` Protocol) - only the hash is stored, same principle as Break-glass credential's `password_hash`, but a fast hash rather than Argon2id since the token is already a server-generated 256-bit random value, not a human-chosen password. Generated by `RegisterNode` at registration time; the plaintext is returned once and never stored, for the Admin to put into that node's `SPARKY_BEARER_TOKEN` (`docs/AGENT.md` Configuration) |
| `ssh_public_key` | text, nullable | This node's own SSH client identity for peer-to-peer model transfer (`SCHEMA.md` Model transfers, `ARCHITECTURE.md` Security Considerations) - generated locally by `sparky-agent setup`, reported (public half only) at connect time. Null until an upgraded agent has connected at least once; the private key never leaves the node, the opposite asymmetry from `bearer_token_hash` (which the central app generates and hands *to* the node) |
| `ssh_host_public_key` | text, nullable | This node's own system sshd host key (OS-managed, not generated by Sparky) - reported so a peer pulling a model *from* this node can pin trust for that one connection instead of blind trust-on-first-use. Null on a node that will only ever be a transfer destination, never a source - it has no need for sshd at all |
| `default_transfer_interface` | text, nullable | Names one of this node's own Node network interfaces rows by interface name, not by FK - see that table's own notes for why. Null means "Fastest" (auto-pick the interface with the highest reported link speed), never a distinct "unconfigured" state requiring its own sentinel |
| `comment` | text, nullable | Free-text operator note - e.g. which team/model is currently using this node - ahead of (and independent from) the future profile-locking/scheduling system (`PLANNING.md` Future Ideas). Deliberately opaque to the database, validated only for a max length (500 chars) at the Go service layer (`internal/nodes.Service.SetComment`), same "validate in Go" split as Model profiles' `engine_params`. Empty/whitespace-only input is stored as `NULL`, same "empty means unset" convention `default_transfer_interface` already uses. Edit floor is Admin and PowerDev (`rbac.CanEditNodeComment`) - broader than this table's otherwise Admin-only edit floor (`rbac.CanManageNodes`), since this is informational annotation, not infrastructure configuration |
| `comment_updated_by` | uuid, nullable, FK -> Users.id | Who last set or cleared `comment` - null when the break-glass SuperAdmin made the change, same reasoning as `registered_by` |
| `comment_updated_at` | timestamptz, nullable | Stamped alongside `comment_updated_by` on every change to `comment`, including clearing it back to empty. Null until `comment` has been set for the first time |

---

## Fabric groups

A set of nodes currently physically cabled together over the high-speed
interconnect. The app does not verify layer-1 cabling itself - an Admin declares a
fabric group after confirming the physical link exists, and the app trusts that
declaration for validation purposes (see Model transfers / clustered launch logic in
`ARCHITECTURE.md`).

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `name` | text | e.g. `spark-cluster-1` |
| `created_by` | uuid, FK -> Users.id | |
| `created_at` | timestamptz | |

A node belongs to at most one fabric group at a time - modeled as the nullable FK on
Nodes above, not a many-to-many join table.

---

## Node network interfaces

Current-state answer to "what network interfaces does this node have right now,
and how fast is each" - same current-state-not-history shape as Node model
inventory / Node engine inventory below, not an append-only table like
Metrics/GPU metrics: an interface list is reported in full by the agent
(`agent/netinfo`) and replaced wholesale on each report, not sampled as a time
series - interfaces rarely change, unlike GPU/CPU utilization. Backs the
peer-to-peer model transfer network-path selection (Nodes' `default_transfer_interface`,
Model transfers' `source_interface`).

| Field | Type | Notes |
|---|---|---|
| `node_id` | uuid, FK -> Nodes.id | Part of the composite primary key alongside `interface_name` |
| `interface_name` | text | Part of the composite primary key, e.g. `eth0` |
| `ip_address` | text | Required - what a peer destination node actually dials to reach this interface for a pull. A name/speed-only row would be display-only and useless for actually routing a transfer |
| `link_speed_mbps` | integer, nullable | Nullable, never defaulted to 0 - a virtual interface or a driver that doesn't expose a readable link speed is a real "unknown," not "zero," so "Fastest" auto-selection never treats an unmeasured interface as slower than everything else by default; it is simply not a Fastest candidate |
| `reported_at` | timestamptz | |

---

## Model profiles

A saved, named configuration for running a model.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `name` | text, unique | The model id the engine serves and clients send as `model`. Validated in Go, not SQL (`internal/engines.ValidModelID`, same precedent as `engine_params`): letters, digits and `. _ - :` with `/` between parts, each part starting with a letter or digit, at most 64 characters, no spaces or commas. A row saved before this rule may break it; it stays readable and editable, and a launch is refused until it is renamed |
| `model_ref` | text | Hugging Face repo path, ideally with a pinned revision |
| `engine_type` | enum | `vllm` / `aphrodite` / `llamacpp` - selects the engine adapter |
| `engine_params` | jsonb | Engine-specific launch parameters. Deliberately opaque to the database - validated by the engine adapter, not a fixed column per possible flag. Every engine also accepts `extra_args`, a list of raw command-line arguments appended after the ones Sparky builds, exactly as written (no shell, so each entry is one argument) - the escape hatch for any flag without a typed key. The flags Sparky sets itself (the model, `--port`, `--host`, the served model name) are refused there. vLLM's former `shm_size_gb` key is no longer accepted; it is a container option now (migration `000049` moved existing values) |
| `env` | jsonb, `NOT NULL DEFAULT '{}'` | The engine process's environment variables, a JSON object of `NAME` -> text value, set on either runtime backend (migration `000049`). Validated in Go (`internal/launchopts`): names are letters, digits and underscores not starting with a digit, at most 128 variables, values at most 8192 characters with no NUL; a `CHECK` only keeps the column an object. On a Docker or Podman node the profile's variables come after the ones the agent sets for GPU access, so a repeated name overrides them. **Values are stored and shown in plain text** - a deliberate interim decision (`PLANNING.md` Decisions Log, 2026-10-30) to be replaced by redaction once testing is done; the audit log records variable names only, never values |
| `container_options` | jsonb, `NOT NULL DEFAULT '{}'` | Container-runtime settings, the equivalents of `docker run` / `podman run` flags (migration `000049`). The JSON form of `agentproto.ContainerOptions`, so the stored shape and the wire payload are one definition; validated in Go (`internal/launchopts`). Containers (Docker/Podman) backend only: refused when the target node is bare-metal. Container level, settable by PowerDev and above: `shm_size_gb`, `ipc_mode` (`private`/`shareable`/`host`), `network_mode` (`bridge`/`host`; `host` publishes no port), `entrypoint` (a list; a single empty entry clears the image's), `memory_gb`, `cpus`, `init`, `add_hosts`, `tmpfs`. Host level, **Admin and SuperAdmin only** (`rbac.CanSetHostContainerOptions`): `pid_mode`, `privileged`, `mounts`, `devices`, `cap_add`, `cap_drop`, `security_opt`, `ulimits`. A PowerDev editing a profile an Admin gave host-level options keeps them unchanged and cannot alter them. Unknown keys are rejected. On a target node with Nodes' `is_unified_memory` and a non-zero `memory_reserved_gb`: `memory_gb` is refused above `gpu_memory_gb - memory_reserved_gb` (at save time here, and again at launch time since the node's reservation can change afterward), and a `memory_gb` left unset is auto-filled to that remaining amount rather than left uncapped - see Nodes' `memory_reserved_gb` row |
| `requires_full_gpu_residency` | boolean | Capability of the selected engine type - `true` for vLLM/Aphrodite, `false` for llama.cpp-style partial-offload engines. Gates whether the memory-capacity check below applies |
| `required_memory_gb` | numeric, nullable | Optional. When set and `requires_full_gpu_residency` is true, checked against aggregate `gpu_memory_gb` of the target node(s) before launch. When null, the app attempts the launch and reports failure if it doesn't fit - no estimate is computed on the app's behalf |
| `engine_version` | text, nullable | Optional. Pins this profile's launch to a specific installed engine binary version (see Node engine inventory) instead of whatever the target node's `latest` symlink currently points to - lets two otherwise-identical profiles each pin a different version for side-by-side output/timing/tuning comparison. Not validated against Node engine inventory at save time - a pin that doesn't correspond to an actually-installed version fails clearly at launch time instead, same philosophy as `required_memory_gb` above |
| `quantization` | text, `NOT NULL` | The quantization of the Node model inventory entry this profile was created from - `''` means "whole repo" (`vllm`/`aphrodite`, or a single-file GGUF repo), the same sentinel Node model inventory's own `quantization` column uses, never a distinct "not specified" meaning. Set by the create/edit form's Inventory-driven picker (`target_node_id` selects a node, which offers only that node's actually-present inventory entries to choose from - see `target_node_id` below), not free-typed. Historical rows predating the picker backfill to the literal sentinel `'UNKNOWN'` (migration `000034_model_profiles_quantization_not_null`) - an honest placeholder, not a guess, same sentinel Node model inventory already uses for the same reason |
| `format` | enum, `NOT NULL DEFAULT 'safetensors'` | `safetensors` / `gguf` - independent of both `quantization` and `engine_type`: Aphrodite, for instance, can load either format, so format is never reliably derivable from `engine_type` alone. Set by the Inventory-driven picker (see `quantization` and `target_node_id` above) from the chosen inventory entry's own `format` since the create/edit form exists; the `DEFAULT` only still matters for rows that predate the picker |
| `image` | text, nullable | Optional. Overrides the engine type's own default container image (each `internal/engines` adapter's hardcoded constant, e.g. `vllm/vllm-openai:latest`) - lets a profile pin a vendor-specific build (e.g. NVIDIA's own `nvcr.io/nvidia/vllm` image) instead. Containers (Docker/Podman) runtime backend only - a bare-metal launch never uses a container image at all, so this column is silently inert there. `null`/empty means "use the engine type's default", today's unchanged behavior. Not validated at save time - a bad image reference fails clearly at container pull/create time instead, same philosophy as `engine_version`/`quantization` above |
| `topology` | enum | `single_node` / `clustered` |
| `target_node_id` | uuid, nullable, FK -> Nodes.id | Single-node profiles only. Also part of a second, composite FK alongside `model_ref`/`quantization`/`format` into Node model inventory's own `(node_id, model_ref, quantization, format)` primary key (migration `000035_add_model_profiles_inventory_fk`) - a profile must name a model that node actually has. No `ON DELETE` clause (defaults `RESTRICT`): deleting an inventory entry a profile still references fails cleanly instead of silently orphaning the profile - see `internal/inventory.Service.Delete`. Enforces existence only, not `status = 'present'` - that check is Go-level (`internal/profiles.Service.resolve`), same validate-in-Go-enforce-in-SQL split `engine_params` already uses. Only meaningful for single-node profiles today - revisit when clustering relaxes the single-node CHECK constraint |
| `fabric_group_id` | uuid, nullable, FK -> Fabric groups.id | Clustered profiles only |
| `port` | integer | |
| `created_by` / `created_at` | uuid, timestamptz | PowerDev+ |
| `updated_by` / `updated_at` | uuid, timestamptz | |

---

## Profile cluster nodes

Only populated for clustered profiles. Defines the intended full topology - which
nodes participate and in what role. Explicit, not automatically assigned: head-node
selection by convention was considered and rejected, since fabric group membership
can change after a profile is created, and an implicit rule would silently change
which physical node acts as head. See `PLANNING.md` Decisions Log.

| Field | Type | Notes |
|---|---|---|
| `profile_id` | uuid, FK -> Model profiles.id | |
| `node_id` | uuid, FK -> Nodes.id | Must belong to the profile's `fabric_group_id` |
| `role` | enum | `head` / `worker` |
| `rank` | integer | NCCL/MPI rank; head is always 0 |

---

## Running instances

Live lifecycle state of what is actually loaded right now. Separate from Model
profiles for the same reason Running instances is separate from a plain "is it on"
flag: a profile is intent, this is observed reality, and the two can diverge (a
reduced-capacity launch uses fewer nodes than the profile defines).

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `profile_id` | uuid, FK -> Model profiles.id | |
| `status` | enum | `starting` / `running` / `stopping` / `stopped` / `failed` |
| `primary_node_id` | uuid, FK -> Nodes.id | Entry point - head node for clustered, the single node otherwise |
| `actual_port` | integer | Observed, may differ from the profile's declared port |
| `started_by` | uuid, FK -> Users.id | |
| `started_at` / `stopped_at` | timestamptz | |
| `health_status` | enum | `healthy` / `unhealthy` / `dead` / `unknown`. Starts `unknown` at creation; set to `healthy`/`unhealthy` by the agent's periodic per-instance liveness check (`docs/AGENT.md` Engine readiness and health checks) once the instance has passed its own load-time readiness check - never set back to `unknown`. `dead` (migration `000038_add_instance_health_dead`) means the instance's container or process is not running although the central app expects it to be (exited, OOM-killed, or removed behind Sparky's back), reported by the same periodic check and by the reconnect sweep (`check_instance`). It is distinct from `unhealthy` (the container or process is there but its engine does not answer). The row's `status` deliberately stays `running` so the operator sees the instance as dead and Unload clears it; the UI shows `dead` with the same red as `failed`/`unhealthy` |
| `last_health_check_at` | timestamptz | Stamped by the same periodic check that sets `health_status` |
| `health_detail` | jsonb, nullable | Best-effort, engine-specific load/utilization signal attached to a `healthy` check (e.g. vLLM/Aphrodite's own `/metrics` running/waiting request counts) - deliberately opaque, same reasoning as Model profiles' `engine_params`, since different engine types expose genuinely different metric names, or none at all. Always `NULL` on an `unhealthy` check - an unreachable engine has no metrics endpoint to read either |
| `error_message` | text, nullable | Populated on failure - covers both a launch that never fit (`required_memory_gb` left unset) and, since the agent's load-time readiness check closed a real silent-failure gap, a launch whose process/container started but whose engine never came up (a bad model path, a corrupted quantization, a first-request crash) - see `docs/AGENT.md` Engine readiness and health checks |

---

## Container log archives

A container's output and exit reason, saved by the agent before it removes the
container (`docs/AGENT.md` Container log archive), so why an engine failed or
died is still readable after the container is gone. One row per archived
container. The log is gzip text in a `bytea` column, sent by the agent in
chunks and stored whole once the central app has verified it
(`internal/containerlogs`). Archives are deleted after the retention period in Container log settings below.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `upload_id` | text, unique | The agent's own random id for one upload. Unique so an agent that retries an upload whose confirmation it never saw cannot store the log twice |
| `node_id` | uuid, FK -> Nodes.id | The node the log came from, taken from the authenticated connection, never from the agent's description |
| `instance_id` | uuid, nullable | The Running instances row the container belonged to. A plain uuid with no foreign key: instance rows can be cleaned up and the archive must outlive them. `NULL` when the instance is unknown or belongs to a different node than the one that sent the log |
| `profile_id` | uuid, nullable | The profile at the time, resolved by the central app from the instance row. No foreign key, for the same reason |
| `profile_name` | text | A copy of the profile's name then, since a profile can be renamed or deleted. Empty when unknown |
| `container_name` / `container_id` | text | As the runtime reported them. Informational |
| `reason` | text | Why the container was archived: `unload` (an Unload), `failed_launch` (the engine never started or never became ready) or `replaced` (an older container of the same profile cleared before a new launch) or `stale_cleanup` (a stopped container removed by stale container monitoring or the Container cleanup page). `unknown` for a value the central app does not recognise |
| `container_state` | text | The container's own state word (`exited`, `running`, ...), empty when unknown |
| `exit_code` | integer, nullable | `NULL` while the instance was still running or when the backend cannot tell. A bare-metal process killed by a signal is `-1` |
| `oom_killed` | boolean | The runtime reported the container was killed for running out of memory. Always false for bare-metal |
| `started_at` / `finished_at` | timestamptz, nullable | `NULL` when unknown |
| `lines_requested` | integer, nullable | How many trailing lines the agent asked for (2000 today). `NULL` means all |
| `lines_kept` | integer | Lines in the stored log |
| `truncated` | boolean | Older output was lost to a size cap or a full in-memory buffer (bare-metal), not merely because fewer lines were requested |
| `size_bytes` | bigint | The log's size before gzip, measured by the central app by decompressing it, not the agent's claim |
| `log_gz` | bytea | The gzip-compressed log. Capped at 16 MiB compressed and 64 MiB expanded |
| `created_at` | timestamptz | Indexed, newest first. What retention will expire on |

Nothing references this table, so it can be moved or expired independently of
the rest of the schema (the future cold storage feature - `PLANNING.md`
Decisions Log, 2026-10-09). Viewing is Developer and above
(`rbac.CanViewInstanceLogs`); reads are not recorded in the audit log.

---

## Container log settings

Singleton settings row, editable on the Settings page (Admin only), same
seeded-at-migration-time reasoning as Audit settings above. It holds how long
Container log archives above are kept.

| Field | Type | Notes |
|---|---|---|
| `retention_months` | integer | 1 to 24 (enforced by a CHECK constraint), mirroring the audit log's range. Defaults to 12 on the seeded row. A job in `internal/containerlogs` runs a minute after the server starts and then daily, deleting archives whose `created_at` is older than this many months; a run that deletes anything is recorded in the audit log as `expired_container_logs` by the system (see Audit log). Unlike Audit settings' own `retention_months`, which is only displayed, this one is editable and enforced |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row, and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

---

## Schedule settings

Singleton settings row (migration `000044_create_schedule_settings`), editable on the
Settings page (Admin only), seeded at migration time like the other settings rows. It
holds the one time zone every schedule is read in. A schedule itself (weekdays and times
of day, or every N days) is stored on whatever owns it - stale container monitoring's own
settings row, later scheduled model loads - and is an opaque `jsonb` value validated in Go
(`internal/schedule`), the same split as Model profiles' `engine_params`.

| Field | Type | Notes |
|---|---|---|
| `timezone` | text | An IANA zone name such as `America/New_York`; defaults to `UTC` on the seeded row. A schedule written as "02:00 on Mondays" means 02:00 in this zone, and emails show times in it. Validated against the zone database by `schedule.ParseTimezone`, not in SQL (the database only refuses a blank value): the empty string and `Local` are refused even though Go would accept them, so a schedule never depends on the host's own zone. The server embeds the zone database, so a host with no `/usr/share/zoneinfo` still works. A change applies to the next run; nothing already run is repeated. Audited as `updated_schedule_timezone` |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row, and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

---

## Stale container settings

Singleton settings row (migration `000045_create_stale_container_settings`), editable on the
Settings page (Admin only), seeded at migration time with the monitoring off. It configures
stale container monitoring (`internal/stalecontainers`, `PLANNING.md`'s 2026-10-26 Decisions
Log): finding the containers a node still holds for instances that have ended, and reporting
or removing them. A container is **stale** when its instance is over (stopped or failed, or
no record exists at all), it is stopped (exited, dead or created; an unlabelled one only once
exited), and it has been stopped for at least `min_age_hours`. A container that is running,
paused or restarting, or whose instance is starting, running or stopping (including a dead
instance, which Unload clears), is never touched. Nothing here changes a table other than this
one; what a scan finds is held only for the length of the request.

| Field | Type | Notes |
|---|---|---|
| `mode` | enum | `none` (the default, does nothing) / `report` (scan on the schedule and raise alerts) / `prune` (scan on the schedule and remove stale containers after archiving each one's log). Switching Prune on from another mode needs an explicit confirmation in the UI each time, recorded in the audit entry |
| `schedule` | jsonb, nullable | An `internal/schedule` Spec: `{"kind":"weekly","weekdays":[1,3],"times":["02:00"]}` (weekdays numbered from Sunday = 0, times 24-hour in the global time zone, see Schedule settings) or `{"kind":"every_days","every_days":N}`. Opaque to the database and validated in Go, like Model profiles' `engine_params`. A CHECK requires it whenever `mode` is not `none`; switching to `none` keeps whatever was saved |
| `schedule_set_at` | timestamptz | When the schedule was last saved or the monitoring last switched on from `none`. A weekly schedule never runs an occurrence earlier than this; an every-N-days schedule's first run is this moment. Saving anything else (for example the minimum age) leaves it alone, so editing a setting never triggers a scan |
| `last_run_at` | timestamptz, nullable | Stamped when a scheduled run begins, before it does anything, so a crash mid-run cannot make it run twice. Cleared when the schedule restarts |
| `last_run_summary` | jsonb, nullable | What that run found and did (mode, nodes scanned and skipped, stale, recent and unrecorded-running counts, and for Prune removed / gone / kept / failed), shown on the Settings page. Display only |
| `min_age_hours` | integer | 0 to 720 (CHECK), default 24. How long a container must have been stopped to count as stale: a grace period that keeps a crash's evidence in place for whoever is looking into it. Applies to Report, Prune and the Container cleanup page alike |
| `archive_lines` | integer | 0 to 100000 (CHECK), default 2000, 0 meaning all that is held. How many trailing lines of a container's log a *scheduled Prune* archives before removing it; the Container cleanup page asks per container |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row, and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

Audited: `updated_stale_container_settings` (object type `stale_container_settings`, detail the
new mode, schedule, minimum age and log lines, the previous mode and whether Prune was
confirmed) and `removed_stale_container` (object type `container`, object id the instance id,
detail the node, container, profile, state, exit code, log lines archived and the trigger -
`manual` or `scheduled_prune`; the actor is the Admin who clicked, or the system for a
scheduled run). Only a removal that actually happened is audited. A scan, a preview and the
alerts raised are not (the alert row is the record).

Alerts it raises (all to the Admin tier; see Alerts): `stale_containers` (warning, one per
node, key `stale_containers:<node id>`, updated in place and closed when the node has none),
`orphan_containers` (warning, one per node, running containers Sparky started but has no
record of; these are never removed), `stale_container_kept` (warning, one per container,
key `stale_container_kept:<node id>:<instance id>`, raised when a container's log could not
be archived so it was kept, closed when the container is gone) and `stale_containers_removed`
(info, one per Prune run that removed something). A node that did not answer a scan keeps
whatever alerts it had: its containers are unknown, not gone.

---

## Alerts

The in-app alert inbox (migration `000041_create_alerts`; design in `PLANNING.md`'s
2026-10-26 Decisions Log entries). An alert is a durable, addressable notice that
something needs a person's attention. Producers inside the server raise one with
`internal/alerts.Service.Raise` and close it with `ResolveCondition` when the
condition clears; people read, dismiss and resolve alerts on the Alerts page. Three
tables below, plus Alert settings.

### Alerts

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `kind` | text | A lowercase slug naming what sort of alert this is (`instance_dead` today). Not an enum, so a new producer needs no migration |
| `severity` | enum | `info` / `warning` / `critical`, declared in ascending order so comparisons follow it |
| `title` / `body` | text | Up to 200 and 2000 characters, enforced by the service. Plain text, HTML-escaped when shown |
| `object_type` / `object_id` | text, nullable | The thing the alert is about (e.g. `running_instance` and its id), so the inbox can link to it. Not a foreign key: the object may be deleted before the alert expires |
| `dedupe_key` | text, nullable | Makes a recurring condition one alert. A partial unique index allows at most one *unresolved* alert per key, so a repeat updates that row (one more `occurrences`, the latest title and body, any new audiences added) instead of adding another; a repeat after the alert was resolved is a new row. A repeat at a higher severity also makes the alert unread again for everyone. `NULL` is never deduplicated |
| `first_raised_at` / `last_raised_at` | timestamptz | `last_raised_at` is what retention expires on |
| `occurrences` | integer | Starts at 1; positive |
| `resolved_at` | timestamptz, nullable | Set when the alert is closed for everyone |
| `resolution` | enum, nullable | `cleared` (the condition that raised it went away) or `user` (a person closed it). Set exactly when `resolved_at` is (a CHECK constraint) |
| `resolved_by` | uuid, nullable, FK -> Users.id | The person who resolved it. Null for `cleared`, and when the break-glass SuperAdmin resolved it - same reasoning as Nodes' `registered_by` |

### Alert audiences

Who an alert is addressed to. An alert has one or more rows; a viewer sees it when any
row matches them. Rows are removed with their alert.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `alert_id` | uuid, FK -> Alerts.id, `ON DELETE CASCADE` | |
| `audience_type` | enum | `user` / `tier` / `group` (the `group` value was added by migration `000042`; see Application groups below) |
| `user_id` | uuid, nullable, FK -> Users.id | Set for `user` rows only |
| `min_tier` | `user_tier`, nullable | Set for `tier` rows only; means this tier and above, matching "Developer and above" everywhere else (`user_tier` is declared in ascending order, so `<=` works in SQL) |
| `app_group_id` | uuid, nullable, FK -> App groups.id, `ON DELETE CASCADE` | Set for `group` rows only: the alert is visible to every member of that application group. Deleting the group removes this audience row; an alert left with no audience is seen by nobody and ages out with retention. A CHECK constraint refuses a row whose shape does not match its type, and a partial unique index allows one `group` row per alert and group |

The break-glass SuperAdmin is not a Users row: it matches tier audiences as Admin and
no user audience.

### Alert user state

Per-user read and dismissed state, created lazily on the first read or dismiss; a
missing row means unread and not dismissed. Dismissing hides an alert for that user
only, in every view; resolving (on Alerts) closes it for everyone.

| Field | Type | Notes |
|---|---|---|
| `alert_id` | uuid, FK -> Alerts.id, `ON DELETE CASCADE` | Part of the composite primary key |
| `user_id` | uuid, FK -> Users.id, `ON DELETE CASCADE` | Part of the composite primary key |
| `read_at` | timestamptz, nullable | Null means unread |
| `dismissed_at` | timestamptz, nullable | |

The break-glass SuperAdmin has no row here: it has no read state, so its unread count
is always 0 and its read, unread and dismiss actions are quiet no-ops.

The sidebar badge counts alerts that are open (unresolved) and unread for the viewer.
The inbox's Unread tab is the same set; All is every alert not dismissed, open or
resolved; Resolved is the resolved ones.

### Alert settings

Singleton settings row, editable on the Settings page (Admin only), same
seeded-at-migration-time reasoning as Container log settings above.

| Field | Type | Notes |
|---|---|---|
| `retention_months` | integer | 1 to 24 (enforced by a CHECK constraint), mirroring the audit log's range. Defaults to 12 on the seeded row. A job in `internal/alerts` runs a minute after the server starts and then daily, deleting alerts whose `last_raised_at` is older than this many months (audiences and per-user state go with them); a run that deletes anything is recorded in the audit log as `expired_alerts` by the system (see Audit log) |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row, and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

Audited user actions on alerts (object type `alert`, object id the alert's id unless
noted): `read_alert` (only the unread-to-read transition), `marked_alert_unread`,
`dismissed_alert`, `resolved_alert`, `marked_all_alerts_read` (one entry carrying a
`count`, object id the all-zero uuid), `updated_alert_retention` (object type
`alert_settings`). Listing alerts and the unread badge are reads and not audited. A
system-raised alert and its automatic resolve are not audited either: the alert row is
the record, and the event that caused it is usually audited already - an explicit,
maintainer-approved exception to "every state change is audited" (`PLANNING.md`,
2026-10-26).

---

## Application groups

Named groups of people, used first as an alert audience and later for team-shared
scheduled loads (migration `000043_create_app_groups`; design in `PLANNING.md`'s
2026-10-26 Decisions Log entries). A person is a member of a group when they belong to
any AD group the application group is mapped to, or, for a local-only account, when an
Admin added them by hand. The logic lives in `internal/groups`; directory queries in
`internal/auth` (`GroupDirectory`). Four tables.

### App groups

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `name` | text | 1 to 64 characters (CHECK). Unique ignoring case (a unique index on `lower(name)`), so "Data Analytics" and "data analytics" cannot both exist |
| `created_by` / `created_at` | uuid, nullable FK -> Users.id / timestamptz | Null `created_by` when the break-glass SuperAdmin acted - same reasoning as Nodes' `registered_by` |
| `updated_by` / `updated_at` | uuid, nullable FK -> Users.id / timestamptz | Last rename |

### App group AD groups

Which AD groups an application group is mapped to. Many-to-many: one application group
may map several AD groups, and one AD group may be mapped by several application
groups.

| Field | Type | Notes |
|---|---|---|
| `app_group_id` | uuid, FK -> App groups.id, `ON DELETE CASCADE` | |
| `ad_group_dn` | text | The distinguishedName the directory itself returned when the mapping was made, never a value the browser posted. Compared case-insensitively everywhere (unique index and joins use `lower()`), as AD does |
| `ad_group_name` | text | The group's common name, kept for display |
| `added_by` / `added_at` | uuid, nullable FK -> Users.id / timestamptz | |

Unique on `(app_group_id, lower(ad_group_dn))`.

### App group local members

Manual membership, for local-only accounts, which have no AD groups. Only an Admin or
the SuperAdmin may add or remove a row. An AD-backed account is refused here
(`internal/groups` checks it, since the rule needs the Users table): its membership
comes from AD alone, so a hand-added row could never be undone by the directory.

| Field | Type | Notes |
|---|---|---|
| `app_group_id` | uuid, FK -> App groups.id, `ON DELETE CASCADE` | Part of the composite primary key |
| `user_id` | uuid, FK -> Users.id, `ON DELETE CASCADE` | Part of the composite primary key |
| `added_by` / `added_at` | uuid, nullable FK -> Users.id / timestamptz | |

### User AD group membership

A cache of which *mapped* AD groups each AD user is in, so a membership question never
costs a directory query. It holds only groups some application group is mapped to, never
everything a person belongs to, so it stays small and stores no more directory data than
the feature needs. Membership is the nested-group-aware check (matching rule
`1.2.840.113556.1.4.1941`) the login gate already uses.

| Field | Type | Notes |
|---|---|---|
| `user_id` | uuid, FK -> Users.id, `ON DELETE CASCADE` | |
| `ad_group_dn` | text | Unique per user ignoring case |
| `checked_at` | timestamptz | When the directory last confirmed it |

Refreshed for one user at sign-in and at the hourly session recheck (`AUTH_RECHECK_INTERVAL_SECONDS`),
and for everyone already known when an AD group is first mapped (a one-time backfill, so
the group is not empty until each person next signs in). Unmapping drops the rows no
mapping needs any more. Accepted limits: a person who left an AD group keeps the cached
membership until their next recheck; a person who has never signed in has no user row and
cannot be a member; and a directory that cannot be reached leaves the cache as it was
and never blocks a sign-in.

Audited actions (object type `app_group`, object id the group's id): `created_app_group`,
`renamed_app_group`, `deleted_app_group`, `mapped_ad_group`, `unmapped_ad_group`,
`added_group_member`, `removed_group_member`. Searching the directory and viewing a group
are reads and are not audited. Creating, renaming, deleting, mapping and unmapping are
open to PowerDev and above (`rbac.CanManageGroups`); adding or removing a local account
by hand is Admin and above (`rbac.CanManageGroupLocalMembers`).

---

## Email settings

Singleton settings row (migration `000046_create_email`, extended by `000048`), editable on
the Settings page (Admin only, `rbac.CanManageEmail`), seeded at migration time with email off
like the other settings rows. Sparky sends mail only through an SMTP relay - a mail server that
accepts mail from this one, with a login or by trusting its address - and never directly to
recipients' mail servers (PLANNING.md Decisions Log, 2026-10-26). The relay's password is
deliberately not here: it comes from the `SMTP_PASSWORD` environment variable, like every
other secret, as do the optional extra CA file (`SMTP_CA_FILE`) and the address emails link to
(`SPARKY_PUBLIC_URL`).

| Field | Type | Notes |
|---|---|---|
| `enabled` | boolean | Default `false`. A `CHECK` refuses `true` without a host and a from address, so "enabled" never means "enabled but unusable". While off, nothing new is queued or sent, and mail already queued waits (and is given up on at a day old) |
| `host` / `port` | text / integer | The relay. Port 1 to 65535 (`CHECK`); default 587 |
| `tls_mode` | enum | `none` / `starttls` / `tls`. `none` is for a relay on this machine or an internal network; it is refused together with a user name unless the relay is on this machine, because the password would otherwise cross the network in clear text. `starttls` requires the relay to offer the upgrade and never falls back to clear text. There is no option to skip certificate verification |
| `username` | text | Empty means an anonymous relay (one that trusts this server's address); otherwise `SMTP_PASSWORD` must be set |
| `from_address` / `from_name` | text | The sender shown on every email |
| `daily_digest_time` | text | `HH:MM`, 24-hour, in the global time zone (Schedule settings); default `08:00`, format enforced by a `CHECK`. People who chose a daily digest get it then; hourly digests go out on the hour |
| `digest_schedule_set_at` | timestamptz | When the digest schedule was last changed (restarted only when `daily_digest_time` changes) - the scheduler's anchor, so it never catches up on an occurrence from before it |
| `last_hourly_digest_at` / `last_daily_digest_at` | timestamptz, nullable | When each digest last began, stamped before it runs so a crash mid-run cannot send it twice |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row, and when the break-glass SuperAdmin makes the change |
| `updated_at` | timestamptz | |

Audited as `updated_email_settings` (object type `email_settings`); the audit detail never
includes the password. An Admin can also send a test email to any address (`sent_test_email`);
it goes straight to the relay, even while email is off, so the settings can be checked before
turning it on, and shows the relay's own answer.

---

## Email queue

Mail waiting to go and a record of what went (migration `000046`). A row is written when
something wants to send - an alert, a digest, a confirmation link - and a worker in
`internal/email` delivers it, so a mail outage never blocks the application. It is a record, not
a mailbox: the subject and body are what was sent, which is a summary and a link, never log or
prompt content. A test email is sent directly and is not queued.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `kind` | enum | `alert` / `digest` / `confirmation` / `test` |
| `to_address` | text | |
| `user_id` | uuid, nullable, FK -> Users.id `ON DELETE SET NULL` | Informational: the record of what was sent outlives the account |
| `subject` / `body` | text | As sent |
| `status` | enum | `pending` / `sent` / `failed`. A `CHECK` ties `sent` to `sent_at` |
| `attempts` | integer | Counted when the worker claims the row, so a crash mid-send still counts |
| `next_attempt_at` | timestamptz | When the worker may try again, and also the lease on a row it has claimed (`FOR UPDATE SKIP LOCKED`), so a crash retries later instead of losing the mail and two workers never send one row twice |
| `last_error` | text, nullable | The relay's answer or the network error, shown on the Settings page |
| `created_at` / `sent_at` | timestamptz | |

A transient failure (network error, a 4xx answer) is retried after 1 minute, 5 minutes, 30
minutes, 2 hours and 6 hours; the sixth failed attempt, a permanent refusal (a 5xx answer to
the recipient or to the message itself), or mail a day old makes it `failed`. Rows older than
30 days are deleted hourly.

---

## Email confirmations

A change of a local-only account's address waiting for its owner to confirm it (migration
`000047_add_user_email`). One row per user: a new request replaces the old.

| Field | Type | Notes |
|---|---|---|
| `user_id` | uuid, PK, FK -> Users.id `ON DELETE CASCADE` | |
| `email` | text | The address being confirmed |
| `token_hash` | text, unique | SHA-256 (hex) of a 32-byte random token. Only the hash is stored, so a copy of the database cannot confirm anything; the token itself is only in the email sent to the new address |
| `source` | enum | `self` or `admin`: who asked |
| `requested_by` | uuid, nullable, FK -> Users.id `ON DELETE SET NULL` | The asking Admin; null for a self request or the break-glass SuperAdmin |
| `created_at` / `expires_at` | timestamptz | A link works for 24 hours; a second request within a minute of the last is refused |

The link opens a page that changes nothing (a mail scanner or preview must not confirm an
address); the signed-in owner presses a button, which POSTs. A link opened while signed in as
anyone else is the same "not valid" answer as an unknown one. Audited actions:
`requested_email_confirmation`, `confirmed_email_address`, `cleared_email_address` (object type
`user`), and `set_user_email` when an Admin sets or clears an address (the detail has
`require_confirmation`, or `cleared`). Expired rows are deleted hourly.

---

## Email digest items

Alerts waiting for a person's next hourly or daily digest (migration `000048`). One row per
(person, alert): a repeat at a higher severity updates the row instead of adding another.

| Field | Type | Notes |
|---|---|---|
| `user_id` | uuid, FK -> Users.id `ON DELETE CASCADE` | Part of the primary key |
| `alert_id` | uuid, FK -> Alerts.id `ON DELETE CASCADE` | Part of the primary key, so alert retention takes these with it |
| `severity` / `title` | `alert_severity` / text | What the alert was when queued |
| `queued_at` | timestamptz | Indexed; items older than 48 hours are dropped at the next digest run |

At digest time the alert itself is consulted: one since resolved, or one the person dismissed,
is left out, as is one below their current minimum severity. Items are cleared only after the
digest email is queued, so a failure to queue loses nothing. Who an alert is emailed to is
decided in SQL (`db.UserEmailRepository.RecipientsForAlert`) with the same rules as the Alerts
inbox (user, tier and above, application group), so nobody is emailed about an alert they could
not open. Changing delivery preferences is audited as `updated_email_preferences` (object type
`user`, the person themselves; the detail holds the old and new values).

---

## Running instance nodes

The *actual* node topology for a specific running instance - may be a subset of
Profile cluster nodes when a reduced-capacity launch was used.

| Field | Type | Notes |
|---|---|---|
| `running_instance_id` | uuid, FK -> Running instances.id | |
| `node_id` | uuid, FK -> Nodes.id | |
| `role` | enum | `head` / `worker` |
| `rank` | integer | |

A reduced-capacity launch requires the head node specifically to be eligible -
dropping a worker is coherent, dropping the head leaves no coordinator. "Relaunch at
full capacity" is a stop-and-restart, not a hot topology change - no multi-node
inference framework supports adding a node to an already-running distributed job.

---

## Metrics

Append-only node-level telemetry history - CPU and system memory only. GPU
readings live in the separate GPU metrics table below, since a node has
exactly one CPU/RAM pool regardless of GPU count, while GPU readings are
genuinely per-device (migration `000023_split_gpu_metrics`, replacing the
original single-aggregated-GPU-reading design - see `PLANNING.md`'s Decisions
Log for the full history). High write volume by design - kept in the same
Postgres instance as everything else rather than a dedicated time-series
database, since the scale here (a handful of nodes, a few-second poll
interval) doesn't justify that infrastructure.

| Field | Type | Notes |
|---|---|---|
| `recorded_at` | timestamptz | |
| `node_id` | uuid, FK -> Nodes.id | |
| `running_instance_id` | uuid, nullable, FK -> Running instances.id | Which model was loaded at the time, for correlation |
| `cpu_utilization_pct` | numeric | |
| `system_memory_used_mb` / `system_memory_total_mb` | numeric | |

Retention: 6 months at raw resolution, then downsampled to aggregates for a
configurable additional retention period (default not yet decided - see
`PLANNING.md` Open Questions).

---

## GPU metrics

Append-only per-GPU telemetry history - one row per (node, GPU index) per
poll, not summed/averaged into one aggregate reading per node as the
original design did. `running_instance_id` deliberately duplicates the
sibling Metrics row's value for the same (`node_id`, `recorded_at`) rather
than requiring a join back to it - both come from the same telemetry reading
(one tick, one correlation lookup), so this is the same value recorded
twice, not a second source of truth.

| Field | Type | Notes |
|---|---|---|
| `recorded_at` | timestamptz | |
| `node_id` | uuid, FK -> Nodes.id | |
| `gpu_index` | integer | The GPU's own index as reported by `nvidia-smi`, not assumed line order - see `docs/AGENT.md` Telemetry Collector |
| `running_instance_id` | uuid, nullable, FK -> Running instances.id | Which model was loaded at the time, for correlation - duplicated from the sibling Metrics row, see above |
| `gpu_utilization_pct` | numeric | |
| `gpu_memory_used_mb` / `gpu_memory_total_mb` | numeric | |

No FK/CHECK ties a GPU metrics row back to its sibling Metrics row - they are
two independent best-effort inserts from one telemetry reading, matching this
path's existing "one missed reading isn't worth failing the rest over"
philosophy. `nvidia-smi` is NVIDIA-proprietary tooling scoped to NVIDIA
hardware only, which is the correct scope here: Sparky's engine adapters
(vLLM, Aphrodite, llama.cpp) are CUDA-first, so a non-NVIDIA GPU on a node
never appears in this table, since nothing in this project could ever
schedule an inference engine onto it. Retention: same 6-month raw /
configurable downsampled window as Metrics above.

---

## Metrics export config

Singleton settings row, editable via the UI (Admin only). Backend-specific
connection details live in a flexible JSON blob for the same reason
`engine_params` does - NFS and S3 need genuinely different fields. Unlike
Break-glass credential below, this row is seeded at migration time
(`backend_type = 'none'`) rather than left absent until first configured -
the app always has an effective setting to read, never a "not configured
yet" state distinct from "configured to export nothing".

| Field | Type | Notes |
|---|---|---|
| `backend_type` | enum | `none` / `nfs` / `s3`. Defaults to `none` on the seeded row |
| `config` | jsonb | Non-secret connection details only - bucket, endpoint, region, export path. Credentials are never stored here; see Security Considerations in `ARCHITECTURE.md` |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row (never yet configured), and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

---

## Theme settings

Singleton settings row, editable via the Settings page (Admin only). Governs the
system-wide default theme used by any viewer with no personal preference of their
own set on their Users row (see Users' `theme_preset`/`theme_custom_colors`/
`theme_status_palette` above) - same seeded-at-migration-time reasoning as Metrics
export config above (`default_theme = 'carbon-dark'`), so there is always an
effective default to resolve, never a "not configured yet" state.

This row is deliberately the same three-column shape as a user's own theme
preference - `default_theme` plays the role `theme_preset` does for a user (except
never `NULL`; there is always a concrete base preset), and `default_custom_colors`/
`default_status_palette` mirror `theme_custom_colors`/`theme_status_palette`
exactly. That symmetry is what lets the system-wide default itself be a fully
custom theme, not just one of the 8 built-in presets - an Admin can either pick a
preset from a dropdown (`default_custom_colors` stays `{}`) or upload a small YAML
file describing a custom theme (`internal/httpapi`'s `handleUploadDefaultTheme`),
which populates all three columns exactly as if a user had customized their own
theme, just applied fleet-wide instead of to one account.

| Field | Type | Notes |
|---|---|---|
| `default_theme` | enum | The 8 built-in presets - see Users' `theme_preset` for the full value list. Defaults to `carbon-dark` (a neutral, unthemed dark palette - deliberately not one of the three iconic ones, `matrix-dark`/`tron-dark`/`amethyst-dark`, so the out-of-the-box look isn't a themed reference unless a viewer explicitly picks one) on the seeded row |
| `default_custom_colors` | jsonb, `NOT NULL DEFAULT '{}'` | Same shape, same 15-key whitelist, and same validation path (`internal/rbac/theme.go`) as Users' `theme_custom_colors` - layered on `default_theme`. Empty for the plain-dropdown case; populated when an Admin has uploaded a custom theme file instead |
| `default_status_palette` | enum, nullable | Same `light`/`dark` values and same auto-derive-from-family-unless-overridden semantics as Users' `theme_status_palette` |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row (never yet configured), and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

The uploaded YAML file's expected shape (validated strictly - unknown top-level
keys are rejected, `colors` keys must be one of the 15 whitelisted slugs, every
color value must be a strict `#RRGGBB` hex string, and the file is capped at 16 KB):

```yaml
base_preset: carbon-dark   # required - one of the 8 built-in presets above
status_palette: dark       # optional - "light" or "dark"; omitted = auto from base_preset
colors:                    # optional - only the keys you want to override
  primary: "#5b8def"
  sidebar_bg: "#0b0d12"
```

---

## Audit log

Append-only. Every state-changing action, by anyone, with no exceptions - including
the SuperAdmin, whose actions bypass authorization checks but are still recorded.
Read/view actions (dashboard polling, viewing a list) are explicitly not recorded -
see `ARCHITECTURE.md` Audit Log section for the full policy.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `actor_id` | uuid, nullable, FK -> Users.id | Null actor with an `is_superadmin` flag set represents the break-glass account. Null actor with the flag unset represents the system itself - a scheduled job with no person behind it (today the container log expiry, `expired_container_logs`, the alert expiry, `expired_alerts`, and the removals made by a scheduled Prune, `removed_stale_container` - a manual removal on the Container cleanup page names the Admin instead) |
| `is_superadmin_action` | boolean | |
| `action` | text | Past-tense verb, e.g. `loaded_model`, `elevated_user`, `deleted_model_copy` |
| `object_type` / `object_id` | text, uuid | What was affected |
| `detail` | jsonb, nullable | Action-specific context |
| `created_at` | timestamptz | |

Retention and forwarding are governed by Audit settings below, not hardcoded.

---

## Audit settings

Singleton settings row, editable via the UI (Admin only). Only governs the optional
active network-push path - the stdout JSON stream that Filebeat (or any shipper)
picks up automatically is always on and needs no row here. Same seeded-at-migration-
time reasoning as Metrics export config above - `retention_months` defaults to 12 on
the seeded row (PLANNING.md Decisions Log, 2026-08-12; no default had been decided
before that), a middle value between the Metrics table's own 6-month raw-resolution
retention window and this column's 24-month ceiling, which is enforced with a CHECK
constraint at the database level, not just application-level validation.

| Field | Type | Notes |
|---|---|---|
| `retention_months` | integer | Configurable, up to 24 (enforced by a CHECK constraint). Governs local Postgres retention only - has no effect on what a shipper has already exported. Defaults to 12 on the seeded row |
| `forwarding_enabled` | boolean | Enables the optional active push, on top of the always-on stdout stream. Defaults to `false` on the seeded row |
| `forwarding_protocol` | enum | `syslog` (default) / `gelf` |
| `forwarding_host` / `forwarding_port` | text / integer | |
| `forwarding_tls_enabled` | boolean | |
| `updated_by` | uuid, nullable, FK -> Users.id | Null on the seeded row (never yet configured), and when the break-glass SuperAdmin makes the change - same reasoning as Nodes' `registered_by` |
| `updated_at` | timestamptz | |

Works with Graylog's syslog input, or any other syslog/GELF-compatible aggregator -
see `ARCHITECTURE.md` Audit Log for the reasoning behind the protocol-neutral
approach.

---

## Permission overrides

Per-user capability grants that sit outside the tier ladder. Modeled as a table
rather than a boolean column so the next one-off exception is a new row, not a
schema change. Two capabilities today:

| Field | Type | Notes |
|---|---|---|
| `user_id` | uuid, FK -> Users.id | |
| `capability` | enum | `manage_model_store` (download + delete, tied together as one grant - see `PLANNING.md` Decisions Log) or `manage_profile_image` (set a Model profile's free-typed `image` override - migration `000050`, see `PLANNING.md` Decisions Log, 2026-10-30 and the image-permission-gating entry) |
| `granted_by` | uuid, FK -> Users.id | |
| `granted_at` | timestamptz | |

Admins and SuperAdmin always have every capability implicitly and do not need a row
here; this table only grants one to a PowerDev-tier user. Granted and revoked on the
Users & permissions page (Admin only, `rbac.CanManageCapabilityGrants`); audited as
`granted_capability`/`revoked_capability` (object type `user`, object id the target
user, detail `{"capability": "..."}`).

---

## Break-glass credential

Not a row in Users. A single, isolated secret that only the application process can
read or validate - not other roles, not other tiers, nobody but the app itself.

| Field | Type | Notes |
|---|---|---|
| `password_hash` | text | Argon2id or bcrypt |
| `updated_at` | timestamptz | |

Set via an interactive CLI subcommand (`sparky set-superadmin-password`), never
through the web UI. See `ARCHITECTURE.md` Security Considerations for storage
mechanics across bare metal, Podman, and Kubernetes.

---

## Model transfers

Operation log for both an internet download and a peer-to-peer rsync replication -
unified into one table since both are the same shape of thing: a long-running,
progress-tracked transfer that lands model bytes on a specific node, differing only
in source.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `dest_node_id` | uuid, FK -> Nodes.id | |
| `model_ref` | text | |
| `source_type` | enum | `internet` / `peer_node` (both implemented; a `peer_node` transfer is a pull over `rsync`-over-SSH, see `ARCHITECTURE.md` Security Considerations) |
| `source_node_id` | uuid, nullable, FK -> Nodes.id | Populated only when `source_type = peer_node` |
| `status` | enum | `queued` / `transferring` / `completed` / `failed` / `cancelled` |
| `bytes_transferred` / `bytes_total` | bigint | |
| `quantization` | text, nullable | Optional. `null`/empty means "download the whole repo" (today's unchanged behavior, correct for `vllm`/`aphrodite` and a single-file GGUF repo); a non-empty value restricts the download to just the one matching `.gguf` file - see Model profiles' own `quantization` column |
| `requested_by` | uuid, nullable, FK -> Users.id | Null when the break-glass SuperAdmin initiated the transfer - same reasoning as Nodes' `registered_by`, since the SuperAdmin is not a `Users` row |
| `requested_at` / `completed_at` | timestamptz | |
| `error_message` | text, nullable | |
| `source_interface` | text, nullable | Which of the source node's Node network interfaces a `peer_node` transfer actually used - full traceability for a slow/failed transfer. `null` means either "internet-sourced (not applicable)" or "`peer_node` but `Fastest` auto-selection was used" - both read the same way `quantization` above already uses `NULL` for "not applicable"/"default". Set only when the caller chose an explicit per-transfer override - a node's configured default or `Fastest` auto-selection both leave it `NULL` |
| `format` | enum, nullable | `safetensors` / `gguf` - the format a `peer_node` transfer is moving, copied from the source's Node model inventory entry so the destination's new entry reuses the source's exact `(model_ref, quantization, format)` key instead of the quantization-presence guess an internet download still relies on. `NULL` for every internet-sourced transfer |

---

## Node model inventory

Current-state answer to "does this node have this model right now" - distinct from
Model transfers (history) the same way Running instances is distinct from Model
profiles (intent). This is what the launch-eligibility UI actually queries.

| Field | Type | Notes |
|---|---|---|
| `node_id` | uuid, FK -> Nodes.id | Part of the composite primary key alongside `model_ref`, `quantization`, and `format` |
| `model_ref` | text | Part of the composite primary key |
| `quantization` | text, NOT NULL | Part of the composite primary key - unlike Model profiles/Model transfers' nullable `quantization`, this one can't be `NULL` (a primary key column can't be). Empty string is the sentinel for "whole repo", carrying the same meaning `NULL` does there. The literal string `'UNKNOWN'` is a second, distinct sentinel - "a real quantization exists but hasn't been determined yet" - used to backfill historical empty-string rows that predate `format` existing (real HuggingFace repos commonly carry no reliable precision label at all, so guessing one, e.g. defaulting to `FP16`, was rejected as worse than admitting it's unknown; see `PLANNING.md` Decisions Log). Without `quantization` as part of the key, two quantizations of the same `model_ref` downloaded to the same node would collide and silently overwrite each other's row |
| `format` | enum, `NOT NULL DEFAULT 'safetensors'` | Part of the composite primary key alongside `node_id`/`model_ref`/`quantization` - see Model profiles' own `format` column for what the enum means and why the `DEFAULT` is transitional. Without `format` as part of the key, a GGUF entry and a safetensors entry that happen to share the same `model_ref`/`quantization` string (unusual, but not impossible - two unrelated repos could coincide) would collide |
| `status` | enum | `present` / `stale` / `removed` / `incomplete`. `incomplete` means the node holds partial data for the model - what a cancelled or failed transfer leaves behind (kept on purpose so a new transfer can resume it). It is listed so the operator can see it and delete it to free the space, but it is never offered as a copy source or as a profile's model, and `size_bytes` is only the bytes the central app last saw arrive, not the on-disk size. It is created when a transfer is cancelled while running, or fails after data moved, and only if no usable entry already exists for the same model (a failed re-download never downgrades a working one); a later completed transfer of the same model replaces it. `removed` is set when the agent confirms an in-app deletion (`inventory.Service.Delete`) - the row is kept for history, not hard-deleted, and is hidden from the Inventory page. A re-download of the same model/quantization/format upserts the row back to `present`. `stale` is not yet used |
| `size_bytes` | bigint | |
| `placed_at` | timestamptz | |
| `placed_via` | uuid, nullable, FK -> Model transfers.id | The transfer that placed this copy. `NULL` means the copy was imported from disk - an Admin adopted a model that was put on the node outside Sparky (scan and import, `internal/inventory`) - so no transfer produced it (migration `000037_node_model_inventory_placed_via_nullable`). Every transfer-placed row still has a value |

---

## Engine transfers

Operation log for a compiled-engine binary provisioning run onto a node - the same
shape as Model transfers (a long-running, progress-tracked transfer landing bytes on
a specific node) but for engine software (llama.cpp today) rather than model weights.
A separate table rather than folded into Model transfers: the source (Sparky's own
maintainer-built GitHub Releases tarballs, checksum-verified) and destination shape
(a versioned install directory, not a downloaded file tree) differ enough to warrant
it, and conflating "model weights present on this node" with "engine binaries present
on this node" would make Node model inventory's own meaning less precise. See
`docs/AGENT.md` Engine binary provisioning for the on-disk layout this produces.

| Field | Type | Notes |
|---|---|---|
| `id` | uuid, PK | |
| `dest_node_id` | uuid, FK -> Nodes.id | |
| `engine_type` | enum | Reuses Model profiles' `engine_type` enum (`vllm` / `aphrodite` / `llamacpp`) - only `llamacpp` rows are realistic through this path today. Python-based engines get a different v0.3.0 clone-and-pip-install mechanism, not this one |
| `version` | text | The release tag installed, e.g. `b4610` - always pinned, never a floating "latest" |
| `status` | enum | `queued` / `transferring` / `completed` / `failed` / `cancelled` |
| `bytes_transferred` / `bytes_total` | bigint | The compressed tarball download, not the installed size - see Node engine inventory's `size_bytes` for that |
| `requested_by` | uuid, nullable, FK -> Users.id | Null when the break-glass SuperAdmin initiated the transfer - same reasoning as Model transfers' `requested_by` |
| `requested_at` / `completed_at` | timestamptz | |
| `error_message` | text, nullable | |

---

## Node engine inventory

Current-state answer to "which engine binary versions are installed on this node
right now" - the same shape as Node model inventory but for engine software, with one
structural difference: multiple versions of the same engine are expected to coexist
side by side on a node by design, not a transient state, so a newer provisioning run
never deletes an older version's row. This is deliberate - it is what lets a Model
profile pin a specific engine version (Model profiles' `engine_version`), so two
otherwise-identical profiles can run against two different engine versions for direct
comparison.

| Field | Type | Notes |
|---|---|---|
| `node_id` | uuid, FK -> Nodes.id | |
| `engine_type` | enum | Same `engine_type` enum as Engine transfers |
| `version` | text | Part of the primary key alongside `node_id`/`engine_type` - unlike Node model inventory's `(node_id, model_ref, quantization)` key, a second version does not overwrite the first |
| `status` | enum | Reuses Node model inventory's enum (`present` / `stale` / `removed` / `incomplete`); `incomplete` is only ever produced for model entries, never for engines |
| `install_path` | text | The node-local absolute path this version was installed to (`$SPARKY_ENGINE_INSTALL_PATH/<engine_type>/<version>`) - recorded so a later version-pinning resolution step can read it directly rather than reconstructing the on-disk convention |
| `size_bytes` | bigint | The actual on-disk size after extraction - distinct from Engine transfers' `bytes_total` (the compressed download size) |
| `placed_at` | timestamptz | |
| `placed_via` | uuid, FK -> Engine transfers.id | |

Clustered profiles require every participating node to have a full local copy of the
model - most multi-node inference frameworks expect each rank to read the complete
checkpoint from local disk. Launch-time node eligibility (Green / Blue / Red) is
computed from this table plus live free-space telemetry plus current Fabric group
membership - see `ARCHITECTURE.md` for the full evaluation logic.
