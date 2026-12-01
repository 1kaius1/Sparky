//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"context"
	"time"

	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/db"
)

// SeedNode registers a node directly through the repository layer (never
// raw SQL) and returns it along with its plaintext bearer token - the one
// moment that token exists in the clear, same as a real registration.
func (e *Env) SeedNode(name string, backend db.RuntimeBackend, gpuMemoryGB, cpuMemoryGB float64) (*db.Node, string) {
	e.t.Helper()
	token, err := auth.GenerateNodeToken()
	if err != nil {
		e.t.Fatalf("generate node token: %v", err)
	}
	node, err := db.NewNodeRepository(e.pool).Create(context.Background(), name, name+".local", "10.0.0.1",
		backend, gpuMemoryGB, cpuMemoryGB, nil, auth.HashNodeToken(token))
	if err != nil {
		e.t.Fatalf("seed node %s: %v", name, err)
	}
	return node, token
}

// SeedInventory records a model as already present on nodeID, as if
// imported from disk (placedVia "") - the scan-and-import path's own end
// state, see docs/AGENT.md's Scanning for models not in the inventory.
func (e *Env) SeedInventory(nodeID, modelRef, quantization string, format db.ModelFormat, sizeBytes int64) {
	e.t.Helper()
	_, err := db.NewNodeModelInventoryRepository(e.pool).Upsert(context.Background(), nodeID, modelRef, quantization,
		format, db.InventoryStatusPresent, sizeBytes, "")
	if err != nil {
		e.t.Fatalf("seed inventory %s/%s: %v", modelRef, quantization, err)
	}
}

// SeedProfile creates a single-node Model profile targeting nodeID - the
// caller must have already seeded a matching inventory entry (the
// composite FK model_profiles has into node_model_inventory).
func (e *Env) SeedProfile(name, modelRef string, engineType db.ProfileEngineType, quantization string, format db.ModelFormat, nodeID string, port int) *db.Profile {
	e.t.Helper()
	profile, err := db.NewProfileRepository(e.pool).Create(context.Background(), name, modelRef, engineType,
		[]byte(`{}`), []byte(`{}`), []byte(`{}`), false, nil, nil, quantization, format, nil, nodeID, port, &e.AdminUserID)
	if err != nil {
		e.t.Fatalf("seed profile %s: %v", name, err)
	}
	return profile
}

// SeedMetrics inserts one node-level telemetry reading at recordedAt.
func (e *Env) SeedMetrics(nodeID string, recordedAt time.Time, cpuUtilizationPct, systemMemoryUsedMB, systemMemoryTotalMB float64) {
	e.t.Helper()
	if _, err := db.NewMetricsRepository(e.pool).Create(context.Background(), recordedAt, nodeID, nil,
		cpuUtilizationPct, systemMemoryUsedMB, systemMemoryTotalMB); err != nil {
		e.t.Fatalf("seed metrics for node %s: %v", nodeID, err)
	}
}

// SeedGPUMetrics inserts one per-GPU telemetry reading at recordedAt.
func (e *Env) SeedGPUMetrics(nodeID string, gpuIndex int, recordedAt time.Time, utilizationPct, memoryUsedMB, memoryTotalMB float64) {
	e.t.Helper()
	if _, err := db.NewGPUMetricsRepository(e.pool).Create(context.Background(), recordedAt, nodeID, gpuIndex, nil,
		utilizationPct, memoryUsedMB, memoryTotalMB); err != nil {
		e.t.Fatalf("seed gpu metrics for node %s gpu %d: %v", nodeID, gpuIndex, err)
	}
}

// SeedAlert raises a real alert addressed to minTier and above, through
// internal/db.AlertRepository.Raise directly - this does not go through
// internal/alerts.Service, so it does not itself publish alerts_changed;
// a subsequent real action against the running server (marking it read,
// dismissing it) is what exercises the live SSE path, matching how the
// manual pass this replaces worked.
func (e *Env) SeedAlert(title, body string, severity db.AlertSeverity, minTier db.Tier) *db.Alert {
	e.t.Helper()
	res, err := db.NewAlertRepository(e.pool).Raise(context.Background(), db.NewAlert{
		Kind:     "realbrowser",
		Severity: severity,
		Title:    title,
		Body:     body,
		Audiences: []db.AlertAudience{
			{Type: db.AlertAudienceTier, MinTier: minTier},
		},
	})
	if err != nil {
		e.t.Fatalf("seed alert %q: %v", title, err)
	}
	return res.Alert
}
