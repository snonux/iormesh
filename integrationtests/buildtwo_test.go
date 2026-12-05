package integrationtests

// Two sessions on one process, built (decision #58, task rq4). Session A
// traces http-plain's server and client, so its correlator fuses their
// loopback connection; session B, beside it, traces the server alone. The
// build over both traces must count what the build over A alone counts:
// one connection, the same events and stream bytes per process, and each
// request once (a ring has one reader, so A's and B's requests add up to
// the scenario's three calls seen from both ends).

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/report"
	"git.buetow.org/iormesh/internal/schema"
)

// buildCount is what a build counted.
type buildCount struct {
	sockets, unresolved int
	events, bytes       uint64
}

// buildOf merges runs' traces as the build does and counts its sockets,
// its unresolved halves (pending ones too) and its rollup's events and
// stream bytes, the rollup fed through the merge's Dedup.
func buildOf(t *testing.T, runs ...Run) buildCount {
	t.Helper()
	var srcs []federate.Source
	for _, r := range runs {
		srcs = append(srcs, federate.NDJSONDir{Dir: r.Dir})
	}
	res, err := federate.Merge(context.Background(), srcs, federate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var c buildCount
	for _, n := range res.Graph.Nodes {
		if n.Type == schema.NodeSocket {
			c.sockets++
		}
	}
	c.unresolved = len(res.Unresolved)
	col := report.NewCollector(nil)
	for _, s := range srcs {
		src, session := report.Source{Project: tracerProject, Session: s.Name()}, federate.DedupSession(s)
		err := s.Events(context.Background(), func(ev *schema.Event) error {
			if res.Dedup.Keep(session, ev) {
				col.Add(src, ev)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range report.Build(col, report.Input{Renames: res.Renames}).Processes {
		c.events += p.Events
		for _, th := range p.Threads {
			c.bytes += th.Bytes
		}
	}
	return c
}

// httpEvents counts runs' http events.
func httpEvents(runs ...Run) int {
	n := 0
	for _, r := range runs {
		for _, e := range r.Trace.Events {
			if e.Event == schema.KindHTTP {
				n++
			}
		}
	}
	return n
}

// TestBuildTwoSessions: the build over A and B counts A's alone.
func TestBuildTwoSessions(t *testing.T) {
	enableParallelIfRequested(t)
	h := newHarness(t)
	h.JavaAgent = absPath(t, agentJarDefault)
	h.Spool = filepath.Join(h.Dir, "spool")
	run := judge(t, func() (twoSessionRun, error) { return traceTwoBeside(t, h) })
	a, b := run.first, run.Run
	alone, both := buildOf(t, a), buildOf(t, a, b)
	t.Logf("A alone %+v; A and B %+v", alone, both)
	if both != alone {
		t.Errorf("the build over both sessions counted %+v, over A alone %+v", both, alone)
	}
	if alone.sockets < 1 || alone.unresolved != 0 {
		t.Errorf("A alone: %+v; want its fused connection and nothing unresolved", alone)
	}
	if n := httpEvents(a, b); n != 6 {
		t.Errorf("%d http events in both traces, want 6: each call once from each end", n)
	}
}

// traceTwoBeside is one attempt: both sessions start before the JVMs run.
func traceTwoBeside(t *testing.T, h *Harness) (twoSessionRun, error) {
	var r twoSessionRun
	port := freePort(t)
	server, err := h.StartNoDir("http-plain", "--role", "server", "--port", port)
	if err != nil {
		return r, err
	}
	server.ReleasedWhen = "listening "
	client, err := h.StartNoDir("http-plain", "--role", "client", "--port", port)
	if err != nil {
		return r, err
	}
	r.pids = []int{server.PID, client.PID}
	h.runs++
	r.first.Dir = filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
	ta, err := h.startTracer([]*Workload{server, client}, r.first.Dir)
	if err != nil {
		return r, err
	}
	h.runs++
	r.Run.Dir = filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
	tb, err := h.startTracer([]*Workload{server}, r.Run.Dir)
	if err != nil {
		return r, err
	}
	if err := release([]*Workload{server, client}); err != nil {
		return r, err
	}
	for _, w := range []*Workload{server, client} {
		if err := w.proc.wait(runTimeout); err != nil {
			return r, err
		}
	}
	if err := finishRun(ta, &r.first); err != nil {
		return r, err
	}
	if err := finishRun(tb, &r.Run); err != nil {
		return r, err
	}
	if r.first.Loss.Any() {
		r.Run.Loss = r.first.Loss // judged on both sessions' loss
	}
	return r, nil
}
