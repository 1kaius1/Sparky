//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"bytes"
	"fmt"
	"net/http"
	"os/exec"
	"testing"
	"time"
)

func runPodman(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("podman", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("podman %v: %v\n%s", args, err, out)
	}
}

// runPodmanBestEffort is for teardown only - a cleanup that fails to stop
// an already-gone container is not itself a test failure.
func runPodmanBestEffort(args ...string) {
	exec.Command("podman", args...).Run()
}

// waitForPostgresReady waits for the official postgres image's log to
// show "ready to accept connections" twice - it restarts once during
// first-run initdb before the real instance starts, so checking once can
// observe that transient restart window as ready (the same fix
// scripts/bootstrap_dev_env.sh already applies).
func waitForPostgresReady(t *testing.T, containerName string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		out, _ := exec.Command("podman", "logs", containerName).CombinedOutput()
		if bytes.Count(out, []byte("ready to accept connections")) >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("postgres container %s never became ready:\n%s", containerName, out)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// runCommand runs name with args in dir, failing the test with the
// command's combined output on a non-zero exit.
func runCommand(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v (in %s): %v\n%s", name, args, dir, err, out)
	}
}

// buildBinary builds importPath with `go build`, from the repo root, into
// a fresh t.TempDir() - always built from the current source tree, never
// a stale binary left over from an earlier run.
func buildBinary(t *testing.T, importPath, outName string) string {
	t.Helper()
	outPath := fmt.Sprintf("%s/%s", t.TempDir(), outName)
	runCommand(t, repoRoot(), "go", "build", "-o", outPath, importPath)
	return outPath
}

// startTrackedCommand starts cmd with its combined output captured to an
// in-memory buffer (dumped via t.Logf if the test fails, for debugging a
// server/agent that never came up) and registers a t.Cleanup that kills
// it - every process this harness starts is gone by the time the test
// function returns, success or failure.
func startTrackedCommand(t *testing.T, cmd *exec.Cmd, label string) {
	t.Helper()
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", label, err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
		if t.Failed() {
			t.Logf("%s output:\n%s", label, buf.String())
		}
	})
}

// killProcessByCommandSubstring sends SIGKILL to every process whose
// command line contains substr (via pkill -f, Linux-only - matching this
// project's own Linux-only scope for both binaries, CLAUDE.md). Used to
// simulate a real engine crash: the fake engine is a genuine child
// process of the real sparky-agent, not something this test's own
// *exec.Cmd tracks, so it has to be found and killed by pattern, the same
// way an operator's `pkill`/a real OOM kill would end it.
func killProcessByCommandSubstring(substr string) error {
	cmd := exec.Command("pkill", "-9", "-f", substr)
	out, err := cmd.CombinedOutput()
	// pkill exits 1 when it matched nothing, which is a real failure here
	// (the process should exist); exit 0 is success.
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return fmt.Errorf("pkill -9 -f %q matched no process:\n%s", substr, out)
		}
		return fmt.Errorf("pkill -9 -f %q: %w\n%s", substr, err, out)
	}
	return nil
}

// waitForHTTP polls url until any response is received (connection
// success, regardless of status code - a 302 to /login is a perfectly
// healthy answer here) or timeout elapses.
func waitForHTTP(t *testing.T, url string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never answered within %s: %v", url, timeout, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
