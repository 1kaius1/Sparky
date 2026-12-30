// SPDX-License-Identifier: AGPL-3.0-or-later

package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/engines"
	"github.com/1kaius1/Sparky/internal/rbac"
)

// fakeProfileStore implements profileStore for tests without a real
// Postgres - same pattern as internal/nodes' fakeNodeStore.
type fakeProfileStore struct {
	createErr error
	updateErr error
	deleteErr error
	nextID    string

	created    []*db.Profile
	updated    []*db.Profile
	deletedIDs []string

	listResult []*db.Profile
	listErr    error

	findResult *db.Profile
	findErr    error
}

func (f *fakeProfileStore) List(_ context.Context) ([]*db.Profile, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResult, nil
}

func (f *fakeProfileStore) Create(_ context.Context, name, modelRef string, engineType db.ProfileEngineType, engineParams, env, containerOptions json.RawMessage, requiresFullGPUResidency bool, requiredMemoryGB *float64, engineVersion *string, quantization string, format db.ModelFormat, image *string, targetNodeID string, port int, createdBy *string) (*db.Profile, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	id := f.nextID
	if id == "" {
		id = "profile-1"
	}
	p := &db.Profile{
		ID: id, Name: name, ModelRef: modelRef, EngineType: engineType, EngineParams: engineParams, Env: env, ContainerOptions: containerOptions,
		RequiresFullGPUResidency: requiresFullGPUResidency, RequiredMemoryGB: requiredMemoryGB, EngineVersion: engineVersion, Quantization: quantization, Format: format, Image: image,
		Topology: db.ProfileTopologySingleNode, TargetNodeID: &targetNodeID, Port: port, CreatedBy: createdBy,
	}
	f.created = append(f.created, p)
	return p, nil
}

func (f *fakeProfileStore) Update(_ context.Context, id, name, modelRef string, engineType db.ProfileEngineType, engineParams, env, containerOptions json.RawMessage, requiresFullGPUResidency bool, requiredMemoryGB *float64, engineVersion *string, quantization string, format db.ModelFormat, image *string, targetNodeID string, port int, updatedBy *string) (*db.Profile, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	p := &db.Profile{
		ID: id, Name: name, ModelRef: modelRef, EngineType: engineType, EngineParams: engineParams, Env: env, ContainerOptions: containerOptions,
		RequiresFullGPUResidency: requiresFullGPUResidency, RequiredMemoryGB: requiredMemoryGB, EngineVersion: engineVersion, Quantization: quantization, Format: format, Image: image,
		Topology: db.ProfileTopologySingleNode, TargetNodeID: &targetNodeID, Port: port, UpdatedBy: updatedBy,
	}
	f.updated = append(f.updated, p)
	return p, nil
}

func (f *fakeProfileStore) Delete(_ context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedIDs = append(f.deletedIDs, id)
	return nil
}

func (f *fakeProfileStore) FindByID(_ context.Context, id string) (*db.Profile, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.findResult, nil
}

// fakeNodeLookup implements nodeLookup.
type fakeNodeLookup struct {
	node    *db.Node
	findErr error
}

func (f *fakeNodeLookup) FindByID(_ context.Context, id string) (*db.Node, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.node == nil {
		return nil, db.ErrNodeNotFound
	}
	return f.node, nil
}

// fakeInventoryLookup implements inventoryLookup.
type fakeInventoryLookup struct {
	entry   *db.NodeModelInventory
	findErr error
}

func (f *fakeInventoryLookup) Get(_ context.Context, _, _, _ string, _ db.ModelFormat) (*db.NodeModelInventory, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.entry == nil {
		return nil, db.ErrNodeModelInventoryNotFound
	}
	return f.entry, nil
}

// fakeOverrideStore implements overrideStore for tests - same pattern as
// internal/transfers' own fakeOverrideStore.
type fakeOverrideStore struct {
	granted bool
	getErr  error
	calls   int
}

func (f *fakeOverrideStore) Get(_ context.Context, userID string, capability db.Capability) (*db.PermissionOverride, error) {
	f.calls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	if !f.granted {
		return nil, db.ErrPermissionOverrideNotFound
	}
	return &db.PermissionOverride{UserID: userID, Capability: capability}, nil
}

// fakeAdapter implements engines.Adapter.
type fakeAdapter struct {
	requiresFullGPU bool
	validateErr     error
	defaultImage    string
}

func (f fakeAdapter) RequiresFullGPUResidency() bool { return f.requiresFullGPU }
func (f fakeAdapter) DefaultImage() string {
	if f.defaultImage == "" {
		return "fake-default-image"
	}
	return f.defaultImage
}
func (f fakeAdapter) ValidateParams(json.RawMessage) error { return f.validateErr }
func (f fakeAdapter) BuildLaunchSpec(json.RawMessage, string) (engines.LaunchSpec, error) {
	return engines.LaunchSpec{}, nil
}

// fakeAdapterRegistry implements adapterRegistry.
type fakeAdapterRegistry struct {
	adapter engines.Adapter
	err     error
}

func (f *fakeAdapterRegistry) Adapter(_ db.ProfileEngineType) (engines.Adapter, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.adapter, nil
}

