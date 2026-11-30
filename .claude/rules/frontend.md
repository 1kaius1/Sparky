---
paths:
  - "web/**"
  - "internal/httpapi/**"
---

# Frontend rules

Loaded when working on templates, static assets or handlers that render them.

## Frontend stack

| Component       | Choice                                     | Reason       |
|------------------|-----------------------------------------------|--------------|
| Approach        | Server-rendered + htmx partial swaps         | Consistency with the project's minimal-infrastructure philosophy; single-binary deployment via `embed.FS` - see `PLANNING.md` Decisions Log |
| Framework       | Go `html/template` + htmx                    | No JS framework, no separate frontend release artifact |
| Build tool      | None                                          | Templates and static assets embed directly into the binary |
| CSS approach    | Plain CSS **[default - confirm or override]** | Avoids reintroducing a build step (a Tailwind PostCSS pipeline) for a project that deliberately has none; the Tailwind standalone CLI is a reasonable alternative if utility classes are wanted without Node |
| Charting        | Chart.js (GPU/CPU/memory dashboards only)     | The one place htmx alone isn't enough - loaded via CDN or vendored, not a build dependency |


## Frontend Conventions

```
web/templates/
- layouts/         # Base shell: sidebar, main pane, SSE connection setup
- pages/            # One template per section (dashboard, nodes, profiles, transfers,
                      metrics, users, audit, settings)
- partials/         # htmx-swapped fragments - one per pane/subsection
web/static/
- css/
- js/               # htmx, Chart.js (for the metrics dashboards only), minimal
                     vanilla JS - no framework
```

- Sidebar navigation stays static HTML in the base layout; clicking a section swaps
  only the main pane via `hx-get`/`hx-target` - the sidebar and any open SSE
  connection never reload. Never restructure this into a full-page reload pattern.
  Related sections nest one level deep as a native `<details>/<summary>` group
  (e.g. Models, Engines below) - zero JS, no framework, defaults to `open`
  unconditionally rather than being computed from the active section. See
  `ARCHITECTURE.md` Component Breakdown
- Sidebar sections and their minimum visible tier (fill in as built): Alerts
  (Read-only - the first entry, with an unread badge; each viewer sees only the
  alerts addressed to them, scoped inside `internal/alerts`, and Admin sets the
  retention on Settings), Dashboard
  (Read-only), Groups (PowerDev and above - application groups: create, rename,
  delete, and map AD groups, `rbac.CanManageGroups`; Admin only adds or removes
  local accounts by hand, `rbac.CanManageGroupLocalMembers`; hidden from lower
  tiers), Nodes (Read-only view / Admin edit, plus PowerDev may edit the
  free-text comment field only - `rbac.CanEditNodeComment`), Models group - Inventory
  (Read-only view / Admin+grant initiate, cancel, and delete - see SCHEMA.md
  Permission overrides for the PowerDev grant; Admin-only scan of nodes for
  models on disk that the inventory does not know, and import of them) and
  Profiles (Read-only view / Developer launch / PowerDev create, edit, and delete, each picking its model
  from the target node's own Inventory rather than free text; each profile with no
  active instance shows how its last run ended, with a link to the saved log for
  Developer and above) and Container logs
  (Developer and above - archived container output, which can contain prompt
  content; `rbac.CanViewInstanceLogs`; the same floor gates the live log link on
  Profiles and Dashboard) and Container cleanup (Admin only,
  `rbac.CanManageStaleContainers` - stale containers left on nodes by ended
  instances, removed one at a time with a per-container choice of how many log
  lines to save first; its monitoring mode, schedule and minimum age live on
  Settings), Engines group -
  Inventory (Read-only) and Transfers (Read-only view / Admin+ provision),
  Metrics (Read-only), Users & permissions (Admin), Audit log (Admin), Settings
  (Admin). Models' flat transfer history (`GET /transfers`) is reachable from
  the Inventory page's own header link, not a sidebar item in its own right -
  see PLANNING.md's Models redesign Decisions Log
- No inline styles - CSS classes only
- No API client module to centralize calls through - handlers render templates or
  template partials directly; there is no separate frontend build or JS-side data
  layer to keep in sync
- Never store secrets, tokens, or sensitive data in `localStorage` or
  `sessionStorage`; never inline sensitive values in HTML or JavaScript source.
  HttpOnly, signed session cookies for auth - never a token accessible to JavaScript
- The one exception to "no JS framework" is Chart.js, for the GPU/CPU/memory
  dashboards specifically. Do not reach for it, or any other JS library, outside
  that use case without discussing it first - see Dependencies under Non-Negotiable
  Rules above
