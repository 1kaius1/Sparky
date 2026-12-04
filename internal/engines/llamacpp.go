// SPDX-License-Identifier: AGPL-3.0-or-later

package engines

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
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

// LlamaCPPCatalog returns every recognized llama.cpp engine-tuning flag, in
// the same order llama.cpp's own docs group them - see VLLMCatalog's own
// doc comment for why this is exported (internal/httpapi drives the
// profile form from the same single source of truth this file's
// ValidateParams/BuildLaunchSpec use).
func LlamaCPPCatalog() []CatalogEntry { return llamaCPPCatalog }

// LlamaCPPCatalogGroups returns the catalog's group names, in
// first-appearance order - the sections the profile form renders as
// collapsible <details>.
func LlamaCPPCatalogGroups() []string {
	seen := make(map[string]bool, 4)
	var groups []string
	for _, e := range llamaCPPCatalog {
		if !seen[e.Group] {
			seen[e.Group] = true
			groups = append(groups, e.Group)
		}
	}
	return groups
}

// llamaCPPHardcodedOwnedFlags are the flags Sparky sets itself outside
// engine_params entirely, or that name an alternative to Sparky's own
// Inventory-resolved model path (the agent adds the model path, --port and
// --host; the adapter adds --alias - see BuildLaunchSpec) - so extra_args
// may never repeat them. llamaCPPOwnedFlags below adds every catalog flag
// on top, the same broadening vllmOwnedFlags already does.
var llamaCPPHardcodedOwnedFlags = map[string]string{
	"--model":       "the model path comes from the profile's model",
	"-m":            "the model path comes from the profile's model",
	"--model-url":   "the model comes from the profile's model",
	"-mu":           "the model comes from the profile's model",
	"--hf-repo":     "the model comes from the profile's model",
	"-hf":           "the model comes from the profile's model",
	"-hfr":          "the model comes from the profile's model",
	"--hf-file":     "the model comes from the profile's model",
	"-hff":          "the model comes from the profile's model",
	"--hf-token":    "the model comes from the profile's model",
	"-hft":          "the model comes from the profile's model",
	"--docker-repo": "the model comes from the profile's model",
	"-dr":           "the model comes from the profile's model",
	"--shard":       "the model comes from the profile's model",
	"--ple":         "the model comes from the profile's model",
	"--port":        "the port comes from the profile",
	"--host":        "the agent binds the engine itself",
	"--alias":       "the profile's name is the served model id",
	"-a":            "the profile's name is the served model id",
}

// llamaCPPOwnedFlags is llamaCPPHardcodedOwnedFlags plus every
// llamaCPPCatalog flag, computed once - see validateExtraArgs and
// buildVLLMOwnedFlags's own identical reasoning.
var llamaCPPOwnedFlags = buildLlamaCPPOwnedFlags()

func buildLlamaCPPOwnedFlags() map[string]string {
	owned := make(map[string]string, len(llamaCPPHardcodedOwnedFlags)+len(llamaCPPCatalog))
	for flag, reason := range llamaCPPHardcodedOwnedFlags {
		owned[flag] = reason
	}
	for _, e := range llamaCPPCatalog {
		if _, exists := owned[e.Flag]; !exists {
			owned[e.Flag] = fmt.Sprintf("has its own engine_params key (%q) - set it there instead of extra_args", e.Key)
		}
	}
	return owned
}