type auditCall struct {
	actorID            *string
	isSuperAdminAction bool
	action             string
	objectType         string
	objectID           string
	detail             map[string]any
}

// fakeAuditRecorder implements auditRecorder.
type fakeAuditRecorder struct {
	recordErr error
	calls     []auditCall
}

func (f *fakeAuditRecorder) Record(_ context.Context, actorID *string, isSuperAdminAction bool, action, objectType, objectID string, detail map[string]any) error {
	if f.recordErr != nil {
		return f.recordErr
	}
	f.calls = append(f.calls, auditCall{actorID, isSuperAdminAction, action, objectType, objectID, detail})
	return nil
}

func testDeps() (*fakeProfileStore, *fakeNodeLookup, *fakeInventoryLookup, *fakeAdapterRegistry, *fakeAuditRecorder) {
	return &fakeProfileStore{nextID: "profile-1"},
		&fakeNodeLookup{node: &db.Node{ID: "node-1", Name: "spark-1"}},
		&fakeInventoryLookup{entry: &db.NodeModelInventory{
			NodeID: "node-1", ModelRef: "Qwen/Qwen2.5-0.5B-Instruct", Quantization: "", Format: db.ModelFormatSafetensors,
			Status: db.InventoryStatusPresent,
		}},
		&fakeAdapterRegistry{adapter: fakeAdapter{requiresFullGPU: true}},
		&fakeAuditRecorder{}
}

func TestService_CreateProfile_PermittedByPowerDev(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	p, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if p.ID != "profile-1" {
		t.Errorf("ID = %q, want %q", p.ID, "profile-1")
	}
	if !p.RequiresFullGPUResidency {
		t.Error("RequiresFullGPUResidency = false, want true (from the fake adapter)")
	}
	if len(store.created) != 1 {
		t.Fatalf("profileStore.Create called %d times, want 1", len(store.created))
	}
	if store.created[0].CreatedBy == nil || *store.created[0].CreatedBy != "pd-1" {
		t.Errorf("CreatedBy = %v, want %q", store.created[0].CreatedBy, "pd-1")
	}

	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	got := audit.calls[0]
	if got.action != "created_profile" || got.objectType != "model_profile" || got.objectID != "profile-1" {
		t.Errorf("audit call = %+v, want action=created_profile objectType=model_profile objectID=profile-1", got)
	}
}

func TestService_CreateProfile_EnvAndContainerOptions_StoredNormalizedAndAuditedWithoutValues(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	fields := validFields()
	fields.Env = json.RawMessage(`{ "HF_TOKEN" : "hf_secret_value", "A":"1" }`)
	fields.ContainerOptions = json.RawMessage(`{"shm_size_gb":16,"ipc_mode":"host","network_mode":"host"}`)

	p, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if string(p.Env) != `{"A":"1","HF_TOKEN":"hf_secret_value"}` {
		t.Errorf("Env = %s, want the normalized object", p.Env)
	}
	if !strings.Contains(string(p.ContainerOptions), `"shm_size_gb":16`) {
		t.Errorf("ContainerOptions = %s, want shm_size_gb 16", p.ContainerOptions)
	}

	detail := audit.calls[0].detail
	names, _ := detail["env_vars"].([]string)
	if len(names) != 2 || names[0] != "A" || names[1] != "HF_TOKEN" {
		t.Errorf("audit env_vars = %v, want the sorted names", detail["env_vars"])
	}
	// A value can be a credential and audit entries are forwarded off the
	// server; only the names may be recorded.
	if b, _ := json.Marshal(detail); strings.Contains(string(b), "hf_secret_value") {
		t.Errorf("audit detail contains an environment variable's value: %s", b)
	}
}

func TestService_CreateProfile_NoEnvOrContainerOptions_StoresEmptyObjects(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	p, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, CreateParams{Fields: validFields()})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if string(p.Env) != `{}` || string(p.ContainerOptions) != `{}` {
		t.Errorf("Env = %s, ContainerOptions = %s, want {} for both (the columns are NOT NULL)", p.Env, p.ContainerOptions)
	}
	if _, ok := audit.calls[0].detail["env_vars"]; ok {
		t.Errorf("audit detail has env_vars for a profile with none")
	}
}

func TestService_CreateProfile_InvalidEnvOrContainerOptions(t *testing.T) {
	tests := map[string]func(*Fields){
		"env name with equals":   func(f *Fields) { f.Env = json.RawMessage(`{"A=B":"1"}`) },
		"env value not text":     func(f *Fields) { f.Env = json.RawMessage(`{"A":1}`) },
		"unknown container key":  func(f *Fields) { f.ContainerOptions = json.RawMessage(`{"shm":4}`) },
		"bad network mode":       func(f *Fields) { f.ContainerOptions = json.RawMessage(`{"network_mode":"none"}`) },
		"relative mount (Admin)": func(f *Fields) { f.ContainerOptions = json.RawMessage(`{"mounts":[{"source":"x","target":"/y"}]}`) },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			store, nodes, inventory, adapters, audit := testDeps()
			svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
			fields := validFields()
			mutate(&fields)

			_, err := svc.CreateProfile(context.Background(), rbac.Actor{IsSuperAdmin: true}, CreateParams{Fields: fields})
			if !errors.Is(err, ErrInvalidProfile) {
				t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
			}
			if len(store.created) != 0 {
				t.Error("profileStore.Create was called for invalid options")
			}
		})
	}
}

