// SPDX-License-Identifier: AGPL-3.0-or-later

package rbac

import (
	"fmt"
	"testing"

	"github.com/1kaius1/Sparky/internal/db"
)

var allTiers = []db.Tier{db.TierReadOnly, db.TierDeveloper, db.TierPowerDev, db.TierAdmin}

func TestCanElevate_SuperAdmin_AlwaysPermitted(t *testing.T) {
	actor := Actor{IsSuperAdmin: true}

	for _, from := range allTiers {
		for _, to := range allTiers {
			if !CanElevate(actor, from, to) {
				t.Errorf("CanElevate(SuperAdmin, %q, %q) = false, want true", from, to)
			}
		}
	}
}

func TestCanElevate_Admin_ExhaustiveMatrix(t *testing.T) {
	actor := Actor{Tier: db.TierAdmin}

	// want[from][to] - every (from, to) pair across all four tiers.
	// Admin's authority is exactly one step, either direction, strictly
	// within {read_only, developer, power_dev} - see SCHEMA.md Users,
	// Elevation rules. Admin tier as either endpoint is always refused.
	want := map[db.Tier]map[db.Tier]bool{
		db.TierReadOnly: {
			db.TierReadOnly:  false, // no-op
			db.TierDeveloper: true,  // single-step promotion
			db.TierPowerDev:  false, // skips a step
			db.TierAdmin:     false, // Admin tier is out of range
		},
		db.TierDeveloper: {
			db.TierReadOnly:  true, // single-step demotion
			db.TierDeveloper: false,
			db.TierPowerDev:  true, // single-step promotion
			db.TierAdmin:     false,
		},
		db.TierPowerDev: {
			db.TierReadOnly:  false, // skips a step
			db.TierDeveloper: true,  // single-step demotion
			db.TierPowerDev:  false,
			db.TierAdmin:     false,
		},
		db.TierAdmin: {
			db.TierReadOnly:  false, // Admin can't touch an existing Admin at all
			db.TierDeveloper: false,
			db.TierPowerDev:  false,
			db.TierAdmin:     false,
		},
	}

	for _, from := range allTiers {
		for _, to := range allTiers {
			got := CanElevate(actor, from, to)
			if got != want[from][to] {
				t.Errorf("CanElevate(Admin, %q, %q) = %v, want %v", from, to, got, want[from][to])
			}
		}
	}
}

func TestCanElevate_NonAdminActors_NeverPermitted(t *testing.T) {
	for _, actorTier := range []db.Tier{db.TierReadOnly, db.TierDeveloper, db.TierPowerDev} {
		actor := Actor{Tier: actorTier}
		t.Run(string(actorTier), func(t *testing.T) {
			for _, from := range allTiers {
				for _, to := range allTiers {
					if CanElevate(actor, from, to) {
						t.Errorf("CanElevate(%q, %q, %q) = true, want false", actorTier, from, to)
					}
				}
			}
		})
	}
}

