package servicedb

import (
	"math/rand/v2"
	"net/netip"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestHostnameSearch: the search of the sorted lookups finds what a walk
// of all of them does — the latest no later than the connection, of one
// time the smaller name — for one process and for several.
func TestHostnameSearch(t *testing.T) {
	type look struct {
		pid  uint32
		addr string
		wall uint64
		name string
	}
	r := rand.New(rand.NewPCG(1, 2))
	addrs := []string{"10.0.0.1", "10.0.0.2", "::ffff:10.0.0.1"}
	names := []string{"a.example", "b.example", "c.example"}
	for range 200 {
		tr := newTraffic()
		var all []look
		for range r.IntN(20) {
			l := look{uint32(1 + r.IntN(2)), addrs[r.IntN(3)], uint64(r.IntN(10)), names[r.IntN(3)]}
			all = append(all, l)
			ev := schema.Event{HostID: "h", PID: l.pid, Event: schema.KindDNS, WallNS: l.wall,
				DNS: &schema.DNS{Host: l.name, Addrs: []string{l.addr, "not an address"}}}
			if err := tr.add(&ev); err != nil {
				t.Fatal(err)
			}
		}
		tr.index()
		addr, first := netip.MustParseAddr(addrs[r.IntN(2)]), uint64(r.IntN(11))
		for pids := uint32(1); pids <= 2; pids++ {
			var procs []string
			for pid := uint32(1); pid <= pids; pid++ {
				procs = append(procs, schema.ProcessNodeID("h", pid, 0))
			}
			var want look
			for _, l := range all {
				if l.pid > pids || l.wall > first || netip.MustParseAddr(l.addr).Unmap() != addr {
					continue
				}
				if want.name == "" || l.wall > want.wall || (l.wall == want.wall && l.name < want.name) {
					want = l
				}
			}
			if got := tr.hostname(procs, addr, first); got != want.name {
				t.Fatalf("hostname of %s at %d by %v = %q, want %q; lookups %v", addr, first, procs, got, want.name, all)
			}
		}
	}
}
