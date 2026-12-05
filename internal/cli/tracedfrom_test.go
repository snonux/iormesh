package cli

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// The tests of where a session takes each process's tracing start, which
// the Java join compares the agent's records with (task yr4): an HTTP or
// DNS record that completed before it gets no event.

// startLog records, in one order, the starts the session passes to the
// join ("from pid start mono") and the attach events that reach the join
// ("attach pid"): a start must come before its process's attach event,
// with which the join accepts the process's ring.
type startLog struct {
	lines []string
}

func (l *startLog) Event(ev *schema.Event) error {
	if ev.Event == schema.KindAttach {
		l.lines = append(l.lines, fmt.Sprintf("attach %d", ev.PID))
	}
	return nil
}

func (l *startLog) Close() error { return nil }

// from is the javaOutput's hook to the join's TracedFrom.
func (l *startLog) from(pid uint32, start, mono uint64) {
	l.lines = append(l.lines, fmt.Sprintf("from %d %d %d", pid, start, mono))
}

// logCorrelator is a correlator whose events go to log.
func logCorrelator(t *testing.T, log *startLog) *correlate.Correlator {
	t.Helper()
	return correlate.New(correlate.Config{Host: correlate.Host{ID: "h", Project: "p"},
		Sink: log, ProcInfo: func(uint32) (string, uint64) { return "x", 1 }})
}

// fakeMono makes monoNow return *now, and monoOffset off (or err).
func fakeMono(t *testing.T, now *uint64, off int64, err error) {
	t.Helper()
	origNow, origOff := monoNow, monoOffset
	monoNow = func() uint64 { return *now }
	monoOffset = func() (int64, error) { return off, err }
	t.Cleanup(func() { monoNow, monoOffset = origNow, origOff })
}

// childRecord is the fork record of pid, a new process of parent, at boot
// time at.
func childRecord(pid, parent uint32, at uint64) *types.TaskNewtaskEvent {
	return &types.TaskNewtaskEvent{EventType: types.TASK_NEWTASK_EVENT, Time: at, Pid: pid,
		Tid: pid, CreatorPid: parent}
}

// closeLog flushes the correlator, so every attach event reached the log.
func closeLog(t *testing.T, c *correlate.Correlator, l *startLog) []string {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return l.lines
}

// TestTracingFromStartTargets: a -pid session's targets are traced from
// the moment the tracer had attached everything (bpf.Tracer.TracingFrom),
// not from the session's later attach events.
func TestTracingFromStartTargets(t *testing.T) {
	fakeProcs(t, 10, 11)
	processIdentity = func(uint32) correlate.Identity { return correlate.Identity{Comm: "java", StartNS: 500} }
	now := uint64(9000) // later than the tracer's start: must not be used
	fakeMono(t, &now, 0, nil)
	log := &startLog{}
	c := logCorrelator(t, log)
	tr := newFakeTracer()
	tr.tracingFrom = 4000
	cfg := runConfig{spec: target.Spec{PIDs: []uint32{10, 11}}, project: "p", duration: time.Hour}
	s := newSession(tr, c, cfg)
	s.java = &javaOutput{from: log.from}
	if err := s.start([]uint32{10, 11}); err != nil {
		t.Fatal(err)
	}
	want := []string{"from 10 500 4000", "attach 10", "from 11 500 4000", "attach 11"}
	if got := closeLog(t, c, log); !slices.Equal(got, want) {
		t.Fatalf("starts and attaches %q, want %q", got, want)
	}
}

