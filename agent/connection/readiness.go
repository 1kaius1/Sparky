// SPDX-License-Identifier: AGPL-3.0-or-later

package connection

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/1kaius1/Sparky/internal/agentproto"
)

// defaultInstanceStartupTimeout is used when Config.InstanceStartupTimeout
// is non-positive - see that field's own doc comment. Generous on purpose:
// this only matters for the rare "never comes up, never crashes" case,
// since waitForReady already returns as soon as a real completion succeeds
// (usually far sooner) or as soon as the process/container exits (also far
// sooner) - a legitimately large model loading from disk is the case this
// number has to accommodate. 10 minutes was not enough on real hardware: a
// 43 GB NVFP4 checkpoint on a DGX Spark spends about 5 minutes loading
// weights and several more on torch.compile and CUDA graph capture before
// vLLM serves, so the load was reported failed seconds before it succeeded.
// Keep in step with agent/config's defaultInstanceStartupTimeoutSecs.
const defaultInstanceStartupTimeout = 30 * time.Minute

// readinessPollInterval is how often waitForReady re-checks liveness/
// readiness while waiting.
const readinessPollInterval = 2 * time.Second

// readinessProbeHTTPTimeout bounds one readiness-probe HTTP call
// (models-list ping or the completion probe itself) - short, since a slow
// response here is itself evidence the engine isn't ready yet, not
// something worth waiting out within a single attempt.
const readinessProbeHTTPTimeout = 5 * time.Second

// healthCheckHTTPTimeout bounds one periodic health-check HTTP call - see
// sendInstanceHealth. Short for the same reason as
// readinessProbeHTTPTimeout: a slow response is itself the unhealthy
// signal.
const healthCheckHTTPTimeout = 5 * time.Second

// logsTailLines bounds how much diagnostic output waitForReady asks
// runtime.Backend.Logs for when building a failure message - enough to
// show a real error (a Python traceback, a CUDA OOM dump), not a full
// history.
const logsTailLines = 200

// errorMessageLogExcerptBytes bounds how much of Logs' output actually
// gets attached to a failed InstanceResult's error message - agentproto
// messages travel over the same WebSocket connection as everything else,
// so this stays a reasonable size regardless of how much a real container
// happened to log before dying.
const errorMessageLogExcerptBytes = 4096

// readinessProbePrompt is the fixed prompt sent to confirm an instance can
// genuinely generate, not just that its HTTP server answers - see
// waitForReady's own doc comment for why a real generation is checked
// structurally (a well-formed, non-empty, non-error response) rather than
// for any particular "known good" content: Sparky launches whatever model
// a profile names, so there is no way to know in advance what a "correct"
// answer to any prompt looks like for an arbitrary model.
const readinessProbePrompt = "Reply with a single word."

// engineProbe describes how to confirm an instance of a given engine type
// is genuinely ready to serve, and how to read its ongoing load signal -
// agent-side engine knowledge kept deliberately minimal and duplicated
// from internal/engines rather than imported, same reasoning as
// buildEngineLaunchArgs' own vllmDefaultImage constant: agent-side code
// never imports internal/'s server-side packages. vLLM, Aphrodite, and
// llama.cpp's server mode are all OpenAI-API-compatible, so every engine
// type shares one definition today - a future engine type with a
// different API shape would get its own entry instead of forcing a
// change here. llama.cpp specifically is unverified against real
// hardware - no llama.cpp launch has ever been tested through Sparky
// end to end (see PLANNING.md Known Issues) - so its entry is correct in
// principle, not empirically confirmed the way vLLM's is.
type engineProbe struct {
	// modelsPath is polled first, before any completion is attempted -
	// proves the HTTP API layer itself is up (the engine process is
	// alive and has bound its port) without spending a real generation
	// on a check that would just fail anyway if the server isn't even
	// listening yet.
	modelsPath string
	// chatCompletionsPath is where the real readiness probe (and,
	// implicitly, the model's own real usage) is served.
	chatCompletionsPath string
	// metricsPath is a best-effort Prometheus-format endpoint
	// sendInstanceHealth reads for the load-derived signal - empty means
	// this engine type has no known metrics endpoint (nothing is read,
	// InstanceHealth.Detail stays empty, matching Detail's own "not every
	// engine type reports this" framing).
	metricsPath string
}