func TestService_CreateProfile_HostLevelContainerOptions_AdminOnly(t *testing.T) {
	hostLevel := json.RawMessage(`{"privileged":true,"mounts":[{"source":"/data","target":"/data"}]}`)

	tests := map[string]struct {
		actor   rbac.Actor
		allowed bool
	}{
		"power_dev":  {rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, false},
		"admin":      {rbac.Actor{Tier: db.TierAdmin, UserID: "a-1"}, true},
		"superadmin": {rbac.Actor{IsSuperAdmin: true}, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			store, nodes, inventory, adapters, audit := testDeps()
			svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
			fields := validFields()
			fields.ContainerOptions = hostLevel

			_, err := svc.CreateProfile(context.Background(), tt.actor, CreateParams{Fields: fields})
			if tt.allowed && err != nil {
				t.Fatalf("CreateProfile() error: %v", err)
			}
			if !tt.allowed {
				if !errors.Is(err, ErrInvalidProfile) || !strings.Contains(err.Error(), "only an Admin") {
					t.Errorf("CreateProfile() error = %v, want an ErrInvalidProfile saying only an Admin can", err)
				}
				if len(store.created) != 0 {
					t.Error("profileStore.Create was called despite a host-level option from a PowerDev")
				}
			}
		})
	}
}

func TestService_CreateProfile_PowerDevMayStillSetContainerLevelOptions(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	fields := validFields()
	fields.ContainerOptions = json.RawMessage(`{"shm_size_gb":8,"ipc_mode":"host","network_mode":"host","entrypoint":["vllm","serve"],"memory_gb":96,"cpus":8,"init":true,"add_hosts":["a:10.0.0.1"],"tmpfs":["/tmp/x"]}`)

	if _, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, CreateParams{Fields: fields}); err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
}

func TestService_UpdateProfile_PowerDevEditKeepsAdminHostLevelOptions(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findResult = &db.Profile{
		ID:               "profile-1",
		ContainerOptions: json.RawMessage(`{"shm_size_gb":4,"privileged":true,"cap_add":["IPC_LOCK"]}`),
	}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	// The PowerDev's form carries no host-level fields at all; they change
	// only the shared memory size.
	fields := validFields()
	fields.ContainerOptions = json.RawMessage(`{"shm_size_gb":32}`)

	p, err := svc.UpdateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, UpdateParams{ID: "profile-1", Fields: fields})
	if err != nil {
		t.Fatalf("UpdateProfile() error: %v", err)
	}
	got := string(p.ContainerOptions)
	if !strings.Contains(got, `"shm_size_gb":32`) {
		t.Errorf("ContainerOptions = %s, want the new shm size", got)
	}
	if !strings.Contains(got, `"privileged":true`) || !strings.Contains(got, `"cap_add":["IPC_LOCK"]`) {
		t.Errorf("ContainerOptions = %s, want the Admin's privileged and cap_add kept", got)
	}
}

func TestService_UpdateProfile_PowerDevCannotChangeHostLevelOptions(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findResult = &db.Profile{ID: "profile-1", ContainerOptions: json.RawMessage(`{"privileged":true}`)}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	fields := validFields()
	fields.ContainerOptions = json.RawMessage(`{"privileged":true,"devices":["/dev/nvidia0"]}`)

	_, err := svc.UpdateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, UpdateParams{ID: "profile-1", Fields: fields})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("UpdateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.updated) != 0 {
		t.Error("profileStore.Update was called despite a changed host-level option from a PowerDev")
	}
}

func TestService_UpdateProfile_AdminCanClearHostLevelOptions(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findResult = &db.Profile{ID: "profile-1", ContainerOptions: json.RawMessage(`{"privileged":true}`)}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	p, err := svc.UpdateProfile(context.Background(), rbac.Actor{Tier: db.TierAdmin, UserID: "a-1"}, UpdateParams{ID: "profile-1", Fields: validFields()})
	if err != nil {
		t.Fatalf("UpdateProfile() error: %v", err)
	}
	if string(p.ContainerOptions) != `{}` {
		t.Errorf("ContainerOptions = %s, want {} once an Admin cleared them", p.ContainerOptions)
	}
}

func TestService_CreateProfile_Image_PowerDevWithoutGrant_SubmittedImageRejected(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	overrides := &fakeOverrideStore{}
	svc := NewService(store, nodes, inventory, adapters, overrides, audit)

	custom := "nvcr.io/nvidia/vllm:latest"
	fields := validFields()
	fields.Image = &custom

	_, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, CreateParams{Fields: fields})
	if !errors.Is(err, ErrInvalidProfile) || !strings.Contains(err.Error(), "manage_profile_image") {
		t.Errorf("CreateProfile() error = %v, want an ErrInvalidProfile naming manage_profile_image", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite an ungranted PowerDev's custom image")
	}
}

