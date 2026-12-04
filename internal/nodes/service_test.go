// SPDX-License-Identifier: AGPL-3.0-or-later

package nodes

import (
	"context"
	"errors"
	"io"
	"log"
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/agentproto"
	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/rbac"
)

// fakeNodeStore implements nodeStore for tests without a real Postgres -
// same pattern as internal/rbac's fakeUserStore.
type fakeNodeStore struct {
	createErr error
	nextID    string
	created   []*db.Node
	// bearerTokenHashes parallels created - the hash Create received for
	// the node at the same index. Kept separate from db.Node since
	// NodeRepository.Create deliberately never returns the hash - see
	// internal/db/nodes.go.
	bearerTokenHashes []string

	listResult []*db.Node
	listErr    error

	findResult *db.Node
	findErr    error

	defaultIfaceCalls []*string

	commentCalls []setCommentCall

	memoryReservedCalls  []float64
	setMemoryReservedErr error
}

type setCommentCall struct {
	comment   *string
	updatedBy *string
	updatedAt time.Time
}

func (f *fakeNodeStore) FindByID(_ context.Context, id string) (*db.Node, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.findResult != nil {
		return f.findResult, nil
	}
	return nil, db.ErrNodeNotFound
}

func (f *fakeNodeStore) SetDefaultTransferInterface(_ context.Context, _ string, name *string) error {
	f.defaultIfaceCalls = append(f.defaultIfaceCalls, name)
	return nil
}

func (f *fakeNodeStore) SetComment(_ context.Context, _ string, comment, updatedBy *string, updatedAt time.Time) error {
	f.commentCalls = append(f.commentCalls, setCommentCall{comment, updatedBy, updatedAt})
	return nil
}

func (f *fakeNodeStore) SetMemoryReservedGB(_ context.Context, _ string, gb float64) error {
	if f.setMemoryReservedErr != nil {
		return f.setMemoryReservedErr
	}
	f.memoryReservedCalls = append(f.memoryReservedCalls, gb)
	return nil
}

type fakeInterfaceStore struct {
	replaced [][]db.NodeNetworkInterface
	listed   []*db.NodeNetworkInterface
}

func (f *fakeInterfaceStore) ReplaceForNode(_ context.Context, _ string, ifaces []db.NodeNetworkInterface) error {
	f.replaced = append(f.replaced, ifaces)
	return nil
}

func (f *fakeInterfaceStore) ListByNode(context.Context, string) ([]*db.NodeNetworkInterface, error) {
	return f.listed, nil
}

type fakeDispatcher struct {
	connected bool
	sent      []agentproto.Envelope
}

func (f *fakeDispatcher) Connected(string) bool { return f.connected }
func (f *fakeDispatcher) Send(_ context.Context, _ string, env agentproto.Envelope) error {
	f.sent = append(f.sent, env)
	return nil
}

func (f *fakeNodeStore) List(_ context.Context) ([]*db.Node, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResult, nil
}

func (f *fakeNodeStore) Create(_ context.Context, name, hostname, ipAddress string, runtimeBackend db.RuntimeBackend, gpuMemoryGB, cpuMemoryGB float64, isUnifiedMemory bool, registeredBy *string, bearerTokenHash string) (*db.Node, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	id := f.nextID
	if id == "" {
		id = "node-1"
	}
	n := &db.Node{
		ID:              id,
		Name:            name,
		Hostname:        hostname,
		IPAddress:       ipAddress,
		RuntimeBackend:  runtimeBackend,
		GPUMemoryGB:     gpuMemoryGB,
		CPUMemoryGB:     cpuMemoryGB,
		IsUnifiedMemory: isUnifiedMemory,
		AgentStatus:     db.AgentStatusOffline,
		RegisteredBy:    registeredBy,
	}
	f.created = append(f.created, n)
	f.bearerTokenHashes = append(f.bearerTokenHashes, bearerTokenHash)
	return n, nil
}

// fakeAuditRecorder implements auditRecorder for tests without a real
// Postgres - same pattern as internal/rbac's fakeAuditRecorder.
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

