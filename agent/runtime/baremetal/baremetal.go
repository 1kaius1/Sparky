// SPDX-License-Identifier: AGPL-3.0-or-later

// Package baremetal is the bare-metal runtime backend - direct process
// exec, running under whatever account owns the agent process (serviceloop
// on a packaged install - see docs/AGENT.md Install (bare metal)). Used
// when GPU passthrough isn't viable for a node - see ARCHITECTURE.md
// Runtime Backends and SCHEMA.md Nodes' runtime_backend.
//
// Unlike agent/runtime/containers, an exec'd engine process is a real
// child of the agent process - docs/AGENT.md Signal Handling calls this
// out explicitly: "an unclean agent exit risks orphaning or corrupting
// it." Shutdown is what makes a clean agent exit not do that.
package baremetal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/1kaius1/Sparky/agent/runtime"
)

// stopGracePeriod is how long Stop/Shutdown wait after SIGTERM before
// escalating to SIGKILL. Generous headroom under the systemd unit's default
// TimeoutStopSec (90s) - not operator-configurable, same reasoning as
// agent/connection's heartbeatInterval: no case yet for making it tunable.
// A var, not a const, solely so tests can shrink it rather than block for
// the real duration.
var stopGracePeriod = 15 * time.Second

// trackedProcess is one exec'd engine instance this Backend owns.
type trackedProcess struct {
	cmd *exec.Cmd

	// done is closed by the reaper goroutine once cmd.Wait() returns,
	// whether the process exited on its own or was signaled.
	done chan struct{}

	// waitErr is cmd.Wait()'s return value, set before done is closed (so
	// reading it after <-done is race-free).
	waitErr error

	// logs captures this process's combined stdout/stderr to a durable,
	// rotating file - see logfile.go and Logs below.
	logs *engineLog
}

// Backend execs engine processes directly and tracks them by instance ID,
// since - unlike a container - there is no daemon to re-query for a live
// process's identity later; this package is the only record of it.
type Backend struct {
	mu        sync.Mutex
	processes map[string]*trackedProcess

	// logDir is where engine output is written (logfile.go) -
	// SPARKY_ENGINE_LOG_PATH, see docs/AGENT.md Configuration.
	logDir string
}

// New constructs a Backend with no tracked processes, writing engine
// output under logDir (created if it does not already exist).
func New(logDir string) *Backend {
	return &Backend{processes: make(map[string]*trackedProcess), logDir: logDir}
}

