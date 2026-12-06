package integrationtests

// M2 step 10 end to end: a JVM talking to a process that is not a JVM
// (workload/echopeer, a cgo-free Go echo server it spawns) shows the
// degraded node shape — files and sockets only, every event attribution
// none, no Java fields, no agent-sourced records (docs/milestones.md M0
// "Non-Java peer"; docs/trace-scope.md "Non-Java processes";
// docs/implementation.md M2 step 10).

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/normalize"
	"git.buetow.org/iormesh/internal/schema"
)

// peerBinary is the peer's executable name: its exec event's path ends
// in it, and it is the peer's comm (8 bytes, uncut). The JVM forks the
// peer, so the child starts with the JVM's comm; the correlator renames
// it on the exec (task hd4), and the peer's exec and later events must
// carry the new name.
const peerBinary = "echopeer"

// stacksFile is cli.StacksFile, the native stack table of a
// -native-stacks run (M2 step 9).
const stacksFile = "stacks.ndjson"

// TestNonJavaPeer: the non-java-peer scenario passes its golden — the
// JVM's connect, write, read and file read, the peer's accept4, echo,
// EOF read and log write, one fused connection, both opening the log —
// the peer was followed as the JVM's forked child, and the whole run
// carries the degraded shape: every event attribution none, no Java or
// http payload anywhere (no agent is attached in M2, and none could be
// for a Go binary).
func TestNonJavaPeer(t *testing.T) {
	enableParallelIfRequested(t)
	h := newHarness(t)
	run := traceJudged(t, h, startScenario("non-java-peer"))
	assertTracedOrForked(t, run.Trace, run.pids)
	assertPeerTraced(t, run.Trace.Events)
	assertDegradedShape(t, run.Trace.Events)
	assertNoStacks(t, run)

	got := normalized(t, h, run, "non-java-peer")
	want := expectation(t, "non-java-peer")
	assertGolden(t, got, want)
	t.Run("wrong expectations are caught", func(t *testing.T) {
		assertCaught(t, got, want, map[string]func(*normalize.Expectation){
			"the peer attributed to Java": func(x *normalize.Expectation) {
				x.Events = slices.Clone(x.Events)
				for i, e := range x.Events {
					if e.Process == "$p2" {
						x.Events[i].Attribution = schema.AttributionJava
					}
				}
			},
			"the peer's connection unresolved": func(x *normalize.Expectation) {
				x.Edges = slices.Clone(x.Edges)
				x.Edges[1].State = schema.StateUnresolved
			},
		})
	})
}

// assertPeerTraced fails unless the Go peer itself was followed: its exec
// and its accept4 are in the trace, the accept4 under the peer's own comm
// (not the JVM's, which its forked child started with). A run where only
// the JVM was traced would pass the attribution checks vacuously for the
// peer.
func assertPeerTraced(t *testing.T, events []schema.Event) {
	t.Helper()
	pid := peerPID(t, events)
	for _, e := range events {
		if e.PID == pid && e.Event == schema.KindAccept4 {
			if e.Comm != peerBinary {
				t.Fatalf("the peer's accept4 has comm %q, want %q", e.Comm, peerBinary)
			}
			return
		}
	}
	t.Fatalf("no accept4 of %s (pid %d) in the trace", peerBinary, pid)
}

// peerPID returns the pid that exec'd the peer binary. Its exec event
// must already carry the peer's comm: the kernel renamed the process
// before the exec's argv record.
func peerPID(t *testing.T, events []schema.Event) uint32 {
	t.Helper()
	for _, e := range events {
		if e.Event == schema.KindExec && e.Args.Path != nil && filepath.Base(*e.Args.Path) == peerBinary {
			if e.Comm != peerBinary {
				t.Fatalf("the peer's exec has comm %q, want %q", e.Comm, peerBinary)
			}
			return e.PID
		}
	}
	t.Fatalf("no exec of %s in the trace: the non-JVM peer was not followed", peerBinary)
	return 0
}

