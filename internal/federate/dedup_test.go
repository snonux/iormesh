package federate

import (
	"fmt"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// dedupEv is an event of pid (incarnation 1) on host h at boot time at.
func dedupEv(pid uint32, kind string, at uint64) *schema.Event {
	return &schema.Event{SchemaVersion: schema.Version, HostID: "h", PID: pid, PIDInc: 1, TID: pid,
		Event: kind, BootNS: at, WallNS: at, Bytes: 10}
}

// forkEv is the fork event of child, forked by parent at at.
func forkEv(parent, child uint32, at uint64) *schema.Event {
	ev := dedupEv(child, schema.KindFork, at)
	ev.Args.ParentPID, ev.Args.ParentInc = ptr(parent), ptr(uint64(1))
	return ev
}

// dedupOf feeds each session's events to a collector, as Merge reads
// sources, and returns its Dedup.
func dedupOf(sessions map[string][]*schema.Event) *Dedup {
	c := newCollector()
	for _, s := range []string{"x", "y", "z"} {
		c.sess = s
		for _, ev := range sessions[s] {
			c.add(ev)
		}
	}
	return c.dedup()
}

// TestDedupTwoSessions (decision #58): two sessions on one host that both
// traced a process count each of its kernel records once: inside the span
// of the session whose tracing of it began later, the other's are left
// out; outside it, they count. A child ranks as the process its session
// saw fork it. Records from the agent's ring (http, dns) are never
// duplicates and always count, and so does every record of a process only
// one session traced, and a host's own records.
func TestDedupTwoSessions(t *testing.T) {
	const u = 10_000_000 // 10 ms
	// Two programs stamp one record nanoseconds apart, in either order:
	// y's copy of 10's write is later, of the child 11's records earlier,
	// so 11's own first record is x's later one, and only its lineage
	// (forked by 10, which y began to trace later) ranks y first.
	x := []*schema.Event{dedupEv(10, "write", 100*u), dedupEv(10, "write", 300*u), dedupEv(10, "write", 500*u),
		forkEv(10, 11, 550*u+800), dedupEv(11, "write", 560*u+900), dedupEv(10, "write", 800*u),
		dedupEv(10, schema.KindHTTP, 600*u), dedupEv(20, "write", 500*u), dedupEv(0, schema.KindDrop, 500*u)}
	y := []*schema.Event{dedupEv(10, "write", 400*u), dedupEv(10, "write", 500*u+300), forkEv(10, 11, 550*u),
		dedupEv(11, "write", 560*u), dedupEv(10, "write", 700*u)}
	d := dedupOf(map[string][]*schema.Event{"x": x, "y": y})
	got := ""
	for _, ev := range x {
		if d.Keep("x", ev) {
			got += fmt.Sprintf("%d/%s@%d ", ev.PID, ev.Event, ev.BootNS/u)
		}
	}
	want := "10/write@100 10/write@300 10/write@800 10/http@600 20/write@500 0/drop@500 "
	if got != want {
		t.Errorf("x keeps %q, want %q", got, want)
	}
	for _, ev := range y {
		if !d.Keep("y", ev) {
			t.Errorf("y's %d/%s@%d left out; the later session counts in its span", ev.PID, ev.Event, ev.BootNS)
		}
	}
}

// TestDedupAttach: each session writes its own attach event for a process
// it takes on, at its own start, which is no copy of a syscall and may lie
// outside the other session's span: only the top-ranked session's counts.
func TestDedupAttach(t *testing.T) {
	const u = 10_000_000
	x := []*schema.Event{dedupEv(10, schema.KindAttach, 100*u), dedupEv(10, "write", 300*u)}
	y := []*schema.Event{dedupEv(10, schema.KindAttach, 200*u), dedupEv(10, "write", 300*u+100)}
	d := dedupOf(map[string][]*schema.Event{"x": x, "y": y})
	if d.Keep("x", x[0]) || !d.Keep("y", y[0]) {
		t.Errorf("attach kept: x %v, y %v; want y's alone", d.Keep("x", x[0]), d.Keep("y", y[0]))
	}
}

// TestDedupTie: two sessions whose tracing began at the same instant rank
// by session key, and the other one's records in that span go.
func TestDedupTie(t *testing.T) {
	d := dedupOf(map[string][]*schema.Event{"x": {dedupEv(10, "read", 100), dedupEv(10, "read", 200)},
		"y": {dedupEv(10, "read", 100), dedupEv(10, "read", 200)}})
	if !d.Keep("x", dedupEv(10, "read", 150)) || d.Keep("y", dedupEv(10, "read", 150)) {
		t.Error("a tie must keep the smaller session key's records alone")
	}
}

// TestDedupNil: a merge without a Dedup keeps everything.
func TestDedupNil(t *testing.T) {
	var d *Dedup
	if !d.Keep("x", dedupEv(10, "read", 1)) {
		t.Error("a nil Dedup dropped a record")
	}
}
