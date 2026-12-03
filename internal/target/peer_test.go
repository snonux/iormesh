package target

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const tickNS = 1_000_000_000 / clockTicks

// sockRow is one line of a fake /proc/<pid>/net/tcp{,6}.
type sockRow struct {
	local, remote, state, inode string
	uid                         int
}

// hexAddr writes a as the kernel does: each 32-bit word of the address in
// host byte order, then the port.
func hexAddr(t *testing.T, a string, v6 bool) string {
	t.Helper()
	ap := netip.MustParseAddrPort(a)
	raw := ap.Addr().AsSlice()
	if v6 {
		b := ap.Addr().As16()
		raw = b[:]
	}
	var sb strings.Builder
	for i := 0; i < len(raw); i += 4 {
		fmt.Fprintf(&sb, "%08X", binary.NativeEndian.Uint32(raw[i:]))
	}
	return fmt.Sprintf("%s:%04X", sb.String(), ap.Port())
}

// table writes a process's view of its namespace's TCP table.
func (f fakeProc) table(pid uint32, name string, rows ...sockRow) {
	f.t.Helper()
	f.net(pid, name, tableText(f.t, name, rows...))
}

// tableText is the content of the socket table name ("tcp", "tcp6", "udp"
// or "udp6") with rows, as the kernel prints it: the IPv6 tables, whose
// names end in 6, print each address as four words. UDP's rows have the
// same leading columns as TCP's (udp4_format_sock, Linux 5.14).
func tableText(t *testing.T, name string, rows ...sockRow) string {
	t.Helper()
	v6 := strings.HasSuffix(name, "6")
	var sb strings.Builder
	sb.WriteString("  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n")
	for i, r := range rows {
		fmt.Fprintf(&sb, "%4d: %s %s %s 00000000:00000000 00:00000000 00000000 %5d        0 %s 1\n", i,
			hexAddr(t, r.local, v6), hexAddr(t, r.remote, v6), r.state, r.uid, r.inode)
	}
	return sb.String()
}

func (f fakeProc) net(pid uint32, name, content string) {
	f.t.Helper()
	f.write(filepath.Join(f.root, strconv.Itoa(int(pid)), "net"), name, content)
}

// fibTrie is a fib_trie with addrs as host addresses of its Main and
// Local tables.
func fibTrie(addrs ...string) string {
	var sb strings.Builder
	for _, tbl := range []string{"Main:", "Local:"} {
		sb.WriteString(tbl + "\n  +-- 0.0.0.0/0 3 0 5\n")
		for _, a := range addrs {
			sb.WriteString("     |-- " + a + "\n        /32 host LOCAL\n")
		}
	}
	return sb.String()
}

// peerHost is a namespace where pid 10 (the traced process) and pid 20 (a
// server on 8080, inode 111) live; its one address is 10.0.0.5.
func peerHost(t *testing.T) fakeProc {
	f := newFakeProc(t)
	f.proc(10, 10, 1, 'S', 100, "/usr/bin/a")
	f.proc(20, 20, 1, 'S', 200, "/usr/bin/b")
	f.socket(20, 5, "111")
	f.socket(20, 6, "113") // the accepted end of its live connections
	f.net(10, "fib_trie", fibTrie("10.0.0.5"))
	f.netns(10, hostNS)
	return f
}

func outbound(local, remote string) PeerQuery {
	return PeerQuery{PID: 10, StartNS: 100 * tickNS, NetNS: hostNS,
		Local: netip.MustParseAddrPort(local), Remote: netip.MustParseAddrPort(remote)}
}

// bootClock is the boot clock of the tests' resolvers.
func bootClock() uint64 { return 1 << 40 }

// localPeer resolves q alone, with nothing remembered.
func localPeer(f fakeProc, q PeerQuery) ([]Holder, error) {
	res := NewPeerResolver(f.fs(), bootClock).Resolve([]PeerQuery{q})[0]
	return res.Holders, res.Err
}

func wantPeer(t *testing.T, f fakeProc, q PeerQuery, want ...uint32) {
	t.Helper()
	got, err := localPeer(f, q)
	if err != nil || !slices.Equal(holderPIDs(got), want) {
		t.Fatalf("the peer of %+v = %v, %v; want pids %v", q, got, err, want)
	}
}

func wantNoPeer(t *testing.T, f fakeProc, q PeerQuery, want error) {
	t.Helper()
	got, err := localPeer(f, q)
	if !errors.Is(err, want) || len(got) != 0 {
		t.Fatalf("the peer of %+v = %v, %v; want error %v", q, got, err, want)
	}
}

