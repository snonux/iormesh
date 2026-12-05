package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/javaattach"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// seqLoader answers each pid's loads from a script: the i-th load of a
// pid gets script[pid][i], the last entry once the script ran out. Late
// attaches load from their own goroutines, so it locks.
type seqLoader struct {
	mu     sync.Mutex
	script map[uint32][]error
	loads  map[uint32]int
}

func newSeqLoader(script map[uint32][]error) *seqLoader {
	return &seqLoader{script: script, loads: map[uint32]int{}}
}

func (l *seqLoader) Load(_ context.Context, r javaattach.Request) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := l.loads[r.PID]
	l.loads[r.PID]++
	s := l.script[r.PID]
	if len(s) == 0 {
		return nil
	}
	return s[min(i, len(s)-1)]
}

func (l *seqLoader) count(pid uint32) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads[pid]
}

// pollUntil polls the session until its log holds want, failing after
// a few seconds.
func pollUntil(t *testing.T, s *session, log *bytes.Buffer, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(log.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("stderr lacks %q:\n%s", want, log.String())
		}
		if err := s.poll(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startAgentSession starts s's Java join as `run -agent` does, logging
// into the returned buffer, and stops its late attaches at cleanup.
func startAgentSession(t *testing.T, s *session, agent, spool string) *bytes.Buffer {
	t.Helper()
	var log bytes.Buffer
	s.log = &log
	cfg := runConfig{agent: agent, spool: spool}
	if err := s.startJava(context.Background(), cfg, &log); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.stopLate() })
	return &log
}

