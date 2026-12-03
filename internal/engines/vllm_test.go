// SPDX-License-Identifier: AGPL-3.0-or-later

package engines

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestVLLMAdapter_ValidateParams_Valid(t *testing.T) {
	tests := map[string]string{
		"empty object":                           `{}`,
		"all known fields":                       `{"tensor_parallel_size":2,"gpu_memory_utilization":0.9,"dtype":"bfloat16","quantization":"awq","max_model_len":4096}`,
		"gpu_memory_utilization at upper bound":  `{"gpu_memory_utilization":1}`,
		"real production launch shape":           `{"max_model_len":32768,"served_model_name":"Qwen3.8-27B-FP8","kv_cache_dtype":"fp8","max_num_batched_tokens":32768,"max_num_seqs":16,"enable_chunked_prefill":true,"enable_auto_tool_choice":true,"tool_call_parser":"qwen3_coder"}`,
		"tool_call_parser with auto tool choice": `{"enable_auto_tool_choice":true,"tool_call_parser":"qwen3_coder"}`,
		"enable_chunked_prefill false":           `{"enable_chunked_prefill":false}`,
		// --speculative-config has a nested-object value, so it is not in
		// the catalog (PLANNING.md's 2026-12-02 Decisions Log entry) and
		// stays a valid extra_args example.
		"extra_args": `{"extra_args":["--speculative-config={\"method\":\"mtp\"}"]}`,
	}
	a := vllmAdapter{}
	for name, params := range tests {
		t.Run(name, func(t *testing.T) {
			if err := a.ValidateParams(json.RawMessage(params)); err != nil {
				t.Errorf("ValidateParams(%s) error: %v", params, err)
			}
		})
	}
}

func TestVLLMAdapter_ValidateParams_Invalid(t *testing.T) {
	tests := map[string]string{
		"empty params":                                        ``,
		"not an object":                                       `[1,2,3]`,
		"malformed JSON":                                      `{`,
		"tensor_parallel_size zero":                           `{"tensor_parallel_size":0}`,
		"tensor_parallel_size negative":                       `{"tensor_parallel_size":-1}`,
		"gpu_memory_utilization zero":                         `{"gpu_memory_utilization":0}`,
		"gpu_memory_utilization too high":                     `{"gpu_memory_utilization":1.5}`,
		"max_model_len zero":                                  `{"max_model_len":0}`,
		"tensor_parallel_size wrong type":                     `{"tensor_parallel_size":"four"}`,
		"unknown key":                                         `{"unknown_flag":"whatever","tensor_parallel_size":1}`,
		"max_num_batched_tokens zero":                         `{"max_num_batched_tokens":0}`,
		"max_num_seqs zero":                                   `{"max_num_seqs":0}`,
		"tool_call_parser without enable_auto_tool_choice":    `{"tool_call_parser":"qwen3_coder"}`,
		"tool_call_parser with enable_auto_tool_choice false": `{"enable_auto_tool_choice":false,"tool_call_parser":"qwen3_coder"}`,
	}
	a := vllmAdapter{}
	for name, params := range tests {
		t.Run(name, func(t *testing.T) {
			err := a.ValidateParams(json.RawMessage(params))
			if !errors.Is(err, ErrInvalidParams) {
				t.Errorf("ValidateParams(%s) error = %v, want ErrInvalidParams", params, err)
			}
		})
	}
}

func TestVLLMAdapter_ValidateParams_UnknownKey_ErrorNamesTheKey(t *testing.T) {
	a := vllmAdapter{}
	err := a.ValidateParams(json.RawMessage(`{"unknown_flag":"whatever"}`))
	if err == nil || !strings.Contains(err.Error(), "unknown_flag") {
		t.Errorf("ValidateParams() error = %v, want it to name the unrecognized key %q", err, "unknown_flag")
	}
}