func TestCanManageNodes(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanManageNodes(tt.actor)
			if got != tt.want {
				t.Errorf("CanManageNodes() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanImportModels(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanImportModels(tt.actor)
			if got != tt.want {
				t.Errorf("CanImportModels() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanViewAuditLog(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanViewAuditLog(tt.actor)
			if got != tt.want {
				t.Errorf("CanViewAuditLog() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanViewUsers(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanViewUsers(tt.actor)
			if got != tt.want {
				t.Errorf("CanViewUsers() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanManageStaleContainers(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanManageStaleContainers(tt.actor)
			if got != tt.want {
				t.Errorf("CanManageStaleContainers() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanSetUserEmail(t *testing.T) {
	for _, tt := range []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	} {
		if got := CanSetUserEmail(tt.actor); got != tt.want {
			t.Errorf("CanSetUserEmail(%+v) = %v, want %v", tt.actor, got, tt.want)
		}
	}
}

func TestCanManageEmail(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanManageEmail(tt.actor)
			if got != tt.want {
				t.Errorf("CanManageEmail() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanViewSettings(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanViewSettings(tt.actor)
			if got != tt.want {
				t.Errorf("CanViewSettings() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanManageProfiles(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, true},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanManageProfiles(tt.actor)
			if got != tt.want {
				t.Errorf("CanManageProfiles() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Host-level container options are narrower than editing a profile: PowerDev
// can do the latter and not the former, and no override widens it.
func TestCanSetHostContainerOptions(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			if got := CanSetHostContainerOptions(tt.actor); got != tt.want {
				t.Errorf("CanSetHostContainerOptions() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanEditNodeComment(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, true},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanEditNodeComment(tt.actor)
			if got != tt.want {
				t.Errorf("CanEditNodeComment() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanLaunchInstances(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, true},
		{Actor{Tier: db.TierDeveloper}, true},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanLaunchInstances(tt.actor)
			if got != tt.want {
				t.Errorf("CanLaunchInstances() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanViewInstanceLogs(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, true},
		{Actor{Tier: db.TierDeveloper}, true},
		{Actor{Tier: db.TierReadOnly}, false},
		{Actor{}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			if got := CanViewInstanceLogs(tt.actor); got != tt.want {
				t.Errorf("CanViewInstanceLogs() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanManageModelStore(t *testing.T) {
	tests := []struct {
		actor       Actor
		hasOverride bool
		want        bool
	}{
		{Actor{IsSuperAdmin: true}, false, true},
		{Actor{IsSuperAdmin: true}, true, true},
		{Actor{Tier: db.TierAdmin}, false, true},
		{Actor{Tier: db.TierAdmin}, true, true},
		{Actor{Tier: db.TierPowerDev}, true, true},
		{Actor{Tier: db.TierPowerDev}, false, false},
		{Actor{Tier: db.TierDeveloper}, true, false},
		{Actor{Tier: db.TierDeveloper}, false, false},
		{Actor{Tier: db.TierReadOnly}, true, false},
		{Actor{Tier: db.TierReadOnly}, false, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v,override=%v", tt.actor.Tier, tt.actor.IsSuperAdmin, tt.hasOverride)
		t.Run(name, func(t *testing.T) {
			got := CanManageModelStore(tt.actor, tt.hasOverride)
			if got != tt.want {
				t.Errorf("CanManageModelStore() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanFreeTypeProfileImage(t *testing.T) {
	tests := []struct {
		actor       Actor
		hasOverride bool
		want        bool
	}{
		{Actor{IsSuperAdmin: true}, false, true},
		{Actor{IsSuperAdmin: true}, true, true},
		{Actor{Tier: db.TierAdmin}, false, true},
		{Actor{Tier: db.TierAdmin}, true, true},
		{Actor{Tier: db.TierPowerDev}, true, true},
		{Actor{Tier: db.TierPowerDev}, false, false},
		{Actor{Tier: db.TierDeveloper}, true, false},
		{Actor{Tier: db.TierDeveloper}, false, false},
		{Actor{Tier: db.TierReadOnly}, true, false},
		{Actor{Tier: db.TierReadOnly}, false, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v,override=%v", tt.actor.Tier, tt.actor.IsSuperAdmin, tt.hasOverride)
		t.Run(name, func(t *testing.T) {
			got := CanFreeTypeProfileImage(tt.actor, tt.hasOverride)
			if got != tt.want {
				t.Errorf("CanFreeTypeProfileImage() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanManageCapabilityGrants(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			if got := CanManageCapabilityGrants(tt.actor); got != tt.want {
				t.Errorf("CanManageCapabilityGrants() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCanManageGroupsAndLocalMembers(t *testing.T) {
	tests := []struct {
		actor        Actor
		wantGroups   bool
		wantLocalAdd bool
	}{
		{Actor{IsSuperAdmin: true}, true, true},
		{Actor{Tier: db.TierAdmin}, true, true},
		{Actor{Tier: db.TierPowerDev}, true, false},
		{Actor{Tier: db.TierDeveloper}, false, false},
		{Actor{Tier: db.TierReadOnly}, false, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			if got := CanManageGroups(tt.actor); got != tt.wantGroups {
				t.Errorf("CanManageGroups() = %v, want %v", got, tt.wantGroups)
			}
			if got := CanManageGroupLocalMembers(tt.actor); got != tt.wantLocalAdd {
				t.Errorf("CanManageGroupLocalMembers() = %v, want %v", got, tt.wantLocalAdd)
			}
		})
	}
}

func TestCanResolveAnyAlert(t *testing.T) {
	tests := []struct {
		actor Actor
		want  bool
	}{
		{Actor{IsSuperAdmin: true}, true},
		{Actor{Tier: db.TierAdmin}, true},
		{Actor{Tier: db.TierPowerDev}, false},
		{Actor{Tier: db.TierDeveloper}, false},
		{Actor{Tier: db.TierReadOnly}, false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("tier=%s,superadmin=%v", tt.actor.Tier, tt.actor.IsSuperAdmin)
		t.Run(name, func(t *testing.T) {
			got := CanResolveAnyAlert(tt.actor)
			if got != tt.want {
				t.Errorf("CanResolveAnyAlert() = %v, want %v", got, tt.want)
			}
		})
	}
}