// TestLateAttachExecMatched (task lh4): a JVM a pattern session adopts
// at its exec, after the session started, gets the agent once it is
// ready — tried again while it maps no libjvm.so yet and while it has no
// SIGQUIT handler yet — and is loaded once, the load reported.
func TestLateAttachExecMatched(t *testing.T) {
	fakeProcs(t, 71)
	agent, spool := agentFiles(t)
	if err := os.WriteFile(filepath.Join(spool, "71.ring"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l := newSeqLoader(map[uint32][]error{
		71: {javaattach.ErrNotJVM, javaattach.ErrNoQuitHandler, nil}})
	useLoader(t, l)
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s := patternSession(t, tr, c)
	log := startAgentSession(t, s, agent, spool)
	err := s.handle(execRecord(71, 30, "/jdk/bin/java", "/jdk/bin/java", "-cp", "w.jar",
		"iormesh.test.NoSuchRestartApp", "/d"))
	if err != nil {
		t.Fatal(err)
	}
	pollUntil(t, s, log, "agent loaded into pid 71;")
	s.stopLate()
	if n := l.count(71); n != 3 {
		t.Errorf("%d loads of pid 71, want 3 (not a JVM yet, starting, loaded)", n)
	}
}

// TestLateAttachTracedExec (task lh4): in a -pid session, a traced
// process that execs a JVM (a target's child here) gets the agent, as
// does a restarted port owner a -listen-port session adopts.
func TestLateAttachTracedExec(t *testing.T) {
	t.Run("child exec", func(t *testing.T) {
		fakeProcs(t, 10, 11)
		agent, spool := agentFiles(t)
		l := newSeqLoader(map[uint32][]error{11: {javaattach.ErrNoQuitHandler, nil}})
		useLoader(t, l)
		tr := newFakeTracer()
		c := testCorrelator(t, t.TempDir())
		defer func() { _ = c.Close() }()
		s, _ := pidSession(t, tr, c, 10)
		log := startAgentSession(t, s, agent, spool)
		rec := execRecord(11, 40, "/jdk/bin/java", "/jdk/bin/java", "-jar", "w.jar")
		rec.EventType = types.PROCESS_ARGV_EVENT
		if err := s.handle(rec); err != nil {
			t.Fatal(err)
		}
		pollUntil(t, s, log, "agent loaded into pid 11, but it wrote no ring")
		s.stopLate()
		if n := l.count(11); n != 2 {
			t.Errorf("%d loads of pid 11, want 2", n)
		}
	})
	t.Run("port owner", func(t *testing.T) {
		f := newFakePort(t)
		app := target.Owner{Exe: "/usr/bin/java", UID: 1000}
		f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
		agent, spool := agentFiles(t)
		l := newSeqLoader(nil)
		useLoader(t, l)
		tr := newFakeTracer()
		c := testCorrelator(t, t.TempDir())
		defer func() { _ = c.Close() }()
		s, _ := portSession(t, f, c, tr, time.Minute, 10)
		log := startAgentSession(t, s, agent, spool)
		f.live[10], f.holders = false, nil
		mustEnded(t, s, false, "owner gone")
		f.now = f.now.Add(2 * time.Second)
		f.live[22], f.owners[22], f.holders = true, app, []uint32{22}
		mustEnded(t, s, false, "restarted owner")
		pollUntil(t, s, log, "agent loaded into pid 22, but it wrote no ring")
	})
}

// syncProcs makes processAlive answer from a map the test may change
// while late attaches read it.
type syncProcs struct {
	mu   sync.Mutex
	live map[uint32]bool
}

func useSyncProcs(t *testing.T, pids ...uint32) *syncProcs {
	t.Helper()
	fakeProcs(t)
	p := &syncProcs{live: map[uint32]bool{}}
	for _, pid := range pids {
		p.live[pid] = true
	}
	processAlive = func(pid uint32, _ uint64) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.live[pid]
	}
	return p
}

func (p *syncProcs) exit(pid uint32) {
	p.mu.Lock()
	p.live[pid] = false
	p.mu.Unlock()
}

// TestLateAttachEndsNamedOnce (task lh4): a late attach ends for good —
// a refusal (-XX:+DisableAttachMechanism) after one try, a JVM still
// starting at the deadline, one that exits while starting — and each is
// named exactly once; a process that never maps libjvm.so is dropped
// silently once its window passed.
func TestLateAttachEndsNamedOnce(t *testing.T) {
	procs := useSyncProcs(t, 72, 73, 74, 75)
	agent, spool := agentFiles(t)
	l := newSeqLoader(map[uint32][]error{
		72: {javaattach.ErrAttachDisabled},
		73: {javaattach.ErrNotJVM},
		74: {javaattach.ErrNoQuitHandler},
		75: {javaattach.ErrNoQuitHandler},
	})
	useLoader(t, l)
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s := patternSession(t, tr, c)
	log := startAgentSession(t, s, agent, spool)
	s.late.every, s.late.notJVM, s.late.deadline = 5*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond
	for _, pid := range []uint32{72, 73, 74, 75} {
		s.late.exec(pid)
	}
	pollUntil(t, s, log, "pid 72: the JVM runs with")
	for l.count(75) < 2 {
		time.Sleep(time.Millisecond)
	}
	procs.exit(75)
	pollUntil(t, s, log, "pid 75: it exited before its JVM accepted the agent")
	pollUntil(t, s, log, "pid 74: its JVM did not accept the agent within 100ms")
	for deadline := time.Now().Add(5 * time.Second); s.late.busy() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	s.stopLate()
	for _, pid := range []string{"pid 72", "pid 74", "pid 75"} {
		if n := strings.Count(log.String(), pid+":"); n != 1 {
			t.Errorf("%s named %d times, want once:\n%s", pid, n, log.String())
		}
	}
	if strings.Contains(log.String(), "pid 73") {
		t.Errorf("a process that is no JVM was named:\n%s", log.String())
	}
	if n := l.count(72); n != 1 {
		t.Errorf("%d loads of the refusing JVM, want 1", n)
	}
	if n := l.count(73); n < 2 {
		t.Errorf("%d loads of the process without libjvm.so, want tries within its window", n)
	}
}

// ctxLoader answers ErrNoQuitHandler until the session ends, as a JVM
// that never finishes starting would.
type ctxLoader struct{}

func (ctxLoader) Load(context.Context, javaattach.Request) error { return javaattach.ErrNoQuitHandler }

// TestLateAttachStopRemovesStages (task lh4): a JVM in another mount
// namespace gets a stage, reused across its tries; when the session ends
// while it is still tried, the stage reaches the Java join and is
// removed, once.
func TestLateAttachStopRemovesStages(t *testing.T) {
	fakeProcs(t, 20)
	agent, spool := agentFiles(t)
	useLoader(t, ctxLoader{})
	stages := useStages(t, agent, map[uint32]string{20: "a"})
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s := patternSession(t, tr, c)
	startAgentSession(t, s, agent, spool)
	s.late.every = time.Millisecond
	s.late.exec(20)
	time.Sleep(50 * time.Millisecond)
	s.stopLate()
	if len(*stages) != 1 {
		t.Fatalf("%d stages made, want 1 reused across the tries", len(*stages))
	}
	if r := (*stages)[0].removed; r != 1 {
		t.Errorf("stage removed %d times, want once", r)
	}
	s.late.exec(21) // after the stop: nothing is tried any more
	if s.late.busy() {
		t.Error("a process was scheduled after the stop")
	}
}

// gateLoader blocks every load until the current gate opens, then
// refuses it, so the test decides when the pending attaches end.
type gateLoader struct {
	mu   sync.Mutex
	gate chan struct{}
}

func (g *gateLoader) Load(ctx context.Context, _ javaattach.Request) error {
	g.mu.Lock()
	gate := g.gate
	g.mu.Unlock()
	select {
	case <-gate:
	case <-ctx.Done():
	}
	return javaattach.ErrAttachDisabled
}

// arm makes the loads from now on wait for open.
func (g *gateLoader) arm() {
	g.mu.Lock()
	g.gate = make(chan struct{})
	g.mu.Unlock()
}

// open ends the loads waiting, and lets later ones through until arm.
func (g *gateLoader) open() {
	g.mu.Lock()
	close(g.gate)
	g.mu.Unlock()
}

// TestLateAttachOverflowNamedEachTime (task lh4 review): with the
// pending queue full, an exec gets no agent and is named; once the
// queue drained and fills again, the next dropped exec is named too —
// not dropped silently because an earlier overflow was reported.
func TestLateAttachOverflowNamedEachTime(t *testing.T) {
	var pids []uint32
	for i := range uint32(lateAttachPending + 1) {
		pids = append(pids, 1000+i, 2000+i)
	}
	fakeProcs(t, pids...)
	agent, spool := agentFiles(t)
	g := &gateLoader{}
	useLoader(t, g)
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s := patternSession(t, tr, c)
	log := startAgentSession(t, s, agent, spool)
	for _, base := range []uint32{1000, 2000} {
		g.arm()
		for i := range uint32(lateAttachPending + 1) {
			s.late.exec(base + i)
		}
		pollUntil(t, s, log, fmt.Sprintf("pid %d gets no agent", base+lateAttachPending))
		g.open()
		for deadline := time.Now().Add(5 * time.Second); s.late.busy() && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		if s.late.busy() {
			t.Fatal("the pending attaches did not end")
		}
	}
	s.stopLate()
	if n := strings.Count(log.String(), "gets no agent"); n != 2 {
		t.Errorf("%d overflow lines, want one per overflow:\n%s", n, log.String())
	}
}

// followLoader blocks the loads of pids from 1000 on (followed decoys)
// until open, and answers the others at once; it notes the pids loaded.
type followLoader struct {
	gate   chan struct{}
	mu     sync.Mutex
	loaded map[uint32]int
}

func (l *followLoader) Load(ctx context.Context, r javaattach.Request) error {
	if r.PID >= 1000 {
		select {
		case <-l.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	l.mu.Lock()
	l.loaded[r.PID]++
	l.mu.Unlock()
	return nil
}

func (l *followLoader) count(pid uint32) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loaded[pid]
}

// followAttach starts a session with -agent whose followed decoys, pids
// 1000 to 1000+n-1, are all being attached or waiting.
func followAttach(t *testing.T, n int) (*session, *followLoader, *bytes.Buffer) {
	t.Helper()
	agent, spool := agentFiles(t)
	l := &followLoader{gate: make(chan struct{}), loaded: map[uint32]int{}}
	useLoader(t, l)
	s, _ := pidSession(t, newFakeTracer(), testCorrelator(t, t.TempDir()))
	log := startAgentSession(t, s, agent, spool)
	for i := range uint32(n) {
		s.late.followed(1000+i, processStart(1000+i))
	}
	return s, l, log
}

// alivePIDs makes pids, and n decoys from 1000 on, live processes.
func alivePIDs(t *testing.T, n int, pids ...uint32) *syncProcs {
	t.Helper()
	for i := range uint32(n) {
		pids = append(pids, 1000+i)
	}
	return useSyncProcs(t, pids...)
}

// TestLateAttachFollowedBudget (review M8): followed JVMs, however many,
// do not delay an explicit one, which finds its handshakes and its place
// free; those that had to wait are attached later, each once.
func TestLateAttachFollowedBudget(t *testing.T) {
	const decoys = 2 * lateAttachPending
	alivePIDs(t, decoys, 10)
	s, l, log := followAttach(t, decoys)
	s.late.exec(10)
	pollUntil(t, s, log, "agent loaded into pid 10")
	close(l.gate)
	waitFor(t, "every followed JVM attached", func() bool { return !s.late.busy() })
	for i := range uint32(decoys) {
		if n := l.count(1000 + i); n != 1 {
			t.Fatalf("followed pid %d: %d loads, want 1", 1000+i, n)
		}
	}
}

// TestLateAttachFollowedOverflow: past the bound a followed JVM gets no
// agent, which is named once.
func TestLateAttachFollowedOverflow(t *testing.T) {
	const decoys = lateFollowedPending + lateFollowedWaiting + 5
	alivePIDs(t, decoys)
	s, _, log := followAttach(t, decoys)
	pollUntil(t, s, log, "followed processes wait for the agent already")
	if n := strings.Count(log.String(), "wait for the agent already"); n != 1 {
		t.Fatalf("the overflow is named %d times, want 1:\n%s", n, log.String())
	}
}

// TestLateAttachFollowedReusedPID: a followed JVM that exited while it
// waited, its pid reused since, is not attached: the process there now
// may be anyone's.
func TestLateAttachFollowedReusedPID(t *testing.T) {
	const decoys = lateFollowedPending + 1
	last := uint32(1000 + decoys - 1)
	alivePIDs(t, decoys)
	var mu sync.Mutex
	start := uint64(1)
	processIdentity = func(pid uint32) correlate.Identity {
		mu.Lock()
		defer mu.Unlock()
		if pid == last {
			return correlate.Identity{Comm: "x", StartNS: start}
		}
		return correlate.Identity{Comm: "x", StartNS: 1}
	}
	// Like the real check, and unlike alivePIDs', by start time.
	processAlive = func(pid uint32, at uint64) bool { return processStart(pid) == at }
	s, l, _ := followAttach(t, decoys)
	mu.Lock()
	start = 2
	mu.Unlock()
	close(l.gate)
	waitFor(t, "the attaches", func() bool { return !s.late.busy() })
	if n := l.count(last); n != 0 {
		t.Fatalf("the process that reused pid %d was loaded %d times", last, n)
	}
	if n := l.count(1000); n != 1 {
		t.Fatalf("%d loads of a followed JVM, want 1", n)
	}
}

// TestLateAttachPromoted: a followed JVM that becomes a target while it
// waits is attached as one, at once.
func TestLateAttachPromoted(t *testing.T) {
	const decoys = lateFollowedPending
	alivePIDs(t, decoys, 20)
	s, _, log := followAttach(t, decoys)
	s.late.followed(20, processStart(20))
	time.Sleep(20 * time.Millisecond)
	if strings.Contains(log.String(), "pid 20") {
		t.Fatal("the waiting JVM was attached before its turn")
	}
	s.late.promote(20)
	pollUntil(t, s, log, "agent loaded into pid 20")
}

// raceLoader counts each pid's loads and the most in flight at once.
// The first load of first — the start-time attach's — hands the record
// loop an exec record of first and answers startErr once a second load
// of first began or a grace period passed, so a late attach that
// overlaps it is seen.
type raceLoader struct {
	tr       *fakeTracer
	first    uint32
	startErr error
	// noExec sends no exec record: the start-time load just fails.
	noExec bool

	mu       sync.Mutex
	loads    map[uint32]int
	inFlight map[uint32]int
	maxIn    map[uint32]int
}

func (l *raceLoader) Load(_ context.Context, r javaattach.Request) error {
	l.mu.Lock()
	l.loads[r.PID]++
	n := l.loads[r.PID]
	l.inFlight[r.PID]++
	l.maxIn[r.PID] = max(l.maxIn[r.PID], l.inFlight[r.PID])
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.inFlight[r.PID]--
		l.mu.Unlock()
	}()
	if r.PID != l.first || n != 1 {
		return nil
	}
	if l.noExec {
		return l.startErr
	}
	rec := execRecord(l.first, 40, "/jdk/bin/java", "/jdk/bin/java", "-jar", "w.jar")
	rec.EventType = types.PROCESS_ARGV_EVENT
	l.tr.records <- []any{rec}
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline); {
		l.mu.Lock()
		second := l.loads[r.PID] > 1
		l.mu.Unlock()
		if second {
			break
		}
		time.Sleep(time.Millisecond)
	}
	return l.startErr
}

