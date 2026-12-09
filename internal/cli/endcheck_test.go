package cli

// Decision #57: before a PID or port session ends, it runs the activation
// pass, asks for a mark and, once the mark has come and nothing runs, checks
// the kernel's maps for words it cannot place. The fakes have no kernel:
// each test hands the session the records the pass would make, and the mark,
// itself. /proc starts are startTick, the tick of the exact starts here.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// endedNow calls ended once, without handing the session a mark, and fails
// the test on an error or the wrong verdict.
func endedNow(t *testing.T, s *session, want bool, why string) {
	t.Helper()
	got, err := s.ended()
	if err != nil || got != want {
		t.Fatalf("%s: ended() = %v, %v; want %v", why, got, err, want)
	}
}

// targetWord is a word of target_map.
func targetWord(pid uint32, traced bool, at uint64) bpf.Word {
	w := bpf.Word{Pid: pid, Class: types.ClassTarget, State: 1, Time: at}
	if traced {
		w.State = 2
	}
	return w
}

// checkTest is a PID session over 10 that does not follow, whose target has
// exited, with stderr kept.
func checkTest(t *testing.T) (*orderTest, *strings.Builder) {
	t.Helper()
	ot := newOrderTest(t, false)
	var log strings.Builder
	ot.s.log = &log
	ot.live[10] = false
	ot.handle(exitOf(10))
	return ot, &log
}

// wantChecks checks how many passes and marks the session asked for.
func (ot *orderTest) wantChecks(passes, marks int) {
	ot.t.Helper()
	if ot.tr.fullPasses != passes || ot.tr.markCount() != marks {
		ot.t.Fatalf("%d activation passes and %d marks; want %d and %d", ot.tr.fullPasses, ot.tr.markCount(),
			passes, marks)
	}
}

// TestEndCheckFindsLostForkChild: 10's child 31 lost its fork record and
// made no record. When 10 has exited, the session runs the pass and asks
// for a mark before it ends: 31's activation record comes before the mark,
// and the session goes on while 31 runs, then checks again. Before #57 a
// PID session ended at once, with no pass.
func TestEndCheckFindsLostForkChild(t *testing.T) {
	ot, log := checkTest(t)
	ot.starts[31], ot.live[31] = startTick, true
	endedNow(t, ot.s, false, "the pass and the mark first")
	ot.wantChecks(1, 1)
	ot.handle(actAt(31, startTick+2, startTick+3, types.ClassTarget), bpf.DrainMark{})
	endedNow(t, ot.s, false, "31, a target's child whose fork record was lost, runs")
	ot.live[31] = false
	endedNow(t, ot.s, false, "a new check")
	ot.wantChecks(2, 2)
	ot.handle(bpf.DrainMark{})
	endedNow(t, ot.s, true, "nothing runs")
	if !strings.Contains(log.String(), "pid 31") {
		t.Errorf("stderr does not name 31:\n%s", log.String())
	}
	if text := ot.s.activationText(); !strings.Contains(text, "targets found without their fork record 1") {
		t.Errorf("summary %q does not count 31", text)
	}
}

// TestEndCheckWaitsForMark: the check's verdict waits for its mark, and
// asks for no second pass meanwhile.
func TestEndCheckWaitsForMark(t *testing.T) {
	ot, _ := checkTest(t)
	endedNow(t, ot.s, false, "the pass and the mark first")
	endedNow(t, ot.s, false, "the mark has not come")
	ot.wantChecks(1, 1)
	ot.handle(bpf.DrainMark{})
	endedNow(t, ot.s, true, "the mark came, nothing runs, no unknown word")
}

// TestEndCheckRetriesUnknown: after the mark, target_map still has an
// UNANN word of 31, which runs and started before the word's bound, but
// whose activation record never came (a full ring at each pass). The check
// tries three rounds, then names 31 once, counts it and ends: inexact
// evidence never keeps the session open.
func TestEndCheckRetriesUnknown(t *testing.T) {
	ot, log := checkTest(t)
	ot.starts[31], ot.live[31] = startTick, true
	ot.tr.words = []bpf.Word{targetWord(31, false, startTick+50)}
	for round := 1; round <= 3; round++ {
		endedNow(t, ot.s, false, "a round of the check")
		ot.wantChecks(round, round)
		ot.handle(bpf.DrainMark{})
	}
	endedNow(t, ot.s, true, "three rounds without 31's record")
	if n := strings.Count(log.String(), "pid 31"); n != 1 {
		t.Errorf("stderr names 31 %d times, want once:\n%s", n, log.String())
	}
	if text := ot.s.activationText(); !strings.Contains(text, "targets not known at the end 1") {
		t.Errorf("summary %q does not count 31", text)
	}
}