var engineProbes = map[string]engineProbe{
	"vllm":      {modelsPath: "/v1/models", chatCompletionsPath: "/v1/chat/completions", metricsPath: "/metrics"},
	"aphrodite": {modelsPath: "/v1/models", chatCompletionsPath: "/v1/chat/completions", metricsPath: "/metrics"},
	"llamacpp":  {modelsPath: "/v1/models", chatCompletionsPath: "/v1/chat/completions", metricsPath: "/metrics"},
}

// activeInstance is what sendInstanceHealth needs to keep checking an
// instance runLoad has confirmed running - see Conn.activeInstances.
type activeInstance struct {
	Port       int
	ModelPath  string
	EngineType string
}

// trackActiveInstance records instanceID as confirmed running - called by
// runLoad only after waitForReady succeeds, never before, so
// sendInstanceHealth never polls an instance that hasn't itself been
// proven ready yet.
func (c *Conn) trackActiveInstance(instanceID string, port int, modelPath, engineType string) {
	c.activeMu.Lock()
	defer c.activeMu.Unlock()
	c.activeInstances[instanceID] = activeInstance{Port: port, ModelPath: modelPath, EngineType: engineType}
}

// isActiveInstance reports whether this agent is tracking instanceID as a
// running instance - one it has proven ready or resumed after a restart.
func (c *Conn) isActiveInstance(instanceID string) bool {
	c.activeMu.Lock()
	defer c.activeMu.Unlock()
	_, ok := c.activeInstances[instanceID]
	return ok
}

// resumeHealthTracking starts periodic health checks for an instance the
// central app says is running but this process did not start - one that
// survived an agent restart (a container is managed by the runtime daemon,
// and a bare-metal engine's port is the central app's record). The tracking
// map is in memory only, so without this every agent upgrade or
// crash-restart silently ended health reporting for whatever was loaded: its
// health froze at the last pre-restart value and an engine that later hung
// or died was never noticed. An instance already tracked is left alone, and
// one the central app gave no usable port or engine type for (an older
// central app) cannot be resumed. The first check runs at once rather than
// after a full interval, so the Dashboard stops showing the frozen value
// straight away.
func (c *Conn) resumeHealthTracking(ctx context.Context, conn *websocket.Conn, check agentproto.CheckInstance) {
	if check.Port <= 0 {
		return
	}
	if _, ok := engineProbes[check.EngineType]; !ok {
		c.logger.Printf("agent connection: cannot resume health checks for instance %s: engine type %q is not one the health check knows", check.InstanceID, check.EngineType)
		return
	}

	c.activeMu.Lock()
	_, tracked := c.activeInstances[check.InstanceID]
	if !tracked {
		// No model path: the health check never uses it, and the central
		// app does not need to send it.
		c.activeInstances[check.InstanceID] = activeInstance{Port: check.Port, EngineType: check.EngineType}
	}
	c.activeMu.Unlock()
	if tracked {
		return
	}

	c.logger.Printf("agent connection: resumed health checks for instance %s on port %d", check.InstanceID, check.Port)
	client := &http.Client{Timeout: healthCheckHTTPTimeout}
	c.checkInstanceHealth(ctx, conn, client, check.InstanceID, activeInstance{Port: check.Port, EngineType: check.EngineType})
}

// untrackActiveInstance stops sendInstanceHealth from checking instanceID
// - called by runUnload regardless of whether the stop itself succeeded.
func (c *Conn) untrackActiveInstance(instanceID string) {
	c.activeMu.Lock()
	defer c.activeMu.Unlock()
	delete(c.activeInstances, instanceID)
}

// snapshotActiveInstances returns a point-in-time copy of every instance
// currently tracked - a copy, not the live map, so sendInstanceHealth can
// iterate it without holding activeMu for the whole (potentially slow,
// network-bound) duration of a health-check pass.
func (c *Conn) snapshotActiveInstances() map[string]activeInstance {
	c.activeMu.Lock()
	defer c.activeMu.Unlock()
	snapshot := make(map[string]activeInstance, len(c.activeInstances))
	for id, inst := range c.activeInstances {
		snapshot[id] = inst
	}
	return snapshot
}

