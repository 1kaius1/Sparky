// SPDX-License-Identifier: AGPL-3.0-or-later

package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/agentproto"
	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/engines"
	"github.com/1kaius1/Sparky/internal/rbac"
)

// fakeProfileLookup implements profileLookup for tests without a real
// Postgres.
type fakeProfileLookup struct {
	profile *db.Profile
	err     error
}

func (f *fakeProfileLookup) FindByID(_ context.Context, _ string) (*db.Profile, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.profile, nil
}

// fakeNodeLookup implements nodeLookup for tests without a real Postgres.
// node defaults to a large, non-unified-memory node when unset, so every
// existing test that has nothing to do with the memory reservation never
// needs to set one itself.
type fakeNodeLookup struct {
	node *db.Node
	err  error
}

func (f *fakeNodeLookup) FindByID(_ context.Context, _ string) (*db.Node, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.node != nil {
		return f.node, nil
	}
	return &db.Node{GPUMemoryGB: 999, CPUMemoryGB: 999}, nil
}

// fakeInstanceStore implements instanceStore for tests, recording calls
// and letting a test control each result - same pattern as
// internal/nodes' fakeNodeStore.
type fakeInstanceStore struct {
	createErr error
	nextID    string
	created   []*db.RunningInstance
	// startedAt, when set, is the started_at the fake gives a created row
	// (the real table fills it from its default).
	startedAt time.Time

	findByIDResult *db.RunningInstance
	findByIDErr    error

	activeResult *db.RunningInstance
	activeErr    error

	statusCalls  []statusCall
	setStatusErr error
	// setStatusFailAfter delays setStatusErr until this many SetStatus
	// calls have already succeeded - lets a test simulate a first
	// SetStatus call succeeding (e.g. the stopping transition) and a
	// later one failing (e.g. the dispatch-failure recovery write).
	// Zero (the default) fails immediately, preserving every existing
	// test's "setStatusErr set means always fail" behavior.
	setStatusFailAfter int

	listResult []*db.RunningInstance
	listErr    error

	runningByNodeResult []*db.RunningInstance
	runningByNodeErr    error
	runningByNodeCalls  []string

	healthCalls     []healthCall
	updateHealthErr error
}

type healthCall struct {
	id        string
	status    db.InstanceHealthStatus
	checkedAt time.Time
	detail    json.RawMessage
}

func (f *fakeInstanceStore) List(_ context.Context) ([]*db.RunningInstance, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResult, nil
}

func (f *fakeInstanceStore) ListRunningByNode(_ context.Context, nodeID string) ([]*db.RunningInstance, error) {
	f.runningByNodeCalls = append(f.runningByNodeCalls, nodeID)
	if f.runningByNodeErr != nil {
		return nil, f.runningByNodeErr
	}
	return f.runningByNodeResult, nil
}

type statusCall struct {
	id         string
	status     db.RunningInstanceStatus
	actualPort *int
	errMsg     *string
}

func (f *fakeInstanceStore) Create(_ context.Context, profileID, primaryNodeID string, startedBy *string) (*db.RunningInstance, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	id := f.nextID
	if id == "" {
		id = "instance-1"
	}
	inst := &db.RunningInstance{
		ID: id, ProfileID: profileID, PrimaryNodeID: primaryNodeID, StartedBy: startedBy,
		Status: db.RunningInstanceStatusStarting, HealthStatus: db.InstanceHealthUnknown,
		StartedAt: f.startedAt,
	}
	f.created = append(f.created, inst)
	return inst, nil
}

func (f *fakeInstanceStore) FindByID(_ context.Context, id string) (*db.RunningInstance, error) {
	if f.findByIDErr != nil {
		return nil, f.findByIDErr
	}
	if f.findByIDResult != nil {
		return f.findByIDResult, nil
	}
	return nil, db.ErrRunningInstanceNotFound
}

func (f *fakeInstanceStore) FindActiveByProfileID(_ context.Context, _ string) (*db.RunningInstance, error) {
	if f.activeErr != nil {
		return nil, f.activeErr
	}
	if f.activeResult != nil {
		return f.activeResult, nil
	}
	return nil, db.ErrRunningInstanceNotFound
}

func (f *fakeInstanceStore) SetStatus(_ context.Context, id string, status db.RunningInstanceStatus, actualPort *int, errorMessage *string) error {
	if f.setStatusErr != nil && len(f.statusCalls) >= f.setStatusFailAfter {
		return f.setStatusErr
	}
	f.statusCalls = append(f.statusCalls, statusCall{id, status, actualPort, errorMessage})
	return nil
}

func (f *fakeInstanceStore) UpdateHealth(_ context.Context, id string, status db.InstanceHealthStatus, checkedAt time.Time, detail json.RawMessage) error {
	if f.updateHealthErr != nil {
		return f.updateHealthErr
	}
	f.healthCalls = append(f.healthCalls, healthCall{id, status, checkedAt, detail})
	return nil
}

// fakeAdapter implements engines.Adapter for tests.
type fakeAdapter struct {
	spec    engines.LaunchSpec
	specErr error
}

func (fakeAdapter) RequiresFullGPUResidency() bool       { return true }
func (fakeAdapter) DefaultImage() string                 { return "fake-default-image" }
func (fakeAdapter) ValidateParams(json.RawMessage) error { return nil }
func (f fakeAdapter) BuildLaunchSpec(json.RawMessage, string) (engines.LaunchSpec, error) {
	if f.specErr != nil {
		return engines.LaunchSpec{}, f.specErr
	}
	return f.spec, nil
}

// fakeAdapterRegistry implements adapterRegistry for tests.
type fakeAdapterRegistry struct {
	adapter engines.Adapter
	err     error
}

func (f *fakeAdapterRegistry) Adapter(db.ProfileEngineType) (engines.Adapter, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.adapter, nil
}

// fakeDispatcher implements dispatcher for tests without a real
// coder/websocket connection - same pattern as internal/transfers'
// fakeDispatcher.
type fakeDispatcher struct {
	connected bool
	sendErr   error
	sent      []agentproto.Envelope
	sentTo    []string
}

func (f *fakeDispatcher) Connected(string) bool { return f.connected }

func (f *fakeDispatcher) Send(_ context.Context, nodeID string, env agentproto.Envelope) error {
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent = append(f.sent, env)
	f.sentTo = append(f.sentTo, nodeID)
	return nil
}

// fakeAuditRecorder implements auditRecorder for tests - same pattern as
// internal/nodes' fakeAuditRecorder.
type fakeAuditRecorder struct {
	recordErr error
	calls     []auditCall
}

