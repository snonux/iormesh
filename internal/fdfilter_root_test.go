package internal_test

import (
	"io"
	"slices"
	"testing"
	"time"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/tracepoints"
)

// The descriptor filter of a run without the file family (decision #72,
// task gv4; internal/c/fdfilter.c) from the real kernel: a child (this
// test binary re-run as one, fdfilter_child_test.go) makes the calls any
// descriptor can make on a regular file, a pipe and a TCP socket, and this
// process traces it through the loader with the attach set and the filter
// of the run's families, runs the records through the correlator and
// holds the events to the child's descriptors one by one. Root only.

// fdFilterRun is one traced run of the fdfilter scenario.
type fdFilterRun struct {
	fds      fdFilterFds
	sock     int32
	evs      []schema.Event // the child's events
	unpaired uint64
}

// traceFdFilter runs scenario in a child traced with families' attach set
// and filter (or'ed with extra, the test's probe-walk bit), feeding the
// child's socket what serve does.
func traceFdFilter(t *testing.T, scenario string, families []tracepoints.TraceFamily, extra ibpf.FdFilter,
	aggregate bool, serve func(*seqChild)) fdFilterRun {
	t.Helper()
	requireRoot(t)
	child := startSeqChild(t, scenario)
	filter := ibpf.FdFilterFor(families)
	if filter != ibpf.FdFilterOff {
		filter |= extra
	}
	log := collectRecords(openTracerWith(t, ibpf.Config{Pids: []uint32{child.pid()},
		Probes: ibpf.ProbesFor(families), FdFilter: filter, NoAggregation: !aggregate}))
	child.start(t)
	serve(child)
	r := child.result(t)
	if r.Filter == nil {
		t.Fatal("the child reported no descriptors")
	}
	c, all := log.correlated(t)
	run := fdFilterRun{fds: *r.Filter, sock: r.Fd, unpaired: c.Unpaired()}
	for _, e := range all {
		if err := e.Validate(); err != nil {
			t.Errorf("%s event invalid: %v", e.Event, err)
		}
		if e.PID == child.pid() {
			run.evs = append(run.evs, e)
		}
	}
	return run
}

