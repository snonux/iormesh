package target

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// hostNS is the network namespace peerHost's processes are in.
const hostNS = 1

// netns puts pid, its thread group's leader, into the network namespace
// with that inode.
func (f fakeProc) netns(pid, inode uint32) {
	f.t.Helper()
	dir := filepath.Join(f.root, strconv.Itoa(int(pid)), "ns")
	link := filepath.Join(dir, "net")
	if err := os.RemoveAll(link); err != nil {
		f.t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(fmt.Sprintf("net:[%d]", inode), link); err != nil {
		f.t.Fatal(err)
	}
}

// TestPeerGoneChild: the connection of a traced child that is gone is
// looked up through a traced ancestor, but only one that is still the
// same process and is in the very namespace the socket was in.
func TestPeerGoneChild(t *testing.T) {
	parent := Holder{PID: 10, StartNS: 100 * tickNS}
	cases := []struct {
		name  string
		netns uint32
		kin   Holder
		want  []uint32
	}{
		{"parent in the socket's namespace", hostNS, parent, []uint32{20}},
		{"the child had a namespace of its own", 2, parent, nil},
		{"no ancestor known", hostNS, Holder{}, nil},
		{"ancestor's pid reused", hostNS, Holder{PID: 10, StartNS: 99 * tickNS}, nil},
		{"namespace not known", 0, parent, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := peerHost(t)
			f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
			q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
			q.PID, q.StartNS, q.NetNS, q.Kin = 12, 120*tickNS, c.netns, [maxKin]Holder{c.kin}
			if c.want == nil {
				wantNoPeer(t, f, q, ErrPeerGone)
				return
			}
			wantPeer(t, f, q, c.want...)
		})
	}
}

// TestPeerThreadNamespace: a socket one thread made in another namespace
// is not looked up in the leader's, which is all /proc shows.
func TestPeerThreadNamespace(t *testing.T) {
	f := peerHost(t)
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	wantPeer(t, f, q, 20)
	q.NetNS = 2
	wantNoPeer(t, f, q, ErrPeerGone)
}

// TestPeerSeededNamespace: a connection open before the session names no
// namespace. The process's own is the right one only if it holds the
// socket that namespace lists for the connection.
func TestPeerSeededNamespace(t *testing.T) {
	f := peerHost(t)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	q.NetNS = 0
	f.table(10, "tcp",
		sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
		sockRow{"127.0.0.1:40000", "127.0.0.1:8080", "01", "900", 0},
		sockRow{"127.0.0.1:8080", "127.0.0.1:40000", "01", "113", 0})
	wantNoPeer(t, f, q, ErrPeerGone)
	f.socket(10, 7, "900")
	wantPeer(t, f, q, 20)
	// Closed by now, as a new connection may be on a kernel that cannot
	// say its namespace: nothing proves it, so its listener is no guess.
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	wantNoPeer(t, f, q, ErrPeerGone)
}

// TestPeerNamespaceMoves: a view read through a process that changes its
// namespace meanwhile says nothing.
func TestPeerNamespaceMoves(t *testing.T) {
	f := peerHost(t)
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	r := NewPeerResolver(f.fs(), bootClock)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	v := r.view(map[string]*netView{}, q)
	if v == nil {
		t.Fatal("no view of the process's namespace")
	}
	f.netns(10, 2)
	if socks, err := v.sockets(q); !errors.Is(err, ErrPeerGone) {
		t.Fatalf("sockets = %+v, %v; want ErrPeerGone", socks, err)
	}
}

// TestResolverInodeReuse: a socket closed while its holder was searched
// for may have passed its inode to another process's. The holder counts
// only if the connection still has that socket after the search. A
// connection closed meanwhile leads to its listener, and one that never
// holds still to nobody.
func TestResolverInodeReuse(t *testing.T) {
	const src, dst = "127.0.0.1:40000", "127.0.0.1:8080"
	listener := sockRow{dst, "0.0.0.0:0", "0A", "111", 0}
	f, r, _ := resolverHost(t)
	f.proc(30, 30, 1, 'S', 300, "/usr/bin/stranger")
	f.socket(30, 3, "113") // the inode's next owner
	f.exit(20)
	f.proc(21, 21, 1, 'S', 210, "/usr/bin/b")
	f.socket(21, 5, "111")
	f.table(10, "tcp", listener, sockRow{dst, src, "01", "113", 0})
	r.onScan = func() { f.table(10, "tcp", listener) }
	wantResolved(t, r, outbound(src, dst), 2, 21)

	f, r, _ = resolverHost(t)
	n := 113
	f.table(10, "tcp", listener, sockRow{dst, src, "01", "113", 0})
	r.onScan = func() {
		n++
		f.socket(20, n, strconv.Itoa(n))
		f.table(10, "tcp", listener, sockRow{dst, src, "01", strconv.Itoa(n), 0})
	}
	res := r.Resolve([]PeerQuery{outbound(src, dst)})
	if !errors.Is(res[0].Err, ErrPeerGone) || len(res[0].Holders) != 0 {
		t.Fatalf("a socket that keeps changing: %+v, want ErrPeerGone", res[0])
	}
	if r.scans != resolveTries {
		t.Fatalf("%d scans, want %d", r.scans, resolveTries)
	}
}

