package cli

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// udpRecord is the socket address record of pid's call id on a datagram
// socket of family (2 or 10) with the ends local and remote ("" for an
// unconnected socket's none) and the address argument arg ("" for none).
func udpRecord(pid uint32, id types.TraceId, family uint32, local, remote, arg string) *types.SockAddrEvent {
	r := &types.SockAddrEvent{EventType: types.SOCK_ADDR_EVENT, TraceId: id, Time: 5, Pid: pid, Tid: pid, Fd: 5,
		Family: family, SockType: 2}
	put := func(s string, addr *[types.TCP_ADDR_LEN]byte, port *uint32) {
		if s == "" {
			return
		}
		ap := netip.MustParseAddrPort(s)
		*port = uint32(ap.Port())
		if family == 2 && ap.Addr().Is4() {
			a := ap.Addr().As4()
			copy(addr[:], a[:])
			return
		}
		a := ap.Addr().As16()
		copy(addr[:], a[:])
	}
	put(local, &r.LocalAddr, &r.LocalPort)
	put(remote, &r.RemoteAddr, &r.RemotePort)
	if arg != "" {
		r.ArgFamily = family
		put(arg, &r.ArgAddr, &r.ArgPort)
	}
	return r
}

// TestFollowDatagramTriggers: which socket address records of a traced
// process start a UDP lookup (decision #56), and with which ends: a
// datagram's address argument, else the connected remote end; a connect,
// marked as one; never a bind, a stream or unix socket, a port of 0, a
// multicast or broadcast end, or an unknown process's record.
func TestFollowDatagramTriggers(t *testing.T) {
	cases := []struct {
		name           string
		rec            *types.SockAddrEvent
		local, remote  string // "" for no lookup
		connect, isUDP bool
	}{
		{"sendto", udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:40000", "", "127.0.0.1:53"),
			"0.0.0.0:40000", "127.0.0.1:53", false, true},
		{"recvfrom", udpRecord(10, types.SYS_EXIT_RECVFROM, 2, "0.0.0.0:53", "", "127.0.0.1:40000"),
			"0.0.0.0:53", "127.0.0.1:40000", false, true},
		{"send on a connected socket", udpRecord(10, types.SYS_EXIT_SENDMSG, 2, "127.0.0.1:40000", "127.0.0.1:53", ""),
			"127.0.0.1:40000", "127.0.0.1:53", false, true},
		{"recvmmsg", udpRecord(10, types.SYS_EXIT_RECVMMSG, 2, "127.0.0.1:40000", "127.0.0.1:53", "127.0.0.1:53"),
			"127.0.0.1:40000", "127.0.0.1:53", false, true},
		{"connect", udpRecord(10, types.SYS_EXIT_CONNECT, 2, "127.0.0.1:40000", "127.0.0.1:53", "127.0.0.1:53"),
			"127.0.0.1:40000", "127.0.0.1:53", true, true},
		{"dual-stack, mapped", udpRecord(10, types.SYS_EXIT_RECVFROM, 10, "[::]:53", "", "[::ffff:127.0.0.1]:40000"),
			"[::]:53", "127.0.0.1:40000", false, true},
		{"IPv6", udpRecord(10, types.SYS_EXIT_SENDTO, 10, "[::1]:40000", "", "[::1]:53"),
			"[::1]:40000", "[::1]:53", false, true},
		{"bind", udpRecord(10, types.SYS_EXIT_BIND, 2, "0.0.0.0:53", "", "0.0.0.0:53"), "", "", false, false},
		{"port 0", udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:40000", "", "127.0.0.1:0"), "", "", false, false},
		{"multicast", udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:5353", "", "224.0.0.251:5353"), "", "", false, false},
		{"broadcast", udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:68", "", "255.255.255.255:67"), "", "", false, false},
		{"IPv6 multicast", udpRecord(10, types.SYS_EXIT_SENDTO, 10, "[::]:5353", "", "[ff02::fb]:5353"), "", "", false, false},
		{"no remote end", udpRecord(10, types.SYS_EXIT_RECVMSG, 2, "0.0.0.0:53", "", ""), "", "", false, false},
		{"unknown process", udpRecord(99, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:40000", "", "127.0.0.1:53"), "", "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{})
			ft.handle(c.rec)
			wantFlow(t, ft, c.local, c.remote, c.connect)
		})
	}
	t.Run("a stream socket", func(t *testing.T) {
		ft := newFollowTest(t, runConfig{})
		r := udpRecord(10, types.SYS_EXIT_SENDTO, 2, "127.0.0.1:40000", "127.0.0.1:8080", "")
		r.SockType = 1
		ft.handle(r)
		wantFlow(t, ft, "", "", false)
	})
	t.Run("a unix socket", func(t *testing.T) {
		ft := newFollowTest(t, runConfig{})
		r := udpRecord(10, types.SYS_EXIT_SENDTO, 2, "", "", "")
		r.Family = 1
		ft.handle(r)
		wantFlow(t, ft, "", "", false)
	})
}

// wantFlow fails unless the finder waits for exactly the UDP lookup of
// pid 10's flow from local to remote, or for none if local is "".
func wantFlow(t *testing.T, ft *followTest, local, remote string, connect bool) {
	t.Helper()
	pending := ft.s.local.finder.pending
	if local == "" {
		if len(pending) != 0 {
			t.Fatalf("looked up %v, want nothing", pending)
		}
		return
	}
	if len(pending) != 1 {
		t.Fatalf("looked up %v, want one flow", pending)
	}
	for q := range pending {
		if !q.UDP || q.Connect != connect || q.PID != 10 || q.StartNS != 1 ||
			q.Local != netip.MustParseAddrPort(local) || q.Remote != netip.MustParseAddrPort(remote) {
			t.Fatalf("query %+v, want UDP %s - %s, connect %v, of pid 10", q, local, remote, connect)
		}
	}
}

// TestFollowDatagramOnce: one flow is asked about at most once in
// udpFlowFor, however many datagrams it moves; another flow, or the same
// one later, is asked about again.
func TestFollowDatagramOnce(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	now := time.Unix(1000, 0)
	ft.s.local.now = func() time.Time { return now }
	send := func(dst string) {
		ft.handle(udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:40000", "", dst))
	}
	take := func() int {
		n := len(ft.s.local.finder.pending)
		clear(ft.s.local.finder.pending) // the worker took them
		return n
	}
	for range 100 {
		send("127.0.0.1:53")
	}
	if n := take(); n != 1 {
		t.Fatalf("100 datagrams of one flow: %d lookups, want 1", n)
	}
	send("127.0.0.1:53")
	send("127.0.0.1:54")
	if n := take(); n != 1 {
		t.Fatalf("an old flow and a new one: %d lookups, want 1", n)
	}
	now = now.Add(udpFlowFor)
	send("127.0.0.1:53")
	if n := take(); n != 1 {
		t.Fatalf("the flow after %v: %d lookups, want 1", udpFlowFor, n)
	}
}

// TestFollowDatagramBounded: the flows remembered are bounded.
func TestFollowDatagramBounded(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	for port := range maxUDPFlows + 10 {
		ft.handle(udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:40000", "", netip.AddrPortFrom(
			netip.MustParseAddr("127.0.0.1"), uint16(1000+port)).String()))
		clear(ft.s.local.finder.pending)
	}
	if n := len(ft.s.local.flows); n > maxUDPFlows {
		t.Fatalf("%d flows remembered, want at most %d", n, maxUDPFlows)
	}
}

// TestFollowDatagramReveals: a UDP lookup's peer is followed, and the line
// names the flow as a UDP one.
func TestFollowDatagramReveals(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	q := target.PeerQuery{PID: 10, StartNS: ft.start(10), UDP: true,
		Local: netip.MustParseAddrPort("127.0.0.1:40000"), Remote: netip.MustParseAddrPort("127.0.0.1:53")}
	ft.result(target.PeerResult{Query: q, Holders: []target.Holder{{PID: 20, StartNS: ft.start(20)}}})
	ft.wantAdded(20)
	ft.wantLog(1, "following pid 20 (hop 1): UDP flow 127.0.0.1:40000 - 127.0.0.1:53 of pid 10")
}

// TestPeerFinderRetriesConnect: a UDP connect is looked up again while it
// is not proven, a bounded number of times, as its first datagram may be
// what makes conntrack's entry (decision #56); a datagram's lookup is not.
func TestPeerFinderRetriesConnect(t *testing.T) {
	udp := func(connect bool) target.PeerQuery {
		q := connTo(40000, 53, false)
		q.UDP, q.Connect = true, connect
		return q
	}
	t.Run("found on a later try", func(t *testing.T) {
		tries := 0
		f := &fakeResolver{answer: func(q target.PeerQuery) target.PeerResult {
			if tries++; tries < 3 {
				return target.PeerResult{Query: q, Err: target.ErrPeerUnproven}
			}
			return found(q)
		}}
		p := testFinder(t, f)
		p.find(udp(true))
		var res []target.PeerResult
		waitFor(t, "the peer", func() bool {
			got, _ := p.collect()
			res = append(res, got...)
			return len(res) > 0 && len(res[len(res)-1].Holders) == 1
		})
	})
	for _, c := range []struct {
		name    string
		q       target.PeerQuery
		answer  error
		answers int
	}{
		{"a connect, given up", udp(true), target.ErrPeerUnproven, maxPeerTries},
		{"a datagram", udp(false), target.ErrPeerUnproven, 1},
		{"a connect without a peer", udp(true), target.ErrPeerGone, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeResolver{answer: func(q target.PeerQuery) target.PeerResult {
				return target.PeerResult{Query: q, Err: c.answer}
			}}
			p := testFinder(t, f)
			p.find(c.q)
			waitFor(t, "the lookups", func() bool { return len(f.asked()) == c.answers })
			time.Sleep(20 * p.retryEvery)
			if n := len(f.asked()); n != c.answers {
				t.Fatalf("%d lookups, want %d", n, c.answers)
			}
		})
	}
}

