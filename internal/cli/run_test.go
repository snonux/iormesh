package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// fakeTracer stands in for bpf.Tracer: records come from a channel the
// test feeds, losses from a counter it sets.
type fakeTracer struct {
	records chan []any
	mu      sync.Mutex
	losses  bpf.Losses
	lossErr error
	closed  bool
	// The target_map calls a session made, and the gap AdoptExec reports.
	// verdicts are the exec times AdoptExec was given; pendingExec, if it
	// has a pid, is the time of that pid's one pending exec.
	added, removed, adopted, ignored []uint32
	gap                              uint64
	exited                           map[uint32]bool
	verdicts                         []uint64
	pendingExec                      map[uint32]uint64
	// pending is what PendingAggregates hands finish, pendingErr its error.
	pending    []*types.RwAggregateEvent
	pendingErr error
	aggStopped bool
	// finals is what FinalSockets hands finish, finalErr its error.
	finals   []*types.TcpStateEvent
	finalErr error
	// seeded holds, per SeedSockets call, how many targets were added by
	// then; seedErr is what each call returns.
	seeded  []int
	seedErr error
	// entries are pids whose followed take-on finds a target entry (busy);
	// addErr is what a followed take-on fails with.
	entries map[uint32]bool
	addErr  error
	// targeted are those of added that were taken on as targets, so those
	// that are targets in the kernel. A target take-on fails with
	// targetErr. bounded, if set, runs after a take-on's bound, before its
	// pidfd check. RemoveTarget notes its pid in removed and returns
	// removeErr. It left the session's tracer interface (decision #53), so
	// the compiler now keeps the session from removing an entry, and the
	// tests' checks that removed is empty can no longer fail.
	targeted             []uint32
	targetErr, removeErr error
	bounded              func(pid uint32)
	// bound is the bound every take-on gets; taken are the pids taken on,
	// start targets included (StartTarget). noStarts plays a kernel
	// without exact starts (StartsKnown).
	bound    uint64
	taken    []uint32
	noStarts bool
	// sweeps counts Sweep's calls; passes are the pids the session ran an
	// activation pass for (ActivationPassFor); refusedN and unboundN are
	// what Activations reports.
	sweeps             int
	passes             []uint32
	refusedN, unboundN uint64
	// marks counts MarkDrain's calls. With sendMarks each mark follows the
	// records already in the channel, else the test sends it itself.
	marks     int
	sendMarks bool
	// stops counts StopFollowed's calls, which fail with stopErr (decision
	// #53); order notes "stop" and "mark" in the order the session asked
	// for them.
	stops   int
	stopErr error
	order   []string
	// tracingFrom is what TracingFrom reports; onAdd, when set, runs inside
	// each take-on, at its bound (a test's clock moves there).
	tracingFrom uint64
	onAdd       func(pid uint32)
	// promoted are the moves of Promote (decision #52); a move of a pid in
	// full finds target_map full. fullPasses counts ActivationPass's calls.
	promoted   []promotion
	full       map[uint32]bool
	fullPasses int
	// samples are the controls SetSampling was given, sampleStats what
	// SampleStats reports, sampleSweeps how often SweepSamples ran.
	samples      []bpf.SampleControl
	sampleStats  bpf.SampleStats
	sampleSweeps int
	// words are what Words reports, wordsErr its error (decision #57's map
	// check).
	words    []bpf.Word
	wordsErr error
}

// Words reports the live words the test set.
func (f *fakeTracer) Words() ([]bpf.Word, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.words), f.wordsErr
}

// promotion is one fakeTracer.Promote: the pid and the bound it used.
type promotion struct {
	pid   uint32
	bound uint64
}

// Promote moves pid's process to the targets with bound, its own identity
// (decision #52), in bpf.Tracer.Promote's order: same (the identity and
// the pidfd check), then the word, unless full has pid.
func (f *fakeTracer) Promote(pid uint32, bound uint64, same func() bool) (bpf.Adoption, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !same():
		return bpf.AdoptGone, nil
	case f.full[pid]:
		return bpf.AdoptFull, fmt.Errorf("add target %d: %w", pid, syscall.E2BIG)
	}
	f.promoted = append(f.promoted, promotion{pid, bound})
	return bpf.AdoptWritten, nil
}