// serveFdFilter is the parent's side of the fdfilter scenario: it reads the
// child's sends and feeds its receives, one chunk per call.
func serveFdFilter(t *testing.T) func(*seqChild) {
	return func(child *seqChild) {
		if _, err := io.ReadFull(child.conn, make([]byte, sum(fdFilterSends))); err != nil {
			t.Fatalf("read the child's sends: %v", err)
		}
		for _, n := range fdFilterRecvs {
			if _, err := child.conn.Write(make([]byte, n)); err != nil {
				t.Fatalf("send to the child: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// kindsOn are the kinds of the calls made on descriptor fd, sorted: the
// events that name it, without those of what made the descriptor or of the
// kernel's own (an open and a pipe2 name the number they return, a
// tcp_state record its socket's), which are no calls on it, and without a
// restarted call's first rows (restartedOn), which are no calls of the
// child's.
func (r fdFilterRun) kindsOn(fd int32) []string {
	made := []string{schema.KindOpenat, schema.KindPipe2, schema.KindTCPState}
	var kinds []string
	for _, e := range r.evs {
		if e.FD == fd && !slices.Contains(made, e.Event) && !restarted(e) {
			kinds = append(kinds, e.Event)
		}
	}
	slices.Sort(kinds)
	return kinds
}

// restarted says that e is a call a signal interrupted and the kernel ran
// again: its exit has one of the kernel's restart codes, -ERESTARTSYS (512)
// to -ERESTART_RESTARTBLOCK (516, without 515), which the program never
// sees (schema.Restarted, decisions.md #76). Such a call stays two rows,
// the first with that code (decisions.md #7), so
// one call of the child's can be more rows than one. The child's blocking
// connect was such a call when the Go runtime signalled its thread
// meanwhile (task tw4); startSeqChild turns that signal off, and this
// holds for any other.
func restarted(e schema.Event) bool { return schema.Restarted(e.Ret) }

// rowsOn are the kinds of every row on descriptor fd, a restarted call's
// first rows too: what a check that wants none on a descriptor reads, for
// a row the filter let through is a leak whatever its return value.
func (r fdFilterRun) rowsOn(fd int32) []string {
	kinds := r.kindsOn(fd)
	for _, e := range r.restartedOn(fd) {
		kinds = append(kinds, e.Event)
	}
	return kinds
}

// restartedOn are the restarted calls' first rows on descriptor fd.
func (r fdFilterRun) restartedOn(fd int32) []schema.Event {
	var rows []schema.Event
	for _, e := range r.evs {
		if e.FD == fd && restarted(e) {
			rows = append(rows, e)
		}
	}
	return rows
}

// streamBytes sums the sends and receives of the connection the child's
// connect made (with the ipc family on, the pipe is a connection too).
func (r fdFilterRun) streamBytes() (sent, received uint64) {
	conn := ""
	for _, e := range r.evs {
		if e.Event == schema.KindConnect {
			conn = e.ConnID
		}
	}
	for _, e := range r.evs {
		switch {
		case conn == "" || e.ConnID != conn:
		case schema.IsStreamSend(e.Event):
			sent += e.Bytes
		case schema.IsStreamReceive(e.Event):
			received += e.Bytes
		}
	}
	return sent, received
}

// dupKind is the kind of the child's dup2 call (fdfilter_dup2_*_test.go).
func dupKind(evs []schema.Event) string {
	if hasKind(evs, schema.KindDup2) {
		return schema.KindDup2
	}
	return schema.KindDup3
}

// requireSocketEvents holds a filtered or unfiltered run to what the
// socket and its copy must show either way: every call once, as a
// complete pair (an event), the connection's bytes exact, and no exit
// without its enter. A call the kernel restarted counts once (kindsOn);
// its first row is logged, so a series shows how often that was.
func requireSocketEvents(t *testing.T, r fdFilterRun) {
	t.Helper()
	for _, e := range r.restartedOn(r.sock) {
		t.Logf("a restarted %s on the socket: ret %d after %d ns, then the call again", e.Event, e.Ret, e.LatencyNS)
	}
	want := []string{schema.KindClose, schema.KindConnect, schema.KindFcntl, schema.KindFcntl,
		schema.KindRead, schema.KindReadv, schema.KindWrite, schema.KindWritev}
	if got := r.kindsOn(r.sock); !slices.Equal(got, want) {
		t.Errorf("events on the socket: %v, want %v", got, want)
	}
	sent, received := r.streamBytes()
	if sent != uint64(sum(fdFilterSends)) || received != uint64(sum(fdFilterRecvs)) {
		t.Errorf("the connection's events sent %d and received %d bytes, want %d and %d",
			sent, received, sum(fdFilterSends), sum(fdFilterRecvs))
	}
	if r.unpaired != 0 {
		t.Errorf("%d exits without their enter", r.unpaired)
	}
}

// requireNoFileEvents: nothing on the file or its copies but the one dup2
// that put the file onto the socket's copy (its first descriptor is the
// file, its second was a socket), nothing on the number that was never
// open, and on the copy's number only the socket's write - not the file
// write that went through it after the dup2, nor its close.
func requireNoFileEvents(t *testing.T, r fdFilterRun) {
	t.Helper()
	f := r.fds
	if got, want := r.kindsOn(f.File), []string{dupKind(r.evs)}; !slices.Equal(got, want) {
		t.Errorf("events on the file: %v, want only %v (the copy onto the socket's number)", got, want)
	}
	for name, fd := range map[string]int32{"dup": f.FileDup, "dup2": f.FileDup2, "dup3": f.FileDup3,
		"fcntl": f.FileFcntl, "never open": f.Bad} {
		if got := r.rowsOn(fd); len(got) != 0 {
			t.Errorf("events on descriptor %d (the file's %s): %v, want none", fd, name, got)
		}
	}
	if got, want := r.kindsOn(f.SockCopy), []string{schema.KindWrite}; !slices.Equal(got, want) {
		t.Errorf("events on the socket's copy: %v, want %v", got, want)
	}
	for _, e := range r.evs {
		if e.Bytes == fdFilterFileBytes && e.Event == schema.KindWrite {
			t.Errorf("the file write through the copy's number is in the trace: %+v", e)
		}
		if e.Args.Path != nil {
			t.Errorf("%s event with a path %q", e.Event, *e.Args.Path)
		}
	}
}

// TestFdFilterSocketsOnly: with the socket family alone, by the typed walk
// and by the probe-read walk of older kernels, the file's and the pipe's
// calls leave no record and the socket's all do.
func TestFdFilterSocketsOnly(t *testing.T) {
	families := []tracepoints.TraceFamily{tracepoints.FamilySocket}
	for name, extra := range map[string]ibpf.FdFilter{"typed walk": 0, "probe walk": ibpf.FdFilterTestProbe} {
		t.Run(name, func(t *testing.T) {
			r := traceFdFilter(t, fdFilterScenario, families, extra, false, serveFdFilter(t))
			requireSocketEvents(t, r)
			requireNoFileEvents(t, r)
			for _, fd := range []int32{r.fds.PipeR, r.fds.PipeW} {
				if got := r.rowsOn(fd); len(got) != 0 {
					t.Errorf("events on pipe descriptor %d without the ipc family: %v", fd, got)
				}
			}
		})
	}
}

// TestFdFilterKeepsPipesWithIPC: with the ipc family on, a pipe's read,
// write and closes pass as the socket's do - they are how that family
// sees a pipe's data - and the file's still leave nothing.
func TestFdFilterKeepsPipesWithIPC(t *testing.T) {
	families := []tracepoints.TraceFamily{tracepoints.FamilySocket, tracepoints.FamilyIPC}
	for name, extra := range map[string]ibpf.FdFilter{"typed walk": 0, "probe walk": ibpf.FdFilterTestProbe} {
		t.Run(name, func(t *testing.T) {
			r := traceFdFilter(t, fdFilterScenario, families, extra, false, serveFdFilter(t))
			requireSocketEvents(t, r)
			requireNoFileEvents(t, r)
			if got, want := r.kindsOn(r.fds.PipeR), []string{schema.KindClose, schema.KindRead}; !slices.Equal(got, want) {
				t.Errorf("events on the pipe's read end: %v, want %v", got, want)
			}
			if got, want := r.kindsOn(r.fds.PipeW), []string{schema.KindClose, schema.KindWrite}; !slices.Equal(got, want) {
				t.Errorf("events on the pipe's write end: %v, want %v", got, want)
			}
		})
	}
}

// TestFdFilterOffByDefault: the default families trace the same child as
// they always did - every call on the file, its copies and the number
// that was never open - and the socket's events are the filtered runs'.
// The file write through the number that was the socket's copy is there
// and belongs to no connection: the dup2 before it replaced the binding.
func TestFdFilterOffByDefault(t *testing.T) {
	r := traceFdFilter(t, fdFilterScenario, tracepoints.DefaultFamilies(), ibpf.FdFilterTestProbe, false,
		serveFdFilter(t))
	requireSocketEvents(t, r)
	f := r.fds
	dup := dupKind(r.evs)
	wantFile := []string{schema.KindClose, schema.KindDup, schema.KindDup3, schema.KindFcntl, schema.KindFcntl,
		schema.KindRead, schema.KindReadv, schema.KindWrite, schema.KindWritev, dup, dup}
	slices.Sort(wantFile)
	if got := r.kindsOn(f.File); !slices.Equal(got, wantFile) {
		t.Errorf("events on the file: %v, want %v", got, wantFile)
	}
	for name, fd := range map[string]int32{"dup": f.FileDup, "dup2": f.FileDup2, "dup3": f.FileDup3,
		"fcntl": f.FileFcntl, "never open": f.Bad} {
		if got := r.kindsOn(fd); !slices.Equal(got, []string{schema.KindClose}) {
			t.Errorf("events on descriptor %d (the file's %s): %v, want its close", fd, name, got)
		}
	}
	if got, want := r.kindsOn(f.SockCopy), []string{schema.KindClose, schema.KindWrite, schema.KindWrite}; !slices.Equal(got, want) {
		t.Errorf("events on the socket's copy: %v, want %v", got, want)
	}
	found := false
	for _, e := range r.evs {
		if e.FD == f.SockCopy && e.Event == schema.KindWrite && e.Bytes == fdFilterFileBytes {
			found = true
			if e.ConnID != "" {
				t.Errorf("the file write through the copy's number belongs to connection %s", e.ConnID)
			}
		}
	}
	if !found {
		t.Error("no file write through the copy's number in a default run")
	}
}

// TestFdFilterKeepsFolds: a hot loop of socket writes with a file write
// between any two of them still folds - a dropped call is no flush point
// and leaves the thread's in-flight markers alone (rwagg.c) - and the
// socket's write events, folded or single, move exactly the bytes sent;
// the file's writes leave nothing.
func TestFdFilterKeepsFolds(t *testing.T) {
	const total = fdFilterFoldWrites * fdFilterFoldSize
	r := traceFdFilter(t, fdFilterFoldScenario, []tracepoints.TraceFamily{tracepoints.FamilySocket}, 0, true,
		func(child *seqChild) {
			if _, err := io.ReadFull(child.conn, make([]byte, total)); err != nil {
				t.Fatalf("read: %v", err)
			}
		})
	var moved, folded uint64
	for _, e := range r.evs {
		if e.FD == r.sock && e.Event == schema.KindWrite {
			moved += e.Bytes
			if e.Args.Count != nil {
				folded++
			}
		}
	}
	if moved != total || folded == 0 {
		t.Errorf("the socket's write events moved %d bytes in %d folded events, want %d bytes, some folded",
			moved, folded, total)
	}
	if got := r.rowsOn(r.fds.File); len(got) != 0 {
		t.Errorf("%d events on the file, want none", len(got))
	}
	if r.unpaired != 0 {
		t.Errorf("%d exits without their enter", r.unpaired)
	}
}
