// SPDX-License-Identifier: AGPL-3.0-or-later

package rbac

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/db"
)

// ErrNotPermitted is returned when an actor attempts an action CanElevate
// or CanManageModelStore would refuse.
var ErrNotPermitted = errors.New("not permitted")

// ErrNotLocalAccount is returned by ResetLocalAccountPassword,
// UpdateDisplayName, and ChangeOwnPassword when the target user row has no
// local_username at all - an AD-backed account has no local password for
// any of these operations to act on.
var ErrNotLocalAccount = errors.New("not a local account")

// ErrWrongPassword is returned by ChangeOwnPassword when currentPassword
// does not match the account's stored hash.
var ErrWrongPassword = errors.New("wrong current password")

// userStore is the subset of *db.UserRepository this package needs,
// narrow enough to fake in tests without a real Postgres instance - same
// pattern as internal/httpapi's userStore and internal/auth's ldapConn.
type userStore interface {
	FindByID(ctx context.Context, id string) (*db.User, error)
	UpdateTier(ctx context.Context, id string, tier db.Tier, elevatedBy *string, elevatedAt *time.Time) error
	List(ctx context.Context) ([]*db.User, error)
	CreateLocal(ctx context.Context, username, passwordHash, displayName string, tier db.Tier) (*db.User, error)
	FindByLocalUsername(ctx context.Context, username string) (*db.User, string, error)
	UpdateDisplayName(ctx context.Context, id, displayName string) error
	UpdateLocalPassword(ctx context.Context, id, passwordHash string) error
	UpdateTheme(ctx context.Context, id string, preset *db.ThemePreset, customColors json.RawMessage, statusPalette *db.ThemeStatusPalette) error
}

// auditRecorder is the subset of *audit.Recorder this package needs,
// narrow enough to fake in tests without a real Postgres instance - same
// pattern as userStore. Defined here rather than importing internal/audit
// directly, matching how the rest of this codebase keeps dependency
// interfaces local to the consuming package.
type auditRecorder interface {
	Record(ctx context.Context, actorID *string, isSuperAdminAction bool, action, objectType, objectID string, detail map[string]any) error
}

// overrideStore is the subset of *db.PermissionOverrideRepository this
// package needs. Unlike internal/transfers' and internal/profiles' own
// overrideStore (read-only, Get only), this one also writes: rbac.Service
// is the one place that grants or revokes a capability - every other
// package only ever reads one back with Get to decide its own behavior.
type overrideStore interface {
	Get(ctx context.Context, userID string, capability db.Capability) (*db.PermissionOverride, error)
	Grant(ctx context.Context, userID string, capability db.Capability, grantedBy string) (*db.PermissionOverride, error)
	Revoke(ctx context.Context, userID string, capability db.Capability) error
	ListGrants(ctx context.Context) ([]*db.PermissionOverride, error)
}

// KnownCapabilities is every permission-override capability the Users &
// permissions page's grant/revoke UI offers, in display order. Adding a
// capability elsewhere in the codebase (a new db.Capability constant) also
// needs a row here before an Admin can grant it through the UI.
var KnownCapabilities = []struct {
	Value db.Capability
	Label string
}{
	{db.CapabilityManageModelStore, "Manage model store (download/delete)"},
	{db.CapabilityManageProfileImage, "Set a custom profile container image"},
}

// Service is the RBAC orchestration layer: check a rule, then persist the
// decision. See CLAUDE.md's Handler -> Service Layer -> Repository
// pattern - callers should never call UserRepository.UpdateTier directly;
// this is the only path a tier change should take.
type Service struct {
	users     userStore
	overrides overrideStore
	audit     auditRecorder
	logger    *log.Logger
}

// NewService constructs a Service. logger is used only by ElevateTier's
// and SetCapabilityGrants' best-effort revert-on-audit-failure paths,
// which - like lifecycle.NewService's own logger dependency - have no
// return value to propagate a secondary failure through.
func NewService(users userStore, overrides overrideStore, audit auditRecorder, logger *log.Logger) *Service {
	return &Service{users: users, overrides: overrides, audit: audit, logger: logger}
}

