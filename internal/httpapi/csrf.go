// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
)

// csrfCookieName holds the double-submit CSRF token - see csrf.go's own
// package doc comment below for the overall design. csrfHeaderName is what
// htmx-driven requests (base.html's hx-headers) present it as;
// csrfFormFieldName is what a classic <form method="post"> presents it as.
const (
	csrfCookieName    = "sparky_csrf"
	csrfHeaderName    = "X-CSRF-Token"
	csrfFormFieldName = "csrf_token"
)

// csrfTokenByteLen is the random token's size before base64 encoding - same
// 256-bit strength as internal/auth.GenerateNodeToken.
const csrfTokenByteLen = 32

// generateCSRFToken returns a random, URL-safe token.
func generateCSRFToken() (string, error) {
	b := make([]byte, csrfTokenByteLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// setCSRFCookie mirrors setSessionCookie's attributes exactly (handlers.go)
// - HttpOnly is safe here specifically because the server itself (not
// client-side JS) is what echoes the token back into the page (a hidden
// form field or the hx-headers attribute, both rendered server-side from
// csrfTokenFromContext) - a forged cross-site request gets this cookie
// attached automatically but can never read the page to learn the token to
// include in its own forged submission.
func setCSRFCookie(w http.ResponseWriter, r *http.Request, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionDuration.Seconds()),
	})
}

const csrfTokenContextKey contextKey = "sparky_csrf_token"

// csrfTokenFromContext returns the token ensureCSRFToken stashed for this
// request, if any - used when rendering a page to embed the token a
// subsequent submission must echo back.
func csrfTokenFromContext(ctx context.Context) string {
	token, _ := ctx.Value(csrfTokenContextKey).(string)
	return token
}

// ensureCSRFToken is global middleware (see router.go's Router - registered
// right after setupGate, before any route) that guarantees every request,
// including a plain GET that will render a form, has a CSRF token available
// to embed in the page it's about to serve. A missing or malformed cookie
// gets a freshly generated one; either way the plaintext value is stashed
// into the request context for render()/the login and break-glass page
// handlers to read. This has to run globally, not just on write routes -
// unlike RequireCSRF (which only matters once a form is submitted), the
// token needs to already exist by the time the form is first rendered.
func (a *API) ensureCSRFToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if cookie, err := r.Cookie(csrfCookieName); err == nil && cookie.Value != "" {
			token = cookie.Value
		} else {
			generated, err := generateCSRFToken()
			if err != nil {
				a.logger.Printf("httpapi: generate csrf token: %v", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			token = generated
			setCSRFCookie(w, r, token)
		}

		ctx := context.WithValue(r.Context(), csrfTokenContextKey, token)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// isJSONRequest reports whether r's Content-Type is application/json - the
// one content type RequireCSRF below still exempts from the token check. A
// plain cross-site HTML form cannot produce this Content-Type without
// JavaScript, and a cross-origin fetch/XHR that does triggers a CORS
// preflight this server does not answer with the forging origin allowed -
// itself a standard CSRF mitigation. Every other Content-Type, including
// one this server has never seen before, must still present a matching
// token: see RequireCSRF's own doc comment for why that used to not be
// true.
func isJSONRequest(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
}

// RequireCSRF rejects a state-changing request whose submitted token
// doesn't match the sparky_csrf cookie ensureCSRFToken already guaranteed
// exists - the double-submit check itself. Applied explicitly per write
// route (router.go), matching how RequireSession and the break-glass IP
// whitelist are already wired, rather than as an implicit global.
//
// Skipped entirely for a JSON request (isJSONRequest above) - covers both
// /login and /login/break-glass's JSON API branch, which isn't triggerable
// by a naive cross-site HTML form in the first place, so there is nothing
// here for a stolen/forged form submission to exploit.
//
// Every other request, including one with no Content-Type at all, now goes
// through the full check below. This used to instead skip anything that
// was not a recognized form (isFormRequest, login_page.go) - a real gap
// (PLANNING.md Known Issues, closed by this change): a cross-site HTML form
// using enctype="text/plain", or simply omitting the enctype/method
// attributes a browser defaults for, produces a Content-Type this server
// cannot parse as a form, which used to skip the check entirely rather
// than fail it. Every write route is addressed by its URL path alone
// (Load, Unload, alert read/dismiss, ...), so a bare form with no fields
// was a complete forged request. SameSite=Lax on the session cookie still
// stops this in a current browser (the forged request's cookie never
// arrives), but that was the only thing stopping it. Nothing here changes
// for a real caller: htmx sends the X-CSRF-Token header unconditionally
// and defaults to a recognized form Content-Type, and a classic
// <form method="post"> is always urlencoded or multipart.
//
// The submitted token is read from the X-CSRF-Token header first (what
// base.html's hx-headers attribute sends for every htmx-driven write -
// logout, tier-change, load, unload), falling back to the csrf_token form
// field (what the classic <form method="post"> writes send - login,
// break-glass login, node registration, profile create/edit, the
// Settings page's theme-file upload). r.ParseForm()/r.ParseMultipartForm()
// are safe to call even if a handler downstream also calls them - Go's
// net/http caches the parsed form after the first call. Multipart bodies
// need ParseMultipartForm specifically, not ParseForm - the latter never
// reads a non-urlencoded body at all, so calling only it here would leave
// r.PostForm populated from the URL query alone and the real csrf_token
// field (inside the multipart body) permanently unreachable via
// PostFormValue, which only auto-parses multipart itself when r.PostForm
// is still nil - already false by the time ParseForm has run once.
func (a *API) RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isJSONRequest(r) {
			next.ServeHTTP(w, r)
			return
		}

		cookie, err := r.Cookie(csrfCookieName)
		if err != nil || cookie.Value == "" {
			writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "missing or invalid CSRF token")
			return
		}

		submitted := r.Header.Get(csrfHeaderName)
		if submitted == "" && isFormRequest(r) {
			var parseErr error
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				// multipartInMemoryLimit only bounds how much of the body
				// this parse buffers in memory (vs. spilling to a temp
				// file) - Go's own net/http.defaultMaxMemory default,
				// inlined since that constant is unexported. It is not a
				// request-size cap: the real hard limit on a multipart
				// upload route comes from wrapping r.Body in
				// http.MaxBytesReader ahead of this middleware (see
				// router.go's limitBody, applied to
				// POST /settings/theme/upload) - deliberately kept out of
				// this generic, route-agnostic middleware.
				const multipartInMemoryLimit = 32 << 20
				parseErr = r.ParseMultipartForm(multipartInMemoryLimit)
			} else {
				parseErr = r.ParseForm()
			}
			if parseErr != nil {
				writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "missing or invalid CSRF token")
				return
			}
			submitted = r.PostFormValue(csrfFormFieldName)
		}

		if submitted == "" || subtle.ConstantTimeCompare([]byte(submitted), []byte(cookie.Value)) != 1 {
			writeError(w, r, http.StatusForbidden, "CSRF_INVALID", "missing or invalid CSRF token")
			return
		}

		next.ServeHTTP(w, r)
	})
}