// TestEndCheckNeverKeepsOpen: words the session cannot place but that are
// no unknown target: a stale TRACED word of a pid whose process started
// later, an UNANN word of a stranger that started after its bound, and a
// TRACED word of a pid without a process. One round, then the end; nothing
// named or counted.
func TestEndCheckNeverKeepsOpen(t *testing.T) {
	ot, log := checkTest(t)
	ot.starts[32], ot.live[32] = 2*startTick, true
	ot.starts[33], ot.live[33] = 2*startTick, true
	ot.tr.words = []bpf.Word{targetWord(32, true, startTick+3), targetWord(33, false, startTick+5),
		targetWord(34, true, startTick+7)}
	endedNow(t, ot.s, false, "the pass and the mark first")
	ot.handle(bpf.DrainMark{})
	endedNow(t, ot.s, true, "no unknown target")
	ot.wantChecks(1, 1)
	if strings.Contains(log.String(), "pid 3") {
		t.Errorf("stderr names a process:\n%s", log.String())
	}
	if text := ot.s.activationText(); strings.Contains(text, "not known") {
		t.Errorf("summary %q counts a process", text)
	}
}

// checkClock puts the end check on a clock that only the returned function
// moves, so a test of the check's bound (followedDrainMax) waits for
// nothing and no load on the host moves it: with the real clock and a 1 ms
// bound, the first step itself took longer than the bound on a busy host,
// and said the end where the test wanted the wait (task 9v4).
func checkClock(t *testing.T) (advance func(time.Duration)) {
	t.Helper()
	orig, at := endCheckNow, time.Unix(1000, 0)
	endCheckNow = func() time.Time { return at }
	t.Cleanup(func() { endCheckNow = orig })
	return func(d time.Duration) { at = at.Add(d) }
}

// TestEndCheckMarkCutOff: a mark that does not come within the drain's
// bound ends the wait as a cut-off, said on stderr; until the bound is
// reached the check waits.
func TestEndCheckMarkCutOff(t *testing.T) {
	advance := checkClock(t)
	ot, log := checkTest(t)
	endedNow(t, ot.s, false, "the pass and the mark first")
	advance(followedDrainMax - time.Nanosecond)
	endedNow(t, ot.s, false, "the bound is not reached")
	if strings.Contains(log.String(), "cut off") {
		t.Fatalf("stderr says a cut-off before the bound:\n%s", log.String())
	}
	advance(time.Nanosecond)
	endedNow(t, ot.s, true, "no mark within the bound")
	if !strings.Contains(log.String(), "cut off") {
		t.Errorf("stderr does not say the wait was cut off:\n%s", log.String())
	}
}

// unsureTest is a port session that follows: the followed 20 forks 21,
// then becomes the port's new owner, so 21 is a target in the session, but
// target_map has no room for its move and the kernel follows it. 21
// refuses a target word and makes no record after that: it waits for its
// pid's next record (unsure). 20 exits too.
func unsureTest(t *testing.T) *followTest {
	t.Helper()
	ft := newFollowPortTest(t)
	ft.starts[20], ft.starts[21] = startTick, startTick
	ft.up(21)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	ft.tr.full = map[uint32]bool{21: true}
	ft.handle(classed(types.ClassFollowed, forkAt(20, 21, startTick+10)))
	ft.live[10], ft.holders = false, nil
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, false, "within the grace")
	ft.now = ft.now.Add(2 * time.Second)
	ft.holders = []uint32{20}
	mustEnded(t, ft.s, false, "the followed process owns the port")
	ft.wantHop(21, 0)
	ft.handle(refusalAt(21, startTick+5, startTick+2, types.ClassTarget))
	if ft.s.live[21] != startTick {
		t.Fatalf("21 is live since %d after the refusal; want %d, waiting for its next record", ft.s.live[21], startTick)
	}
	ft.holders, ft.live[20] = nil, false
	ft.handle(exitAt(20, 3*startTick))
	return ft
}

// TestUnsureLeavesWithoutWord: when only 21 is left, the check finds no
// target word 21 passes, so 21 leaves the live set. Before #57 it kept the
// session open until it exited.
func TestUnsureLeavesWithoutWord(t *testing.T) {
	ft := unsureTest(t)
	passes := ft.tr.fullPasses
	endedNow(t, ft.s, false, "the pass and the mark first")
	if ft.tr.fullPasses != passes+1 {
		t.Fatalf("%d activation passes, want %d", ft.tr.fullPasses, passes+1)
	}
	ft.handle(bpf.DrainMark{})
	endedNow(t, ft.s, false, "within the grace")
	if _, ok := ft.s.live[21]; ok {
		t.Errorf("21, which passes no target word, is still live")
	}
}

