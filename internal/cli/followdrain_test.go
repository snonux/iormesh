package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// drainTest is a session that follows pid 20, whose target 10 has exited,
// in its final drain. Pid 10 has not ended until the test says so.
type drainTest struct {
	*followTest
	ended atomic.Bool
	done  chan string
}

// newDrain starts the drain. With marks, the fake tracer sends each mark
// asked for.
func newDrain(t *testing.T, marks bool) *drainTest {
	t.Helper()
	dt := &drainTest{followTest: newFollowTest(t, runConfig{}), done: make(chan string, 1)}
	dt.up(20)
	dt.reveal(10, 20)
	dt.wantAdded(20)
	dt.live[10] = false
	processEnded = func(pid uint32, _ uint64) bool { return pid == 10 && dt.ended.Load() }
	mustEnded(t, dt.s, true, "the target is exiting")
	// The end check's pass and mark (decision #57) came before the drain;
	// the tests count the drain's own.
	dt.tr.marks, dt.tr.order = 0, nil
	dt.tr.sendMarks = marks
	return dt
}

func (dt *drainTest) drain() {
	go func() {
		reason, err := drainQuiet(context.Background(), dt.s)
		if err != nil {
			reason += ": " + err.Error()
		}
		dt.done <- reason
	}()
}

// wantDone waits for the drain's end and returns its events.
func (dt *drainTest) wantDone(within time.Duration) []schema.Event {
	dt.t.Helper()
	select {
	case reason := <-dt.done:
		if reason != schema.EndTargetsExited {
			dt.t.Fatalf("drain ended as %q", reason)
		}
	case <-time.After(within):
		dt.t.Fatalf("the drain goes on after %v", within)
	}
	if err := dt.c.Close(); err != nil {
		dt.t.Fatal(err)
	}
	if strings.Contains(dt.log.String(), "complete") {
		dt.t.Errorf("stderr claims more than is known:\n%s", dt.log.String())
	}
	return readEvents(dt.t, dt.dir)
}

// wantCut is wantDone for a drain cut off with why on stderr.
func (dt *drainTest) wantCut(within time.Duration, why string) {
	dt.t.Helper()
	dt.wantDrop(within)
	dt.wantLog(1, "cut off")
	dt.wantLog(1, why)
}

// wantDrop waits for the drain's end and wants one drop event of a lost
// record.
func (dt *drainTest) wantDrop(within time.Duration) {
	dt.t.Helper()
	drops := 0
	for _, e := range dt.wantDone(within) {
		if e.Event == schema.KindDrop && e.Args.DropReason == nil && *e.Args.Lost == 1 {
			drops++
		}
	}
	if drops != 1 {
		dt.t.Errorf("%d drop events, want one", drops)
	}
}

// stream sends batches made by next until the test ends.
func (dt *drainTest) stream(next func() []any) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case dt.tr.records <- next():
				time.Sleep(quietFor / 20)
			}
		}
	}()
	dt.t.Cleanup(func() { close(stop); <-stopped })
}

// shortDrain sets the limits of the drain's parts.
func shortDrain(t *testing.T, own, rest time.Duration) {
	t.Helper()
	oldOwn, oldRest := followedDrainMax, followedRestMax
	followedDrainMax, followedRestMax = own, rest
	t.Cleanup(func() { followedDrainMax, followedRestMax = oldOwn, oldRest })
}

// openOf is an open by pid of path, one record pair.
func openOf(pid uint32, at uint64, path string) []any {
	enter := &types.OpenEvent{EventType: types.ENTER_OPEN_EVENT, TraceId: types.SYS_ENTER_OPENAT, Time: at, Pid: pid, Tid: pid}
	copy(enter.Filename[:], path)
	return []any{enter, &types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_OPENAT,
		Time: at + 1, Pid: pid, Tid: pid, Ret: 3}}
}

// closeOf is pid's socket closing on its own (FIN_WAIT2 to CLOSE).
func closeOf(pid uint32) []any { return []any{tcpRecord(pid, 5, tcpCloseRec, 40000, 8080)} }

