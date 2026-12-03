package target

import (
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

// UDP peers (decision #56): a traced socket X with its end L, and the
// remote end R one of its datagram records names.

// udpHost is a namespace with the addresses 10.0.0.5 and 10.0.0.6 where
// pid 10 is traced and holds X (inode 900); pids 20, 21 and 30 are not
// traced. pid 20 holds sockets 111 and 113, pid 21 112, pid 30 114.
func udpHost(t *testing.T) fakeProc {
	f := newFakeProc(t)
	f.proc(10, 10, 1, 'S', 100, "/usr/bin/a")
	f.proc(20, 20, 1, 'S', 200, "/usr/bin/b")
	f.proc(21, 21, 1, 'S', 210, "/usr/bin/b")
	f.proc(30, 30, 1, 'S', 300, "/usr/bin/c")
	f.socket(10, 3, "900")
	f.socket(20, 5, "111")
	f.socket(20, 6, "113")
	f.socket(21, 5, "112")
	f.socket(30, 5, "114")
	f.net(10, "fib_trie", fibTrie("10.0.0.5", "10.0.0.6"))
	f.netns(10, hostNS)
	return f
}

// udpQuery is X's datagram from or to remote, X's end being local.
func udpQuery(local, remote string) PeerQuery {
	return PeerQuery{PID: 10, StartNS: 100 * tickNS, NetNS: hostNS, UDP: true, BootNS: bootClock(),
		Local: netip.MustParseAddrPort(local), Remote: netip.MustParseAddrPort(remote)}
}

// udpCase is one namespace's UDP tables, and what X's lookup of remote
// from local finds: the peer's pids, or err.
type udpCase struct {
	name          string
	v4, v6        []sockRow
	local, remote string
	want          []uint32
	err           error
}

func (c udpCase) run(t *testing.T) {
	t.Run(c.name, func(t *testing.T) {
		f := udpHost(t)
		f.table(10, "udp", c.v4...)
		f.table(10, "udp6", c.v6...)
		q := udpQuery(c.local, c.remote)
		if c.err != nil {
			wantNoPeer(t, f, q, c.err)
			return
		}
		wantPeer(t, f, q, c.want...)
	})
}

// unbound is an unconnected socket's remote end in udp, and in udp6.
const unbound, unbound6 = "0.0.0.0:0", "[::]:0"

// TestUDPPeerMirror (case 1): X and Y are connected to each other, at any
// address the namespace owns. Another socket on Y's port does not count,
// but a second socket at L connected to R that X does not hold does.
func TestUDPPeerMirror(t *testing.T) {
	for _, c := range []udpCase{
		{name: "loopback", v4: []sockRow{
			{"127.0.0.1:40000", "127.0.0.1:7000", "01", "900", 0},
			{"127.0.0.1:7000", "127.0.0.1:40000", "01", "111", 0},
			{"0.0.0.0:7000", unbound, "07", "114", 0}},
			local: "127.0.0.1:40000", remote: "127.0.0.1:7000", want: []uint32{20}},
		{name: "two own addresses", v4: []sockRow{
			{"10.0.0.5:40000", "10.0.0.6:7000", "01", "900", 0},
			{"10.0.0.6:7000", "10.0.0.5:40000", "01", "111", 0}},
			local: "10.0.0.5:40000", remote: "10.0.0.6:7000", want: []uint32{20}},
		{name: "a twin of X", v4: []sockRow{
			{"10.0.0.5:40000", "10.0.0.6:7000", "01", "900", 0},
			{"10.0.0.5:40000", "10.0.0.6:7000", "01", "114", 0},
			{"10.0.0.6:7000", "10.0.0.5:40000", "01", "111", 0}},
			local: "10.0.0.5:40000", remote: "10.0.0.6:7000", err: ErrPeerAmbiguous},
		{name: "a remote address", v4: []sockRow{
			{"10.0.0.5:40000", "192.0.2.1:7000", "01", "900", 0}},
			local: "10.0.0.5:40000", remote: "192.0.2.1:7000", err: ErrPeerRemote},
	} {
		c.run(t)
	}
}

// TestUDPPeerToService (case 2): X is connected to R, and the socket the
// kernel hands X's datagrams to is unconnected; over loopback or one
// address only.
func TestUDPPeerToService(t *testing.T) {
	for _, c := range []udpCase{
		{name: "loopback", v4: []sockRow{
			{"127.0.0.1:40000", "127.0.0.1:53", "01", "900", 0},
			{"127.0.0.1:53", unbound, "07", "111", 0}},
			local: "127.0.0.1:40000", remote: "127.0.0.1:53", want: []uint32{20}},
		{name: "one address", v4: []sockRow{
			{"10.0.0.5:40000", "10.0.0.5:53", "01", "900", 0},
			{"0.0.0.0:53", unbound, "07", "111", 0}},
			local: "10.0.0.5:40000", remote: "10.0.0.5:53", want: []uint32{20}},
		{name: "two own addresses", v4: []sockRow{
			{"10.0.0.5:40000", "10.0.0.6:53", "01", "900", 0},
			{"0.0.0.0:53", unbound, "07", "111", 0}},
			local: "10.0.0.5:40000", remote: "10.0.0.6:53", err: ErrPeerUnproven},
		{name: "IPv6 loopback", v6: []sockRow{
			{"[::1]:40000", "[::1]:53", "01", "900", 0},
			{"[::1]:53", unbound6, "07", "111", 0}},
			local: "[::1]:40000", remote: "[::1]:53", want: []uint32{20}},
		{name: "nobody", v4: []sockRow{
			{"127.0.0.1:40000", "127.0.0.1:53", "01", "900", 0}},
			local: "127.0.0.1:40000", remote: "127.0.0.1:53", err: ErrPeerGone},
	} {
		c.run(t)
	}
}

// TestUDPPeerClientOfX (case 3): a socket bound at R is connected to X's
// end, and X is the socket the kernel hands its datagrams to; X may be
// bound to a wildcard.
func TestUDPPeerClientOfX(t *testing.T) {
	for _, c := range []udpCase{
		{name: "wildcard server", v4: []sockRow{
			{"0.0.0.0:53", unbound, "07", "900", 0},
			{"127.0.0.1:40000", "127.0.0.1:53", "01", "111", 0}},
			local: "0.0.0.0:53", remote: "127.0.0.1:40000", want: []uint32{20}},
		{name: "a stub's own address", v4: []sockRow{
			{"127.0.0.53:53", unbound, "07", "900", 0},
			{"127.0.0.54:53", unbound, "07", "114", 0},
			{"127.0.0.1:40000", "127.0.0.53:53", "01", "111", 0}},
			local: "127.0.0.53:53", remote: "127.0.0.1:40000", want: []uint32{20}},
		{name: "one address", v4: []sockRow{
			{"0.0.0.0:53", unbound, "07", "900", 0},
			{"10.0.0.5:40000", "10.0.0.5:53", "01", "111", 0}},
			local: "0.0.0.0:53", remote: "10.0.0.5:40000", want: []uint32{20}},
		{name: "two own addresses", v4: []sockRow{
			{"0.0.0.0:53", unbound, "07", "900", 0},
			{"10.0.0.6:40000", "10.0.0.5:53", "01", "111", 0}},
			local: "0.0.0.0:53", remote: "10.0.0.6:40000", err: ErrPeerUnproven},
		{name: "another socket gets them", v4: []sockRow{
			{"0.0.0.0:53", unbound, "07", "900", 0},
			{"127.0.0.1:53", unbound, "07", "114", 0},
			{"127.0.0.1:40000", "127.0.0.1:53", "01", "111", 0}},
			local: "0.0.0.0:53", remote: "127.0.0.1:40000", err: ErrPeerUnproven},
		{name: "dual-stack server, IPv4 client", v4: []sockRow{
			{"127.0.0.1:40000", "127.0.0.1:53", "01", "111", 0}},
			v6:    []sockRow{{"[::]:53", unbound6, "07", "900", 0}},
			local: "[::]:53", remote: "127.0.0.1:40000", want: []uint32{20}},
	} {
		c.run(t)
	}
}

// TestUDPPeerUnconnected: with neither socket connected to the other,
// nothing ties them (decision #56, out).
func TestUDPPeerUnconnected(t *testing.T) {
	for _, c := range []udpCase{
		{name: "a sendto client of a server", v4: []sockRow{
			{"0.0.0.0:40000", unbound, "07", "900", 0},
			{"127.0.0.1:53", unbound, "07", "111", 0}},
			local: "0.0.0.0:40000", remote: "127.0.0.1:53", err: ErrPeerUnproven},
		{name: "a server's sendto client", v4: []sockRow{
			{"0.0.0.0:53", unbound, "07", "900", 0},
			{"0.0.0.0:40000", unbound, "07", "111", 0}},
			local: "0.0.0.0:53", remote: "127.0.0.1:40000", err: ErrPeerUnproven},
		{name: "X connected elsewhere", v4: []sockRow{
			{"127.0.0.1:40000", "127.0.0.1:9", "01", "900", 0},
			{"127.0.0.1:53", unbound, "07", "111", 0}},
			local: "127.0.0.1:40000", remote: "127.0.0.1:53", err: ErrPeerUnproven},
	} {
		c.run(t)
	}
}

// TestUDPPeerOrder: the socket of case 2 is the one the kernel scores
// best in the pass that decides (__udp4_lib_lookup, Linux 5.14).
func TestUDPPeerOrder(t *testing.T) {
	const local, remote = "127.0.0.1:40000", "127.0.0.1:53"
	x := sockRow{local, remote, "01", "900", 0}
	for _, c := range []udpCase{
		{name: "its own address before a wildcard", v4: []sockRow{x,
			{"0.0.0.0:53", unbound, "07", "114", 0},
			{"127.0.0.1:53", unbound, "07", "111", 0}}, want: []uint32{20}},
		{name: "IPv4 before dual-stack", v4: []sockRow{x, {"0.0.0.0:53", unbound, "07", "111", 0}},
			v6: []sockRow{{"[::]:53", unbound6, "07", "114", 0}}, want: []uint32{20}},
		{name: "only a dual-stack wildcard", v4: []sockRow{x},
			v6: []sockRow{{"[::]:53", unbound6, "07", "111", 0}}, err: ErrPeerUnproven},
		{name: "a mapped IPv4 bind", v4: []sockRow{x},
			v6: []sockRow{{"127.0.0.1:53", unbound6, "07", "111", 0}}, want: []uint32{20}},
		{name: "connected elsewhere does not match", v4: []sockRow{x,
			{"127.0.0.1:53", "127.0.0.1:9", "01", "114", 0},
			{"0.0.0.0:53", unbound, "07", "111", 0}}, want: []uint32{20}},
		{name: "two holders at one score", v4: []sockRow{x,
			{"0.0.0.0:53", unbound, "07", "111", 0},
			{"0.0.0.0:53", unbound, "07", "114", 0}}, err: ErrPeerAmbiguous},
		{name: "the kernel's own socket", v4: []sockRow{x,
			{"0.0.0.0:53", unbound, "07", "0", 0}}, err: ErrPeerGone},
		{name: "another port", v4: []sockRow{x,
			{"127.0.0.1:54", unbound, "07", "111", 0}}, err: ErrPeerGone},
	} {
		c.local, c.remote = local, remote
		c.run(t)
	}
}

// TestUDPPeerSameHolders: several sockets at the deciding score are one
// peer when the same processes hold each (the owner's answer, #56).
func TestUDPPeerSameHolders(t *testing.T) {
	const local, remote = "127.0.0.1:40000", "127.0.0.1:53"
	x := sockRow{local, remote, "01", "900", 0}
	group := []sockRow{x, {"0.0.0.0:53", unbound, "07", "111", 0}, {"0.0.0.0:53", unbound, "07", "113", 0}}
	for _, c := range []struct {
		name  string
		extra map[uint32]string // more fds: pid to inode
		want  []uint32
		err   error
	}{
		{"one process holds both", nil, []uint32{20}, nil},
		{"a child shares one", map[uint32]string{21: "113"}, nil, ErrPeerAmbiguous},
		{"a child shares both", map[uint32]string{21: "111", 30: "113"}, nil, ErrPeerAmbiguous},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := udpHost(t)
			for pid, ino := range c.extra {
				f.socket(pid, 9, ino)
			}
			f.table(10, "udp", group...)
			if c.err != nil {
				wantNoPeer(t, f, udpQuery(local, remote), c.err)
				return
			}
			wantPeer(t, f, udpQuery(local, remote), c.want...)
		})
	}
	t.Run("both shared alike", func(t *testing.T) {
		f := udpHost(t)
		f.socket(21, 9, "111")
		f.socket(21, 10, "113")
		f.table(10, "udp", group...)
		wantPeer(t, f, udpQuery(local, remote), 20, 21)
	})
}

