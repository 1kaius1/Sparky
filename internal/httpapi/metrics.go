// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"sort"

	"github.com/1kaius1/Sparky/internal/db"
)

// metricsLister is the subset of *metrics.Service this package needs -
// unguarded by RBAC, same reasoning as nodeLister/profileLister/
// instanceLister/transferLister (CLAUDE.md Frontend Conventions, Metrics'
// sidebar tier "Read-only").
type metricsLister interface {
	ListLatestByNode(ctx context.Context) ([]*db.Metric, error)
	ListRecent(ctx context.Context) ([]*db.Metric, error)
	ListLatestGPUByNode(ctx context.Context) ([]*db.GPUMetric, error)
	ListRecentGPU(ctx context.Context) ([]*db.GPUMetric, error)
}

// metricsPageData is the Metrics page's view model.
type metricsPageData struct {
	Rows          []metricsGPURow
	ChartDataJSON template.JS
}

// metricsGPURow is one row of the Metrics page's summary table - one per
// (node, GPU index), since GPU readings are now genuinely per-device (see
// SCHEMA.md GPU metrics). CPUUtilizationPct/SystemMemory are node-level
// values (a node has one CPU/RAM pool regardless of GPU count), repeated on
// every one of that node's GPU rows - the simplest correct rendering,
// avoiding HTML rowspan complexity for what's still a small table at this
// project's scale.
type metricsGPURow struct {
	NodeName          string
	GPUIndex          int
	GPUUtilizationPct string
	GPUMemory         string
	CPUUtilizationPct string
	SystemMemory      string
	RunningModel      string
	Port              string
	RecordedAt        string
}

// chartPoint/chartSeries are the JSON shape web/static/js/metrics.js
// expects - see that file. X is the reading's real timestamp as Unix
// milliseconds (RecordedAt.UnixMilli()), not a pre-formatted string - this
// is what lets the chart plot every series against one shared, continuous
// time axis instead of each series claiming its own set of category
// labels. A pre-formatted "15:04:05" string was the original design, but
// two nodes polling telemetry on independent 5-second intervals almost
// never produce identical formatted strings, so a category axis (which
// only knows how to align series by identical label values) laid two
// real, non-coincident nodes' readings out as two abutting blocks instead
// of one interleaved timeline - a real bug found during the first two-node
// fleet-testing pass (see PLANNING.md's 2026-09-08 Decisions Log entries).
// metrics.js formats this back into a time-of-day string for display, in
// the viewer's own local timezone rather than the server's - a real,
// deliberate behavior change from the old server-formatted string, and an
// improvement for a viewer in a different timezone than the server.
type chartPoint struct {
	X int64   `json:"x"`
	Y float64 `json:"y"`
}

type chartSeries struct {
	Label  string       `json:"label"`
	Points []chartPoint `json:"points"`
}

// metricsChartData is the four-panel chart data shape - GPU utilization
// and GPU memory are one series per (node, GPU index); CPU and system
// memory are one series per node (not GPU-indexed - a node has one CPU/RAM
// pool regardless of GPU count). GPUMemory/SystemMemory points are used MB
// (not a percentage of total) - an absolute value is more directly useful
// for capacity planning than a ratio, and avoids a point looking identical
// whether it's 1GB used on a 2GB GPU or 40GB used on an 80GB one. Shared by
// handleMetrics' inline page render and handleMetricsChartData's
// live-update JSON endpoint.
type metricsChartData struct {
	GPUUtilization []chartSeries `json:"gpuUtilization"`
	GPUMemory      []chartSeries `json:"gpuMemory"`
	CPU            []chartSeries `json:"cpu"`
	SystemMemory   []chartSeries `json:"systemMemory"`
}

func formatMetricMB(used, total float64) string {
	return fmt.Sprintf("%.0f MB / %.0f MB", used, total)
}