// TestLocalPeerOutboundLive: a live connection whose other end is in the
// connecting process's own table leads to the listener's holder, on
// loopback and on the namespace's own address.
func TestLocalPeerOutboundLive(t *testing.T) {
	for _, dst := range []string{"127.0.0.1:8080", "10.0.0.5:8080"} {
		src := strings.Replace(dst, ":8080", ":40000", 1)
		f := peerHost(t)
		f.table(10, "tcp",
			sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
			sockRow{src, dst, "01", "900", 0},
			sockRow{dst, src, "01", "113", 0})
		wantPeer(t, f, outbound(src, dst), 20)
	}
}

// TestLocalPeerAccepted (review M1): while the connection lives, the
// holder of its other end is the peer, not the listener's. Only one not
// accepted yet, or closed, leads to the listener.
func TestLocalPeerAccepted(t *testing.T) {
	const src, dst = "127.0.0.1:40000", "127.0.0.1:8080"
	cases := []struct {
		name, state, inode string
		holder             uint32 // of the accepted socket, 0 for none
		want               []uint32
		err                error
	}{
		{"a child forked for the connection", "01", "112", 21, []uint32{21}, nil},
		{"an old instance beside the listening new one", "08", "112", 30, []uint32{30}, nil},
		{"the listener itself", "01", "112", 20, []uint32{20}, nil},
		{"not accepted yet", "01", "0", 0, []uint32{20}, nil},
		{"handshake not done", "03", "0", 0, []uint32{20}, nil},
		{"closed", "06", "0", 0, []uint32{20}, nil},
		{"held by no process", "01", "112", 0, nil, ErrPeerGone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := peerHost(t)
			f.proc(21, 21, 20, 'S', 210, "/usr/bin/b")
			f.proc(30, 30, 1, 'S', 150, "/usr/bin/b")
			if c.holder != 0 {
				f.socket(c.holder, 9, c.inode)
			}
			f.table(10, "tcp",
				sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
				sockRow{src, dst, "01", "900", 0},
				sockRow{dst, src, c.state, c.inode, 0})
			if c.err != nil {
				wantNoPeer(t, f, outbound(src, dst), c.err)
				return
			}
			wantPeer(t, f, outbound(src, dst), c.want...)
		})
	}
}

// TestLocalPeerRemotePort: a remote address never matches a local
// listener on the same port, over any link.
func TestLocalPeerRemotePort(t *testing.T) {
	f := peerHost(t)
	f.table(10, "tcp",
		sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
		sockRow{"10.0.0.5:40000", "10.0.0.9:8080", "01", "900", 0})
	wantNoPeer(t, f, outbound("10.0.0.5:40000", "10.0.0.9:8080"), ErrPeerRemote)
}

// TestLocalPeerOwnNamespace: the connecting process's tables decide, not
// the tracer's: the tracer's own namespace owns 10.0.0.9 and listens on
// 8080, the process's does neither.
func TestLocalPeerOwnNamespace(t *testing.T) {
	f := peerHost(t)
	f.listenTable()
	f.write(filepath.Join(f.root, "net"), "fib_trie", fibTrie("10.0.0.9"))
	f.table(10, "tcp", sockRow{"10.0.0.5:40000", "10.0.0.9:8080", "01", "900", 0})
	wantNoPeer(t, f, outbound("10.0.0.5:40000", "10.0.0.9:8080"), ErrPeerRemote)
}

// TestLocalPeerAddressMoves: the addresses are read for each lookup, so
// one added later counts and one that moved away no longer does.
func TestLocalPeerAddressMoves(t *testing.T) {
	f := peerHost(t)
	q := outbound("10.0.0.5:40000", "10.0.0.77:8080")
	f.table(10, "tcp",
		sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
		sockRow{"10.0.0.5:40000", "10.0.0.77:8080", "01", "900", 0},
		sockRow{"10.0.0.77:8080", "10.0.0.5:40000", "01", "113", 0})
	wantNoPeer(t, f, q, ErrPeerRemote)
	f.net(10, "fib_trie", fibTrie("10.0.0.5", "10.0.0.77"))
	wantPeer(t, f, q, 20)
	f.net(10, "fib_trie", fibTrie("10.0.0.5"))
	wantNoPeer(t, f, q, ErrPeerRemote)
}

// TestLocalPeerNAT: a live connection without its mirrored end here goes
// somewhere else (DNAT, a container proxy, another namespace), whatever
// listens on the port.
func TestLocalPeerNAT(t *testing.T) {
	f := peerHost(t)
	f.table(10, "tcp",
		sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
		sockRow{"10.0.0.5:40000", "10.0.0.5:8080", "01", "900", 0})
	wantNoPeer(t, f, outbound("10.0.0.5:40000", "10.0.0.5:8080"), ErrPeerUnproven)
}