// ActivationPass counts its calls.
func (f *fakeTracer) ActivationPass() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fullPasses++
	return nil
}

func (f *fakeTracer) MarkDrain() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marks++
	f.order = append(f.order, "mark")
	if f.sendMarks {
		go func() { f.records <- []any{bpf.DrainMark{}} }()
	}
	return nil
}

// StopFollowed stops the followed processes' records with the kernel's
// switch (decision #53): it counts its calls and notes its place among the
// marks.
func (f *fakeTracer) StopFollowed() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.order = append(f.order, "stop")
	return f.stopErr
}

func (f *fakeTracer) markCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.marks
}

// TracingFrom reports when the fake began to trace its start targets.
func (f *fakeTracer) TracingFrom() uint64 { return f.tracingFrom }

func newFakeTracer() *fakeTracer { return &fakeTracer{records: make(chan []any, 16)} }

func (f *fakeTracer) Records() <-chan []any { return f.records }

func (f *fakeTracer) Release([]any) {}

func (f *fakeTracer) Losses() (bpf.Losses, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.losses, f.lossErr
}

// TakeOn takes pid on in bpf.Tracer.TakeOn's order: same (the identity),
// the bound (onAdd, bounded), the pidfd check, and only then the word
// (added). Only bounded can change anything between the identity and the
// pidfd check, so same answers for the pidfd only after it. A followed
// take-on of a pid in entries is busy. Nothing is ever removed.
func (f *fakeTracer) TakeOn(pid uint32, class types.Class, same func() bool) (uint64, bpf.Adoption, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case class == types.ClassTarget && f.targetErr != nil:
		return 0, bpf.AdoptFailed, f.targetErr
	case class == types.ClassFollowed && f.addErr != nil:
		return 0, bpf.AdoptFailed, f.addErr
	case class == types.ClassFollowed && f.entries[pid]:
		return 0, bpf.AdoptBusy, nil
	case !same():
		return 0, bpf.AdoptGone, nil
	}
	if f.onAdd != nil {
		f.onAdd(pid)
	}
	if f.bounded != nil {
		f.bounded(pid)
		if !same() {
			return 0, bpf.AdoptGone, nil
		}
	}
	f.added = append(f.added, pid)
	f.taken = append(f.taken, pid)
	if class == types.ClassTarget {
		f.targeted = append(f.targeted, pid)
	}
	return f.bound, bpf.AdoptWritten, nil
}

// StartTarget takes a start target on unless the test marked it exited.
func (f *fakeTracer) StartTarget(pid uint32) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exited[pid] {
		return false
	}
	f.taken = append(f.taken, pid)
	return true
}

// StartsKnown is false for a fake that plays a kernel without exact
// starts.
func (f *fakeTracer) StartsKnown() bool { return !f.noStarts }

// Sweep withdraws nothing: the fake has no words. It counts its calls.
func (f *fakeTracer) Sweep(time.Duration, bpf.ProcStart) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweeps++
	return 0, nil
}

// ActivationPassFor notes the pid it ran for.
func (f *fakeTracer) ActivationPassFor(pid uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.passes = append(f.passes, pid)
	return nil
}

// Activations reports the counters the test set.
func (f *fakeTracer) Activations() (refused, unbound uint64, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refusedN, f.unboundN, nil
}

func (f *fakeTracer) RemoveTarget(pid uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, pid)
	return f.removeErr
}

// AdoptExec adopts unless the test marked pid exited before its verdict,
// or gave pid a pending exec of another time (pendingExec): the kernel
// adopts only the pending word of the exec judged (decision #51).
func (f *fakeTracer) AdoptExec(pid uint32, at uint64) (uint64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verdicts = append(f.verdicts, at)
	if w, ok := f.pendingExec[pid]; f.exited[pid] || (ok && w != at) {
		return 0, false, nil
	}
	f.adopted = append(f.adopted, pid)
	return f.gap, true, nil
}

func (f *fakeTracer) IgnoreExec(pid uint32, since uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ignored = append(f.ignored, pid)
	return nil
}

