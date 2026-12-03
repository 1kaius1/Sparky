// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/1kaius1/Sparky/internal/session"
	"github.com/1kaius1/Sparky/web"
)

// API holds the dependencies HTTP handlers need.
type API struct {
	loginService           *LoginService
	localLoginService      *LocalLoginService
	breakGlassLoginService *BreakGlassLoginService
	breakGlassIPWhitelist  *breakGlassIPWhitelist
	breakGlassLoginPath    string
	loginRateLimiter       *loginRateLimiter
	localLoginRateLimiter  *loginRateLimiter
	breakGlassRateLimiter  *loginRateLimiter
	authRecheckInterval    time.Duration
	setupGate              *setupGate
	sessionSecret          string
	agentConn              http.Handler

	nodes                nodeLister
	registrar            nodeRegistrar
	profiles             profileLister
	profileEditor        profileEditor
	instances            instanceLister
	launcher             instanceLauncher
	transfers            transferLister
	transferInitiatorSvc transferInitiator
	users                userLister
	audit                auditLister
	userRoster           userRoster
	elevator             userElevator
	capabilities         capabilityGranter
	localAccounts        localAccountManager
	selfAccount          selfAccountManager
	settings             settingsViewer
	themeSettings        themeSettingsReader
	metrics              metricsLister
	events               eventSource
	engineProvisioner    engineProvisioner
	engineTransfers      engineTransferLister
	engineInventory      engineInventoryLister
	inventory            inventoryLister
	containerLogs        containerLogViewer
	alerts               alertManager
	groups               groupManager
	schedule             scheduleManager
	staleContainers      staleContainerManager
	email                emailManager
	sizeEstimator        sizeEstimator
	templates            map[string]*template.Template
	partials             map[string]*template.Template
	static               http.Handler
	logger               *log.Logger
}