// TestDrainWaitsForEnd (phase 2 review): a target that is exiting has not
// ended. A mark nobody asked for, and however long a quiet, do not end the
// drain. Only once the target has ended is a mark asked for, and its
// last records come before that one.
func TestDrainWaitsForEnd(t *testing.T) {
	dt := newDrain(t, true)
	dt.drain()
	dt.tr.records <- []any{bpf.DrainMark{}}
	select {
	case reason := <-dt.done:
		t.Fatalf("the drain ended as %q while the target was still exiting", reason)
	case <-time.After(3 * quietFor):
	}
	if n := dt.tr.markCount(); n != 0 {
		t.Fatalf("%d marks asked for before the target had ended", n)
	}
	dt.tr.records <- openOf(10, 600, "/tmp/last")
	dt.ended.Store(true)
	seen := kinds(dt.wantDone(5 * time.Second))
	if !strings.Contains(seen, schema.KindOpenat) || strings.Contains(seen, schema.KindDrop) {
		t.Fatalf("kinds %s, want the target's last open and no drop", seen)
	}
	if n := dt.tr.markCount(); n != 2 {
		t.Errorf("%d marks, want one behind the target's records and one behind the followed process's", n)
	}
}

// TestDrainSwitch (decision #53): at the drain one kernel switch stops
// every followed process, before the session asks for the mark that must
// come after their records. No entry is removed: not the followed
// process's, nor that of the child it forked meanwhile, whose fork record
// comes after the switch. Nothing new is followed. Targets' children stay.
func TestDrainSwitch(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(11, 20, 21, 30)
	ft.handle(forkOf(10, 11))
	ft.reveal(10, 20)
	if err := ft.s.beginDrain(); err != nil {
		t.Fatal(err)
	}
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	ft.reveal(10, 30)
	ft.handle(connectRecord(10, 7))
	ft.handle(acceptRecord(20, 7))
	if ft.tr.stops != 1 || !slices.Equal(ft.tr.order, []string{"stop", "mark"}) || len(ft.tr.removed) != 0 {
		t.Fatalf("%d switches, order %v, removed %v; want one switch, then one mark, and nothing removed",
			ft.tr.stops, ft.tr.order, ft.tr.removed)
	}
	ft.wantAdded(20)
}

// TestStopDrainSwitch (decision #53): the drain after a stop sets the
// switch too, once, before it handles the records in flight, and follows
// nothing new. A drain that a stop cut short in its first part sets it
// there; one that set it already does not set it again.
func TestStopDrainSwitch(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 30)
	ft.reveal(10, 20)
	ft.tr.records <- []any{forkOf(10, 11)}
	if err := drainStopped(ft.s); err != nil {
		t.Fatal(err)
	}
	ft.reveal(10, 30)
	if ft.tr.stops != 1 || ft.tr.marks != 0 || len(ft.tr.removed) != 0 {
		t.Fatalf("%d switches, %d marks, removed %v; want one switch, no mark, nothing removed",
			ft.tr.stops, ft.tr.marks, ft.tr.removed)
	}
	ft.wantAdded(20)
	if err := drainStopped(ft.s); err != nil {
		t.Fatal(err)
	}
	if ft.tr.stops != 1 {
		t.Fatalf("%d switches after a second drain, want one", ft.tr.stops)
	}
}

// TestStopDrainTakesNothingOn (decision #53): a pattern session's drain
// after a stop judges no exec: a matching one is not taken on, and no
// verdict is asked for. A session that does not follow sets no switch.
func TestStopDrainTakesNothingOn(t *testing.T) {
	fakeProcs(t)
	tr := newFakeTracer()
	s := patternSession(t, tr, testCorrelator(t, t.TempDir()))
	tr.records <- []any{execRecord(73, 50, "/jdk/bin/java", "/jdk/bin/java", "-cp", "w.jar",
		"iormesh.test.NoSuchRestartApp", "/d")}
	if err := drainStopped(s); err != nil {
		t.Fatal(err)
	}
	if len(tr.adopted) != 0 || len(tr.verdicts) != 0 || len(tr.ignored) != 0 || tr.stops != 0 {
		t.Fatalf("adopted %v, verdicts %v, dismissed %v, %d switches; want none of them",
			tr.adopted, tr.verdicts, tr.ignored, tr.stops)
	}
}

// TestStopDrainPromotesNothing (decision #53, review round 1 of nq4): once
// a drain has begun, no followed process becomes a target. A matching
// exec of the followed 20 neither makes it a target in the session nor
// moves it; and, 20 promoted before the drain, the activation record of
// its followed child 21 that comes during the drain moves nothing. After
// the switch, a move's word could only stop the followed one's records,
// and children forked between the switch and the word would have none.
func TestStopDrainPromotesNothing(t *testing.T) {
	const pattern = "*iormesh.test.NoSuchRestartApp*"
	ft := patternFollowTest(t, pattern, 20)
	ft.tr.records <- []any{matchedExec()}
	if err := drainStopped(ft.s); err != nil {
		t.Fatal(err)
	}
	ft.wantPromoted()
	ft.wantHop(20, 1)

	ft = patternFollowTest(t, pattern, 20, 21)
	ft.handle(matchedExec())
	ft.wantPromoted(promotion{20, startTick + 3})
	ft.tr.records <- []any{actLinked(21, startTick+5, 20, startTick+3)}
	if err := drainStopped(ft.s); err != nil {
		t.Fatal(err)
	}
	ft.wantPromoted(promotion{20, startTick + 3})
}