// ValidateParams checks every catalog key present in params against its
// declared type, enum choices, and (where independently confirmed) numeric
// range, then extra_args' own checks. Unknown keys are rejected by
// unmarshalParamsObject's DisallowUnknownFields before any of this runs -
// see vllmAdapter.ValidateParams for the identical generic shape; llama.cpp
// has no cross-field rule of its own the way vLLM's tool_call_parser
// coupling is, so there is nothing to layer on top here.
func (llamaCPPAdapter) ValidateParams(params json.RawMessage) error {
	var p llamaCPPParams
	if err := unmarshalParamsObject(params, &p); err != nil {
		return err
	}

	for _, e := range llamaCPPCatalog {
		fv, ok := catalogParamsField(&p, e.Key)
		if !ok || fv.IsZero() {
			continue
		}
		switch e.Type {
		case FieldInt:
			n := fv.Elem().Int()
			if e.MinInclusive != nil && float64(n) < *e.MinInclusive {
				return fmt.Errorf("%w: %s must be >= %v, got %d", ErrInvalidParams, e.Key, *e.MinInclusive, n)
			}
			if e.MaxInclusive != nil && float64(n) > *e.MaxInclusive {
				return fmt.Errorf("%w: %s must be <= %v, got %d", ErrInvalidParams, e.Key, *e.MaxInclusive, n)
			}
		case FieldFloat:
			f := fv.Elem().Float()
			if e.MinInclusive != nil && f < *e.MinInclusive {
				return fmt.Errorf("%w: %s must be >= %v, got %v", ErrInvalidParams, e.Key, *e.MinInclusive, f)
			}
			if e.MaxInclusive != nil && f > *e.MaxInclusive {
				return fmt.Errorf("%w: %s must be <= %v, got %v", ErrInvalidParams, e.Key, *e.MaxInclusive, f)
			}
		case FieldEnum:
			s := fv.Elem().String()
			if !stringSliceContains(e.EnumChoices, s) {
				return fmt.Errorf("%w: %s must be one of %v, got %q", ErrInvalidParams, e.Key, e.EnumChoices, s)
			}
		case FieldStringList:
			for i, item := range fv.Interface().([]string) {
				if item == "" {
					return fmt.Errorf("%w: %s[%d] must be non-empty", ErrInvalidParams, e.Key, i)
				}
			}
		}
	}

	return validateExtraArgs(p.ExtraArgs, llamaCPPOwnedFlags)
}

// BuildLaunchSpec translates every catalog key present in params into its
// llama-server flag, in llamaCPPCatalog's own order - the same generic
// per-FieldType shape as vllmAdapter.BuildLaunchSpec, with one deliberate
// difference: every value-carrying type here is two argv tokens
// ("--flag", "value"), never vLLM's "--flag=value" form. Confirmed against
// llama.cpp's own common/arg.cpp: its parser looks up argv[i] as a whole
// string in a fixed flag table (no "=" splitting anywhere in that lookup)
// and, for a flag that takes a value, reads it from argv[i+1] - a
// "--flag=value" token would simply not match any known flag at all. --alias
// is not a catalog entry at all (unlike vLLM's served_model_name, there is
// no legacy engine_params key to keep accepting - the old hand-written
// adapter never had one) - the served model id always comes from this
// function's own servedModelName parameter, built as a small, hardcoded,
// non-catalog step, same two-token form. extra_args are appended last,
// verbatim.
func (llamaCPPAdapter) BuildLaunchSpec(params json.RawMessage, servedModelName string) (LaunchSpec, error) {
	var p llamaCPPParams
	if err := unmarshalParamsObject(params, &p); err != nil {
		return LaunchSpec{}, err
	}

	var args []string
	for _, e := range llamaCPPCatalog {
		fv, ok := catalogParamsField(&p, e.Key)
		if !ok {
			continue
		}
		switch e.Type {
		case FieldInt:
			if fv.IsNil() {
				continue
			}
			args = append(args, e.Flag, strconv.FormatInt(fv.Elem().Int(), 10))
		case FieldFloat:
			if fv.IsNil() {
				continue
			}
			args = append(args, e.Flag, strconv.FormatFloat(fv.Elem().Float(), 'f', -1, 64))
		case FieldString, FieldEnum:
			if fv.IsNil() {
				continue
			}
			args = append(args, e.Flag, fv.Elem().String())
		case FieldStringList:
			list := fv.Interface().([]string)
			if len(list) == 0 {
				continue
			}
			args = append(args, e.Flag, strings.Join(list, ","))
		case FieldBool:
			if fv.IsNil() {
				continue
			}
			switch {
			case fv.Elem().Bool():
				args = append(args, e.Flag)
			case e.NegationFlag != "":
				args = append(args, e.NegationFlag)
			}
		}
	}

	if servedModelName != "" {
		args = append(args, "--alias", servedModelName)
	}
	args = append(args, p.ExtraArgs...)

	return LaunchSpec{Image: llamaCPPImage, Args: args}, nil
}