type auditCall struct {
	actorID            *string
	isSuperAdminAction bool
	action             string
	objectType         string
	objectID           string
	detail             map[string]any
}

func (f *fakeAuditRecorder) Record(_ context.Context, actorID *string, isSuperAdminAction bool, action, objectType, objectID string, detail map[string]any) error {
	if f.recordErr != nil {
		return f.recordErr
	}
	f.calls = append(f.calls, auditCall{actorID, isSuperAdminAction, action, objectType, objectID, detail})
	return nil
}

func testLogger() *log.Logger {
	return log.New(&bytes.Buffer{}, "", 0)
}

func targetNodeID(id string) *string { return &id }

func testProfile() *db.Profile {
	return &db.Profile{
		ID: "profile-1", Name: "test-profile", ModelRef: "meta-llama/Llama-3-8B",
		EngineType: db.ProfileEngineVLLM, EngineParams: json.RawMessage(`{}`),
		RequiresFullGPUResidency: true, TargetNodeID: targetNodeID("node-1"), Port: 8000,
	}
}

func newTestService(profile *db.Profile, instances *fakeInstanceStore, adapters *fakeAdapterRegistry, dispatch *fakeDispatcher, audit *fakeAuditRecorder) *Service {
	return NewService(&fakeProfileLookup{profile: profile}, &fakeNodeLookup{}, instances, adapters, dispatch, audit, &fakeAlertRaiser{}, testLogger())
}

func TestService_LoadInstance_PermittedByDeveloper(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{Image: "vllm/vllm-openai:latest", Args: []string{"--tensor-parallel-size", "1"}}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}
	svc := newTestService(testProfile(), instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	got, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	if got.ID != "instance-1" {
		t.Errorf("ID = %q, want %q", got.ID, "instance-1")
	}
	if len(instances.created) != 1 {
		t.Fatalf("instances.Create called %d times, want 1", len(instances.created))
	}
	created := instances.created[0]
	if created.ProfileID != "profile-1" || created.PrimaryNodeID != "node-1" {
		t.Errorf("Create call = %+v, want ProfileID=profile-1 PrimaryNodeID=node-1", created)
	}
	if created.StartedBy == nil || *created.StartedBy != "dev-1" {
		t.Errorf("StartedBy = %v, want %q", created.StartedBy, "dev-1")
	}

	if len(dispatch.sent) != 1 {
		t.Fatalf("dispatch.Send called %d times, want 1", len(dispatch.sent))
	}
	if dispatch.sentTo[0] != "node-1" {
		t.Errorf("dispatch.Send nodeID = %q, want %q", dispatch.sentTo[0], "node-1")
	}
	if dispatch.sent[0].Type != agentproto.TypeLoadInstance {
		t.Errorf("envelope type = %q, want %q", dispatch.sent[0].Type, agentproto.TypeLoadInstance)
	}
	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	want := agentproto.LoadInstance{
		InstanceID: "instance-1", ModelRef: "meta-llama/Llama-3-8B", EngineType: "vllm", Image: "vllm/vllm-openai:latest",
		Args: []string{"--tensor-parallel-size", "1"}, Port: 8000, RequiresFullGPUResidency: true,
	}
	if payload.InstanceID != want.InstanceID || payload.ModelRef != want.ModelRef || payload.EngineType != want.EngineType ||
		payload.Image != want.Image || payload.Port != want.Port || payload.RequiresFullGPUResidency != want.RequiresFullGPUResidency {
		t.Errorf("load_instance payload = %+v, want %+v", payload, want)
	}

	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	if audit.calls[0].action != "loaded_model" || audit.calls[0].objectType != "running_instance" || audit.calls[0].objectID != "instance-1" {
		t.Errorf("audit call = %+v, want action=loaded_model objectType=running_instance objectID=instance-1", audit.calls[0])
	}
}

func TestService_LoadInstance_PinnedEngineVersion_ReachesEnvelope(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}

	profile := testProfile()
	version := "b4610"
	profile.EngineVersion = &version
	svc := newTestService(profile, instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	if _, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.EngineVersion != version {
		t.Errorf("EngineVersion = %q, want %q", payload.EngineVersion, version)
	}
}

func TestService_LoadInstance_UnpinnedEngineVersion_EmptyStringOnEnvelope(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}

	// testProfile() leaves EngineVersion nil - the unpinned, today-unchanged
	// case.
	svc := newTestService(testProfile(), instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	if _, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.EngineVersion != "" {
		t.Errorf("EngineVersion = %q, want empty for an unpinned profile", payload.EngineVersion)
	}
}

func TestService_LoadInstance_EnvAndContainerOptions_ReachEnvelope(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}
	profile := testProfile()
	profile.Env = json.RawMessage(`{"VLLM_MARLIN_USE_ATOMIC_ADD":"1"}`)
	profile.ContainerOptions = json.RawMessage(`{"shm_size_gb":16,"ipc_mode":"host","privileged":true,"ulimits":[{"name":"memlock","soft":-1,"hard":-1}]}`)
	svc := newTestService(profile, instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	if _, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.Env["VLLM_MARLIN_USE_ATOMIC_ADD"] != "1" {
		t.Errorf("Env = %v, want VLLM_MARLIN_USE_ATOMIC_ADD=1", payload.Env)
	}
	c := payload.Container
	if c == nil || c.ShmSizeGB == nil || *c.ShmSizeGB != 16 || c.IPCMode != "host" || !c.Privileged || len(c.Ulimits) != 1 {
		t.Errorf("Container = %+v, want shm 16, ipc host, privileged, one ulimit", c)
	}
	// The pre-container-options wire fields are for an older server only.
	if payload.ShmSize != 0 || payload.IPCMode != "" {
		t.Errorf("legacy ShmSize/IPCMode = %d/%q, want unset", payload.ShmSize, payload.IPCMode)
	}
}

func TestService_LoadInstance_NoEnvOrContainerOptions_NothingOnEnvelope(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}
	svc := newTestService(testProfile(), instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	if _, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if len(payload.Env) != 0 || payload.Container != nil {
		t.Errorf("Env = %v, Container = %+v, want neither", payload.Env, payload.Container)
	}
}