// TestQuietDrainPromotesNothing is TestStopDrainPromotesNothing for the
// drain after the targets exited (drainQuiet, decision #53, task qs4).
// The kernel raised the followed 20 to a target before the drain, so the
// session moved nothing then. The activation record of 20's followed child
// 21, which the session learns of only in the drain, makes 21 a target in
// the session (hop 0, #52), but moves nothing: 21 stays followed in the
// kernel, and the switch stops it. 20, now a target, runs on, so the
// drain's first part is cut off after followedDrainMax, shortened to
// 2*quietFor (shortDrain): "a target has not ended yet". A pattern session
// never takes this drain, so a matching exec is not tried here.
func TestQuietDrainPromotesNothing(t *testing.T) {
	shortDrain(t, 2*quietFor, quietFor)
	ft := newFollowTest(t, runConfig{})
	ft.starts[20], ft.starts[21] = startTick, startTick
	ft.up(20, 21)
	ft.reveal(10, 20)
	ft.handle(actAt(20, startTick+3, startTick+4, types.ClassTarget))
	ft.wantHop(20, 0)
	ft.wantPromoted()
	ft.live[10] = false
	ft.tr.sendMarks = true
	ft.tr.records <- []any{actLinked(21, startTick+5, 20, startTick+3)}
	if reason, err := drainQuiet(context.Background(), ft.s); reason != schema.EndTargetsExited || err != nil {
		t.Fatalf("drain ended as %q, %v; want %q", reason, err, schema.EndTargetsExited)
	}
	ft.wantHop(21, 0)
	ft.wantPromoted()
}

// TestDrainSwitchFails (decision #53): a switch or barrier that fails may
// leave the followed processes traced, so their records may come after
// the mark and be lost at the end. The drain still goes on to its mark
// and its last part, and says so once: one drop event, and one line with
// the error.
func TestDrainSwitchFails(t *testing.T) {
	dt := newDrain(t, true)
	dt.tr.stopErr = errors.New("no grace period")
	dt.ended.Store(true)
	dt.drain()
	// Its own line, not a cut-off after 0 s (task wq4).
	dt.wantDrop(5 * time.Second)
	dt.wantLog(0, "cut off")
	dt.wantLog(1, "iormesh: the followed processes could not be stopped exactly (no grace period), "+
		"so records of followed processes may be missing")
	dt.wantLog(1, "no grace period")
	if n := dt.tr.markCount(); n != 2 {
		t.Errorf("%d marks, want one behind the target's records and one after the failed switch", n)
	}
}

// TestDrainGivesUp: a target that never ends, and a mark that never
// comes, end the wait after followedDrainMax as possible loss: a drop
// event and what may be missing on stderr, once.
func TestDrainGivesUp(t *testing.T) {
	shortDrain(t, 2*quietFor, followedRestMax)
	dt := newDrain(t, true)
	dt.drain()
	dt.wantCut(5*time.Second, "a target has not ended yet, so records of the targets may be missing")

	dt = newDrain(t, false)
	dt.ended.Store(true)
	dt.stream(func() []any { return openOf(20, 600, "/tmp/busy") })
	dt.drain()
	// Cut off twice: the targets' mark, then the followed process's.
	dt.wantDone(5 * time.Second)
	dt.wantLog(1, "not all records were read, so records of the targets may be missing")
	dt.wantLog(1, "so some records of followed processes")
}

// TestDrainSockets (phase 2 review): the sockets of a followed process
// that go on closing do not hold the drain up; a target's do, for
// followedRestMax, and what may be missing then is said.
func TestDrainSockets(t *testing.T) {
	shortDrain(t, time.Minute, 4*quietFor)
	dt := newDrain(t, true)
	dt.ended.Store(true)
	dt.stream(func() []any { return closeOf(20) })
	dt.drain()
	if seen := kinds(dt.wantDone(time.Minute)); strings.Contains(seen, schema.KindDrop) {
		t.Fatalf("kinds %s, want no drop", seen)
	}
	dt.wantLog(0, "cut off")

	dt = newDrain(t, true)
	dt.ended.Store(true)
	dt.stream(func() []any { return closeOf(10) })
	dt.drain()
	dt.wantCut(time.Minute, "sockets of the targets still changed state")
}

