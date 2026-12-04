// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/engines"
)

func TestCatalogParamsFromForm_EmptyMapProducesEmptyObject(t *testing.T) {
	raw, err := catalogParamsFromForm(engines.VLLMCatalog(), map[string]string{})
	if err != nil {
		t.Fatalf("catalogParamsFromForm() error: %v", err)
	}
	if string(raw) != "{}" {
		t.Errorf("catalogParamsFromForm({}) = %s, want {}", raw)
	}
}

// One real catalog key per FieldType, exactly as vllm_catalog_test.go's own
// regression table names them, plus extra_args - not a hand-typed field,
// since the generic conversion loop is what's under test here, not any one
// flag's existence.
func TestCatalogParamsFromForm_VLLM_OnePerType(t *testing.T) {
	values := map[string]string{
		"tensor_parallel_size":   "4",         // FieldInt
		"gpu_memory_utilization": "0.85",      // FieldFloat
		"quantization":           "awq",       // FieldString
		"dtype":                  "bfloat16",  // FieldEnum
		"device_ids":             "0\n1\n2",   // FieldStringList
		"trust_remote_code":      "yes",       // FieldBool, checked
		"enforce_eager":          "",          // FieldBool, unchecked - omitted
		"extra_args":             "--foo=bar", // not a catalog key
	}
	raw, err := catalogParamsFromForm(engines.VLLMCatalog(), values)
	if err != nil {
		t.Fatalf("catalogParamsFromForm() error: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("result is not a JSON object: %v", err)
	}
	want := map[string]any{
		"tensor_parallel_size":   float64(4),
		"gpu_memory_utilization": 0.85,
		"quantization":           "awq",
		"dtype":                  "bfloat16",
		"device_ids":             []any{"0", "1", "2"},
		"trust_remote_code":      true,
		"extra_args":             []any{"--foo=bar"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("params = %#v, want %#v", got, want)
	}
}

// Same shape, llama.cpp's own catalog - confirms the conversion loop is
// genuinely catalog-agnostic, not accidentally still vLLM-specific.
func TestCatalogParamsFromForm_LlamaCPP_OnePerType(t *testing.T) {
	values := map[string]string{
		"ctx_size":        "4096",     // FieldInt
		"yarn_ext_factor": "0.5",      // FieldFloat
		"grammar":         "root ::=", // FieldString
		"flash_attn":      "on",       // FieldEnum
		"lora":            "a\nb",     // FieldStringList
		"warmup":          "yes",      // FieldBool, checked
		"special":         "",         // FieldBool, unchecked - omitted
		"extra_args":      "--api-key secret",
	}
	raw, err := catalogParamsFromForm(engines.LlamaCPPCatalog(), values)
	if err != nil {
		t.Fatalf("catalogParamsFromForm() error: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("result is not a JSON object: %v", err)
	}
	want := map[string]any{
		"ctx_size":        float64(4096),
		"yarn_ext_factor": 0.5,
		"grammar":         "root ::=",
		"flash_attn":      "on",
		"lora":            []any{"a", "b"},
		"warmup":          true,
		"extra_args":      []any{"--api-key secret"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("params = %#v, want %#v", got, want)
	}
}

func TestCatalogParamsFromForm_ParseErrorNamesTheField(t *testing.T) {
	tests := map[string]map[string]string{
		"int":   {"tensor_parallel_size": "many"},
		"float": {"gpu_memory_utilization": "lots"},
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := catalogParamsFromForm(engines.VLLMCatalog(), values)
			if err == nil {
				t.Fatalf("catalogParamsFromForm(%v) accepted", values)
			}
			for key := range values {
				if !strings.Contains(err.Error(), key) {
					t.Errorf("error %v does not name the field %q", err, key)
				}
			}
		})
	}
}

func TestApplyCatalogParamsToForm_RoundTrips(t *testing.T) {
	values := map[string]string{
		"tensor_parallel_size": "4",
		"dtype":                "bfloat16",
		"device_ids":           "0\n1\n2",
		"trust_remote_code":    "yes",
		"extra_args":           "--foo=bar\n--baz",
	}
	raw, err := catalogParamsFromForm(engines.VLLMCatalog(), values)
	if err != nil {
		t.Fatalf("catalogParamsFromForm() error: %v", err)
	}

	var f profileFormValues
	applyCatalogParamsToForm(engines.VLLMCatalog(), &f, raw)

	for key, v := range values {
		if f.EngineParams[key] != v {
			t.Errorf("EngineParams[%q] = %q, want %q", key, f.EngineParams[key], v)
		}
	}
}

func TestApplyCatalogParamsToForm_UndecodableValueLeavesFieldsBlank(t *testing.T) {
	var f profileFormValues
	applyCatalogParamsToForm(engines.VLLMCatalog(), &f, json.RawMessage(`not json`))
	if len(f.EngineParams) != 0 {
		t.Errorf("EngineParams = %v, want empty for an undecodable engine_params", f.EngineParams)
	}
}

func TestHandleProfileEngineParamsSection_VLLM_RendersCatalogGroups(t *testing.T) {
	api := profileFormAPI(t, &fakeProfileEditor{})
	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/engine-params-section?engine_type=vllm", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="vp_tensor_parallel_size"`) {
		t.Errorf("vllm section is missing a known catalog field: %s", body)
	}
	if !strings.Contains(body, "ModelConfig") {
		t.Errorf("vllm section is missing a group heading: %s", body)
	}
	if strings.Contains(body, `name="engine_params"`) {
		t.Errorf("vllm section unexpectedly shows the raw JSON textarea: %s", body)
	}
}

func TestHandleProfileEngineParamsSection_LlamaCPP_RendersCatalogGroups(t *testing.T) {
	api := profileFormAPI(t, &fakeProfileEditor{})
	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/engine-params-section?engine_type=llamacpp", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="vp_ctx_size"`) {
		t.Errorf("llamacpp section is missing a known catalog field: %s", body)
	}
	if !strings.Contains(body, "Common params") {
		t.Errorf("llamacpp section is missing a group heading: %s", body)
	}
	if strings.Contains(body, `name="engine_params"`) {
		t.Errorf("llamacpp section unexpectedly shows the raw JSON textarea: %s", body)
	}
	if strings.Contains(body, `name="vp_tensor_parallel_size"`) {
		t.Errorf("llamacpp section unexpectedly shows a vLLM catalog field: %s", body)
	}
}

