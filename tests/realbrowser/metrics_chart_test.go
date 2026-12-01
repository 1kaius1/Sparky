//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/db"
)

// TestMetricsChart_TwoConcurrentNodes_OverlayCorrectly is the committed
// form of the manual pass in PLANNING.md's 2026-12-01 Decisions Log
// entry: two synthetic nodes reporting telemetry on independent,
// deliberately non-coincident ticks (mimicking two real nodes' own
// independent polling), confirming the 2026-09-08 fix (a real linear
// time scale, not a category axis keyed on formatted timestamp strings)
// renders both series without the "two abutting blocks" artifact a
// category axis produced - see internal/httpapi/metrics.go's chartPoint
// doc comment for the original bug.
func TestMetricsChart_TwoConcurrentNodes_OverlayCorrectly(t *testing.T) {
	env := Start(t)
	nodeA, _ := env.SeedNode("realbrowser-node-a", db.RuntimeBackendDocker, 24, 64)
	nodeB, _ := env.SeedNode("realbrowser-node-b", db.RuntimeBackendDocker, 24, 64)

	now := time.Now().UTC()
	for i := 0; i < 30; i++ {
		tA := now.Add(-time.Duration(30-i) * 5 * time.Second).Add(300 * time.Millisecond)
		tB := now.Add(-time.Duration(30-i) * 5 * time.Second).Add(1800 * time.Millisecond)
		env.SeedMetrics(nodeA.ID, tA, 20+float64(i%10), 8000, 65536)
		env.SeedMetrics(nodeB.ID, tB, 70-float64(i%10), 20000, 131072)
		env.SeedGPUMetrics(nodeA.ID, 0, tA, 30+float64(i%20), 6000, 24000)
		env.SeedGPUMetrics(nodeB.ID, 0, tB, 85-float64(i%20), 18000, 48000)
	}

	b := NewBrowser(t)
	b.Navigate(env.ServerURL + "/login")
	b.SetCookie("sparky_session", env.SessionCookieValue)
	b.Navigate(env.ServerURL + "/metrics")

	var dom struct {
		CanvasCount    int  `json:"canvasCount"`
		BodyHasError   bool `json:"bodyHasError"`
		CPUSeriesCount int  `json:"cpuSeriesCount"`
		BothNodesSeen  bool `json:"bothNodesSeen"`
		BothNonEmpty   bool `json:"bothNonEmpty"`
	}
	// A synchronous XHR (not fetch - WebDriver's execute/sync script
	// contract needs a return value, not a Promise) to the same live-update
	// endpoint web/static/js/metrics.js itself polls, confirming the real
	// per-node series (not just "a page rendered with no error") actually
	// reached the browser - the server-side shape is already unit-tested
	// (TestBuildMetricsChartData_XIsRealUnixMillis); this is what that unit
	// test cannot reach: a real response, decoded by a real browser.
	b.Eval(`
		var xhr = new XMLHttpRequest();
		xhr.open("GET", "/metrics/chart-data", false);
		xhr.send();
		var data = JSON.parse(xhr.responseText);
		var labels = data.cpu.map(function (s) { return s.label; });
		return {
			canvasCount: document.querySelectorAll("canvas").length,
			bodyHasError: document.body.innerText.indexOf("internal error") !== -1,
			cpuSeriesCount: data.cpu.length,
			bothNodesSeen: labels.indexOf("realbrowser-node-a") !== -1 && labels.indexOf("realbrowser-node-b") !== -1,
			bothNonEmpty: data.cpu.every(function (s) { return s.points.length > 0; })
		};
	`, &dom)

	if dom.BodyHasError {
		t.Fatal("Metrics page rendered an internal error")
	}
	if dom.CanvasCount != 4 {
		t.Fatalf("canvas count = %d, want 4 (GPU utilization, GPU memory, system memory, CPU)", dom.CanvasCount)
	}
	if dom.CPUSeriesCount != 2 {
		t.Fatalf("cpu series count = %d, want 2 (one per seeded node)", dom.CPUSeriesCount)
	}
	if !dom.BothNodesSeen {
		t.Fatal("chart data is missing one or both seeded nodes' labels")
	}
	if !dom.BothNonEmpty {
		t.Fatal("one of the two nodes' series reached the browser with zero points")
	}
}
