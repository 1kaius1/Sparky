//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/db"
)

// TestInstanceHealth_DeadTransitionUpdatesProfilesLive is the committed
// form of the manual pass in PLANNING.md's 2026-12-01 Decisions Log entry
// (the instance_health/Profile-row follow-up): a real sparky-agent runs a
// real engine process (here, the fakeengine stand-in - see that package's
// own doc comment for why not a real llama.cpp), a real load_instance
// succeeds, the agent's own periodic health check reports it healthy, and
// killing the process produces a real dead transition the Profiles page
// picks up live, with no manual reload.
func TestInstanceHealth_DeadTransitionUpdatesProfilesLive(t *testing.T) {
	env := Start(t)

	modelRef := "realbrowser-model"
	quantization := "q4_k_m"
	modelDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(modelDir, modelRef), 0o755); err != nil {
		t.Fatalf("create model dir: %v", err)
	}
	// resolveModelPath (agent/connection.go) only globs for a *.gguf file
	// matching the quantization substring - it never reads the file, so a
	// placeholder is enough.
	ggufPath := filepath.Join(modelDir, modelRef, modelRef+"-"+quantization+".gguf")
	if err := os.WriteFile(ggufPath, []byte("placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder gguf: %v", err)
	}

	node, bearerToken := env.SeedNode("realbrowser-baremetal-node", db.RuntimeBackendBareMetal, 0, 8)
	env.SeedInventory(node.ID, modelRef, quantization, db.ModelFormatGGUF, int64(len("placeholder")))
	port := freeTCPPort(t)
	profile := env.SeedProfile("realbrowser-instance-health", modelRef, db.ProfileEngineLlamaCPP, quantization, db.ModelFormatGGUF, node.ID, port)

	fakeEngineBin := buildBinary(t, "github.com/1kaius1/Sparky/tests/realbrowser/fakeengine", "fakeengine")

	env.StartAgent(AgentOptions{
		NodeName:                   "realbrowser-baremetal-node",
		BearerToken:                bearerToken,
		RuntimeBackend:             db.RuntimeBackendBareMetal,
		ModelStoragePath:           modelDir,
		LlamaCPPBinaryPath:         fakeEngineBin,
		EngineLogPath:              t.TempDir(),
		HealthCheckIntervalSeconds: 2,
	})
	env.WaitForPageText("/nodes", `status-online`, 10*time.Second)

	resp := env.PostForm("/profiles/"+profile.ID+"/load", url.Values{})
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("POST /profiles/%s/load status = %d, want 204", profile.ID, resp.StatusCode)
	}
	env.WaitForPageText("/profiles", `status-healthy`, 15*time.Second)

	b := NewBrowser(t)
	b.Navigate(env.ServerURL + "/login")
	b.SetCookie("sparky_session", env.SessionCookieValue)
	b.Navigate(env.ServerURL + "/profiles")

	var before struct {
		Marker      string `json:"marker"`
		StatusText  string `json:"statusText"`
		StatusClass string `json:"statusClass"`
	}
	b.Eval(`
		window.__realbrowserMarker = "unchanged-" + Math.random();
		var el = document.querySelector(".status-healthy, .status-dead, .status-unhealthy, .status-unknown");
		return {marker: window.__realbrowserMarker, statusText: el ? el.textContent : null, statusClass: el ? el.className : null};
	`, &before)
	if before.StatusClass != "status status-healthy" {
		t.Fatalf("status before kill = %q, want status-healthy", before.StatusClass)
	}

	if err := killProcessByCommandSubstring(fakeEngineBin); err != nil {
		t.Fatalf("kill fakeengine process: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	var after struct {
		Marker      string `json:"marker"`
		StatusText  string `json:"statusText"`
		StatusClass string `json:"statusClass"`
	}
	for {
		b.Eval(`
			var el = document.querySelector(".status-healthy, .status-dead, .status-unhealthy, .status-unknown");
			return {marker: window.__realbrowserMarker, statusText: el ? el.textContent : null, statusClass: el ? el.className : null};
		`, &after)
		if after.StatusClass == "status status-dead" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Profiles page never showed dead within the deadline - last status %q", after.StatusClass)
		}
		time.Sleep(500 * time.Millisecond)
	}

	if after.Marker != before.Marker {
		t.Fatal("window marker changed - a full page reload happened instead of an in-place SSE morph")
	}
}