// waitForReady polls until instanceID is confirmed genuinely serving, or
// gives up - the fix for a real silent-success bug (see runLoad's own doc
// comment): runtime.Start succeeding only means the process/container
// itself launched, never that the engine inside it came up. Three
// possible outcomes:
//
//  1. The process/container exits before becoming ready - failure,
//     returned immediately rather than waiting out the rest of timeout,
//     since there is nothing left to wait for.
//  2. A real chat-completion probe succeeds (after the API layer itself
//     first responds to a cheap models-list check) - ready, returned as
//     soon as it happens rather than waiting out the rest of timeout.
//  3. Neither happens before timeout elapses - failure. A load that never
//     becomes reachable is exactly the silent-success bug this exists to
//     prevent, timeout or not - "I gave up waiting" is still an honest
//     failure to report, not a success to assume.
//
// The completion probe names the model by the id the engine itself reports
// at its models-list endpoint, not by the local model path: the central app
// starts the engine with the profile's name as its served model id, so the
// path would be rejected as an unknown model (vLLM answers 404), and asking
// the engine also keeps this correct whichever flag produced the id. If the
// engine reports no usable id the model path is used, which is the id an
// engine uses when it was given no served name (an older central app).
//
// engineType with no known engineProbes entry fails immediately, same
// "can't confirm it, can't claim it" reasoning - an unrecognized engine
// type has no defined way to prove readiness, so it can't be reported
// running either.
func (c *Conn) waitForReady(ctx context.Context, instanceID, engineType string, port int, modelPath string) error {
	timeout := c.cfg.InstanceStartupTimeout
	if timeout <= 0 {
		timeout = defaultInstanceStartupTimeout
	}

	probe, ok := engineProbes[engineType]
	if !ok {
		return fmt.Errorf("no readiness probe known for engine type %q", engineType)
	}

	client := &http.Client{Timeout: readinessProbeHTTPTimeout}
	base := fmt.Sprintf("http://127.0.0.1:%d", port)

	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(readinessPollInterval)
	defer ticker.Stop()

	apiReachable := false
	servedID := ""
	for {
		if running, err := c.runtime.IsRunning(ctx, instanceID); err == nil && !running {
			return fmt.Errorf("process/container exited before becoming ready")
		}

		// Deliberately not else-if: an instance that's already up the
		// very first time either check runs (the common case for a
		// small/fast-loading model) proves readiness in one pass rather
		// than needlessly waiting a full readinessPollInterval between
		// "the API layer is up" and "a completion succeeds."
		if !apiReachable || servedID == "" {
			reachable, id := fetchServedModelID(ctx, client, base+probe.modelsPath)
			apiReachable = apiReachable || reachable
			if id != "" {
				servedID = id
			}
		}
		modelID := servedID
		if modelID == "" {
			modelID = modelPath
		}
		if apiReachable && completionProbeOK(ctx, client, base+probe.chatCompletionsPath, modelID) {
			return nil
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("instance did not become ready within %s", timeout)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// httpGetOK reports whether a plain GET to url succeeds with a 2xx status
// - used for the cheap "is the API layer even up yet" check both
// waitForReady and sendInstanceHealth's reachability check need.
func httpGetOK(ctx context.Context, client *http.Client, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// maxModelsListBytes bounds how much of a models-list response is read to
// find the served model id - the real response is a few hundred bytes.
const maxModelsListBytes = 1 << 20

// modelsListResponse is the minimal OpenAI-compatible models-list shape
// needed to read the id the engine serves its model under.
type modelsListResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

// fetchServedModelID does the same cheap "is the API layer up" GET as
// httpGetOK and, when it answers 2xx, also reads the first model id out of
// the body. reachable is true for any 2xx answer; id is empty when the body
// is not a models list or names no model, which the caller treats as "use
// the model path" rather than as a failure.
func fetchServedModelID(ctx context.Context, client *http.Client, url string) (reachable bool, id string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, ""
	}
	var list modelsListResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxModelsListBytes)).Decode(&list); err != nil || len(list.Data) == 0 {
		return true, ""
	}
	return true, strings.TrimSpace(list.Data[0].ID)
}

// completionProbeRequest/Response are the minimal OpenAI-compatible
// chat-completions shape needed to send readinessProbePrompt and confirm a
// real, well-formed answer came back - see completionProbeOK.
type completionProbeRequest struct {
	Model       string              `json:"model"`
	Messages    []map[string]string `json:"messages"`
	MaxTokens   int                 `json:"max_tokens"`
	Temperature float64             `json:"temperature"`
}

type completionProbeResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
			// Reasoning/ReasoningContent hold a reasoning-tuned model's
			// chain-of-thought (e.g. Qwen3's thinking mode, DeepSeek-R1-
			// style models), separate from Content - a real-hardware
			// finding, not part of the original design. With this probe's
			// small max_tokens, a reasoning model can spend the entire
			// budget on this preamble and never reach Content at all,
			// which the original Content-only check read as "not ready,"
			// looping until timeout despite the engine genuinely
			// generating the whole time (confirmed against a real
			// llama.cpp instance serving such a model). The two field
			// names split across Sparky's three engine types and their
			// own version history, not by engine alone: llama.cpp uses
			// "reasoning_content" by default; current vLLM/Aphrodite use
			// "reasoning", having renamed it from "reasoning_content"
			// (vLLM's own docs warn about exactly this silent-empty-field
			// trap for anyone still checking the old name) - and Sparky's
			// engine_version pinning can point a profile at an older vLLM
			// build still on the pre-rename name. Checking both covers
			// every case without needing to key behavior off engineType.
			Reasoning        string `json:"reasoning"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
}

// completionProbeOK sends one real, minimal chat-completion request and
// reports whether a structurally valid answer came back - HTTP 200, no
// top-level "error" field, at least one choice with non-empty text in
// Content or either reasoning field (see completionProbeResponse's own
// doc comment). Deliberately not checking the content against any
// particular expected value - see readinessProbePrompt's own doc comment
// for why that can't generalize across arbitrary models. temperature: 0
// and a small max_tokens keep this cheap: the goal is proving the forward
// pass works at all (catches a corrupted quantization, a first-request
// CUDA OOM), not exercising real generation quality.
func completionProbeOK(ctx context.Context, client *http.Client, url, modelID string) bool {
	reqBody := completionProbeRequest{
		Model:       modelID,
		Messages:    []map[string]string{{"role": "user", "content": readinessProbePrompt}},
		MaxTokens:   8,
		Temperature: 0,
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return false
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(raw)))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}

	var probeResp completionProbeResponse
	if err := json.NewDecoder(resp.Body).Decode(&probeResp); err != nil {
		return false
	}
	if len(probeResp.Error) > 0 {
		return false
	}
	if len(probeResp.Choices) == 0 {
		return false
	}
	msg := probeResp.Choices[0].Message
	return strings.TrimSpace(msg.Content) != "" ||
		strings.TrimSpace(msg.Reasoning) != "" ||
		strings.TrimSpace(msg.ReasoningContent) != ""
}

// readMetrics best-effort reads url (a Prometheus-format /metrics
// endpoint) and picks out a small, known set of vLLM/Aphrodite metric
// names - see agentproto.InstanceHealth.Detail's own doc comment for why
// this is deliberately not required for correctness: a metrics endpoint
// that's missing, unreachable, or exposes different metric names (e.g.
// llama.cpp, whose Prometheus metric names differ and are unverified
// against real hardware today) just means Detail stays empty, not a
// health-check failure. Prometheus's plain text exposition format is
// "<metric_name>{labels} <value>" per line - confirmed against a real
// vLLM instance's own /metrics output, which does carry a labels segment
// on these two metrics (`engine="0",model_name="..."`), not the bare
// "<metric_name> <value>" this function originally assumed before that
// real check caught it - so the metric name is matched on the prefix
// before any "{", ignoring the labels themselves entirely (this function
// has no need to distinguish per-engine/per-model values, only the
// aggregate reading). Anything else on the line (HELP/TYPE comments,
// unrelated metrics) is ignored.
func readMetrics(ctx context.Context, client *http.Client, url string) map[string]float64 {
	knownMetrics := map[string]string{
		"vllm:num_requests_running": "num_requests_running",
		"vllm:num_requests_waiting": "num_requests_waiting",
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}

	var detail map[string]float64
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		// Strip any "{labels}" segment before matching - real vLLM output
		// carries one on these metrics (engine/model_name), confirmed
		// against a real instance.
		metricName := fields[0]
		if i := strings.IndexByte(metricName, '{'); i >= 0 {
			metricName = metricName[:i]
		}
		detailKey, known := knownMetrics[metricName]
		if !known {
			continue
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue
		}
		if detail == nil {
			detail = make(map[string]float64)
		}
		detail[detailKey] = value
	}
	return detail
}

// truncateForErrorMessage bounds logs to errorMessageLogExcerptBytes,
// keeping the tail (the most recent, most likely relevant output) rather
// than the head.
func truncateForErrorMessage(logs string) string {
	if len(logs) <= errorMessageLogExcerptBytes {
		return logs
	}
	return "..." + logs[len(logs)-errorMessageLogExcerptBytes:]
}

// sendInstanceHealth runs until ctx is canceled, checking every currently
// tracked active instance once per Config.InstanceHealthCheckInterval and
// reporting a healthy/unhealthy verdict - see agentproto.InstanceHealth's
// doc comment and SCHEMA.md Running instances' health_status/
// last_health_check_at, unpopulated by anything before this feature.
// Deliberately a cheap reachability check (GET the engine's own
// models-list endpoint) plus a best-effort read of its /metrics endpoint
// for the load-derived signal, not a repeated real completion the way
// waitForReady's one-time load-readiness check uses - a synthetic
// generation request every interval, forever, for every active instance,
// is real GPU-cycle overhead this periodic check has no need to pay once
// an instance has already proven at launch that it can generate.
func (c *Conn) sendInstanceHealth(ctx context.Context, conn *websocket.Conn) {
	interval := c.cfg.InstanceHealthCheckInterval
	if interval <= 0 {
		c.logger.Printf("agent connection: instance health checks disabled (non-positive InstanceHealthCheckInterval)")
		return
	}

	client := &http.Client{Timeout: healthCheckHTTPTimeout}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for instanceID, inst := range c.snapshotActiveInstances() {
				c.checkInstanceHealth(ctx, conn, client, instanceID, inst)
			}
		}
	}
}

// checkInstanceHealth performs and reports one instance's periodic health
// check - split out of sendInstanceHealth's loop body for readability.
func (c *Conn) checkInstanceHealth(ctx context.Context, conn *websocket.Conn, client *http.Client, instanceID string, inst activeInstance) {
	// Ask the runtime before probing the engine: a container or process
	// that is no longer running is dead, which is a different and more
	// useful report than the "unhealthy" an unanswered HTTP probe would
	// give. An error here means the runtime itself could not be asked (for
	// example the daemon is unreachable), which says nothing about the
	// instance, so nothing is reported rather than guessing - the same
	// "I don't know is not a verdict" rule as runCheckInstance.
	running, err := c.runtime.IsRunning(ctx, instanceID)
	if err != nil {
		c.logger.Printf("agent connection: health check for instance %s could not ask the runtime: %v", instanceID, err)
		return
	}
	if !running {
		c.logger.Printf("agent connection: instance %s is not running, reporting it dead", instanceID)
		c.sendInstanceHealthReport(ctx, conn, instanceID, agentproto.InstanceHealthStatusDead, nil)
		return
	}

	probe, ok := engineProbes[inst.EngineType]
	if !ok {
		// Same "can't check it, can't claim it" reasoning as
		// waitForReady - though in practice this can't happen, since
		// trackActiveInstance is only ever called after waitForReady
		// already resolved the same engine type successfully.
		return
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", inst.Port)

	status := agentproto.InstanceHealthStatusHealthy
	var detail map[string]float64
	if !httpGetOK(ctx, client, base+probe.modelsPath) {
		status = agentproto.InstanceHealthStatusUnhealthy
	} else if probe.metricsPath != "" {
		detail = readMetrics(ctx, client, base+probe.metricsPath)
	}

	c.sendInstanceHealthReport(ctx, conn, instanceID, status, detail)
}

// sendInstanceHealthReport sends one instance_health message - shared by the
// periodic check above and runCheckInstance's reconnect sweep, which both
// need to report a dead instance.
func (c *Conn) sendInstanceHealthReport(ctx context.Context, conn *websocket.Conn, instanceID, status string, detail map[string]float64) {
	env, err := agentproto.NewEnvelope(agentproto.TypeInstanceHealth, "", agentproto.InstanceHealth{
		InstanceID: instanceID,
		Status:     status,
		CheckedAt:  time.Now(),
		Detail:     detail,
	})
	if err != nil {
		c.logger.Printf("agent connection: build instance_health for %s: %v", instanceID, err)
		return
	}
	raw, err := json.Marshal(env)
	if err != nil {
		c.logger.Printf("agent connection: marshal instance_health for %s: %v", instanceID, err)
		return
	}
	// conn.Write is safe for concurrent use - see runTransfer's progress
	// closure for the same claim and its source.
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		c.logger.Printf("agent connection: send instance_health for %s: %v", instanceID, err)
	}
}
