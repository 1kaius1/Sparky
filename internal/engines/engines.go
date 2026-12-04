// SPDX-License-Identifier: AGPL-3.0-or-later

// Package engines is the pluggable engine adapter registry - see
// CLAUDE.md's repository layout ("engines/ - Pluggable adapters: vllm,
// aphrodite, llamacpp") and ARCHITECTURE.md's Extension and Integration
// Points ("adding another engine is implementing the adapter interface,
// not a schema change"). An adapter validates a profile's engine_params
// (SCHEMA.md Model profiles), reports whether its engine requires full
// GPU residency, and (as of the Running instances work) translates
// engine_params into an image and command-line arguments - see
// Adapter.BuildLaunchSpec. It does not resolve a model's local path or
// know anything about ports/volumes/GPU passthrough - that's
// agent-local, filesystem- and runtime-specific knowledge the central app
// does not have; see internal/lifecycle (the Model Lifecycle
// Orchestrator, ARCHITECTURE.md Component Breakdown) and
// agent/connection's load_instance dispatch, which combine this
// package's output with what only the agent knows.
package engines

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/1kaius1/Sparky/internal/db"
)

// ErrInvalidParams is returned when engine_params fails an adapter's
// validation - wrapped with a specific reason, so callers can render it
// directly, same pattern as internal/nodes' ErrInvalidNode.
var ErrInvalidParams = errors.New("invalid engine params")

// ErrUnknownEngineType is returned by Registry.Adapter for a
// db.ProfileEngineType with no registered adapter - db.ProfileEngineAphrodite
// today, since it has no adapter until v0.3.0.
var ErrUnknownEngineType = errors.New("unknown engine type")

// LaunchSpec is an engine adapter's translation of engine_params into how
// to actually run the engine - the image to run and the command-line
// arguments derived from the recognized subset of engine_params. It
// deliberately excludes anything agent-local: no --model path (only the
// agent knows its own SPARKY_MODEL_STORAGE_PATH layout - see
// agent/connection's load_instance dispatch, which resolves ModelRef to
// a local path itself) and no --port/--host binding (Service fills that
// in from the profile's own Port field, the same value for every engine
// type, so there is nothing engine-specific about it).
type LaunchSpec struct {
	// Image is the container image to run this engine from.
	Image string

	// Args are additional command-line flags derived from the recognized
	// subset of engine_params - e.g. llama.cpp's --ctx-size, vLLM's
	// --tensor-parallel-size. Does not include --model or --port/--host;
	// see LaunchSpec's doc comment.
	Args []string
}

// Adapter validates a profile's engine-specific launch parameters,
// reports a fixed capability of its engine, and translates engine_params
// into a LaunchSpec.
type Adapter interface {
	// RequiresFullGPUResidency reports whether this engine type requires
	// the whole model to fit in GPU memory - see SCHEMA.md Model
	// profiles' requires_full_gpu_residency. A property of the engine
	// itself, not derived from a given profile's params.
	RequiresFullGPUResidency() bool

	// DefaultImage returns this engine type's own default container
	// image - the one BuildLaunchSpec uses when a profile's Image field
	// is nil/empty (SCHEMA.md Model profiles). Exported so
	// internal/profiles can show it on the profile form for an actor who
	// may not free-type a different one - rbac.CanFreeTypeProfileImage.
	DefaultImage() string

	// ValidateParams checks that params is well-formed for this engine.
	// Unknown keys are rejected - a key this engine type doesn't
	// recognize is treated as a mistake (a typo, a flag meant for a
	// different engine) rather than silently ignored, since a silently
	// dropped key gives the operator no signal that what they configured
	// never actually reached the engine. Returns an error wrapping
	// ErrInvalidParams if not well-formed or if it contains an
	// unrecognized key.
	ValidateParams(params json.RawMessage) error

	// BuildLaunchSpec translates params into a LaunchSpec. Callers are
	// expected to have already called ValidateParams successfully -
	// BuildLaunchSpec does not re-validate ranges/types, only re-parses
	// the same recognized keys ValidateParams already checked.
	//
	// servedModelName is the id the running engine must report for its
	// model at GET /v1/models and accept in a request's "model" field - the
	// profile's name, so an API client and anything that lists the models
	// sees a short, typeable name instead of the full local model path the
	// engine would otherwise use. Each adapter turns it into its own
	// engine's flag. Empty adds no flag (the engine then reports its
	// default, the model path); the central app never passes empty. A
	// served_model_name in a profile's own engine_params never overrides it.
	BuildLaunchSpec(params json.RawMessage, servedModelName string) (LaunchSpec, error)
}

