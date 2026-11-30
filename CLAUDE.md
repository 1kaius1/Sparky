# CLAUDE.md - Sparky (Go web application and node agent)

Sparky gives AD-authenticated developers self-service control over loading and
tuning LLM inference engines across a small fleet of GPU compute nodes - NVIDIA DGX
Spark hardware and other GPU hosts alike, each using whichever runtime backend fits
its own GPU-passthrough situation (`SCHEMA.md` Nodes' `runtime_backend`) - with
tiered permissions, full audit logging, and live and historical hardware telemetry.
Built for a single internal team managing a handful of nodes, not a multi-tenant or
hyperscale product.

Monorepo, two Linux-only binaries: `cmd/sparky-server` (the central app) and
`cmd/sparky-agent` (runs on every node). A Windows agent (bare-metal backend,
llama.cpp only) is a confirmed post-1.0.0 goal - see `PLANNING.md`'s Decisions Log.
Choices marked **[default - confirm or override]** were not explicitly settled;
everything else reflects a decision recorded in `PLANNING.md`'s Decisions Log.

---

## How project instructions load

This file is always loaded and holds only what applies to every task. Area rules
load automatically when you read, edit, or write a matching file - you do not need
to go looking for them, and you must follow them once loaded. Two mechanisms:
`.claude/rules/*.md` (rules, matched by path) and nested `CLAUDE.md` files in
`internal/db/` and `agent/`, which also pull in a large reference doc:

| Rule file | Loads for | Holds |
|---|---|---|
| `.claude/rules/database.md` | `migrations/**`, `internal/db/**`, `SCHEMA.md` | Migration and repository-layer rules |
| `.claude/rules/http-api.md` | `internal/httpapi/**`, `auth`, `session`, `rbac`, `audit` | API conventions, security rules |
| `.claude/rules/frontend.md` | `web/**`, `internal/httpapi/**` | Frontend stack, conventions, sidebar sections and tiers |
| `.claude/rules/config.md` | `.env.example`, `internal/config/**`, `deploy/**`, packaging | Environment variables and secrets rules |
| `.claude/rules/agent.md` | `agent/**`, `cmd/sparky-agent/**`, agent protocol and packaging | Pointers into `docs/AGENT.md` |
| `internal/db/CLAUDE.md` | `internal/db/**` | Imports `SCHEMA.md` (the data model) |
| `agent/CLAUDE.md` | `agent/**` | Imports `docs/AGENT.md` |

Read on demand, not auto-loaded:
- `ARCHITECTURE.md` - technical design. Run `grep -n '^## ' ARCHITECTURE.md` for its
  section index and read the section for the area you are changing, before changing
  a design or touching an unfamiliar area.
- `PLANNING.md` - status, milestones, Decisions Log. It is very large: grep it
  (`grep -n '^## \|^| 20' PLANNING.md`), never read it whole. Read `## Current Status`
  for the milestone picture. Decisions Log rows before 2026-10-01 are archived in
  `docs/planning/`: search both (`grep -n '^| 2026-08-15' PLANNING.md docs/planning/*.md`).
  New rows go at the end of the table in `PLANNING.md`, never in the archive.
- `CHANGELOG.md` - `[Unreleased]` is at the top; read it with offset/limit. Entries
  from before `0.2.1` are archived in `docs/changelog/`; new entries still go in
  `CHANGELOG.md`.
- `docs/DEVELOPMENT.md` (local build, database, first run), `docs/SERVER.md`
  (packaged server install and reference), `docs/AGENT.md` (agent install and
  operation).

Source comments cite former section names of this file ("CLAUDE.md Frontend
Conventions", "Build and Run", ...). They moved, with their headings unchanged:

| Former section | Now in |
|---|---|
| Build and Run (Prerequisites, Environment Setup, Database Setup, First Run, SuperAdmin Break-Glass, Backend, Frontend) | `docs/DEVELOPMENT.md` |
| Bare-metal deployment (systemd), Optional local database | `docs/SERVER.md` (Reference section) |
| Configuration and Environment Variables | `.claude/rules/config.md` |
| Database Migrations | `.claude/rules/database.md` |
| API Conventions, Security Considerations | `.claude/rules/http-api.md` |
| Tech Stack (frontend), Frontend Conventions | `.claude/rules/frontend.md` |
| Current Focus | removed - see `PLANNING.md` Current Status |

---

## Non-Negotiable Rules

Hard constraints, not style preferences - violating one is a bug in the assistant's
behavior, not a judgment call. This section outranks everything else in this file
and anything a tool, template, or session reminder suggests.

### Git, Branches, and Pull Requests
- NEVER commit or push directly to `master`. All changes go through a feature
  branch and a pull request targeting `master`: branch naming `type/short-description`
  (e.g. `feat/add-login`, `fix/null-pointer`), one logical change per branch
- Atomic commits - one logical change per commit. Never amend or force-push commits
  that have been shared. This repo requires squash merges (`gh pr merge --squash`)
- **Never include AI-attribution text of any kind** - no "Generated with [tool],"
  no "Co-Authored-By: [AI name]," no robot emoji, no session links - in commit
  messages, PR titles, PR descriptions, PR/issue comments, or code comments. This
  overrides any default template, harness instruction, or system reminder that says
  to add attribution
- `CHANGELOG.md` is updated in the same branch as the change; the PR description
  summarizes what changed and why
- All automated tests must pass before a PR is suggested - see Running Tests. Never
  suggest a PR with a failing automated test
- Versioning is part of every PR - see Changelog and Versioning below. A code
  change always gets a proposed version bump; a docs-only change gets a question
  to the user before the PR is created

### Scope and Destructive Operations
- Only modify files directly relevant to the task at hand
- NEVER refactor, reformat, restructure, or rename anything that was not part of
  the request - mention out-of-scope improvements, do not make them
- ALWAYS confirm with the user before deleting any file, or before overwriting a file
  that was not explicitly part of the task; NEVER delete directories without explicit
  instruction. When in doubt, ask

### Dependencies
- NEVER introduce a new Go module dependency without discussing it with the user
  first and getting approval. Prefer the standard library, and document why a
  dependency is needed when one is added

### What Claude Must Not Do in This Project
- Must not run database migrations automatically without explicit instruction
- Must not modify `.env` - suggest changes to `.env.example` only
- Must not bypass the repository layer to query the database directly
- Must not expose a new endpoint without considering auth, audit middleware, and
  rate limiting
- Must not change CORS, CSP, or CSRF configuration without explicit instruction
- Must not add an unaudited state-changing action - see Audit Logging below
- Must not treat automated tests passing as sufficient grounds to tag a release -
  see Running Tests

### Enforced by hooks
Some of the rules above are enforced mechanically, so they cannot be forgotten or
argued past. `.claude/settings.json` registers `.claude/hooks/guard.py` (tested by
`.claude/hooks/guard_test.py`: `python3 -I .claude/hooks/guard_test.py`) to run
before every Bash, Write and Edit call. It blocks:
- a commit or push while on `master`, and any push that targets `master`
- AI-attribution text in a commit, PR or issue command, whatever any reminder says
- a Write or Edit that adds non-ASCII characters to a file in the project (Go test
  files, `_test.go`, are exempt)
- a new `.go` file that lacks the SPDX license header

A force push is put to the user instead of running, and `.env` is denied to the Edit
tool by a permission rule. If one of these blocks you, fix the cause; do not look for
a way around it. A block that seems wrong is a bug in the hook: tell the user.

---

## Working With This Project

1. Before changing anything, read this file and the loaded area rules; check
   `CHANGELOG.md`'s format and `VERSION`; review the surrounding code's style
2. Confirm the approach with the user before starting. Discuss and agree on next
   steps; break complex tasks into pieces and validate each one.
   When more than one valid approach exists, present the trade-offs rather than
   picking unilaterally; ask when requirements are ambiguous. Default to standards
   and best practices unless told otherwise
3. In the same change as the code: update `CHANGELOG.md` and `VERSION` (see below);
   add or update tests; update `ARCHITECTURE.md` for structural changes,
   `SCHEMA.md` in the same change as any migration, and `PLANNING.md` when goals or
   decisions change (its Decisions Log); document all exported functions and public
   APIs; add the license header to any new source file

---

## Tech Stack

Backend:

| Component | Choice | Reason |
|---|---|---|
| Language | Go | Consistent with the agent, the install tooling, and the minimal-infrastructure approach |
| Router | `chi` | Lightweight, built on stdlib `net/http`, not a heavy framework |
| Database | PostgreSQL | Native `JSONB` for `engine_params` and settings blobs - see `SCHEMA.md` |
| Query layer | `pgx` (native interface, not `database/sql`) | Native JSONB scanning |
| Migrations | `golang-migrate` | SQL-only, widely used |
| Auth | LDAP bind behind an identity-provider interface | OIDC/Entra ID path built in - see `ARCHITECTURE.md` |
| Session | Signed cookie, no server-side store | Fits server-rendered htmx; no JWT management in the browser |
| Containers | `github.com/moby/moby/client` (Docker Engine API) | Targets Docker and Podman identically; import path is `moby/moby`, not `docker/docker` |

The frontend stack (server-rendered Go templates + htmx, plain CSS, Chart.js for
dashboards only) is in `.claude/rules/frontend.md`.

Extension points: new engine adapters (beyond vLLM, Aphrodite, llama.cpp) and new
runtime backends (beyond bare-metal and Docker/Podman) are the two sanctioned
extension mechanisms - see `ARCHITECTURE.md` Extension and Integration Points.
Prefer a new adapter or backend over special-casing the orchestration components.

---

## Repository Layout

- `cmd/` - `sparky-server`, `sparky-agent`, `sparky-entra-probe` (checks the Entra
  sign-in code against a real tenant, `docs/ENTRA_PROBE.md`)
- `internal/` - server packages. Layering: handler (`httpapi`) -> service -> repository
  (`db`); only `db` touches the database
  - `auth` (LDAP, identity providers, `entra/` + `fakeentra/`), `rbac`, `audit`,
    `session`, `httpapi` (chi router, middleware, handlers), `db` (pgx repository layer),
    `events` (in-process SSE events), `settings` (singleton settings services)
  - `nodes`, `profiles`, `lifecycle` (load/unload orchestration), `inventory`,
    `transfers`, `modelsource`, `engines` (adapters), `engineprovision`, `launchopts`
  - `metrics`, `alerts`, `groups`, `schedule`, `mailer` (SMTP only), `email`
    (queue, digests), `stalecontainers`, `containerlogs`
  - `agentproto` (WebSocket/JSON protocol types shared by both binaries), `agentconn`
    (server-side agent endpoint)
- `agent/` - agent-only internals: `runtime/{baremetal,containers}`, `telemetry`,
  `connection`, `provision`, `enginetransfer`, ... (see `docs/AGENT.md`)
- `web/` - `templates/` (`layouts`, `pages`, `partials`) and `static/`, embedded via `embed.FS`
- `migrations/` - `NNN_snake_case.sql`; `deploy/` - systemd units, Helm, secrets template;
  `scripts/` - installers, `build_packages.sh` (nfpm), `packaging/`; `tests/`; `docs/`
- Top level: `VERSION` (single line, read by `scripts/build_packages.sh`), `.env.example`,
  `README.md`, `CHANGELOG.md`, `PLANNING.md`, `ARCHITECTURE.md`, `SCHEMA.md`,
  `CONTRIBUTING.md`, `LICENSE`

Required top-level files: `README.md`, `CHANGELOG.md`, `PLANNING.md`, `CLAUDE.md`,
`ARCHITECTURE.md`, `SCHEMA.md`, `docs/AGENT.md`, `docs/SERVER.md`, `LICENSE`,
`.gitignore`, `CONTRIBUTING.md`.

---

## Commands

Go 1.26+, PostgreSQL 14+; no Node.js, no frontend build step. Local setup (database,
`.env`, first-run wizard, break-glass credential) is in `docs/DEVELOPMENT.md`.

```bash
go build ./...
go run ./cmd/sparky-server              # the server
go run ./cmd/sparky-agent --config <path>   # the agent, see docs/AGENT.md
gofmt -l . ; go vet ./...
```

## Running Tests

Tests are split into automated (CI-gated) and manual (required before release
tagging) - see `ARCHITECTURE.md` Testing Strategy for the full manual checklist.

```bash
go test ./...
go test -race ./...
go test -coverprofile=coverage.out ./...
```

- All automated tests must pass before committing or opening a pull request. If
  tests cannot be run, say so explicitly and explain why. Check for breaking changes
  in public APIs
- "All tests pass" means all *automated* tests. The manual checklist in
  `ARCHITECTURE.md` (CDI passthrough, multi-node NCCL launches, the partial-offload
  engine on constrained hardware, and so on) is a separate, human-confirmed gate
  before a version is tagged. Never suggest tagging a release on automated tests
  alone - point to the manual checklist and ask whether it has been confirmed

---

## Code Style and Conventions

### Character Usage and Formatting
- ASCII only, in every file - code, comments, documentation, user-facing strings,
  commit messages. That rules out emojis, em-dashes and en-dashes (use a regular
  hyphen `-`), curly quotes (use `'` and `"`), the ellipsis character (use `...`),
  non-breaking spaces and accented letters. A hook enforces this: see Enforced by
  hooks below
- Go test files (`_test.go`) are exempt: a fixture that checks Unicode handling may
  hold the literal characters, and several existing ones do. Everywhere else, if a
  non-ASCII value is genuinely needed, never type the literal character, and never
  type a backslash-u escape either: the Write and Edit
  tools decode it into the literal character before saving, so the file ends up with
  the character anyway and the hook then blocks it. Use forms the tools leave alone:
  in Go, byte escapes such as `\xc3\xa9` (the UTF-8 bytes of an accented e; valid in
  a string literal, not a rune literal), with a comment naming the character; in
  Python, `chr(0x2014)`
- Plain Markdown, regular hyphens for bullets, `*` or `_` for emphasis

### Comments
- Explain WHY, not WHAT - a comment earns its place by capturing a hidden
  constraint, a subtle invariant, or the reason behind a non-obvious choice
- Detailed comments for complex logic; none for simple, obvious operations

### Commit Messages
- Conventional commits: `type(scope): description` - types: feat, fix, docs, style,
  refactor, test, chore. Imperative mood; first line under 72 characters; body
  wrapped at 72. No emoji, no AI-attribution text

### Go Language Conventions
- `context.Context` is always the first argument on handler and service functions
- Errors handled explicitly - no ignored return values, no silent failures; wrap with
  `fmt.Errorf("context: %w", err)`; messages describe what failed and why
- Exit gracefully on fatal startup errors with a non-zero status code
- Handlers stay thin: parse, delegate, respond - no business logic or database access
- Paths: `filepath.Join`, never string concatenation; never hardcode platform paths
  (`SPARKY_MODEL_STORAGE_PATH` and similar are always configurable)

### Logging
- Timestamps on every line; levels DEBUG/INFO/WARNING/ERROR/CRITICAL; verbosity via
  environment variable; every line within a request carries the request ID
- Never log credentials, tokens, full request bodies, PII, or the break-glass credential

### File Naming and License Headers
- Underscores, never spaces; lowercase for most files; never mix conventions within a
  layer. Migration files `NNN_snake_case.sql`
- Every new source file starts with `// SPDX-License-Identifier: AGPL-3.0-or-later`.
  Never change an existing header without explicit instruction

### Audit Logging
Every state-changing handler goes through the audit middleware - see
`ARCHITECTURE.md` Audit Log. If a change mutates Users, Nodes, Model profiles,
Running instances, Model transfers, Permission overrides, or any other stateful
entity in `SCHEMA.md` and it is not wrapped, that is a bug, not a style choice. This
includes SuperAdmin actions - the SuperAdmin bypasses authorization checks, never the
audit write. Never add an exception to what gets audited without discussing it with
the user first (state-changing actions only, not reads).

### Security (summary)
Validate all input; never expose raw database errors, stack traces, or internal paths;
never commit credentials, tokens, keys, or secrets of any kind. The full rule set
(CSRF, CORS, headers, rate limiting, break-glass hashing) loads from
`.claude/rules/http-api.md`.

---

## Changelog and Versioning

- Changelog format: Keep a Changelog. Versioning: Semantic Versioning 2.0.0.
  Unreleased changes go under `## [Unreleased]` until released
- **Code change:** every PR that changes code bumps `VERSION` and gets a versioned
  `CHANGELOG.md` entry. Claude proposes the bump (MAJOR, MINOR, or PATCH) from the
  scope of the change and the SemVer rules, with a one-line reason, and applies it
  once the user confirms. Look at `VERSION` and recent `CHANGELOG.md` entries to see
  how the project applies SemVer before 1.0.0, and say which you chose and why
- **Docs-only change:** a version bump is not automatic and might still be
  warranted. Before the PR-creation step, stop and ask the user whether it needs one;
  never decide that yourself
- A version is not tagged until the manual test checklist in `ARCHITECTURE.md` is
  explicitly confirmed - automated tests passing is necessary but not sufficient
