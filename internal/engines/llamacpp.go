// SPDX-License-Identifier: AGPL-3.0-or-later

package engines

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// llamaCPPImage is the container image llama.cpp-style profiles launch -
// confirmed against a real `llama-server --help` (the same image
// agent/runtime/containers was verified against, and the same one a real
// CPU-only inference smoke test used - see PLANNING.md's 2026-08-11
// Decisions Log), not guessed.
const llamaCPPImage = "ghcr.io/ggml-org/llama.cpp:server"

// llamaCPPAdapter is the Adapter for db.ProfileEngineLlamaCPP.
type llamaCPPAdapter struct{}

// RequiresFullGPUResidency is always false for llama.cpp-style engines -
// see SCHEMA.md Model profiles: partial GPU offload is the point.
func (llamaCPPAdapter) RequiresFullGPUResidency() bool { return false }

// DefaultImage returns llamaCPPImage - see Adapter.DefaultImage.
func (llamaCPPAdapter) DefaultImage() string { return llamaCPPImage }

// llamaCPPParams are the llama.cpp server launch parameters Sparky
// recognizes - confirmed against a real `llama-server --help` (run via
// ghcr.io/ggml-org/llama.cpp:server, the same image
// agent/runtime/containers was verified against), not guessed:
// n_gpu_layers maps to --gpu-layers / --n-gpu-layers / -ngl, ctx_size
// maps to --ctx-size / -c, threads maps to --threads / -t. Any other
// key in engine_params is rejected as an error - see
// Adapter.ValidateParams.
type llamaCPPParams struct {
	NGPULayers *int `json:"n_gpu_layers,omitempty"`
	CtxSize    *int `json:"ctx_size,omitempty"`
	Threads    *int `json:"threads,omitempty"`
	// ExtraArgs are raw llama-server arguments appended after the ones above -
	// the escape hatch for any flag without a typed key.
	ExtraArgs []string `json:"extra_args,omitempty"`
}

// llamaCPPOwnedFlags are the flags Sparky sets itself (the agent adds the
// model path, --port and --host; the adapter adds --alias), in both their long
// and short forms, so extra_args may not repeat them.
var llamaCPPOwnedFlags = map[string]string{
	"--model":     "the model path comes from the profile's model",
	"-m":          "the model path comes from the profile's model",
	"--model-url": "the model comes from the profile's model",
	"-mu":         "the model comes from the profile's model",
	"--hf-repo":   "the model comes from the profile's model",
	"-hf":         "the model comes from the profile's model",
	"-hfr":        "the model comes from the profile's model",
	"--port":      "the port comes from the profile",
	"--host":      "the agent binds the engine itself",
	"--alias":     "the profile's name is the served model id",
	"-a":          "the profile's name is the served model id",
}

// ValidateParams checks the known llama.cpp keys, when present, for
// sane types and ranges.
func (llamaCPPAdapter) ValidateParams(params json.RawMessage) error {
	var p llamaCPPParams
	if err := unmarshalParamsObject(params, &p); err != nil {
		return err
	}

	if p.NGPULayers != nil && *p.NGPULayers < 0 {
		return fmt.Errorf("%w: n_gpu_layers must not be negative, got %d", ErrInvalidParams, *p.NGPULayers)
	}
	if p.CtxSize != nil && *p.CtxSize < 1 {
		return fmt.Errorf("%w: ctx_size must be positive, got %d", ErrInvalidParams, *p.CtxSize)
	}
	if p.Threads != nil && *p.Threads < 1 {
		return fmt.Errorf("%w: threads must be positive, got %d", ErrInvalidParams, *p.Threads)
	}
	return validateExtraArgs(p.ExtraArgs, llamaCPPOwnedFlags)
}

// BuildLaunchSpec translates the recognized llama.cpp keys into
// llama-server flags - --gpu-layers, --ctx-size, --threads, per the same
// real `llama-server --help` this adapter's params were confirmed
// against. A key left unset in params is simply omitted, letting
// llama-server fall back to its own default rather than Sparky
// hardcoding one. The served model id is --alias <name>; unlike the other
// flags here, --alias has NOT been confirmed against a real llama-server
// (no llama.cpp was available when this was written), only against
// llama.cpp's documented option, so it needs checking on real hardware.
func (llamaCPPAdapter) BuildLaunchSpec(params json.RawMessage, servedModelName string) (LaunchSpec, error) {
	var p llamaCPPParams
	if err := unmarshalParamsObject(params, &p); err != nil {
		return LaunchSpec{}, err
	}

	var args []string
	if p.NGPULayers != nil {
		args = append(args, "--gpu-layers", strconv.Itoa(*p.NGPULayers))
	}
	if p.CtxSize != nil {
		args = append(args, "--ctx-size", strconv.Itoa(*p.CtxSize))
	}
	if p.Threads != nil {
		args = append(args, "--threads", strconv.Itoa(*p.Threads))
	}
	if servedModelName != "" {
		args = append(args, "--alias", servedModelName)
	}
	args = append(args, p.ExtraArgs...)
	return LaunchSpec{Image: llamaCPPImage, Args: args}, nil
}