func TestService_CreateProfile_Image_PowerDevWithoutGrant_EmptyImageFallsBackSilently(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	p, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, CreateParams{Fields: validFields()})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if p.Image != nil {
		t.Errorf("Image = %v, want nil (falls back to the engine's default)", p.Image)
	}
}

func TestService_CreateProfile_Image_GrantedPowerDevMaySetCustom(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	overrides := &fakeOverrideStore{granted: true}
	svc := NewService(store, nodes, inventory, adapters, overrides, audit)

	custom := "nvcr.io/nvidia/vllm:latest"
	fields := validFields()
	fields.Image = &custom

	p, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, CreateParams{Fields: fields})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if p.Image == nil || *p.Image != custom {
		t.Errorf("Image = %v, want %q", p.Image, custom)
	}
	if overrides.calls != 1 {
		t.Errorf("overrideStore.Get called %d times, want 1", overrides.calls)
	}
}

func TestService_CreateProfile_Image_AdminMaySetCustomWithoutGrant(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	overrides := &fakeOverrideStore{}
	svc := NewService(store, nodes, inventory, adapters, overrides, audit)

	custom := "nvcr.io/nvidia/vllm:latest"
	fields := validFields()
	fields.Image = &custom

	p, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierAdmin, UserID: "a-1"}, CreateParams{Fields: fields})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if p.Image == nil || *p.Image != custom {
		t.Errorf("Image = %v, want %q", p.Image, custom)
	}
	if overrides.calls != 0 {
		t.Errorf("overrideStore.Get called %d times, want 0 for an Admin actor", overrides.calls)
	}
}

func TestService_CreateProfile_Image_OverrideLookupFailure_PropagatesError(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	wantErr := errors.New("db unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{getErr: wantErr}, audit)

	_, err := svc.CreateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, CreateParams{Fields: validFields()})
	if err == nil || !strings.Contains(err.Error(), wantErr.Error()) {
		t.Errorf("CreateProfile() error = %v, want it to wrap %v", err, wantErr)
	}
	if errors.Is(err, ErrInvalidProfile) {
		t.Error("an override-lookup failure must be a real error, not an ErrInvalidProfile (which would read as a bad request, not an infra failure)")
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite an override-lookup failure")
	}
}

func TestService_UpdateProfile_Image_PowerDevWithoutGrant_LeavesExistingCustomImageUnchanged(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	existing := "nvcr.io/nvidia/vllm:latest"
	store.findResult = &db.Profile{ID: "profile-1", Image: &existing}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	// The PowerDev's form carries no image at all - the field was rendered
	// disabled, so nothing was posted for it, same as a host-level option.
	p, err := svc.UpdateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, UpdateParams{ID: "profile-1", Fields: validFields()})
	if err != nil {
		t.Fatalf("UpdateProfile() error: %v", err)
	}
	if p.Image == nil || *p.Image != existing {
		t.Errorf("Image = %v, want the existing %q kept unchanged", p.Image, existing)
	}
}

func TestService_UpdateProfile_Image_PowerDevWithoutGrant_CannotChangeExistingCustomImage(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	existing := "nvcr.io/nvidia/vllm:latest"
	store.findResult = &db.Profile{ID: "profile-1", Image: &existing}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	tampered := "something-else:latest"
	fields := validFields()
	fields.Image = &tampered

	_, err := svc.UpdateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, UpdateParams{ID: "profile-1", Fields: fields})
	if !errors.Is(err, ErrInvalidProfile) || !strings.Contains(err.Error(), "manage_profile_image") {
		t.Errorf("UpdateProfile() error = %v, want an ErrInvalidProfile naming manage_profile_image", err)
	}
	if len(store.updated) != 0 {
		t.Error("profileStore.Update was called despite an ungranted PowerDev's changed image")
	}
}