// TestUnsureKeptWithWord: as TestUnsureLeavesWithoutWord, but target_map
// has a word 21 passes (it was taken on again): 21 stays live.
func TestUnsureKeptWithWord(t *testing.T) {
	ft := unsureTest(t)
	ft.tr.words = []bpf.Word{targetWord(21, false, startTick+90)}
	endedNow(t, ft.s, false, "the pass and the mark first")
	ft.handle(bpf.DrainMark{})
	endedNow(t, ft.s, false, "21 passes its new target word")
	if ft.s.live[21] != startTick {
		t.Errorf("21 left the live set")
	}
}

// TestEndCheckAgainAfterNewTarget: a port session's check has said the end,
// and the grace runs. A target the session did not know joins at its
// activation record and exits before the session looks again: its own lost
// children need a check of their own, so the next look runs a new pass.
func TestEndCheckAgainAfterNewTarget(t *testing.T) {
	f := newFakePort(t)
	f.live[10], f.holders = true, []uint32{10}
	f.owners[10] = target.Owner{Exe: "/usr/bin/app", UID: 1000}
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	s, _ := portSession(t, f, c, tr, time.Minute, 10)
	f.live[10], f.holders = false, nil
	mustEnded(t, s, false, "within the grace")
	f.starts[31], f.live[31] = startTick, true
	if err := s.handle(actAt(31, startTick+2, startTick+3, types.ClassTarget)); err != nil {
		t.Fatal(err)
	}
	f.live[31] = false
	if err := s.handle(exitAt(31, startTick+9)); err != nil {
		t.Fatal(err)
	}
	mustEnded(t, s, false, "within the grace")
	if tr.fullPasses != 2 {
		t.Fatalf("%d activation passes, want 2: one more after 31", tr.fullPasses)
	}
	_ = c.Close()
}

// TestEndCheckIgnoresFollowedForks: a followed process that forks without
// pause while the check waits for its mark does not begin the check again:
// a followed child keeps no session going. When every new live process
// began it afresh, TestFollowLocalDrainSwitch's session never ended.
func TestEndCheckIgnoresFollowedForks(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.starts[20], ft.starts[21], ft.starts[22] = startTick, startTick, startTick
	ft.up(20, 21, 22)
	ft.reveal(10, 20)
	ft.live[10] = false
	ft.handle(exitOf(10))
	endedNow(t, ft.s, false, "the pass and the mark first")
	ft.handle(classed(types.ClassFollowed, forkAt(20, 21, startTick+10)))
	ft.handle(classed(types.ClassFollowed, forkAt(20, 22, startTick+11)))
	ft.handle(bpf.DrainMark{})
	endedNow(t, ft.s, true, "only followed processes run")
	if ft.tr.fullPasses != 1 {
		t.Errorf("%d activation passes, want 1", ft.tr.fullPasses)
	}
}

// TestEndCheckSharesMark: another mark is on its way when the check runs
// its pass (in a session that follows, checkPast asks one for each ended
// past process, every tick while a busy followed server's children end).
// The next mark anybody asks after the pass is behind the pass's records,
// so the check takes it as its own and does not run a new pass. When the
// check had to ask its own and found one on its way, it began again at the
// next step, and lost to checkPast every tick: TestFollowLocalDrainSwitch
// never ended.
func TestEndCheckSharesMark(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.live[10] = false
	ft.handle(exitOf(10))
	if _, err := ft.s.askMark(); err != nil { // asked before the check
		t.Fatal(err)
	}
	endedNow(t, ft.s, false, "the pass, and a mark on its way")
	// The one asked before the pass comes; checkPast asks another, after it.
	ft.handle(bpf.DrainMark{})
	if _, err := ft.s.askMark(); err != nil {
		t.Fatal(err)
	}
	endedNow(t, ft.s, false, "the mark asked before the pass is not the check's")
	ft.handle(bpf.DrainMark{})
	endedNow(t, ft.s, true, "a mark asked after the pass came")
	if ft.tr.fullPasses != 1 || ft.tr.markCount() != 2 {
		t.Errorf("%d activation passes and %d marks, want 1 and 2", ft.tr.fullPasses, ft.tr.markCount())
	}
}

// TestEndCheckBoundWithoutMark: the 30 s bound holds also while the check
// could not ask a mark at all (one always on its way).
func TestEndCheckBoundWithoutMark(t *testing.T) {
	advance := checkClock(t)
	ft := newFollowTest(t, runConfig{})
	ft.live[10] = false
	ft.handle(exitOf(10))
	if _, err := ft.s.askMark(); err != nil {
		t.Fatal(err)
	}
	endedNow(t, ft.s, false, "the pass, and a mark on its way")
	advance(followedDrainMax - time.Nanosecond)
	endedNow(t, ft.s, false, "the bound is not reached")
	advance(time.Nanosecond)
	endedNow(t, ft.s, true, "no mark within the bound")
	ft.wantLog(1, "the end check was cut off after 30s: its mark did not come")
}

