//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// geckodriverPath locates a geckodriver binary - first the path this
// project's own manual real-browser passes installed it to
// (PLANNING.md's 2026-12-01 Decisions Log entries), then PATH. Returns ""
// if neither is found, so the caller can skip cleanly rather than fail.
func geckodriverPath() string {
	home, err := os.UserHomeDir()
	if err == nil {
		candidate := filepath.Join(home, ".local", "bin", "geckodriver")
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate
		}
	}
	if p, err := exec.LookPath("geckodriver"); err == nil {
		return p
	}
	return ""
}

// freePort asks the OS for an unused TCP port by briefly binding to :0 -
// the same trick httptest.NewServer uses internally, needed here because
// geckodriver itself (not an httptest.Server) is what binds this port.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Browser is a headless Firefox session driven directly over the W3C
// WebDriver REST protocol (stdlib net/http + encoding/json only - no new
// Go module dependency, matching this project's "own it, don't add a
// dependency you don't need" precedent already on record for chi,
// internal/session and the websocket library choice).
type Browser struct {
	t         *testing.T
	cmd       *exec.Cmd
	base      string
	sessionID string
}

// NewBrowser starts geckodriver and a headless Firefox session, skipping
// the test cleanly if geckodriver isn't installed - this suite is local
// and opt-in (no CI workflow exists in this repo), so a missing tool is a
// skip, not a failure, same as realdaemon_test.go's own philosophy.
func NewBrowser(t *testing.T) *Browser {
	t.Helper()
	bin := geckodriverPath()
	if bin == "" {
		t.Skip("geckodriver not found (checked ~/.local/bin/geckodriver and PATH) - skipping realbrowser test")
	}

	port := freePort(t)
	cmd := exec.Command(bin, "--port", fmt.Sprintf("%d", port))
	if err := cmd.Start(); err != nil {
		t.Fatalf("start geckodriver: %v", err)
	}

	b := &Browser{t: t, cmd: cmd, base: fmt.Sprintf("http://127.0.0.1:%d", port)}
	t.Cleanup(b.close)

	deadline := time.Now().Add(10 * time.Second)
	for {
		var out map[string]any
		err := b.call(http.MethodPost, "/session", map[string]any{
			"capabilities": map[string]any{
				"alwaysMatch": map[string]any{
					"moz:firefoxOptions": map[string]any{"args": []string{"-headless"}},
				},
			},
		}, &out)
		if err == nil {
			if v, ok := out["value"].(map[string]any); ok {
				if id, ok := v["sessionId"].(string); ok && id != "" {
					b.sessionID = id
					return b
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("geckodriver never became ready: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (b *Browser) close() {
	if b.sessionID != "" {
		b.call(http.MethodDelete, "/session/"+b.sessionID, nil, nil)
	}
	if b.cmd != nil && b.cmd.Process != nil {
		b.cmd.Process.Kill()
		b.cmd.Wait()
	}
}

func (b *Browser) call(method, path string, body any, out any) error {
	var reader *bytes.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		reader = bytes.NewReader(buf)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, b.base+path, reader)
	if err != nil {
		return fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("webdriver call %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode webdriver response for %s %s: %w", method, path, err)
	}
	return nil
}

// Navigate loads url in the browser.
func (b *Browser) Navigate(url string) {
	b.t.Helper()
	if err := b.call(http.MethodPost, "/session/"+b.sessionID+"/url", map[string]string{"url": url}, nil); err != nil {
		b.t.Fatalf("navigate to %s: %v", url, err)
	}
}

// SetCookie adds a cookie for the domain of the page currently loaded -
// the browser must already be on a page served by that domain (a bare
// navigate to any path on it is enough), matching the W3C WebDriver
// Add Cookie contract.
func (b *Browser) SetCookie(name, value string) {
	b.t.Helper()
	err := b.call(http.MethodPost, "/session/"+b.sessionID+"/cookie", map[string]any{
		"cookie": map[string]string{"name": name, "value": value, "path": "/"},
	}, nil)
	if err != nil {
		b.t.Fatalf("set cookie %s: %v", name, err)
	}
}

// Eval runs script in the page (via WebDriver's execute/sync endpoint,
// the standard "return <value>" synchronous script contract) and decodes
// its returned value into out.
func (b *Browser) Eval(script string, out any) {
	b.t.Helper()
	var resp map[string]any
	err := b.call(http.MethodPost, "/session/"+b.sessionID+"/execute/sync", map[string]any{
		"script": script,
		"args":   []any{},
	}, &resp)
	if err != nil {
		b.t.Fatalf("eval script: %v", err)
	}
	if out == nil {
		return
	}
	raw, err := json.Marshal(resp["value"])
	if err != nil {
		b.t.Fatalf("re-marshal eval result: %v", err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		b.t.Fatalf("decode eval result into %T: %v", out, err)
	}
}

// Screenshot returns the current page as PNG bytes.
func (b *Browser) Screenshot() []byte {
	b.t.Helper()
	var resp map[string]any
	if err := b.call(http.MethodGet, "/session/"+b.sessionID+"/screenshot", nil, &resp); err != nil {
		b.t.Fatalf("screenshot: %v", err)
	}
	s, _ := resp["value"].(string)
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		b.t.Fatalf("decode screenshot: %v", err)
	}
	return data
}