// Start execs spec.BinaryPath with spec.Args and tracks the resulting
// process under spec.InstanceID, returning its PID (informational only -
// see runtime.Backend's doc comment). spec.Image, spec.Mounts, and
// spec.CDIDevices are containers-backend concepts and are ignored here: a
// bare-metal process already has direct filesystem and GPU access, with no
// passthrough boundary to cross.
func (b *Backend) Start(ctx context.Context, spec runtime.Spec) (string, error) {
	if spec.BinaryPath == "" {
		return "", fmt.Errorf("no local binary configured for engine type %q - set the matching SPARKY_<ENGINE>_BINARY_PATH on this node (docs/AGENT.md Configuration)", spec.EngineType)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.processes[spec.InstanceID]; exists {
		return "", fmt.Errorf("instance %s already has a tracked process running", spec.InstanceID)
	}

	logs, err := newEngineLog(b.logDir, spec.InstanceID)
	if err != nil {
		return "", fmt.Errorf("open engine log for instance %s: %w", spec.InstanceID, err)
	}

	cmd := exec.Command(spec.BinaryPath, spec.Args...)
	cmd.Env = append(os.Environ(), spec.Env...)
	// Engine server output still reaches journald exactly as before
	// (alongside the agent's own output) via os.Stdout/os.Stderr - logs
	// additionally captures the same bytes to a durable, rotating file
	// (logfile.go) so Capture/Logs can return real diagnostic evidence for
	// a launch-readiness failure, or a later archive, without needing a
	// separate log shipper or journalctl access from this process.
	cmd.Stdout = io.MultiWriter(os.Stdout, logs)
	cmd.Stderr = io.MultiWriter(os.Stderr, logs)

	if err := cmd.Start(); err != nil {
		logs.Close()
		return "", fmt.Errorf("start %s: %w", spec.BinaryPath, err)
	}

	tp := &trackedProcess{cmd: cmd, done: make(chan struct{}), logs: logs}
	b.processes[spec.InstanceID] = tp
	go func() {
		// cmd.Wait() also waits for the internal goroutines copying from
		// the process's stdout/stderr pipes into cmd.Stdout/cmd.Stderr
		// (our io.MultiWriter above) to finish, so every byte this
		// process will ever produce has already reached logs by the time
		// it returns - closing the file here can never race a late write.
		tp.waitErr = cmd.Wait()
		tp.logs.Close()
		close(tp.done)
	}()

	return fmt.Sprintf("%d", cmd.Process.Pid), nil
}

// Stop stops the tracked process for instanceID, removing it from
// tracking regardless of whether the stop itself succeeds - a process
// Stop failed to cleanly signal is not retried later, consistent with
// every other real launch/stop failure in this system being reported once
// via InstanceResult and left for an operator to notice, not silently
// retried.
func (b *Backend) Stop(ctx context.Context, instanceID string) error {
	b.mu.Lock()
	tp, exists := b.processes[instanceID]
	if exists {
		delete(b.processes, instanceID)
	}
	b.mu.Unlock()

	// Untracked means there is nothing to stop - the agent restarted since
	// the engine was started, or it was already stopped. That is not a
	// failure: an operator unloading an instance reported dead has to be able
	// to clear it. See runtime.Backend.Stop.
	if !exists {
		return nil
	}
	return stopProcess(tp, stopGracePeriod)
}

// Halt stops the tracked process for instanceID but keeps its record and its
// captured output, so Capture can still read them - see
// runtime.Backend.Halt. Remove drops the record. An untracked instance is
// not an error, as for Stop.
func (b *Backend) Halt(ctx context.Context, instanceID string) error {
	b.mu.Lock()
	tp, exists := b.processes[instanceID]
	b.mu.Unlock()
	if !exists {
		return nil
	}
	return stopProcess(tp, stopGracePeriod)
}

// InstancesForProfile returns nothing: a bare-metal process is tracked in
// this agent's own memory and cleared by Remove, so there is no leftover
// from an earlier launch of a profile to go looking for.
func (b *Backend) InstancesForProfile(ctx context.Context, profileID string) ([]string, error) {
	return nil, nil
}

// ListManaged returns nothing: a bare-metal engine is a child process, not a
// container, and a stopped one is cleared by Remove as soon as its log is
// archived, so there is no pile of leftovers for stale container monitoring to
// find.
func (b *Backend) ListManaged(ctx context.Context) ([]runtime.ManagedContainer, bool, error) {
	return nil, false, nil
}

// Remove drops the tracking record Halt left and deletes instanceID's log
// file(s) from disk - called only once the central app has confirmed
// storing the archived copy (agent/connection's archive-then-remove
// rule), so the durable copy already lives in Postgres before the node's
// own copy is deleted. Untracked is not an error, and neither is having
// no log file to delete.
func (b *Backend) Remove(ctx context.Context, instanceID string) error {
	b.mu.Lock()
	delete(b.processes, instanceID)
	b.mu.Unlock()
	removeEngineLog(b.logDir, instanceID)
	return nil
}

// Capture returns what instanceID's process has written, and how it
// ended - see runtime.Backend.Capture. The log itself is read from disk
// (logfile.go), so this answers for an instance this agent process still
// has tracked (full detail: PID, running/exited, exit code) and, same as
// the containers backend asking its daemon rather than its own memory,
// for one it does not - a previous agent run's file is still there even
// after a restart lost the map entry, just with no process state to
// report (State "unknown", no PID, no exit code). Only when neither the
// map nor a log file on disk has anything for instanceID is there truly
// nothing to capture.
func (b *Backend) Capture(ctx context.Context, instanceID string, lines int) (runtime.Capture, error) {
	b.mu.Lock()
	tp, exists := b.processes[instanceID]
	b.mu.Unlock()

	if !exists && !engineLogExists(b.logDir, instanceID) {
		return runtime.Capture{}, runtime.ErrNothingToCapture
	}

	log, truncated, err := readEngineLog(b.logDir, instanceID, lines)
	if err != nil {
		return runtime.Capture{}, fmt.Errorf("read log for instance %s: %w", instanceID, err)
	}

	c := runtime.Capture{
		State:     "unknown",
		Log:       log,
		LinesKept: countLines(log),
		Truncated: truncated,
	}
	if !exists {
		return c, nil
	}

	c.ContainerID = fmt.Sprintf("%d", tp.cmd.Process.Pid)
	c.State = "running"
	select {
	case <-tp.done:
		c.State = "exited"
		code := tp.cmd.ProcessState.ExitCode() // -1 when killed by a signal
		c.ExitCode = &code
	default:
	}
	return c, nil
}

// lastLines returns the last n lines of s (all of s when n <= 0).
func lastLines(s string, n int) string {
	if n <= 0 || s == "" {
		return s
	}
	trimmed := strings.TrimSuffix(s, "\n")
	idx := len(trimmed)
	for i := 0; i < n; i++ {
		j := strings.LastIndexByte(trimmed[:idx], '\n')
		if j < 0 {
			return s
		}
		idx = j
	}
	return s[idx+1:]
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// Shutdown stops every process this Backend is still tracking, concurrently,
// and waits for all of them - called once as the agent process exits (see
// agent/connection.Conn.Run). Errors from individual stops are joined
// rather than dropped, so the caller can log the full picture.
func (b *Backend) Shutdown(ctx context.Context) error {
	b.mu.Lock()
	processes := b.processes
	b.processes = make(map[string]*trackedProcess)
	b.mu.Unlock()

	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	for instanceID, tp := range processes {
		wg.Add(1)
		go func(instanceID string, tp *trackedProcess) {
			defer wg.Done()
			if err := stopProcess(tp, stopGracePeriod); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("instance %s: %w", instanceID, err))
				mu.Unlock()
			}
		}(instanceID, tp)
	}
	wg.Wait()

	return errors.Join(errs...)
}

