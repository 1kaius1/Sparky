# HANDOFF: Authorization overhaul (roles, per-user grants, default deny)

DISPOSABLE. This file lives only on the branch `docs/authorization-overhaul-handoff`
so another workstation can pull it. It is never merged to `master`. Every PR of
this work branches from `master`, not from this branch. Delete this file and the
branch when the work is finished and all tests pass.

Written 2026-12-08 against `master` at commit 5801024 (VERSION 0.2.25). Master may
have moved; re-verify every "measured" fact below before relying on it.

You are reading this with no memory of the conversation that produced it. This
document is the whole briefing. The prompt to start with is at the end.

---

## 1. Working rules (restated because you have no memory)

The repo's `CLAUDE.md` and `.claude/rules/*.md` load automatically and are
authoritative. These are the ones that matter most here, plus the project
owner's standing instructions that are NOT in the repo:

- NEVER commit or push to `master`. Feature branch `type/short-description`, one
  logical change per branch and per PR, squash merge.
- NEVER merge a PR. Open it (as a draft if untested) and stop; the owner reviews
  and merges by hand.
- NEVER push, open a PR, or take any other hard-to-undo action without the
  owner's explicit approval, each time. Approval for one push does not cover the
  next. Draft PR text and show it for approval before opening.
- One task (one PR) per prompt, then stop. Do not chain into the next unasked.
- Confirm the approach with the owner before starting each PR; present trade-offs
  when more than one is valid; ask when ambiguous.
- Work in the main checkout, never a git worktree (in-flight diffs must show in the
  owner's editor). Change files with the Edit/Write tools, not `sed -i` or heredoc
  appends, so each change is reviewable.
- No AI attribution of any kind in commits, PR text, comments or code.
- ASCII only in every non-test file (hyphen not em-dash, straight quotes, `...`).
  A hook blocks violations. New `.go` files start with
  `// SPDX-License-Identifier: AGPL-3.0-or-later`.
- Every code PR: update `CHANGELOG.md` and `VERSION` (propose the bump with a
  one-line reason, apply after the owner confirms; pre-1.0 the project bumps the
  third number per merged change). Docs-only PR: ask the owner whether it needs a
  bump. Update `SCHEMA.md` in the same change as any migration, `ARCHITECTURE.md`
  for structural changes, `PLANNING.md` Decisions Log (new rows at the END of the
  table) when decisions change.
- No new Go module dependency without approval. Never run migrations
  automatically. Never edit `.env`. Never query the database outside `internal/db`.
  Every state-changing action is audited, SuperAdmin included.
- Do not write the owner's environment (hostnames, IPs, paths on their machines,
  email) into any repo text.
- TESTING HONESTY: `go test ./...` with `DATABASE_URL` unset SKIPS every database
  test, so a green run proves little. With it set and no Postgres running the DB
  tests fail. Use the repo scripts (`scripts/dev-server.sh`,
  `scripts/bootstrap_dev_env.sh`, see `docs/DEVELOPMENT.md`) to get a disposable
  Postgres and run the DB tests against it. State plainly which tests really ran.
  Automated tests passing is never grounds to suggest tagging a release.
- Entra ID: PR 3 onward of that series waits on a real-tenant probe report the
  owner runs elsewhere. Describe Entra behavior as "verified against a mock only".
  Never attempt real-tenant tests on this machine.
- Models/images: only primary-maintainer models (Qwen, nvidia, RedHatAI, ...);
  ask before pulling from a new image registry. Not expected to matter here.

---

## 2. What is being built and why