// ElevateTier changes targetUserID's tier to toTier, if actor is permitted
// to. The target's current tier is looked up fresh rather than trusted
// from the caller, so the rule check is always against real state.
//
// A permitted elevation is always audited ("elevated_user" - see
// SCHEMA.md Audit log) after it persists, including when actor is the
// SuperAdmin - see ARCHITECTURE.md's "no exceptions" audit guarantee. This
// package does not use a database transaction spanning both writes - no
// such cross-repository pattern exists anywhere in this codebase, and the
// failure mode (the audit Postgres write itself failing immediately after
// a successful update) is rare enough not to warrant building one. Instead,
// an audit write failure reverts the tier change rather than leaving an
// unaudited elevation in place - see the revert block below.
func (s *Service) ElevateTier(ctx context.Context, actor Actor, targetUserID string, toTier db.Tier) error {
	target, err := s.users.FindByID(ctx, targetUserID)
	if err != nil {
		return fmt.Errorf("find target user: %w", err)
	}

	if !CanElevate(actor, target.Tier, toTier) {
		return ErrNotPermitted
	}

	// Captured before UpdateTier runs, not read back off target
	// afterward - target may be the same backing value UpdateTier just
	// changed, depending on the userStore implementation. fromElevatedBy/
	// fromElevatedAt let a revert below restore the exact prior state,
	// including nil/NULL for a user who was never previously elevated.
	fromTier := target.Tier
	fromElevatedBy := target.ElevatedBy
	fromElevatedAt := target.ElevatedAt

	var elevatedBy *string
	if !actor.IsSuperAdmin {
		elevatedBy = &actor.UserID
	}
	now := time.Now().UTC()

	if err := s.users.UpdateTier(ctx, targetUserID, toTier, elevatedBy, &now); err != nil {
		return fmt.Errorf("update tier: %w", err)
	}

	detail := map[string]any{
		"from_tier": string(fromTier),
		"to_tier":   string(toTier),
	}
	if err := s.audit.Record(ctx, elevatedBy, actor.IsSuperAdmin, "elevated_user", "user", targetUserID, detail); err != nil {
		auditErr := fmt.Errorf("record audit: %w", err)
		// The tier change already persisted but was never audited - revert
		// it rather than leaving an unaudited elevation in place (CLAUDE.md
		// Audit Logging: every state-changing action must be audited, no
		// exceptions). Best-effort: log and still return auditErr if the
		// revert itself also fails, same precedent as the running_instances
		// dispatch-recovery fix (PLANNING.md Decisions Log, 2026-08-16).
		if revertErr := s.users.UpdateTier(ctx, targetUserID, fromTier, fromElevatedBy, fromElevatedAt); revertErr != nil {
			s.logger.Printf("rbac: revert tier for user %s after audit failure: %v", targetUserID, revertErr)
		}
		return auditErr
	}
	return nil
}

// ListUsers returns every user, ordered by display name, if actor is
// permitted to view the Users & permissions roster - see
// rbac.CanViewUsers. The RBAC check lives here, not only at the HTTP
// layer, matching audit.Recorder.List's own reasoning: the guarantee
// travels with the method regardless of caller. Returns ErrNotPermitted
// if actor is not permitted - this is a read of the full roster (AD SID,
// tier, elevation history), not the narrower per-ID FindByID lookup every
// RBAC-gated handler already does to resolve its own actor, so it gets
// its own check rather than reusing CanManageNodes or CanViewAuditLog.
func (s *Service) ListUsers(ctx context.Context, actor Actor) ([]*db.User, error) {
	if !CanViewUsers(actor) {
		return nil, ErrNotPermitted
	}

	users, err := s.users.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

// ListCapabilityGrants returns every PowerDev's current permission-override
// grants, keyed by user ID then capability, if actor is permitted to view
// the Users & permissions roster - same floor as ListUsers (CanViewUsers),
// since this is the same page's own data. A user with no row for a
// capability is simply absent from that capability's inner map, not
// present with a false value - callers should treat a missing entry as
// not granted.
func (s *Service) ListCapabilityGrants(ctx context.Context, actor Actor) (map[string]map[db.Capability]bool, error) {
	if !CanViewUsers(actor) {
		return nil, ErrNotPermitted
	}

	overrides, err := s.overrides.ListGrants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list permission overrides: %w", err)
	}

	grants := make(map[string]map[db.Capability]bool, len(overrides))
	for _, o := range overrides {
		if grants[o.UserID] == nil {
			grants[o.UserID] = make(map[db.Capability]bool, len(KnownCapabilities))
		}
		grants[o.UserID][o.Capability] = true
	}
	return grants, nil
}