// aphrodite has no adapter and no catalog - the genuine "no catalog yet"
// fallback case, not reachable through the profile form's own engine_type
// dropdown (which never offers it), but exercised directly here to confirm
// catalogForEngineType's fallback path still works for an uncataloged
// engine type.
func TestHandleProfileEngineParamsSection_NoCatalog_RendersRawTextarea(t *testing.T) {
	api := profileFormAPI(t, &fakeProfileEditor{})
	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/engine-params-section?engine_type=aphrodite", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="engine_params"`) {
		t.Errorf("uncataloged section is missing the raw JSON textarea: %s", body)
	}
	if strings.Contains(body, `name="vp_tensor_parallel_size"`) {
		t.Errorf("uncataloged section unexpectedly shows a vLLM catalog field: %s", body)
	}
}

func TestHandleProfileEngineParamsSection_PrefillsFromStoredEngineParams(t *testing.T) {
	api := profileFormAPI(t, &fakeProfileEditor{})
	req := newAuthenticatedRequest(t, http.MethodGet,
		`/profiles/engine-params-section?engine_type=vllm&prefill_engine_params=`+`%7B%22tensor_parallel_size%22%3A4%7D`, "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `value="4"`) {
		t.Errorf("vllm section does not prefill the stored tensor_parallel_size: %s", rec.Body.String())
	}
}

// htmx's own requests (hx-get, exactly how this partial is always actually
// loaded) carry HX-Request, which respondUnauthenticated answers with a 401
// plus HX-Redirect rather than a plain 302 - the 302 is for a direct
// browser navigation, which this partial's own URL is never meant for.
func TestHandleProfileEngineParamsSection_Unauthenticated(t *testing.T) {
	api := profileFormAPI(t, &fakeProfileEditor{})
	req := httptest.NewRequest(http.MethodGet, "/profiles/engine-params-section?engine_type=vllm", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestHandleProfileEngineParamsSection_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["ro-1"] = &db.User{ID: "ro-1", Tier: db.TierReadOnly}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeProfileEditor{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})
	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/engine-params-section?engine_type=vllm", "ro-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}
