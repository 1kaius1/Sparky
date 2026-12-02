// SPDX-License-Identifier: AGPL-3.0-or-later

package baremetal

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestEngineLog_WriteAndRead(t *testing.T) {
	dir := t.TempDir()
	l, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatalf("newEngineLog() error: %v", err)
	}
	if _, err := l.Write([]byte("hello ")); err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if _, err := l.Write([]byte("world\n")); err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	got, truncated, err := readEngineLog(dir, "i-1", 0)
	if err != nil {
		t.Fatalf("readEngineLog() error: %v", err)
	}
	if got != "hello world\n" || truncated {
		t.Errorf("readEngineLog() = (%q, %v), want (%q, false)", got, truncated, "hello world\n")
	}
}

func TestEngineLog_SurvivesReopening(t *testing.T) {
	dir := t.TempDir()
	l1, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatal(err)
	}
	l1.Write([]byte("first run\n"))
	l1.Close()

	// A later open (a new agent process over the same directory) must
	// append, not truncate - the whole point of a durable file.
	l2, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatal(err)
	}
	l2.Write([]byte("second run\n"))
	l2.Close()

	got, _, err := readEngineLog(dir, "i-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got != "first run\nsecond run\n" {
		t.Errorf("readEngineLog() = %q, want both runs' output concatenated", got)
	}
}

func TestEngineLog_RotatesAtTheConfiguredSizeAndKeepsOnePredecessor(t *testing.T) {
	old := engineLogRotateSize
	engineLogRotateSize = 10 // tiny, so a handful of short writes already rotate twice
	t.Cleanup(func() { engineLogRotateSize = old })

	dir := t.TempDir()
	l, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err := l.Write([]byte("0123456789\n")); err != nil {
			t.Fatalf("Write() error: %v", err)
		}
	}
	l.Close()

	got, truncated, err := readEngineLog(dir, "i-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Error("truncated = false after multiple rotations, want true")
	}
	if !strings.HasSuffix(got, "0123456789\n") {
		t.Errorf("readEngineLog() = %q, want it to end with the most recent write", got)
	}

	// Rotating a second (or third) time must not leave more than one
	// predecessor behind - that is the entire bound on disk use here.
	matches, err := filepath.Glob(filepath.Join(dir, "i-1.log*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) > 2 {
		t.Errorf("segment files = %v, want at most the current segment plus one predecessor", matches)
	}
}

func TestEngineLog_ConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	l, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				l.Write([]byte("x"))
			}
		}()
	}
	wg.Wait()
	// Only checking this doesn't race/panic (run under `go test -race`) -
	// the exact final content isn't deterministic across goroutines.
	if _, _, err := readEngineLog(dir, "i-1", 0); err != nil {
		t.Fatal(err)
	}
}

func TestEngineLogExists(t *testing.T) {
	dir := t.TempDir()
	if engineLogExists(dir, "i-1") {
		t.Error("engineLogExists() = true before anything was ever written")
	}
	l, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if !engineLogExists(dir, "i-1") {
		t.Error("engineLogExists() = false right after the file was created")
	}
}

func TestRemoveEngineLog(t *testing.T) {
	dir := t.TempDir()
	l, err := newEngineLog(dir, "i-1")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()

	removeEngineLog(dir, "i-1")
	if engineLogExists(dir, "i-1") {
		t.Error("engineLogExists() = true after removeEngineLog")
	}

	// Removing twice, or an instance that never had a log, must not panic
	// or error - "already gone" is not a failure, same as every other
	// Remove in this package.
	removeEngineLog(dir, "i-1")
	removeEngineLog(dir, "never-existed")
}
