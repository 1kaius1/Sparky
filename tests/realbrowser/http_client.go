//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

// client lazily builds a cookiejar-backed *http.Client with the admin
// session cookie already seeded for ServerURL - letting Env drive the
// real server directly over HTTP (not through the browser), the same way
// this harness's manual predecessor used curl with -b/-c alongside the
// browser for actions like "mark this alert read from outside the page".
func (e *Env) client() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatalf("create cookie jar: %v", err)
	}
	u, err := url.Parse(e.ServerURL)
	if err != nil {
		e.t.Fatalf("parse server URL: %v", err)
	}
	jar.SetCookies(u, []*http.Cookie{{Name: "sparky_session", Value: e.SessionCookieValue, Path: "/"}})
	return &http.Client{Jar: jar}
}

// csrfToken performs one GET to prime the jar with a sparky_csrf cookie
// (set by the server's ensureCSRFToken middleware on every request) and
// returns its value.
func csrfToken(c *http.Client, serverURL string) (string, error) {
	resp, err := c.Get(serverURL + "/login")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == "sparky_csrf" {
			return ck.Value, nil
		}
	}
	return "", nil
}

// PostForm performs an authenticated, CSRF-valid POST against path (a
// server-relative path such as "/alerts/<id>/read") with the given
// form values - the real route, real RequireSession, real RequireCSRF,
// exactly as a browser's own form submission would, just driven directly
// instead of through the Browser.
func (e *Env) PostForm(path string, form url.Values) *http.Response {
	e.t.Helper()
	c := e.client()
	token, err := csrfToken(c, e.ServerURL)
	if err != nil {
		e.t.Fatalf("prime csrf token: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, e.ServerURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		e.t.Fatalf("new POST request for %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", token)
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// WaitForPageText polls path (an authenticated GET, as the seeded admin)
// until its body contains substr or timeout elapses - used to wait for a
// server-observed state change (an agent connecting, a node coming
// online) without a fixed sleep.
func (e *Env) WaitForPageText(path, substr string, timeout time.Duration) {
	e.t.Helper()
	c := e.client()
	deadline := time.Now().Add(timeout)
	var lastBody string
	for {
		resp, err := c.Get(e.ServerURL + path)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastBody = string(body)
			if strings.Contains(lastBody, substr) {
				return
			}
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("%s never contained %q within %s - last body:\n%s", path, substr, timeout, lastBody)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
