package integrationtests

// Decision #57 end to end: a PID session whose target forks a child and
// exits, with the child's fork record lost. The loss is forced with the
// test-only IORMESH_TEST_LOSE_FORKS (the reader drops every fork record of
// a new process and counts it as lost), as a full ring loses one only by
// chance; the kernel gave the child its entry all the same. The children
// are workload/edgepeer's lost-fork roles.

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
)

const (
	loseForksEnv = "IORMESH_TEST_LOSE_FORKS"
	// lostForkWatch is how long TestLostForkKeepsSession watches the tracer
	// go on while the child runs: many times the 200 ms liveness check, the
	// 300 ms quiet and the end check's rounds.
	lostForkWatch = 3 * time.Second
	// lostForkEnd bounds how long a session whose child exits at once may
	// take to end after its target: far below the tracer's own duration.
	lostForkEnd = 15 * time.Second
)

// lostForkRun starts role under a tracer that loses every fork record,
// releases it, and returns the tracer, the trace directory and the child's
// pid and /proc start once the target has said it forked it and exited.
func lostForkRun(t *testing.T, h *Harness, role string) (*process, string, int, uint64) {
	t.Helper()
	h.TracerEnv = []string{loseForksEnv + "=1"}
	w, err := h.StartHelper(absPath(t, edgePeerDefault), role)
	if err != nil {
		t.Fatal(err)
	}
	h.runs++
	dir := filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
	tracer, err := h.startTracer([]*Workload{w}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := release([]*Workload{w}); err != nil {
		t.Fatal(err)
	}
	line, err := w.proc.waitLine("forked ", releaseLineTimeout)
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimPrefix(line, "forked pid="))
	if err != nil {
		t.Fatalf("line %q names no pid: %v", line, err)
	}
	// 0 if the brief child is gone already; the kill is registered at once,
	// however the test ends.
	start, _ := startNS(child)
	t.Cleanup(func() { killChild(child, start) })
	if err := w.proc.wait(runTimeout); err != nil {
		t.Fatal(err)
	}
	return tracer, dir, child, start
}

// killChild kills pid if that incarnation still runs, never another
// process that took its pid.
func killChild(pid int, start uint64) {
	if start != 0 && target.HostProcFS().Alive(uint32(pid), start) {
		_ = syscall.Kill(pid, syscall.SIGKILL) // the child's own; best effort in cleanup
	}
}

// TestLostForkKeepsSession: the target forks a child that waits in ppoll,
// which no default family traces, and exits. The child's fork record is
// lost and it makes no record of its own, so only the end check's
// activation pass finds it. The session must go on while the child runs,
// name it on stderr and count it, and end as targets_exited once the test
// kills it. Before #57 it ended at the target's exit, the child still
// traced by the kernel.
func TestLostForkKeepsSession(t *testing.T) {
	enableParallelIfRequested(t)
	h := newHarness(t)
	tracer, dir, child, start := lostForkRun(t, h, "lost-fork")
	if start == 0 {
		t.Fatalf("the child %d was gone before its start could be read", child)
	}
	time.Sleep(lostForkWatch)
	if tracer.exited() {
		t.Fatalf("the tracer ended while %d, the target's child whose fork record was lost, ran:\n%s",
			child, tracer.stderr.String())
	}
	killChild(child, start)
	run := Run{Dir: dir}
	if err := finishRun(tracer, &run); err != nil {
		t.Fatal(err)
	}
	assertEndReason(t, run.Trace.Events, schema.EndTargetsExited)
	for _, want := range []string{"TEST ONLY", fmt.Sprintf("pid %d, a target's descendant whose fork record was lost", child),
		"targets found without their fork record 1"} {
		if !strings.Contains(run.Logged, want) {
			t.Errorf("stderr lacks %q:\n%s", want, run.Logged)
		}
	}
	assertDropped(t, run)
}

// TestLostForkBriefEnds: the same, but the child exits at once. Its exit
// activates its word and reports it, so the session knows it gone and
// ends soon after the target: a lost fork record keeps no session open.
func TestLostForkBriefEnds(t *testing.T) {
	enableParallelIfRequested(t)
	h := newHarness(t)
	tracer, dir, _, _ := lostForkRun(t, h, "lost-fork-brief")
	began := time.Now()
	run := Run{Dir: dir}
	if err := finishRun(tracer, &run); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > lostForkEnd {
		t.Errorf("the session ended %v after its target, want within %v:\n%s", took, lostForkEnd, run.Logged)
	}
	assertEndReason(t, run.Trace.Events, schema.EndTargetsExited)
	assertDropped(t, run)
}

// assertDropped: the trace has a drop event for the lost fork record.
func assertDropped(t *testing.T, run Run) {
	t.Helper()
	for _, e := range run.Trace.Events {
		if e.Event == schema.KindDrop && e.Args.DropReason == nil && e.Args.Lost != nil && *e.Args.Lost > 0 {
			return
		}
	}
	t.Errorf("no drop event for the lost fork record")
}