// Registry maps a db.ProfileEngineType to its Adapter.
type Registry struct {
	adapters map[db.ProfileEngineType]Adapter
}

// NewRegistry constructs a Registry with the adapters this package
// ships - vLLM and llama.cpp. db.ProfileEngineAphrodite has none yet.
func NewRegistry() *Registry {
	return &Registry{
		adapters: map[db.ProfileEngineType]Adapter{
			db.ProfileEngineVLLM:     vllmAdapter{},
			db.ProfileEngineLlamaCPP: llamaCPPAdapter{},
		},
	}
}

// Adapter returns the adapter for engineType, or an error wrapping
// ErrUnknownEngineType if none is registered.
func (r *Registry) Adapter(engineType db.ProfileEngineType) (Adapter, error) {
	a, ok := r.adapters[engineType]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownEngineType, engineType)
	}
	return a, nil
}

// validateExtraArgs checks a profile's extra_args - raw command-line
// arguments appended after the ones Sparky builds, the escape hatch for any
// engine flag the typed keys do not cover. Each entry is one argv element (no
// shell is involved, so quoting never applies: "--foo=a b" is one argument).
// owned maps the flags Sparky itself sets for this engine to a short reason;
// passing one again would give the engine two conflicting values, and the
// usual outcome is that the later one silently wins.
func validateExtraArgs(args []string, owned map[string]string) error {
	for i, a := range args {
		if a == "" || strings.ContainsRune(a, 0) {
			return fmt.Errorf("%w: extra_args[%d] must be non-empty text", ErrInvalidParams, i)
		}
		flag, _, _ := strings.Cut(a, "=")
		if why, ok := owned[flag]; ok {
			return fmt.Errorf("%w: extra_args[%d] %q is set by Sparky (%s) and cannot be given here", ErrInvalidParams, i, flag, why)
		}
	}
	return nil
}

// unmarshalParamsObject decodes params into dst - shared by both
// adapters. dst is always a pointer to a struct of named, known fields
// (never a map), so encoding/json itself rejects anything that isn't a
// JSON object (an array, a bare string, null, etc. all fail to
// unmarshal into a struct); DisallowUnknownFields additionally rejects
// any key dst doesn't declare, surfacing the exact key name in the
// returned error for free from encoding/json's own error text - closes a
// real footgun where a mistyped or engine-mismatched key (e.g. a vLLM
// flag set on a llama.cpp profile) used to be silently accepted and
// simply never take effect.
func unmarshalParamsObject(params json.RawMessage, dst any) error {
	if len(params) == 0 {
		return fmt.Errorf("%w: engine_params must not be empty", ErrInvalidParams)
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidParams, err)
	}
	return nil
}

// catalogParamsField returns the field of params (a pointer to a generated
// *Params struct - vllmParams, llamaCPPParams, ...) whose json tag matches
// key, or the zero Value if there is no such field - should not happen in
// practice, since every catalog entry's Key has a matching struct field by
// construction, but callers check the second return rather than assume it.
// Shared by both adapters' ValidateParams/BuildLaunchSpec.
func catalogParamsField(params any, key string) (reflect.Value, bool) {
	v := reflect.ValueOf(params).Elem()
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == key {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// stringSliceContains reports whether s appears in choices - used by both
// adapters' FieldEnum validation.
func stringSliceContains(choices []string, s string) bool {
	for _, c := range choices {
		if c == s {
			return true
		}
	}
	return false
}