func TestService_RegisterNode_PermittedByAdmin(t *testing.T) {
	store := &fakeNodeStore{nextID: "node-1"}
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, audit, log.New(io.Discard, "", 0))
	actor := rbac.Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	n, token, err := svc.RegisterNode(context.Background(), actor, validBareMetalParams())
	if err != nil {
		t.Fatalf("RegisterNode() error: %v", err)
	}
	if n.ID != "node-1" {
		t.Errorf("ID = %q, want %q", n.ID, "node-1")
	}
	if len(store.created) != 1 {
		t.Fatalf("nodeStore.Create called %d times, want 1", len(store.created))
	}
	if store.created[0].RegisteredBy == nil || *store.created[0].RegisteredBy != "admin-1" {
		t.Errorf("RegisteredBy = %v, want %q", store.created[0].RegisteredBy, "admin-1")
	}

	if token == "" {
		t.Error("bearer token is empty, want a generated plaintext token")
	}
	gotHash := store.bearerTokenHashes[0]
	if gotHash == "" || gotHash == token {
		t.Errorf("stored bearer_token_hash = %q, want a non-empty hash distinct from the plaintext token %q", gotHash, token)
	}
	if !auth.VerifyNodeToken(token, gotHash) {
		t.Error("auth.VerifyNodeToken(token, storedHash) = false, want true - the returned plaintext must verify against the persisted hash")
	}

	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	got := audit.calls[0]
	if got.action != "registered_node" || got.objectType != "node" || got.objectID != "node-1" {
		t.Errorf("audit call = %+v, want action=registered_node objectType=node objectID=node-1", got)
	}
	if got.actorID == nil || *got.actorID != "admin-1" {
		t.Errorf("audit actorID = %v, want %q", got.actorID, "admin-1")
	}
	if got.isSuperAdminAction {
		t.Error("audit isSuperAdminAction = true, want false")
	}
}

func TestService_RegisterNode_PermittedBySuperAdmin_NilRegisteredBy(t *testing.T) {
	store := &fakeNodeStore{nextID: "node-1"}
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, audit, log.New(io.Discard, "", 0))
	actor := rbac.Actor{IsSuperAdmin: true}

	_, _, err := svc.RegisterNode(context.Background(), actor, validBareMetalParams())
	if err != nil {
		t.Fatalf("RegisterNode() error: %v", err)
	}
	if store.created[0].RegisteredBy != nil {
		t.Errorf("RegisteredBy = %v, want nil (SuperAdmin is not a Users row)", *store.created[0].RegisteredBy)
	}

	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	got := audit.calls[0]
	if got.actorID != nil {
		t.Errorf("audit actorID = %v, want nil", *got.actorID)
	}
	if !got.isSuperAdminAction {
		t.Error("audit isSuperAdminAction = false, want true")
	}
}

func TestService_RegisterNode_NotPermitted(t *testing.T) {
	for _, tier := range []db.Tier{db.TierReadOnly, db.TierDeveloper, db.TierPowerDev} {
		t.Run(string(tier), func(t *testing.T) {
			store := &fakeNodeStore{}
			audit := &fakeAuditRecorder{}
			svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, audit, log.New(io.Discard, "", 0))
			actor := rbac.Actor{Tier: tier, UserID: "user-1"}

			_, _, err := svc.RegisterNode(context.Background(), actor, validBareMetalParams())
			if !errors.Is(err, rbac.ErrNotPermitted) {
				t.Errorf("RegisterNode() error = %v, want rbac.ErrNotPermitted", err)
			}
			if len(store.created) != 0 {
				t.Error("nodeStore.Create was called despite the actor not being permitted")
			}
			if len(audit.calls) != 0 {
				t.Error("audit.Record was called despite a refused registration")
			}
		})
	}
}

