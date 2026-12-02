// SPDX-License-Identifier: AGPL-3.0-or-later

// Command sparky-agent runs on every compute node. See docs/AGENT.md for the
// full lifecycle this will grow into.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/1kaius1/Sparky/agent/config"
	"github.com/1kaius1/Sparky/agent/connection"
	"github.com/1kaius1/Sparky/agent/enginetransfer"
	"github.com/1kaius1/Sparky/agent/provision"
	"github.com/1kaius1/Sparky/agent/runtime"
	"github.com/1kaius1/Sparky/agent/runtime/baremetal"
	"github.com/1kaius1/Sparky/agent/runtime/containers"
	"github.com/1kaius1/Sparky/agent/telemetry"
	"github.com/1kaius1/Sparky/agent/transfer"
)

func main() {
	logger := log.New(os.Stderr, "", log.LstdFlags)

	// Dispatched before config.Load() - unlike sparky-server's subcommands,
	// setup needs none of the normal agent env vars (SPARKY_CENTRAL_URL,
	// SPARKY_BEARER_TOKEN, ...), and requiring them to already be valid
	// would be circular: setup is meant to run before an operator
	// necessarily has a bearer token to put in secrets.env yet.
	if len(os.Args) > 1 && os.Args[1] == "setup" {
		runSetup(logger)
		return
	}

	// Also before config.Load(): sshd invokes these two with a scrubbed
	// environment, so they read no agent configuration - see agent/peertransfer.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "peer-authkeys":
			runPeerAuthorizedKeys(os.Args[2:])
			return
		case "peer-serve":
			runPeerServe(os.Args[2:])
			return
		case "check-gpu":
			// Like scan-models, run by hand without secrets.env's variables
			// in the shell - see runCheckGPU.
			os.Exit(runCheckGPU(os.Args[2:]))
		case "scan-models":
			// Run by hand without secrets.env's variables in the shell -
			// see runScanModels.
			os.Exit(runScanModels(os.Args[2:]))
		}
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Fatalf("config: %v", err)
	}
	logger.Printf("configuration loaded (node_name=%s runtime_backend=%s)", cfg.NodeName, cfg.RuntimeBackend)

	telemetryPollInterval, err := time.ParseDuration(cfg.TelemetryPollInterval)
	if err != nil {
		logger.Fatalf("config: invalid SPARKY_TELEMETRY_POLL_INTERVAL %q: %v", cfg.TelemetryPollInterval, err)
	}

	// Picked once at startup, per the node's configured runtime_backend
	// (SCHEMA.md Nodes) - agent/connection never branches on which
	// concrete implementation it has (agent/runtime.Backend).
	var runtimeBackend runtime.Backend
	switch cfg.RuntimeBackend {
	case "docker", "podman":
		c, err := containers.New()
		if err != nil {
			logger.Fatalf("runtime backend: %v", err)
		}
		defer c.Close()
		runtimeBackend = c
	case "bare-metal":
		runtimeBackend = baremetal.New(cfg.EngineLogPath)
	default:
		logger.Fatalf("config: unknown SPARKY_RUNTIME_BACKEND %q (want docker, podman, or bare-metal)", cfg.RuntimeBackend)
	}

	conn := connection.New(connection.Config{
		CentralURL:  cfg.CentralURL,
		BearerToken: cfg.BearerToken,
		NodeName:    cfg.NodeName,
		// Read once at startup; best-effort, "" if absent - see
		// provision.ReadSSHPublicKey.
		SSHKeyPath:          cfg.SSHKeyPath,
		PeerTransferAuthTTL: time.Duration(cfg.PeerTransferAuthTTLSecs) * time.Second,
		SSHPublicKey:        provision.ReadSSHPublicKey(cfg.SSHKeyPath + ".pub"),
		SSHHostPublicKey:    provision.ReadSSHPublicKey(cfg.SSHHostKeyPath),
		EngineBinaryPaths: map[string]string{
			"llamacpp": cfg.LlamaCPPBinaryPath,
			"vllm":     cfg.VLLMBinaryPath,
		},
		ModelStoragePath:            cfg.ModelStoragePath,
		EngineInstallPath:           cfg.EngineInstallPath,
		RuntimeBackend:              cfg.RuntimeBackend,
		TelemetryPollInterval:       telemetryPollInterval,
		InstanceStartupTimeout:      time.Duration(cfg.InstanceStartupTimeoutSecs) * time.Second,
		InstanceHealthCheckInterval: time.Duration(cfg.HealthCheckIntervalSecs) * time.Second,
	}, runtimeBackend, transfer.New(), enginetransfer.New(), telemetry.NewCollector(logger), logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	logger.Println("sparky-agent: starting")
	conn.Run(ctx)
	logger.Println("sparky-agent: stopped")
}