func (f *fakeTracer) StopAggregation() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aggStopped = true
	return nil
}

func (f *fakeTracer) PendingAggregates() ([]*types.RwAggregateEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.aggStopped {
		return nil, errors.New("pending aggregates read before the aggregation was stopped")
	}
	return f.pending, f.pendingErr
}

func (f *fakeTracer) FinalSockets() ([]*types.TcpStateEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, errors.New("final sockets read after Close")
	}
	return f.finals, f.finalErr
}

func (f *fakeTracer) SeedSockets() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeded = append(f.seeded, len(f.added))
	return f.seedErr
}

func (f *fakeTracer) SetSampling(c bpf.SampleControl) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.samples = append(f.samples, c)
	return nil
}

func (f *fakeTracer) SampleStats() (bpf.SampleStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sampleStats, nil
}

func (f *fakeTracer) SweepSamples(time.Duration, uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sampleSweeps++
	return nil
}

// StackTrace has no stacks to give: the fake sends no stack records.
func (f *fakeTracer) SetLang(_, _ uint64, _ langs.Words) error { return nil }

func (f *fakeTracer) ForgetLang(_, _ uint64) error { return nil }

func (f *fakeTracer) StackSkips() (uint64, error) { return 0, nil }

func (f *fakeTracer) StackTrace(uint32) ([]uint64, error) {
	return nil, errors.New("no stacks in the fake")
}

// AttachJavaMarks probes nothing: the fake sends no mark records.
func (f *fakeTracer) AttachJavaMarks(uint32, []bpf.JavaNative) ([]string, error) {
	return nil, nil
}

// DetachJavaMarks has nothing to detach.
func (f *fakeTracer) DetachJavaMarks(uint32) error { return nil }

func (f *fakeTracer) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeTracer) setLosses(l bpf.Losses, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.losses, f.lossErr = l, err
}

// testCorrelator writes into dir/events.ndjson like run does, with a
// session header already queued.
func testCorrelator(t *testing.T, dir string) *correlate.Correlator {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, EventsFile))
	if err != nil {
		t.Fatal(err)
	}
	c := correlate.New(correlate.Config{Host: correlate.Host{ID: "h", Project: "p"},
		Sink:     schema.NewNDJSONSink(f),
		ProcInfo: func(uint32) (string, uint64) { return "x", 1 }})
	if err := c.Session(schema.Session{BootID: "b", FQDN: "h.example", Kernel: "6", Arch: "x86_64"}); err != nil {
		t.Fatal(err)
	}
	return c
}

// readEvents reads dir's events strictly, as normalize would.
func readEvents(t *testing.T, dir string) []schema.Event {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, EventsFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	events, err := schema.ReadNDJSON(f)
	if err != nil {
		t.Fatalf("events do not read back strictly: %v", err)
	}
	for i, e := range events {
		if e.Seq != uint64(i+1) {
			t.Fatalf("event %d has seq %d: want gap-free", i, e.Seq)
		}
	}
	return events
}

func kinds(events []schema.Event) string {
	var k []string
	for _, e := range events {
		k = append(k, e.Event)
	}
	return strings.Join(k, ",")
}

// pidSession is the session of a -pid run over pids, started.
func pidSession(t *testing.T, tr tracer, c *correlate.Correlator, pids ...uint32) (*session, runConfig) {
	t.Helper()
	cfg := runConfig{spec: target.Spec{PIDs: pids}, project: "p", duration: time.Hour}
	s := newSession(tr, c, cfg)
	if err := s.start(pids); err != nil {
		t.Fatal(err)
	}
	return s, cfg
}