// IsRunning reports whether instanceID's process is still alive - see
// runtime.Backend's doc comment. A closed tp.done means the reaper
// goroutine already observed cmd.Wait() return (the process exited on its
// own, outside of Stop/Shutdown, e.g. a crash) - the map entry itself
// isn't proof of liveness, only Start/Stop/Shutdown ever remove it, so a
// non-blocking check of done is what actually answers the question.
//
// Deliberately does not remove an already-exited entry on observation
// (an earlier version of this method did) - agent/connection's
// load-readiness check calls IsRunning and, on a false result, immediately
// calls Logs for the same instanceID to build a real diagnostic failure
// message; deleting the entry here would make that Logs call always find
// nothing. The trade-off: a crashed instance nobody ever unloads keeps its
// entry (and up to logBufferCapacity bytes of captured output) in memory
// indefinitely - accepted, since a real crash still surfaces as a
// running_instances row an operator sees and eventually unloads, which
// reaches Stop and removes it same as any other instance.
func (b *Backend) IsRunning(ctx context.Context, instanceID string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	tp, exists := b.processes[instanceID]
	if !exists {
		return false, nil
	}

	select {
	case <-tp.done:
		return false, nil
	default:
		return true, nil
	}
}

// Logs returns instanceID's most recently captured combined stdout/stderr,
// up to tailLines lines (0 or negative means all that is still held) -
// see runtime.Backend's own doc comment. Only called for an instance this
// same load_instance call just started (agent/connection's load-readiness
// diagnostic path), so - unlike Capture - this deliberately still
// requires a tracked process rather than also answering from a
// previous run's file on disk; that case never arises here.
func (b *Backend) Logs(ctx context.Context, instanceID string, tailLines int) (string, error) {
	b.mu.Lock()
	_, exists := b.processes[instanceID]
	b.mu.Unlock()

	if !exists {
		return "", fmt.Errorf("instance %s has no tracked process", instanceID)
	}
	log, _, err := readEngineLog(b.logDir, instanceID, tailLines)
	if err != nil {
		return "", fmt.Errorf("read log for instance %s: %w", instanceID, err)
	}
	return log, nil
}

// stopProcess sends SIGTERM and waits up to grace for the process to exit
// on its own before escalating to SIGKILL.
func stopProcess(tp *trackedProcess, grace time.Duration) error {
	if err := tp.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("signal SIGTERM: %w", err)
	}

	select {
	case <-tp.done:
		return nil
	case <-time.After(grace):
	}

	if err := tp.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("signal SIGKILL after %s grace period: %w", grace, err)
	}
	<-tp.done
	return nil
}