// TestTracingFromRunningAdoption: a running process the session takes on
// later (a pattern's start scan, a port's new owner) is traced from just
// after its insert into target_map, before its attach event; one that
// exited before the insert's re-check is not.
func TestTracingFromRunningAdoption(t *testing.T) {
	fakeProcs(t, 20)
	now := uint64(100)
	fakeMono(t, &now, 0, nil)
	log := &startLog{}
	c := logCorrelator(t, log)
	tr := newFakeTracer()
	tr.onAdd = func(uint32) { now = 700 } // the insert happens at 700
	s := newSession(tr, c, runConfig{spec: target.Spec{Pattern: "*x*"}, project: "p"})
	s.java = &javaOutput{from: log.from}
	for _, pid := range []uint32{20, 21} { // 21 is gone by the re-check
		now = 100
		if err := s.adoptRunning(pid); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"from 20 1 700", "attach 20"}
	if got := closeLog(t, c, log); !slices.Equal(got, want) {
		t.Fatalf("starts and attaches %q, want %q", got, want)
	}
}

// TestTracingFromPortOwner: a -listen-port session's restarted owner is
// traced from its insert on, like any running process it adopts.
func TestTracingFromPortOwner(t *testing.T) {
	f := newFakePort(t)
	app := target.Owner{Exe: "/usr/bin/app", UID: 1000}
	f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
	now := uint64(100)
	fakeMono(t, &now, 0, nil)
	log := &startLog{}
	c := logCorrelator(t, log)
	tr := newFakeTracer()
	tr.tracingFrom = 50
	tr.onAdd = func(uint32) { now = 800 }
	cfg := runConfig{spec: target.Spec{ListenPort: 8080}, project: "p", duration: time.Hour,
		listenGrace: time.Minute}
	s := newSession(tr, c, cfg)
	s.java = &javaOutput{from: log.from}
	s.follow.now = func() time.Time { return f.now }
	if err := s.start([]uint32{10}); err != nil {
		t.Fatal(err)
	}
	f.live[10], f.holders = false, nil
	mustEnded(t, s, false, "owner gone, within the grace")
	f.now = f.now.Add(time.Second)
	f.live[22], f.owners[22], f.holders = true, app, []uint32{22}
	mustEnded(t, s, false, "restarted owner")
	want := []string{"from 10 1 50", "attach 10", "from 22 1 800", "attach 22"}
	if got := closeLog(t, c, log); !slices.Equal(got, want) {
		t.Fatalf("starts and attaches %q, want %q", got, want)
	}
}

// TestTracingFromExecAdoption: a pattern match adopted at its exec is
// traced from the exec on: the exec record's boot time on the monotonic
// clock. Should the offset not read, the session takes now, which is
// later: it drops more, never shows a record from before the exec. A
// dismissed exec, a match that exited before its verdict and a followed
// child get no start: the session saw the child's birth.
func TestTracingFromExecAdoption(t *testing.T) {
	for name, c := range map[string]struct {
		offErr error
		want   string
	}{
		"offset":    {nil, "from 30 1 3000"},
		"no offset": {errors.New("no clock"), "from 30 1 9000"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeProcs(t)
			now := uint64(9000)
			fakeMono(t, &now, 1000, c.offErr)
			log := &startLog{}
			cor := logCorrelator(t, log)
			tr := newFakeTracer()
			tr.exited = map[uint32]bool{31: true}
			s := newSession(tr, cor, runConfig{spec: target.Spec{
				Pattern: "*iormesh.test.NoSuchRestartApp*"}, project: "p"})
			s.java = &javaOutput{from: log.from}
			if err := s.start(nil); err != nil {
				t.Fatal(err)
			}
			recs := []any{
				execRecord(29, 3500, "/usr/bin/grep", "grep"),
				execRecord(30, 4000, "/jdk/bin/java", "/jdk/bin/java", "iormesh.test.NoSuchRestartApp"),
				execRecord(31, 4500, "/jdk/bin/java", "/jdk/bin/java", "iormesh.test.NoSuchRestartApp"),
				childRecord(32, 30, 5000),
			}
			for _, r := range recs {
				if err := s.handle(r); err != nil {
					t.Fatal(err)
				}
			}
			want := []string{c.want, "attach 30"}
			if got := closeLog(t, cor, log); !slices.Equal(got, want) {
				t.Fatalf("starts and attaches %q, want %q", got, want)
			}
		})
	}
}