// TestPeerFinderHoldsConnectVerdict: a UDP connect that is retried hands
// the loop no result until it is proven or its last try failed, so its
// "not proven" line does not come before the peer is followed (review of
// task sq4; conntrack makes its entry with the first datagram, which
// matters where conntrack tracks, as with firewalld on el9).
func TestPeerFinderHoldsConnectVerdict(t *testing.T) {
	q := connTo(40000, 53, false)
	q.UDP, q.Connect = true, true
	collect := func(p *peerFinder, done func([]target.PeerResult) bool) []target.PeerResult {
		var res []target.PeerResult
		waitFor(t, "the results", func() bool {
			got, _ := p.collect()
			res = append(res, got...)
			return done(res)
		})
		return res
	}
	t.Run("proven on a later try", func(t *testing.T) {
		tries := 0
		f := &fakeResolver{answer: func(q target.PeerQuery) target.PeerResult {
			if tries++; tries < 3 {
				return target.PeerResult{Query: q, Err: target.ErrPeerUnproven}
			}
			return found(q)
		}}
		p := testFinder(t, f)
		p.find(q)
		res := collect(p, func(res []target.PeerResult) bool { return len(res) > 0 })
		if len(res) != 1 || res[0].Err != nil {
			t.Fatalf("results %+v, want only the proven one", res)
		}
	})
	t.Run("given up", func(t *testing.T) {
		f := &fakeResolver{answer: func(q target.PeerQuery) target.PeerResult {
			return target.PeerResult{Query: q, Err: target.ErrPeerUnproven}
		}}
		p := testFinder(t, f)
		p.find(q)
		res := collect(p, func([]target.PeerResult) bool { return len(f.asked()) == maxPeerTries })
		time.Sleep(20 * p.retryEvery)
		more, _ := p.collect()
		if res = append(res, more...); len(res) != 1 || !errors.Is(res[0].Err, target.ErrPeerUnproven) {
			t.Fatalf("results %+v of %d tries, want one, the last try's", res, maxPeerTries)
		}
	})
}

// TestFollowDatagramOff: a session that does not follow looks nothing up.
func TestFollowDatagramOff(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.s.local = nil
	if err := ft.s.handle(udpRecord(10, types.SYS_EXIT_SENDTO, 2, "0.0.0.0:40000", "", "127.0.0.1:53")); err != nil {
		t.Fatal(err)
	}
}
