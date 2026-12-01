//go:build realbrowser

// SPDX-License-Identifier: AGPL-3.0-or-later

// Package realbrowser is the committed, repeatable form of the manual
// real-browser verification passes recorded in PLANNING.md's 2026-12-01
// Decisions Log entries (the CSRF fix's PR #188 and the Metrics
// chart/SSE/instance_health pass's PR #189) - a disposable Postgres
// (scripts/bootstrap_dev_env.sh's own recipe), a real sparky-server built
// fresh, seeding through the real internal/db repository layer (never raw
// SQL), and a real headless Firefox driven over the W3C WebDriver protocol
// (browser.go). Opt-in via `go test -tags realbrowser ./tests/realbrowser/...`
// - see docs/DEVELOPMENT.md. Not CI-gated (this repo has no CI workflow);
// local and manual, like agent/runtime/containers/realdaemon_test.go's own
// `-tags realdaemon` suite.
package realbrowser

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/session"
)

const sessionSecret = "realbrowser-test-session-secret"

// repoRoot is computed once from this file's own path at compile time
// (not the test binary's working directory, which `go test` sets to this
// package's own directory) - the same two-levels-up relationship
// scripts/bootstrap_dev_env.sh establishes from its own location.
func repoRoot() string {
	_, thisFile, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(thisFile), "..", "..")
}

func requireTool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not found on PATH - skipping realbrowser test (see docs/DEVELOPMENT.md)", name)
	}
	return p
}

// Env is a running realbrowser test environment: a disposable Postgres, a
// real sparky-server built from the current source tree and running
// against it, and an admin session ready to use - either directly over
// HTTP (Request/Do below) or through a Browser (browser.go).
type Env struct {
	t                  *testing.T
	ServerURL          string
	AdminUserID        string
	SessionCookieValue string
	pool               *pgxpool.Pool
	containerName      string
}

func sanitizeContainerName(testName string) string {
	var b strings.Builder
	for _, r := range testName {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return "sparky-realbrowser-" + strings.ToLower(b.String())
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Start brings up a disposable Postgres (podman), applies every migration
// (the `migrate` CLI, docs/DEVELOPMENT.md's own recipe), builds and runs a
// real sparky-server against it, and seeds a local admin account with a
// ready-to-use signed session cookie - bypassing the interactive `setup`
// CLI's term.ReadPassword (which needs a real TTY) by setting the
// break-glass credential and creating the admin account directly through
// the repository layer, exactly as the manual passes this replaces did.
// Everything is torn down via t.Cleanup.
func Start(t *testing.T) *Env {
	t.Helper()
	requireTool(t, "podman")
	requireTool(t, "migrate")

	dbPort := freeTCPPort(t)
	containerName := sanitizeContainerName(t.Name())
	databaseURL := fmt.Sprintf("postgres://sparky:sparky@127.0.0.1:%d/sparky_dev?sslmode=disable", dbPort)

	runPodman(t, "run", "--rm", "-d",
		"--name", containerName,
		"-e", "POSTGRES_USER=sparky",
		"-e", "POSTGRES_PASSWORD=sparky",
		"-e", "POSTGRES_DB=sparky_dev",
		"-p", fmt.Sprintf("%d:5432", dbPort),
		"docker.io/library/postgres:16")
	t.Cleanup(func() { runPodmanBestEffort("stop", containerName) })
	waitForPostgresReady(t, containerName)

	runCommand(t, repoRoot(), "migrate", "-path", "migrations/", "-database", databaseURL, "up")

	serverBin := buildBinary(t, "github.com/1kaius1/Sparky/cmd/sparky-server", "sparky-server")
	serverPort := freeTCPPort(t)
	serverCmd := exec.Command(serverBin)
	serverCmd.Env = append(os.Environ(),
		"DATABASE_URL="+databaseURL,
		"SESSION_SECRET="+sessionSecret,
		"LISTEN_PORT="+strconv.Itoa(serverPort),
		"LOG_FORMAT=text",
	)
	startTrackedCommand(t, serverCmd, "sparky-server")

	serverURL := fmt.Sprintf("http://127.0.0.1:%d", serverPort)
	waitForHTTP(t, serverURL+"/login", 10*time.Second)

	ctx := context.Background()
	pool, err := db.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to realbrowser database: %v", err)
	}
	t.Cleanup(pool.Close)

	bgHash, err := auth.HashPassword("realbrowser-break-glass-password")
	if err != nil {
		t.Fatalf("hash break-glass password: %v", err)
	}
	if err := db.NewBreakGlassRepository(pool).Set(ctx, bgHash); err != nil {
		t.Fatalf("set break-glass password: %v", err)
	}

	adminHash, err := auth.HashPassword("realbrowser-admin-password")
	if err != nil {
		t.Fatalf("hash admin password: %v", err)
	}
	admin, err := db.NewUserRepository(pool).CreateLocal(ctx, "realbrowser-admin", adminHash, "Realbrowser Admin", db.TierAdmin)
	if err != nil {
		t.Fatalf("create local admin: %v", err)
	}

	sess := session.NewLocal(admin.ID, time.Hour)
	cookie, err := session.Sign(sessionSecret, sess)
	if err != nil {
		t.Fatalf("sign session: %v", err)
	}

	return &Env{
		t:                  t,
		ServerURL:          serverURL,
		AdminUserID:        admin.ID,
		SessionCookieValue: cookie,
		pool:               pool,
		containerName:      containerName,
	}
}
