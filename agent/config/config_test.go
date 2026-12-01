// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"strings"
	"testing"
)

var requiredVars = []string{
	"SPARKY_CENTRAL_URL",
	"SPARKY_BEARER_TOKEN",
	"SPARKY_NODE_NAME",
	"SPARKY_RUNTIME_BACKEND",
}

func setAllRequired(t *testing.T) {
	t.Helper()
	t.Setenv("SPARKY_CENTRAL_URL", "wss://central.example.internal/agent")
	t.Setenv("SPARKY_BEARER_TOKEN", "token")
	t.Setenv("SPARKY_NODE_NAME", "spark-1")
	t.Setenv("SPARKY_RUNTIME_BACKEND", "podman")

	// Clear every optional variable too: the config treats an empty value as
	// unset, so a developer's own shell (LOG_FORMAT=text, say) can no longer
	// leak into a test that asserts a default. Tests that need a value set it
	// after calling this.
	for _, name := range []string{
		"LOG_FORMAT", "LOG_LEVEL",
		"SPARKY_ENGINE_INSTALL_PATH", "SPARKY_HEALTH_CHECK_INTERVAL_SECONDS",
		"SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS", "SPARKY_LLAMACPP_BINARY_PATH",
		"SPARKY_MODEL_STORAGE_PATH", "SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS",
		"SPARKY_SSH_HOST_KEY_PATH", "SPARKY_SSH_KEY_PATH",
		"SPARKY_TELEMETRY_POLL_INTERVAL", "SPARKY_VLLM_BINARY_PATH",
	} {
		t.Setenv(name, "")
	}
}

func TestLoad_AllRequiredPresent_Succeeds(t *testing.T) {
	setAllRequired(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.NodeName != "spark-1" {
		t.Errorf("NodeName = %q, want %q", cfg.NodeName, "spark-1")
	}
	if cfg.RuntimeBackend != "podman" {
		t.Errorf("RuntimeBackend = %q, want %q", cfg.RuntimeBackend, "podman")
	}
}

func TestLoad_DefaultsApply(t *testing.T) {
	setAllRequired(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.TelemetryPollInterval != "5s" {
		t.Errorf("TelemetryPollInterval = %q, want default %q", cfg.TelemetryPollInterval, "5s")
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want default %q", cfg.LogLevel, "info")
	}
	if cfg.LogFormat != "json" {
		t.Errorf("LogFormat = %q, want default %q", cfg.LogFormat, "json")
	}
	if cfg.SSHKeyPath != "/opt/sparky/serviceloop/.ssh/id_ed25519" {
		t.Errorf("SSHKeyPath = %q, want the serviceloop default", cfg.SSHKeyPath)
	}
	if cfg.SSHHostKeyPath != "/etc/ssh/ssh_host_ed25519_key.pub" {
		t.Errorf("SSHHostKeyPath = %q, want the sshd default", cfg.SSHHostKeyPath)
	}
}

func TestLoad_InstanceStartupTimeout(t *testing.T) {
	setAllRequired(t)
	// 600 was too short for a 43 GB NVFP4 model on a DGX Spark, which needs
	// about 10 minutes to become ready; the default must cover that.
	cfg, err := Load()
	if err != nil || cfg.InstanceStartupTimeoutSecs != 1800 {
		t.Fatalf("default = %d, %v; want 1800", cfg.InstanceStartupTimeoutSecs, err)
	}
	t.Setenv("SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS", "600")
	if cfg, _ := Load(); cfg.InstanceStartupTimeoutSecs != 600 {
		t.Errorf("override = %d, want 600", cfg.InstanceStartupTimeoutSecs)
	}
	t.Setenv("SPARKY_INSTANCE_STARTUP_TIMEOUT_SECONDS", "abc")
	if _, err := Load(); err == nil {
		t.Error("a non-numeric timeout must be a config error")
	}
}

func TestLoad_PeerTransferAuthTTL(t *testing.T) {
	setAllRequired(t)
	cfg, err := Load()
	if err != nil || cfg.PeerTransferAuthTTLSecs != 7200 {
		t.Fatalf("default = %d, %v; want 7200", cfg.PeerTransferAuthTTLSecs, err)
	}
	t.Setenv("SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS", "600")
	if cfg, _ := Load(); cfg.PeerTransferAuthTTLSecs != 600 {
		t.Errorf("override = %d, want 600", cfg.PeerTransferAuthTTLSecs)
	}
	t.Setenv("SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS", "0")
	if cfg, _ := Load(); cfg.PeerTransferAuthTTLSecs != 7200 {
		t.Errorf("non-positive = %d, want the default (no never-expires)", cfg.PeerTransferAuthTTLSecs)
	}
	t.Setenv("SPARKY_PEER_TRANSFER_AUTH_TTL_SECONDS", "abc")
	if _, err := Load(); err == nil {
		t.Error("a non-numeric TTL must be a config error")
	}
}

func TestLoad_SSHPathOverrides(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_SSH_KEY_PATH", "/keys/id")
	t.Setenv("SPARKY_SSH_HOST_KEY_PATH", "/keys/host.pub")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.SSHKeyPath != "/keys/id" || cfg.SSHHostKeyPath != "/keys/host.pub" {
		t.Errorf("paths = %q, %q", cfg.SSHKeyPath, cfg.SSHHostKeyPath)
	}
}

func TestLoad_OverridesDefaults(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_MODEL_STORAGE_PATH", "/mnt/models")
	t.Setenv("SPARKY_TELEMETRY_POLL_INTERVAL", "10s")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("LOG_FORMAT", "text")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.ModelStoragePath != "/mnt/models" {
		t.Errorf("ModelStoragePath = %q, want %q", cfg.ModelStoragePath, "/mnt/models")
	}
	if cfg.TelemetryPollInterval != "10s" {
		t.Errorf("TelemetryPollInterval = %q, want %q", cfg.TelemetryPollInterval, "10s")
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want %q", cfg.LogFormat, "text")
	}
}

func TestLoad_EngineBinaryPaths(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_LLAMACPP_BINARY_PATH", "/opt/llama.cpp/llama-server")
	t.Setenv("SPARKY_VLLM_BINARY_PATH", "/opt/venvs/vllm/bin/vllm")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.LlamaCPPBinaryPath != "/opt/llama.cpp/llama-server" {
		t.Errorf("LlamaCPPBinaryPath = %q, want %q", cfg.LlamaCPPBinaryPath, "/opt/llama.cpp/llama-server")
	}
	if cfg.VLLMBinaryPath != "/opt/venvs/vllm/bin/vllm" {
		t.Errorf("VLLMBinaryPath = %q, want %q", cfg.VLLMBinaryPath, "/opt/venvs/vllm/bin/vllm")
	}
}

func TestLoad_EngineBinaryPaths_UnsetByDefault(t *testing.T) {
	setAllRequired(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.LlamaCPPBinaryPath != "" {
		t.Errorf("LlamaCPPBinaryPath = %q, want empty (no default)", cfg.LlamaCPPBinaryPath)
	}
	if cfg.VLLMBinaryPath != "" {
		t.Errorf("VLLMBinaryPath = %q, want empty (no default)", cfg.VLLMBinaryPath)
	}
}

func TestLoad_BareMetalRuntimeBackend_DefaultsModelStoragePath(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_RUNTIME_BACKEND", "bare-metal")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.ModelStoragePath != "/opt/sparky/serviceloop/models" {
		t.Errorf("ModelStoragePath = %q, want the bare-metal default %q", cfg.ModelStoragePath, "/opt/sparky/serviceloop/models")
	}
}

func TestLoad_BareMetalRuntimeBackend_ExplicitModelStoragePathNotOverridden(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_RUNTIME_BACKEND", "bare-metal")
	t.Setenv("SPARKY_MODEL_STORAGE_PATH", "/mnt/models")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.ModelStoragePath != "/mnt/models" {
		t.Errorf("ModelStoragePath = %q, want the explicitly configured %q", cfg.ModelStoragePath, "/mnt/models")
	}
}

func TestLoad_ContainerRuntimeBackends_DefaultModelStoragePath(t *testing.T) {
	for _, backend := range []string{"docker", "podman"} {
		t.Run(backend, func(t *testing.T) {
			setAllRequired(t)
			t.Setenv("SPARKY_RUNTIME_BACKEND", backend)

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() returned unexpected error: %v", err)
			}

			if cfg.ModelStoragePath != "/opt/sparky/serviceloop/models" {
				t.Errorf("ModelStoragePath = %q, want the default %q for %s too", cfg.ModelStoragePath, "/opt/sparky/serviceloop/models", backend)
			}
		})
	}
}

func TestLoad_ContainerRuntimeBackend_ExplicitModelStoragePathNotOverridden(t *testing.T) {
	setAllRequired(t) // podman
	t.Setenv("SPARKY_MODEL_STORAGE_PATH", "/srv/models")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.ModelStoragePath != "/srv/models" {
		t.Errorf("ModelStoragePath = %q, want the explicitly configured %q", cfg.ModelStoragePath, "/srv/models")
	}
}

func TestLoad_BareMetalRuntimeBackend_DefaultsEngineInstallPath(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_RUNTIME_BACKEND", "bare-metal")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.EngineInstallPath != "/opt/sparky/serviceloop/engines" {
		t.Errorf("EngineInstallPath = %q, want the bare-metal default %q", cfg.EngineInstallPath, "/opt/sparky/serviceloop/engines")
	}
}