func TestService_CanSetProfileImage(t *testing.T) {
	tests := map[string]struct {
		actor   rbac.Actor
		granted bool
		want    bool
	}{
		"power_dev without grant": {rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, false, false},
		"power_dev with grant":    {rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, true, true},
		"admin":                   {rbac.Actor{Tier: db.TierAdmin, UserID: "a-1"}, false, true},
		"superadmin":              {rbac.Actor{IsSuperAdmin: true}, false, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			store, nodes, inventory, adapters, audit := testDeps()
			svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{granted: tt.granted}, audit)

			got, err := svc.CanSetProfileImage(context.Background(), tt.actor)
			if err != nil {
				t.Fatalf("CanSetProfileImage() error: %v", err)
			}
			if got != tt.want {
				t.Errorf("CanSetProfileImage() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_DefaultImageFor(t *testing.T) {
	store, nodes, inventory, _, audit := testDeps()
	adapters := &fakeAdapterRegistry{adapter: fakeAdapter{defaultImage: "vllm/vllm-openai:latest"}}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	got, err := svc.DefaultImageFor(db.ProfileEngineVLLM)
	if err != nil {
		t.Fatalf("DefaultImageFor() error: %v", err)
	}
	if got != "vllm/vllm-openai:latest" {
		t.Errorf("DefaultImageFor() = %q, want %q", got, "vllm/vllm-openai:latest")
	}
}

func TestService_DefaultImageFor_UnknownEngineType(t *testing.T) {
	store, nodes, inventory, _, audit := testDeps()
	adapters := &fakeAdapterRegistry{err: engines.ErrUnknownEngineType}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	if _, err := svc.DefaultImageFor(db.ProfileEngineAphrodite); !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("DefaultImageFor() error = %v, want ErrInvalidProfile", err)
	}
}

func TestService_UpdateProfile_UnknownProfile(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findErr = db.ErrProfileNotFound
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	_, err := svc.UpdateProfile(context.Background(), rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, UpdateParams{ID: "nope", Fields: validFields()})
	if !errors.Is(err, db.ErrProfileNotFound) {
		t.Errorf("UpdateProfile() error = %v, want db.ErrProfileNotFound", err)
	}
}

func TestService_CreateProfile_BareMetalNode_RefusesContainerOptionsButAllowsEnv(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	nodes.node.RuntimeBackend = db.RuntimeBackendBareMetal
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	withOptions := validFields()
	withOptions.ContainerOptions = json.RawMessage(`{"shm_size_gb":8}`)
	if _, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: withOptions}); !errors.Is(err, ErrInvalidProfile) || !strings.Contains(err.Error(), "bare-metal") {
		t.Errorf("CreateProfile() with container options on bare-metal: error = %v, want an ErrInvalidProfile naming bare-metal", err)
	}

	withEnv := validFields()
	withEnv.Env = json.RawMessage(`{"CUDA_VISIBLE_DEVICES":"0"}`)
	if _, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: withEnv}); err != nil {
		t.Errorf("CreateProfile() with only env on bare-metal: error = %v, want nil", err)
	}
}

// TestService_CreateProfile_UnifiedMemoryNode_RefusesMemoryGBAboveAvailable
// confirms a target node's unified-memory reservation caps container
// options' memory_gb at save time - SCHEMA.md Nodes' memory_reserved_gb.
// Launch-time re-enforcement (internal/lifecycle.Service.LoadInstance) is
// a separate concern, since the node's reservation can change after a
// profile is saved - this test is only about the save-time check.
func TestService_CreateProfile_UnifiedMemoryNode_RefusesMemoryGBAboveAvailable(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	nodes.node.IsUnifiedMemory = true
	nodes.node.GPUMemoryGB = 128
	nodes.node.MemoryReservedGB = 16
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	tooMuch := validFields()
	tooMuch.ContainerOptions = json.RawMessage(`{"memory_gb":120}`)
	if _, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: tooMuch}); !errors.Is(err, ErrInvalidProfile) || !strings.Contains(err.Error(), "112") {
		t.Errorf("CreateProfile() with memory_gb above available: error = %v, want an ErrInvalidProfile naming the 112 GB available", err)
	}

	fits := validFields()
	fits.ContainerOptions = json.RawMessage(`{"memory_gb":100}`)
	if _, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fits}); err != nil {
		t.Errorf("CreateProfile() with memory_gb within the available amount: error = %v, want nil", err)
	}

	// A profile that never mentions memory_gb at all is not checked here -
	// internal/lifecycle.Service.LoadInstance fills it in at launch time
	// instead.
	unset := validFields()
	if _, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: unset}); err != nil {
		t.Errorf("CreateProfile() with memory_gb unset: error = %v, want nil", err)
	}
}

// TestService_CreateProfile_UnifiedMemoryNode_NoReservation_AllowsAnyMemoryGB
// confirms the cap only applies once a reservation is actually set - the
// default MemoryReservedGB of 0 on a freshly registered unified-memory
// node must not refuse every memory_gb value outright.
func TestService_CreateProfile_UnifiedMemoryNode_NoReservation_AllowsAnyMemoryGB(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	nodes.node.IsUnifiedMemory = true
	nodes.node.GPUMemoryGB = 128
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	fields := validFields()
	fields.ContainerOptions = json.RawMessage(`{"memory_gb":127}`)
	if _, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields}); err != nil {
		t.Errorf("CreateProfile() error: %v, want nil (no reservation set, so no cap)", err)
	}
}

func TestService_CreateProfile_EngineVersion_RoundTrips(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	version := "b4610"
	fields := validFields()
	fields.EngineVersion = &version

	p, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if p.EngineVersion == nil || *p.EngineVersion != version {
		t.Errorf("EngineVersion = %v, want %q", p.EngineVersion, version)
	}

	// A pinned version is passed straight through to the store, not
	// validated against any node/inventory lookup - confirmed deliberately
	// (a bad pin fails clearly at launch time instead, see
	// PLANNING.md's per-profile engine version pinning entry) by the fact
	// that nodes/adapters here never see EngineVersion at all.
	if len(store.created) != 1 || store.created[0].EngineVersion == nil || *store.created[0].EngineVersion != version {
		t.Fatalf("store.Create was not called with EngineVersion=%q", version)
	}
}

func TestService_CreateProfile_EngineVersion_NilWhenUnset(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	p, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if p.EngineVersion != nil {
		t.Errorf("EngineVersion = %v, want nil (unpinned) when not set", *p.EngineVersion)
	}
}