func TestService_LoadInstance_CorruptEnvOrContainerOptions_RefusedBeforeInstanceRow(t *testing.T) {
	for name, mutate := range map[string]func(*db.Profile){
		"env":               func(p *db.Profile) { p.Env = json.RawMessage(`{"A=B":"1"}`) },
		"container options": func(p *db.Profile) { p.ContainerOptions = json.RawMessage(`{"shm":4}`) },
	} {
		t.Run(name, func(t *testing.T) {
			instances := &fakeInstanceStore{nextID: "instance-1"}
			dispatch := &fakeDispatcher{connected: true}
			profile := testProfile()
			mutate(profile)
			svc := newTestService(profile, instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, &fakeAuditRecorder{})

			_, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"})
			if !errors.Is(err, ErrInvalidLoad) {
				t.Errorf("LoadInstance() error = %v, want ErrInvalidLoad", err)
			}
			if len(dispatch.sent) != 0 {
				t.Error("a load_instance was dispatched for a profile with unusable options")
			}
		})
	}
}

// TestService_LoadInstance_UnifiedMemoryNode_AutoFillsMemoryGBWhenUnset is
// the actual enforcement this feature exists for (SCHEMA.md Nodes'
// memory_reserved_gb): a profile that never mentions memory_gb still gets
// a real cgroup cap on a unified-memory node, with no action from whoever
// wrote the profile.
func TestService_LoadInstance_UnifiedMemoryNode_AutoFillsMemoryGBWhenUnset(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	profile := testProfile()
	node := &db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128, MemoryReservedGB: 16}
	svc := NewService(&fakeProfileLookup{profile: profile}, &fakeNodeLookup{node: node}, instances, adapters, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.Container == nil || payload.Container.MemoryGB == nil || *payload.Container.MemoryGB != 112 {
		t.Errorf("Container.MemoryGB = %+v, want 112 (128 GB - 16 GB reserved)", payload.Container)
	}
}

// TestService_LoadInstance_UnifiedMemoryNode_RefusesMemoryGBAboveAvailable
// covers the drift internal/profiles.Service's own save-time check cannot:
// the node's reservation increased after the profile was last saved.
func TestService_LoadInstance_UnifiedMemoryNode_RefusesMemoryGBAboveAvailable(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	profile := testProfile()
	profile.ContainerOptions = json.RawMessage(`{"memory_gb":120}`)
	node := &db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128, MemoryReservedGB: 16}
	svc := NewService(&fakeProfileLookup{profile: profile}, &fakeNodeLookup{node: node}, instances, adapters, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	_, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"})
	if !errors.Is(err, ErrInvalidLoad) {
		t.Errorf("LoadInstance() error = %v, want ErrInvalidLoad", err)
	}
	if len(dispatch.sent) != 0 {
		t.Error("a load_instance was dispatched for memory_gb above the node's available amount")
	}
	if len(instances.created) != 0 {
		t.Error("a running_instances row was created despite the refused load")
	}
}

// TestService_LoadInstance_UnifiedMemoryNode_MemoryGBWithinAvailable_Unchanged
// confirms an explicit memory_gb that already fits is passed through as-is,
// not overwritten by the auto-fill path.
func TestService_LoadInstance_UnifiedMemoryNode_MemoryGBWithinAvailable_Unchanged(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	profile := testProfile()
	profile.ContainerOptions = json.RawMessage(`{"memory_gb":50}`)
	node := &db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128, MemoryReservedGB: 16}
	svc := NewService(&fakeProfileLookup{profile: profile}, &fakeNodeLookup{node: node}, instances, adapters, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.Container == nil || payload.Container.MemoryGB == nil || *payload.Container.MemoryGB != 50 {
		t.Errorf("Container.MemoryGB = %+v, want the unchanged explicit 50", payload.Container)
	}
}

func TestService_LoadInstance_ImageOverride_ReachesEnvelope(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{Image: "vllm/vllm-openai:latest"}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}

	profile := testProfile()
	override := "nvcr.io/nvidia/vllm:26.06-py3"
	profile.Image = &override
	svc := newTestService(profile, instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	if _, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.Image != override {
		t.Errorf("Image = %q, want the profile's override %q, not the adapter's own default", payload.Image, override)
	}
}

func TestService_LoadInstance_NoImageOverride_UsesAdapterDefault(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{Image: "vllm/vllm-openai:latest"}}}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}

	// testProfile() leaves Image nil - the unpinned, today-unchanged case.
	svc := newTestService(testProfile(), instances, adapters, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	if _, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}

	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.Image != "vllm/vllm-openai:latest" {
		t.Errorf("Image = %q, want the adapter's own default %q unchanged", payload.Image, "vllm/vllm-openai:latest")
	}
}

func TestService_LoadInstance_PermittedBySuperAdmin_NilStartedBy(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{}}
	svc := newTestService(testProfile(), instances, adapters, &fakeDispatcher{connected: true}, &fakeAuditRecorder{})
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	if instances.created[0].StartedBy != nil {
		t.Errorf("StartedBy = %v, want nil (SuperAdmin is not a Users row)", *instances.created[0].StartedBy)
	}
}

func TestService_LoadInstance_NotPermitted(t *testing.T) {
	instances := &fakeInstanceStore{}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, audit)
	actor := rbac.Actor{Tier: db.TierReadOnly, UserID: "user-1"}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("LoadInstance() error = %v, want rbac.ErrNotPermitted", err)
	}
	if len(instances.created) != 0 {
		t.Error("instances.Create was called despite the actor not being permitted")
	}
	if len(dispatch.sent) != 0 {
		t.Error("dispatch.Send was called despite the actor not being permitted")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a refused load")
	}
}

func TestService_LoadInstance_InvalidParams(t *testing.T) {
	svc := newTestService(testProfile(), &fakeInstanceStore{}, &fakeAdapterRegistry{adapter: fakeAdapter{}}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{})
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{})
	if !errors.Is(err, ErrInvalidLoad) {
		t.Errorf("LoadInstance() error = %v, want ErrInvalidLoad", err)
	}
}

func TestService_LoadInstance_ProfileNotFound(t *testing.T) {
	profiles := &fakeProfileLookup{err: db.ErrProfileNotFound}
	svc := NewService(profiles, &fakeNodeLookup{}, &fakeInstanceStore{}, &fakeAdapterRegistry{adapter: fakeAdapter{}}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "missing"})
	if !errors.Is(err, db.ErrProfileNotFound) {
		t.Errorf("LoadInstance() error = %v, want db.ErrProfileNotFound", err)
	}
}

func TestService_LoadInstance_AlreadyRunning(t *testing.T) {
	instances := &fakeInstanceStore{activeResult: &db.RunningInstance{ID: "instance-existing", Status: db.RunningInstanceStatusRunning}}
	dispatch := &fakeDispatcher{connected: true}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, &fakeAuditRecorder{})
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Errorf("LoadInstance() error = %v, want ErrAlreadyRunning", err)
	}
	if len(instances.created) != 0 {
		t.Error("instances.Create was called despite an already-active instance")
	}
	if len(dispatch.sent) != 0 {
		t.Error("dispatch.Send was called despite an already-active instance")
	}
}