// assertDegradedShape checks every event of the raw trace, peer and JVM
// alike: attribution is none and no Java or http payload is set. M2 has
// no agent, so this is the shape of every process; once M3's agent
// attributes JVM events, the peer's must stay this way.
func assertDegradedShape(t *testing.T, events []schema.Event) {
	t.Helper()
	for _, e := range events {
		if e.Attribution != schema.AttributionNone || e.Java != nil || e.HTTP != nil {
			t.Errorf("event %d (%s of %s): attribution %q, java %v, http %v; want none, nil, nil",
				e.Seq, e.Event, e.Comm, e.Attribution, e.Java, e.HTTP)
		}
	}
}

// assertNoStacks: native stacks are opt-in (decision #25), so a default
// run has no stack_id on any event and writes no stack table.
func assertNoStacks(t *testing.T, run tracedRun) {
	t.Helper()
	for _, e := range run.Trace.Events {
		if e.StackID != nil {
			t.Fatalf("event %d (%s) has stack_id %d without -native-stacks", e.Seq, e.Event, *e.StackID)
		}
	}
	if _, err := os.Stat(filepath.Join(run.Dir, stacksFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s without -native-stacks: %v", stacksFile, err)
	}
}

// nativeStacksAttempts bounds how often TestNativeStacks runs its scenario
// again, with a new tracer, when an attempt was inconclusive (see
// requireReadAfterExit).
const nativeStacksAttempts = 3

// TestNativeStacks (M2 step 9): with -native-stacks the non-java-peer run
// still passes its golden, every stack_id names an entry of
// stacks.ndjson in the event's own process, and the Go peer — built with
// frame pointers, so the kernel can walk it — has its scenario syscalls'
// stacks symbolized down to its own functions in its own binary. The
// JVM's stacks are not judged: JIT-compiled frames do not unwind
// (docs/schema.md, "Native stacks"), which is why Java attribution comes
// from the agent.
//
// The peer lives a few milliseconds and the tracer symbolizes from
// /proc/<pid>/maps at an image's first stack, so a tracer that falls
// behind (a loaded host: task it4 saw 9 bare frames in the parallel suite
// and reproduced it with 6 busy loops) reads the peer after it exited and
// /proc holds nothing: bare addresses, which the tracer cannot avoid. An
// attempt that shows exactly that (requireReadAfterExit says what
// "exactly" is, and what of it is inferred) is INCONCLUSIVE and the
// scenario runs again, up to nativeStacksAttempts attempts in all. This is
// not a retry until it passes: a peer stack without main.* frames for any
// other reason — some frames have a module, or the tracer's summary does
// not name the peer among the processes it read too late — fails at once
// with that reason, and so do all other checks.
func TestNativeStacks(t *testing.T) {
	enableParallelIfRequested(t)
	for attempt := 1; attempt <= nativeStacksAttempts; attempt++ {
		h := newHarness(t)
		h.NativeStacks = true
		run := traceJudged(t, h, startScenario("non-java-peer"))
		logStackSummary(t, run.Logged)
		logPeerExited(t, run)
		table := readStacks(t, run)
		assertStackRefs(t, run.Trace.Events, table)
		noMain := peerStacksWithoutMain(t, run.Trace.Events, table)
		if len(noMain) != 0 {
			requireReadAfterExit(t, run, noMain)
			t.Logf("attempt %d of %d INCONCLUSIVE; running again", attempt, nativeStacksAttempts)
			if attempt == nativeStacksAttempts {
				t.Fatalf("INCONCLUSIVE: the tracer read the peer's stacks after the peer exited in all %d attempts", attempt)
			}
			continue
		}
		assertGolden(t, normalized(t, h, run, "non-java-peer"), expectation(t, "non-java-peer"))
		return
	}
}

// peerStack is one judged stack of the peer: of its first scenario event
// of kind.
type peerStack struct {
	kind   string
	frames []schema.StackFrame
}

// requireReadAfterExit judges the peer's stacks that have no main.* frame
// (noMain, not empty): it returns when the attempt is inconclusive, and
// fails the test, with what was seen, for any other cause.
//
// Inconclusive needs both of:
//   - observed in stacks.ndjson: every such stack is wholly unsymbolized,
//     no frame has a module. That is what a stack counted as "exited
//     before read" looks like (stacks.Stats.Exited: the image has no
//     mappings at all); a stack with some module but no main.* frame is
//     something else and fails.
//   - reported by the tracer: its summary line names the peer's pid among
//     the processes whose stacks it counted as "exited before read". The
//     count alone is run-wide and any other process, the JVM's helpers
//     included, can raise it, so it is not enough.
//
// Inferred, not known: that the judged stacks are among the ones counted
// for that pid. The summary counts per pid, not per stack id, and the pid
// had another image before the peer's exec (the JVM's forked child),
// whose stacks would be counted under the same pid. A wholly bare peer
// stack that was not read after the exit, in a run where another stack of
// the same pid was, would be taken for inconclusive; it would have to
// happen in all attempts to go unseen, and no trace field says more
// (adding one for this test would change the output contract).
func requireReadAfterExit(t *testing.T, run tracedRun, noMain []peerStack) {
	t.Helper()
	pid := peerPID(t, run.Trace.Events)
	exited, named := exitedBeforeRead(t, run.Logged, pid)
	for _, st := range noMain {
		switch {
		case !whollyBare(st.frames):
			t.Errorf("the peer's %s stack has no main.* frame of %s, yet some frames have a module, "+
				"so it was not read after the peer exited: %+v", st.kind, peerBinary, st.frames)
		case !named:
			t.Errorf("the peer's %s stack is wholly unsymbolized (%d frames), and the tracer's summary "+
				"does not name the peer (pid %d) among the processes read after their exit (%q): another cause",
				st.kind, len(st.frames), pid, exited)
		default:
			t.Logf("the peer's %s stack is wholly unsymbolized (%d frames) and the tracer counted "+
				"stacks of the peer (pid %d) as read after its exit (%q)", st.kind, len(st.frames), pid, exited)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

// logPeerExited logs the peer's pid and whether the tracer's summary names
// it among the processes whose stacks it read after their exit, in every
// attempt: a passing run's log then shows how often the tracer was late
// for the peer at all, and for which other process.
func logPeerExited(t *testing.T, run tracedRun) {
	t.Helper()
	pid := peerPID(t, run.Trace.Events)
	exited, named := exitedBeforeRead(t, run.Logged, pid)
	t.Logf("the peer is pid %d; the tracer's %q names it: %v", pid, exited, named)
}

// whollyBare: no frame of the stack was matched to a mapping.
func whollyBare(frames []schema.StackFrame) bool {
	for _, f := range frames {
		if f.Module != "" {
			return false
		}
	}
	return true
}

// exitedBeforeRead returns the "exited before read" part of the tracer's
// summary line — the count of stacks left bare because their process was
// gone when the tracer went to read its mappings, with the pids they
// belong to, as in "exited before read 29 (pid 4711: 29)" — and whether
// it names pid. A summary without that part fails the test. The tracer
// lists the first few pids only and lumps the rest as "other pids": a
// peer hidden in those is not named, and the test fails rather than
// guesses.
func exitedBeforeRead(t *testing.T, logged string, pid uint32) (part string, named bool) {
	t.Helper()
	m := exitedBeforeReadRE.FindStringSubmatch(logged)
	if m == nil {
		t.Fatalf("no %q in the tracer's summary: %s", exitedBeforeReadRE, logged)
	}
	for _, entry := range strings.Split(m[1], ", ") {
		if strings.HasPrefix(entry, "pid "+strconv.FormatUint(uint64(pid), 10)+": ") {
			return m[0], true
		}
	}
	return m[0], false
}

var exitedBeforeReadRE = regexp.MustCompile(`exited before read \d+(?: \(([^)]*)\))?`)

// logStackSummary logs the summary line's native stack counts (how many
// came inline, how many were uncaptured and why), so a failed stack
// assertion shows whether the kernel lost stacks (task kd4).
func logStackSummary(t *testing.T, logged string) {
	t.Helper()
	for line := range strings.Lines(logged) {
		if strings.Contains(line, "native stacks") {
			t.Logf("tracer: %s", strings.TrimSpace(line))
		}
	}
}

// readStacks reads the run's stack table strictly, by stack id.
func readStacks(t *testing.T, run tracedRun) map[uint32]schema.Stack {
	t.Helper()
	f, err := os.Open(filepath.Join(run.Dir, stacksFile))
	if err != nil {
		t.Fatalf("stack table: %v", err)
	}
	defer func() { _ = f.Close() }()
	stacks, err := schema.ReadStacks(f)
	if err != nil {
		t.Fatalf("stack table: %v", err)
	}
	table := map[uint32]schema.Stack{}
	for _, st := range stacks {
		if _, dup := table[st.StackID]; dup {
			t.Fatalf("stack_id %d written twice", st.StackID)
		}
		table[st.StackID] = st
	}
	return table
}

// assertStackRefs: every stack_id resolves, to a stack of the event's own
// process incarnation (addresses mean nothing in another address space).
func assertStackRefs(t *testing.T, events []schema.Event, table map[uint32]schema.Stack) {
	t.Helper()
	for _, e := range events {
		if e.StackID == nil {
			continue
		}
		st, ok := table[*e.StackID]
		if !ok {
			t.Fatalf("event %d (%s) names stack %d, which stacks.ndjson lacks", e.Seq, e.Event, *e.StackID)
		}
		if st.PID != e.PID || st.PIDInc != e.PIDInc {
			t.Errorf("event %d of pid %d names stack %d of pid %d", e.Seq, e.PID, st.StackID, st.PID)
		}
	}
}

// peerStacksWithoutMain returns the stacks of the peer's scenario events
// (accept4, and openat of its log file, not the Go runtime's start-up
// opens) that have no frame of echopeer's own main package resolved in
// the echopeer binary. An event without a stack_id, or none of the kind,
// fails the test.
func peerStacksWithoutMain(t *testing.T, events []schema.Event, table map[uint32]schema.Stack) []peerStack {
	t.Helper()
	var noMain []peerStack
	for _, kind := range []string{schema.KindAccept4, schema.KindOpenat} {
		if st := peerStackOf(t, events, table, kind); !hasPeerMain(st.frames) {
			noMain = append(noMain, st)
		}
	}
	return noMain
}

// hasPeerMain: one frame is a main.* function in the echopeer binary.
func hasPeerMain(frames []schema.StackFrame) bool {
	for _, f := range frames {
		if strings.HasPrefix(f.Symbol, "main.") && filepath.Base(f.Module) == peerBinary {
			return true
		}
	}
	return false
}

// peerStackOf is the stack of the peer's first scenario event of kind.
func peerStackOf(t *testing.T, events []schema.Event, table map[uint32]schema.Stack, kind string) peerStack {
	t.Helper()
	pid := peerPID(t, events)
	for _, e := range events {
		if e.PID != pid || e.Event != kind {
			continue
		}
		if kind == schema.KindOpenat && (e.Args.Path == nil || !strings.HasSuffix(*e.Args.Path, ".log")) {
			continue
		}
		if e.StackID == nil {
			t.Fatalf("the peer's %s (seq %d) has no stack_id", kind, e.Seq)
		}
		return peerStack{kind: kind, frames: table[*e.StackID].Frames}
	}
	t.Fatalf("no scenario %s of %s in the trace", kind, peerBinary)
	return peerStack{}
}
