package cli

// The way of the kernel's count of refused children (follow_limit,
// decision #48) to the session's summary. followlimit_root_test.go has the
// kernel's own count in a real session.

import (
	"bytes"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
)

// TestFollowLimitSummary: the line a session ends with has the count that
// the last look at the losses gave, and only if the session follows.
func TestFollowLimitSummary(t *testing.T) {
	for _, follow := range []bool{true, false} {
		dir, tr := t.TempDir(), newFakeTracer()
		tr.setLosses(bpf.Losses{Refused: 5}, nil)
		var stderr bytes.Buffer
		if err := finish(runConfig{out: dir, followLocal: follow}, tr, testCorrelator(t, dir), outputs{},
			schema.EndStop, &stderr); err != nil {
			t.Fatal(err)
		}
		const text = "children of followed processes refused 5 (follow_limit)"
		if got := stderr.String(); strings.Contains(got, text) != follow || !strings.Contains(got, "lost records 0") {
			t.Errorf("following %v: the summary is %q; want %q only if it follows, and no lost record", follow, got, text)
		}
	}
}