func TestService_LoadInstance_TargetNodeOffline(t *testing.T) {
	instances := &fakeInstanceStore{}
	dispatch := &fakeDispatcher{connected: false}
	audit := &fakeAuditRecorder{}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if !errors.Is(err, ErrTargetNodeOffline) {
		t.Errorf("LoadInstance() error = %v, want ErrTargetNodeOffline", err)
	}
	if len(instances.created) != 0 {
		t.Error("instances.Create was called despite an offline target node")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite an offline target node")
	}
}

func TestService_LoadInstance_BuildLaunchSpecFails(t *testing.T) {
	instances := &fakeInstanceStore{}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{specErr: engines.ErrInvalidParams}}
	svc := newTestService(testProfile(), instances, adapters, &fakeDispatcher{connected: true}, &fakeAuditRecorder{})
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err == nil {
		t.Fatal("LoadInstance() succeeded despite a BuildLaunchSpec failure")
	}
	if len(instances.created) != 0 {
		t.Error("instances.Create was called despite a BuildLaunchSpec failure")
	}
}

func TestService_LoadInstance_CreateFails(t *testing.T) {
	instances := &fakeInstanceStore{createErr: errors.New("database unreachable")}
	dispatch := &fakeDispatcher{connected: true}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, &fakeAuditRecorder{})
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err == nil {
		t.Fatal("LoadInstance() succeeded despite a Create failure")
	}
	if len(dispatch.sent) != 0 {
		t.Error("dispatch.Send was called despite a Create failure")
	}
}

func TestService_LoadInstance_DispatchFails(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	dispatch := &fakeDispatcher{connected: true, sendErr: errors.New("connection reset")}
	audit := &fakeAuditRecorder{}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err == nil {
		t.Fatal("LoadInstance() succeeded despite a Send failure")
	}
	if len(instances.created) != 1 {
		t.Error("instances.Create was not called, want the instance to have been persisted before dispatch was attempted")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a Send failure")
	}
	if len(instances.statusCalls) != 1 {
		t.Fatalf("instances.SetStatus called %d times, want 1 to mark the stuck row failed", len(instances.statusCalls))
	}
	call := instances.statusCalls[0]
	if call.id != "instance-1" {
		t.Errorf("SetStatus id = %q, want %q", call.id, "instance-1")
	}
	if call.status != db.RunningInstanceStatusFailed {
		t.Errorf("SetStatus status = %q, want %q", call.status, db.RunningInstanceStatusFailed)
	}
	if call.errMsg == nil || *call.errMsg == "" {
		t.Error("SetStatus errMsg is empty, want the dispatch error recorded")
	}
}

func TestService_LoadInstance_DispatchFails_SetStatusAlsoFails(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1", setStatusErr: errors.New("database unreachable")}
	dispatch := &fakeDispatcher{connected: true, sendErr: errors.New("connection reset")}
	audit := &fakeAuditRecorder{}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err == nil {
		t.Fatal("LoadInstance() succeeded despite a Send failure")
	}
	if !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("LoadInstance() error = %v, want the original dispatch error, not the SetStatus failure", err)
	}
}

func TestService_LoadInstance_AuditFailurePropagates(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{recordErr: errors.New("database unreachable")}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{}}, dispatch, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.LoadInstance(context.Background(), actor, LoadParams{ProfileID: "profile-1"})
	if err == nil {
		t.Fatal("LoadInstance() succeeded despite an audit Record failure")
	}
	if len(dispatch.sent) != 1 {
		t.Error("dispatch.Send was not called, want load_instance dispatched before the audit write was attempted")
	}
}

func runningInstance() *db.RunningInstance {
	return &db.RunningInstance{ID: "instance-1", ProfileID: "profile-1", PrimaryNodeID: "node-1", Status: db.RunningInstanceStatusRunning}
}

func TestService_UnloadInstance_Success(t *testing.T) {
	instances := &fakeInstanceStore{findByIDResult: runningInstance()}
	dispatch := &fakeDispatcher{connected: true}
	audit := &fakeAuditRecorder{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, audit, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	got, err := svc.UnloadInstance(context.Background(), actor, "instance-1")
	if err != nil {
		t.Fatalf("UnloadInstance() error: %v", err)
	}
	if got.Status != db.RunningInstanceStatusStopping {
		t.Errorf("returned Status = %q, want %q", got.Status, db.RunningInstanceStatusStopping)
	}

	if len(instances.statusCalls) != 1 {
		t.Fatalf("instances.SetStatus called %d times, want 1", len(instances.statusCalls))
	}
	if instances.statusCalls[0].status != db.RunningInstanceStatusStopping {
		t.Errorf("SetStatus status = %q, want %q", instances.statusCalls[0].status, db.RunningInstanceStatusStopping)
	}

	if len(dispatch.sent) != 1 {
		t.Fatalf("dispatch.Send called %d times, want 1", len(dispatch.sent))
	}
	if dispatch.sentTo[0] != "node-1" {
		t.Errorf("dispatch.Send nodeID = %q, want %q", dispatch.sentTo[0], "node-1")
	}
	if dispatch.sent[0].Type != agentproto.TypeUnloadInstance {
		t.Errorf("envelope type = %q, want %q", dispatch.sent[0].Type, agentproto.TypeUnloadInstance)
	}
	var payload agentproto.UnloadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode unload_instance payload: %v", err)
	}
	if payload.InstanceID != "instance-1" {
		t.Errorf("InstanceID = %q, want %q", payload.InstanceID, "instance-1")
	}

	if len(audit.calls) != 1 || audit.calls[0].action != "unloaded_model" {
		t.Errorf("audit calls = %+v, want a single unloaded_model call", audit.calls)
	}
}

