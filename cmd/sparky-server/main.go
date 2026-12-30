// SPDX-License-Identifier: AGPL-3.0-or-later

// Command sparky-server is the central Sparky application. See
// ARCHITECTURE.md Application Lifecycle for the full startup sequence.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// Embeds the IANA zone database in the binary, so the Settings page's time
	// zone works on a host or container image with no /usr/share/zoneinfo.
	// Standard library, about 450 KB, no new module dependency.
	_ "time/tzdata"

	"github.com/joho/godotenv"

	"github.com/1kaius1/Sparky/internal/agentconn"
	"github.com/1kaius1/Sparky/internal/agentproto"
	"github.com/1kaius1/Sparky/internal/alerts"
	"github.com/1kaius1/Sparky/internal/audit"
	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/config"
	"github.com/1kaius1/Sparky/internal/containerlogs"
	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/email"
	"github.com/1kaius1/Sparky/internal/engineprovision"
	"github.com/1kaius1/Sparky/internal/engines"
	"github.com/1kaius1/Sparky/internal/events"
	"github.com/1kaius1/Sparky/internal/groups"
	"github.com/1kaius1/Sparky/internal/httpapi"
	"github.com/1kaius1/Sparky/internal/inventory"
	"github.com/1kaius1/Sparky/internal/lifecycle"
	"github.com/1kaius1/Sparky/internal/metrics"
	"github.com/1kaius1/Sparky/internal/modelsource"
	"github.com/1kaius1/Sparky/internal/nodes"
	"github.com/1kaius1/Sparky/internal/profiles"
	"github.com/1kaius1/Sparky/internal/rbac"
	"github.com/1kaius1/Sparky/internal/schedule"
	"github.com/1kaius1/Sparky/internal/settings"
	"github.com/1kaius1/Sparky/internal/stalecontainers"
	"github.com/1kaius1/Sparky/internal/transfers"
)

// shutdownTimeout bounds how long graceful shutdown waits for in-flight
// requests to finish before exiting anyway.
const shutdownTimeout = 10 * time.Second