// TestTraceLoopReasons: every stop condition maps to its schema end
// reason, and the failing ones also return an error.
func TestTraceLoopReasons(t *testing.T) {
	fakeProcs(t, 10)
	cases := map[string]struct {
		setup   func(*fakeTracer, context.CancelFunc)
		dur     time.Duration
		want    string
		wantErr bool
	}{
		"duration":      {func(*fakeTracer, context.CancelFunc) {}, 20 * time.Millisecond, schema.EndDuration, false},
		"stop":          {func(_ *fakeTracer, cancel context.CancelFunc) { cancel() }, time.Hour, schema.EndStop, false},
		"stream closed": {func(f *fakeTracer, _ context.CancelFunc) { close(f.records) }, time.Hour, schema.EndError, true},
		"loss read fails": {func(f *fakeTracer, _ context.CancelFunc) {
			f.setLosses(bpf.Losses{}, errors.New("map gone"))
		}, time.Hour, schema.EndError, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tr := newFakeTracer()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tc.setup(tr, cancel)
			c := testCorrelator(t, t.TempDir())
			s, cfg := pidSession(t, tr, c, 10)
			cfg.duration = tc.dur
			reason, err := traceLoop(ctx, s, cfg)
			if reason != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("traceLoop = %q, %v; want %q, error %v", reason, err, tc.want, tc.wantErr)
			}
			_ = c.Close()
		})
	}
}

// liveUntilExit makes every pid look alive until the returned function
// is called, from any goroutine.
func liveUntilExit(t *testing.T) func() {
	t.Helper()
	var mu sync.Mutex
	live := true
	origAlive, origIdentity := processAlive, processIdentity
	processAlive = func(uint32, uint64) bool { mu.Lock(); defer mu.Unlock(); return live }
	processIdentity = func(uint32) correlate.Identity { return correlate.Identity{Comm: "x", StartNS: 1} }
	t.Cleanup(func() { processAlive, processIdentity = origAlive, origIdentity })
	return func() { mu.Lock(); defer mu.Unlock(); live = false }
}

// TestRunWritesSessionDropsEnd drives the loop and finish with a fake
// tracer: records, loss growth seen on a tick, the targets exiting and
// loss that only the final read after the loop sees. The file must read
// back strictly as session, events, drops, end — in gap-free seq order.
func TestRunWritesSessionDropsEnd(t *testing.T) {
	exitAll := liveUntilExit(t)
	dir := t.TempDir()
	tr := newFakeTracer()
	tr.sendMarks = true // the end check's mark (decision #57)
	c := testCorrelator(t, dir)
	// Thread 11 was blocked in a read when the session began: its exit
	// alone is a call begun before tracing (decision #63), not unpaired.
	tr.records <- []any{&types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_READ, Time: 1, Pid: 10, Tid: 11, Ret: 1}}
	tr.records <- []any{&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_READ, Time: 1, Pid: 10, Tid: 10, Fd: 0}}
	tr.records <- []any{&types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_READ, Time: 2, Pid: 10, Tid: 10, Ret: 1}}
	tr.setLosses(bpf.Losses{Kernel: 3}, nil)
	go func() {
		time.Sleep(liveCheckEvery + liveCheckEvery/2) // one tick sees the 3 losses
		// A record after that tick: the drop must precede it, which only
		// the loop's own poll achieves (the drain polls only later).
		tr.records <- []any{&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_READ, Time: 3, Pid: 10, Tid: 10}}
		tr.records <- []any{&types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_READ, Time: 4, Pid: 10, Tid: 10, Ret: 1}}
		exitAll()
	}()
	s, cfg := pidSession(t, tr, c, 10)
	cfg.out, cfg.duration = dir, time.Minute
	reason, err := traceLoop(context.Background(), s, cfg)
	if err != nil || reason != schema.EndTargetsExited {
		t.Fatalf("traceLoop = %q, %v", reason, err)
	}
	// The aggregation is frozen before the final drain, not only in finish.
	tr.mu.Lock()
	stopped := tr.aggStopped
	tr.mu.Unlock()
	if !stopped {
		t.Fatal("traceLoop drained the last records with the aggregation still running")
	}
	// Only finish's poll sees this one, skipped program runs included.
	tr.setLosses(bpf.Losses{Kernel: 3, Short: 1, Missed: 40,
		Skipped: []bpf.ProgramSkips{{Program: "handle_inet_sock_set_state", Runs: 25}, {Program: "handle_raw_sys_enter", Runs: 15}}}, nil)
	var stderr bytes.Buffer
	if err := finish(cfg, tr, c, outputs{}, reason, &stderr); err != nil {
		t.Fatal(err)
	}
	assertSessionDropsEnd(t, readEvents(t, dir), tr.closed)
	if _, err := os.Stat(filepath.Join(dir, GraphFile)); err != nil {
		t.Fatalf("graph not written: %v", err)
	}
	if !strings.Contains(stderr.String(), "stopped (targets_exited); lost records 4 (kernel 3), skipped runs 40, "+
		"unpaired exits 0, calls begun before tracing 1, unreadable paths 0,") ||
		!strings.Contains(stderr.String(), "; skipped program handle_inet_sock_set_state: 25 runs, "+
			"state records of TCP connections it traced may be missing: closes (CLOSE) and FIN_WAIT2 among them") ||
		!strings.Contains(stderr.String(), "; skipped program handle_raw_sys_enter: 15 runs, ") {
		t.Fatalf("summary %q", stderr.String())
	}
}

