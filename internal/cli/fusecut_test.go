package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// heldCorrelator is a correlator whose held queue takes maxHeld events,
// fed one established TCP socket whose other end nothing traces (its
// event waits for the fuse window) and then that many reads of a file
// descriptor that is no socket, which queue behind it.
func heldCorrelator(t *testing.T, maxHeld, reads int) *correlate.Correlator {
	t.Helper()
	c := correlate.New(correlate.Config{Host: correlate.Host{ID: "h", Project: "p"}, MaxHeld: maxHeld,
		Sink: schema.NewNDJSONSink(io.Discard), ProcInfo: func(uint32) (string, uint64) { return "x", 1 }})
	sock := &types.TcpStateEvent{EventType: types.TCP_STATE_EVENT, Time: 1, Sk: 0xA, Pid: 10, Fd: 6,
		Oldstate: types.TCP_STATE_SNAPSHOT, Newstate: 1, Family: 2, Sport: 40000, Dport: 8080}
	copy(sock.Saddr[:], []byte{127, 0, 0, 1})
	copy(sock.Daddr[:], []byte{127, 0, 0, 1})
	recs := []any{sock}
	for i := range reads {
		at := uint64(2 + 2*i)
		recs = append(recs,
			&types.FdEvent{EventType: types.ENTER_FD_EVENT, TraceId: types.SYS_ENTER_READ, Time: at, Pid: 10, Tid: 10},
			&types.RetEvent{EventType: types.EXIT_RET_EVENT, TraceId: types.SYS_EXIT_READ, Time: at + 1, Pid: 10, Tid: 10, Ret: 1})
	}
	for _, rec := range recs {
		if err := c.Handle(rec); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// TestSummaryNamesFuseWindowsCutShort (decision #66, review of task
// lt4): when the correlator released a socket's events before their fuse
// window ran out, to keep its held queue under the cap, the session's
// last line says how many windows were cut short, as
// docs/troubleshooting.md promises. A session whose queue never reached
// the cap keeps the line it always had.
func TestSummaryNamesFuseWindowsCutShort(t *testing.T) {
	const fragment = "fuse windows cut short"
	for _, tc := range []struct {
		name  string
		reads int
		want  string
	}{{"over the cap", 8, "; fuse windows cut short 1 (events left unresolved to bound memory)"},
		{"under the cap", 2, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			c := heldCorrelator(t, 4, tc.reads)
			var stderr bytes.Buffer
			if err := finish(runConfig{}, newFakeTracer(), c, outputs{}, schema.EndStop, &stderr); err != nil {
				t.Fatal(err)
			}
			line := stderr.String()
			if !strings.Contains(line, "iormesh: stopped (stop); lost records 0") {
				t.Fatalf("no summary line: %q", line)
			}
			if tc.want == "" && strings.Contains(line, fragment) {
				t.Fatalf("summary %q names fuse windows, none was cut short", line)
			}
			if !strings.Contains(line, tc.want) {
				t.Fatalf("summary %q lacks %q", line, tc.want)
			}
		})
	}
}

// TestFuseCutText: the fragment is empty for zero and names the count.
func TestFuseCutText(t *testing.T) {
	if got := fuseCutText(0); got != "" {
		t.Fatalf("fuseCutText(0) = %q, want nothing", got)
	}
	if got, want := fuseCutText(3), "; fuse windows cut short 3 (events left unresolved to bound memory)"; got != want {
		t.Fatalf("fuseCutText(3) = %q, want %q", got, want)
	}
}
