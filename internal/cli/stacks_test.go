package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/stacks"
)

// TestOpenStacksOffRemovesStale: a run without -native-stacks leaves no
// stacks.ndjson of an earlier run next to its events, and its nil output
// is inert.
func TestOpenStacksOffRemovesStale(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, StacksFile)
	if err := os.WriteFile(stale, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := openStacks(runConfig{out: dir}, newFakeTracer(), nil, io.Discard)
	if err != nil || st != nil {
		t.Fatalf("openStacks = %v, %v; want nil, nil", st, err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale %s kept: %v", StacksFile, err)
	}
	if st.ids() != nil || st.close() != nil || st.summary() != "" {
		t.Fatal("a nil stack output is not inert")
	}
}

// TestOpenStacksOn: -native-stacks creates the table file and reports its
// counts on the summary line.
func TestOpenStacksOn(t *testing.T) {
	dir := t.TempDir()
	st, err := openStacks(runConfig{out: dir, nativeStacks: true}, newFakeTracer(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ids().ID(1, 1, -14, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.close(); err != nil {
		t.Fatal(err)
	}
	if got := st.summary(); !strings.Contains(got, "native stacks 0 (inline 0, scripts 0, exited before read 0; uncaptured 1: collisions 0, faults 1, other 0)") {
		t.Fatalf("summary %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, StacksFile)); err != nil {
		t.Fatal(err)
	}
}

// TestExitedDetail: the summary names whose stacks were read after their
// process exited, and nothing when none was (task ku4).
func TestExitedDetail(t *testing.T) {
	for want, c := range map[string]struct {
		pids   []stacks.PIDCount
		others uint64
	}{
		"":                           {},
		" (pid 7: 29)":               {pids: []stacks.PIDCount{{PID: 7, Stacks: 29}}},
		" (pid 7: 29, pid 9: 1)":     {pids: []stacks.PIDCount{{PID: 7, Stacks: 29}, {PID: 9, Stacks: 1}}},
		" (pid 7: 2, other pids: 5)": {pids: []stacks.PIDCount{{PID: 7, Stacks: 2}}, others: 5},
	} {
		if got := exitedDetail(c.pids, c.others); got != want {
			t.Errorf("exitedDetail(%+v, %d) = %q, want %q", c.pids, c.others, got, want)
		}
	}
}

// TestSummaryNamesExitedPIDs: a stack of a process with no /proc entry
// (pid 0 has none) is counted as exited under its pid on the summary
// line.
func TestSummaryNamesExitedPIDs(t *testing.T) {
	tr := newFakeTracer()
	st, err := openStacks(runConfig{nativeStacks: true}, tr, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.ids().InlineID(0, 1, []uint64{0x401000}, 0x7ffd1000); !ok || err != nil {
		t.Fatalf("InlineID = %v, %v", ok, err)
	}
	if err := st.close(); err != nil {
		t.Fatal(err)
	}
	if got := st.summary(); !strings.Contains(got, "native stacks 1 (inline 1, scripts 0, exited before read 1 (pid 0: 1); uncaptured 0:") {
		t.Fatalf("summary %q", got)
	}
}