// TestUDPPeerOwnEnd: X's row must be a socket of X's process, else its
// namespace is not shown to be the one read.
func TestUDPPeerOwnEnd(t *testing.T) {
	udpCase{name: "not X's", v4: []sockRow{
		{"127.0.0.1:40000", "127.0.0.1:53", "01", "114", 0},
		{"127.0.0.1:53", unbound, "07", "111", 0}},
		local: "127.0.0.1:40000", remote: "127.0.0.1:53", err: ErrPeerGone}.run(t)
}

// TestUDPPeerNoUnicast: a multicast or broadcast R, or a port of 0 (an
// ICMP ping socket's), starts nothing.
func TestUDPPeerNoUnicast(t *testing.T) {
	x := sockRow{"0.0.0.0:5353", unbound, "07", "900", 0}
	for _, c := range []udpCase{
		{name: "multicast", remote: "224.0.0.251:5353", err: ErrPeerRemote},
		{name: "broadcast", remote: "255.255.255.255:67", err: ErrPeerRemote},
		{name: "port 0", remote: "127.0.0.1:0", err: ErrPeerGone},
	} {
		c.v4, c.local = []sockRow{x}, "0.0.0.0:5353"
		c.run(t)
	}
}

// TestUDPPeerNAT: every case rules NAT out with conntrack's UDP lines
// (ct_seq_show, Linux 5.14), whichever end sent first; no conntrack at all
// is proof, IPVS is none.
func TestUDPPeerNAT(t *testing.T) {
	const line = "ipv4     2 udp      17 29 src=%s dst=%s sport=%d dport=%d packets=1 bytes=40 " +
		"src=%s dst=%s sport=%d dport=%d packets=1 bytes=40 mark=0 use=2\n"
	plain := fmt.Sprintf(line, "127.0.0.1", "127.0.0.1", 40000, 53, "127.0.0.1", "127.0.0.1", 53, 40000)
	reverse := fmt.Sprintf(line, "127.0.0.1", "127.0.0.1", 53, 40000, "127.0.0.1", "127.0.0.1", 40000, 53)
	redirected := fmt.Sprintf(line, "127.0.0.1", "127.0.0.1", 40000, 53, "127.0.0.1", "127.0.0.1", 5353, 40000)
	translated := fmt.Sprintf(line, "127.0.0.1", "127.0.0.1", 40000, 53, "172.17.0.2", "127.0.0.1", 53, 40000)
	other := fmt.Sprintf(line, "10.0.0.5", "10.0.0.9", 1, 2, "10.0.0.9", "10.0.0.5", 2, 1)
	tcp := strings.Replace(strings.Replace(plain, "udp      17 29", "tcp      6 9 ESTABLISHED", 1), "packets=1 bytes=40 ", "", 2)
	cases := []struct {
		name      string
		loaded    bool
		conntrack string // "-": no file
		ipvs, ok  bool
	}{
		{"conntrack not loaded", false, "-", false, true},
		{"conntrack tracks nothing here", true, "", false, true},
		{"entry is the plain mirror", true, other + plain, false, true},
		{"the service sent first", true, reverse, false, true},
		{"entry was redirected", true, redirected, false, false},
		{"entry was translated", true, translated, false, false},
		{"no entry for the flow", true, other, false, false},
		{"only a TCP entry", true, tcp, false, false},
		{"loaded but unreadable", true, "-", false, false},
		{"IPVS", false, "-", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := udpHost(t)
			f.table(10, "udp", sockRow{"127.0.0.1:40000", "127.0.0.1:53", "01", "900", 0},
				sockRow{"127.0.0.1:53", unbound, "07", "111", 0})
			if c.loaded {
				f.write(filepath.Join(f.root, "sys/net/netfilter"), "nf_conntrack_count", "0\n")
			}
			if c.conntrack != "-" {
				f.net(10, "nf_conntrack", c.conntrack)
			}
			if c.ipvs {
				f.net(10, "ip_vs", "IP Virtual Server version 1.2.1 (size=4096)\n")
			}
			q := udpQuery("127.0.0.1:40000", "127.0.0.1:53")
			if c.ok {
				wantPeer(t, f, q, 20)
			} else {
				wantNoPeer(t, f, q, ErrPeerUnproven)
			}
		})
	}
}