func TestService_CreateProfile_PermittedBySuperAdmin_NilCreatedBy(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err != nil {
		t.Fatalf("CreateProfile() error: %v", err)
	}
	if store.created[0].CreatedBy != nil {
		t.Errorf("CreatedBy = %v, want nil (SuperAdmin is not a Users row)", *store.created[0].CreatedBy)
	}
	if !audit.calls[0].isSuperAdminAction {
		t.Error("audit isSuperAdminAction = false, want true")
	}
}

func TestService_CreateProfile_NotPermitted(t *testing.T) {
	for _, tier := range []db.Tier{db.TierReadOnly, db.TierDeveloper} {
		t.Run(string(tier), func(t *testing.T) {
			store, nodes, inventory, adapters, audit := testDeps()
			svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
			actor := rbac.Actor{Tier: tier, UserID: "user-1"}

			_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
			if !errors.Is(err, rbac.ErrNotPermitted) {
				t.Errorf("CreateProfile() error = %v, want rbac.ErrNotPermitted", err)
			}
			if len(store.created) != 0 {
				t.Error("profileStore.Create was called despite the actor not being permitted")
			}
			if len(audit.calls) != 0 {
				t.Error("audit.Record was called despite a refused creation")
			}
		})
	}
}

func TestService_CreateProfile_InvalidFieldsNotPersistedOrAudited(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	fields := validFields()
	fields.Name = ""

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite invalid fields")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite invalid fields")
	}
}

func TestService_CreateProfile_InvalidModelIDNameRejected(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	for _, name := range []string{"my model", "a,b", "-fast", "a//b"} {
		fields := validFields()
		fields.Name = name
		_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields})
		if !errors.Is(err, ErrInvalidProfile) {
			t.Errorf("CreateProfile(name %q) error = %v, want ErrInvalidProfile", name, err)
		}
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called for an invalid name")
	}
}

func TestService_CreateProfile_TrimsSurroundingWhitespace(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	fields := validFields()
	fields.Name = "  tiny-model\t"
	if _, err := svc.CreateProfile(context.Background(), rbac.Actor{IsSuperAdmin: true}, CreateParams{Fields: fields}); err != nil {
		t.Fatalf("CreateProfile() error = %v", err)
	}
	if len(store.created) != 1 || store.created[0].Name != "tiny-model" {
		t.Errorf("stored name = %+v, want the trimmed %q", store.created, "tiny-model")
	}
}

func TestService_CreateProfile_DuplicateNameIsInvalidProfile(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.createErr = db.ErrProfileNameTaken
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	_, err := svc.CreateProfile(context.Background(), rbac.Actor{IsSuperAdmin: true}, CreateParams{Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if !strings.Contains(err.Error(), "tiny-model") || !strings.Contains(err.Error(), "already") {
		t.Errorf("error %q should name the taken profile name", err)
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called for a refused creation")
	}
}

func TestService_UpdateProfile_DuplicateNameIsInvalidProfile(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.updateErr = db.ErrProfileNameTaken
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	_, err := svc.UpdateProfile(context.Background(), rbac.Actor{IsSuperAdmin: true}, UpdateParams{ID: "profile-1", Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("UpdateProfile() error = %v, want ErrInvalidProfile", err)
	}
}

func TestService_UpdateProfile_InvalidModelIDNameRejected(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	fields := validFields()
	fields.Name = "has space"
	_, err := svc.UpdateProfile(context.Background(), rbac.Actor{IsSuperAdmin: true}, UpdateParams{ID: "profile-1", Fields: fields})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("UpdateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.updated) != 0 {
		t.Error("profileStore.Update was called for an invalid name")
	}
}

func TestService_CreateProfile_AdapterValidationFailure(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	adapters.adapter = fakeAdapter{validateErr: errors.New("bad engine_params")}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite a failed adapter validation")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a failed adapter validation")
	}
}

func TestService_CreateProfile_UnknownEngineType(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	adapters.err = engines.ErrUnknownEngineType
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite an unknown engine type")
	}
}

func TestService_CreateProfile_TargetNodeNotFound(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	nodes.node = nil
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite a missing target node")
	}
}

func TestService_CreateProfile_NodeLookupInfraFailure(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	nodes.findErr = errors.New("database unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err == nil {
		t.Fatal("CreateProfile() succeeded despite a node lookup failure")
	}
	if errors.Is(err, ErrInvalidProfile) {
		t.Error("CreateProfile() returned ErrInvalidProfile for an infrastructure failure, want a distinct error")
	}
}

func TestService_CreateProfile_InventoryEntryNotFound(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	inventory.entry = nil
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite no matching inventory entry")
	}
}

func TestService_CreateProfile_InventoryEntryNotPresent(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	inventory.entry.Status = db.InventoryStatusRemoved
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called despite a non-present inventory entry")
	}
}

func TestService_CreateProfile_InventoryLookupInfraFailure(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	inventory.findErr = errors.New("database unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err == nil {
		t.Fatal("CreateProfile() succeeded despite an inventory lookup failure")
	}
	if errors.Is(err, ErrInvalidProfile) {
		t.Error("CreateProfile() returned ErrInvalidProfile for an infrastructure failure, want a distinct error")
	}
}