// New constructs an API. sessionSecret is used to verify session cookies
// on protected routes via RequireSession - login/logout themselves go
// through LoginService/BreakGlassLoginService, which hold their own copies
// for signing. breakGlassStore gates every route via setupGate until
// first-run setup has completed - see setup_gate.go. agentConn is
// internal/agentconn's WebSocket endpoint (ARCHITECTURE.md's
// Agent-Communication Layer) - it is a plain http.Handler here, not a
// concrete type, so this package doesn't need to depend on
// internal/agentconn's other exports. nodes/profiles/instances/transfers
// back the Dashboard UI's Read-only-tier pages (Dashboard, Nodes, Model
// profiles, Transfers); registrar backs the Nodes page's registration
// form (PLANNING.md Dashboard UI Phase 9, the second write/action form)
// via nodes.Service.RegisterNode - a distinct interface from nodes even
// though the same *nodes.Service value satisfies both in production,
// same pattern as roster/elevator below; users/audit back the Audit log
// page, the first whose sidebar tier sits above Read-only (CLAUDE.md
// Frontend Conventions: "Audit log (Admin)") - users resolves both the
// viewer's own tier for that RBAC check and each audit record's
// actor_id to a display name (see PLANNING.md's Dashboard UI milestone
// item); roster backs the Users & permissions page (same Admin floor as
// Audit log) via rbac.Service.ListUsers - a distinct, RBAC-gated
// dependency from users, since that page exposes the full roster itself
// rather than resolving an already-permitted record's actor_id; elevator
// backs that page's tier-change form (PLANNING.md Dashboard UI Phase 8,
// the first write/action form) via rbac.Service.ElevateTier - roster and
// elevator are two narrow interfaces satisfied by the same *rbac.Service
// value in production, not two different dependencies; profileEditorSvc
// backs the Model profiles page's create/edit form (PLANNING.md
// Dashboard UI Phase 10) via profiles.Service.CreateProfile/
// UpdateProfile/GetProfile - a distinct interface from profiles, same
// pattern as registrar/nodes; settingsSvc backs the Settings page (same
// Admin floor) via internal/settings.Service.Get, covering the two
// singleton config rows neither internal/metrics nor internal/audit
// owns - see that package's doc comment; themeSettingsSvc backs
// render()'s own per-viewer theme resolution via
// db.ThemeSettingsRepository.Get directly, deliberately bypassing
// settingsSvc's Admin-only RBAC gate - see themeSettingsReader's own doc
// comment for why every viewer, not just Admins, needs this read;
// metricsSvc backs the Metrics
// page, back at the Read-only floor like nodes/profiles/instances/
// transfers - unlike audit/roster/elevator/settingsSvc, no RBAC check is
// involved; launcher backs the Model profiles page's Load/Unload controls
// (PLANNING.md Dashboard UI Phase 11, the fourth and last write/action
// form) via lifecycle.Service.LoadInstance/UnloadInstance - a distinct
// interface from instances, same "same value, multiple interfaces"
// pattern as registrar/nodes; eventsSource backs GET /events, the SSE
// endpoint (also Phase 11) via events.Broker.Subscribe - ARCHITECTURE.md's
// committed live-telemetry/transfer-progress channel; engineProvisionerSvc
// backs the Engine transfers page's provisioning form via
// engineprovision.Service.ProvisionEngine, gated by the same
// rbac.CanManageNodes rule node registration uses (Admin/SuperAdmin only, no
// PowerDev override - see SCHEMA.md Engine transfers); engineTransfersSvc
// backs that page's read-only list via
// engineprovision.Service.ListEngineTransfers, back at the Read-only floor
// like nodes/profiles/instances/transfers - a distinct interface from
// engineProvisionerSvc, same "same value, multiple interfaces" pattern as
// registrar/nodes; engineInventorySvc backs the Engine inventory page's
// read-only list via engineprovision.Service.ListNodeEngineInventory, also
// unguarded at the Read-only floor - answers "what's installed right now"
// (SCHEMA.md Node engine inventory) rather than engineTransfersSvc's "what
// provisioning runs have happened"; inventorySvc backs the Inventory page's
// read-only Simple/Advanced views via inventory.Service.ListGrouped/
// ListGroupedSimple, also unguarded at the Read-only floor - the first
// read path SCHEMA.md's Node model inventory table has ever had (PLANNING.md's
// Models redesign); sizeEstimatorSvc backs the transfer form's estimated-size
// preview via modelsource.Estimator; transferInitiatorSvc backs the Model
// transfers page's download-initiation form via
// transfers.Service.InitiateTransfer/CanInitiateTransfer, gated by
// rbac.CanManageModelStore (Admin/SuperAdmin always, PowerDev only with the
// manage_model_store override - see SCHEMA.md Permission overrides) - a
// distinct interface from transfers, same "same value, multiple interfaces"
// pattern as registrar/nodes; containerLogsSvc backs the Container logs pages via
// containerlogs.Service.List/Read, gated by rbac.CanViewInstanceLogs; alertsSvc backs the
// Alerts inbox, its sidebar badge and the retention setting via internal/alerts.Service -
// every alert is scoped to the viewer inside the service, so the routes need only a
// session; groupsSvc backs the Groups pages (application groups mapped to AD groups) via
// internal/groups.Service, gated by rbac.CanManageGroups, with manual local members
// Admin-only; scheduleSvc backs the Settings page's global time zone (the one zone every
// schedule is read in) via internal/schedule.Service, Admin only; staleContainersSvc backs
// the Settings page's stale container monitoring section and the Container cleanup
// page via internal/stalecontainers.Service, Admin only; emailSvc backs the Settings page's
// Email section (the SMTP relay and the test email) via internal/email.Service, Admin
// only; logger is used for
// rendering/query failures a handler can't turn into a useful HTTP
// response on its own. breakGlassAllowedIPs (BREAKGLASS_ALLOWED_IPS) is
// parsed once here into breakGlassIPWhitelist, gating both GET and POST
// breakGlassLoginPath - empty means allow from anywhere, see
// breakglass_ip_whitelist.go. breakGlassLoginPath (BREAKGLASS_LOGIN_PATH,
// default "/login/break-glass", already validated by config.Load) is where
// both verbs of the break-glass login route are mounted - configurable so an
// operator can move it off the well-known default, security-through-
// obscurity layered on top of (not instead of) breakGlassAllowedIPs and the
// rate limiting below. authRateLimitMaxAttempts/authRateLimitWindow
// (AUTH_RATE_LIMIT_MAX_ATTEMPTS/AUTH_RATE_LIMIT_WINDOW_SECONDS) build two
// independent loginRateLimiter instances, one for POST /login and one for
// POST breakGlassLoginPath, so a burst against one credential can't exhaust
// the other's budget - see rate_limit.go. authRecheckInterval
// (AUTH_RECHECK_INTERVAL_SECONDS) is how long a session's AD login-gate
// group membership is trusted before RequireSession re-verifies it against
// LDAP - see RequireSession's own doc comment and PLANNING.md's mid-session
// AD group re-validation Decisions Log entry. Returns an error if the
// embedded templates (web.FS) fail to parse - a template syntax error is a
// build-time bug, caught here rather than surfacing as a broken page on
// first request.
func New(loginService *LoginService, localLoginService *LocalLoginService, breakGlassLoginService *BreakGlassLoginService, breakGlassStore breakGlassStore, breakGlassAllowedIPs string, breakGlassLoginPath string, authRateLimitMaxAttempts int, authRateLimitWindow time.Duration, authRecheckInterval time.Duration, sessionSecret string, agentConn http.Handler,
	nodes nodeLister, registrar nodeRegistrar, profiles profileLister, profileEditorSvc profileEditor, instances instanceLister, launcher instanceLauncher, transfers transferLister, transferInitiatorSvc transferInitiator, users userLister, auditLog auditLister, roster userRoster, elevator userElevator, capabilitiesSvc capabilityGranter, localAccountsSvc localAccountManager, selfAccountSvc selfAccountManager, settingsSvc settingsViewer, themeSettingsSvc themeSettingsReader, metricsSvc metricsLister, eventsSource eventSource, engineProvisionerSvc engineProvisioner, engineTransfersSvc engineTransferLister, engineInventorySvc engineInventoryLister, inventorySvc inventoryLister, sizeEstimatorSvc sizeEstimator, containerLogsSvc containerLogViewer, alertsSvc alertManager, groupsSvc groupManager, scheduleSvc scheduleManager, staleContainersSvc staleContainerManager, emailSvc emailManager, logger *log.Logger) (*API, error) {
	templates, err := loadPageTemplates()
	if err != nil {
		return nil, fmt.Errorf("load page templates: %w", err)
	}
	partials, err := loadPartialTemplates()
	if err != nil {
		return nil, fmt.Errorf("load partial templates: %w", err)
	}
	ipWhitelist, err := newBreakGlassIPWhitelist(breakGlassAllowedIPs, logger)
	if err != nil {
		return nil, fmt.Errorf("parse BREAKGLASS_ALLOWED_IPS: %w", err)
	}
	staticFS, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("sub static FS: %w", err)
	}

	return &API{
		loginService:           loginService,
		localLoginService:      localLoginService,
		breakGlassLoginService: breakGlassLoginService,
		breakGlassIPWhitelist:  ipWhitelist,
		breakGlassLoginPath:    breakGlassLoginPath,
		loginRateLimiter:       newLoginRateLimiter(authRateLimitMaxAttempts, authRateLimitWindow),
		localLoginRateLimiter:  newLoginRateLimiter(authRateLimitMaxAttempts, authRateLimitWindow),
		breakGlassRateLimiter:  newLoginRateLimiter(authRateLimitMaxAttempts, authRateLimitWindow),
		authRecheckInterval:    authRecheckInterval,
		setupGate:              newSetupGate(breakGlassStore),
		sessionSecret:          sessionSecret,
		agentConn:              agentConn,
		nodes:                  nodes,
		registrar:              registrar,
		profiles:               profiles,
		profileEditor:          profileEditorSvc,
		instances:              instances,
		launcher:               launcher,
		transfers:              transfers,
		transferInitiatorSvc:   transferInitiatorSvc,
		users:                  users,
		audit:                  auditLog,
		userRoster:             roster,
		elevator:               elevator,
		capabilities:           capabilitiesSvc,
		localAccounts:          localAccountsSvc,
		selfAccount:            selfAccountSvc,
		settings:               settingsSvc,
		themeSettings:          themeSettingsSvc,
		metrics:                metricsSvc,
		events:                 eventsSource,
		engineProvisioner:      engineProvisionerSvc,
		engineTransfers:        engineTransfersSvc,
		engineInventory:        engineInventorySvc,
		inventory:              inventorySvc,
		containerLogs:          containerLogsSvc,
		alerts:                 alertsSvc,
		groups:                 groupsSvc,
		schedule:               scheduleSvc,
		staleContainers:        staleContainersSvc,
		email:                  emailSvc,
		sizeEstimator:          sizeEstimatorSvc,
		templates:              templates,
		partials:               partials,
		static:                 http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))),
		logger:                 logger,
	}, nil
}