// TestUDPPeerNATClientOfX: in case 3 the flow's end at X is the one the
// client is connected to, not X's wildcard.
func TestUDPPeerNATClientOfX(t *testing.T) {
	f := udpHost(t)
	f.table(10, "udp", sockRow{"0.0.0.0:53", unbound, "07", "900", 0},
		sockRow{"127.0.0.1:40000", "127.0.0.1:53", "01", "111", 0})
	f.write(filepath.Join(f.root, "sys/net/netfilter"), "nf_conntrack_count", "0\n")
	f.net(10, "nf_conntrack", "ipv4     2 udp      17 29 src=127.0.0.1 dst=127.0.0.1 sport=40000 dport=53 "+
		"src=127.0.0.1 dst=127.0.0.1 sport=53 dport=40000 mark=0 use=2\n")
	wantPeer(t, f, udpQuery("0.0.0.0:53", "127.0.0.1:40000"), 20)
}

// TestUDPPeerReadTwice: no process is named on one read of the UDP tables
// (decision #49): a read after the search must give the same sockets, and
// a read that leaves out X's own row, which X's record shows to exist, is
// read once more.
func TestUDPPeerReadTwice(t *testing.T) {
	x := sockRow{"127.0.0.1:40000", "127.0.0.1:53", "01", "900", 0}
	service := sockRow{"127.0.0.1:53", unbound, "07", "111", 0}
	other := sockRow{"127.0.0.1:53", unbound, "07", "114", 0}
	q := udpQuery("127.0.0.1:40000", "127.0.0.1:53")
	t.Run("named after two reads", func(t *testing.T) {
		f := udpHost(t)
		reads := f.tableReads(10, "udp", []sockRow{x, service})
		wantPeer(t, f, q, 20)
		if reads() < 2 {
			t.Errorf("%d reads of the table, want at least 2", reads())
		}
	})
	t.Run("the service is gone at the second read", func(t *testing.T) {
		f := udpHost(t)
		f.tableReads(10, "udp", []sockRow{x, service}, []sockRow{x})
		wantNoPeer(t, f, q, ErrPeerGone)
	})
	t.Run("another socket took the port", func(t *testing.T) {
		f := udpHost(t)
		f.tableReads(10, "udp", []sockRow{x, service}, []sockRow{x, other})
		wantPeer(t, f, q, 30)
	})
	t.Run("X's own row left out once", func(t *testing.T) {
		f := udpHost(t)
		f.tableReads(10, "udp", []sockRow{service}, []sockRow{x, service})
		wantPeer(t, f, q, 20)
	})
}