func TestService_RegisterNode_InvalidParamsNotPersistedOrAudited(t *testing.T) {
	store := &fakeNodeStore{}
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, audit, log.New(io.Discard, "", 0))
	actor := rbac.Actor{IsSuperAdmin: true}

	params := validBareMetalParams()
	params.Name = ""

	_, _, err := svc.RegisterNode(context.Background(), actor, params)
	if !errors.Is(err, ErrInvalidNode) {
		t.Errorf("RegisterNode() error = %v, want ErrInvalidNode", err)
	}
	if len(store.created) != 0 {
		t.Error("nodeStore.Create was called despite invalid params")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite invalid params")
	}
}

func TestService_RegisterNode_CreateFails(t *testing.T) {
	store := &fakeNodeStore{createErr: errors.New("database unreachable")}
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, audit, log.New(io.Discard, "", 0))
	actor := rbac.Actor{IsSuperAdmin: true}

	_, _, err := svc.RegisterNode(context.Background(), actor, validBareMetalParams())
	if err == nil {
		t.Fatal("RegisterNode() succeeded despite a Create failure")
	}
	if len(audit.calls) != 0 {
		t.Error("audit.Record was called despite a Create failure")
	}
}

func TestService_RegisterNode_AuditFailurePropagates(t *testing.T) {
	store := &fakeNodeStore{nextID: "node-1"}
	audit := &fakeAuditRecorder{recordErr: errors.New("database unreachable")}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, audit, log.New(io.Discard, "", 0))
	actor := rbac.Actor{IsSuperAdmin: true}

	_, _, err := svc.RegisterNode(context.Background(), actor, validBareMetalParams())
	if err == nil {
		t.Fatal("RegisterNode() succeeded despite an audit Record failure")
	}
	// The node was already created - not rolled back, same known
	// limitation as rbac.Service.ElevateTier - see PLANNING.md Known
	// Issues and Technical Debt.
	if len(store.created) != 1 {
		t.Error("nodeStore.Create was not called, want the node to have been persisted before the audit write was attempted")
	}
}

func TestService_ListNodes(t *testing.T) {
	want := []*db.Node{{ID: "node-1", Name: "spark-1"}, {ID: "node-2", Name: "spark-2"}}
	store := &fakeNodeStore{listResult: want}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, &fakeAuditRecorder{}, log.New(io.Discard, "", 0))

	got, err := svc.ListNodes(context.Background())
	if err != nil {
		t.Fatalf("ListNodes() error: %v", err)
	}
	if len(got) != 2 || got[0].ID != "node-1" || got[1].ID != "node-2" {
		t.Errorf("ListNodes() = %+v, want %+v", got, want)
	}
}

func TestService_ListNodes_StoreError(t *testing.T) {
	store := &fakeNodeStore{listErr: errors.New("database unreachable")}
	svc := NewService(store, &fakeInterfaceStore{}, &fakeDispatcher{}, &fakeAuditRecorder{}, log.New(io.Discard, "", 0))

	if _, err := svc.ListNodes(context.Background()); err == nil {
		t.Fatal("ListNodes() succeeded despite a store failure")
	}
}