func main() {
	logger := log.New(os.Stderr, "", log.LstdFlags)

	// .env is a local development convenience only - see CLAUDE.md
	// Configuration and Environment Variables. It is never present in
	// production, so a missing file here is expected, not an error.
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		logger.Printf("warning: failed to load .env: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Fatalf("config: %v", err)
	}
	logger.Printf("configuration loaded (listen_port=%s log_level=%s)", cfg.ListenPort, cfg.LogLevel)

	ctx := context.Background()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "setup":
			runSetup(ctx, cfg, logger)
			return
		case "set-superadmin-password":
			runSetSuperAdminPassword(ctx, cfg, logger)
			return
		}
	}

	pool, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Fatalf("database: %v", err)
	}
	defer pool.Close()
	logger.Println("database connection pool established")

	users := db.NewUserRepository(pool)

	// loginService stays nil when LDAP is unconfigured (cfg.LDAPConfigured
	// false) - a concrete *httpapi.LoginService pointer end to end, so a
	// plain nil check at the call site works with no typed-nil gotcha. AD
	// login is simply unavailable in that case; local-only accounts
	// (localLoginService below, always constructed) are the only way to
	// sign in - see SCHEMA.md Users' Local-only accounts subsection.
	//
	// groupDirectory is the same LDAP provider seen as a GroupDirectory (search,
	// verify and read AD groups for application groups); it stays a nil
	// interface when LDAP is unconfigured, so groups then work with manually
	// added local members alone.
	var loginService *httpapi.LoginService
	var groupDirectory auth.GroupDirectory
	if cfg.LDAPConfigured {
		identityProvider := auth.NewLDAPProvider(cfg.LDAPServerAddr, cfg.LDAPBindDN, cfg.LDAPBindPassword, cfg.LDAPBaseDN, cfg.LDAPAccessGroupDN)
		loginService = httpapi.NewLoginService(identityProvider, users, cfg.SessionSecret)
		groupDirectory = identityProvider
	} else {
		logger.Println("LDAP not configured - AD login is unavailable, local-only accounts are the only way to sign in")
	}
	localLoginService := httpapi.NewLocalLoginService(users, cfg.SessionSecret)

	breakGlass := db.NewBreakGlassRepository(pool)
	breakGlassLoginService := httpapi.NewBreakGlassLoginService(breakGlass, cfg.SessionSecret)

	nodeRepo := db.NewNodeRepository(pool)
	nodeAuth := nodes.NewAuthService(nodeRepo)
	agentRegistry := agentconn.NewRegistry()

	auditRecorder := audit.NewRecorder(db.NewAuditRepository(pool), os.Stdout)
	engineRegistry := engines.NewRegistry()
	profileRepo := db.NewProfileRepository(pool)
	instanceRepo := db.NewRunningInstanceRepository(pool)

	transferRepo := db.NewModelTransferRepository(pool)
	inventoryRepo := db.NewNodeModelInventoryRepository(pool)
	overrideRepo := db.NewPermissionOverrideRepository(pool)

	engineTransferRepo := db.NewEngineTransferRepository(pool)
	engineInventoryRepo := db.NewNodeEngineInventoryRepository(pool)

	// nodeService backs both the Nodes page's unguarded ListNodes read
	// and, as of Dashboard UI Phase 9, the registration form's own write
	// (RegisterNode) - the same value is passed twice below, once per
	// narrow interface httpapi expects (nodeLister, nodeRegistrar).
	nodeService := nodes.NewService(nodeRepo, db.NewNodeNetworkInterfaceRepository(pool), agentRegistry, auditRecorder, logger)
	// profileService backs both the Model profiles page's unguarded
	// ListProfiles read and, as of Dashboard UI Phase 10, the create/edit
	// form's own writes (CreateProfile/UpdateProfile/GetProfile) - same
	// twice-passed-value reasoning as nodeService above.
	// inventoryService backs the Inventory page's unguarded ListGrouped/
	// ListGroupedSimple reads (PLANNING.md's Models redesign) - the first
	// read path node_model_inventory has ever had; internal/transfers'
	// own inventoryRepo dependency above remains the only write path.
	// Constructed ahead of profileService, which depends on it (the
	// Inventory-driven picker's presence check).
	inventoryService := inventory.NewService(inventoryRepo, profileRepo, overrideRepo, agentRegistry, auditRecorder, logger)
	profileService := profiles.NewService(profileRepo, nodeRepo, inventoryService, engineRegistry, overrideRepo, auditRecorder)
	// lifecycleService backs both the Model profiles page's unguarded
	// ListInstances read and, as of Dashboard UI Phase 11, the Load/Unload
	// controls' own writes (LoadInstance/UnloadInstance) - same
	// twice-passed-value reasoning as nodeService/profileService above.
	// eventsBroker fans out a live signal to every open GET /events (SSE)
	// connection - see internal/events' own doc comment. Fed by the
	// onMessage dispatch closure below and by alertService, consumed by
	// internal/httpapi's handleEvents. Created this early because
	// alertService, which lifecycleService raises its alerts through, needs it.
	eventsBroker := events.NewBroker()
	// alertService is the in-app alert inbox: lifecycleService raises an alert
	// when an instance dies, and the Alerts pages read, dismiss and resolve
	// them. It also owns the Settings page's alert retention.
	alertService := alerts.NewService(db.NewAlertRepository(pool), db.NewAlertSettingsRepository(pool), auditRecorder, eventsBroker, logger)
	// groupService manages application groups mapped to AD groups, and refreshes
	// each AD user's cached memberships at login and at the session recheck.
	groupService := groups.NewService(db.NewAppGroupRepository(pool), users, groupDirectory, auditRecorder, logger)
	if loginService != nil {
		loginService.WithMembershipRefresher(groupService)
	}
	// scheduleService holds the one global time zone every schedule is read in
	// (the Settings page sets it), and is the zone source for the scheduler.
	scheduleService := schedule.NewService(db.NewScheduleSettingsRepository(pool), auditRecorder)
	lifecycleService := lifecycle.NewService(profileRepo, nodeRepo, instanceRepo, engineRegistry, agentRegistry, auditRecorder, alertService, logger)
	// containerLogService stores the container logs agents archive before
	// removing a container (the container_log_chunk handling in onMessage
	// below) and backs the Container logs pages.
	containerLogService := containerlogs.NewService(db.NewContainerLogArchiveRepository(pool), db.NewContainerLogSettingsRepository(pool), auditRecorder, instanceRepo, profileRepo, agentRegistry, logger)
	// staleContainerService finds the containers left behind by ended
	// instances, reports them as alerts and, in Prune mode or on the Container
	// cleanup page, removes them after their logs are archived. It asks and
	// instructs the agents through agentRegistry; their answers arrive in
	// onMessage below.
	// emailService holds the SMTP relay settings and the delivery queue; its
	// worker (started below) sends queued mail through the relay. The relay's
	// password, an extra CA file and the public address come from the
	// environment, never the database.
	emailHello, _ := os.Hostname()
	emailService := email.NewService(db.NewEmailSettingsRepository(pool), db.NewEmailQueueRepository(pool), db.NewUserEmailRepository(pool), auditRecorder,
		email.Env{SMTPPassword: cfg.SMTPPassword, SMTPCAFile: cfg.SMTPCAFile, PublicURL: cfg.PublicURL}, emailHello, logger).WithZone(scheduleService)
	// A new or more severe alert is emailed to the people it is addressed to
	// (immediately or in their digest) as it is raised.
	alertService.WithNotifier(emailService)
	// An AD user's address is the directory's mail attribute, stored at every
	// sign-in. A local account's address is set on the Account page or by an Admin.
	if loginService != nil {
		loginService.WithDirectoryEmailRecorder(emailService)
	}
	staleContainerService := stalecontainers.NewService(db.NewStaleContainerSettingsRepository(pool), nodeRepo, instanceRepo, profileRepo, agentRegistry, alertService, auditRecorder, scheduleService, logger)
	// transferService additionally gets nodeService (SSH identity and
	// interface resolution) and inventoryService (source-presence check) for
	// peer_node transfers.
	transferService := transfers.NewService(transferRepo, inventoryRepo, overrideRepo, agentRegistry, auditRecorder, nodeService, inventoryService, logger)
	// engineProvisionService backs the Engine transfers page's unguarded
	// ListEngineTransfers read, its provisioning form's own write
	// (ProvisionEngine), and the Engine inventory page's unguarded
	// ListNodeEngineInventory read - the same value is passed three times
	// below, once per narrow interface httpapi expects (engineTransferLister,
	// engineProvisioner, engineInventoryLister), same multi-interface
	// reasoning as nodeService/profileService above. It is also wired into the
	// onMessage dispatch below for the reverse direction - the
	// engine_transfer_progress handling that has been real infrastructure
	// since before this HTTP wiring existed (PLANNING.md's 2026-08-15
	// Decisions Log entry).
	engineProvisionService := engineprovision.NewService(engineTransferRepo, engineInventoryRepo, agentRegistry, auditRecorder, logger)

	// rbacService backs both the Users & permissions page's RBAC-gated
	// roster read (ListUsers) and, as of Dashboard UI Phase 8, its
	// tier-change form's own write (ElevateTier) - the same value is
	// passed twice below, once per narrow interface httpapi expects
	// (userRoster, userElevator), since both were already this Service's
	// job before either had an HTTP caller.
	rbacService := rbac.NewService(users, overrideRepo, auditRecorder, logger)

	// themeSettingsRepo is passed to settingsService below (folded into the
	// Admin-gated write path, internal/settings.Service.UpdateDefaultTheme)
	// and separately to httpapi.New as themeSettingsSvc (an ungated read
	// used to resolve every viewer's own effective theme on each full page
	// load) - one concrete repository, two narrow interfaces, same
	// "same value, multiple interfaces" pattern nodeService/profileService/
	// engineProvisionService already establish in this file.
	themeSettingsRepo := db.NewThemeSettingsRepository(pool)

	// settingsService backs the Settings page's read-only view of Metrics
	// export config/Audit settings, plus its own write path for the
	// Admin-configurable default theme (UpdateDefaultTheme) - the first
	// write path this Service has ever had, so it now also needs
	// auditRecorder.
	settingsService := settings.NewService(db.NewMetricsExportConfigRepository(pool), db.NewAuditSettingsRepository(pool), themeSettingsRepo, auditRecorder)

	// metricsService backs the Metrics page's two read methods and, as of
	// Dashboard UI Phase 11 (via the onMessage dispatch below),
	// HandleTelemetry - the first time this Service actually ingests a
	// real telemetry reading end to end, not just serves the page.
	metricsService := metrics.NewService(db.NewMetricsRepository(pool), db.NewGPUMetricsRepository(pool), instanceRepo, logger)

	// onMessage is the OnMessage-consolidation slice PLANNING.md's
	// Dashboard UI Phase 11 names as the hard prerequisite for both the
	// Load/Unload controls (an unhandled TypeInstanceResult would leave a
	// running_instances row stuck in starting/stopping forever) and SSE
	// (nothing to broadcast otherwise). internal/transfers,
	// internal/lifecycle, and internal/metrics each already have their own
	// OnMessageFunc-shaped handler; agentconn.Handler only accepts one
	// callback, so this switches on the envelope's own type rather than
	// calling all three unconditionally on every message.
	onMessage := func(nodeID string, env agentproto.Envelope) {
		switch env.Type {
		case agentproto.TypeTransferProgress:
			transferService.HandleTransferProgress(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		case agentproto.TypePeerAuthorizeResult:
			transferService.HandlePeerAuthorizeResult(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(agentproto.TypeTransferProgress)})
		case agentproto.TypeConnectivityCheckResult:
			transferService.HandleConnectivityCheckResult(nodeID, env)
		case agentproto.TypeReportInterfaces:
			nodeService.HandleReportInterfaces(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		case agentproto.TypeDeleteModelResult:
			inventoryService.HandleDeleteModelResult(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		case agentproto.TypeScanModelsResult:
			// No SSE publish: the scan page polls its own result.
			inventoryService.HandleScanModelsResult(nodeID, env)
		case agentproto.TypeContainerLogChunk:
			// No SSE publish: the Container logs page loads on demand.
			containerLogService.HandleChunk(nodeID, env)
		case agentproto.TypeListContainersResult:
			// No SSE publish: the cleanup page loads its scan on demand.
			staleContainerService.HandleListContainersResult(nodeID, env)
		case agentproto.TypeRemoveContainerResult:
			staleContainerService.HandleRemoveContainerResult(nodeID, env)
		case agentproto.TypeEngineTransferProgress:
			engineProvisionService.HandleEngineTransferProgress(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		case agentproto.TypeInstanceResult:
			lifecycleService.HandleInstanceResult(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		case agentproto.TypeInstanceHealth:
			lifecycleService.HandleInstanceHealth(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		case agentproto.TypeTelemetry:
			metricsService.HandleTelemetry(nodeID, env)
			eventsBroker.Publish(events.Event{Type: string(env.Type)})
		default:
			logger.Printf("agentconn: node %s sent an unhandled message type %q", nodeID, env.Type)
		}
	}
	// onNodeStatusChange broadcasts a coarse "a node's agent_status changed"
	// signal to open SSE connections whenever agentconn transitions a node
	// online/offline/unreachable. Unlike onMessage above there is no service
	// handler to call - agentconn has already written the DB status itself;
	// this only exists so the Nodes and Dashboard pages (which listen for
	// "node_status") refetch without a manual reload.
	onNodeStatusChange := func(_ string, _ db.AgentStatus) {
		eventsBroker.Publish(events.Event{Type: "node_status"})
	}
	agentConnHandler := agentconn.NewHandler(nodeAuth, nodeRepo, agentRegistry, logger, onMessage, lifecycleService.ReconcileNode, onNodeStatusChange)

	// breakGlass is also the Setup Check's completeness signal - see
	// setup.go and internal/httpapi's setupGate.
	api, err := httpapi.New(loginService, localLoginService, breakGlassLoginService, breakGlass, cfg.BreakGlassAllowedIPs, cfg.BreakGlassLoginPath, cfg.AuthRateLimitMaxAttempts, time.Duration(cfg.AuthRateLimitWindowSecs)*time.Second, time.Duration(cfg.AuthRecheckIntervalSecs)*time.Second, cfg.SessionSecret, agentConnHandler,
		nodeService, nodeService, profileService, profileService, lifecycleService, lifecycleService, transferService, transferService, users, auditRecorder, rbacService, rbacService, rbacService, rbacService, rbacService, settingsService, themeSettingsRepo, metricsService, eventsBroker, engineProvisionService, engineProvisionService, engineProvisionService, inventoryService, modelsource.New(), containerLogService, alertService, groupService, scheduleService, staleContainerService, emailService, logger)
	if err != nil {
		logger.Fatalf("httpapi: %v", err)
	}

	srv := &http.Server{
		Addr:    ":" + cfg.ListenPort,
		Handler: api.Router(),
	}

	// The retention jobs delete saved container logs and alerts older than the
	// Settings page's retention periods; they stop with the process.
	retentionCtx, stopRetention := context.WithCancel(context.Background())
	defer stopRetention()
	go containerLogService.RunRetention(retentionCtx)
	go alertService.RunRetention(retentionCtx)
	// The email worker sends queued mail through the relay (and does nothing
	// while email is off); it stops with the process.
	go emailService.Run(retentionCtx)
	// The scheduler runs stale container monitoring when its schedule says it
	// is due (and does nothing while the mode is None); it stops with the process.
	go schedule.NewRunner(scheduleService, logger).Run(retentionCtx, staleContainerService.Job())
	// The hourly and daily email digests run on the same scheduler.
	for _, digestJob := range emailService.DigestJobs() {
		go schedule.NewRunner(scheduleService, logger).Run(retentionCtx, digestJob)
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Printf("listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	select {
	case err := <-serveErr:
		if err != nil {
			logger.Fatalf("server: %v", err)
		}
	case sig := <-sigCh:
		logger.Printf("received %s, shutting down", sig)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Printf("graceful shutdown error: %v", err)
		}
	}

	logger.Println("sparky-server: stopped")
}
