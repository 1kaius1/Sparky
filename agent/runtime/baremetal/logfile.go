// SPDX-License-Identifier: AGPL-3.0-or-later

package baremetal

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// engineLogRotateSize is the size a live log segment is allowed to reach
// before it is rotated - 64 MiB, matching SCHEMA.md's own cap on an
// archived container log's expanded size (Container log archives'
// `log_gz` column: "Capped at 16 MiB compressed and 64 MiB expanded"), so
// a single segment is never larger than what the central app would ever
// accept anyway. A var, not a const, so tests can shrink it rather than
// write 64 MiB of real output - same precedent as this package's own
// stopGracePeriod.
var engineLogRotateSize int64 = 64 << 20

// engineLog is a durable, rotating, line-aware log for one instance's
// combined stdout/stderr - written to a real file under the agent's own
// storage so Capture/Logs can return genuinely complete output (not a
// 16 KiB in-memory tail) and the content survives an agent restart, not
// just the process's own lifetime. Exactly one rotated predecessor is
// kept (<id>.log.1): bounded disk use per instance without the
// complexity of a multi-generation rotation scheme, since container logs
// (the thing this is meant to match) are bounded by the daemon's own log
// driver, not by Sparky at all.
type engineLog struct {
	mu   sync.Mutex
	dir  string
	id   string
	file *os.File
	size int64
}

// newEngineLog opens (creating if needed) the current segment for
// instanceID under dir, appending to whatever a previous agent run left
// behind - the whole point of this type over the old in-memory ring.
func newEngineLog(dir, instanceID string) (*engineLog, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create engine log directory %s: %w", dir, err)
	}
	path := enginelogPath(dir, instanceID)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return nil, fmt.Errorf("open engine log %s: %w", path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("stat engine log %s: %w", path, err)
	}
	return &engineLog{dir: dir, id: instanceID, file: f, size: fi.Size()}, nil
}

// Write implements io.Writer, appending to the current segment and
// rotating once it reaches engineLogRotateSize. Always returns len(p) on
// a successful underlying write - a logging path must never be why a
// managed process's own output copy fails, same principle the old
// logBuffer's Write already established.
func (l *engineLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	n, err := l.file.Write(p)
	l.size += int64(n)
	if err != nil {
		return n, err
	}
	if l.size >= engineLogRotateSize {
		if rotErr := l.rotateLocked(); rotErr != nil {
			// The segment itself is intact - a failed rotation just means
			// the next write grows an oversized current segment instead of
			// starting a fresh one. Not worth failing the engine's own
			// output copy over.
			return n, nil
		}
	}
	return n, nil
}

// rotateLocked replaces the current segment with a fresh, empty one,
// moving what was there to the single retained predecessor slot - any
// older predecessor is dropped, which is what makes "exactly one
// predecessor" a real bound rather than unbounded growth.
func (l *engineLog) rotateLocked() error {
	if err := l.file.Close(); err != nil {
		return err
	}
	current := enginelogPath(l.dir, l.id)
	predecessor := current + ".1"
	os.Remove(predecessor) // best-effort - a missing predecessor is fine
	if err := os.Rename(current, predecessor); err != nil {
		return err
	}
	f, err := os.OpenFile(current, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	l.file = f
	l.size = 0
	return nil
}

// Close closes the open segment - the process has exited or been halted,
// so nothing more will be written until (if ever) this instance is
// launched again under a new instance ID.
func (l *engineLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}

func enginelogPath(dir, instanceID string) string {
	return filepath.Join(dir, instanceID+".log")
}

// readEngineLog returns up to n trailing lines (n <= 0 means all that is
// still held) of instanceID's log under dir, and whether older output was
// discarded by rotation. Reading the whole of both segments into memory
// rather than seeking is deliberate: engineLogRotateSize already bounds a
// segment to 64 MiB, the same size the central app accepts for an
// archived log's expanded content, so this is never a larger read than
// the system already does elsewhere for the same data.
func readEngineLog(dir, instanceID string, n int) (text string, truncated bool, err error) {
	current := enginelogPath(dir, instanceID)
	predecessor := current + ".1"

	predContent, predErr := os.ReadFile(predecessor)
	switch {
	case predErr == nil:
		truncated = true
	case os.IsNotExist(predErr):
		// No predecessor - nothing has rotated away yet.
	default:
		return "", false, fmt.Errorf("read %s: %w", predecessor, predErr)
	}

	curContent, curErr := os.ReadFile(current)
	switch {
	case curErr == nil:
	case os.IsNotExist(curErr):
		// No current segment either - only possible if neither file exists
		// at all, handled by the caller via engineLogExists before calling
		// this, or genuinely nothing was ever written.
	default:
		return "", truncated, fmt.Errorf("read %s: %w", current, curErr)
	}
	cur := string(curContent)

	if n <= 0 {
		return string(predContent) + cur, truncated, nil
	}

	curLines := countLines(cur)
	if curLines >= n {
		return lastLines(cur, n), truncated, nil
	}
	return lastLines(string(predContent), n-curLines) + cur, truncated, nil
}

// engineLogExists reports whether instanceID has a log on disk under dir
// at all (current segment, predecessor, or both) - what lets Capture
// answer for an instance this agent process no longer has in memory (a
// restart lost the map, but the file the previous run wrote is still
// there), the bare-metal equivalent of the containers backend asking the
// daemon rather than its own memory.
func engineLogExists(dir, instanceID string) bool {
	if _, err := os.Stat(enginelogPath(dir, instanceID)); err == nil {
		return true
	}
	if _, err := os.Stat(enginelogPath(dir, instanceID) + ".1"); err == nil {
		return true
	}
	return false
}

// removeEngineLog deletes both of instanceID's possible segments under
// dir - called once the central app has confirmed storing the archived
// copy (agent/connection's archive-then-remove rule), since keeping a
// second durable copy on the node forever afterward is a pure disk leak.
// Best-effort: a file that is already gone is not an error, matching
// every other Remove semantics in this package.
func removeEngineLog(dir, instanceID string) {
	os.Remove(enginelogPath(dir, instanceID))
	os.Remove(enginelogPath(dir, instanceID) + ".1")
}