func (l *raceLoader) counts(pid uint32) (loads, maxIn int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads[pid], l.maxIn[pid]
}

// TestLateAttachSkipsStartTimeJVM (task 7l4): a JVM the session starts
// with that execs (or whose exec record arrives) while its start-time
// load is in flight is not tried by the late attacher at the same time
// — two attaches could each send a SIGQUIT, and the second prints a
// thread dump on the app's stdout. Loaded at start, it is not loaded
// again; one the start-time attach found no JVM yet (a wrapper that
// exec'd java) or with no SIGQUIT handler yet (a JVM still starting) is
// handed to the late attacher once that load ended — but only if it
// exec'd meanwhile, and one that refused is not tried again (task 9l4).
func TestLateAttachSkipsStartTimeJVM(t *testing.T) {
	cases := []struct {
		name      string
		startErr  error
		noExec    bool
		wantLoads int
	}{
		{"loaded at start", nil, false, 1},
		{"no JVM yet at start", javaattach.ErrNotJVM, false, 2},
		{"no SIGQUIT handler yet at start", javaattach.ErrNoQuitHandler, false, 2},
		{"refused at start", javaattach.ErrAttachDisabled, false, 1},
		{"no JVM at start, no exec", javaattach.ErrNotJVM, true, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeProcs(t, 10)
			agent, spool := agentFiles(t)
			tr := newFakeTracer()
			l := &raceLoader{tr: tr, first: 10, startErr: tc.startErr, noExec: tc.noExec,
				loads:    map[uint32]int{},
				inFlight: map[uint32]int{}, maxIn: map[uint32]int{}}
			useLoader(t, l)
			c := testCorrelator(t, t.TempDir())
			defer func() { _ = c.Close() }()
			s, _ := pidSession(t, tr, c, 10)
			log := startAgentSession(t, s, agent, spool)
			for deadline := time.Now().Add(5 * time.Second); s.late.busy() && time.Now().Before(deadline); {
				time.Sleep(time.Millisecond)
			}
			s.stopLate()
			loads, maxIn := l.counts(10)
			if maxIn != 1 {
				t.Errorf("%d loads of pid 10 in flight at once, want 1", maxIn)
			}
			if loads != tc.wantLoads {
				t.Errorf("%d loads of pid 10, want %d:\n%s", loads, tc.wantLoads, log.String())
			}
		})
	}
}