// reservedThresholdSuffix marks a chartSeries as a unified-memory node's
// reservation reference line rather than a real reading - metrics.js
// matches on this exact suffix to style it as a dashed, muted flat line
// instead of a themed data series (see buildMemoryPanel below and that
// file's buildDatasets).
const reservedThresholdSuffix = " reserved threshold"

// unifiedSuffix marks a series as belonging to a unified-memory node
// (SCHEMA.md Nodes' is_unified_memory) - GPU memory and system memory are
// the same physical pool there, not two independent ones, which the two
// separate chart panels would otherwise suggest.
const unifiedSuffix = " (unified)"

// buildMetricsChartData groups recent readings into the four chart panels.
// recentNode/recentGPU come back chronologically (oldest first -
// db.MetricsRepository/db.GPUMetricsRepository's own ordering), so each
// series already renders left-to-right on the chart with no reversal
// needed here. nodesByID is keyed by Node.ID - used both for display names
// and, for a unified-memory node, to label its series and (when it also
// has a non-zero MemoryReservedGB) draw a reservation reference line on
// both memory panels.
func buildMetricsChartData(recentNode []*db.Metric, recentGPU []*db.GPUMetric, nodesByID map[string]*db.Node) metricsChartData {
	nodeName := func(id string) string {
		if n, ok := nodesByID[id]; ok {
			return n.Name
		}
		return ""
	}

	type gpuKey struct {
		nodeID string
		index  int
	}
	utilByGPU := make(map[gpuKey][]chartPoint)
	memByGPU := make(map[gpuKey][]chartPoint)
	var gpuOrder []gpuKey
	var gpuMinX, gpuMaxX int64
	for _, m := range recentGPU {
		key := gpuKey{m.NodeID, m.GPUIndex}
		if _, ok := utilByGPU[key]; !ok {
			gpuOrder = append(gpuOrder, key)
		}
		x := m.RecordedAt.UnixMilli()
		if gpuMinX == 0 || x < gpuMinX {
			gpuMinX = x
		}
		if x > gpuMaxX {
			gpuMaxX = x
		}
		utilByGPU[key] = append(utilByGPU[key], chartPoint{X: x, Y: m.UtilizationPct})
		memByGPU[key] = append(memByGPU[key], chartPoint{X: x, Y: m.MemoryUsedMB})
	}
	gpuUtilization := make([]chartSeries, 0, len(gpuOrder))
	gpuMemory := make([]chartSeries, 0, len(gpuOrder))
	seenUnifiedGPUNode := make(map[string]bool)
	for _, key := range gpuOrder {
		name := nodeName(key.nodeID)
		node := nodesByID[key.nodeID]
		memLabel := name
		if node != nil && node.IsUnifiedMemory {
			memLabel += unifiedSuffix
		}
		gpuUtilization = append(gpuUtilization, chartSeries{Label: fmt.Sprintf("%s GPU %d", name, key.index), Points: utilByGPU[key]})
		gpuMemory = append(gpuMemory, chartSeries{Label: fmt.Sprintf("%s GPU %d", memLabel, key.index), Points: memByGPU[key]})

		if node != nil && node.IsUnifiedMemory && node.MemoryReservedGB > 0 && !seenUnifiedGPUNode[key.nodeID] {
			seenUnifiedGPUNode[key.nodeID] = true
			gpuMemory = append(gpuMemory, reservedThresholdLine(name, node, gpuMinX, gpuMaxX))
		}
	}
	sort.Slice(gpuUtilization, func(i, j int) bool { return gpuUtilization[i].Label < gpuUtilization[j].Label })
	sort.Slice(gpuMemory, func(i, j int) bool { return gpuMemory[i].Label < gpuMemory[j].Label })

	cpuByNode := make(map[string][]chartPoint)
	memNodeByNode := make(map[string][]chartPoint)
	var nodeOrder []string
	var nodeMinX, nodeMaxX int64
	for _, m := range recentNode {
		if _, ok := cpuByNode[m.NodeID]; !ok {
			nodeOrder = append(nodeOrder, m.NodeID)
		}
		x := m.RecordedAt.UnixMilli()
		if nodeMinX == 0 || x < nodeMinX {
			nodeMinX = x
		}
		if x > nodeMaxX {
			nodeMaxX = x
		}
		cpuByNode[m.NodeID] = append(cpuByNode[m.NodeID], chartPoint{X: x, Y: m.CPUUtilizationPct})
		memNodeByNode[m.NodeID] = append(memNodeByNode[m.NodeID], chartPoint{X: x, Y: m.SystemMemoryUsedMB})
	}
	cpu := make([]chartSeries, 0, len(nodeOrder))
	systemMemory := make([]chartSeries, 0, len(nodeOrder))
	for _, nodeID := range nodeOrder {
		name := nodeName(nodeID)
		node := nodesByID[nodeID]
		memLabel := name
		if node != nil && node.IsUnifiedMemory {
			memLabel += unifiedSuffix
		}
		cpu = append(cpu, chartSeries{Label: name, Points: cpuByNode[nodeID]})
		systemMemory = append(systemMemory, chartSeries{Label: memLabel, Points: memNodeByNode[nodeID]})

		if node != nil && node.IsUnifiedMemory && node.MemoryReservedGB > 0 {
			systemMemory = append(systemMemory, reservedThresholdLine(name, node, nodeMinX, nodeMaxX))
		}
	}
	sort.Slice(cpu, func(i, j int) bool { return cpu[i].Label < cpu[j].Label })
	sort.Slice(systemMemory, func(i, j int) bool { return systemMemory[i].Label < systemMemory[j].Label })

	return metricsChartData{GPUUtilization: gpuUtilization, GPUMemory: gpuMemory, CPU: cpu, SystemMemory: systemMemory}
}