// TestResolverRemoteCache: an address found remote stays so for
// remoteFor, without its tables being read. An address not asked about
// is read at once, and a local one always: one that moved away counts as
// remote at once, one that came back after remoteFor.
func TestResolverRemoteCache(t *testing.T) {
	f, r, now := resolverHost(t)
	q := outbound("10.0.0.5:40000", "10.0.0.77:8080")
	f.table(10, "tcp",
		sockRow{"10.0.0.77:8080", "10.0.0.5:40000", "01", "113", 0},
		sockRow{"10.0.0.78:8080", "10.0.0.5:40000", "01", "113", 0})
	wantRemote := func() {
		t.Helper()
		if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, ErrPeerRemote) {
			t.Fatalf("%+v, want ErrPeerRemote", res[0])
		}
	}
	wantRemote()
	f.net(10, "fib_trie", fibTrie("10.0.0.5", "10.0.0.77", "10.0.0.78"))
	wantRemote()
	fresh := q
	fresh.Remote = netip.MustParseAddrPort("10.0.0.78:8080")
	wantResolved(t, r, fresh, 1, 20)
	*now = now.Add(remoteFor)
	wantResolved(t, r, q, 1, 20)
	f.net(10, "fib_trie", fibTrie("10.0.0.5"))
	wantRemote()
}

// TestResolverFailuresPerProcess: why nobody holds a socket, and that NAT
// is not ruled out, are remembered for the process that asked and for
// failedFor only. Another process is answered anew.
func TestResolverFailuresPerProcess(t *testing.T) {
	f, r, now := resolverHost(t)
	f.exit(20)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	again := q
	again.Local = netip.MustParseAddrPort("127.0.0.1:40001")
	other := q
	f.proc(11, 11, 1, 'S', 110, "/usr/bin/a2")
	f.netns(11, hostNS)
	f.table(11, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	other.PID, other.StartNS = 11, 110*tickNS
	resolve := func(q PeerQuery, scans int) {
		t.Helper()
		before := r.scans
		if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, ErrPeerGone) || r.scans-before != scans {
			t.Fatalf("%+v after %d scans, want ErrPeerGone after %d", res[0], r.scans-before, scans)
		}
	}
	resolve(q, 1)
	resolve(again, 0)
	resolve(other, 1)
	*now = now.Add(failedFor)
	resolve(q, 1)

	f, r, now = resolverHost(t)
	f.write(filepath.Join(f.root, "sys/net/netfilter"), "nf_conntrack_count", "1\n")
	unproven := func() bool {
		q.BootNS = bootClock()
		return errors.Is(r.Resolve([]PeerQuery{q})[0].Err, ErrPeerUnproven)
	}
	if !unproven() {
		t.Fatal("NAT is not ruled out, yet the listener was named")
	}
	f.net(10, "nf_conntrack", "")
	if !unproven() {
		t.Fatal("the failure was not remembered")
	}
	*now = now.Add(failedFor)
	if unproven() {
		t.Fatal("the failure never expired")
	}
}

// TestResolverCachesBounded: what the resolver remembers of failures and
// remote addresses stays bounded however many there are.
func TestResolverCachesBounded(t *testing.T) {
	f, r, _ := resolverHost(t)
	var qs []PeerQuery
	for i := range maxFailed + 10 {
		q := outbound("10.0.0.5:40000", "10.0.0.9:80")
		q.Remote = netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 1, byte(i >> 8), byte(i)}), 80)
		qs = append(qs, q)
	}
	r.Resolve(qs)
	if n := len(r.remote); n == 0 || n > maxFailed {
		t.Fatalf("%d remote addresses remembered, want 1 to %d", n, maxFailed)
	}
	for i := range maxFailed + 10 {
		r.failed.put(failKey{PID: uint32(i)}, ErrPeerGone)
	}
	if n := len(r.failed.why); n == 0 || n > maxFailed {
		t.Fatalf("%d failures remembered, want 1 to %d", n, maxFailed)
	}
	if !slices.Equal(f.holders(r, "127.0.0.1:40000", "127.0.0.1:8080"), []uint32{20}) {
		t.Fatal("full caches keep a peer from being found")
	}
}

// holders returns the pids r finds for the connection src to dst.
func (f fakeProc) holders(r *PeerResolver, src, dst string) []uint32 {
	f.t.Helper()
	return holderPIDs(r.Resolve([]PeerQuery{outbound(src, dst)})[0].Holders)
}