// hookLoader counts each pid's loads and answers each with hook, given
// the load's ctx, pid and number (1 for the first).
type hookLoader struct {
	hook  func(ctx context.Context, pid uint32, n int) error
	mu    sync.Mutex
	loads map[uint32]int
}

func (l *hookLoader) Load(ctx context.Context, r javaattach.Request) error {
	l.mu.Lock()
	l.loads[r.PID]++
	n := l.loads[r.PID]
	l.mu.Unlock()
	return l.hook(ctx, r.PID, n)
}

func (l *hookLoader) count(pid uint32) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads[pid]
}

// javaExec is the exec record of pid starting a JVM now (on the boot
// clock, as the BPF stamps it): an exec after a released pid's own load
// is a new image (task dl4).
func javaExec(pid uint32) []any {
	return []any{javaExecAt(pid, bootNow())}
}

// javaExecAt is the record of an exec of a JVM by pid at bootNS.
func javaExecAt(pid uint32, bootNS uint64) *types.ExecArgvEvent {
	rec := execRecord(pid, bootNS, "/jdk/bin/java", "/jdk/bin/java", "-jar", "w.jar")
	rec.EventType = types.PROCESS_ARGV_EVENT
	return rec
}

// heldExec reports whether the start-time attach's claim on pid noted an
// exec (lateAttacher.exec).
func heldExec(a *lateAttacher, pid uint32) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.held[pid].IsZero()
}

