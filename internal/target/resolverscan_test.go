package target

import (
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"testing"
)

// The resolver's search for the holders of sockets (review of phase 1).

// Resolve is a Round that nothing stops.
func (r *PeerResolver) Resolve(qs []PeerQuery) []PeerResult {
	return r.Round(qs, func() bool { return true })
}

// TestResolverAllHolders: every process that holds the connection's end
// is named, also when one of them was found before for another
// connection.
func TestResolverAllHolders(t *testing.T) {
	const src, dst, other = "127.0.0.1:40000", "127.0.0.1:8080", "127.0.0.1:40001"
	for _, before := range []bool{false, true} {
		f, r, _ := resolverHost(t)
		f.proc(21, 21, 20, 'S', 210, "/usr/bin/b") // forked by 20, for this connection
		f.socket(20, 7, "114")
		f.socket(21, 7, "114")
		f.table(10, "tcp", sockRow{dst, other, "01", "113", 0}, sockRow{dst, src, "01", "114", 0})
		if before {
			wantResolved(t, r, outbound(other, dst), 1, 20)
		}
		if got := f.holders(r, src, dst); !slices.Equal(got, []uint32{20, 21}) {
			t.Fatalf("found one before %v: holders %v, want 20 and 21", before, got)
		}
	}
}

// TestResolverKnownGroup: what is remembered of a group of listeners
// gives the search's answer. One nobody holds does not hide another's
// holder, and an answer is never both holders and a failure.
func TestResolverKnownGroup(t *testing.T) {
	f, r, _ := resolverHost(t)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "222", 0})
	if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, ErrPeerGone) {
		t.Fatalf("%+v, want ErrPeerGone", res[0])
	}
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "222", 0},
		sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	wantResolved(t, r, q, 1, 20)
	for range 10 { // the group's order is random
		res := r.Resolve([]PeerQuery{q})[0]
		if res.Err != nil || !slices.Equal(holderPIDs(res.Holders), []uint32{20}) {
			t.Fatalf("%+v, want pid 20 and no error", res)
		}
	}
}

// TestResolverNewListenerHolder: a process that came to hold a known
// listener later, as a server's new worker, counts after listenerFor.
func TestResolverNewListenerHolder(t *testing.T) {
	f, r, now := resolverHost(t)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	wantResolved(t, r, q, 1, 20)
	f.proc(21, 21, 20, 'S', 210, "/usr/bin/b")
	f.socket(21, 5, "111")
	wantResolved(t, r, q, 0, 20)
	*now = now.Add(listenerFor)
	wantResolved(t, r, q, 1, 20, 21)
}

// TestResolverReadsFdsOnce: a search reads each fd table once, and a
// holder's once more to confirm it, however many sockets are searched
// for and however many of them one process holds.
func TestResolverReadsFdsOnce(t *testing.T) {
	f, r, _ := resolverHost(t)
	var rows []sockRow
	var qs []PeerQuery
	for i := range 50 {
		ino, client := strconv.Itoa(1000+i), netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(40000+i))
		f.socket(20, 100+i, ino)
		rows = append(rows, sockRow{"127.0.0.1:8080", client.String(), "01", ino, 0})
		qs = append(qs, outbound(client.String(), "127.0.0.1:8080"))
	}
	f.table(10, "tcp", rows...)
	for _, res := range r.Resolve(qs) {
		if res.Err != nil || !slices.Equal(holderPIDs(res.Holders), []uint32{20}) {
			t.Fatalf("%+v, want pid 20", res)
		}
	}
	if r.scans != 1 || r.fdReads != 3 { // 10, 20, and 20 again
		t.Fatalf("%d searches with %d fd table reads, want 1 with 3", r.scans, r.fdReads)
	}
}

// TestResolverStops: a round ends at its next step once it is told to,
// before and within the search, without answers.
func TestResolverStops(t *testing.T) {
	for _, after := range []int{0, 1, 2} {
		_, r, _ := resolverHost(t)
		steps := 0
		res := r.Round([]PeerQuery{outbound("127.0.0.1:40000", "127.0.0.1:8080")}, func() bool {
			steps++
			return steps <= after
		})
		if res != nil || steps != after+1 {
			t.Fatalf("stopped after %d steps: %v, after %d; want no answer", after, res, steps)
		}
	}
}
