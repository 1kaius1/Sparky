//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

package realbrowser

import (
	"net/url"
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/db"
)

// TestSSERefresh_FocusGuardDropsThenMorphUpdates is the committed form of
// the manual pass in PLANNING.md's 2026-12-01 Decisions Log: "Level A +
// Tier 0" of the live-page data-refresh fix (web/static/js/sse.js) is
// supposed to (a) drop an SSE-triggered refetch entirely while the viewer
// has focus in a form control inside #main-content, and (b) morph-update
// the page in place, with no full reload, once that focus moves away.
// Both are exercised here with a real alerts_changed event fired by a
// real POST against the running server - not a bypassed/simulated
// publish - while a real headless Firefox watches.
func TestSSERefresh_FocusGuardDropsThenMorphUpdates(t *testing.T) {
	env := Start(t)
	alert := env.SeedAlert("realbrowser SSE focus-guard test alert", "seeded for tests/realbrowser", db.AlertSeverityWarning, db.TierAdmin)

	b := NewBrowser(t)
	b.Navigate(env.ServerURL + "/login")
	b.SetCookie("sparky_session", env.SessionCookieValue)
	b.Navigate(env.ServerURL + "/alerts")

	var focusState struct {
		Marker           string `json:"marker"`
		ActiveIsCheckbox bool   `json:"activeIsCheckbox"`
	}
	b.Eval(`
		window.__realbrowserMarker = "unchanged-" + Math.random();
		var cb = document.querySelector("input[type=checkbox][name=ids]");
		if (cb) { cb.focus(); }
		return {marker: window.__realbrowserMarker, activeIsCheckbox: document.activeElement === cb};
	`, &focusState)
	if !focusState.ActiveIsCheckbox {
		t.Fatal("could not focus the alert row's checkbox - page shape may have changed")
	}

	// A real alerts_changed publish from a real route (internal/alerts.Service.MarkRead's
	// userStateChange calls changed()) while the checkbox has focus - the
	// focus guard must drop this refetch entirely, not merely preserve
	// focus across a morph.
	resp := env.PostForm("/alerts/"+alert.ID+"/read", url.Values{})
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("POST /alerts/%s/read status = %d, want 204", alert.ID, resp.StatusCode)
	}

	time.Sleep(1500 * time.Millisecond) // past sse.js's 500ms debounce

	var afterFocused struct {
		Marker                string `json:"marker"`
		ActiveIsStillCheckbox bool   `json:"activeIsStillCheckbox"`
		CheckboxStillPresent  bool   `json:"checkboxStillPresent"`
	}
	b.Eval(`
		var cb = document.querySelector("input[type=checkbox][name=ids]");
		return {marker: window.__realbrowserMarker, activeIsStillCheckbox: document.activeElement === cb, checkboxStillPresent: !!cb};
	`, &afterFocused)

	if afterFocused.Marker != focusState.Marker {
		t.Fatal("window marker changed while focused - a full page reload happened when the refetch should have been dropped entirely")
	}
	if !afterFocused.ActiveIsStillCheckbox {
		t.Fatal("focus was lost while the checkbox should have kept it (refetch should have been dropped, not merely focus-preserved)")
	}
	if !afterFocused.CheckboxStillPresent {
		t.Fatal("the checkbox's row disappeared while focused - the refetch was not dropped")
	}

	// Move focus away, then cause a second real alerts_changed event
	// (dismissing the same alert) - this time the refetch must morph the
	// page in place: the dismissed row disappears, but the window marker
	// must stay unchanged (no full reload).
	b.Eval(`document.activeElement.blur(); document.body.focus();`, nil)

	resp2 := env.PostForm("/alerts/"+alert.ID+"/dismiss", url.Values{})
	resp2.Body.Close()
	if resp2.StatusCode != 204 {
		t.Fatalf("POST /alerts/%s/dismiss status = %d, want 204", alert.ID, resp2.StatusCode)
	}

	time.Sleep(1500 * time.Millisecond)

	var afterDismiss struct {
		Marker               string `json:"marker"`
		CheckboxStillPresent bool   `json:"checkboxStillPresent"`
		BodyHasTitle         bool   `json:"bodyHasTitle"`
	}
	b.Eval(`
		return {
			marker: window.__realbrowserMarker,
			checkboxStillPresent: !!document.querySelector("input[type=checkbox][name=ids]"),
			bodyHasTitle: document.body.innerText.indexOf("realbrowser SSE focus-guard test alert") !== -1
		};
	`, &afterDismiss)

	if afterDismiss.Marker != focusState.Marker {
		t.Fatal("window marker changed after the morph update - a full page reload happened instead of an in-place morph")
	}
	if afterDismiss.CheckboxStillPresent || afterDismiss.BodyHasTitle {
		t.Fatal("the dismissed alert's row is still on the page - the morph-triggered refetch did not happen once focus moved away")
	}
}