// TestUDPPeerErrors: an unconnected pair says why.
func TestUDPPeerErrors(t *testing.T) {
	if !errors.Is(errUDPUnconnected, ErrPeerUnproven) {
		t.Fatal("errUDPUnconnected is not ErrPeerUnproven")
	}
}

// TestUDPSockets: both UDP tables are read, IPv6's with its dual-stack
// rows, whose mapped addresses are unmapped; a header and a row of the
// kernel's own (inode 0) are kept apart as the TCP tables' are.
func TestUDPSockets(t *testing.T) {
	f := newFakeProc(t)
	f.table(10, "udp",
		sockRow{"127.0.0.1:53", "0.0.0.0:0", "07", "111", 0},
		sockRow{"127.0.0.1:40000", "127.0.0.1:53", "01", "112", 1000})
	f.table(10, "udp6",
		sockRow{"[::]:5353", "[::]:0", "07", "113", 0},
		sockRow{"127.0.0.1:40001", "127.0.0.1:53", "01", "114", 0},
		sockRow{"[::]:4789", "[::]:0", "07", "0", 0})
	got, err := f.fs().udpSockets(10)
	if err != nil {
		t.Fatal(err)
	}
	want := []tcpSocket{
		{netip.MustParseAddrPort("127.0.0.1:53"), netip.MustParseAddrPort("0.0.0.0:0"), "07", "0", "111", false},
		{netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:53"), "01", "1000", "112", false},
		{netip.MustParseAddrPort("[::]:5353"), netip.MustParseAddrPort("[::]:0"), "07", "0", "113", true},
		{netip.MustParseAddrPort("127.0.0.1:40001"), netip.MustParseAddrPort("127.0.0.1:53"), "01", "0", "114", true},
		{netip.MustParseAddrPort("[::]:4789"), netip.MustParseAddrPort("[::]:0"), "07", "0", "0", true},
	}
	if len(got) != len(want) {
		t.Fatalf("udpSockets = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
