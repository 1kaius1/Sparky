// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/1kaius1/Sparky/internal/engines"
)

// The vLLM engine params section of the profile form is driven by
// engines.VLLMCatalog() - one input per catalog entry, named "vp_<key>" - so
// this file mirrors profile_options_form.go's own division of labor: parsing
// text into the JSON shape is this file's job; what the values may be is
// internal/engines' vllmAdapter.ValidateParams job, run when the profile is
// saved. Only vLLM profiles use this; llamacpp profiles keep the raw JSON
// engine_params textarea unchanged, since its own catalog is a later PR.

// vllmParamsFromForm builds the engine_params JSON for a vLLM profile from
// the catalog-driven form fields. A blank value, or an unchecked FieldBool,
// both mean "omit this key" - the same contract
// engines.vllmAdapter.BuildLaunchSpec already documents for an absent key.
func vllmParamsFromForm(values map[string]string) (json.RawMessage, error) {
	params := make(map[string]any, len(values))
	if extra := textLines(values["extra_args"]); len(extra) > 0 {
		params["extra_args"] = extra
	}
	for _, e := range engines.VLLMCatalog() {
		raw, ok := values[e.Key]
		if !ok {
			continue
		}
		switch e.Type {
		case engines.FieldBool:
			// A checkbox can only say "checked" or "not present" - there is
			// no way to ask for an explicit false distinct from "leave
			// unset", the same two-state limit every other checkbox on
			// this form already has (init, privileged, ...).
			if raw == "yes" {
				params[e.Key] = true
			}
		case engines.FieldInt:
			v := strings.TrimSpace(raw)
			if v == "" {
				continue
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, fmt.Errorf("%s must be a whole number", e.Key)
			}
			params[e.Key] = n
		case engines.FieldFloat:
			v := strings.TrimSpace(raw)
			if v == "" {
				continue
			}
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, fmt.Errorf("%s must be a number", e.Key)
			}
			params[e.Key] = f
		case engines.FieldStringList:
			list := textLines(raw)
			if len(list) == 0 {
				continue
			}
			params[e.Key] = list
		default: // engines.FieldString, engines.FieldEnum
			v := strings.TrimSpace(raw)
			if v == "" {
				continue
			}
			params[e.Key] = v
		}
	}

	b, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encode vLLM engine params: %w", err)
	}
	return b, nil
}

// applyVLLMParamsToForm fills form.VLLMParams from a stored vLLM profile's
// engine_params - the inverse of vllmParamsFromForm, for the edit form's
// prefill. A key that does not decode as its catalog type leaves that field
// blank rather than blocking the edit page - the same tolerance
// applyOptionsToForm already has for container options.
func applyVLLMParamsToForm(f *profileFormValues, engineParams json.RawMessage) {
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(engineParams, &stored); err != nil {
		return
	}

	values := make(map[string]string, len(engines.VLLMCatalog())+1)
	if raw, ok := stored["extra_args"]; ok {
		var extra []string
		if err := json.Unmarshal(raw, &extra); err == nil {
			values["extra_args"] = strings.Join(extra, "\n")
		}
	}
	for _, e := range engines.VLLMCatalog() {
		raw, ok := stored[e.Key]
		if !ok {
			continue
		}
		switch e.Type {
		case engines.FieldBool:
			var b bool
			if err := json.Unmarshal(raw, &b); err == nil && b {
				values[e.Key] = "yes"
			}
		case engines.FieldInt:
			var n int
			if err := json.Unmarshal(raw, &n); err == nil {
				values[e.Key] = strconv.Itoa(n)
			}
		case engines.FieldFloat:
			var fv float64
			if err := json.Unmarshal(raw, &fv); err == nil {
				values[e.Key] = strconv.FormatFloat(fv, 'f', -1, 64)
			}
		case engines.FieldStringList:
			var list []string
			if err := json.Unmarshal(raw, &list); err == nil {
				values[e.Key] = strings.Join(list, "\n")
			}
		default: // engines.FieldString, engines.FieldEnum
			var s string
			if err := json.Unmarshal(raw, &s); err == nil {
				values[e.Key] = s
			}
		}
	}
	f.VLLMParams = values
}
