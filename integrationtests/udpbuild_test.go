package integrationtests

// A UDP flow whose two ends two sessions traced, built (decision #65, task
// ws4). The udp-loopback workload's server and client run in a private
// network namespace of the mesh rig; one session traces each end, without
// following, so each trace holds one end of the flow under a conn id of its
// own. The build must join the two ends like it joins TCP's (#58): one
// socket node, nothing unresolved, as the build over one session that
// traced both ends.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestBuildUDPTwoSessions: the build over a session per end of a UDP flow
// counts the one socket the build over a session of both ends counts.
func TestBuildUDPTwoSessions(t *testing.T) {
	run := udpSessions(t, newFollowRig(t))
	got := buildOf(t, run.server, run.client)
	t.Logf("both sessions %+v", got)
	if got.sockets != 1 || got.unresolved != 0 {
		t.Errorf("the build over both ends counted %d sockets, %d unresolved; want 1 and 0",
			got.sockets, got.unresolved)
	}
}

// udpFlow is the traces of one run of the workload.
type udpFlow struct{ server, client Run }

// udpSessions runs the udp-loopback server and client in the rig's
// namespace once, with one session per end, and returns their runs.
func udpSessions(t *testing.T, f *followRig) udpFlow {
	t.Helper()
	h := f.h
	h.JVMWrap = []string{"nsenter", "--net=" + filepath.Join(netnsDir, f.rig.client), "--"}
	port := freePort(t)
	server, err := h.StartNoDir("udp-loopback", "--role", "server", "--port", port)
	if err != nil {
		t.Fatal(err)
	}
	server.ReleasedWhen = "listening "
	client, err := h.StartNoDir("udp-loopback", "--role", "client", "--port", port)
	if err != nil {
		t.Fatal(err)
	}
	var out udpFlow
	var tracers []*process
	for i, w := range []*Workload{server, client} {
		h.runs++
		dir := filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
		tr, err := h.startTracer([]*Workload{w}, dir)
		if err != nil {
			t.Fatal(err)
		}
		tracers = append(tracers, tr)
		[]*Run{&out.server, &out.client}[i].Dir = dir
	}
	if err := release([]*Workload{server, client}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*Workload{server, client} {
		if err := w.proc.wait(runTimeout); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range []*Run{&out.server, &out.client} {
		if err := finishRun(tracers[i], r); err != nil {
			t.Fatal(err)
		}
		if r.Loss.Any() {
			SkipUnexercised(t, os.Stdout, "the run lost or skipped records in the kernel ("+r.Loss.String()+")")
		}
	}
	return out
}