// SetCapabilityGrants grants or revokes permission-override capabilities
// for targetUserID in one call, if actor is permitted to
// (CanManageCapabilityGrants) - granted holds the desired end state for
// every capability it mentions; a capability it doesn't mention is left
// alone. Each capability's current state is looked up fresh (never trusted
// from the caller, same principle ElevateTier already states) and only a
// capability whose state actually changes is written and audited
// ("granted_capability"/"revoked_capability" - see SCHEMA.md Permission
// overrides) - resubmitting the same state produces no audit entries. Each
// change is audited immediately after it persists; an audit failure
// reverts that one capability's change rather than leaving it unaudited
// (CLAUDE.md Audit Logging), same best-effort revert-and-log pattern as
// ElevateTier.
func (s *Service) SetCapabilityGrants(ctx context.Context, actor Actor, targetUserID string, granted map[db.Capability]bool) error {
	if !CanManageCapabilityGrants(actor) {
		return ErrNotPermitted
	}

	var grantedBy *string
	if !actor.IsSuperAdmin {
		grantedBy = &actor.UserID
	}

	for capability, wantGranted := range granted {
		_, err := s.overrides.Get(ctx, targetUserID, capability)
		hasGrant := err == nil
		if err != nil && !errors.Is(err, db.ErrPermissionOverrideNotFound) {
			return fmt.Errorf("check %s override: %w", capability, err)
		}
		if wantGranted == hasGrant {
			continue
		}

		detail := map[string]any{"capability": string(capability)}
		if wantGranted {
			var by string
			if grantedBy != nil {
				by = *grantedBy
			}
			if _, err := s.overrides.Grant(ctx, targetUserID, capability, by); err != nil {
				return fmt.Errorf("grant %s: %w", capability, err)
			}
			if err := s.audit.Record(ctx, grantedBy, actor.IsSuperAdmin, "granted_capability", "user", targetUserID, detail); err != nil {
				auditErr := fmt.Errorf("record audit: %w", err)
				if revertErr := s.overrides.Revoke(ctx, targetUserID, capability); revertErr != nil {
					s.logger.Printf("rbac: revert grant of %s for user %s after audit failure: %v", capability, targetUserID, revertErr)
				}
				return auditErr
			}
		} else {
			if err := s.overrides.Revoke(ctx, targetUserID, capability); err != nil {
				return fmt.Errorf("revoke %s: %w", capability, err)
			}
			if err := s.audit.Record(ctx, grantedBy, actor.IsSuperAdmin, "revoked_capability", "user", targetUserID, detail); err != nil {
				auditErr := fmt.Errorf("record audit: %w", err)
				var by string
				if grantedBy != nil {
					by = *grantedBy
				}
				if _, revertErr := s.overrides.Grant(ctx, targetUserID, capability, by); revertErr != nil {
					s.logger.Printf("rbac: revert revoke of %s for user %s after audit failure: %v", capability, targetUserID, revertErr)
				}
				return auditErr
			}
		}
	}
	return nil
}

