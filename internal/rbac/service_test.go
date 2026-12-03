// SPDX-License-Identifier: AGPL-3.0-or-later

package rbac

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/db"
)

func testLogger() *log.Logger {
	return log.New(&bytes.Buffer{}, "", 0)
}

// fakeOverrideStore implements overrideStore for tests without a real
// Postgres, storing grants in memory - same pattern as fakeUserStore.
type fakeOverrideStore struct {
	grants map[string]map[db.Capability]bool // userID -> capability -> granted

	getErr    error
	grantErr  error
	revokeErr error
	listErr   error

	grantCalls  []string // "userID:capability"
	revokeCalls []string
}

func (f *fakeOverrideStore) Get(_ context.Context, userID string, capability db.Capability) (*db.PermissionOverride, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.grants != nil && f.grants[userID][capability] {
		return &db.PermissionOverride{UserID: userID, Capability: capability}, nil
	}
	return nil, db.ErrPermissionOverrideNotFound
}

func (f *fakeOverrideStore) Grant(_ context.Context, userID string, capability db.Capability, grantedBy string) (*db.PermissionOverride, error) {
	if f.grantErr != nil {
		return nil, f.grantErr
	}
	f.grantCalls = append(f.grantCalls, userID+":"+string(capability))
	if f.grants == nil {
		f.grants = map[string]map[db.Capability]bool{}
	}
	if f.grants[userID] == nil {
		f.grants[userID] = map[db.Capability]bool{}
	}
	f.grants[userID][capability] = true
	return &db.PermissionOverride{UserID: userID, Capability: capability, GrantedBy: grantedBy}, nil
}

func (f *fakeOverrideStore) Revoke(_ context.Context, userID string, capability db.Capability) error {
	if f.revokeErr != nil {
		return f.revokeErr
	}
	f.revokeCalls = append(f.revokeCalls, userID+":"+string(capability))
	if f.grants != nil && f.grants[userID] != nil {
		delete(f.grants[userID], capability)
	}
	return nil
}

func (f *fakeOverrideStore) ListGrants(_ context.Context) ([]*db.PermissionOverride, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []*db.PermissionOverride
	for userID, caps := range f.grants {
		for capability, granted := range caps {
			if granted {
				out = append(out, &db.PermissionOverride{UserID: userID, Capability: capability})
			}
		}
	}
	return out, nil
}

// fakeAuditRecorder implements auditRecorder for tests without a real
// Postgres - same pattern as fakeUserStore.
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

// fakeUserStore implements userStore for tests without a real Postgres -
// same pattern as internal/httpapi's fakeUserStore.
type fakeUserStore struct {
	byID            map[string]*db.User
	localHashByID   map[string]string
	byLocalUsername map[string]*db.User

	findErr       error
	updateTierErr error
	listErr       error

	createLocalErr         error
	updateDisplayNameErr   error
	updateLocalPasswordErr error
	updateThemeErr         error

	// updateTierFailAfter delays updateTierErr until this many UpdateTier
	// calls have already succeeded - lets a test simulate the forward tier
	// update succeeding and a later revert call failing. Zero (the
	// default) fails immediately, same pattern as internal/lifecycle's
	// fakeInstanceStore.setStatusFailAfter.
	updateTierFailAfter int
	updateTierCalls     []updateTierCall

	// updateThemeFailAfter is UpdateTheme's own version of
	// updateTierFailAfter above - lets a test simulate the forward theme
	// update succeeding and a later revert call failing.
	updateThemeFailAfter int
	updateThemeCalls     []updateThemeCall
}

type updateTierCall struct {
	id         string
	tier       db.Tier
	elevatedBy *string
	elevatedAt *time.Time
}

type updateThemeCall struct {
	id            string
	preset        *db.ThemePreset
	customColors  json.RawMessage
	statusPalette *db.ThemeStatusPalette
}

func newFakeUserStore(users ...*db.User) *fakeUserStore {
	byID := make(map[string]*db.User)
	byLocalUsername := make(map[string]*db.User)
	for _, u := range users {
		byID[u.ID] = u
		if u.LocalUsername != nil {
			byLocalUsername[*u.LocalUsername] = u
		}
	}
	return &fakeUserStore{byID: byID, byLocalUsername: byLocalUsername, localHashByID: make(map[string]string)}
}