func TestService_UnloadInstance_DispatchFails(t *testing.T) {
	instances := &fakeInstanceStore{findByIDResult: runningInstance()}
	dispatch := &fakeDispatcher{connected: true, sendErr: errors.New("connection reset")}
	audit := &fakeAuditRecorder{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, audit, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	_, err := svc.UnloadInstance(context.Background(), actor, "instance-1")
	if err == nil {
		t.Fatal("UnloadInstance() succeeded despite a Send failure")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a Send failure")
	}

	if len(instances.statusCalls) != 2 {
		t.Fatalf("instances.SetStatus called %d times, want 2 (stopping, then reverted to running)", len(instances.statusCalls))
	}
	if instances.statusCalls[0].status != db.RunningInstanceStatusStopping {
		t.Errorf("SetStatus[0] status = %q, want %q", instances.statusCalls[0].status, db.RunningInstanceStatusStopping)
	}
	revert := instances.statusCalls[1]
	if revert.status != db.RunningInstanceStatusRunning {
		t.Errorf("SetStatus[1] status = %q, want %q (reverted so the row is retriable)", revert.status, db.RunningInstanceStatusRunning)
	}
	if revert.id != "instance-1" {
		t.Errorf("SetStatus[1] id = %q, want %q", revert.id, "instance-1")
	}
	if revert.errMsg == nil || *revert.errMsg == "" {
		t.Error("SetStatus[1] errMsg is empty, want the dispatch error recorded")
	}
}

func TestService_UnloadInstance_DispatchFails_SetStatusAlsoFails(t *testing.T) {
	instances := &fakeInstanceStore{
		findByIDResult:     runningInstance(),
		setStatusErr:       errors.New("database unreachable"),
		setStatusFailAfter: 1,
	}
	dispatch := &fakeDispatcher{connected: true, sendErr: errors.New("connection reset")}
	audit := &fakeAuditRecorder{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, audit, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}

	_, err := svc.UnloadInstance(context.Background(), actor, "instance-1")
	if err == nil {
		t.Fatal("UnloadInstance() succeeded despite a Send failure")
	}
	if !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("UnloadInstance() error = %v, want the original dispatch error, not the SetStatus failure", err)
	}
}

func TestService_UnloadInstance_NotPermitted(t *testing.T) {
	instances := &fakeInstanceStore{findByIDResult: runningInstance()}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{Tier: db.TierReadOnly, UserID: "user-1"}

	_, err := svc.UnloadInstance(context.Background(), actor, "instance-1")
	if !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("UnloadInstance() error = %v, want rbac.ErrNotPermitted", err)
	}
	if len(instances.statusCalls) != 0 {
		t.Error("instances.SetStatus was called despite the actor not being permitted")
	}
}

func TestService_UnloadInstance_NotFound(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.UnloadInstance(context.Background(), actor, "missing")
	if !errors.Is(err, db.ErrRunningInstanceNotFound) {
		t.Errorf("UnloadInstance() error = %v, want db.ErrRunningInstanceNotFound", err)
	}
}

func TestService_UnloadInstance_NotRunning(t *testing.T) {
	inst := runningInstance()
	inst.Status = db.RunningInstanceStatusStopped
	instances := &fakeInstanceStore{findByIDResult: inst}
	dispatch := &fakeDispatcher{connected: true}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.UnloadInstance(context.Background(), actor, "instance-1")
	if !errors.Is(err, ErrInstanceNotRunning) {
		t.Errorf("UnloadInstance() error = %v, want ErrInstanceNotRunning", err)
	}
	if len(dispatch.sent) != 0 {
		t.Error("dispatch.Send was called despite a non-running instance")
	}
}

func TestService_UnloadInstance_TargetNodeOffline(t *testing.T) {
	instances := &fakeInstanceStore{findByIDResult: runningInstance()}
	dispatch := &fakeDispatcher{connected: false}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.UnloadInstance(context.Background(), actor, "instance-1")
	if !errors.Is(err, ErrTargetNodeOffline) {
		t.Errorf("UnloadInstance() error = %v, want ErrTargetNodeOffline", err)
	}
	if len(instances.statusCalls) != 0 {
		t.Error("instances.SetStatus was called despite an offline target node")
	}
}

func newInstanceResultEnvelope(t *testing.T, result agentproto.InstanceResult) agentproto.Envelope {
	t.Helper()
	env, err := agentproto.NewEnvelope(agentproto.TypeInstanceResult, "", result)
	if err != nil {
		t.Fatalf("build envelope: %v", err)
	}
	return env
}

func TestService_HandleInstanceResult_Running_SetsActualPort(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceResultEnvelope(t, agentproto.InstanceResult{InstanceID: "instance-1", Status: agentproto.InstanceStatusRunning, ActualPort: 8000})
	svc.HandleInstanceResult("node-1", env)

	if len(instances.statusCalls) != 1 {
		t.Fatalf("SetStatus called %d times, want 1", len(instances.statusCalls))
	}
	got := instances.statusCalls[0]
	if got.status != db.RunningInstanceStatusRunning {
		t.Errorf("status = %q, want %q", got.status, db.RunningInstanceStatusRunning)
	}
	if got.actualPort == nil || *got.actualPort != 8000 {
		t.Errorf("actualPort = %v, want 8000", got.actualPort)
	}
}

func TestService_HandleInstanceResult_Failed_SetsErrorMessage(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceResultEnvelope(t, agentproto.InstanceResult{InstanceID: "instance-1", Status: agentproto.InstanceStatusFailed, ErrorMessage: "image pull failed"})
	svc.HandleInstanceResult("node-1", env)

	if len(instances.statusCalls) != 1 {
		t.Fatalf("SetStatus called %d times, want 1", len(instances.statusCalls))
	}
	got := instances.statusCalls[0]
	if got.status != db.RunningInstanceStatusFailed {
		t.Errorf("status = %q, want %q", got.status, db.RunningInstanceStatusFailed)
	}
	if got.errMsg == nil || *got.errMsg != "image pull failed" {
		t.Errorf("errMsg = %v, want %q", got.errMsg, "image pull failed")
	}
	if got.actualPort != nil {
		t.Errorf("actualPort = %v, want nil for a failed load", *got.actualPort)
	}
}

func TestService_HandleInstanceResult_Stopped(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceResultEnvelope(t, agentproto.InstanceResult{InstanceID: "instance-1", Status: agentproto.InstanceStatusStopped})
	svc.HandleInstanceResult("node-1", env)

	if len(instances.statusCalls) != 1 || instances.statusCalls[0].status != db.RunningInstanceStatusStopped {
		t.Errorf("statusCalls = %+v, want a single stopped call", instances.statusCalls)
	}
}

func TestService_HandleInstanceResult_IgnoresOtherMessageTypes(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env, err := agentproto.NewEnvelope(agentproto.TypeHeartbeat, "", agentproto.Heartbeat{})
	if err != nil {
		t.Fatalf("build envelope: %v", err)
	}
	svc.HandleInstanceResult("node-1", env)

	if len(instances.statusCalls) != 0 {
		t.Error("HandleInstanceResult acted on a non-instance_result message type")
	}
}