// TestFinishNamesUnknown: at a session's end, however it ended (a stop
// here), finish reads the maps once more before the tracer closes: a
// running process with a target word the session does not know is named
// and counted, one with a followed word counted, and a known one neither.
func TestFinishNamesUnknown(t *testing.T) {
	ot := newOrderTest(t, false)
	ot.starts[30] = startTick
	ot.starts[31], ot.live[31] = startTick, true
	ot.starts[32], ot.live[32] = startTick, true
	ot.handle(actAt(30, startTick+1, startTick+2, types.ClassTarget)) // known
	ot.tr.words = []bpf.Word{targetWord(30, true, startTick+1), targetWord(31, true, startTick+4),
		{Pid: 32, Class: types.ClassFollowed, State: 2, Time: startTick + 6}}
	var stderr strings.Builder
	ot.s.log = &stderr
	if err := finish(runConfig{}, ot.tr, ot.c, outputs{activation: ot.s.activationText}, "stop", &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pid 31 is in the kernel's targets (traced)", "targets not known at the end 1",
		"followed processes not known at the end 1"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr.String())
		}
	}
	if strings.Contains(stderr.String(), "pid 30 is") || strings.Contains(stderr.String(), "pid 32 is") {
		t.Errorf("stderr names a known or a followed process:\n%s", stderr.String())
	}
}

// TestUnsureKeptOnFailedRead: as TestUnsureLeavesWithoutWord, but the read
// of the maps fails: a failed read decides nothing, so 21 stays live. When
// the failed read was taken for maps without a word, 21 left the live set
// (review round 1 of task pq4).
func TestUnsureKeptOnFailedRead(t *testing.T) {
	ft := unsureTest(t)
	ft.tr.wordsErr = errors.New("map gone")
	endedNow(t, ft.s, false, "the pass and the mark first")
	ft.handle(bpf.DrainMark{})
	endedNow(t, ft.s, false, "the maps could not be read")
	if ft.s.live[21] != startTick {
		t.Errorf("21 left the live set on a failed read of the maps")
	}
	ft.wantLog(1, "the end check could not read the kernel's maps")
}

// TestUnknownWordsAskNoProcForKnown: a TRACED word whose exact start's
// tick is the session's live process of the pid is placed without a look
// at /proc, so a pattern session's many targets cost no /proc read at the
// end (review round 1 of task pq4). An UNANN word of that pid still gets
// the look (review round 2, TestUnknownWordsStaleLive).
func TestUnknownWordsAskNoProcForKnown(t *testing.T) {
	ot := newOrderTest(t, false)
	ot.starts[10], ot.s.live[10] = startTick, startTick
	orig := processIdentity
	defer func() { processIdentity = orig }()
	asked := 0
	processIdentity = func(pid uint32) correlate.Identity { asked++; return orig(pid) }
	targets, _ := ot.s.unknownWords([]bpf.Word{targetWord(10, true, startTick+3)})
	if len(targets) != 0 || asked != 0 {
		t.Errorf("TRACED: unknown %v, /proc asked %d times; want none and 0", targets, asked)
	}
	targets, _ = ot.s.unknownWords([]bpf.Word{targetWord(10, false, startTick+5)})
	if len(targets) != 0 || asked != 1 {
		t.Errorf("UNANN: unknown %v, /proc asked %d times; want none and 1", targets, asked)
	}
}

// TestUnknownWordsStaleLive: the live set still has pid 10's earlier
// process (its exit record lost), and a later process has the pid, with an
// UNANN word whose bound is after the stale start. The live entry must not
// place the word: only /proc tells the later process, a lost fork's child,
// from it (review round 2 of task pq4).
func TestUnknownWordsStaleLive(t *testing.T) {
	ot := newOrderTest(t, false)
	later := ot.s.live[10] + 50*startTick
	ot.starts[10] = later
	targets, _ := ot.s.unknownWords([]bpf.Word{targetWord(10, false, later+5)})
	if len(targets) != 1 || targets[0].Pid != 10 {
		t.Errorf("unknown %v; want pid 10's later process", targets)
	}
}

// TestPortEndCheckNoFollow: a port session that does not follow runs the
// check too when its last owner is gone (before #57 only one that followed
// ran a pass, #52).
func TestPortEndCheckNoFollow(t *testing.T) {
	f := newFakePort(t)
	f.live[10], f.holders = true, []uint32{10}
	tr := newFakeTracer()
	c := testCorrelator(t, t.TempDir())
	s, _ := portSession(t, f, c, tr, time.Minute, 10)
	f.live[10], f.holders = false, nil
	endedNow(t, s, false, "the pass and the mark first")
	if tr.fullPasses != 1 || tr.markCount() != 1 {
		t.Fatalf("%d passes and %d marks; want 1 and 1", tr.fullPasses, tr.markCount())
	}
	_ = c.Close()
}