func TestService_CreateProfile_CreateFails(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.createErr = errors.New("database unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err == nil {
		t.Fatal("CreateProfile() succeeded despite a Create failure")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a Create failure")
	}
}

func TestService_CreateProfile_AuditFailurePropagates(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	audit.recordErr = errors.New("database unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: validFields()})
	if err == nil {
		t.Fatal("CreateProfile() succeeded despite an audit Record failure")
	}
	if len(store.created) != 1 {
		t.Error("profileStore.Create was not called, want the profile to have been persisted before the audit write was attempted")
	}
}

// TestService_CreateProfile_RealAdapterRegistry_BothEngineTypes uses the
// actual engines.Registry (not fakeAdapterRegistry), so this exercises
// the real vLLM and llama.cpp adapters' ValidateParams and
// RequiresFullGPUResidency through the service, not just a stub -
// matching this phase's own "happy path for both engine types"
// completion bar.
func TestService_CreateProfile_RealAdapterRegistry_BothEngineTypes(t *testing.T) {
	tests := []struct {
		engineType           db.ProfileEngineType
		params               string
		wantFullGPUResidency bool
	}{
		{db.ProfileEngineVLLM, `{"tensor_parallel_size":1,"dtype":"bfloat16"}`, true},
		{db.ProfileEngineLlamaCPP, `{"n_gpu_layers":0,"ctx_size":4096}`, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.engineType), func(t *testing.T) {
			store := &fakeProfileStore{nextID: "profile-1"}
			nodes := &fakeNodeLookup{node: &db.Node{ID: "node-1", Name: "spark-1"}}
			inventory := &fakeInventoryLookup{entry: &db.NodeModelInventory{
				NodeID: "node-1", ModelRef: "Qwen/Qwen2.5-0.5B-Instruct", Quantization: "", Format: db.ModelFormatSafetensors,
				Status: db.InventoryStatusPresent,
			}}
			audit := &fakeAuditRecorder{}
			svc := NewService(store, nodes, inventory, engines.NewRegistry(), &fakeOverrideStore{}, audit)
			actor := rbac.Actor{IsSuperAdmin: true}

			fields := validFields()
			fields.EngineType = tt.engineType
			fields.EngineParams = json.RawMessage(tt.params)

			p, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields})
			if err != nil {
				t.Fatalf("CreateProfile() error: %v", err)
			}
			if p.RequiresFullGPUResidency != tt.wantFullGPUResidency {
				t.Errorf("RequiresFullGPUResidency = %v, want %v", p.RequiresFullGPUResidency, tt.wantFullGPUResidency)
			}
		})
	}
}

// TestService_CreateProfile_RealAdapterRegistry_UnknownEngineParamsKey is
// the real-integration counterpart to the adapter-level unit tests in
// internal/engines - confirms the unknown-key rejection actually reaches
// a caller going through Service.CreateProfile, not just the adapter in
// isolation, and that the rejected key's name survives the error wrap
// chain (engines.ErrInvalidParams -> ErrInvalidProfile) intact.
func TestService_CreateProfile_RealAdapterRegistry_UnknownEngineParamsKey(t *testing.T) {
	store := &fakeProfileStore{nextID: "profile-1"}
	nodes := &fakeNodeLookup{node: &db.Node{ID: "node-1", Name: "spark-1"}}
	inventory := &fakeInventoryLookup{entry: &db.NodeModelInventory{
		NodeID: "node-1", ModelRef: "Qwen/Qwen2.5-0.5B-Instruct", Quantization: "", Format: db.ModelFormatSafetensors,
		Status: db.InventoryStatusPresent,
	}}
	audit := &fakeAuditRecorder{}
	svc := NewService(store, nodes, inventory, engines.NewRegistry(), &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	fields := validFields()
	fields.EngineType = db.ProfileEngineVLLM
	fields.EngineParams = json.RawMessage(`{"tensor_parallel_size":1,"tool_call_parser":"qwen3_coder"}`)

	_, err := svc.CreateProfile(context.Background(), actor, CreateParams{Fields: fields})
	if !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("CreateProfile() error = %v, want ErrInvalidProfile", err)
	}
	if !strings.Contains(err.Error(), "tool_call_parser") {
		t.Errorf("CreateProfile() error = %v, want it to name the unrecognized key %q", err, "tool_call_parser")
	}
	if len(store.created) != 0 {
		t.Error("profileStore.Create was called, want rejection before persistence")
	}
}