// assertSessionDropsEnd checks TestRunWritesSessionDropsEnd's events
// file: the kinds in order, the drops' counts and the end.
func assertSessionDropsEnd(t *testing.T, events []schema.Event, closed bool) {
	t.Helper()
	// The target's attach (task ze4) follows the header.
	if got := kinds(events); got != "session,attach,read,drop,read,drop,drop,drop,end" {
		t.Fatalf("event kinds %s: want session,attach,read,drop,read,drop,drop,drop,end", got)
	}
	// 3 from the in-loop poll, then 1 from finish's: one drop of 4, or a
	// drop behind the second read, would mean the loop never polled.
	if a, b := *events[3].Args.Lost, *events[5].Args.Lost; a != 3 || b != 1 {
		t.Fatalf("drops lost %d then %d, want 3 then 1", a, b)
	}
	// The 40 skipped runs are their own drop, never in the lost records
	// (task vd4).
	// One per skipped program, each naming it (task hs4).
	for i, want := range []struct {
		program string
		lost    uint64
	}{{"handle_inet_sock_set_state", 25}, {"handle_raw_sys_enter", 15}} {
		a := events[6+i].Args
		if a.DropReason == nil || *a.DropReason != schema.DropSkippedRuns || *a.Lost != want.lost ||
			a.Program == nil || *a.Program != want.program {
			t.Fatalf("drop %d %+v, want skipped_runs of %d by %s", 6+i, a, want.lost, want.program)
		}
	}
	end := events[len(events)-1]
	if *end.Args.EndReason != schema.EndTargetsExited || !closed {
		t.Fatalf("end %q, tracer closed %v", *end.Args.EndReason, closed)
	}
}

// failSink rejects every event after the first ok ones, like an NDJSON
// sink whose disk filled up. The session's start writes the target's
// attach event (task ze4), which a test of the loop lets through.
type failSink struct{ ok int }

func (f *failSink) Event(*schema.Event) error {
	if f.ok > 0 {
		f.ok--
		return nil
	}
	return errors.New("disk full")
}

func (*failSink) Close() error { return nil }

// TestTraceLoopWriteError: a sink error stops the loop at once with end
// reason error and returns the error.
func TestTraceLoopWriteError(t *testing.T) {
	fakeProcs(t, 10)
	tr := newFakeTracer()
	c := correlate.New(correlate.Config{Host: correlate.Host{ID: "h", Project: "p"}, Sink: &failSink{ok: 1},
		ProcInfo: func(uint32) (string, uint64) { return "x", 1 }})
	tr.records <- []any{&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_READ, Time: 1, Pid: 10, Tid: 10}}
	tr.records <- []any{&types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_READ, Time: 2, Pid: 10, Tid: 10, Ret: 1}}
	s, cfg := pidSession(t, tr, c, 10)
	reason, err := traceLoop(context.Background(), s, cfg)
	if reason != schema.EndError || err == nil {
		t.Fatalf("traceLoop = %q, %v; want error and a non-nil error", reason, err)
	}
}