// reservedThresholdLine builds the flat reference line a unified-memory
// node's non-zero MemoryReservedGB draws on a memory panel - two points
// spanning that panel's own visible time window (minX/maxX, both already
// Unix milliseconds), at the memory remaining after the reservation
// (GPUMemoryGB equals CPUMemoryGB for a unified-memory node - see
// SCHEMA.md Nodes). minX == maxX (a single reading so far) still draws a
// visible flat line: metrics.js's buildDatasets never collapses a
// two-point dataset into nothing.
func reservedThresholdLine(nodeName string, node *db.Node, minX, maxX int64) chartSeries {
	thresholdMB := (node.GPUMemoryGB - node.MemoryReservedGB) * 1024
	return chartSeries{
		Label:  nodeName + reservedThresholdSuffix,
		Points: []chartPoint{{X: minX, Y: thresholdMB}, {X: maxX, Y: thresholdMB}},
	}
}

// runningInfo is one node's currently-running model name and port, if any -
// built from a.instances/a.profiles, both already-wired API fields, no new
// constructor plumbing needed.
type runningInfo struct {
	model string
	port  string
}

func buildRunningByNode(instances []*db.RunningInstance, profiles []*db.Profile) map[string]runningInfo {
	profileNames := make(map[string]string, len(profiles))
	for _, p := range profiles {
		profileNames[p.ID] = p.Name
	}

	running := make(map[string]runningInfo)
	for _, inst := range instances {
		if inst.Status != db.RunningInstanceStatusRunning {
			continue
		}
		port := "-"
		if inst.ActualPort != nil {
			port = fmt.Sprintf("%d", *inst.ActualPort)
		}
		running[inst.PrimaryNodeID] = runningInfo{model: profileNames[inst.ProfileID], port: port}
	}
	return running
}

