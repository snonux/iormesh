package internal_test

// Root test of paths that do not fit an enter record's 256-byte field, on
// the real BPF object and the correlator: the exit sends them whole
// (filter.c, ior_emit_long_name_fixup). Listed in gatecmd.RootBPFTests;
// `mage bpfRootTest` runs it.

import (
	"os"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
)

// longDir makes a directory below a fresh one whose path is n bytes long.
func longDir(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	for len(dir) < n {
		// A component of up to 200 bytes that leaves room for the next.
		part := min(n-len(dir)-1, 200)
		if rest := n - len(dir) - 1 - part; rest == 1 {
			part--
		}
		dir += "/" + strings.Repeat("d", part)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestLongPathsAreWhole: bash opens two files whose paths share their first
// 255 bytes, one whose path has exactly 255 and so fills the field uncut,
// one of 254, and one near PATH_MAX. Each open names its own file, whole;
// cut, the first two were one file that does not exist.
func TestLongPathsAreWhole(t *testing.T) {
	requireRoot(t)
	deep := longDir(t, 300)
	edge := longDir(t, 250)
	paths := []string{deep + "/a.log", deep + "/b.log", edge + "/abc", edge + "/abcd",
		longDir(t, 3900) + "/far.log"}
	var script strings.Builder
	script.WriteString("while read -r _; do ")
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		script.WriteString("exec 3< " + p + "; exec 3<&-; ")
	}
	script.WriteString("echo ok; done")
	tg := startScript(t, "bash", "-c", script.String())
	tr := openTracer(t, tg.pid())
	log := collectRecords(tr)
	comm, start := correlate.ReadProcInfo(tg.pid())
	tg.poke(t)
	var got []string
	for _, ev := range seededEvents(t, log, tg.pid(), correlate.Identity{Comm: comm, StartNS: start}) {
		if ev.Event == schema.KindOpenat && ev.Args.Path != nil {
			got = append(got, *ev.Args.Path)
		}
	}
	for _, p := range paths {
		if !slices.Contains(got, p) {
			t.Errorf("no open of the %d-byte path ...%s", len(p), p[len(p)-12:])
		}
	}
	for _, p := range got {
		if len(p) >= 254 && !slices.Contains(paths, p) {
			t.Errorf("an open of a %d-byte path nobody opened: ...%s", len(p), p[len(p)-12:])
		}
	}
}
