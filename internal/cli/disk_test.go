package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/segment"
)

// fullDisk is a partition at the ceiling.
func fullDisk(string) (segment.Usage, error) { return segment.Usage{Used: 95, Avail: 5}, nil }

// TestOutDiskCeiling: a run with -out alone, which has no segment writer
// and so no watchdog, still ends as disk_limit at the ceiling, and is
// refused at its start there without making the directory (decision #84).
func TestOutDiskCeiling(t *testing.T) {
	fakeProcs(t, 10)
	t.Cleanup(func() { outStatfs = nil })
	c := correlate.New(correlate.Config{Host: correlate.Host{ID: "h", Project: "p"},
		Sink: schema.NewNDJSONSink(nopCloser{&bytes.Buffer{}}), ProcInfo: func(uint32) (string, uint64) { return "x", 1 }})
	if err := c.Session(schema.Session{BootID: "b", FQDN: "h.example", Kernel: "6", Arch: "x86_64"}); err != nil {
		t.Fatal(err)
	}
	s, cfg := pidSession(t, newFakeTracer(), c, 10)
	var log bytes.Buffer
	s.log, s.out = &log, t.TempDir()
	outStatfs = fullDisk
	if reason, err := traceLoop(context.Background(), s, cfg); err != nil || reason != schema.EndDiskLimit {
		t.Fatalf("traceLoop = %q, %v; want disk_limit, no error", reason, err)
	}
	if !strings.Contains(log.String(), "ERROR: disk limit reached") {
		t.Errorf("log %q", log.String())
	}
	out := filepath.Join(t.TempDir(), "new", "out")
	if err := checkTraceDisk(runConfig{out: out}); !errors.Is(err, segment.ErrDiskLimit) {
		t.Errorf("start at the ceiling: %v, want ErrDiskLimit", err)
	}
	if _, err := os.Stat(filepath.Dir(out)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("-out made before the check: %v", err)
	}
}

// TestStatusDiskError: the status report of a pod's tracer says that the
// drive is at the ceiling, and nothing below it.
func TestStatusDiskError(t *testing.T) {
	t.Cleanup(func() { statusStatfs = nil })
	for _, full := range []bool{true, false} {
		statusStatfs = fullDisk
		if !full {
			statusStatfs = func(string) (segment.Usage, error) { return segment.Usage{Used: 94, Avail: 6}, nil }
		}
		var out bytes.Buffer
		if err := readyStatus(&out, t.TempDir(), "shop"); err != nil {
			t.Fatal(err)
		}
		var r statusReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(r.DiskError, "95.0% used (limit 95%)"); got != full {
			t.Errorf("full %v: disk_error %q", full, r.DiskError)
		}
		if got := strings.Contains(r.text(), "ERROR: no trace is written now"); got != full {
			t.Errorf("full %v: text %q", full, r.text())
		}
	}
}