func TestVLLMAdapter_BuildLaunchSpec(t *testing.T) {
	tests := map[string]struct {
		params string
		served string // the profile name passed as the served model name
		want   []string
	}{
		"empty object, no flags": {`{}`, "", nil},
		// Argument order follows vllmCatalog's own order (vLLM's own docs
		// grouping: ModelConfig before ParallelConfig before CacheConfig) -
		// functionally irrelevant to vLLM's argparse-based CLI, which reads
		// any permutation of flags identically, so this is simply the real,
		// deterministic output rather than a hand-picked order.
		"all known fields": {
			`{"tensor_parallel_size":2,"gpu_memory_utilization":0.9,"dtype":"bfloat16","quantization":"awq","max_model_len":4096}`,
			"",
			[]string{"--dtype=bfloat16", "--max-model-len", "4096", "--quantization=awq", "--tensor-parallel-size", "2", "--gpu-memory-utilization", "0.9"},
		},
		"real production launch shape; the profile name wins over served_model_name in params": {
			`{"max_model_len":32768,"served_model_name":"Qwen3.8-27B-FP8","kv_cache_dtype":"fp8","max_num_batched_tokens":32768,"max_num_seqs":16,"enable_chunked_prefill":true,"enable_auto_tool_choice":true,"tool_call_parser":"qwen3_coder"}`,
			"my-profile",
			[]string{
				"--max-model-len", "32768",
				"--served-model-name=my-profile",
				"--kv-cache-dtype=fp8",
				"--max-num-batched-tokens", "32768",
				"--max-num-seqs", "16",
				"--enable-chunked-prefill",
				"--enable-auto-tool-choice",
				"--tool-call-parser=qwen3_coder",
			},
		},
		// vLLM's own current docs confirm a real --disable-chunked-prefill
		// negation form that did not exist (or was not yet confirmed) when
		// this field was first added - see vllm_catalog.go's own entry and
		// PLANNING.md's 2026-12-02 Decisions Log entry. false now correctly
		// emits it, rather than being omitted as if unset.
		"enable_chunked_prefill false emits the real --disable-... form": {
			`{"enable_chunked_prefill":false}`,
			"",
			[]string{"--disable-chunked-prefill"},
		},
		"only the served model name": {`{}`, "my-profile", []string{"--served-model-name=my-profile"}},
	}
	a := vllmAdapter{}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			spec, err := a.BuildLaunchSpec(json.RawMessage(tt.params), tt.served)
			if err != nil {
				t.Fatalf("BuildLaunchSpec(%s) error: %v", tt.params, err)
			}
			if spec.Image != vllmImage {
				t.Errorf("Image = %q, want %q", spec.Image, vllmImage)
			}
			if !reflect.DeepEqual(spec.Args, tt.want) {
				t.Errorf("Args = %v, want %v", spec.Args, tt.want)
			}
		})
	}
}

// shm_size_gb moved to container options (internal/launchopts); a profile that
// still carries it in engine_params must be rejected rather than ignored, so a
// stale value cannot sit in the JSON doing nothing. Migration 000049 moves
// existing rows.
func TestVLLMAdapter_ShmSizeGB_NoLongerAnEngineParam(t *testing.T) {
	err := vllmAdapter{}.ValidateParams(json.RawMessage(`{"shm_size_gb":16}`))
	if err == nil || !strings.Contains(err.Error(), "shm_size_gb") {
		t.Errorf("ValidateParams() error = %v, want it to reject shm_size_gb by name", err)
	}
}

// --speculative-config and --compilation-config both have nested-object
// values, so neither is in the catalog (PLANNING.md's 2026-12-02 Decisions
// Log entry) - genuine examples of the extra_args escape hatch this feature
// leaves in place, not flags that merely lack a typed key yet.
func TestVLLMAdapter_ExtraArgs(t *testing.T) {
	a := vllmAdapter{}
	params := json.RawMessage(`{"max_model_len":4096,"extra_args":["--speculative-config={\"method\":\"mtp\"}","--compilation-config={\"level\":3}"]}`)
	if err := a.ValidateParams(params); err != nil {
		t.Fatalf("ValidateParams() error: %v", err)
	}
	spec, err := a.BuildLaunchSpec(params, "my-profile")
	if err != nil {
		t.Fatalf("BuildLaunchSpec() error: %v", err)
	}
	want := []string{
		"--max-model-len", "4096",
		"--served-model-name=my-profile",
		`--speculative-config={"method":"mtp"}`, `--compilation-config={"level":3}`,
	}
	if !reflect.DeepEqual(spec.Args, want) {
		t.Errorf("Args = %v, want %v (extra_args last, verbatim)", spec.Args, want)
	}
}

func TestVLLMAdapter_ExtraArgs_Rejected(t *testing.T) {
	tests := map[string]string{
		"empty entry":        `{"extra_args":[""]}`,
		"model":              `{"extra_args":["--model","/x"]}`,
		"model with equals":  `{"extra_args":["--model=/x"]}`,
		"port":               `{"extra_args":["--port","9000"]}`,
		"host":               `{"extra_args":["--host=1.2.3.4"]}`,
		"served-model-name":  `{"extra_args":["--served-model-name=other"]}`,
		"not a string array": `{"extra_args":[1]}`,
	}
	a := vllmAdapter{}
	for name, params := range tests {
		t.Run(name, func(t *testing.T) {
			if err := a.ValidateParams(json.RawMessage(params)); !errors.Is(err, ErrInvalidParams) {
				t.Errorf("ValidateParams(%s) error = %v, want ErrInvalidParams", params, err)
			}
		})
	}
}

func TestVLLMAdapter_BuildLaunchSpec_InvalidParams(t *testing.T) {
	tests := map[string]string{
		"empty params": ``,
		"unknown key":  `{"unknown_flag":"whatever","tensor_parallel_size":1}`,
	}
	a := vllmAdapter{}
	for name, params := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := a.BuildLaunchSpec(json.RawMessage(params), "my-profile"); !errors.Is(err, ErrInvalidParams) {
				t.Errorf("BuildLaunchSpec(%s) error = %v, want ErrInvalidParams", params, err)
			}
		})
	}
}