// Router builds the full route tree. Per ARCHITECTURE.md Application
// Lifecycle, request ID, logging, recovery, the Setup Check, auth, and
// audit middleware are registered here; logging and audit middleware
// beyond login/logout are later v0.1.0 work (RBAC-gated write actions -
// see PLANNING.md's Dashboard UI milestone item for what this phase
// covers: three read-only pages, no write/action routes yet).
func (a *API) Router() http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(setRequestIDHeader)
	r.Use(middleware.Recoverer)
	r.Use(a.setupGate.middleware)
	// Global, unlike RequireCSRF below - even a plain GET that renders a
	// form needs a token already available to embed in it. See csrf.go.
	r.Use(a.ensureCSRFToken)

	// GET /login serves the HTML login form (Dashboard UI Phase 2);
	// POST /login itself now serves two callers - the JSON API/htmx
	// contract (unchanged) and this form's own browser submission - see
	// isFormRequest in login_page.go.
	r.Get("/login", a.handleLoginPage)
	// loginRateLimiter is ordered ahead of RequireCSRF - reject a flood of
	// attempts before doing any other work, same reasoning as the break-
	// glass IP whitelist's own position ahead of RequireCSRF below. Only
	// the POST (the actual credential check) is throttled; GET /login just
	// renders the form, so there's nothing worth rate-limiting there.
	r.With(a.loginRateLimiter.middleware, a.RequireCSRF).Post("/login", a.handleLogin)
	// GET/POST /login/local - the local-account form's own stable,
	// bookmarkable URL (SCHEMA.md Users' Local-only accounts subsection),
	// mirroring /login's own construction: localLoginRateLimiter is a
	// separate loginRateLimiter instance from the one guarding /login above,
	// so a burst against one credential never exhausts the other's budget.
	r.Get("/login/local", a.handleLocalLoginPage)
	r.With(a.localLoginRateLimiter.middleware, a.RequireCSRF).Post("/login/local", a.handleLocalLogin)
	// GET serves the break-glass sign-in form; POST serves both that
	// form's own submission and the existing JSON API contract - same
	// isFormRequest branch handleLogin already established. Both verbs are
	// mounted at a.breakGlassLoginPath (BREAKGLASS_LOGIN_PATH, default
	// "/login/break-glass") rather than a literal - obscuring the route
	// itself, layered on top of the IP gate and rate limiting below, not a
	// substitute for either. Both verbs sit behind a.breakGlassIPWhitelist -
	// the credential being protected is identical either way, so a curl/API
	// caller gets the same IP gate a browser does (BREAKGLASS_ALLOWED_IPS -
	// empty means allow from anywhere, see breakglass_ip_whitelist.go and
	// PLANNING.md's Decisions Log). breakGlassRateLimiter is a separate
	// loginRateLimiter instance from the one guarding /login above, so a
	// burst against one credential never exhausts the other's budget. A
	// BREAKGLASS_LOGIN_PATH colliding with another already-registered route
	// panics here at router-build time (startup), before the server ever
	// serves traffic - already a fail-fast outcome, same as any other
	// startup-time config mistake in this codebase.
	r.With(a.breakGlassIPWhitelist.middleware).Get(a.breakGlassLoginPath, a.handleBreakGlassLoginPage)
	r.With(a.breakGlassIPWhitelist.middleware, a.breakGlassRateLimiter.middleware, a.RequireCSRF).Post(a.breakGlassLoginPath, a.handleBreakGlassLogin)
	r.With(a.RequireCSRF).Post("/logout", a.handleLogout)

	// Outside /api/v1: this isn't a REST endpoint (CLAUDE.md API
	// Conventions) - it's a WebSocket upgrade, authenticated by the
	// node's own bearer token (ARCHITECTURE.md Protocol), not a session
	// cookie or RequireSession. r.Method (not r.Get) takes the
	// http.Handler interface directly rather than eagerly binding a
	// method value at route-registration time - a nil agentConn (as in
	// this package's own tests, which don't exercise this route) would
	// otherwise panic building the router at all, not just on a request.
	r.Method(http.MethodGet, "/agent/connect", a.agentConn)

	// Dashboard UI - server-rendered pages, not /api/v1 REST/JSON (CLAUDE.md
	// API Conventions reserves that base path for actions; these render
	// HTML). Read-only for every authenticated session regardless of tier
	// (CLAUDE.md Frontend Conventions: Dashboard/Nodes/Model profiles/
	// Transfers all have "Read-only" as their minimum visible tier), so
	// RequireSession is the only gate - no RBAC check, matching
	// internal/nodes.Service.ListNodes et al.'s own "unguarded by RBAC"
	// reasoning. An unauthenticated request
	// here still gets RequireSession's existing JSON 401, not a redirect to
	// /login - deliberately unchanged by the login page's own addition,
	// since an htmx partial (HX-Request) fetch following a redirect would
	// swap login.html's full standalone document into #main-content rather
	// than showing it as a real page. Wiring a real unauthenticated ->
	// /login redirect (full-page navigations only, not htmx partials) is
	// left to a later phase - see PLANNING.md Known Issues.
	r.Get("/", handleIndex)
	r.With(a.RequireSession).Get("/dashboard", a.handleDashboard)
	// The Dashboard's load-strip live-update fetch target
	// (web/static/js/dashboard.js's sparkyDashboardLiveUpdate) - same
	// Read-only/no-audit posture as /dashboard, mirroring
	// /metrics/chart-data.
	r.With(a.RequireSession).Get("/dashboard/live-data", a.handleDashboardLiveData)
	r.With(a.RequireSession).Get("/nodes", a.handleNodes)
	// Simple/Advanced is a plain link-based ?view= query param (PLANNING.md's
	// Models redesign decision 14) - no client JS needed, same server-
	// rendered-htmx-swap convention as every other page here.
	r.With(a.RequireSession).Get("/inventory", a.handleInventory)
	// The RBAC gate (rbac.CanManageModelStore) lives inside
	// inventory.Service.Delete, same as the other write routes.
	r.With(a.RequireSession, a.RequireCSRF).Post("/inventory/delete", a.handleDeleteInventoryEntry)
	// Scan nodes for models on disk that inventory does not know, and
	// import them. Admin-only; the gate (rbac.CanImportModels) is checked
	// in every handler and again in inventory.Service. Starting a scan only
	// reads from the nodes, but dispatches a command to them, so it is CSRF-
	// protected like a write. Import is the audited write.
	r.With(a.RequireSession).Get("/inventory/scan", a.handleScanModelsPage)
	r.With(a.RequireSession, limitBody(maxScanFormBytes), a.RequireCSRF).Post("/inventory/scan", a.handleStartScan)
	r.With(a.RequireSession).Get("/inventory/scan/{id}", a.handleScanResult)
	r.With(a.RequireSession, limitBody(maxScanFormBytes), a.RequireCSRF).Post("/inventory/import", a.handleImportModels)
	// The registration form's own RBAC gate (rbac.CanManageNodes) is
	// checked directly in both handlers - GET to decide whether to show
	// the form at all, POST (via nodes.Service.RegisterNode) as the real
	// enforcement boundary that never trusts what the GET rendered.
	r.With(a.RequireSession).Get("/nodes/register", a.handleRegisterNodeForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/nodes/register", a.handleRegisterNode)
	// The edit page and its actions are Admin-only (rbac.CanManageNodes),
	// checked in each handler and again inside nodes.Service.
	r.With(a.RequireSession).Get("/nodes/{id}/edit", a.handleEditNodeForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/nodes/{id}/edit", a.handleUpdateNode)
	r.With(a.RequireSession, a.RequireCSRF).Post("/nodes/{id}/rescan-interfaces", a.handleRescanInterfaces)
	r.With(a.RequireSession).Get("/nodes/{id}/comment", a.handleEditNodeCommentForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/nodes/{id}/comment", a.handleUpdateNodeComment)
	r.With(a.RequireSession).Get("/profiles", a.handleModelProfiles)
	// The create/edit form's own RBAC gate (rbac.CanManageProfiles) is
	// checked directly in each handler - GET to decide whether to show
	// the form at all, POST (via profiles.Service.CreateProfile/
	// UpdateProfile) as the real enforcement boundary that never trusts
	// what the GET rendered - same reasoning as node registration.
	r.With(a.RequireSession).Get("/profiles/new", a.handleNewProfileForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/profiles/new", a.handleCreateProfile)
	r.With(a.RequireSession).Get("/profiles/{id}/edit", a.handleEditProfileForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/profiles/{id}/edit", a.handleUpdateProfile)
	// The create/edit form's cascading model picker - a node's own
	// present-status Inventory entries, refreshed whenever target_node_id
	// changes (PLANNING.md's Models redesign PR 9).
	r.With(a.RequireSession).Get("/profiles/inventory-options", a.handleProfileInventoryOptions)
	// The create/edit form's engine_type-driven engine params section -
	// the vLLM flag catalog for vllm, the unchanged raw JSON textarea for
	// every other engine type (PLANNING.md's 2026-12-02 Decisions Log entry).
	r.With(a.RequireSession).Get("/profiles/engine-params-section", a.handleProfileEngineParamsSection)
	// profiles.Service.DeleteProfile existed fully gated and audited since
	// before this redesign - only this route and its confirm-then-POST
	// form on profiles.html were ever missing.
	r.With(a.RequireSession, a.RequireCSRF).Post("/profiles/{id}/delete", a.handleDeleteProfile)
	// Load/Unload (Dashboard UI Phase 11, the fourth and last write/action
	// form) - the RBAC gate (rbac.CanLaunchInstances) is checked inside
	// lifecycle.Service.LoadInstance/UnloadInstance itself, same
	// RequireSession-only-at-the-router-level reasoning as every other
	// write route above.
	r.With(a.RequireSession, a.RequireCSRF).Post("/profiles/{id}/load", a.handleLoadInstance)
	r.With(a.RequireSession, a.RequireCSRF).Post("/instances/{id}/unload", a.handleUnloadInstance)
	// Archived container logs (docs/AGENT.md Container log archive). The
	// Developer-floor gate (rbac.CanViewInstanceLogs) is checked inside
	// containerlogs.Service, same RequireSession-only-at-the-router-level
	// reasoning as the other routes. Read-only, so no CSRF and no audit
	// record (reads are never audited - PLANNING.md Decisions Log).
	r.With(a.RequireSession).Get("/instances/{id}/logs", a.handleInstanceLogs)
	r.With(a.RequireSession).Get("/logs", a.handleContainerLogs)
	r.With(a.RequireSession).Get("/logs/{id}", a.handleContainerLog)
	r.With(a.RequireSession).Get("/logs/{id}/download", a.handleContainerLogDownload)
	// The Alerts inbox. Every route needs a session and nothing more: what a
	// viewer may see or act on is decided per alert inside alerts.Service
	// (an alert not addressed to them is simply not found), and every POST
	// is audited there, except the listing and the badge, which are reads.
	// The pane's automatic mark-read is a POST, never a GET with a side
	// effect, so RequireCSRF covers it. The bulk form is size-capped ahead
	// of RequireCSRF for the same reason as the theme upload below.
	r.With(a.RequireSession).Get("/alerts", a.handleAlerts)
	r.With(a.RequireSession).Get("/alerts/badge", a.handleAlertsBadge)
	r.With(a.RequireSession, limitBody(maxAlertFormBytes), a.RequireCSRF).Post("/alerts/mark-all-read", a.handleAlertsMarkAllRead)
	r.With(a.RequireSession, limitBody(maxAlertFormBytes), a.RequireCSRF).Post("/alerts/bulk", a.handleAlertsBulk)
	r.With(a.RequireSession, limitBody(maxAlertFormBytes), a.RequireCSRF).Post("/alerts/{id}/read", a.handleAlertRead())
	r.With(a.RequireSession, limitBody(maxAlertFormBytes), a.RequireCSRF).Post("/alerts/{id}/unread", a.handleAlertUnread())
	r.With(a.RequireSession, limitBody(maxAlertFormBytes), a.RequireCSRF).Post("/alerts/{id}/dismiss", a.handleAlertDismiss())
	r.With(a.RequireSession, limitBody(maxAlertFormBytes), a.RequireCSRF).Post("/alerts/{id}/resolve", a.handleAlertResolve())
	// The Groups pages (application groups mapped to AD groups). The tier floor
	// (rbac.CanManageGroups, PowerDev) and the narrower one for manual local
	// members (Admin) are checked inside groups.Service, like the other
	// management pages, and every POST is audited there. The forms are classic
	// <form method="post"> ones with the csrf_token field, so a refused one can
	// redraw the page with its reason (the toast only ever says "something went
	// wrong"); each is size-capped ahead of RequireCSRF. The directory search is a
	// GET fragment: a read, so no CSRF and no audit, but behind the same session
	// and tier, capped, and only for a typed term.
	r.With(a.RequireSession).Get("/groups", a.handleGroups)
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups", a.handleCreateGroup)
	r.With(a.RequireSession).Get("/groups/{id}", a.handleGroup)
	r.With(a.RequireSession).Get("/groups/{id}/ad-search", a.handleADSearch)
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups/{id}/rename", a.handleRenameGroup())
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups/{id}/delete", a.handleDeleteGroup)
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups/{id}/ad-groups", a.handleMapADGroup())
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups/{id}/ad-groups/remove", a.handleUnmapADGroup())
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups/{id}/members", a.handleAddGroupMember())
	r.With(a.RequireSession, limitBody(maxGroupFormBytes), a.RequireCSRF).Post("/groups/{id}/members/remove", a.handleRemoveGroupMember())
	r.With(a.RequireSession).Get("/transfers", a.handleTransfers)
	// The initiate form's own RBAC gate (rbac.CanManageModelStore) is
	// checked directly in both handlers - GET to decide whether to show
	// the form at all, POST (via transfers.Service.InitiateTransfer) as
	// the real enforcement boundary that never trusts what the GET
	// rendered - same reasoning as node registration/engine provisioning.
	r.With(a.RequireSession).Get("/inventory/transfer/new", a.handleInitiateTransferForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/inventory/transfer/new", a.handleInitiateTransfer)
	// Helper endpoints the form's htmx fragments call - all behind the same
	// manage_model_store capability as the form itself. check-connectivity
	// is a POST (it dispatches a command to a node); the rest are reads.
	// Retry is a write, so CSRF-protected; the capability check and the
	// only-failed rule live in transfers.Service.RetryTransfer.
	r.With(a.RequireSession, a.RequireCSRF).Post("/transfers/{id}/retry", a.handleRetryTransfer)
	r.With(a.RequireSession, a.RequireCSRF).Post("/transfers/{id}/cancel", a.handleCancelTransfer)
	r.With(a.RequireSession).Get("/inventory/transfer/estimate-size", a.handleEstimateSize)
	r.With(a.RequireSession).Get("/inventory/transfer/peer-options", a.handlePeerOptions)
	r.With(a.RequireSession, a.RequireCSRF).Post("/inventory/transfer/check-connectivity", a.handleCheckConnectivity)
	r.With(a.RequireSession).Get("/inventory/transfer/check-result", a.handleCheckResult)
	r.With(a.RequireSession).Get("/engine-inventory", a.handleEngineInventory)
	r.With(a.RequireSession).Get("/engine-transfers", a.handleEngineTransfers)
	// The provisioning form's own RBAC gate (rbac.CanManageNodes) is
	// checked directly in both handlers - GET to decide whether to show
	// the form at all, POST (via engineprovision.Service.ProvisionEngine)
	// as the real enforcement boundary that never trusts what the GET
	// rendered - same reasoning as node registration.
	r.With(a.RequireSession).Get("/engine-transfers/new", a.handleProvisionEngineForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/engine-transfers/new", a.handleProvisionEngine)
	r.With(a.RequireSession).Get("/metrics", a.handleMetrics)
	// The Metrics page's live-update fetch target (web/static/js/metrics.js's
	// sparkyMetricsLiveUpdate) - same Read-only/no-audit posture as /metrics
	// itself, just a JSON response instead of an HTML page.
	r.With(a.RequireSession).Get("/metrics/chart-data", a.handleMetricsChartData)
	// /audit-log's floor is Admin, not Read-only - RequireSession only
	// confirms a session exists; the actual tier check happens inside
	// handleAuditLog via audit.Recorder.List (see its own doc comment for
	// why the RBAC check lives there and not in a second middleware).
	r.With(a.RequireSession).Get("/audit-log", a.handleAuditLog)
	// /users' floor is also Admin, same reasoning as /audit-log - the tier
	// check happens inside handleUsers via rbac.Service.ListUsers.
	r.With(a.RequireSession).Get("/users", a.handleUsers)
	// The tier-change form's own RBAC decision happens inside
	// handleElevateUser via rbac.Service.ElevateTier, same reasoning as
	// every other Admin-floor page above - RequireSession only confirms a
	// session exists.
	r.With(a.RequireSession, a.RequireCSRF).Post("/users/{id}/tier", a.handleElevateUser)
	// The capability grant/revoke form's own RBAC decision happens inside
	// handleSetCapabilityGrant via rbac.Service.SetCapabilityGrants, same
	// reasoning as the tier-change route above.
	r.With(a.RequireSession, a.RequireCSRF).Post("/users/{id}/capabilities", a.handleSetCapabilityGrant)
	// The create-local-account form's own RBAC gate (rbac.CanCreateLocalAccount)
	// is checked directly in both handlers - GET to decide whether to show
	// the form at all, POST (via rbac.Service.CreateLocalAccount) as the
	// real enforcement boundary that never trusts what the GET rendered,
	// same reasoning as node registration.
	r.With(a.RequireSession).Get("/users/local/new", a.handleNewLocalAccountForm)
	r.With(a.RequireSession, a.RequireCSRF).Post("/users/local/new", a.handleCreateLocalAccount)
	// The per-row password-reset action's own RBAC decision happens inside
	// handleResetLocalAccountPassword via rbac.Service.ResetLocalAccountPassword,
	// same reasoning as the tier-change form above.
	r.With(a.RequireSession, a.RequireCSRF).Post("/users/{id}/local/reset-password", a.handleResetLocalAccountPassword)
	// The per-row action that sets or clears a local account's email address;
	// its RBAC decision (rbac.CanSetUserEmail) is inside email.Service.
	r.With(a.RequireSession, a.RequireCSRF).Post("/users/{id}/email", a.handleSetUserEmail)
	// /settings' floor is also Admin, same reasoning as /audit-log and
	// /users - the tier check happens inside handleSettings via
	// settings.Service.Get.
	r.With(a.RequireSession).Get("/settings", a.handleSettings)
	// The default-theme forms' own RBAC decision happens inside
	// settings.Service.UpdateDefaultTheme, same reasoning as the tier-change
	// form above - two entry points (a plain preset dropdown and a YAML
	// custom-theme upload) into the same service method.
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/theme", a.handleUpdateDefaultTheme)
	// How long saved container logs are kept - the RBAC gate (Admin) is
	// inside containerlogs.Service.UpdateRetention.
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/container-logs", a.handleUpdateContainerLogRetention)
	// How long alerts are kept - the RBAC gate (Admin) is inside
	// alerts.Service.UpdateRetention.
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/alerts", a.handleUpdateAlertRetention)
	// The global time zone every schedule is read in - the RBAC gate (Admin)
	// is inside schedule.Service.UpdateTimezone.
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/schedule", a.handleUpdateScheduleTimezone)
	// Stale container monitoring (None / Report / Prune) - the RBAC gate (Admin)
	// is inside stalecontainers.Service.UpdateSettings.
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/stale-containers", a.handleUpdateStaleContainers)
	// The SMTP relay settings and the test email - the RBAC gate (Admin) is
	// inside email.Service.
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/email", a.handleUpdateEmailSettings)
	r.With(a.RequireSession, a.RequireCSRF).Post("/settings/email/test", a.handleSendTestEmail)
	// The Container cleanup page: Admin only, the gate inside each
	// stalecontainers.Service method. The scan is a GET (it changes nothing; it
	// only asks the nodes what they hold) loaded into the page after it
	// renders; the removal is a CSRF-protected POST, one container per request.
	r.With(a.RequireSession).Get("/containers/cleanup", a.handleContainerCleanup)
	r.With(a.RequireSession).Get("/containers/cleanup/scan", a.handleContainerCleanupScan)
	r.With(a.RequireSession, a.RequireCSRF).Post("/containers/cleanup/remove", a.handleContainerCleanupRemove)
	// limitBody runs ahead of RequireCSRF, not just inside the handler -
	// RequireCSRF itself must parse the multipart body to find the
	// csrf_token field (see its own doc comment), so the hard size cap has
	// to already be in place before that parse ever happens, not only
	// inside handleUploadDefaultTheme's own later ParseMultipartForm call.
	r.With(a.RequireSession, limitBody(maxThemeYAMLBytes), a.RequireCSRF).Post("/settings/theme/upload", a.handleUploadDefaultTheme)
	// /events is the SSE endpoint (Dashboard UI Phase 11) - session-gated
	// like every Read-only-tier page above, no RBAC beyond that (see
	// handleEvents' own doc comment).
	r.With(a.RequireSession).Get("/events", a.handleEvents)
	// /account is always mounted for any authenticated session, but only
	// functional for a local-account one (Identity.IsLocalAccount) - a
	// non-local session sees a minimal read-only notice instead of the
	// edit forms, enforced inside handleUpdateDisplayName/
	// handleChangeOwnPassword themselves, not by a second middleware.
	r.With(a.RequireSession).Get("/account", a.handleAccountPage)
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/display-name", a.handleUpdateDisplayName)
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/password", a.handleChangeOwnPassword)
	// Theme is a preference, not a local-account identity/credential
	// action - handleUpdateTheme itself gates only against IsSuperAdmin
	// (the break-glass session has no Users row to persist to), unlike
	// the two forms above.
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/theme", a.handleUpdateTheme)
	// Email address (alert email): a local account asks to change its own, a
	// confirmation link goes to the new address, and the link is opened - GET
	// only shows it, the POST is what confirms - by the signed-in owner. An
	// AD-backed account's address comes from the directory and is refused by the
	// service.
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/email", a.handleRequestOwnEmail)
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/email/clear", a.handleClearOwnEmail)
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/email/preferences", a.handleUpdateEmailPreferences)
	r.With(a.RequireSession).Get("/account/email/confirm", a.handleEmailConfirmPage)
	r.With(a.RequireSession, a.RequireCSRF).Post("/account/email/confirm", a.handleEmailConfirm)

	// Static assets (CSS, vendored htmx) - public, no session required,
	// same reasoning a login page's own assets would need if one existed.
	r.Method(http.MethodGet, "/static/*", a.static)

	return r
}

// handleIndex redirects the site root to the Dashboard - there is nothing
// else to show at "/".
func handleIndex(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/dashboard", http.StatusFound)
}

// setRequestIDHeader writes chi's per-request ID as the X-Request-ID
// response header - see CLAUDE.md API Conventions: "All responses include
// an X-Request-ID header for log correlation."
func setRequestIDHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", middleware.GetReqID(r.Context()))
		next.ServeHTTP(w, r)
	})
}

// limitBody wraps r.Body in http.MaxBytesReader so any read of it - by
// RequireCSRF's own multipart parse, or by the handler afterward - errors
// out past n bytes, rather than buffering an arbitrarily large request
// body first. See POST /settings/theme/upload's own doc comment for why
// this has to run ahead of RequireCSRF, not only inside the handler.
func limitBody(n int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, n)
			next.ServeHTTP(w, r)
		})
	}
}