func TestService_HandleInstanceResult_MalformedPayload_Ignored(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := agentproto.Envelope{Type: agentproto.TypeInstanceResult, Payload: []byte(`{"instance_id": 123}`)}
	svc.HandleInstanceResult("node-1", env)

	if len(instances.statusCalls) != 0 {
		t.Error("HandleInstanceResult acted on a malformed payload")
	}
}

func TestService_HandleInstanceResult_UnknownStatus_Ignored(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceResultEnvelope(t, agentproto.InstanceResult{InstanceID: "instance-1", Status: "unknown_status"})
	svc.HandleInstanceResult("node-1", env)

	if len(instances.statusCalls) != 0 {
		t.Error("HandleInstanceResult acted on an unrecognized status")
	}
}

func newInstanceHealthEnvelope(t *testing.T, health agentproto.InstanceHealth) agentproto.Envelope {
	t.Helper()
	env, err := agentproto.NewEnvelope(agentproto.TypeInstanceHealth, "", health)
	if err != nil {
		t.Fatalf("build envelope: %v", err)
	}
	return env
}

func TestService_HandleInstanceHealth_Healthy_WithDetail(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	checkedAt := time.Now().Truncate(time.Second)
	env := newInstanceHealthEnvelope(t, agentproto.InstanceHealth{
		InstanceID: "instance-1",
		Status:     agentproto.InstanceHealthStatusHealthy,
		CheckedAt:  checkedAt,
		Detail:     map[string]float64{"num_requests_running": 2},
	})
	svc.HandleInstanceHealth("node-1", env)

	if len(instances.healthCalls) != 1 {
		t.Fatalf("UpdateHealth called %d times, want 1", len(instances.healthCalls))
	}
	got := instances.healthCalls[0]
	if got.id != "instance-1" {
		t.Errorf("id = %q, want %q", got.id, "instance-1")
	}
	if got.status != db.InstanceHealthHealthy {
		t.Errorf("status = %q, want %q", got.status, db.InstanceHealthHealthy)
	}
	if !got.checkedAt.Equal(checkedAt) {
		t.Errorf("checkedAt = %v, want %v", got.checkedAt, checkedAt)
	}
	if !strings.Contains(string(got.detail), "num_requests_running") {
		t.Errorf("detail = %s, want it to contain num_requests_running", got.detail)
	}
}

func TestService_HandleInstanceHealth_Unhealthy_NoDetail(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceHealthEnvelope(t, agentproto.InstanceHealth{InstanceID: "instance-1", Status: agentproto.InstanceHealthStatusUnhealthy, CheckedAt: time.Now()})
	svc.HandleInstanceHealth("node-1", env)

	if len(instances.healthCalls) != 1 {
		t.Fatalf("UpdateHealth called %d times, want 1", len(instances.healthCalls))
	}
	got := instances.healthCalls[0]
	if got.status != db.InstanceHealthUnhealthy {
		t.Errorf("status = %q, want %q", got.status, db.InstanceHealthUnhealthy)
	}
	if got.detail != nil {
		t.Errorf("detail = %s, want nil for an unhealthy check with no Detail", got.detail)
	}
}

func TestService_HandleInstanceHealth_Dead_RecordsDeadAndLeavesLifecycleStatusAlone(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceHealthEnvelope(t, agentproto.InstanceHealth{InstanceID: "instance-1", Status: agentproto.InstanceHealthStatusDead, CheckedAt: time.Now()})
	svc.HandleInstanceHealth("node-1", env)

	if len(instances.healthCalls) != 1 {
		t.Fatalf("UpdateHealth called %d times, want 1", len(instances.healthCalls))
	}
	if got := instances.healthCalls[0]; got.status != db.InstanceHealthDead || got.detail != nil {
		t.Errorf("health call = %+v, want status %q and no detail", got, db.InstanceHealthDead)
	}
	// Dead must not move the row out of running: the operator needs to see
	// it and Unload it, and UnloadInstance refuses anything not running.
	if len(instances.statusCalls) != 0 {
		t.Errorf("SetStatus called %d times for a dead report, want 0", len(instances.statusCalls))
	}
}

func TestService_HandleInstanceHealth_IgnoresOtherMessageTypes(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env, err := agentproto.NewEnvelope(agentproto.TypeHeartbeat, "", agentproto.Heartbeat{})
	if err != nil {
		t.Fatalf("build envelope: %v", err)
	}
	svc.HandleInstanceHealth("node-1", env)

	if len(instances.healthCalls) != 0 {
		t.Error("HandleInstanceHealth acted on a non-instance_health message type")
	}
}

func TestService_HandleInstanceHealth_MalformedPayload_Ignored(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := agentproto.Envelope{Type: agentproto.TypeInstanceHealth, Payload: []byte(`{"instance_id": 123}`)}
	svc.HandleInstanceHealth("node-1", env)

	if len(instances.healthCalls) != 0 {
		t.Error("HandleInstanceHealth acted on a malformed payload")
	}
}

func TestService_HandleInstanceHealth_UnknownStatus_Ignored(t *testing.T) {
	instances := &fakeInstanceStore{}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	env := newInstanceHealthEnvelope(t, agentproto.InstanceHealth{InstanceID: "instance-1", Status: "unknown_status"})
	svc.HandleInstanceHealth("node-1", env)

	if len(instances.healthCalls) != 0 {
		t.Error("HandleInstanceHealth acted on an unrecognized status")
	}
}

func TestService_ReconcileNode_DispatchesCheckInstancePerRunningRow(t *testing.T) {
	instances := &fakeInstanceStore{runningByNodeResult: []*db.RunningInstance{
		{ID: "instance-1", Status: db.RunningInstanceStatusRunning},
		{ID: "instance-2", Status: db.RunningInstanceStatusRunning},
	}}
	dispatch := &fakeDispatcher{connected: true}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	svc.ReconcileNode(context.Background(), "node-1")

	if len(instances.runningByNodeCalls) != 1 || instances.runningByNodeCalls[0] != "node-1" {
		t.Fatalf("ListRunningByNode calls = %v, want [node-1]", instances.runningByNodeCalls)
	}
	if len(dispatch.sent) != 2 {
		t.Fatalf("dispatch.Send called %d times, want 2", len(dispatch.sent))
	}
	var gotIDs []string
	for i, env := range dispatch.sent {
		if dispatch.sentTo[i] != "node-1" {
			t.Errorf("dispatch.Send[%d] nodeID = %q, want %q", i, dispatch.sentTo[i], "node-1")
		}
		if env.Type != agentproto.TypeCheckInstance {
			t.Errorf("dispatch.Send[%d] envelope type = %q, want %q", i, env.Type, agentproto.TypeCheckInstance)
		}
		var payload agentproto.CheckInstance
		if err := env.DecodePayload(&payload); err != nil {
			t.Fatalf("decode check_instance payload: %v", err)
		}
		gotIDs = append(gotIDs, payload.InstanceID)
	}
	if !contains(gotIDs, "instance-1") || !contains(gotIDs, "instance-2") {
		t.Errorf("dispatched instance IDs = %v, want both instance-1 and instance-2", gotIDs)
	}
}

