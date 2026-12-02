//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"net/url"
	"os"
	"os/exec"
	"strconv"

	"github.com/1kaius1/Sparky/internal/db"
)

// AgentOptions configures a real sparky-agent process for StartAgent -
// mirrors the environment variables docs/AGENT.md's Configuration table
// documents; fields left zero use the agent's own defaults.
type AgentOptions struct {
	NodeName                   string
	BearerToken                string
	RuntimeBackend             db.RuntimeBackend
	ModelStoragePath           string
	LlamaCPPBinaryPath         string
	HealthCheckIntervalSeconds int

	// EngineLogPath sets SPARKY_ENGINE_LOG_PATH (bare-metal only) - left
	// unset, the agent falls back to its own real default
	// (/opt/sparky/serviceloop/engine-logs), which does not exist and is
	// not writable in a test environment, so any bare-metal test must set
	// this to a t.TempDir()-based path.
	EngineLogPath string
}

// StartAgent builds sparky-agent fresh from the current source tree and
// runs it against env's server, torn down via t.Cleanup like every other
// process this harness starts. Returns the running *exec.Cmd so a test can
// also kill it early (cmd.Process.Kill(), then cmd.Wait()) to simulate a
// real agent crash and start a fresh one in its place - a genuine process
// boundary, not just a second Go value in the same test binary.
func (e *Env) StartAgent(opts AgentOptions) *exec.Cmd {
	e.t.Helper()
	agentBin := buildBinary(e.t, "github.com/1kaius1/Sparky/cmd/sparky-agent", "sparky-agent")

	centralURL, err := url.Parse(e.ServerURL)
	if err != nil {
		e.t.Fatalf("parse server URL: %v", err)
	}
	centralURL.Scheme = "ws"
	centralURL.Path = "/agent/connect"

	env := append(os.Environ(),
		"SPARKY_CENTRAL_URL="+centralURL.String(),
		"SPARKY_BEARER_TOKEN="+opts.BearerToken,
		"SPARKY_NODE_NAME="+opts.NodeName,
		"SPARKY_RUNTIME_BACKEND="+string(opts.RuntimeBackend),
		"LOG_FORMAT=text",
	)
	if opts.ModelStoragePath != "" {
		env = append(env, "SPARKY_MODEL_STORAGE_PATH="+opts.ModelStoragePath)
	}
	if opts.LlamaCPPBinaryPath != "" {
		env = append(env, "SPARKY_LLAMACPP_BINARY_PATH="+opts.LlamaCPPBinaryPath)
	}
	if opts.EngineLogPath != "" {
		env = append(env, "SPARKY_ENGINE_LOG_PATH="+opts.EngineLogPath)
	}
	if opts.HealthCheckIntervalSeconds > 0 {
		env = append(env, "SPARKY_HEALTH_CHECK_INTERVAL_SECONDS="+strconv.Itoa(opts.HealthCheckIntervalSeconds))
	}

	cmd := exec.Command(agentBin)
	cmd.Env = env
	startTrackedCommand(e.t, cmd, "sparky-agent("+opts.NodeName+")")
	return cmd
}