type contextKey string

const identityContextKey contextKey = "sparky_identity"

// Identity is what RequireSession stores in the request context. UserID
// is empty when IsSuperAdmin is true, mirroring internal/session.Session
// and internal/rbac.Actor.
type Identity struct {
	UserID         string
	IsSuperAdmin   bool
	IsLocalAccount bool
}

// RequireSession verifies the session cookie and stores the authenticated
// Identity in the request context, redirecting to /login if it is missing
// or invalid - see respondUnauthenticated. Used by the Dashboard UI's
// read-only pages; future RBAC-gated write actions will register through
// it too.
//
// Once a session's LastVerifiedAt has gone stale past a.authRecheckInterval,
// this also re-verifies the user's AD login-gate group membership before
// letting the request through - see recheckAccessGroup and PLANNING.md's
// mid-session AD group re-validation Decisions Log entry. A SuperAdmin
// (break-glass) session is never rechecked - it isn't AD-backed at all - and
// neither is a local-only account's session: it has no AD group membership
// to ever go stale, and its permanently-nil cached LDAP DN would otherwise
// be misread by recheckAccessGroup's "no cached DN yet" branch as "no
// longer a member," forcing a logout on every recheck interval.
func (a *API) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			a.respondUnauthenticated(w, r, "no session")
			return
		}

		sess, err := session.Verify(a.sessionSecret, cookie.Value)
		if err != nil {
			a.respondUnauthenticated(w, r, "invalid or expired session")
			return
		}

		if !sess.IsSuperAdmin && !sess.IsLocalAccount && time.Since(sess.LastVerifiedAt) >= a.authRecheckInterval {
			refreshed, ok := a.recheckAccessGroup(w, r, sess)
			if !ok {
				// The response has already been written (a forced logout) -
				// nothing left to do.
				return
			}
			sess = refreshed
		}

		identity := Identity{UserID: sess.UserID, IsSuperAdmin: sess.IsSuperAdmin, IsLocalAccount: sess.IsLocalAccount}
		ctx := context.WithValue(r.Context(), identityContextKey, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// recheckAccessGroup re-verifies sess's AD login-gate group membership,
// called by RequireSession once LastVerifiedAt has gone stale. Returns the
// refreshed session and true if the request should proceed; a false second
// return means the response has already been written (a forced logout) and
// the caller must return immediately.
//
// Two distinct failure modes are handled differently on purpose: a
// definitive "no longer a member" answer forces a logout, but LDAP itself
// being transiently unreachable fails open - the request proceeds on the
// existing, still cryptographically valid session unchanged - confirmed
// with the user rather than assumed: an LDAP blip must not force every
// active session off a GPU node someone may be mid-task on.
func (a *API) recheckAccessGroup(w http.ResponseWriter, r *http.Request, sess *session.Session) (*session.Session, bool) {
	ctx := r.Context()

	user, err := a.users.FindByID(ctx, sess.UserID)
	if err != nil {
		a.logger.Printf("httpapi: recheck: look up user %s: %v", sess.UserID, err)
		a.forceLogout(w, r, "session invalid")
		return nil, false
	}
	if user.LDAPDN == nil {
		// No cached DN yet - this user hasn't logged in since ldap_dn
		// started being recorded, so there's nothing to re-verify against.
		// Treated the same as "no longer a member" rather than trusted
		// blindly; self-heals the next time this user does a real login.
		a.forceLogout(w, r, "session needs re-verification")
		return nil, false
	}

	stillMember, err := a.loginService.Recheck(ctx, *user.LDAPDN)
	if err != nil {
		a.logger.Printf("httpapi: recheck access group for user %s: %v", sess.UserID, err)
		return sess, true
	}
	if !stillMember {
		a.forceLogout(w, r, "no longer a member of the access group")
		return nil, false
	}

	// Still a member: this is also when their application-group memberships
	// are brought up to date. A failure is logged inside and never changes the
	// outcome of the recheck.
	a.loginService.RefreshMemberships(ctx, user.ID, *user.LDAPDN)

	refreshed := session.Session{
		UserID:         sess.UserID,
		IsSuperAdmin:   sess.IsSuperAdmin,
		ExpiresAt:      sess.ExpiresAt,
		LastVerifiedAt: time.Now().UTC(),
	}
	cookieValue, err := session.Sign(a.sessionSecret, refreshed)
	if err != nil {
		// A signing failure here is an internal problem (e.g. a bad
		// sessionSecret), not a "no longer a member" one - fail open
		// rather than lock the user out over it, same posture as the
		// LDAP-unreachable case above.
		a.logger.Printf("httpapi: recheck: sign refreshed session for user %s: %v", sess.UserID, err)
		return sess, true
	}
	setSessionCookie(w, r, cookieValue, int(time.Until(sess.ExpiresAt).Seconds()))
	return &refreshed, true
}

// forceLogout clears the session cookie and responds as if the request had
// never been authenticated at all - used when a mid-session recheck
// determines the existing session must not be trusted further.
func (a *API) forceLogout(w http.ResponseWriter, r *http.Request, message string) {
	setSessionCookie(w, r, "", -1)
	a.respondUnauthenticated(w, r, message)
}

// respondUnauthenticated reports a missing/invalid session. A real browser
// navigation (no HX-Request header) is redirected straight to /login - a
// raw JSON 401 there would leave the user staring at an unstyled error
// blob, most commonly triggered by an ordinary session expiring
// mid-browse. An htmx-originated request (HX-Request - same check
// render() already makes) gets an HX-Redirect response header instead:
// htmx processes that header unconditionally, regardless of status code,
// and navigates the whole page itself rather than swapping /login's full
// HTML document into whatever small target element issued the partial
// fetch (confirmed against the vendored htmx.min.js's own source).
// RequireSession gates every Dashboard UI route - the browser/htmx
// frontend is the only consumer of a session cookie (CLAUDE.md API
// Conventions) - so this one header check is correct for every route
// regardless of HTTP method: GET page loads, classic <form method="post">
// submissions, and htmx hx-post actions all arrive with the right header
// already set for how they actually got here.
func (a *API) respondUnauthenticated(w http.ResponseWriter, r *http.Request, message string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/login")
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", message)
		return
	}
	http.Redirect(w, r, "/login", http.StatusFound)
}

// IdentityFromContext returns the Identity stored by RequireSession, if
// any.
func IdentityFromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identityContextKey).(Identity)
	return id, ok
}