// TestDrainRevealsTarget: the last target has exited, but the fork record
// of its running child is still queued. The session is not done: the
// child is traced on, and only its own end ends the session. Its records
// may come after a mark asked for before it was known, so another is
// asked for. The end check's marks (decision #57) come at once and are
// not counted.
func TestDrainRevealsTarget(t *testing.T) {
	for _, gone := range []bool{false, true} {
		ft := newFollowTest(t, runConfig{})
		checkMarks := 0
		done := func(want bool, why string) {
			t.Helper()
			got, err := ft.s.finished()
			for err == nil && !got && checking(ft.s) && ft.s.marks.asked > ft.s.marks.came {
				checkMarks++
				if err = ft.s.handle(bpf.DrainMark{}); err == nil {
					got, err = ft.s.finished()
				}
			}
			if got != want || err != nil {
				t.Fatalf("gone %v, %s: finished() = %v, %v, want %v", gone, why, got, err, want)
			}
		}
		ft.live[10] = false
		done(false, "no mark yet")
		if n := ft.tr.marks - checkMarks; n != 1 {
			t.Fatalf("%d marks of the drain, want one", n)
		}
		ft.lateFork(10, 11, types.ClassTarget, gone)
		ft.handle(bpf.DrainMark{})
		done(false, "a mark from before the child was known")
		want := 2
		if !gone {
			ft.live[11] = false
			done(false, "the child has ended, no mark since")
			// The end check's second look let the past child's own mark
			// (checkPast) be asked first; the drain asks its own after it.
			ft.handle(bpf.DrainMark{})
			done(false, "the child's mark came, the drain's is asked now")
			want = 3
		}
		ft.handle(bpf.DrainMark{})
		done(true, "the mark asked for since has come")
		if n := ft.tr.marks - checkMarks; n != want {
			t.Errorf("gone %v: %d marks of the drain asked for, want %d", gone, n, want)
		}
	}
}

// TestFinalClosingSockets: a session that follows says how many sockets
// were still closing at its end, for which the trace has no close. An
// open one, or one only the other end closed, is none. Without following
// nothing more is said than before.
func TestFinalClosingSockets(t *testing.T) {
	const established, finWait2, closeWait, lastAck = 1, 5, 8, 9
	for _, follows := range []bool{true, false} {
		tr := newFakeTracer()
		for i, state := range []int32{established, finWait2, closeWait, lastAck} {
			tr.finals = append(tr.finals, tcpRecord(10, types.TCP_STATE_FINAL, state, 40000+uint32(i), 8080))
		}
		var stderr strings.Builder
		if err := finalSockets(tr, testCorrelator(t, t.TempDir()), follows, &stderr); err != nil {
			t.Fatal(err)
		}
		want := ""
		if follows {
			want = "iormesh: 2 TCP sockets were still closing at the end; " +
				"the trace has their state then, but not their close\n"
		}
		if stderr.String() != want {
			t.Errorf("follows %v: stderr %q, want %q", follows, stderr.String(), want)
		}
	}
}

// TestDrainUnfollowed: without following, the drain asks for no mark,
// sets no switch (decision #53), removes nothing, never asks whether the
// target has ended and ends on quiet alone, as before. Any batch breaks
// the quiet.
func TestDrainUnfollowed(t *testing.T) {
	fakeProcs(t, 10)
	orig := processEnded
	t.Cleanup(func() { processEnded = orig })
	processEnded = func(uint32, uint64) bool { t.Error("asked whether a target has ended"); return false }
	tr := newFakeTracer()
	s, _ := pidSession(t, tr, testCorrelator(t, t.TempDir()), 10)
	if !s.keepsDraining(nil) {
		t.Fatal("an empty batch does not break the quiet")
	}
	began := time.Now()
	reason, err := drainQuiet(context.Background(), s)
	if reason != schema.EndTargetsExited || err != nil {
		t.Fatalf("drainQuiet = %q, %v", reason, err)
	}
	took := time.Since(began)
	if tr.marks != 0 || tr.stops != 0 || len(tr.removed) != 0 || took < quietFor || took > 10*quietFor {
		t.Fatalf("%d marks, %d switches, removed %v, took %v; want only the quiet",
			tr.marks, tr.stops, tr.removed, took)
	}
}