func (f *fakeUserStore) FindByID(_ context.Context, id string) (*db.User, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	u, ok := f.byID[id]
	if !ok {
		return nil, db.ErrUserNotFound
	}
	return u, nil
}

func (f *fakeUserStore) UpdateTier(_ context.Context, id string, tier db.Tier, elevatedBy *string, elevatedAt *time.Time) error {
	if f.updateTierErr != nil && len(f.updateTierCalls) >= f.updateTierFailAfter {
		return f.updateTierErr
	}
	f.updateTierCalls = append(f.updateTierCalls, updateTierCall{id, tier, elevatedBy, elevatedAt})
	u, ok := f.byID[id]
	if !ok {
		return db.ErrUserNotFound
	}
	u.Tier = tier
	u.ElevatedBy = elevatedBy
	u.ElevatedAt = elevatedAt
	return nil
}

func (f *fakeUserStore) List(_ context.Context) ([]*db.User, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	users := make([]*db.User, 0, len(f.byID))
	for _, u := range f.byID {
		users = append(users, u)
	}
	return users, nil
}

func (f *fakeUserStore) CreateLocal(_ context.Context, username, passwordHash, displayName string, tier db.Tier) (*db.User, error) {
	if f.createLocalErr != nil {
		return nil, f.createLocalErr
	}
	if _, taken := f.byLocalUsername[username]; taken {
		return nil, db.ErrLocalUsernameTaken
	}
	u := &db.User{ID: "new-" + username, LocalUsername: &username, DisplayName: displayName, Tier: tier}
	f.byID[u.ID] = u
	f.byLocalUsername[username] = u
	f.localHashByID[u.ID] = passwordHash
	return u, nil
}

func (f *fakeUserStore) FindByLocalUsername(_ context.Context, username string) (*db.User, string, error) {
	u, ok := f.byLocalUsername[username]
	if !ok {
		return nil, "", db.ErrUserNotFound
	}
	return u, f.localHashByID[u.ID], nil
}

func (f *fakeUserStore) UpdateDisplayName(_ context.Context, id, displayName string) error {
	if f.updateDisplayNameErr != nil {
		return f.updateDisplayNameErr
	}
	u, ok := f.byID[id]
	if !ok {
		return db.ErrUserNotFound
	}
	u.DisplayName = displayName
	return nil
}

func (f *fakeUserStore) UpdateLocalPassword(_ context.Context, id, passwordHash string) error {
	if f.updateLocalPasswordErr != nil {
		return f.updateLocalPasswordErr
	}
	if _, ok := f.byID[id]; !ok {
		return db.ErrUserNotFound
	}
	f.localHashByID[id] = passwordHash
	return nil
}

func (f *fakeUserStore) UpdateTheme(_ context.Context, id string, preset *db.ThemePreset, customColors json.RawMessage, statusPalette *db.ThemeStatusPalette) error {
	f.updateThemeCalls = append(f.updateThemeCalls, updateThemeCall{id, preset, customColors, statusPalette})
	if f.updateThemeErr != nil && len(f.updateThemeCalls) > f.updateThemeFailAfter {
		return f.updateThemeErr
	}
	u, ok := f.byID[id]
	if !ok {
		return db.ErrUserNotFound
	}
	u.ThemePreset = preset
	u.ThemeCustomColors = customColors
	u.ThemeStatusPalette = statusPalette
	return nil
}