// TestLocalPeerClosed: a connection already closed leads to the listener
// only if NAT is ruled out.
func TestLocalPeerClosed(t *testing.T) {
	const entry = "ipv4     2 tcp      6 9 TIME_WAIT src=127.0.0.1 dst=127.0.0.1 sport=40000 dport=8080 " +
		"src=%s dst=127.0.0.1 sport=%s dport=40000 [ASSURED] mark=0 use=1\n"
	other := "ipv4     2 tcp      6 9 ESTABLISHED src=10.0.0.5 dst=10.0.0.9 sport=1 dport=2 " +
		"src=10.0.0.9 dst=10.0.0.5 sport=2 dport=1 mark=0 use=1\n"
	cases := []struct {
		name      string
		loaded    bool
		conntrack string // "-": no file
		ipvs, ok  bool
	}{
		{"conntrack not loaded", false, "-", false, true},
		{"conntrack tracks nothing here", true, "", false, true},
		{"entry is the plain mirror", true, other + fmt.Sprintf(entry, "127.0.0.1", "8080"), false, true},
		{"entry was redirected", true, fmt.Sprintf(entry, "127.0.0.1", "9090"), false, false},
		{"entry was translated", true, fmt.Sprintf(entry, "172.17.0.2", "8080"), false, false},
		{"entry is gone", true, other, false, false},
		{"loaded but unreadable", true, "-", false, false},
		{"IPVS", false, "-", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := peerHost(t)
			f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
			if c.loaded {
				f.write(filepath.Join(f.root, "sys/net/netfilter"), "nf_conntrack_count", "0\n")
			}
			if c.conntrack != "-" {
				f.net(10, "nf_conntrack", c.conntrack)
			}
			if c.ipvs {
				f.net(10, "ip_vs", "IP Virtual Server version 1.2.1 (size=4096)\n")
			}
			q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
			q.BootNS = bootClock() // TestEmptyConntrackExpires: an older one
			if c.ok {
				wantPeer(t, f, q, 20)
			} else {
				wantNoPeer(t, f, q, ErrPeerUnproven)
			}
		})
	}
}

// TestLocalPeerBinds: the listener is the one the kernel picks — a
// specific bind before a wildcard, IPv4 before dual-stack — and equal
// ones are a SO_REUSEPORT group only under one uid.
func TestLocalPeerBinds(t *testing.T) {
	cases := []struct {
		name   string
		v4, v6 []sockRow
		want   []uint32 // nil: ambiguous
	}{
		{"specific before wildcard", []sockRow{{"0.0.0.0:8080", "0.0.0.0:0", "0A", "222", 0},
			{"127.0.0.1:8080", "0.0.0.0:0", "0A", "111", 0}}, nil, []uint32{20}},
		{"another address's bind", []sockRow{{"10.0.0.5:8080", "0.0.0.0:0", "0A", "222", 0},
			{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}}, nil, []uint32{20}},
		{"IPv4 before dual-stack", []sockRow{{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}},
			[]sockRow{{"[::]:8080", "[::]:0", "0A", "222", 0}}, []uint32{20}},
		{"dual-stack alone", nil, []sockRow{{"[::]:8080", "[::]:0", "0A", "111", 0}}, []uint32{20}},
		{"IPv4-mapped bind", nil, []sockRow{{"[::ffff:127.0.0.1]:8080", "[::]:0", "0A", "111", 0}}, []uint32{20}},
		{"reuseport group", []sockRow{{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 7},
			{"0.0.0.0:8080", "0.0.0.0:0", "0A", "222", 7}}, nil, []uint32{20, 30}},
		{"equal binds of two uids", []sockRow{{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 7},
			{"0.0.0.0:8080", "0.0.0.0:0", "0A", "222", 8}}, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := peerHost(t)
			f.proc(30, 30, 1, 'S', 300, "/usr/bin/c")
			f.socket(30, 5, "222")
			f.table(10, "tcp", c.v4...)
			f.table(10, "tcp6", c.v6...)
			q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
			if c.want == nil {
				wantNoPeer(t, f, q, ErrPeerAmbiguous)
				return
			}
			wantPeer(t, f, q, c.want...)
		})
	}
}

