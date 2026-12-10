package integrationtests

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/normalize"
	"git.buetow.org/iormesh/internal/schema"
)

// A run without the file family (decision #72, task gv4):
// `iormesh run -no-trace-families file` on the tcp-ipv4 scenario.
//
// Such a trace has no scenario markers - they are opens - so it cannot be
// cut to a bracket, and it does not need to be: the harness traces the
// workload's JVM by PID from before its first instruction, and with the
// file family off everything that JVM does before and after the scenario
// (class loading, its own files) is dropped in the kernel. What is left is
// the scenario's network I/O, so the whole trace is normalized and checked
// against the scenario's golden as it stands, which declares socket events
// only.

// streamSums are the bytes the trace's events sent and received over the
// connection its accept event names.
func streamSums(t *testing.T, events []schema.Event) (sent, received uint64) {
	t.Helper()
	conn := ""
	for _, e := range events {
		if e.Event == schema.KindAccept && e.ConnID != "" {
			conn = e.ConnID
		}
	}
	if conn == "" {
		t.Fatal("no accept event with a connection id in the trace")
	}
	for _, e := range events {
		switch {
		case e.ConnID != conn:
		case schema.IsStreamSend(e.Event):
			sent += e.Bytes
		case schema.IsStreamReceive(e.Event):
			received += e.Bytes
		}
	}
	return sent, received
}

// assertNoFileEvents fails for anything only the file family could have
// produced: a marker, an open, a stat, or a path on any event but the
// lifecycle's exec and attach, which name the executable in every run.
func assertNoFileEvents(t *testing.T, events []schema.Event) {
	t.Helper()
	lifecycle := []string{schema.KindExec, schema.KindAttach}
	fileOnly := []string{schema.KindMarker, schema.KindOpen, schema.KindOpenat, schema.KindOpenat2,
		"newfstat", "newfstatat", "statx", "pread64", "pwrite64", "unlink", "rename"}
	for _, e := range events {
		path := e.Args.Path != nil && !slices.Contains(lifecycle, e.Event)
		if path || e.Args.NewPath != nil || e.Args.Marker != nil || slices.Contains(fileOnly, e.Event) {
			t.Errorf("event %d (%s, path %v) in a trace without the file family", e.Seq, e.Event, e.Args.Path)
		}
	}
}

// TestNetworkOnly: the network-only trace of tcp-ipv4 passes the
// scenario's golden without a bracket, its connection moved exactly the
// bytes a default run's did, its ends still fuse by ISN pair and bound the
// clock offset (the data calls kept their tcp_seq), it holds no event the
// file family alone produces, and its session header says which families
// it traced. `-bracket` on it fails saying why.
func TestNetworkOnly(t *testing.T) {
	enableParallelIfRequested(t)
	const scenario = "tcp-ipv4"
	def := traceJudged(t, newHarness(t), optionless(scenario))
	wantSent, wantReceived := streamSums(t, def.Trace.Events)
	if wantSent == 0 || wantReceived == 0 {
		t.Fatalf("the default run's connection moved %d and %d bytes", wantSent, wantReceived)
	}
	if s := def.Trace.Events[0].Session; s == nil || s.Families != nil || !s.TracesFiles() {
		t.Errorf("a default run's session header: %+v, want no families named", s)
	}

	h := newHarness(t)
	h.TracerArgs = []string{"-no-trace-families", "file"}
	run := traceJudged(t, h, optionless(scenario))
	assertTracedOrForked(t, run.Trace, run.pids)
	head := run.Trace.Events[0]
	if head.Event != schema.KindSession || !slices.Equal(head.Session.Families, []string{"socket"}) ||
		head.Session.TracesFiles() {
		t.Fatalf("session header %+v, want families [socket]", head.Session)
	}
	assertNoFileEvents(t, run.Trace.Events)
	if sent, received := streamSums(t, run.Trace.Events); sent != wantSent || received != wantReceived {
		t.Errorf("the connection sent %d and received %d bytes, the default run's %d and %d",
			sent, received, wantSent, wantReceived)
	}
	assertISNKeysMatch(t, run.Trace.Events)
	assertClockBounds(t, run.Trace.Events)

	got, err := normalize.Normalize(run.Trace, normalize.Options{TmpPrefix: h.Tmp})
	if err != nil {
		t.Fatalf("normalize without a bracket: %v", err)
	}
	want := expectation(t, scenario)
	want.MustNotAppear = append(slices.Clone(want.MustNotAppear), "iormesh-marker", "$tmp")
	assertGolden(t, got, want)

	_, err = normalize.Normalize(run.Trace, normalize.Options{Bracket: scenario, TmpPrefix: h.Tmp})
	if !errors.Is(err, normalize.ErrNoBracket) || !strings.Contains(err.Error(), "no file events") {
		t.Errorf("-bracket on a network-only trace: %v, want ErrNoBracket saying it has no file events", err)
	}
}