func TestService_ElevateTier_PermittedByAdmin(t *testing.T) {
	target := &db.User{ID: "target-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.ElevateTier(context.Background(), actor, "target-1", db.TierDeveloper)
	if err != nil {
		t.Fatalf("ElevateTier() error: %v", err)
	}
	if target.Tier != db.TierDeveloper {
		t.Errorf("Tier = %q, want %q", target.Tier, db.TierDeveloper)
	}
	if target.ElevatedBy == nil || *target.ElevatedBy != "admin-1" {
		t.Errorf("ElevatedBy = %v, want %q", target.ElevatedBy, "admin-1")
	}

	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	got := audit.calls[0]
	if got.actorID == nil || *got.actorID != "admin-1" {
		t.Errorf("audit actorID = %v, want %q", got.actorID, "admin-1")
	}
	if got.isSuperAdminAction {
		t.Error("audit isSuperAdminAction = true, want false")
	}
	if got.action != "elevated_user" || got.objectType != "user" || got.objectID != "target-1" {
		t.Errorf("audit call = %+v, want action=elevated_user objectType=user objectID=target-1", got)
	}
	if got.detail["from_tier"] != string(db.TierReadOnly) || got.detail["to_tier"] != string(db.TierDeveloper) {
		t.Errorf("audit detail = %+v, want from_tier=%q to_tier=%q", got.detail, db.TierReadOnly, db.TierDeveloper)
	}
}

func TestService_ElevateTier_PermittedBySuperAdmin_NilElevatedBy(t *testing.T) {
	target := &db.User{ID: "target-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{IsSuperAdmin: true}

	// SuperAdmin can jump straight to Admin - something no regular Admin
	// actor could ever do, per CanElevate's rules.
	err := svc.ElevateTier(context.Background(), actor, "target-1", db.TierAdmin)
	if err != nil {
		t.Fatalf("ElevateTier() error: %v", err)
	}
	if target.Tier != db.TierAdmin {
		t.Errorf("Tier = %q, want %q", target.Tier, db.TierAdmin)
	}
	if target.ElevatedBy != nil {
		t.Errorf("ElevatedBy = %v, want nil (SuperAdmin is not a Users row)", *target.ElevatedBy)
	}

	// The SuperAdmin's actions are never exempt from the audit log - see
	// ARCHITECTURE.md's "no exceptions" guarantee.
	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	got := audit.calls[0]
	if got.actorID != nil {
		t.Errorf("audit actorID = %v, want nil (SuperAdmin is not a Users row)", *got.actorID)
	}
	if !got.isSuperAdminAction {
		t.Error("audit isSuperAdminAction = false, want true")
	}
}

func TestService_ElevateTier_NotPermitted(t *testing.T) {
	target := &db.User{ID: "target-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	// Read-only -> PowerDev skips a step; not even an Admin can do this.
	err := svc.ElevateTier(context.Background(), actor, "target-1", db.TierPowerDev)
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("ElevateTier() error = %v, want ErrNotPermitted", err)
	}
	if target.Tier != db.TierReadOnly {
		t.Errorf("Tier = %q, want unchanged %q - a refused elevation must not persist", target.Tier, db.TierReadOnly)
	}
	if len(audit.calls) != 0 {
		t.Errorf("audit.Record called %d times, want 0 - a refused elevation must not be audited as though it happened", len(audit.calls))
	}
}

func TestService_ElevateTier_TargetNotFound(t *testing.T) {
	store := newFakeUserStore()
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{IsSuperAdmin: true}

	err := svc.ElevateTier(context.Background(), actor, "does-not-exist", db.TierAdmin)
	if !errors.Is(err, db.ErrUserNotFound) {
		t.Errorf("ElevateTier() error = %v, want db.ErrUserNotFound", err)
	}
	if len(audit.calls) != 0 {
		t.Errorf("audit.Record called %d times, want 0", len(audit.calls))
	}
}

func TestService_ElevateTier_UpdateFails(t *testing.T) {
	target := &db.User{ID: "target-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	store.updateTierErr = errors.New("database unreachable")
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{IsSuperAdmin: true}

	err := svc.ElevateTier(context.Background(), actor, "target-1", db.TierDeveloper)
	if err == nil {
		t.Fatal("ElevateTier() succeeded despite an UpdateTier failure")
	}
	if errors.Is(err, ErrNotPermitted) {
		t.Error("ElevateTier() returned ErrNotPermitted for an infrastructure failure")
	}
	if len(audit.calls) != 0 {
		t.Errorf("audit.Record called %d times, want 0 - a tier update that never persisted must not be audited", len(audit.calls))
	}
}

func TestService_ElevateTier_AuditFailurePropagates(t *testing.T) {
	target := &db.User{ID: "target-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{recordErr: errors.New("database unreachable")}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{IsSuperAdmin: true}

	err := svc.ElevateTier(context.Background(), actor, "target-1", db.TierDeveloper)
	if err == nil {
		t.Fatal("ElevateTier() succeeded despite an audit Record failure")
	}
	// The tier change is reverted rather than left unaudited - see
	// ElevateTier's doc comment and PLANNING.md Decisions Log.
	if target.Tier != db.TierReadOnly {
		t.Errorf("Tier = %q, want %q (reverted after the audit write failed)", target.Tier, db.TierReadOnly)
	}
	if target.ElevatedBy != nil {
		t.Errorf("ElevatedBy = %v, want nil (reverted to never-elevated)", *target.ElevatedBy)
	}
	if target.ElevatedAt != nil {
		t.Errorf("ElevatedAt = %v, want nil (reverted to never-elevated)", *target.ElevatedAt)
	}
	if len(store.updateTierCalls) != 2 {
		t.Fatalf("UpdateTier called %d times, want 2 (forward, then revert)", len(store.updateTierCalls))
	}
	if store.updateTierCalls[1].tier != db.TierReadOnly {
		t.Errorf("revert call tier = %q, want %q", store.updateTierCalls[1].tier, db.TierReadOnly)
	}
}

// TestService_ElevateTier_AuditFailure_RevertAlsoFails_StillReturnsAuditError
// confirms the original audit error - not a secondary revert error - is
// what ElevateTier returns when both writes fail, same defensive-failure
// coverage as the running_instances dispatch-recovery fix's own
// *_SetStatusAlsoFails tests.
func TestService_ElevateTier_AuditFailure_RevertAlsoFails_StillReturnsAuditError(t *testing.T) {
	target := &db.User{ID: "target-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	store.updateTierErr = errors.New("database unreachable")
	store.updateTierFailAfter = 1
	audit := &fakeAuditRecorder{recordErr: errors.New("audit database unreachable")}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{IsSuperAdmin: true}

	err := svc.ElevateTier(context.Background(), actor, "target-1", db.TierDeveloper)
	if err == nil {
		t.Fatal("ElevateTier() succeeded despite an audit Record failure")
	}
	if !strings.Contains(err.Error(), "audit database unreachable") {
		t.Errorf("ElevateTier() error = %v, want the original audit error, not the revert failure", err)
	}
}

func TestService_ListUsers_PermittedForAdmin(t *testing.T) {
	store := newFakeUserStore(
		&db.User{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin},
		&db.User{ID: "user-2", DisplayName: "Sam Developer", Tier: db.TierDeveloper},
	)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "user-1"}

	users, err := svc.ListUsers(context.Background(), actor)
	if err != nil {
		t.Fatalf("ListUsers() error: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("len(users) = %d, want 2", len(users))
	}
}

func TestService_ListUsers_PermittedForSuperAdmin(t *testing.T) {
	store := newFakeUserStore(&db.User{ID: "user-1", Tier: db.TierReadOnly})
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{IsSuperAdmin: true}

	users, err := svc.ListUsers(context.Background(), actor)
	if err != nil {
		t.Fatalf("ListUsers() error: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("len(users) = %d, want 1", len(users))
	}
}

func TestService_ListUsers_NotPermittedBelowAdmin(t *testing.T) {
	store := newFakeUserStore(&db.User{ID: "user-1", Tier: db.TierPowerDev})
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{Tier: db.TierPowerDev, UserID: "user-1"}

	_, err := svc.ListUsers(context.Background(), actor)
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("ListUsers() error = %v, want ErrNotPermitted", err)
	}
}

func TestService_ListUsers_StoreFailurePropagates(t *testing.T) {
	store := newFakeUserStore()
	store.listErr = errors.New("database unreachable")
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{IsSuperAdmin: true}

	_, err := svc.ListUsers(context.Background(), actor)
	if err == nil {
		t.Fatal("ListUsers() succeeded despite a store List failure")
	}
	if errors.Is(err, ErrNotPermitted) {
		t.Error("ListUsers() returned ErrNotPermitted for an infrastructure failure")
	}
}

func TestService_ListCapabilityGrants_PermittedForAdmin(t *testing.T) {
	overrides := &fakeOverrideStore{grants: map[string]map[db.Capability]bool{
		"pd-1": {db.CapabilityManageModelStore: true},
		"pd-2": {db.CapabilityManageProfileImage: true},
	}}
	svc := NewService(newFakeUserStore(), overrides, &fakeAuditRecorder{}, testLogger())

	grants, err := svc.ListCapabilityGrants(context.Background(), Actor{Tier: db.TierAdmin, UserID: "admin-1"})
	if err != nil {
		t.Fatalf("ListCapabilityGrants() error: %v", err)
	}
	if !grants["pd-1"][db.CapabilityManageModelStore] {
		t.Error("pd-1 should show manage_model_store granted")
	}
	if grants["pd-1"][db.CapabilityManageProfileImage] {
		t.Error("pd-1 should not show manage_profile_image granted")
	}
	if !grants["pd-2"][db.CapabilityManageProfileImage] {
		t.Error("pd-2 should show manage_profile_image granted")
	}
}

func TestService_ListCapabilityGrants_NotPermittedBelowAdmin(t *testing.T) {
	svc := NewService(newFakeUserStore(), &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())

	_, err := svc.ListCapabilityGrants(context.Background(), Actor{Tier: db.TierPowerDev, UserID: "pd-1"})
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("ListCapabilityGrants() error = %v, want ErrNotPermitted", err)
	}
}

func TestService_SetCapabilityGrants_NotPermittedBelowAdmin(t *testing.T) {
	overrides := &fakeOverrideStore{}
	svc := NewService(newFakeUserStore(), overrides, &fakeAuditRecorder{}, testLogger())

	err := svc.SetCapabilityGrants(context.Background(), Actor{Tier: db.TierPowerDev, UserID: "pd-1"}, "target-1", map[db.Capability]bool{db.CapabilityManageModelStore: true})
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("SetCapabilityGrants() error = %v, want ErrNotPermitted", err)
	}
	if len(overrides.grantCalls) != 0 {
		t.Error("Grant was called despite a not-permitted actor")
	}
}

func TestService_SetCapabilityGrants_GrantsNewCapability(t *testing.T) {
	overrides := &fakeOverrideStore{}
	audit := &fakeAuditRecorder{}
	svc := NewService(newFakeUserStore(), overrides, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.SetCapabilityGrants(context.Background(), actor, "target-1", map[db.Capability]bool{db.CapabilityManageProfileImage: true})
	if err != nil {
		t.Fatalf("SetCapabilityGrants() error: %v", err)
	}
	if !overrides.grants["target-1"][db.CapabilityManageProfileImage] {
		t.Error("manage_profile_image was not granted")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "granted_capability" {
		t.Fatalf("audit calls = %+v, want one granted_capability entry", audit.calls)
	}
	if audit.calls[0].objectID != "target-1" || audit.calls[0].detail["capability"] != "manage_profile_image" {
		t.Errorf("audit call = %+v, want object target-1 and detail capability=manage_profile_image", audit.calls[0])
	}
}

func TestService_SetCapabilityGrants_RevokesExistingCapability(t *testing.T) {
	overrides := &fakeOverrideStore{grants: map[string]map[db.Capability]bool{"target-1": {db.CapabilityManageModelStore: true}}}
	audit := &fakeAuditRecorder{}
	svc := NewService(newFakeUserStore(), overrides, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.SetCapabilityGrants(context.Background(), actor, "target-1", map[db.Capability]bool{db.CapabilityManageModelStore: false})
	if err != nil {
		t.Fatalf("SetCapabilityGrants() error: %v", err)
	}
	if overrides.grants["target-1"][db.CapabilityManageModelStore] {
		t.Error("manage_model_store was not revoked")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "revoked_capability" {
		t.Fatalf("audit calls = %+v, want one revoked_capability entry", audit.calls)
	}
}

// TestService_SetCapabilityGrants_NoOpResubmission_ProducesNoAuditEntries
// confirms resubmitting the same checked state as the Users page's grant
// form would (every known capability re-posted with its current state) is
// a no-op: no Grant/Revoke call, and critically no audit entry, since
// nothing actually changed.
func TestService_SetCapabilityGrants_NoOpResubmission_ProducesNoAuditEntries(t *testing.T) {
	overrides := &fakeOverrideStore{grants: map[string]map[db.Capability]bool{"target-1": {db.CapabilityManageModelStore: true}}}
	audit := &fakeAuditRecorder{}
	svc := NewService(newFakeUserStore(), overrides, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.SetCapabilityGrants(context.Background(), actor, "target-1", map[db.Capability]bool{
		db.CapabilityManageModelStore:   true,  // already granted
		db.CapabilityManageProfileImage: false, // already not granted
	})
	if err != nil {
		t.Fatalf("SetCapabilityGrants() error: %v", err)
	}
	if len(overrides.grantCalls) != 0 || len(overrides.revokeCalls) != 0 {
		t.Errorf("Grant/Revoke called despite no actual state change: grants=%v revokes=%v", overrides.grantCalls, overrides.revokeCalls)
	}
	if len(audit.calls) != 0 {
		t.Errorf("audit calls = %+v, want none for a no-op resubmission", audit.calls)
	}
}

func TestService_SetCapabilityGrants_AuditFailure_RevertsGrant(t *testing.T) {
	overrides := &fakeOverrideStore{}
	audit := &fakeAuditRecorder{recordErr: errors.New("database unreachable")}
	svc := NewService(newFakeUserStore(), overrides, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.SetCapabilityGrants(context.Background(), actor, "target-1", map[db.Capability]bool{db.CapabilityManageProfileImage: true})
	if err == nil {
		t.Fatal("SetCapabilityGrants() succeeded despite an audit Record failure")
	}
	if overrides.grants["target-1"][db.CapabilityManageProfileImage] {
		t.Error("the grant was not reverted after the audit write failed")
	}
	if len(overrides.revokeCalls) != 1 {
		t.Errorf("Revoke called %d times, want 1 (the revert)", len(overrides.revokeCalls))
	}
}

func TestService_SetCapabilityGrants_GetFailurePropagates(t *testing.T) {
	overrides := &fakeOverrideStore{getErr: errors.New("database unreachable")}
	svc := NewService(newFakeUserStore(), overrides, &fakeAuditRecorder{}, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.SetCapabilityGrants(context.Background(), actor, "target-1", map[db.Capability]bool{db.CapabilityManageProfileImage: true})
	if err == nil {
		t.Fatal("SetCapabilityGrants() succeeded despite a Get failure")
	}
	if len(overrides.grantCalls) != 0 {
		t.Error("Grant was called despite a Get failure")
	}
}

func TestService_CreateLocalAccount_PermittedForAdmin(t *testing.T) {
	store := newFakeUserStore()
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	user, err := svc.CreateLocalAccount(context.Background(), actor, "jsmith", "hunter2", "Jane Smith", db.TierDeveloper)
	if err != nil {
		t.Fatalf("CreateLocalAccount() error: %v", err)
	}
	if user.LocalUsername == nil || *user.LocalUsername != "jsmith" {
		t.Errorf("LocalUsername = %v, want %q", user.LocalUsername, "jsmith")
	}
	if user.Tier != db.TierDeveloper {
		t.Errorf("Tier = %q, want %q", user.Tier, db.TierDeveloper)
	}

	if len(audit.calls) != 1 {
		t.Fatalf("audit.Record called %d times, want 1", len(audit.calls))
	}
	if audit.calls[0].action != "created_local_account" {
		t.Errorf("audit action = %q, want %q", audit.calls[0].action, "created_local_account")
	}
}

func TestService_CreateLocalAccount_NotPermittedBelowAdmin(t *testing.T) {
	store := newFakeUserStore()
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{Tier: db.TierPowerDev, UserID: "user-1"}

	_, err := svc.CreateLocalAccount(context.Background(), actor, "jsmith", "hunter2", "Jane Smith", db.TierDeveloper)
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("CreateLocalAccount() error = %v, want ErrNotPermitted", err)
	}
}

func TestService_CreateLocalAccount_DuplicateUsername(t *testing.T) {
	username := "jsmith"
	existing := &db.User{ID: "existing-1", LocalUsername: &username, Tier: db.TierDeveloper}
	store := newFakeUserStore(existing)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{IsSuperAdmin: true}

	_, err := svc.CreateLocalAccount(context.Background(), actor, "jsmith", "hunter2", "Jane Smith", db.TierDeveloper)
	if !errors.Is(err, db.ErrLocalUsernameTaken) {
		t.Errorf("CreateLocalAccount() error = %v, want db.ErrLocalUsernameTaken", err)
	}
}

func TestService_ResetLocalAccountPassword_PermittedForAdmin(t *testing.T) {
	username := "jsmith"
	target := &db.User{ID: "target-1", LocalUsername: &username, Tier: db.TierDeveloper}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{Tier: db.TierAdmin, UserID: "admin-1"}

	err := svc.ResetLocalAccountPassword(context.Background(), actor, "target-1", "new-password")
	if err != nil {
		t.Fatalf("ResetLocalAccountPassword() error: %v", err)
	}
	if store.localHashByID["target-1"] == "" {
		t.Error("password hash not stored after ResetLocalAccountPassword()")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "reset_local_account_password" {
		t.Errorf("audit calls = %+v, want one reset_local_account_password call", audit.calls)
	}
}

func TestService_ResetLocalAccountPassword_NotPermittedBelowAdmin(t *testing.T) {
	username := "jsmith"
	target := &db.User{ID: "target-1", LocalUsername: &username, Tier: db.TierDeveloper}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{Tier: db.TierPowerDev, UserID: "user-1"}

	err := svc.ResetLocalAccountPassword(context.Background(), actor, "target-1", "new-password")
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("ResetLocalAccountPassword() error = %v, want ErrNotPermitted", err)
	}
}

func TestService_ResetLocalAccountPassword_TargetNotLocalAccount(t *testing.T) {
	adSID := "S-1-5-21-1"
	target := &db.User{ID: "target-1", ADSID: &adSID, Tier: db.TierDeveloper}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{IsSuperAdmin: true}

	err := svc.ResetLocalAccountPassword(context.Background(), actor, "target-1", "new-password")
	if !errors.Is(err, ErrNotLocalAccount) {
		t.Errorf("ResetLocalAccountPassword() error = %v, want ErrNotLocalAccount", err)
	}
}

func TestService_UpdateDisplayName_Self(t *testing.T) {
	username := "jsmith"
	target := &db.User{ID: "user-1", LocalUsername: &username, DisplayName: "Old Name"}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	err := svc.UpdateDisplayName(context.Background(), actor, "New Name")
	if err != nil {
		t.Fatalf("UpdateDisplayName() error: %v", err)
	}
	if target.DisplayName != "New Name" {
		t.Errorf("DisplayName = %q, want %q", target.DisplayName, "New Name")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "updated_display_name" {
		t.Errorf("audit calls = %+v, want one updated_display_name call", audit.calls)
	}
}

func TestService_UpdateDisplayName_NotLocalAccount(t *testing.T) {
	adSID := "S-1-5-21-1"
	target := &db.User{ID: "user-1", ADSID: &adSID, DisplayName: "Old Name"}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	err := svc.UpdateDisplayName(context.Background(), actor, "New Name")
	if !errors.Is(err, ErrNotLocalAccount) {
		t.Errorf("UpdateDisplayName() error = %v, want ErrNotLocalAccount", err)
	}
}

func TestService_ChangeOwnPassword_Success(t *testing.T) {
	username := "jsmith"
	target := &db.User{ID: "user-1", LocalUsername: &username}
	store := newFakeUserStore(target)
	currentHash, err := auth.HashPassword("old-password")
	if err != nil {
		t.Fatalf("auth.HashPassword() error: %v", err)
	}
	store.localHashByID["user-1"] = currentHash
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	err = svc.ChangeOwnPassword(context.Background(), actor, "old-password", "new-password")
	if err != nil {
		t.Fatalf("ChangeOwnPassword() error: %v", err)
	}

	ok, err := auth.VerifyPassword("new-password", store.localHashByID["user-1"])
	if err != nil {
		t.Fatalf("auth.VerifyPassword() error: %v", err)
	}
	if !ok {
		t.Error("stored hash does not verify against the new password")
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "changed_own_password" {
		t.Errorf("audit calls = %+v, want one changed_own_password call", audit.calls)
	}
}

func TestService_ChangeOwnPassword_WrongCurrentPassword(t *testing.T) {
	username := "jsmith"
	target := &db.User{ID: "user-1", LocalUsername: &username}
	store := newFakeUserStore(target)
	currentHash, err := auth.HashPassword("old-password")
	if err != nil {
		t.Fatalf("auth.HashPassword() error: %v", err)
	}
	store.localHashByID["user-1"] = currentHash
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	err = svc.ChangeOwnPassword(context.Background(), actor, "wrong-password", "new-password")
	if !errors.Is(err, ErrWrongPassword) {
		t.Errorf("ChangeOwnPassword() error = %v, want ErrWrongPassword", err)
	}
}

func TestService_UpdateOwnTheme_Success(t *testing.T) {
	target := &db.User{ID: "user-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	preset := db.ThemePresetTronDark
	statusPalette := db.ThemeStatusPaletteLight
	colors := map[string]string{"--color-primary": "#4dd8ff"}

	err := svc.UpdateOwnTheme(context.Background(), actor, &preset, colors, &statusPalette)
	if err != nil {
		t.Fatalf("UpdateOwnTheme() error: %v", err)
	}
	if target.ThemePreset == nil || *target.ThemePreset != preset {
		t.Errorf("ThemePreset = %v, want %q", target.ThemePreset, preset)
	}
	if target.ThemeStatusPalette == nil || *target.ThemeStatusPalette != statusPalette {
		t.Errorf("ThemeStatusPalette = %v, want %q", target.ThemeStatusPalette, statusPalette)
	}
	if string(target.ThemeCustomColors) != `{"--color-primary":"#4dd8ff"}` {
		t.Errorf("ThemeCustomColors = %s, want the single primary override", target.ThemeCustomColors)
	}
	if len(audit.calls) != 1 || audit.calls[0].action != "updated_own_theme" {
		t.Errorf("audit calls = %+v, want one updated_own_theme call", audit.calls)
	}
}

func TestService_UpdateOwnTheme_ClearsToSystemDefault(t *testing.T) {
	priorPreset := db.ThemePresetMatrixDark
	target := &db.User{ID: "user-1", Tier: db.TierReadOnly, ThemePreset: &priorPreset, ThemeCustomColors: []byte(`{}`)}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	err := svc.UpdateOwnTheme(context.Background(), actor, nil, nil, nil)
	if err != nil {
		t.Fatalf("UpdateOwnTheme() error: %v", err)
	}
	if target.ThemePreset != nil {
		t.Errorf("ThemePreset = %v, want nil (inherit system default)", *target.ThemePreset)
	}
}

func TestService_UpdateOwnTheme_SuperAdminNotPermitted(t *testing.T) {
	store := newFakeUserStore()
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{IsSuperAdmin: true}

	err := svc.UpdateOwnTheme(context.Background(), actor, nil, nil, nil)
	if !errors.Is(err, ErrNotPermitted) {
		t.Errorf("UpdateOwnTheme() error = %v, want ErrNotPermitted", err)
	}
}

func TestService_UpdateOwnTheme_UnknownPreset(t *testing.T) {
	target := &db.User{ID: "user-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	bogus := db.ThemePreset("not-a-real-preset")
	err := svc.UpdateOwnTheme(context.Background(), actor, &bogus, nil, nil)
	if !errors.Is(err, ErrInvalidTheme) {
		t.Errorf("UpdateOwnTheme() error = %v, want ErrInvalidTheme", err)
	}
}

func TestService_UpdateOwnTheme_UnknownColorKey(t *testing.T) {
	target := &db.User{ID: "user-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	err := svc.UpdateOwnTheme(context.Background(), actor, nil, map[string]string{"--color-status-failed": "#ff0000"}, nil)
	if !errors.Is(err, ErrInvalidTheme) {
		t.Errorf("UpdateOwnTheme() error = %v, want ErrInvalidTheme (status colors are locked)", err)
	}
}

func TestService_UpdateOwnTheme_MalformedHex(t *testing.T) {
	target := &db.User{ID: "user-1", Tier: db.TierReadOnly}
	store := newFakeUserStore(target)
	svc := NewService(store, &fakeOverrideStore{}, &fakeAuditRecorder{}, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	for _, bad := range []string{"red", "#fff", "#gggggg", "#ffffff; } body { display:none"} {
		err := svc.UpdateOwnTheme(context.Background(), actor, nil, map[string]string{"--color-primary": bad}, nil)
		if !errors.Is(err, ErrInvalidTheme) {
			t.Errorf("UpdateOwnTheme() with color %q error = %v, want ErrInvalidTheme", bad, err)
		}
	}
}

func TestService_UpdateOwnTheme_AuditFailure_Reverts(t *testing.T) {
	priorPreset := db.ThemePresetCarbonDark
	target := &db.User{ID: "user-1", Tier: db.TierReadOnly, ThemePreset: &priorPreset, ThemeCustomColors: []byte(`{}`)}
	store := newFakeUserStore(target)
	audit := &fakeAuditRecorder{recordErr: errors.New("database unreachable")}
	svc := NewService(store, &fakeOverrideStore{}, audit, testLogger())
	actor := Actor{UserID: "user-1", Tier: db.TierReadOnly}

	newPreset := db.ThemePresetAmethystDark
	err := svc.UpdateOwnTheme(context.Background(), actor, &newPreset, nil, nil)
	if err == nil {
		t.Fatal("UpdateOwnTheme() succeeded despite an audit Record failure")
	}
	if target.ThemePreset == nil || *target.ThemePreset != priorPreset {
		t.Errorf("ThemePreset = %v, want %q (reverted after the audit write failed)", target.ThemePreset, priorPreset)
	}
	if len(store.updateThemeCalls) != 2 {
		t.Fatalf("UpdateTheme called %d times, want 2 (forward, then revert)", len(store.updateThemeCalls))
	}
}
