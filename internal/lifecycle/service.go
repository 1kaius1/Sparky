// SPDX-License-Identifier: AGPL-3.0-or-later

package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/1kaius1/Sparky/internal/agentproto"
	"github.com/1kaius1/Sparky/internal/alerts"
	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/engines"
	"github.com/1kaius1/Sparky/internal/launchopts"
	"github.com/1kaius1/Sparky/internal/rbac"
)

// profileLookup is the subset of *db.ProfileRepository this package
// needs, narrow enough to fake in tests - same pattern as
// internal/profiles' nodeLookup.
type profileLookup interface {
	FindByID(ctx context.Context, id string) (*db.Profile, error)
}

// nodeLookup is the subset of *db.NodeRepository this package needs, to
// read the target node's unified-memory reservation at launch time - same
// pattern as internal/profiles' own nodeLookup.
type nodeLookup interface {
	FindByID(ctx context.Context, id string) (*db.Node, error)
}

// instanceStore is the subset of *db.RunningInstanceRepository this
// package needs.
type instanceStore interface {
	Create(ctx context.Context, profileID, primaryNodeID string, startedBy *string) (*db.RunningInstance, error)
	FindByID(ctx context.Context, id string) (*db.RunningInstance, error)
	FindActiveByProfileID(ctx context.Context, profileID string) (*db.RunningInstance, error)
	SetStatus(ctx context.Context, id string, status db.RunningInstanceStatus, actualPort *int, errorMessage *string) error
	List(ctx context.Context) ([]*db.RunningInstance, error)
	ListRunningByNode(ctx context.Context, nodeID string) ([]*db.RunningInstance, error)
	UpdateHealth(ctx context.Context, id string, status db.InstanceHealthStatus, checkedAt time.Time, detail json.RawMessage) error
}

// adapterRegistry is the subset of *engines.Registry this package needs -
// same pattern as internal/profiles' adapterRegistry.
type adapterRegistry interface {
	Adapter(engineType db.ProfileEngineType) (engines.Adapter, error)
}

// dispatcher is the subset of *agentconn.Registry this package needs to
// reach a node without managing WebSocket state itself - same pattern as
// internal/transfers' dispatcher.
type dispatcher interface {
	Connected(nodeID string) bool
	Send(ctx context.Context, nodeID string, env agentproto.Envelope) error
}

// auditRecorder is the subset of *audit.Recorder this package needs.
type auditRecorder interface {
	Record(ctx context.Context, actorID *string, isSuperAdminAction bool, action, objectType, objectID string, detail map[string]any) error
}

// alertRaiser is the subset of *alerts.Service this package needs to tell
// people an instance died and, when it stops being dead, to close that alert.
// Neither call is audited (PLANNING.md, 2026-10-26): the alert row is the
// record, and the unload that clears a dead instance is audited already.
type alertRaiser interface {
	Raise(ctx context.Context, p alerts.RaiseParams) (*db.RaiseResult, error)
	ResolveCondition(ctx context.Context, dedupeKey string) (int, error)
}

// Service is Running instances' orchestration layer: check the rule,
// validate the input, resolve the profile's engine adapter into a launch
// spec, confirm the target node is reachable, then persist, dispatch, and
// audit. See CLAUDE.md's Handler -> Service Layer -> Repository pattern -
// callers should never call RunningInstanceRepository directly; this is
// the only path a load/unload should take. It also handles the reverse
// direction - the result an agent reports back - via
// HandleInstanceResult, wired in as internal/agentconn's OnMessageFunc.
type Service struct {
	profiles  profileLookup
	nodes     nodeLookup
	instances instanceStore
	adapters  adapterRegistry
	dispatch  dispatcher
	audit     auditRecorder
	alerts    alertRaiser
	logger    *log.Logger
}