func decodeCheckInstances(t *testing.T, d *fakeDispatcher) map[string]agentproto.CheckInstance {
	t.Helper()
	out := map[string]agentproto.CheckInstance{}
	for _, env := range d.sent {
		var p agentproto.CheckInstance
		if err := env.DecodePayload(&p); err != nil {
			t.Fatalf("decode check_instance payload: %v", err)
		}
		out[p.InstanceID] = p
	}
	return out
}

// The agent loses its in-memory tracking when it restarts, so the sweep
// carries what it needs to resume health reporting.
func TestService_ReconcileNode_CarriesPortAndEngineType(t *testing.T) {
	port := 8001
	instances := &fakeInstanceStore{runningByNodeResult: []*db.RunningInstance{
		{ID: "instance-1", ProfileID: "profile-1", Status: db.RunningInstanceStatusRunning, ActualPort: &port},
	}}
	dispatch := &fakeDispatcher{connected: true}
	profiles := &fakeProfileLookup{profile: &db.Profile{ID: "profile-1", EngineType: db.ProfileEngineVLLM}}
	svc := NewService(profiles, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	svc.ReconcileNode(context.Background(), "node-1")

	got := decodeCheckInstances(t, dispatch)["instance-1"]
	if got.Port != 8001 || got.EngineType != "vllm" {
		t.Errorf("check_instance = %+v, want port 8001 and engine vllm", got)
	}
}

// Resuming health reporting is a bonus on top of the liveness check, so
// failing to look up the engine type must not stop the check itself.
func TestService_ReconcileNode_ProfileLookupFails_StillChecksLiveness(t *testing.T) {
	port := 8001
	instances := &fakeInstanceStore{runningByNodeResult: []*db.RunningInstance{
		{ID: "instance-1", ProfileID: "profile-1", Status: db.RunningInstanceStatusRunning, ActualPort: &port},
	}}
	dispatch := &fakeDispatcher{connected: true}
	svc := NewService(&fakeProfileLookup{err: errors.New("db down")}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	svc.ReconcileNode(context.Background(), "node-1")

	got, ok := decodeCheckInstances(t, dispatch)["instance-1"]
	if !ok {
		t.Fatal("no check_instance sent when the profile lookup failed")
	}
	if got.EngineType != "" || got.Port != 8001 {
		t.Errorf("check_instance = %+v, want port 8001 and no engine type", got)
	}
}

func TestService_ReconcileNode_NoRecordedPort_SendsNone(t *testing.T) {
	instances := &fakeInstanceStore{runningByNodeResult: []*db.RunningInstance{
		{ID: "instance-1", ProfileID: "profile-1", Status: db.RunningInstanceStatusRunning},
	}}
	dispatch := &fakeDispatcher{connected: true}
	profiles := &fakeProfileLookup{profile: &db.Profile{EngineType: db.ProfileEngineLlamaCPP}}
	svc := NewService(profiles, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	svc.ReconcileNode(context.Background(), "node-1")

	if got := decodeCheckInstances(t, dispatch)["instance-1"]; got.Port != 0 || got.EngineType != "llamacpp" {
		t.Errorf("check_instance = %+v, want port 0 and engine llamacpp", got)
	}
}

func TestService_ReconcileNode_NoneRunning_NoDispatch(t *testing.T) {
	instances := &fakeInstanceStore{runningByNodeResult: nil}
	dispatch := &fakeDispatcher{connected: true}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	svc.ReconcileNode(context.Background(), "node-1")

	if len(dispatch.sent) != 0 {
		t.Errorf("dispatch.Send called %d times, want 0 for a node with nothing running", len(dispatch.sent))
	}
}

func TestService_ReconcileNode_ListError_NoDispatch(t *testing.T) {
	instances := &fakeInstanceStore{runningByNodeErr: errors.New("database unreachable")}
	dispatch := &fakeDispatcher{connected: true}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	svc.ReconcileNode(context.Background(), "node-1")

	if len(dispatch.sent) != 0 {
		t.Error("dispatch.Send was called despite a ListRunningByNode failure")
	}
}

func TestService_ReconcileNode_DispatchFailure_ContinuesToNextInstance(t *testing.T) {
	instances := &fakeInstanceStore{runningByNodeResult: []*db.RunningInstance{
		{ID: "instance-1", Status: db.RunningInstanceStatusRunning},
		{ID: "instance-2", Status: db.RunningInstanceStatusRunning},
	}}
	dispatch := &fakeDispatcher{connected: true, sendErr: errors.New("connection reset")}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, dispatch, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	// Must not panic or stop early despite every Send failing.
	svc.ReconcileNode(context.Background(), "node-1")
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

func TestService_ListInstances(t *testing.T) {
	want := []*db.RunningInstance{{ID: "instance-1"}, {ID: "instance-2"}}
	instances := &fakeInstanceStore{listResult: want}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	got, err := svc.ListInstances(context.Background())
	if err != nil {
		t.Fatalf("ListInstances() error: %v", err)
	}
	if len(got) != 2 || got[0].ID != "instance-1" || got[1].ID != "instance-2" {
		t.Errorf("ListInstances() = %+v, want %+v", got, want)
	}
}

func TestService_ListInstances_StoreError(t *testing.T) {
	instances := &fakeInstanceStore{listErr: errors.New("database unreachable")}
	svc := NewService(&fakeProfileLookup{}, &fakeNodeLookup{}, instances, &fakeAdapterRegistry{}, &fakeDispatcher{}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, testLogger())

	if _, err := svc.ListInstances(context.Background()); err == nil {
		t.Fatal("ListInstances() succeeded despite a store failure")
	}
}

func TestService_LoadInstance_ProfileIDReachesEnvelope(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"}
	dispatch := &fakeDispatcher{connected: true}
	svc := newTestService(testProfile(), instances, &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}, dispatch, &fakeAuditRecorder{})

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if payload.ProfileID != "profile-1" {
		t.Errorf("ProfileID = %q, want the profile's id so the agent can replace its older containers", payload.ProfileID)
	}
}

func TestService_LoadInstance_ContainerNameReachesEnvelope(t *testing.T) {
	start := time.Date(2026, 10, 8, 10, 4, 59, 0, time.UTC)
	instances := &fakeInstanceStore{nextID: "instance-1", startedAt: start}
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	profile := testProfile()
	profile.Name = "team/Qwen3-8B:fp8"
	svc := newTestService(profile, instances, adapters, dispatch, &fakeAuditRecorder{})

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatalf("decode load_instance payload: %v", err)
	}
	if want := "sparky-team-Qwen3-8B-fp8-20261008-100459"; payload.ContainerName != want {
		t.Errorf("ContainerName = %q, want %q (profile name + the instance's started_at in UTC)", payload.ContainerName, want)
	}
}

func TestService_LoadInstance_ContainerNameFallsBackToNowWhenStartedAtUnset(t *testing.T) {
	instances := &fakeInstanceStore{nextID: "instance-1"} // zero started_at
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{spec: engines.LaunchSpec{}}}
	dispatch := &fakeDispatcher{connected: true}
	svc := newTestService(testProfile(), instances, adapters, dispatch, &fakeAuditRecorder{})

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	var payload agentproto.LoadInstance
	if err := dispatch.sent[0].DecodePayload(&payload); err != nil {
		t.Fatal(err)
	}
	if !validContainerName.MatchString(payload.ContainerName) || strings.Contains(payload.ContainerName, "00010101") {
		t.Errorf("ContainerName = %q, want a valid name stamped with the current time, not the zero time", payload.ContainerName)
	}
}

// recordingAdapter is an engines.Adapter that remembers the served model
// name it was asked to build a launch spec for.
type recordingAdapter struct {
	servedNames []string
}

func (*recordingAdapter) RequiresFullGPUResidency() bool       { return true }
func (*recordingAdapter) DefaultImage() string                 { return "fake-default-image" }
func (*recordingAdapter) ValidateParams(json.RawMessage) error { return nil }
func (r *recordingAdapter) BuildLaunchSpec(_ json.RawMessage, served string) (engines.LaunchSpec, error) {
	r.servedNames = append(r.servedNames, served)
	return engines.LaunchSpec{Image: "img"}, nil
}

func TestService_LoadInstance_PassesTheProfileNameAsTheServedModelName(t *testing.T) {
	adapter := &recordingAdapter{}
	profile := testProfile()
	profile.Name = "team/Qwen3-8B:fp8"
	svc := newTestService(profile, &fakeInstanceStore{nextID: "instance-1"}, &fakeAdapterRegistry{adapter: adapter}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{})

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	if len(adapter.servedNames) != 1 || adapter.servedNames[0] != "team/Qwen3-8B:fp8" {
		t.Errorf("served model names given to the adapter = %q, want [%q] (the profile name, exactly)", adapter.servedNames, "team/Qwen3-8B:fp8")
	}
}

// A profile saved before names were held to engines.ValidModelID may carry
// one that breaks the rule; it stays in the database but cannot be launched
// until renamed.
func TestService_LoadInstance_RefusesALegacyProfileNameThatIsNotAValidModelID(t *testing.T) {
	for _, name := range []string{"-fast", "Qwen3 8B (FP8)", "a,b", "caf\u00e9", "x/", strings.Repeat("a", 65)} {
		t.Run(name, func(t *testing.T) {
			adapter := &recordingAdapter{}
			instances := &fakeInstanceStore{nextID: "instance-1"}
			dispatch := &fakeDispatcher{connected: true}
			profile := testProfile()
			profile.Name = name
			svc := newTestService(profile, instances, &fakeAdapterRegistry{adapter: adapter}, dispatch, &fakeAuditRecorder{})

			_, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"})
			if !errors.Is(err, ErrInvalidLoad) || !strings.Contains(err.Error(), "rename the profile") {
				t.Fatalf("err = %v, want ErrInvalidLoad with a message telling the operator to rename the profile", err)
			}
			if len(instances.created) != 0 || len(dispatch.sent) != 0 || len(adapter.servedNames) != 0 {
				t.Errorf("a refused launch must leave nothing behind: created=%d sent=%d built=%d", len(instances.created), len(dispatch.sent), len(adapter.servedNames))
			}
		})
	}
}

func TestService_LoadInstance_LogsWhenServedModelNameParamIsIgnored(t *testing.T) {
	var buf bytes.Buffer
	profile := testProfile()
	profile.Name = "my-profile"
	profile.EngineParams = json.RawMessage(`{"max_model_len":4096,"served_model_name":"old-name"}`)
	svc := NewService(&fakeProfileLookup{profile: profile}, &fakeNodeLookup{}, &fakeInstanceStore{nextID: "instance-1"}, &fakeAdapterRegistry{adapter: &recordingAdapter{}}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, log.New(&buf, "", 0))

	if _, err := svc.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatalf("LoadInstance() error: %v", err)
	}
	if !strings.Contains(buf.String(), "served_model_name") || !strings.Contains(buf.String(), "my-profile") {
		t.Errorf("log = %q, want a note that served_model_name was ignored for the profile", buf.String())
	}

	// And no noise when the key is absent.
	buf.Reset()
	profile.EngineParams = json.RawMessage(`{"max_model_len":4096}`)
	svc2 := NewService(&fakeProfileLookup{profile: profile}, &fakeNodeLookup{}, &fakeInstanceStore{nextID: "instance-2"}, &fakeAdapterRegistry{adapter: &recordingAdapter{}}, &fakeDispatcher{connected: true}, &fakeAuditRecorder{}, &fakeAlertRaiser{}, log.New(&buf, "", 0))
	if _, err := svc2.LoadInstance(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "dev-1"}, LoadParams{ProfileID: "profile-1"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "served_model_name") {
		t.Errorf("unexpected log without the key: %q", buf.String())
	}
}

func TestParamsHaveKey(t *testing.T) {
	for _, tc := range []struct {
		params string
		want   bool
	}{
		{`{"served_model_name":"x"}`, true},
		{`{"a":1,"served_model_name":null}`, true},
		{`{"a":1}`, false},
		{`{}`, false},
		{``, false},
		{`not json`, false},
		{`[1,2]`, false},
	} {
		if got := paramsHaveKey(json.RawMessage(tc.params), "served_model_name"); got != tc.want {
			t.Errorf("paramsHaveKey(%q) = %v, want %v", tc.params, got, tc.want)
		}
	}
}