func reportEnv(t *testing.T, ifaces ...agentproto.NetworkInterface) agentproto.Envelope {
	t.Helper()
	env, err := agentproto.NewEnvelope(agentproto.TypeReportInterfaces, "", agentproto.ReportInterfaces{Interfaces: ifaces})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func newIfaceService(ifaces *fakeInterfaceStore, disp *fakeDispatcher, store *fakeNodeStore, audit *fakeAuditRecorder) *Service {
	return NewService(store, ifaces, disp, audit, log.New(io.Discard, "", 0))
}

func TestService_HandleReportInterfaces_StoresValidAndSkipsInvalid(t *testing.T) {
	ifaces := &fakeInterfaceStore{}
	svc := newIfaceService(ifaces, &fakeDispatcher{}, &fakeNodeStore{}, &fakeAuditRecorder{})
	speed, neg := 10000, -1

	svc.HandleReportInterfaces("node-1", reportEnv(t,
		agentproto.NetworkInterface{Name: "eth0", IPAddress: "10.0.0.5", LinkSpeedMbps: &speed},
		agentproto.NetworkInterface{Name: "eth1", IPAddress: "10.0.1.5", LinkSpeedMbps: &neg},
		agentproto.NetworkInterface{Name: "bad name;rm", IPAddress: "10.0.2.5"},
		agentproto.NetworkInterface{Name: "eth3", IPAddress: "not-an-ip"},
		agentproto.NetworkInterface{Name: "eth0", IPAddress: "10.9.9.9"},
	))

	if len(ifaces.replaced) != 1 {
		t.Fatalf("ReplaceForNode called %d times, want 1", len(ifaces.replaced))
	}
	got := ifaces.replaced[0]
	if len(got) != 2 || got[0].InterfaceName != "eth0" || got[0].IPAddress != "10.0.0.5" || got[0].NodeID != "node-1" {
		t.Fatalf("stored = %+v, want eth0 (first duplicate kept) and eth1 only", got)
	}
	if got[1].InterfaceName != "eth1" || got[1].LinkSpeedMbps != nil {
		t.Errorf("eth1 = %+v, want a non-positive speed normalized to nil", got[1])
	}
}

func TestService_HandleReportInterfaces_EmptyReportClearsInterfaces(t *testing.T) {
	ifaces := &fakeInterfaceStore{}
	svc := newIfaceService(ifaces, &fakeDispatcher{}, &fakeNodeStore{}, &fakeAuditRecorder{})
	svc.HandleReportInterfaces("node-1", reportEnv(t))
	if len(ifaces.replaced) != 1 || len(ifaces.replaced[0]) != 0 {
		t.Errorf("replaced = %+v, want one empty replace", ifaces.replaced)
	}
}

func TestService_HandleReportInterfaces_CapsCount(t *testing.T) {
	ifaces := &fakeInterfaceStore{}
	svc := newIfaceService(ifaces, &fakeDispatcher{}, &fakeNodeStore{}, &fakeAuditRecorder{})
	var many []agentproto.NetworkInterface
	for i := 0; i < 100; i++ {
		many = append(many, agentproto.NetworkInterface{Name: "if" + string(rune('a'+i%26)) + string(rune('a'+i/26)), IPAddress: "10.0.0.1"})
	}
	svc.HandleReportInterfaces("node-1", reportEnv(t, many...))
	if got := len(ifaces.replaced[0]); got != maxReportedInterfaces {
		t.Errorf("stored %d, want cap %d", got, maxReportedInterfaces)
	}
}

func TestService_RescanInterfaces(t *testing.T) {
	admin := rbac.Actor{Tier: db.TierAdmin, UserID: "a"}
	disp := &fakeDispatcher{connected: true}
	svc := newIfaceService(&fakeInterfaceStore{}, disp, &fakeNodeStore{}, &fakeAuditRecorder{})

	if err := svc.RescanInterfaces(context.Background(), rbac.Actor{Tier: db.TierDeveloper, UserID: "d"}, "node-1"); !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("developer error = %v, want ErrNotPermitted", err)
	}
	if err := svc.RescanInterfaces(context.Background(), admin, "node-1"); err != nil {
		t.Fatal(err)
	}
	if len(disp.sent) != 1 || disp.sent[0].Type != agentproto.TypeRescanInterfaces {
		t.Errorf("sent = %+v", disp.sent)
	}
	disp.connected = false
	if err := svc.RescanInterfaces(context.Background(), admin, "node-1"); !errors.Is(err, ErrNodeNotConnected) {
		t.Errorf("offline error = %v, want ErrNodeNotConnected", err)
	}
}