func TestLoad_BareMetalRuntimeBackend_ExplicitEngineInstallPathNotOverridden(t *testing.T) {
	setAllRequired(t)
	t.Setenv("SPARKY_RUNTIME_BACKEND", "bare-metal")
	t.Setenv("SPARKY_ENGINE_INSTALL_PATH", "/mnt/engines")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.EngineInstallPath != "/mnt/engines" {
		t.Errorf("EngineInstallPath = %q, want the explicitly configured %q", cfg.EngineInstallPath, "/mnt/engines")
	}
}

func TestLoad_NonBareMetalRuntimeBackend_NoEngineInstallPathDefault(t *testing.T) {
	setAllRequired(t) // SPARKY_RUNTIME_BACKEND=podman

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}

	if cfg.EngineInstallPath != "" {
		t.Errorf("EngineInstallPath = %q, want empty - the bare-metal default must not apply to podman", cfg.EngineInstallPath)
	}
}

func TestLoad_MissingRequired_ReturnsError(t *testing.T) {
	for _, missing := range requiredVars {
		t.Run(missing, func(t *testing.T) {
			setAllRequired(t)
			t.Setenv(missing, "")

			_, err := Load()
			if err == nil {
				t.Fatalf("Load() succeeded despite missing %s, want an error", missing)
			}
			if !strings.Contains(err.Error(), missing) {
				t.Errorf("Load() error = %q, want it to mention %s", err.Error(), missing)
			}
		})
	}
}

func TestLoad_MissingAllRequired_ListsEveryVar(t *testing.T) {
	for _, v := range requiredVars {
		t.Setenv(v, "")
	}

	_, err := Load()
	if err == nil {
		t.Fatal("Load() succeeded with no environment set, want an error")
	}
	for _, v := range requiredVars {
		if !strings.Contains(err.Error(), v) {
			t.Errorf("Load() error = %q, want it to mention %s", err.Error(), v)
		}
	}
}