func (a *API) handleMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	latestNode, err := a.metrics.ListLatestByNode(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list latest metrics by node: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	latestGPU, err := a.metrics.ListLatestGPUByNode(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list latest gpu metrics by node and gpu: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	recentNode, err := a.metrics.ListRecent(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list recent metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	recentGPU, err := a.metrics.ListRecentGPU(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list recent gpu metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nodes, err := a.nodes.ListNodes(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list nodes for metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	instances, err := a.instances.ListInstances(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list instances for metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	profiles, err := a.profiles.ListProfiles(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list profiles for metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	nodeNames := make(map[string]string, len(nodes))
	nodesByID := make(map[string]*db.Node, len(nodes))
	for _, n := range nodes {
		nodeNames[n.ID] = n.Name
		nodesByID[n.ID] = n
	}
	nodeMetrics := make(map[string]*db.Metric, len(latestNode))
	for _, m := range latestNode {
		nodeMetrics[m.NodeID] = m
	}
	runningByNode := buildRunningByNode(instances, profiles)

	rows := make([]metricsGPURow, 0, len(latestGPU))
	for _, g := range latestGPU {
		row := metricsGPURow{
			NodeName:          nodeNames[g.NodeID],
			GPUIndex:          g.GPUIndex,
			GPUUtilizationPct: fmt.Sprintf("%.1f%%", g.UtilizationPct),
			GPUMemory:         formatMetricMB(g.MemoryUsedMB, g.MemoryTotalMB),
			RunningModel:      "-",
			Port:              "-",
			RecordedAt:        g.RecordedAt.Format("2006-01-02 15:04:05 MST"),
		}
		if nm, ok := nodeMetrics[g.NodeID]; ok {
			row.CPUUtilizationPct = fmt.Sprintf("%.1f%%", nm.CPUUtilizationPct)
			row.SystemMemory = formatMetricMB(nm.SystemMemoryUsedMB, nm.SystemMemoryTotalMB)
		}
		if ri, ok := runningByNode[g.NodeID]; ok {
			row.RunningModel = ri.model
			row.Port = ri.port
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].NodeName != rows[j].NodeName {
			return rows[i].NodeName < rows[j].NodeName
		}
		return rows[i].GPUIndex < rows[j].GPUIndex
	})

	chartData := buildMetricsChartData(recentNode, recentGPU, nodesByID)

	// json.Marshal HTML-escapes angle brackets and ampersands by default
	// (documented behavior, not opted into here) - that's what makes it
	// safe to embed this directly inside a <script> block via
	// template.JS below without a separate sanitization step. NodeName is
	// Admin-authored free text (SCHEMA.md Nodes.name), not
	// attacker-controlled in the untrusted sense, but this holds
	// regardless of who set it.
	encoded, err := json.Marshal(chartData)
	if err != nil {
		a.logger.Printf("httpapi: encode metrics chart data: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	a.render(w, r, "metrics", "Metrics", metricsPageData{Rows: rows, ChartDataJSON: template.JS(encoded)})
}

// handleMetricsChartData is the Metrics page's live-update fetch target -
// see web/static/js/metrics.js's sparkyMetricsLiveUpdate. A telemetry tick
// fetches this instead of triggering the full htmx page refetch every
// other SSE event still uses (web/static/js/sse.js), so the chart updates
// in place without visibly redrawing. Same Read-only/no-audit posture as
// /metrics itself - reads are never audited (ARCHITECTURE.md Audit Log).
func (a *API) handleMetricsChartData(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	recentNode, err := a.metrics.ListRecent(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list recent metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	recentGPU, err := a.metrics.ListRecentGPU(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list recent gpu metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nodes, err := a.nodes.ListNodes(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list nodes for metrics chart data: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	nodesByID := make(map[string]*db.Node, len(nodes))
	for _, n := range nodes {
		nodesByID[n.ID] = n
	}

	data := buildMetricsChartData(recentNode, recentGPU, nodesByID)

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(data); err != nil {
		a.logger.Printf("httpapi: encode metrics chart data response: %v", err)
	}
}
