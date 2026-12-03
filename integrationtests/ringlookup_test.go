package integrationtests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A JVM's ring outside the session's spool (decision #58, task rq4). The
// agent keeps the spool of its first load: here the JVM starts with
// -javaagent writing into spool A, as an agent loaded by another
// project's session would. A session of another project, with spool B,
// finds the ring among the JVM's own mappings and reads it, once nobody
// else does: after the first session ended, after it was killed, and, while
// it still reads, only after it let go (one reader per ring). Every JVM is
// the test's own http-plain server; nothing else is traced.

// busyRing is the join's line for a ring another session reads.
const busyRing = "another session reads the ring"

// lookupRun is one judged run: the second session's, and the first's
// unless it was killed.
type lookupRun struct {
	twoSessionRun
	// joinWait is how long the second session took, from its ready file,
	// to read the ring.
	joinWait time.Duration
}

// lookupHarness is a harness whose JVMs write their ring into spool A.
func lookupHarness(t *testing.T) *Harness {
	h := newHarness(t)
	h.JavaAgent = absPath(t, agentJarDefault)
	h.Spool = filepath.Join(h.Dir, "spool-a")
	return h
}

// otherSpool points the harness's next session at spool B, another
// project's, which the JVM's agent never wrote to.
func otherSpool(h *Harness) {
	h.Spool = filepath.Join(h.Dir, "spool-b")
}

// TestJavaRingOfEndedSession: the session that read the ring ends; a
// session with another spool reads it from there on, its requests
// attributed to Java.
func TestJavaRingOfEndedSession(t *testing.T) {
	enableParallelIfRequested(t)
	h := lookupHarness(t)
	run := judge(t, func() (lookupRun, error) { return traceAfterFirst(t, h, false) })
	assertPaths(t, "first session", run.first, helloPath)
	assertPaths(t, "second session", run.Run, echoPath, missingPath)
	assertNoRingIn(t, run.Run, h.Spool)
	t.Logf("the second session read the ring %v after it was ready", run.joinWait)
}

// TestJavaRingOfKilledSession: the session that read the ring is killed
// (SIGKILL: its lock goes with its descriptors); a session with another
// spool reads the ring.
func TestJavaRingOfKilledSession(t *testing.T) {
	enableParallelIfRequested(t)
	h := lookupHarness(t)
	run := judge(t, func() (lookupRun, error) { return traceAfterFirst(t, h, true) })
	assertPaths(t, "second session", run.Run, echoPath, missingPath)
	t.Logf("the second session read the ring %v after it was ready", run.joinWait)
}

// traceAfterFirst is one attempt: the first session reads the ring and
// sees hello; it ends (or is killed, kill); the second, with spool B,
// sees echo and missing, after which the server exits and the session
// ends with it.
func traceAfterFirst(t *testing.T, h *Harness, kill bool) (lookupRun, error) {
	var r lookupRun
	h.Spool = filepath.Join(h.Dir, "spool-a")
	server, client, err := startPlainServer(h, freePort(t))
	if err != nil {
		return r, err
	}
	r.pids = []int{server.PID}
	first, _, err := h.startSession(server, &r.first)
	if err != nil {
		return r, fmt.Errorf("first session: %w", err)
	}
	if err := client.request(helloPath); err != nil {
		return r, err
	}
	if kill {
		first.kill()
		_ = first.wait(runTimeout)
		r.first = Run{}
	} else if err := endSession(h, first, server, &r.first, true); err != nil {
		return r, fmt.Errorf("first session: %w", err)
	}
	otherSpool(h)
	second, err := h.startLookupSession(server, &r.Run)
	if err != nil {
		return r, err
	}
	if r.joinWait, err = waitJoined(second, server); err != nil {
		return r, fmt.Errorf("second session: %w", err)
	}
	for _, p := range []string{echoPath, missingPath} {
		if err := client.request(p); err != nil {
			return r, err
		}
	}
	return r, endSession(h, second, server, &r.Run, false)
}

// TestJavaRingOneReaderTwoPaths: while the first session (spool A) reads
// the ring, a second one (spool B) that found it among the JVM's mappings
// waits, names it busy once, and reads nothing; hello, served meanwhile,
// is the first session's alone. Once the first ends, the second reads
// echo and missing.
func TestJavaRingOneReaderTwoPaths(t *testing.T) {
	enableParallelIfRequested(t)
	h := lookupHarness(t)
	run := judge(t, func() (lookupRun, error) { return traceBesideFirst(t, h) })
	assertPaths(t, "first session", run.first, helloPath)
	assertPaths(t, "second session", run.Run, echoPath, missingPath)
	if n := strings.Count(run.Logged, busyRing); n != 1 {
		t.Errorf("the second session named the busy ring %d times, want once:\n%s", n, run.Logged)
	}
}

// traceBesideFirst is one attempt of TestJavaRingOneReaderTwoPaths.
func traceBesideFirst(t *testing.T, h *Harness) (lookupRun, error) {
	var r lookupRun
	h.Spool = filepath.Join(h.Dir, "spool-a")
	server, client, err := startPlainServer(h, freePort(t))
	if err != nil {
		return r, err
	}
	r.pids = []int{server.PID}
	first, _, err := h.startSession(server, &r.first)
	if err != nil {
		return r, fmt.Errorf("first session: %w", err)
	}
	otherSpool(h)
	second, err := h.startLookupSession(server, &r.Run)
	if err != nil {
		return r, err
	}
	if err := second.waitStderr(busyRing, attachTimeout); err != nil {
		return r, fmt.Errorf("second session: %w", err)
	}
	if err := client.request(helloPath); err != nil {
		return r, err
	}
	if strings.Contains(second.stderr.String(), joinedLine(server)) {
		return r, fmt.Errorf("second session read the ring while the first did:\n%s", second.stderr)
	}
	if err := endSession(h, first, server, &r.first, true); err != nil {
		return r, fmt.Errorf("first session: %w", err)
	}
	if r.joinWait, err = waitJoined(second, server); err != nil {
		return r, fmt.Errorf("second session: %w", err)
	}
	for _, p := range []string{echoPath, missingPath} {
		if err := client.request(p); err != nil {
			return r, err
		}
	}
	return r, endSession(h, second, server, &r.Run, false)
}

// startLookupSession starts a session on the running server into run,
// without waiting for the ring: it is not in the session's spool.
func (h *Harness) startLookupSession(server *Workload, run *Run) (*process, error) {
	h.runs++
	run.Dir = filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
	return h.startTracer([]*Workload{server}, run.Dir)
}

func joinedLine(server *Workload) string {
	return fmt.Sprintf("java agent of pid %d joined", server.PID)
}

// waitJoined waits until the session probed the server's natives, that is
// read its ring's hook table, and returns how long that took.
func waitJoined(tracer *process, server *Workload) (time.Duration, error) {
	start := time.Now()
	err := tracer.waitStderr(joinedLine(server), attachTimeout)
	return time.Since(start), err
}

// assertNoRingIn: the session's own spool holds no ring: the one it read
// was found among the JVM's mappings, in the other spool.
func assertNoRingIn(t *testing.T, run Run, spool string) {
	t.Helper()
	rings, err := filepath.Glob(filepath.Join(spool, "*.ring"))
	if err != nil || len(rings) != 0 {
		t.Errorf("spool %s holds %v (%v); want no ring there", spool, rings, err)
	}
	if _, err := os.Stat(run.Dir); err != nil {
		t.Error(err)
	}
}