func TestService_UpdateProfile_Success(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	p, err := svc.UpdateProfile(context.Background(), actor, UpdateParams{ID: "profile-1", Fields: validFields()})
	if err != nil {
		t.Fatalf("UpdateProfile() error: %v", err)
	}
	if p.ID != "profile-1" {
		t.Errorf("ID = %q, want %q", p.ID, "profile-1")
	}
	if len(store.updated) != 1 {
		t.Fatalf("profileStore.Update called %d times, want 1", len(store.updated))
	}
	if store.updated[0].UpdatedBy == nil || *store.updated[0].UpdatedBy != "admin-1" {
		t.Errorf("UpdatedBy = %v, want %q", store.updated[0].UpdatedBy, "admin-1")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "updated_profile" {
		t.Errorf("audit calls = %+v, want one updated_profile call", audit.calls)
	}
}

func TestService_UpdateProfile_EngineVersion_RoundTrips(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	version := "b4523"
	fields := validFields()
	fields.EngineVersion = &version

	p, err := svc.UpdateProfile(context.Background(), actor, UpdateParams{ID: "profile-1", Fields: fields})
	if err != nil {
		t.Fatalf("UpdateProfile() error: %v", err)
	}
	if p.EngineVersion == nil || *p.EngineVersion != version {
		t.Errorf("EngineVersion = %v, want %q", p.EngineVersion, version)
	}
}

func TestService_UpdateProfile_NotPermitted(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierDeveloper, UserID: "user-1"}

	_, err := svc.UpdateProfile(context.Background(), actor, UpdateParams{ID: "profile-1", Fields: validFields()})
	if !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("UpdateProfile() error = %v, want rbac.ErrNotPermitted", err)
	}
	if len(store.updated) != 0 {
		t.Error("profileStore.Update was called despite the actor not being permitted")
	}
}

func TestService_UpdateProfile_NotFound(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.updateErr = db.ErrProfileNotFound
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	_, err := svc.UpdateProfile(context.Background(), actor, UpdateParams{ID: "no-such-profile", Fields: validFields()})
	if !errors.Is(err, db.ErrProfileNotFound) {
		t.Errorf("UpdateProfile() error = %v, want db.ErrProfileNotFound", err)
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a not-found update")
	}
}

func TestService_DeleteProfile_Success(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierPowerDev, UserID: "pd-1"}

	if err := svc.DeleteProfile(context.Background(), actor, "profile-1"); err != nil {
		t.Fatalf("DeleteProfile() error: %v", err)
	}
	if len(store.deletedIDs) != 1 || store.deletedIDs[0] != "profile-1" {
		t.Errorf("deletedIDs = %v, want [profile-1]", store.deletedIDs)
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "deleted_profile" {
		t.Errorf("audit calls = %+v, want one deleted_profile call", audit.calls)
	}
}

func TestService_DeleteProfile_NotPermitted(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{Tier: db.TierReadOnly, UserID: "user-1"}

	err := svc.DeleteProfile(context.Background(), actor, "profile-1")
	if !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("DeleteProfile() error = %v, want rbac.ErrNotPermitted", err)
	}
	if len(store.deletedIDs) != 0 {
		t.Error("profileStore.Delete was called despite the actor not being permitted")
	}
}

func TestService_DeleteProfile_NotFound(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.deleteErr = db.ErrProfileNotFound
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)
	actor := rbac.Actor{IsSuperAdmin: true}

	err := svc.DeleteProfile(context.Background(), actor, "no-such-profile")
	if !errors.Is(err, db.ErrProfileNotFound) {
		t.Errorf("DeleteProfile() error = %v, want db.ErrProfileNotFound", err)
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a not-found delete")
	}
}

func TestService_ListProfiles(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	want := []*db.Profile{{ID: "profile-1", Name: "a"}, {ID: "profile-2", Name: "b"}}
	store.listResult = want
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	got, err := svc.ListProfiles(context.Background())
	if err != nil {
		t.Fatalf("ListProfiles() error: %v", err)
	}
	if len(got) != 2 || got[0].ID != "profile-1" || got[1].ID != "profile-2" {
		t.Errorf("ListProfiles() = %+v, want %+v", got, want)
	}
}

func TestService_ListProfiles_StoreError(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.listErr = errors.New("database unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	if _, err := svc.ListProfiles(context.Background()); err == nil {
		t.Fatal("ListProfiles() succeeded despite a store failure")
	}
}

func TestService_GetProfile(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findResult = &db.Profile{ID: "profile-1", Name: "llama-70b"}
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	got, err := svc.GetProfile(context.Background(), "profile-1")
	if err != nil {
		t.Fatalf("GetProfile() error: %v", err)
	}
	if got.Name != "llama-70b" {
		t.Errorf("GetProfile().Name = %q, want %q", got.Name, "llama-70b")
	}
}

func TestService_GetProfile_NotFound(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findErr = db.ErrProfileNotFound
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	_, err := svc.GetProfile(context.Background(), "does-not-exist")
	if !errors.Is(err, db.ErrProfileNotFound) {
		t.Errorf("GetProfile() error = %v, want db.ErrProfileNotFound", err)
	}
}

func TestService_GetProfile_StoreError(t *testing.T) {
	store, nodes, inventory, adapters, audit := testDeps()
	store.findErr = errors.New("database unreachable")
	svc := NewService(store, nodes, inventory, adapters, &fakeOverrideStore{}, audit)

	_, err := svc.GetProfile(context.Background(), "profile-1")
	if err == nil {
		t.Fatal("GetProfile() succeeded despite a store failure")
	}
	if errors.Is(err, db.ErrProfileNotFound) {
		t.Error("GetProfile() returned ErrProfileNotFound for an infrastructure failure")
	}
}