// TestLocalPeerInbound: a traced server's client is the holder of the
// live socket with the reversed 4-tuple; a client already gone is not
// guessed, not even from a listener on its port.
func TestLocalPeerInbound(t *testing.T) {
	f := peerHost(t)
	f.proc(40, 40, 1, 'S', 400, "/usr/bin/client")
	f.socket(40, 3, "444")
	q := outbound("127.0.0.1:8080", "127.0.0.1:40000")
	q.Inbound = true
	f.table(10, "tcp",
		sockRow{"127.0.0.1:8080", "127.0.0.1:40000", "01", "900", 0},
		sockRow{"127.0.0.1:40000", "127.0.0.1:8080", "01", "444", 0})
	wantPeer(t, f, q, 40)
	f.table(10, "tcp",
		sockRow{"127.0.0.1:40000", "0.0.0.0:0", "0A", "111", 0},
		sockRow{"127.0.0.1:40000", "127.0.0.1:8080", "06", "0", 0})
	wantNoPeer(t, f, q, ErrPeerGone)
}

// TestLocalPeerIPv6: an IPv6 address counts if if_inet6 lists it. A
// link-local one that a single interface owns still leads to no listener
// (TestLinkLocalNeedsItsLink).
func TestLocalPeerIPv6(t *testing.T) {
	const global = "20010db8000000000000000000000005 02 40 00 80     eth0\n"
	const link = "fe800000000000000000000000000001 %02x 40 20 80     %s\n"
	listener := sockRow{"[::]:8080", "[::]:0", "0A", "111", 0}
	f := peerHost(t)
	f.net(10, "if_inet6", global+fmt.Sprintf(link, 2, "eth0"))
	f.table(10, "tcp6", listener)
	wantPeer(t, f, outbound("[::1]:40000", "[::1]:8080"), 20)
	wantPeer(t, f, outbound("[2001:db8::5]:40000", "[2001:db8::5]:8080"), 20)
	wantNoPeer(t, f, outbound("[fe80::1]:40000", "[fe80::1]:8080"), ErrPeerUnproven)
	wantNoPeer(t, f, outbound("[2001:db8::5]:40000", "[2001:db8::9]:8080"), ErrPeerRemote)
	f.net(10, "if_inet6", global+fmt.Sprintf(link, 2, "eth0")+fmt.Sprintf(link, 3, "bond0"))
	wantNoPeer(t, f, outbound("[fe80::1]:40000", "[fe80::1]:8080"), ErrPeerRemote)
}

// TestLocalPeerRoutes: only a /32 host LOCAL entry of the Main or Local
// table is proof; an AnyIP prefix, another table's entry (a VRF's) and
// a broadcast address are not.
func TestLocalPeerRoutes(t *testing.T) {
	cases := map[string]string{
		"anyip": "Local:\n  |-- 10.0.0.0\n     /24 host LOCAL\n",
		"vrf":   "Main:\n  |-- 10.0.0.5\n     /32 host LOCAL\nId 100:\n  |-- 10.0.0.7\n     /32 host LOCAL\n",
		"bcast": "Local:\n  |-- 10.0.0.7\n     /32 link BROADCAST\n",
	}
	for name, trie := range cases {
		t.Run(name, func(t *testing.T) {
			f := peerHost(t)
			f.net(10, "fib_trie", trie)
			f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
			wantNoPeer(t, f, outbound("10.0.0.7:40000", "10.0.0.7:8080"), ErrPeerRemote)
		})
	}
}

// TestLocalPeerReusedPID: tables read through a pid that is no longer the
// traced incarnation say nothing about its namespace.
func TestLocalPeerReusedPID(t *testing.T) {
	f := peerHost(t)
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	q.StartNS = 99 * tickNS
	wantNoPeer(t, f, q, ErrPeerGone)
}

// TestLocalPeerManager: a socket only systemd holds names nobody; once
// its service holds it too, only the service is named. A listener no
// process holds (the kernel's own, an nfsd) names nobody either.
func TestLocalPeerManager(t *testing.T) {
	f := newFakeProc(t)
	f.proc(10, 10, 1, 'S', 100, "/usr/bin/a")
	f.netns(10, hostNS)
	f.proc(1, 1, 0, 'S', 1, "/usr/lib/systemd/systemd")
	f.socket(1, 40, "111")
	f.table(10, "tcp",
		sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0},
		sockRow{"0.0.0.0:2049", "0.0.0.0:0", "0A", "555", 0})
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	wantNoPeer(t, f, q, ErrManagerOnly)
	f.proc(50, 50, 1, 'S', 500, "/usr/bin/svc")
	f.socket(50, 3, "111")
	wantPeer(t, f, q, 50)
	wantNoPeer(t, f, outbound("127.0.0.1:40000", "127.0.0.1:2049"), ErrPeerGone)
}