// TestDrainQuiet: the drain ends targets_exited once quiet, still polls
// losses while it waits, and reports a signal or the duration that cut it
// short as the reason instead. The target pid 10 is faked as already
// gone: on a host where the real pid 10 is alive (a CI runner) start
// would seed it and write an attach event the drain did not cause.
func TestDrainQuiet(t *testing.T) {
	fakeProcs(t)
	processIdentity = func(uint32) correlate.Identity { return correlate.Identity{} }
	dir := t.TempDir()
	tr := newFakeTracer()
	tr.setLosses(bpf.Losses{Kernel: 2}, nil)
	c := testCorrelator(t, dir)
	s, _ := pidSession(t, tr, c, 10)
	reason, err := drainQuiet(context.Background(), s)
	if reason != schema.EndTargetsExited || err != nil {
		t.Fatalf("drainQuiet = %q, %v; want targets_exited", reason, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	events := readEvents(t, dir)
	if got := kinds(events); got != "session,drop" || *events[1].Args.Lost != 2 {
		t.Fatalf("kinds %s: want the drain's poll to write drop lost 2", got)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	stopped, _ := pidSession(t, newFakeTracer(), testCorrelator(t, t.TempDir()), 10)
	if reason, _ := drainQuiet(cancelled, stopped); reason != schema.EndStop {
		t.Fatalf("signal during drain: %q, want stop", reason)
	}
	expired, cancel2 := context.WithTimeout(context.Background(), 0)
	defer cancel2()
	timedOut, _ := pidSession(t, newFakeTracer(), testCorrelator(t, t.TempDir()), 10)
	if reason, _ := drainQuiet(expired, timedOut); reason != schema.EndDuration {
		t.Fatalf("duration during drain: %q, want duration", reason)
	}
}

// TestFinishLossErrorEndsWithError: a loss counter that cannot be read at
// the end makes the end reason error — the trace might hide a gap — and
// the error is returned, while the end event and graph are still written.
func TestFinishLossErrorEndsWithError(t *testing.T) {
	dir := t.TempDir()
	tr := newFakeTracer()
	tr.setLosses(bpf.Losses{}, errors.New("map gone"))
	c := testCorrelator(t, dir)
	err := finish(runConfig{out: dir}, tr, c, outputs{}, schema.EndDuration, &bytes.Buffer{})
	if err == nil {
		t.Fatal("finish hid the loss read error")
	}
	events := readEvents(t, dir)
	if got := kinds(events); got != "session,end" {
		t.Fatalf("kinds %s, want session,end", got)
	}
	if r := *events[1].Args.EndReason; r != schema.EndError {
		t.Fatalf("end reason %q, want error", r)
	}
}

// TestFinishNoLossNoDrop: a run without loss writes no drop event at all.
func TestFinishNoLossNoDrop(t *testing.T) {
	dir := t.TempDir()
	c := testCorrelator(t, dir)
	if err := finish(runConfig{out: dir}, newFakeTracer(), c, outputs{}, schema.EndStop, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if got := kinds(readEvents(t, dir)); got != "session,end" {
		t.Fatalf("kinds %s, want session,end", got)
	}
}

// TestFinishDrainsPendingAggregates: the folded calls the kernel still
// holds at the end reach the trace ahead of the end event, a single call
// as a plain event and a run of calls with args.count; an unreadable map
// ends the trace as error, after the records it did return.
func TestFinishDrainsPendingAggregates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		reason string
	}{{"read", nil, schema.EndStop}, {"unreadable", errors.New("map gone"), schema.EndError}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tr := newFakeTracer()
			tr.pending = []*types.RwAggregateEvent{
				{EventType: types.RW_AGGREGATE_EVENT, TraceId: types.SYS_ENTER_WRITE, Time: 5, EndTime: 9,
					TotalBytes: 40, LatencyNs: 3, Pid: 10, Tid: 11, Fd: 4, Count: 8},
				{EventType: types.RW_AGGREGATE_EVENT, TraceId: types.SYS_ENTER_READ, Time: 6, EndTime: 7,
					TotalBytes: 2, LatencyNs: 1, Pid: 10, Tid: 12, Fd: 5, Count: 1},
			}
			tr.pendingErr = tc.err
			c := testCorrelator(t, dir)
			err := finish(runConfig{out: dir}, tr, c, outputs{}, schema.EndStop, &bytes.Buffer{})
			if (err != nil) != (tc.err != nil) {
				t.Fatalf("finish = %v, want error %v", err, tc.err)
			}
			events := readEvents(t, dir)
			if got := kinds(events); got != "session,write,read,end" {
				t.Fatalf("kinds %s, want session,write,read,end", got)
			}
			w, r := events[1], events[2]
			if w.Args.Count == nil || *w.Args.Count != 8 || w.Bytes != 40 || r.Args.Count != nil || r.Bytes != 2 {
				t.Fatalf("write count %v bytes %d, read count %v bytes %d", w.Args.Count, w.Bytes, r.Args.Count, r.Bytes)
			}
			if got := *events[3].Args.EndReason; got != tc.reason {
				t.Fatalf("end reason %q, want %q", got, tc.reason)
			}
		})
	}
}