// The adapter passes the name through untouched (ValidModelID is enforced
// upstream, when a profile is saved and again at launch). As defense in
// depth the --flag=value form keeps even an unvalidated name to one argv
// entry, so a name with spaces or a leading "-" cannot be read as another
// flag.
func TestVLLMAdapter_BuildLaunchSpec_ServedModelNameIsOneArgvEntry(t *testing.T) {
	a := vllmAdapter{}
	for _, name := range []string{"Qwen3 8B (FP8)", "caf\u00e9 model", "team/llama 3.1", "--not-a-flag", "a=b"} {
		spec, err := a.BuildLaunchSpec(json.RawMessage(`{"max_model_len":4096}`), name)
		if err != nil {
			t.Fatalf("BuildLaunchSpec() error for %q: %v", name, err)
		}
		want := []string{"--max-model-len", "4096", "--served-model-name=" + name}
		if !reflect.DeepEqual(spec.Args, want) {
			t.Errorf("name %q: Args = %q, want %q", name, spec.Args, want)
		}
	}
}

// A served_model_name saved in a profile's engine_params before the id
// became the profile name is still accepted (existing profiles keep saving
// and launching) but never reaches the command line.
func TestVLLMAdapter_ServedModelNameParamIsAcceptedButIgnored(t *testing.T) {
	a := vllmAdapter{}
	params := json.RawMessage(`{"served_model_name":"old-name"}`)
	if err := a.ValidateParams(params); err != nil {
		t.Fatalf("ValidateParams() error: %v, want the legacy key still accepted", err)
	}
	for _, served := range []string{"", "profile-name"} {
		spec, err := a.BuildLaunchSpec(params, served)
		if err != nil {
			t.Fatalf("BuildLaunchSpec() error: %v", err)
		}
		for _, arg := range spec.Args {
			if strings.Contains(arg, "old-name") {
				t.Errorf("served %q: Args = %q contain the ignored params value", served, spec.Args)
			}
		}
	}
}

// One real catalog entry per FieldType, picked from the actual generated
// catalog - not a hand-typed field, since there is no reason to hand-verify
// 234 entries individually when the generic ValidateParams/BuildLaunchSpec
// loop is what is actually under test here, not any one flag's existence.
func TestVLLMAdapter_BuildLaunchSpec_OnePerFieldType(t *testing.T) {
	a := vllmAdapter{}
	tests := map[string]struct {
		params string
		want   []string
	}{
		"FieldInt (tensor_parallel_size)":                           {`{"tensor_parallel_size":4}`, []string{"--tensor-parallel-size", "4"}},
		"FieldFloat (gpu_memory_utilization)":                       {`{"gpu_memory_utilization":0.85}`, []string{"--gpu-memory-utilization", "0.85"}},
		"FieldString (quantization)":                                {`{"quantization":"awq"}`, []string{"--quantization=awq"}},
		"FieldEnum (dtype)":                                         {`{"dtype":"bfloat16"}`, []string{"--dtype=bfloat16"}},
		"FieldStringList (device_ids)":                              {`{"device_ids":["0","1","2"]}`, []string{"--device-ids=0,1,2"}},
		"FieldBool with NegationFlag, true (trust_remote_code)":     {`{"trust_remote_code":true}`, []string{"--trust-remote-code"}},
		"FieldBool with NegationFlag, false (trust_remote_code)":    {`{"trust_remote_code":false}`, []string{"--no-trust-remote-code"}},
		"FieldBool with no NegationFlag, false (disable_log_stats)": {`{"disable_log_stats":false}`, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if err := a.ValidateParams(json.RawMessage(tt.params)); err != nil {
				t.Fatalf("ValidateParams(%s) error: %v", tt.params, err)
			}
			spec, err := a.BuildLaunchSpec(json.RawMessage(tt.params), "")
			if err != nil {
				t.Fatalf("BuildLaunchSpec(%s) error: %v", tt.params, err)
			}
			if !reflect.DeepEqual(spec.Args, tt.want) {
				t.Errorf("Args = %v, want %v", spec.Args, tt.want)
			}
		})
	}
}

// dcp_comm_backend is a real catalog entry whose "Possible choices" list
// vLLM's own docs show as including the literal word "None" - meaning
// "leave this unset", not a real value a caller may submit. HasNoneChoice
// records that fact; EnumChoices itself never contains "None", so the
// ordinary choice-membership check already rejects it with no special case.
func TestVLLMAdapter_ValidateParams_HasNoneChoiceEnum_RejectsLiteralNone(t *testing.T) {
	a := vllmAdapter{}
	err := a.ValidateParams(json.RawMessage(`{"dcp_comm_backend":"None"}`))
	if !errors.Is(err, ErrInvalidParams) {
		t.Errorf("ValidateParams() error = %v, want ErrInvalidParams for a literal \"None\" on a HasNoneChoice enum", err)
	}
	if err := a.ValidateParams(json.RawMessage(`{"dcp_comm_backend":"ag_rs"}`)); err != nil {
		t.Errorf("ValidateParams() error: %v, want a real choice to still be accepted", err)
	}
}