// waitIdle waits until s's late attacher tries no process.
func waitIdle(s *session) {
	for deadline := time.Now().Add(5 * time.Second); s.late.busy() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

// TestLateAttachHandOverKeepsExecTime (task dl4): a held pid handed over
// after its start-time load found no JVM gets its windows from the exec
// noted during that load, not from the hand-over. The load outlasts the
// notJVM window, so the late job's first try, which finds no JVM either,
// ends it: one late load, not a window's worth of them.
func TestLateAttachHandOverKeepsExecTime(t *testing.T) {
	fakeProcs(t, 10)
	agent, spool := agentFiles(t)
	tr := newFakeTracer()
	var s *session
	l := &hookLoader{loads: map[uint32]int{}}
	l.hook = func(_ context.Context, _ uint32, n int) error {
		if n != 1 {
			return javaattach.ErrNotJVM
		}
		// The late attacher runs, and starts no job before this load
		// ends (the go statement in schedule orders these writes).
		s.late.every, s.late.notJVM = 5*time.Millisecond, 100*time.Millisecond
		tr.records <- javaExec(10)
		for deadline := time.Now().Add(2 * time.Second); !heldExec(s.late, 10) && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond) // past notJVM since the exec
		return javaattach.ErrNotJVM
	}
	useLoader(t, l)
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s, _ = pidSession(t, tr, c, 10)
	log := startAgentSession(t, s, agent, spool)
	waitIdle(s)
	s.stopLate()
	if n := l.count(10); n != 2 {
		t.Errorf("%d loads of pid 10, want 2 (at start, one late try past its window):\n%s", n, log.String())
	}
}