func TestService_SetDefaultTransferInterface(t *testing.T) {
	admin := rbac.Actor{Tier: db.TierAdmin, UserID: "a"}
	store := &fakeNodeStore{findResult: &db.Node{ID: "node-1"}}
	ifaces := &fakeInterfaceStore{listed: []*db.NodeNetworkInterface{{InterfaceName: "eth0"}}}
	audit := &fakeAuditRecorder{}
	svc := newIfaceService(ifaces, &fakeDispatcher{}, store, audit)
	ctx := context.Background()

	if err := svc.SetDefaultTransferInterface(ctx, rbac.Actor{Tier: db.TierDeveloper, UserID: "d"}, "node-1", "eth0"); !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("developer error = %v, want ErrNotPermitted", err)
	}
	if err := svc.SetDefaultTransferInterface(ctx, admin, "node-1", "eth9"); !errors.Is(err, ErrUnknownInterface) {
		t.Errorf("unknown interface error = %v, want ErrUnknownInterface", err)
	}
	if len(store.defaultIfaceCalls) != 0 || len(audit.calls) != 0 {
		t.Fatal("rejected calls must not write or audit")
	}

	if err := svc.SetDefaultTransferInterface(ctx, admin, "node-1", "eth0"); err != nil {
		t.Fatal(err)
	}
	if len(store.defaultIfaceCalls) != 1 || store.defaultIfaceCalls[0] == nil || *store.defaultIfaceCalls[0] != "eth0" {
		t.Errorf("stored = %v, want eth0", store.defaultIfaceCalls)
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "set_default_transfer_interface" || audit.calls[0].objectID != "node-1" {
		t.Errorf("audit = %+v", audit.calls)
	}

	if err := svc.SetDefaultTransferInterface(ctx, admin, "node-1", ""); err != nil {
		t.Fatal(err)
	}
	if last := store.defaultIfaceCalls[len(store.defaultIfaceCalls)-1]; last != nil {
		t.Errorf("empty name stored %q, want nil (Fastest)", *last)
	}
}

func TestService_SetComment(t *testing.T) {
	admin := rbac.Actor{Tier: db.TierAdmin, UserID: "a"}
	powerDev := rbac.Actor{Tier: db.TierPowerDev, UserID: "p"}
	store := &fakeNodeStore{findResult: &db.Node{ID: "node-1"}}
	audit := &fakeAuditRecorder{}
	svc := newIfaceService(&fakeInterfaceStore{}, &fakeDispatcher{}, store, audit)
	ctx := context.Background()

	if err := svc.SetComment(ctx, rbac.Actor{Tier: db.TierDeveloper, UserID: "d"}, "node-1", "nope"); !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("developer error = %v, want ErrNotPermitted", err)
	}
	if len(store.commentCalls) != 0 || len(audit.calls) != 0 {
		t.Fatal("rejected call must not write or audit")
	}

	if err := svc.SetComment(ctx, powerDev, "node-1", "  ml-platform: llama3-70b  "); err != nil {
		t.Fatal(err)
	}
	if len(store.commentCalls) != 1 {
		t.Fatalf("commentCalls = %d, want 1", len(store.commentCalls))
	}
	call := store.commentCalls[0]
	if call.comment == nil || *call.comment != "ml-platform: llama3-70b" {
		t.Errorf("comment = %v, want trimmed value", call.comment)
	}
	if call.updatedBy == nil || *call.updatedBy != "p" {
		t.Errorf("updatedBy = %v, want %q", call.updatedBy, "p")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "set_node_comment" || audit.calls[0].objectID != "node-1" {
		t.Errorf("audit = %+v", audit.calls)
	}
	if audit.calls[0].actorID == nil || *audit.calls[0].actorID != "p" {
		t.Errorf("audit actorID = %v, want %q", audit.calls[0].actorID, "p")
	}

	// Admin clearing the comment back to empty - still stored and audited.
	if err := svc.SetComment(ctx, admin, "node-1", ""); err != nil {
		t.Fatal(err)
	}
	if last := store.commentCalls[len(store.commentCalls)-1]; last.comment != nil {
		t.Errorf("cleared comment = %v, want nil", last.comment)
	}

	// SuperAdmin leaves actorID nil, same as every other audited mutation.
	superAdmin := rbac.Actor{IsSuperAdmin: true}
	if err := svc.SetComment(ctx, superAdmin, "node-1", "superadmin note"); err != nil {
		t.Fatal(err)
	}
	if last := audit.calls[len(audit.calls)-1]; last.actorID != nil {
		t.Errorf("SuperAdmin audit actorID = %v, want nil", *last.actorID)
	}

	// Over the length cap - rejected before touching the store/audit.
	callsBefore, auditBefore := len(store.commentCalls), len(audit.calls)
	longComment := make([]byte, maxCommentLen+1)
	for i := range longComment {
		longComment[i] = 'a'
	}
	if err := svc.SetComment(ctx, admin, "node-1", string(longComment)); !errors.Is(err, ErrCommentTooLong) {
		t.Errorf("error = %v, want ErrCommentTooLong", err)
	}
	if len(store.commentCalls) != callsBefore || len(audit.calls) != auditBefore {
		t.Error("over-length comment must not write or audit")
	}
}