// CreateLocalAccount creates a new local-only account, if actor is
// permitted to - see rbac.CanCreateLocalAccount. Returns
// db.ErrLocalUsernameTaken unchanged (not wrapped) if username is already in
// use, so a caller can distinguish it from any other failure and surface it
// as a form validation error rather than a generic one.
func (s *Service) CreateLocalAccount(ctx context.Context, actor Actor, username, password, displayName string, tier db.Tier) (*db.User, error) {
	if !CanCreateLocalAccount(actor) {
		return nil, ErrNotPermitted
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.users.CreateLocal(ctx, username, hash, displayName, tier)
	if err != nil {
		if errors.Is(err, db.ErrLocalUsernameTaken) {
			return nil, db.ErrLocalUsernameTaken
		}
		return nil, fmt.Errorf("create local account: %w", err)
	}

	var actorID *string
	if !actor.IsSuperAdmin {
		actorID = &actor.UserID
	}
	detail := map[string]any{
		"local_username": username,
		"tier":           string(tier),
	}
	if err := s.audit.Record(ctx, actorID, actor.IsSuperAdmin, "created_local_account", "user", user.ID, detail); err != nil {
		return nil, fmt.Errorf("record audit: %w", err)
	}
	return user, nil
}

// ResetLocalAccountPassword sets targetUserID's password to newPassword, if
// actor is permitted to - see rbac.CanResetLocalAccountPassword. Returns
// ErrNotLocalAccount if the target row has no local_username - an AD-backed
// account has no local password here to reset.
func (s *Service) ResetLocalAccountPassword(ctx context.Context, actor Actor, targetUserID, newPassword string) error {
	if !CanResetLocalAccountPassword(actor) {
		return ErrNotPermitted
	}

	target, err := s.users.FindByID(ctx, targetUserID)
	if err != nil {
		return fmt.Errorf("find target user: %w", err)
	}
	if target.LocalUsername == nil {
		return ErrNotLocalAccount
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := s.users.UpdateLocalPassword(ctx, targetUserID, hash); err != nil {
		return fmt.Errorf("update local password: %w", err)
	}

	var actorID *string
	if !actor.IsSuperAdmin {
		actorID = &actor.UserID
	}
	if err := s.audit.Record(ctx, actorID, actor.IsSuperAdmin, "reset_local_account_password", "user", targetUserID, nil); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// UpdateDisplayName changes actor's own display name - self-service, no
// tier gate, but re-verifies actor's own user row actually has a
// local_username before writing (the real enforcement boundary, not just
// the HTTP layer's Identity.IsLocalAccount check) - an AD-backed account's
// display name is refreshed from AD at every login instead, see SCHEMA.md
// Users.
func (s *Service) UpdateDisplayName(ctx context.Context, actor Actor, displayName string) error {
	target, err := s.users.FindByID(ctx, actor.UserID)
	if err != nil {
		return fmt.Errorf("find actor user: %w", err)
	}
	if target.LocalUsername == nil {
		return ErrNotLocalAccount
	}

	if err := s.users.UpdateDisplayName(ctx, actor.UserID, displayName); err != nil {
		return fmt.Errorf("update display name: %w", err)
	}

	if err := s.audit.Record(ctx, &actor.UserID, false, "updated_display_name", "user", actor.UserID, nil); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// ChangeOwnPassword changes actor's own password, after verifying
// currentPassword against the stored hash - self-service, same
// local-account-only enforcement boundary as UpdateDisplayName. Returns
// ErrWrongPassword if currentPassword does not match.
func (s *Service) ChangeOwnPassword(ctx context.Context, actor Actor, currentPassword, newPassword string) error {
	target, err := s.users.FindByID(ctx, actor.UserID)
	if err != nil {
		return fmt.Errorf("find actor user: %w", err)
	}
	if target.LocalUsername == nil {
		return ErrNotLocalAccount
	}

	_, hash, err := s.users.FindByLocalUsername(ctx, *target.LocalUsername)
	if err != nil {
		return fmt.Errorf("find actor local credentials: %w", err)
	}
	ok, err := auth.VerifyPassword(currentPassword, hash)
	if err != nil {
		return fmt.Errorf("verify current password: %w", err)
	}
	if !ok {
		return ErrWrongPassword
	}

	newHash, err := auth.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}
	if err := s.users.UpdateLocalPassword(ctx, actor.UserID, newHash); err != nil {
		return fmt.Errorf("update local password: %w", err)
	}

	if err := s.audit.Record(ctx, &actor.UserID, false, "changed_own_password", "user", actor.UserID, nil); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// UpdateOwnTheme changes actor's own theme preference - self-service, any
// tier (unlike UpdateDisplayName/ChangeOwnPassword, this is a preference,
// not a local-account identity/credential action, so no LocalUsername
// gate applies - see SCHEMA.md Users). preset == nil clears back to
// "inherit the system default"; statusPalette == nil clears back to
// "auto-derive from the resolved preset's family". Rejects a SuperAdmin
// actor outright: the break-glass identity is not a Users row (SCHEMA.md
// Break-glass credential), so there is nothing to persist a preference
// to - a break-glass session always renders the system default theme.
//
// Follows ElevateTier's own revert-on-audit-failure pattern: capture the
// actor's prior theme state before writing, and if the audit write itself
// fails, best-effort revert the persisted change rather than leave an
// unaudited theme change in place (CLAUDE.md Audit Logging: every
// state-changing action must be audited, no exceptions).
func (s *Service) UpdateOwnTheme(ctx context.Context, actor Actor, preset *db.ThemePreset, customColors map[string]string, statusPalette *db.ThemeStatusPalette) error {
	if actor.IsSuperAdmin {
		return ErrNotPermitted
	}
	if preset != nil && !ValidThemePreset(*preset) {
		return fmt.Errorf("%w: unknown preset %q", ErrInvalidTheme, *preset)
	}
	if statusPalette != nil && !ValidThemeStatusPalette(*statusPalette) {
		return fmt.Errorf("%w: unknown status palette %q", ErrInvalidTheme, *statusPalette)
	}
	colorsJSON, err := ValidateThemeCustomColors(customColors)
	if err != nil {
		return err
	}

	target, err := s.users.FindByID(ctx, actor.UserID)
	if err != nil {
		return fmt.Errorf("find actor user: %w", err)
	}
	fromPreset := target.ThemePreset
	fromCustomColors := target.ThemeCustomColors
	fromStatusPalette := target.ThemeStatusPalette

	if err := s.users.UpdateTheme(ctx, actor.UserID, preset, colorsJSON, statusPalette); err != nil {
		return fmt.Errorf("update theme: %w", err)
	}

	detail := map[string]any{"custom_color_count": len(customColors)}
	if preset != nil {
		detail["preset"] = string(*preset)
	}
	if statusPalette != nil {
		detail["status_palette"] = string(*statusPalette)
	}
	if err := s.audit.Record(ctx, &actor.UserID, false, "updated_own_theme", "user", actor.UserID, detail); err != nil {
		auditErr := fmt.Errorf("record audit: %w", err)
		if revertErr := s.users.UpdateTheme(ctx, actor.UserID, fromPreset, fromCustomColors, fromStatusPalette); revertErr != nil {
			s.logger.Printf("rbac: revert theme for user %s after audit failure: %v", actor.UserID, revertErr)
		}
		return auditErr
	}
	return nil
}