// TestLateAttachLateExecRecord (task dl4): the exec record of an exec
// made before a held pid's own load ended may arrive only after that
// load released it. If the load may have sent a SIGQUIT (here: it timed
// out waiting for the socket), that image is left to it — a second try
// would send a second SIGQUIT, a thread dump on the app's stdout. An
// exec after the release, or of another process with the pid, is a new
// image and tried late.
func TestLateAttachLateExecRecord(t *testing.T) {
	timedOut := errors.New("no attach socket .java_pid10 after SIGQUIT: context deadline exceeded")
	cases := []struct {
		name      string
		after     bool   // the exec was made after the release
		start     uint64 // processStart of pid 10 at the record
		wantLoads int
	}{
		{"exec before the release", false, 1, 1},
		{"exec after the release", true, 1, 2},
		{"pid reused since the load", false, 2, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeProcs(t, 10)
			agent, spool := agentFiles(t)
			tr := newFakeTracer()
			l := &hookLoader{loads: map[uint32]int{}, hook: func(context.Context, uint32, int) error {
				return timedOut
			}}
			useLoader(t, l)
			c := testCorrelator(t, t.TempDir())
			defer func() { _ = c.Close() }()
			before := bootNow()
			s, _ := pidSession(t, tr, c, 10)
			log := startAgentSession(t, s, agent, spool)
			at := before
			if tc.after {
				at = bootNow()
			}
			processIdentity = func(uint32) correlate.Identity {
				return correlate.Identity{Comm: "x", StartNS: tc.start}
			}
			if err := s.handle(javaExecAt(10, at)); err != nil {
				t.Fatal(err)
			}
			waitIdle(s)
			s.stopLate()
			if n := l.count(10); n != tc.wantLoads {
				t.Errorf("%d loads of pid 10, want %d:\n%s", n, tc.wantLoads, log.String())
			}
		})
	}
}