func TestService_SetComment_UnknownNode(t *testing.T) {
	svc := newIfaceService(&fakeInterfaceStore{}, &fakeDispatcher{}, &fakeNodeStore{}, &fakeAuditRecorder{})
	err := svc.SetComment(context.Background(), rbac.Actor{Tier: db.TierAdmin, UserID: "a"}, "nope", "hello")
	if !errors.Is(err, db.ErrNodeNotFound) {
		t.Errorf("error = %v, want ErrNodeNotFound", err)
	}
}

func TestService_SetMemoryReservedGB(t *testing.T) {
	admin := rbac.Actor{Tier: db.TierAdmin, UserID: "a"}
	store := &fakeNodeStore{findResult: &db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128}}
	audit := &fakeAuditRecorder{}
	svc := newIfaceService(&fakeInterfaceStore{}, &fakeDispatcher{}, store, audit)
	ctx := context.Background()

	// Admin-only, deliberately stricter than SetComment's
	// rbac.CanEditNodeComment floor - this is infrastructure
	// configuration, not an operator annotation.
	powerDev := rbac.Actor{Tier: db.TierPowerDev, UserID: "p"}
	if err := svc.SetMemoryReservedGB(ctx, powerDev, "node-1", 16); !errors.Is(err, rbac.ErrNotPermitted) {
		t.Errorf("PowerDev error = %v, want ErrNotPermitted", err)
	}
	if len(store.memoryReservedCalls) != 0 || len(audit.calls) != 0 {
		t.Fatal("rejected call must not write or audit")
	}

	if err := svc.SetMemoryReservedGB(ctx, admin, "node-1", 16); err != nil {
		t.Fatal(err)
	}
	if len(store.memoryReservedCalls) != 1 || store.memoryReservedCalls[0] != 16 {
		t.Errorf("memoryReservedCalls = %v, want [16]", store.memoryReservedCalls)
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "set_node_memory_reservation" || audit.calls[0].objectID != "node-1" {
		t.Errorf("audit = %+v", audit.calls)
	}

	// Clearing it back to 0 is always allowed, even on a unified-memory
	// node, since 0 means "no reservation" rather than "reserve nothing
	// coherent".
	if err := svc.SetMemoryReservedGB(ctx, admin, "node-1", 0); err != nil {
		t.Errorf("clearing to 0 error = %v, want nil", err)
	}
}

func TestService_SetMemoryReservedGB_Rejections(t *testing.T) {
	admin := rbac.Actor{Tier: db.TierAdmin, UserID: "a"}
	ctx := context.Background()

	tests := map[string]struct {
		node *db.Node
		gb   float64
	}{
		"negative":                      {&db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128}, -1},
		"positive on non-unified node":  {&db.Node{ID: "node-1", IsUnifiedMemory: false, GPUMemoryGB: 128}, 16},
		"at the node's full GPU memory": {&db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128}, 128},
		"above the node's GPU memory":   {&db.Node{ID: "node-1", IsUnifiedMemory: true, GPUMemoryGB: 128}, 200},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			store := &fakeNodeStore{findResult: tc.node}
			audit := &fakeAuditRecorder{}
			svc := newIfaceService(&fakeInterfaceStore{}, &fakeDispatcher{}, store, audit)

			if err := svc.SetMemoryReservedGB(ctx, admin, "node-1", tc.gb); !errors.Is(err, ErrInvalidNode) {
				t.Errorf("error = %v, want ErrInvalidNode", err)
			}
			if len(store.memoryReservedCalls) != 0 || len(audit.calls) != 0 {
				t.Error("rejected call must not write or audit")
			}
		})
	}
}

