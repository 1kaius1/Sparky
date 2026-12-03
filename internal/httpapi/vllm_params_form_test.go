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
)

func TestVLLMParamsFromForm_EmptyMapProducesEmptyObject(t *testing.T) {
	raw, err := vllmParamsFromForm(map[string]string{})
	if err != nil {
		t.Fatalf("vllmParamsFromForm() error: %v", err)
	}
	if string(raw) != "{}" {
		t.Errorf("vllmParamsFromForm({}) = %s, want {}", raw)
	}
}

// One real catalog key per FieldType, exactly as vllm_catalog_test.go's own
// regression table names them, plus extra_args - not a hand-typed field,
// since the generic conversion loop is what's under test here, not any one
// flag's existence.
func TestVLLMParamsFromForm_OnePerType(t *testing.T) {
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
	raw, err := vllmParamsFromForm(values)
	if err != nil {
		t.Fatalf("vllmParamsFromForm() error: %v", err)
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

func TestVLLMParamsFromForm_ParseErrorNamesTheField(t *testing.T) {
	tests := map[string]map[string]string{
		"int":   {"tensor_parallel_size": "many"},
		"float": {"gpu_memory_utilization": "lots"},
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := vllmParamsFromForm(values)
			if err == nil {
				t.Fatalf("vllmParamsFromForm(%v) accepted", values)
			}
			for key := range values {
				if !strings.Contains(err.Error(), key) {
					t.Errorf("error %v does not name the field %q", err, key)
				}
			}
		})
	}
}

func TestApplyVLLMParamsToForm_RoundTrips(t *testing.T) {
	values := map[string]string{
		"tensor_parallel_size": "4",
		"dtype":                "bfloat16",
		"device_ids":           "0\n1\n2",
		"trust_remote_code":    "yes",
		"extra_args":           "--foo=bar\n--baz",
	}
	raw, err := vllmParamsFromForm(values)
	if err != nil {
		t.Fatalf("vllmParamsFromForm() error: %v", err)
	}

	var f profileFormValues
	applyVLLMParamsToForm(&f, raw)

	want := map[string]string{
		"tensor_parallel_size": "4",
		"dtype":                "bfloat16",
		"device_ids":           "0\n1\n2",
		"trust_remote_code":    "yes",
		"extra_args":           "--foo=bar\n--baz",
	}
	for key, v := range want {
		if f.VLLMParams[key] != v {
			t.Errorf("VLLMParams[%q] = %q, want %q", key, f.VLLMParams[key], v)
		}
	}
}

func TestApplyVLLMParamsToForm_UndecodableValueLeavesFieldsBlank(t *testing.T) {
	var f profileFormValues
	applyVLLMParamsToForm(&f, json.RawMessage(`not json`))
	if len(f.VLLMParams) != 0 {
		t.Errorf("VLLMParams = %v, want empty for an undecodable engine_params", f.VLLMParams)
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

func TestHandleProfileEngineParamsSection_NonVLLM_RendersRawTextarea(t *testing.T) {
	api := profileFormAPI(t, &fakeProfileEditor{})
	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/engine-params-section?engine_type=llamacpp", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="engine_params"`) {
		t.Errorf("llamacpp section is missing the raw JSON textarea: %s", body)
	}
	if strings.Contains(body, `name="vp_tensor_parallel_size"`) {
		t.Errorf("llamacpp section unexpectedly shows a vLLM catalog field: %s", body)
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