// TestLateAttachAfterOwnLoad (task 9l4): a JVM the session starts with
// is released to the late attacher as soon as its own start-time load
// ends, not once every start-time load did. Pid 10 loads at once and
// then execs a new JVM while pid 20's load still runs: the new image
// gets the agent too — once, after pid 10's first load was done.
func TestLateAttachAfterOwnLoad(t *testing.T) {
	fakeProcs(t, 10, 20)
	agent, spool := agentFiles(t)
	tr := newFakeTracer()
	l := &hookLoader{loads: map[uint32]int{}}
	l.hook = func(_ context.Context, pid uint32, n int) error {
		if pid != 20 || n != 1 {
			return nil
		}
		// Pid 10's load is done; it execs while this one runs.
		tr.records <- javaExec(10)
		for deadline := time.Now().Add(2 * time.Second); l.count(10) < 2 && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		return nil
	}
	useLoader(t, l)
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s, _ := pidSession(t, tr, c, 10, 20)
	log := startAgentSession(t, s, agent, spool)
	for deadline := time.Now().Add(5 * time.Second); s.late.busy() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	s.stopLate()
	if n := l.count(10); n != 2 {
		t.Errorf("%d loads of pid 10, want 2 (at start, then its new image):\n%s", n, log.String())
	}
	if n := l.count(20); n != 1 {
		t.Errorf("%d loads of pid 20, want 1", n)
	}
}

// TestAbandonLoadsHandsNothingOver (task 9l4): when the record stream
// closes during a start-time load, the session gives its loads up; a
// held pid that exec'd and whose load then failed before any SIGQUIT is
// not handed to the late attacher — the session is ending.
func TestAbandonLoadsHandsNothingOver(t *testing.T) {
	fakeProcs(t, 10)
	agent, spool := agentFiles(t)
	tr := newFakeTracer()
	l := &hookLoader{loads: map[uint32]int{}, hook: func(ctx context.Context, _ uint32, n int) error {
		if n != 1 {
			return nil
		}
		tr.records <- javaExec(10)
		close(tr.records)
		<-ctx.Done()
		return javaattach.ErrNotJVM
	}}
	useLoader(t, l)
	c := testCorrelator(t, t.TempDir())
	defer func() { _ = c.Close() }()
	s, _ := pidSession(t, tr, c, 10)
	var log bytes.Buffer
	s.log = &log
	if err := s.startJava(context.Background(), runConfig{agent: agent, spool: spool}, &log); err == nil {
		t.Fatal("startJava succeeded on a closed record stream")
	}
	busy := s.late.busy()
	s.stopLate()
	if n := l.count(10); busy || n != 1 {
		t.Errorf("abandoned pid 10 handed over (busy %v, %d loads, want 1):\n%s", busy, n, log.String())
	}
}
