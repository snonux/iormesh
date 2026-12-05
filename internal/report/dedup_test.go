package report

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/schema"
)

// writeSession writes one session's trace directory: process 10 of host
// h writing 100 bytes at each of ats (seconds), its events numbered from 1.
func writeSession(t *testing.T, project string, ats ...uint64) federate.NDJSONDir {
	t.Helper()
	dir := filepath.Join(t.TempDir(), project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "events.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	sink := schema.NewNDJSONSink(f)
	for i, at := range ats {
		ev := schema.Event{SchemaVersion: schema.Version, Project: project, Seq: uint64(i + 1),
			BootNS: at * 1e9, WallNS: 1_700_000_000e9 + at*1e9, HostID: "h", PID: 10, PIDInc: 1, TID: 10,
			Comm: "app", Event: "write", FD: 3, Ret: 100, Bytes: 100, Attribution: schema.AttributionNone}
		if err := sink.Event(&ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	g := schema.Graph{SchemaVersion: schema.Version}
	if err := schema.WriteGraphFile(filepath.Join(dir, "graph.json"), g); err != nil {
		t.Fatal(err)
	}
	return federate.NDJSONDir{Dir: dir}
}

// rollup merges the sources and feeds the rollup what the merge's Dedup
// keeps, as the build does (ctl recordedSegment), and returns process
// 10's events and its threads' bytes.
func rollup(t *testing.T, srcs ...federate.NDJSONDir) (events, bytes uint64) {
	t.Helper()
	var in []federate.Source
	for _, s := range srcs {
		in = append(in, s)
	}
	res, err := federate.Merge(context.Background(), in, federate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := NewCollector(nil)
	for _, s := range srcs {
		src, session := Source{Project: "p", Host: "h", Session: s.Dir}, federate.DedupSession(s)
		err := s.Events(context.Background(), func(ev *schema.Event) error {
			if res.Dedup.Keep(session, ev) {
				c.Add(src, ev)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	r := Build(c, Input{Renames: res.Renames})
	for _, p := range r.Processes {
		events += p.Events
		for _, th := range p.Threads {
			bytes += th.Bytes
		}
	}
	return events, bytes
}

// TestRollupTwoSessionsCountsOnce (decision #58): a process one session
// traced for 10 s and another for 3 of them counts its events and bytes
// once, as the first session alone does.
func TestRollupTwoSessionsCountsOnce(t *testing.T) {
	long := []uint64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	wantEvents, wantBytes := rollup(t, writeSession(t, "a", long...))
	gotEvents, gotBytes := rollup(t, writeSession(t, "a", long...), writeSession(t, "b", 4, 5, 6))
	if gotEvents != wantEvents || gotBytes != wantBytes {
		t.Fatalf("two sessions: %d events, %d bytes; one alone: %d, %d", gotEvents, gotBytes, wantEvents,
			wantBytes)
	}
	if wantEvents != 10 || wantBytes != 1000 {
		t.Fatalf("one session: %d events, %d bytes; want 10, 1000", wantEvents, wantBytes)
	}
}