Sparky today authorizes with an ordered tier ladder `read_only < developer <
power_dev < admin` (Postgres enum `user_tier`), an unconditional SuperAdmin
break-glass (not a `users` row), and two PowerDev-only per-user grants in
`permission_overrides` (`manage_model_store`, `manage_profile_image`, added in
PR #195). The owner wants:

- every user can hold their own set of permissions ("grants");
- roles are admin-defined collections of permissions;
- admins assign roles to users;
- anything not explicitly granted is DENIED;
- aimed at enterprise customers who demand least privilege.

### Decisions already made by the owner (do not re-litigate)

1. Granularity is PER ACTION, about 60 or more permissions (separate view,
   create, edit, delete per area), not per feature.
2. The four tiers become ordinary SEEDED roles: seeded once (never re-seeded, so
   a deletion sticks), renameable, deletable. A valid instance must have 100
   percent of its functionality with NO roles defined at all, using direct
   per-user grants only. Therefore no code path may look a role up by name or id;
   roles are convenience data only.
3. Directory group to role mapping (AD AND Entra groups) is a later, separate PR.
4. The ability to define roles, assign roles and grant permissions is itself
   permission-gated (section 4), not a hidden admin tier.

---

## 3. Measured facts (snapshot; re-verify with grep)

- `internal/rbac/rbac.go`: 22 permission functions. `CanElevate` (Admin may move
  users one step within read_only/developer/power_dev; only SuperAdmin promotes
  to Admin), `CanManageModelStore(actor, hasOverride)` and
  `CanFreeTypeProfileImage(actor, hasOverride)` (`Admin/SuperAdmin || (PowerDev
  && hasOverride)`), `CanManageCapabilityGrants(actor)` (Admin/SuperAdmin),
  `CanSetHostContainerOptions` (Admin only, no grant path), others.
- `internal/rbac/service.go`: `NewService(users, overrides, audit, logger)`;
  `KnownCapabilities` (two entries); `ListCapabilityGrants`;
  `SetCapabilityGrants` diffs, audits `granted_capability` / `revoked_capability`
  and reverts on audit failure; `ElevateTier` audits `elevated_user` the same way.
- `internal/db/permission_overrides.go`: `Grant`, `Revoke`, `Get`, `ListGrants`.
  Table `permission_overrides(user_id, capability enum permission_capability,
  granted_by uuid NOT NULL FK users, granted_at)`, migration 000050.
- Known bug to fix or supersede: a SuperAdmin grant passes `""` as `granted_by`,
  which probably fails the NOT NULL uuid FK (unconfirmed; test it).
- 76 non-test `rbac.Can*` call sites outside rbac: httpapi 24, groups 11,
  containerlogs 6, profiles 5, inventory 5, email 5, others fewer.
- Direct tier use needing real rewrites: three duplicated override lookups
  (`internal/profiles/service.go` near line 96, `internal/transfers/service.go`
  near 95, `internal/inventory/service.go` near 328), `internal/alerts/alerts.go`
  (near 201 and 294), `internal/httpapi/users.go` (near 51 and 202), alert audience
  builders (`internal/lifecycle/service.go` near 440,
  `internal/stalecontainers/run.go` near 271), default tier at login
  (`internal/httpapi/login.go` near 119), the setup wizard's default admin
  (`cmd/sparky-server/setup.go` near 107), the create-local-account form.
- SQL that depends on tier ORDER: `internal/db/alerts.go` (visibility, near 189),
  `internal/db/email_delivery.go` (recipients, near 61), `alert_audiences.min_tier`,
  `internal/db/app_groups.go` (reads `u.tier`).
- 102 routes, 93 with only session/CSRF middleware: every Read-only page is open
  to any signed-in user today. Default deny needs a permission for each page.
- 52 test files reference tier constants 665 times.
- Docs mentioning tiers: SCHEMA.md ~22, ARCHITECTURE.md ~15,
  `.claude/rules/frontend.md` ~9 (the sidebar tier table), README ~4. Leave
  PLANNING.md history alone.
- `actorFromIdentity` in `internal/httpapi/audit.go` resolves the actor fresh from
  the DB each request, so a revocation takes effect immediately. Session
  `Identity` carries `UserID`, `IsSuperAdmin`, `IsLocalAccount`.
- Layering: handler (`internal/httpapi`) -> service -> repository (`internal/db`).

---

## 4. Target model

- Permissions are named in a Go registry (about 60+), stored as validated TEXT
  keys, not a Postgres enum, so adding one needs no migration.
- Effective permissions = direct user grants UNION permissions of assigned roles.
  Everything else is denied. SuperAdmin break-glass stays an unconditional bypass
  outside the model (still audited).
- Because a roleless instance must work (decision 2): the setup wizard grants the
  first admin account every permission DIRECTLY; "last holder" protection counts
  direct grants as well as role-derived ones; a sign-in with no grants sees a
  "no access yet, ask an administrator" page; a default role for new sign-ins is
  an optional setting, off by default.
- The permissions planned earlier as separate capabilities fold into the catalog:
  Auditor access (working name `view_audit_evidence`, optional expiry, intended for
  Read-only users; decided 2026-10-26 as a per-user capability and explicitly NOT a
  tier), view container logs (Read-only), stale container cleanup (PowerDev),
  manage groups (Developer), manage model store, set a custom profile image.

### Administrative permissions (part of the catalog; the most sensitive)

Proposed keys (final names are settled in PR 0): `roles.view`, `roles.create`,
`roles.edit` (change a role's permissions, rename it), `roles.delete`,
`roles.assign` (give or remove a role on a user), `permissions.grant` (give or
remove a direct grant), `users.view_access` (see a user's effective permissions and
where each came from). Existing user-management actions stay separate permissions.
`roles.assign` is split from `roles.edit` so a help-desk role can assign existing
roles without defining new power.

Escalation rules, enforced in the SERVICE layer (not only the UI):
- Assigning a role is granting everything in it. You may assign a role, or grant a
  permission directly, only if you hold every permission involved. SuperAdmin is
  exempt.
- Editing a role cannot add a permission the editor lacks, and cannot raise your
  own access through a role you hold.
- A small set of protected permissions (the administrative ones above, plus
  anything touching break-glass, auth settings or audit retention) can be delegated
  only by SuperAdmin.
- The last holder of `roles.assign` plus `permissions.grant` cannot lose them
  (count direct and role-derived).
- Every assignment, grant and role edit is audited, reusing the
  revert-on-audit-failure pattern in `rbac.Service`.
Per-role assignment scoping ("may assign only role X") is not planned; the subset
rule gives most of that safety.

---

## 5. Sequence (each step its own PR; security-critical, review closely)

0. DESIGN PR (docs only). Permission catalog with names and grouping; a table
   mapping each of the 22 old functions and each route to the new permissions;
   the delegation/escalation rules; the migration and parity strategy; the UI name
   for roles (they must not be confused with application groups, which map to AD
   groups); how alert and email audiences work once `min_tier` is gone. Update
   `PLANNING.md` (Decisions Log row, supersession notes) and `ARCHITECTURE.md`.
   Size M. Ask the owner about a version bump.
1. SCHEMA AND SEED. Tables `roles`, `role_permissions`, `user_roles`,
   `user_permissions` (absorbs `permission_overrides`, with `granted_by` nullable
   for SuperAdmin), the four tiers seeded as roles, and every existing user's tier
   translated into direct grants plus a role assignment so access is unchanged.
   Nothing consults it yet. Down migration included and round-trip tested on real
   Postgres. `SCHEMA.md` in the same change. Size M.
2. AUTHORIZATION SWITCH (likely two PRs). 2a: Actor carries its permission set;
   services and lifecycle use it; the three duplicated override helpers collapse
   into one; audience SQL moves from "min_tier" to "holds permission X". 2b: every
   handler picks its specific permission (the 76 call sites no longer map 1:1;
   choose each action's check deliberately). A PARITY TEST must compare old tier
   decisions with new permission decisions for every (tier, action). Highest risk.
   Size XL.
3. ROLE ADMINISTRATION UI. Role CRUD with a grouped permission matrix; assign
   roles and direct grants on the Users page (replacing the tier dropdown and the
   Capabilities checkboxes); an effective-permissions view; audit of every change;
   all escalation rules from section 4. Size L.
4. DEFAULT-DENY READS AND UI. A permission for every page, sidebar and forbidden
   page driven by permissions, the "no access yet" page, optional default role.
   Update `.claude/rules/frontend.md` (it holds the sidebar tier table). Size M.
5. CONTRACT. Drop the tier column and enum use, `CanElevate`, tier docs. Size M.
6. LATER, SEPARATE: AD and Entra group to role mapping, provider-neutral. Natural
   home is the Entra provider-neutral groups PR, which waits on a real-tenant probe.
   Size M to L. Do not start without the owner.

Rough scale: about 7 PRs before group mapping. For comparison the alerts / groups /
stale-container / email series was 4 feature PRs over two days. No honest hour
estimate exists.

---

## 6. Risks to design for

- Lockout and privilege escalation (section 4 rules; last-holder protection).
- Migration parity: access must be identical right after step 2.
- Roleless operation: tests must cover an instance with zero roles end to end.
- Terminology clash with application groups.
- This work supersedes: the per-capability grantable-tier idea, the dormant-grant
  display idea, and the Auditor-as-capability plan (it becomes a role or direct
  grants of audit-view permissions). Record that in PLANNING.md in PR 0.

---

## 7. Verification (for every step as applicable)

- Real disposable Postgres for migration up/down round trips and audience SQL.
- The step 2 parity matrix test.
- A zero-roles instance test: create users with direct grants only and exercise
  real flows.
- A real-browser pass over the roles UI (the repo has `realbrowser` build-tag
  tests; check `docs/DEVELOPMENT.md`).
- A lockout drill: attempt to remove the last grant manager; it must be refused.
- Report exactly which suites ran and which were skipped.

---

## 8. Unrelated work NOT part of this effort

- Changing the llama.cpp default engine image from `:server` (CPU) to
  `:server-cuda` and a Spark test script is a separate pending task. Do not mix it
  in.
- Do not delete the empty local branch `feat/permission-override-grants` without
  asking the owner.

---

## 9. Prompt to paste into Claude Code on the other workstation

```
Check out and pull the branch docs/authorization-overhaul-handoff, then read
HANDOFF-AUTHORIZATION_OVERHAUL.md in full. It is a disposable briefing from an
earlier conversation you have no memory of; treat it as the whole context. Then
read CLAUDE.md and the .claude/rules files it points to.

Before anything else: git fetch, check out master, and re-verify the "measured
facts" in section 3 against the current code, because master may have moved since
the snapshot (v0.2.25, commit 5801024). Tell me about anything that differs.

Your task in this session is PR 0 ONLY: the design PR described in section 5.
Branch from master (never from the handoff branch), name it docs/authorization-
design or similar. Do not write code or migrations. Draft the permission catalog,
the old-function-to-new-permission mapping table, the escalation rules and the
migration/parity strategy, update PLANNING.md and ARCHITECTURE.md as described,
and show me the diff for review. Follow every working rule in section 1:
no pushes, no PR creation and no merges without my explicit approval each time;
ask me before settling anything that is a judgment call, and present trade-offs.
Stop when PR 0 is ready for my review. I will tell you which step to do next.
```

For later sessions, replace the "Your task" paragraph with: "Your task in this
session is step N only", keeping the rest.
