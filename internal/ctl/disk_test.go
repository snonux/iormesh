package ctl

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/segment"
)

// roomyDisk is the fixtures' env.statfs: a drive with room, whatever the
// machine's is. fullDisk is one at the ceiling (decision #85).
func roomyDisk(string) (segment.Usage, error) { return segment.Usage{Used: 10, Avail: 90}, nil }
func fullDisk(string) (segment.Usage, error)  { return segment.Usage{Used: 95, Avail: 5}, nil }

// TestStatusDiskLimit: a session the disk limit ended, and a drive at the
// ceiling now whatever the session's state, read ERROR in the NOTE with
// the tracer's numbers, and status exits 1 naming them.
func TestStatusDiskLimit(t *testing.T) {
	f := newDeployFixture(t)
	f.answers["app1 "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: `[
	 {"project":"shop","unit_state":"inactive/dead","state":"ended","ready_segments":2,
	  "session":{"end_reason":"disk_limit","end_detail":"disk limit reached: 95.2% used"}},
	 {"project":"billing","unit_state":"inactive/dead","state":"ended","ready_segments":0,
	  "disk_error":"disk limit reached: 97.0% used","session":{"end_reason":"duration"}},
	 {"project":"old","unit_state":"inactive/dead","state":"ended","ready_segments":0,
	  "session":{"end_reason":"disk_limit"}},
	 {"project":"fine","unit_state":"active/running","state":"running","ready_segments":0,"session":{}}]`}
	if code := f.run("status", "app1"); code != exitError {
		t.Fatalf("exit %d, want 1: %s", code, f.stderr)
	}
	for project, want := range map[string]string{
		"shop":    "ERROR: tracing stopped: disk limit reached: 95.2% used",
		"billing": "ERROR: no trace is written: disk limit reached: 97.0% used",
		"old":     "ERROR: tracing stopped: disk limit reached",
	} {
		if l := strings.Join(statusLine(f.stdout.String(), "app1", project), " "); !strings.Contains(l, want) {
			t.Errorf("%s: %q, want %q", project, l, want)
		}
	}
	if l := statusLine(f.stdout.String(), "app1", "fine"); strings.Contains(strings.Join(l, " "), "ERROR") {
		t.Errorf("a healthy session reads %q", l)
	}
	if e := f.stderr.String(); !strings.Contains(e, "ERROR: disk limit reached") ||
		!strings.Contains(e, "app1/shop, app1/billing, app1/old") || strings.Contains(e, "fine") {
		t.Errorf("stderr %q", e)
	}
}

// TestCollectDiskCeiling: collect fetches nothing onto a drive at the
// ceiling, and stops a fetch during which the drive gets there.
func TestCollectDiskCeiling(t *testing.T) {
	f := newDeployFixture(t)
	f.e.statfs = fullDisk
	fetched := false
	f.e.transport = func(host string) (federate.Transport, error) {
		ft := f.transport(host)
		ft.fetch = func(string, string, string) error { fetched = true; return nil }
		return ft, nil
	}
	if code := f.run("collect", "app2"); code != exitError || fetched ||
		!strings.Contains(f.stderr.String(), "ERROR: disk limit reached") {
		t.Errorf("full drive: exit %d, fetched %v: %s", code, fetched, f.stderr)
	}

	var full atomic.Bool
	e := env{statfs: func(string) (segment.Usage, error) {
		if full.Load() {
			return fullDisk("")
		}
		return roomyDisk("")
	}}
	err := e.whileDiskRoom(context.Background(), t.TempDir(), func(ctx context.Context) error {
		full.Store(true)
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, segment.ErrDiskLimit) {
		t.Errorf("drive filled during a fetch: %v, want ErrDiskLimit", err)
	}
}

// TestBuildDiskCeiling: build writes nothing onto a drive at the ceiling.
func TestBuildDiskCeiling(t *testing.T) {
	f := newBuildFixture(t)
	f.e.statfs = fullDisk
	if code := f.run("build"); code != exitError || !strings.Contains(f.stderr.String(), "ERROR: disk limit reached") {
		t.Errorf("exit %d: %s", code, f.stderr)
	}
}
