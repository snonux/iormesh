package internal_test

import (
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// How a root test reads the trace, without root: what a restarted call
// is to the fd-filter tests (fdfilter_root_test.go, task tw4). Not in
// that file: a test declared in a *_root_test.go file is one of
// gatecmd.RootBPFTests.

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
