package internal_test

import (
	"reflect"
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// How two root tests read the trace, without root: what a restarted call
// is to the fd-filter tests (fdfilter_root_test.go, task tw4) and which of
// a process's group-dead exit records has its class
// (forkkinds_root_test.go, task uw4). Not in those files: a test declared
// in a *_root_test.go file is one of gatecmd.RootBPFTests.

// TestKindsOnRestartedCall: a call the kernel restarted is two rows, the
// first with the restart code (decisions.md #7), and one call of the
// child's; a second row with any other result is a second call. No root.
func TestKindsOnRestartedCall(t *testing.T) {
	r := fdFilterRun{sock: 3, evs: []schema.Event{
		{Event: schema.KindConnect, FD: 3, Ret: -512},
		{Event: schema.KindConnect, FD: 3},
		{Event: schema.KindRead, FD: 3, Ret: -4, Err: "EINTR"},
		{Event: schema.KindRead, FD: 3, Ret: 7},
		{Event: schema.KindWrite, FD: 4, Ret: -512},
	}}
	want := []string{schema.KindConnect, schema.KindRead, schema.KindRead}
	if got := r.kindsOn(3); !slices.Equal(got, want) {
		t.Errorf("calls on the socket: %v, want %v", got, want)
	}
	if got := r.restartedOn(3); len(got) != 1 || got[0].Ret != -512 {
		t.Errorf("restarted rows on the socket: %+v, want the first connect alone", got)
	}
}

// TestClassEventsFirstGroupDead: of two group-dead exit records of a
// process, the first has its class (classEvents.add); a thread's own exit
// record, not group-dead, is none of them. No root.
func TestClassEventsFirstGroupDead(t *testing.T) {
	e := &classEvents{forks: map[uint32]types.TaskNewtaskEvent{}, exits: map[uint32]types.Class{}}
	for _, r := range []types.ProcessExitEvent{
		{Pid: 38, Tid: 40, ExitFlags: types.ClassFollowed.Flags()},
		{Pid: 38, Tid: 41, GroupDead: 1, ExitFlags: types.ClassFollowed.Flags()},
		{Pid: 38, Tid: 38, GroupDead: 1},
		{Pid: 39, Tid: 39, GroupDead: 1, ExitFlags: types.ClassTarget.Flags()},
	} {
		e.add(&r)
	}
	want := map[uint32]types.Class{38: types.ClassFollowed, 39: types.ClassTarget}
	if !reflect.DeepEqual(e.exits, want) || e.lateGroupDead != 1 {
		t.Errorf("exit classes %v, %d later group-dead records; want %v and 1", e.exits, e.lateGroupDead, want)
	}
}