func TestService_SetMemoryReservedGB_UnknownNode(t *testing.T) {
	svc := newIfaceService(&fakeInterfaceStore{}, &fakeDispatcher{}, &fakeNodeStore{}, &fakeAuditRecorder{})
	err := svc.SetMemoryReservedGB(context.Background(), rbac.Actor{Tier: db.TierAdmin, UserID: "a"}, "nope", 16)
	if !errors.Is(err, db.ErrNodeNotFound) {
		t.Errorf("error = %v, want ErrNodeNotFound", err)
	}
}

func TestService_SetDefaultTransferInterface_UnknownNode(t *testing.T) {
	svc := newIfaceService(&fakeInterfaceStore{}, &fakeDispatcher{}, &fakeNodeStore{}, &fakeAuditRecorder{})
	err := svc.SetDefaultTransferInterface(context.Background(), rbac.Actor{Tier: db.TierAdmin, UserID: "a"}, "nope", "")
	if !errors.Is(err, db.ErrNodeNotFound) {
		t.Errorf("error = %v, want ErrNodeNotFound", err)
	}
}

func TestService_ResolveTransferSource(t *testing.T) {
	i := func(v int) *int { return &v }
	def := "eth1"
	gone := "removed0"
	ifaces := []*db.NodeNetworkInterface{
		{InterfaceName: "eth1", IPAddress: "10.0.1.5", LinkSpeedMbps: i(1000)},
		{InterfaceName: "eth0", IPAddress: "10.0.0.5", LinkSpeedMbps: i(10000)},
		{InterfaceName: "wlan0", IPAddress: "10.0.2.5"},
	}
	tests := []struct {
		name     string
		node     *db.Node
		ifaces   []*db.NodeNetworkInterface
		override string
		want     string
		wantErr  error
	}{
		{"override wins", &db.Node{ID: "n", DefaultTransferInterface: &def}, ifaces, "wlan0", "wlan0", nil},
		{"unknown override is an error, not a fallback", &db.Node{ID: "n"}, ifaces, "nope", "", ErrUnknownInterface},
		{"node default", &db.Node{ID: "n", DefaultTransferInterface: &def}, ifaces, "", "eth1", nil},
		{"stale default falls to fastest", &db.Node{ID: "n", DefaultTransferInterface: &gone}, ifaces, "", "eth0", nil},
		{"fastest ignores unknown speed", &db.Node{ID: "n"}, ifaces, "", "eth0", nil},
		{"tie broken by name", &db.Node{ID: "n"}, []*db.NodeNetworkInterface{{InterfaceName: "b", IPAddress: "1.1.1.2", LinkSpeedMbps: i(1000)}, {InterfaceName: "a", IPAddress: "1.1.1.1", LinkSpeedMbps: i(1000)}}, "", "a", nil},
		{"no speeds anywhere uses first by name", &db.Node{ID: "n"}, []*db.NodeNetworkInterface{{InterfaceName: "wlp3s0", IPAddress: "1.1.1.2"}, {InterfaceName: "wifi0", IPAddress: "1.1.1.1"}}, "", "wifi0", nil},
		{"none reported", &db.Node{ID: "n"}, nil, "", "", ErrNoInterfaces},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newIfaceService(&fakeInterfaceStore{listed: tt.ifaces}, &fakeDispatcher{}, &fakeNodeStore{findResult: tt.node}, &fakeAuditRecorder{})
			got, err := svc.ResolveTransferSource(context.Background(), "n", tt.override)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if err == nil && got.Name != tt.want {
				t.Errorf("picked %q, want %q", got.Name, tt.want)
			}
		})
	}
}