// TestFinishWritesFinalSnapshots: the tracer's final snapshot of a socket
// still open reaches the trace as a tcp_state event marked final, ahead
// of the end event (task sf4); a snapshot walk that failed part-way keeps
// what it took, says so on stderr and fails neither the trace nor its end
// reason.
func TestFinishWritesFinalSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"taken", nil}, {"walk failed", errors.New("test run refused")}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			c := testCorrelator(t, dir)
			rec := func(old int32, at uint64) *types.TcpStateEvent {
				return &types.TcpStateEvent{EventType: types.TCP_STATE_EVENT, Time: at, Sk: 0xA, Pid: 10,
					Fd: 4, Oldstate: old, Newstate: 1, Family: 2, Sport: 8080, Dport: 40000,
					Saddr: [16]uint8{127, 0, 0, 1}, Daddr: [16]uint8{127, 0, 0, 1},
					BytesAcked: at, BytesReceived: at}
			}
			if err := c.Handle(rec(types.TCP_STATE_SNAPSHOT, 5)); err != nil {
				t.Fatal(err)
			}
			tr := newFakeTracer()
			tr.finals, tr.finalErr = []*types.TcpStateEvent{rec(types.TCP_STATE_FINAL, 9)}, tc.err
			var stderr bytes.Buffer
			if err := finish(runConfig{out: dir}, tr, c, outputs{}, schema.EndStop, &stderr); err != nil {
				t.Fatal(err)
			}
			events := readEvents(t, dir)
			if got := kinds(events); got != "session,tcp_state,tcp_state,end" {
				t.Fatalf("kinds %s, want session,tcp_state,tcp_state,end", got)
			}
			f := events[2].Args
			if f.SockSnapshot == nil || *f.SockSnapshot != schema.SockSnapshotFinal || *f.BytesAcked != 9 {
				t.Fatalf("final event args %+v", f)
			}
			if got := *events[3].Args.EndReason; got != schema.EndStop {
				t.Fatalf("end reason %q, want stop", got)
			}
			warned := strings.Contains(stderr.String(), "warning: final socket snapshot")
			if warned != (tc.err != nil) {
				t.Fatalf("stderr %q: warning %v, want %v", stderr.String(), warned, tc.err != nil)
			}
		})
	}
}

// TestCorrelatorGraphOnlyWithOut: the correlator builds a graph only for
// a run with -out, the one place graph.json is written; a -trace-dir run
// keeps none, as its graph would grow per path, connection and process
// with nobody to read it (task 4j4).
func TestCorrelatorGraphOnlyWithOut(t *testing.T) {
	for _, tc := range []struct {
		out       string
		wantGraph bool
	}{{t.TempDir(), true}, {"", false}} {
		cfg := correlatorConfig(runConfig{out: tc.out, project: "p"}, outputs{hostID: "h"},
			&failSink{}, 0)
		if cfg.NoGraph == tc.wantGraph {
			t.Errorf("out %q: NoGraph %v, want a graph %v", tc.out, cfg.NoGraph, tc.wantGraph)
		}
		if cfg.Host.ID != "h" || cfg.Host.Project != "p" || cfg.Sink == nil {
			t.Errorf("out %q: config %+v", tc.out, cfg)
		}
	}
}