// NewService constructs a Service. logger is used only by
// HandleInstanceResult, which - as an agentconn.OnMessageFunc - has no
// return value to propagate an error through, same reasoning as
// internal/transfers.Service's logger dependency. alertsSvc receives the
// "instance is dead" alert HandleInstanceHealth raises. nodes is used only
// to re-check a unified-memory target node's reservation at launch time
// (SCHEMA.md Nodes' memory_reserved_gb) - everything else LoadInstance
// needs about the target node still comes through profile/dispatch.
func NewService(profiles profileLookup, nodes nodeLookup, instances instanceStore, adapters adapterRegistry, dispatch dispatcher, audit auditRecorder, alertsSvc alertRaiser, logger *log.Logger) *Service {
	return &Service{profiles: profiles, nodes: nodes, instances: instances, adapters: adapters, dispatch: dispatch, audit: audit, alerts: alertsSvc, logger: logger}
}

// LoadInstance starts a new running instance of params.ProfileID's model,
// if actor is permitted to - see rbac.CanLaunchInstances. Refuses if the
// profile already has a non-terminal running instance (ErrAlreadyRunning)
// or its target node has no live agent connection (ErrTargetNodeOffline) -
// both checked before a running_instances row is even created, so a
// refused load never leaves one behind. A permitted, dispatched load is
// always audited ("loaded_model" - see SCHEMA.md Audit log, whose own
// example this action is) after it persists, including when actor is the
// SuperAdmin.
func (s *Service) LoadInstance(ctx context.Context, actor rbac.Actor, params LoadParams) (*db.RunningInstance, error) {
	if !rbac.CanLaunchInstances(actor) {
		return nil, rbac.ErrNotPermitted
	}
	if err := params.validate(); err != nil {
		return nil, err
	}

	profile, err := s.profiles.FindByID(ctx, params.ProfileID)
	if err != nil {
		if errors.Is(err, db.ErrProfileNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("look up profile: %w", err)
	}
	if profile.TargetNodeID == nil {
		// Guaranteed not to happen by model_profiles_single_node_only
		// (migrations/000007) - v0.1.0 cannot create a profile without
		// one - but checked explicitly rather than dereferencing blindly,
		// since a nil pointer panic here would take down the whole
		// service over one bad row.
		return nil, fmt.Errorf("%w: profile %s has no target_node_id (clustered profiles are not supported yet)", ErrInvalidLoad, profile.ID)
	}
	targetNodeID := *profile.TargetNodeID

	if _, err := s.instances.FindActiveByProfileID(ctx, profile.ID); err == nil {
		return nil, ErrAlreadyRunning
	} else if !errors.Is(err, db.ErrRunningInstanceNotFound) {
		return nil, fmt.Errorf("check for an active running instance: %w", err)
	}

	if !s.dispatch.Connected(targetNodeID) {
		return nil, ErrTargetNodeOffline
	}

	adapter, err := s.adapters.Adapter(profile.EngineType)
	if err != nil {
		return nil, fmt.Errorf("look up engine adapter: %w", err)
	}

	// The profile's name becomes the id the engine serves its model under
	// (what a client sees at /v1/models and must send as "model"), passed
	// to the engine as a command-line value. New and renamed profiles are
	// held to engines.ValidModelID when saved, but a profile saved before
	// that rule existed can still carry a name that breaks it (spaces, a
	// comma that llama.cpp would split into several ids, a leading "-"
	// that an argument parser could read as a flag). Such a row is left as
	// it is and refused here with a message the operator can act on -
	// checked before a running_instances row exists, like the other
	// refusals.
	if err := engines.CheckModelID(profile.Name); err != nil {
		return nil, fmt.Errorf("%w: the profile's name is the model id the engine serves, and it is not valid: %v; rename the profile", ErrInvalidLoad, err)
	}

	spec, err := adapter.BuildLaunchSpec(profile.EngineParams, profile.Name)
	if err != nil {
		return nil, fmt.Errorf("build launch spec: %w", err)
	}
	if paramsHaveKey(profile.EngineParams, "served_model_name") {
		s.logger.Printf("lifecycle: profile %q sets served_model_name in engine_params; ignored - the engine serves the model under the profile name", profile.Name)
	}

	// A profile-level Image override replaces the adapter's own
	// engine-type-derived default - containers (Docker/Podman) runtime
	// backend only; the agent silently ignores Image for bare-metal (see
	// runtime.Spec's own doc comment).
	if profile.Image != nil && *profile.Image != "" {
		spec.Image = *profile.Image
	}

	// The profile's environment and container options were validated when it
	// was saved, but a row can have been changed underneath (a restore, a
	// hand edit), so they are decoded again here - before a running_instances
	// row exists, like the other refusals - rather than sent to a node unchecked.
	profileEnv, err := launchopts.ParseEnv(profile.Env)
	if err != nil {
		return nil, fmt.Errorf("%w: profile %q: %v", ErrInvalidLoad, profile.Name, err)
	}
	containerOpts, err := launchopts.ParseContainerOptions(profile.ContainerOptions)
	if err != nil {
		return nil, fmt.Errorf("%w: profile %q: %v", ErrInvalidLoad, profile.Name, err)
	}
	if err := s.applyUnifiedMemoryReservation(ctx, targetNodeID, &containerOpts); err != nil {
		return nil, err
	}
	var container *agentproto.ContainerOptions
	if !launchopts.IsZero(containerOpts) {
		container = &containerOpts
	}

	var startedBy *string
	if !actor.IsSuperAdmin {
		startedBy = &actor.UserID
	}

	inst, err := s.instances.Create(ctx, profile.ID, targetNodeID, startedBy)
	if err != nil {
		return nil, fmt.Errorf("create running instance: %w", err)
	}

	// EngineVersion is "" (unpinned - resolve to whatever the node's
	// latest symlink currently points to) unless the profile pins one -
	// agentproto.LoadInstance carries plain values, not pointers, same
	// reasoning as EngineType/ModelRef.
	var engineVersion string
	if profile.EngineVersion != nil {
		engineVersion = *profile.EngineVersion
	}

	env, err := agentproto.NewEnvelope(agentproto.TypeLoadInstance, "", agentproto.LoadInstance{
		InstanceID:               inst.ID,
		ModelRef:                 profile.ModelRef,
		EngineType:               string(profile.EngineType),
		EngineVersion:            engineVersion,
		Quantization:             profile.Quantization,
		Image:                    spec.Image,
		Args:                     spec.Args,
		Port:                     profile.Port,
		RequiresFullGPUResidency: profile.RequiresFullGPUResidency,
		Env:                      profileEnv,
		Container:                container,
		ContainerName:            containerName(profile.Name, launchTime(inst)),
		ProfileID:                profile.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("build load_instance envelope: %w", err)
	}
	if err := s.dispatch.Send(ctx, targetNodeID, env); err != nil {
		dispatchErr := fmt.Errorf("dispatch load_instance to node %s: %w", targetNodeID, err)
		// The agent was never actually told to start anything, so the row
		// this call just created should not be left stuck at starting -
		// move it to the same terminal state a real launch failure
		// reported by the agent would produce (mapInstanceStatus /
		// HandleInstanceResult), so it stops looking like a live instance
		// and the operator sees why. Best-effort: log and still return
		// dispatchErr if this second write also fails, same precedent as
		// ReconcileNode's per-instance dispatch failures.
		errMsg := dispatchErr.Error()
		if setErr := s.instances.SetStatus(ctx, inst.ID, db.RunningInstanceStatusFailed, nil, &errMsg); setErr != nil {
			s.logger.Printf("lifecycle: mark running instance %s failed after dispatch error: %v", inst.ID, setErr)
		}
		return nil, dispatchErr
	}

	detail := map[string]any{
		"profile_id": profile.ID,
		"model_ref":  profile.ModelRef,
	}
	if err := s.audit.Record(ctx, startedBy, actor.IsSuperAdmin, "loaded_model", "running_instance", inst.ID, detail); err != nil {
		return nil, fmt.Errorf("record audit: %w", err)
	}
	return inst, nil
}

// applyUnifiedMemoryReservation caps or validates opts.MemoryGB against
// targetNodeID's unified-memory reservation, if any - see SCHEMA.md Nodes'
// memory_reserved_gb. A no-op for any node that is not unified-memory or
// carries no reservation. A memory_gb already set above the available
// amount is refused: the node's reservation can have increased since the
// profile was last saved, which internal/profiles.Service.resolve's own
// save-time check cannot catch. A memory_gb left unset is filled in with
// the available amount rather than left uncapped - this is what actually
// enforces the reservation for a profile that never mentions memory_gb at
// all. Containers (Docker/Podman) backend only, same as container options
// themselves - a bare-metal profile can never carry a non-zero
// ContainerOptions (refused at save time), so this is reached only when
// it's meaningful; a bare-metal unified-memory node gets no enforcement
// here or anywhere else in this codebase, which has no mechanism to cap a
// plain process's memory.
func (s *Service) applyUnifiedMemoryReservation(ctx context.Context, targetNodeID string, opts *agentproto.ContainerOptions) error {
	node, err := s.nodes.FindByID(ctx, targetNodeID)
	if err != nil {
		return fmt.Errorf("look up target node: %w", err)
	}
	if !node.IsUnifiedMemory || node.MemoryReservedGB <= 0 {
		return nil
	}
	available := node.GPUMemoryGB - node.MemoryReservedGB
	if opts.MemoryGB != nil {
		if *opts.MemoryGB > available {
			return fmt.Errorf("%w: memory_gb (%.0f GB) exceeds the %.0f GB available on this unified-memory node after its %.0f GB reservation", ErrInvalidLoad, *opts.MemoryGB, available, node.MemoryReservedGB)
		}
		return nil
	}
	opts.MemoryGB = &available
	return nil
}

// UnloadInstance stops a running instance, if actor is permitted to - see
// rbac.CanLaunchInstances. Only an instance currently
// RunningInstanceStatusRunning can be unloaded (ErrInstanceNotRunning
// otherwise); refuses if the instance's node has no live agent connection
// (ErrTargetNodeOffline), checked before the instance is transitioned to
// RunningInstanceStatusStopping. A permitted, dispatched unload is always
// audited ("unloaded_model") after it persists.
func (s *Service) UnloadInstance(ctx context.Context, actor rbac.Actor, instanceID string) (*db.RunningInstance, error) {
	if !rbac.CanLaunchInstances(actor) {
		return nil, rbac.ErrNotPermitted
	}

	inst, err := s.instances.FindByID(ctx, instanceID)
	if err != nil {
		if errors.Is(err, db.ErrRunningInstanceNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("look up running instance: %w", err)
	}
	if inst.Status != db.RunningInstanceStatusRunning {
		return nil, ErrInstanceNotRunning
	}
	if !s.dispatch.Connected(inst.PrimaryNodeID) {
		return nil, ErrTargetNodeOffline
	}

	if err := s.instances.SetStatus(ctx, inst.ID, db.RunningInstanceStatusStopping, nil, nil); err != nil {
		return nil, fmt.Errorf("set status for running instance %s: %w", inst.ID, err)
	}
	inst.Status = db.RunningInstanceStatusStopping

	env, err := agentproto.NewEnvelope(agentproto.TypeUnloadInstance, "", agentproto.UnloadInstance{InstanceID: inst.ID})
	if err != nil {
		return nil, fmt.Errorf("build unload_instance envelope: %w", err)
	}
	if err := s.dispatch.Send(ctx, inst.PrimaryNodeID, env); err != nil {
		dispatchErr := fmt.Errorf("dispatch unload_instance to node %s: %w", inst.PrimaryNodeID, err)
		// The stop request never reached the agent, so the instance is
		// presumably still actually running fine - revert the stopping
		// transition above rather than leaving the row stuck, which also
		// unblocks a retry (UnloadInstance requires status == running).
		// Best-effort: log and still return dispatchErr if this second
		// write also fails.
		errMsg := dispatchErr.Error()
		if setErr := s.instances.SetStatus(ctx, inst.ID, db.RunningInstanceStatusRunning, nil, &errMsg); setErr != nil {
			s.logger.Printf("lifecycle: revert running instance %s to running after dispatch error: %v", inst.ID, setErr)
		}
		return nil, dispatchErr
	}

	var actorID *string
	if !actor.IsSuperAdmin {
		actorID = &actor.UserID
	}
	if err := s.audit.Record(ctx, actorID, actor.IsSuperAdmin, "unloaded_model", "running_instance", inst.ID, nil); err != nil {
		return nil, fmt.Errorf("record audit: %w", err)
	}
	return inst, nil
}

// mapInstanceStatus translates an agentproto.InstanceStatus* wire value
// into its internal/db.RunningInstanceStatus equivalent.
func mapInstanceStatus(status string) (db.RunningInstanceStatus, error) {
	switch status {
	case agentproto.InstanceStatusRunning:
		return db.RunningInstanceStatusRunning, nil
	case agentproto.InstanceStatusFailed:
		return db.RunningInstanceStatusFailed, nil
	case agentproto.InstanceStatusStopped:
		return db.RunningInstanceStatusStopped, nil
	default:
		return "", fmt.Errorf("unknown instance status %q", status)
	}
}

// mapHealthStatus mirrors mapInstanceStatus above, for
// agentproto.InstanceHealth.Status's narrower three-value range - see that
// type's own doc comment for why "unknown" never appears on the wire.
func mapHealthStatus(status string) (db.InstanceHealthStatus, error) {
	switch status {
	case agentproto.InstanceHealthStatusHealthy:
		return db.InstanceHealthHealthy, nil
	case agentproto.InstanceHealthStatusUnhealthy:
		return db.InstanceHealthUnhealthy, nil
	case agentproto.InstanceHealthStatusDead:
		return db.InstanceHealthDead, nil
	default:
		return "", fmt.Errorf("unknown instance health status %q", status)
	}
}

// HandleInstanceHealth implements agentconn.OnMessageFunc for
// agentproto.TypeInstanceHealth, the periodic liveness/load signal an
// agent reports for each instance it has confirmed running - wire it in
// as another onMessage case alongside HandleInstanceResult. Not audited -
// system-internal, agent-initiated observational data, same precedent as
// HandleInstanceResult/internal/transfers.HandleTransferProgress and
// internal/metrics.HandleTelemetry, none of which are audited either (see
// PLANNING.md's 2026-08-12 Decisions Log entry for the original
// reasoning: there is no human actor and no state-changing action here,
// just a recurring health/load reading).
func (s *Service) HandleInstanceHealth(nodeID string, env agentproto.Envelope) {
	if env.Type != agentproto.TypeInstanceHealth {
		return
	}

	var health agentproto.InstanceHealth
	if err := env.DecodePayload(&health); err != nil {
		s.logger.Printf("lifecycle: node %s sent a malformed instance_health: %v", nodeID, err)
		return
	}

	status, err := mapHealthStatus(health.Status)
	if err != nil {
		s.logger.Printf("lifecycle: node %s reported health for instance %s: %v", nodeID, health.InstanceID, err)
		return
	}

	var detail json.RawMessage
	if len(health.Detail) > 0 {
		detail, err = json.Marshal(health.Detail)
		if err != nil {
			s.logger.Printf("lifecycle: marshal health detail for instance %s: %v", health.InstanceID, err)
			detail = nil
		}
	}

	// context.Background(), not a request context - this fires from
	// agentconn's readLoop, off the tail of the WebSocket read, not any
	// HTTP request - same reasoning as HandleInstanceResult below.
	ctx := context.Background()

	// Whether the instance was already dead must be read before the update
	// below overwrites it: an alert is raised when an instance becomes dead,
	// not on each of the minute-by-minute reports that follow while it stays
	// that way.
	alreadyDead := false
	if status == db.InstanceHealthDead {
		if inst, err := s.instances.FindByID(ctx, health.InstanceID); err != nil {
			s.logger.Printf("lifecycle: look up running instance %s before its dead report: %v", health.InstanceID, err)
		} else {
			alreadyDead = inst.HealthStatus == db.InstanceHealthDead
		}
	}

	if err := s.instances.UpdateHealth(ctx, health.InstanceID, status, health.CheckedAt, detail); err != nil {
		s.logger.Printf("lifecycle: update health for running instance %s: %v", health.InstanceID, err)
		return
	}

	if status != db.InstanceHealthDead {
		// Back from the dead (the container was restarted behind Sparky's
		// back): the condition cleared. Closing finds nothing to do for an
		// instance that never died, which is the usual case.
		s.resolveInstanceDeadAlert(ctx, health.InstanceID)
		return
	}
	if !alreadyDead {
		s.raiseInstanceDeadAlert(ctx, health.InstanceID)
	}
}

// instanceDeadAlertKey is the dedupe key tying an instance to its "dead"
// alert, so the alert can be closed when the instance recovers or is unloaded.
func instanceDeadAlertKey(instanceID string) string {
	return "instance_dead:" + instanceID
}

// raiseInstanceDeadAlert tells the person who started a dead instance, and
// every Admin, that it is no longer running although Sparky expects it to
// be. A failure is logged and never stops health handling: the Dashboard
// still shows the instance as dead.
func (s *Service) raiseInstanceDeadAlert(ctx context.Context, instanceID string) {
	inst, err := s.instances.FindByID(ctx, instanceID)
	if err != nil {
		s.logger.Printf("lifecycle: look up running instance %s for its dead alert: %v", instanceID, err)
		return
	}
	name := "An instance"
	if profile, err := s.profiles.FindByID(ctx, inst.ProfileID); err != nil {
		s.logger.Printf("lifecycle: look up profile %s for the dead alert of instance %s: %v", inst.ProfileID, instanceID, err)
	} else if profile != nil {
		name = profile.Name
	}

	audiences := []db.AlertAudience{{Type: db.AlertAudienceTier, MinTier: db.TierAdmin}}
	if inst.StartedBy != nil {
		audiences = append(audiences, db.AlertAudience{Type: db.AlertAudienceUser, UserID: *inst.StartedBy})
	}
	_, err = s.alerts.Raise(ctx, alerts.RaiseParams{
		Kind:     "instance_dead",
		Severity: db.AlertSeverityCritical,
		Title:    name + " is no longer running",
		Body: "Its container or process exited or was removed while Sparky still expects it to be running. " +
			"The Dashboard and the Profiles page show it as dead. Unload it to clear it; the saved log " +
			"(Container logs, Developer and above) then shows why it stopped.",
		ObjectType: "running_instance",
		ObjectID:   instanceID,
		DedupeKey:  instanceDeadAlertKey(instanceID),
		Audiences:  audiences,
	})
	if err != nil {
		s.logger.Printf("lifecycle: raise dead alert for running instance %s: %v", instanceID, err)
	}
}

// resolveInstanceDeadAlert closes the instance's dead alert, if one is open.
func (s *Service) resolveInstanceDeadAlert(ctx context.Context, instanceID string) {
	if _, err := s.alerts.ResolveCondition(ctx, instanceDeadAlertKey(instanceID)); err != nil {
		s.logger.Printf("lifecycle: close dead alert for running instance %s: %v", instanceID, err)
	}
}

// HandleInstanceResult implements agentconn.OnMessageFunc for
// agentproto.TypeInstanceResult, the only message type Running instances
// expects back from an agent - wire it in as the onMessage callback
// passed to agentconn.NewHandler. Every other message type is ignored,
// matching OnMessageFunc's contract.
func (s *Service) HandleInstanceResult(nodeID string, env agentproto.Envelope) {
	if env.Type != agentproto.TypeInstanceResult {
		return
	}

	var result agentproto.InstanceResult
	if err := env.DecodePayload(&result); err != nil {
		s.logger.Printf("lifecycle: node %s sent a malformed instance_result: %v", nodeID, err)
		return
	}

	status, err := mapInstanceStatus(result.Status)
	if err != nil {
		s.logger.Printf("lifecycle: node %s reported instance %s: %v", nodeID, result.InstanceID, err)
		return
	}

	var actualPort *int
	if status == db.RunningInstanceStatusRunning && result.ActualPort != 0 {
		actualPort = &result.ActualPort
	}
	var errMsg *string
	if result.ErrorMessage != "" {
		errMsg = &result.ErrorMessage
	}

	// context.Background(), not a request context - this fires from
	// agentconn's readLoop, off the tail of the WebSocket read, not any
	// HTTP request - same reasoning as internal/transfers.Service's
	// HandleTransferProgress.
	ctx := context.Background()
	if err := s.instances.SetStatus(ctx, result.InstanceID, status, actualPort, errMsg); err != nil {
		s.logger.Printf("lifecycle: set status for running instance %s: %v", result.InstanceID, err)
		return
	}

	// An instance that is stopped or failed is no longer "dead but expected
	// to run": the unload that clears a dead instance ends here.
	if status == db.RunningInstanceStatusStopped || status == db.RunningInstanceStatusFailed {
		s.resolveInstanceDeadAlert(ctx, result.InstanceID)
	}
}

// ReconcileNode implements agentconn.OnConnectFunc - the running_instances
// staleness fix (PLANNING.md's Decisions Log): fires once nodeID's agent
// connection is freshly established (including the very first connection
// ever, where ListRunningByNode simply returns nothing to check), asking
// the agent to confirm, one at a time, whether each row this table still
// believes is running on that node actually still is. The agent's answer
// arrives back through the ordinary TypeInstanceResult path
// (HandleInstanceResult above) - this method only needs to ask the
// question, not handle the answer itself.
//
// Not audited - system-internal, not actor-driven, same precedent as
// HandleInstanceResult/internal/transfers.HandleTransferProgress, neither
// of which is audited either. The agent's answer is `running` when the
// instance is, or an instance_health `dead` report when it is not
// (HandleInstanceHealth) - the row stays running and is shown dead, rather
// than being silently corrected, so the operator sees it. A dispatch failure for one instance is
// logged and does not stop the sweep from asking about the rest.
func (s *Service) ReconcileNode(ctx context.Context, nodeID string) {
	instances, err := s.instances.ListRunningByNode(ctx, nodeID)
	if err != nil {
		s.logger.Printf("lifecycle: list running instances for node %s: %v", nodeID, err)
		return
	}

	for _, inst := range instances {
		check := agentproto.CheckInstance{InstanceID: inst.ID}
		if inst.ActualPort != nil {
			check.Port = *inst.ActualPort
		}
		// The engine type lets the agent resume the periodic health check
		// for an instance that outlived its own restart. A failed lookup
		// only costs that resumption, not the liveness check itself, so it
		// must not stop the sweep.
		if profile, err := s.profiles.FindByID(ctx, inst.ProfileID); err != nil {
			s.logger.Printf("lifecycle: look up profile %s for instance %s: %v", inst.ProfileID, inst.ID, err)
		} else if profile != nil {
			check.EngineType = string(profile.EngineType)
		}
		env, err := agentproto.NewEnvelope(agentproto.TypeCheckInstance, "", check)
		if err != nil {
			s.logger.Printf("lifecycle: build check_instance envelope for instance %s: %v", inst.ID, err)
			continue
		}
		if err := s.dispatch.Send(ctx, nodeID, env); err != nil {
			s.logger.Printf("lifecycle: dispatch check_instance for instance %s to node %s: %v", inst.ID, nodeID, err)
		}
	}
}

// ListInstances returns every running instance - unguarded by RBAC, since
// viewing them is available at the lowest tier (the Dashboard overview
// page's fleet summary, CLAUDE.md Frontend Conventions' Dashboard sidebar
// tier "Read-only"). Read/view actions are also never audited - see
// ARCHITECTURE.md Audit Log.
func (s *Service) ListInstances(ctx context.Context) ([]*db.RunningInstance, error) {
	instances, err := s.instances.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list running instances: %w", err)
	}
	return instances, nil
}

// paramsHaveKey reports whether params is a JSON object containing key.
// Anything else (not an object, malformed) reports false - callers use it
// only to decide whether to log a note, never to validate.
func paramsHaveKey(params json.RawMessage, key string) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(params, &m); err != nil {
		return false
	}
	_, ok := m[key]
	return ok
}
