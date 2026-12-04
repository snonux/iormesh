package integrationtests

// Following UDP peers end to end (decision #56): a peer is followed only
// where a connect ties the two sockets. Every process but the tracer lives
// in a private network namespace of the mesh rig (localfollow_test.go).

import (
	"net"
	"path/filepath"
	"testing"
)

// udpHosts are the host's own addresses a client that binds none reaches
// from the same address: the destination is its own preferred source.
// A secondary address is left out: its local route's source was not read
// (decision #56). The tests add the primary addresses of a bond, a VLAN
// and a bridge where their modules are loaded (withLinks).
var udpHosts = map[string]string{"loopback": "127.0.0.1", "eth0": rigClientAddr, "vip": followVIP,
	"ipv6": followIPv6, "ipv6 loopback": "::1"}

// TestFollowLocalUDPOutbound: a service that ran before the session is
// followed when the target connects a UDP socket to it (case 2), at each
// of those addresses; its work from then on is traced, and an unrelated
// UDP service stays untraced.
func TestFollowLocalUDPOutbound(t *testing.T) {
	for name, host := range withLinks(t, udpHosts) {
		t.Run(name, func(t *testing.T) {
			f := newFollowRig(t, "-follow-local")
			followAddresses(t, f.rig)
			buildLinkOf(t, f.rig, name)
			service := net.JoinHostPort(host, followPort)
			a, b, other := f.local(), f.local(), f.local()
			b.do("udpserve " + service)
			other.do("udpserve 127.0.0.1:7009")
			f.trace(a)
			a.do("udpdial " + service)
			f.followed(b)
			path := filepath.Join(f.h.Tmp, "b.dat")
			b.do("write " + path)
			a.do("udpping")
			f.notFollowed(other)
			a.exit()
			run := f.end(a, b)
			assertWrote(t, run, b, path)
		})
	}
}

// TestFollowLocalUDPInbound: a client that ran before the session and
// connects a UDP socket to the target's unconnected one is followed when
// the target answers it (case 3), at each of those addresses.
func TestFollowLocalUDPInbound(t *testing.T) {
	for name, host := range withLinks(t, udpHosts) {
		t.Run(name, func(t *testing.T) {
			f := newFollowRig(t, "-follow-local")
			followAddresses(t, f.rig)
			buildLinkOf(t, f.rig, name)
			service := net.JoinHostPort(host, followPort)
			s, c := f.local(), f.local()
			s.do("udpserve " + service)
			f.trace(s)
			c.do("udpdial " + service)
			f.followed(c)
			path := filepath.Join(f.h.Tmp, "c.dat")
			c.do("write " + path)
			s.exit()
			run := f.end(s, c)
			assertWrote(t, run, c, path)
		})
	}
}

// TestFollowLocalUDPMirror: two sockets connected to each other between
// two different own addresses (case 1): either side, traced, leads to the
// other.
func TestFollowLocalUDPMirror(t *testing.T) {
	one, two := net.JoinHostPort(rigClientAddr, followPort), net.JoinHostPort("10.231.0.7", "7002")
	for _, traceFirst := range []bool{true, false} {
		name := map[bool]string{true: "the first side traced", false: "the second side traced"}[traceFirst]
		t.Run(name, func(t *testing.T) {
			f := newFollowRig(t, "-follow-local")
			followAddresses(t, f.rig)
			first, second := f.local(), f.local()
			traced, peer := first, second
			if !traceFirst {
				traced, peer = second, first
			}
			peerArg, tracedArg := two+" "+one, one+" "+two
			if !traceFirst {
				peerArg, tracedArg = tracedArg, peerArg
			}
			peer.do("udppair " + peerArg)
			f.trace(traced)
			traced.do("udppair " + tracedArg)
			f.followed(peer)
			traced.exit()
			f.end(traced, peer)
		})
	}
}

// TestFollowLocalUDPNotProven: what no connect ties, what the kernel may
// hand to either of two processes, and what is remote is not followed,
// while a proven peer of the same target is.
func TestFollowLocalUDPNotProven(t *testing.T) {
	cases := map[string]func(f *followRig, a *meshNodeProc) []*meshNodeProc{
		"an unconnected client of a service": func(f *followRig, a *meshNodeProc) []*meshNodeProc {
			b := f.local()
			b.do("udpserve 127.0.0.1:" + followPort)
			a.do("udpsend 127.0.0.1:" + followPort)
			return []*meshNodeProc{b}
		},
		"an unconnected client of the target": func(f *followRig, a *meshNodeProc) []*meshNodeProc {
			c := f.local()
			a.do("udpserve 127.0.0.1:7010")
			c.do("udpsend 127.0.0.1:7010")
			return []*meshNodeProc{c}
		},
		"a SO_REUSEPORT group of two processes": func(f *followRig, a *meshNodeProc) []*meshNodeProc {
			b1, b2 := f.local(), f.local()
			b1.do("udpreuse 127.0.0.1:" + followPort)
			b2.do("udpreuse 127.0.0.1:" + followPort)
			a.do("udpdial 127.0.0.1:" + followPort)
			return []*meshNodeProc{b1, b2}
		},
		"two own addresses without a mirror": func(f *followRig, a *meshNodeProc) []*meshNodeProc {
			b := f.local()
			b.do("udpserve 0.0.0.0:" + followPort)
			a.do("udpdial " + net.JoinHostPort(rigClientAddr, followPort) + " 10.231.0.7:0")
			return []*meshNodeProc{b}
		},
		"a remote service": func(f *followRig, a *meshNodeProc) []*meshNodeProc {
			b, remote := f.local(), f.node(f.rig.server)
			b.do("udpserve 0.0.0.0:" + followPort)
			remote.do("udpserve 0.0.0.0:" + followPort)
			a.do("udpdial " + net.JoinHostPort(rigServerAddr, followPort))
			return []*meshNodeProc{b, remote}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFollowRig(t, "-follow-local")
			followAddresses(t, f.rig)
			a, proven := f.local(), f.local()
			proven.do("udpserve 127.0.0.1:7009")
			f.trace(a)
			never := setup(f, a)
			a.do("udpdial 127.0.0.1:7009")
			f.followed(proven)
			f.notFollowed(never...)
			a.exit()
			f.end(a, proven)
		})
	}
}

// TestFollowLocalUDPShared: a service's socket that a child shares after a
// fork leads to both.
func TestFollowLocalUDPShared(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b := f.local(), f.local()
	child := &meshNodeProc{Workload: &Workload{PID: b.childPID("udpshare 127.0.0.1:" + followPort)}, t: t}
	f.trace(a)
	a.do("udpdial 127.0.0.1:" + followPort)
	f.followed(b, child)
	a.exit()
	f.end(a, b, child)
}

// TestFollowLocalUDPStub: a client of a stub resolver's address leads to
// the process bound there, whose two SO_REUSEPORT sockets count as one
// peer, and not to another process on the same port at another address.
func TestFollowLocalUDPStub(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, stub, other := f.local(), f.local(), f.local()
	stub.do("udpreuse 127.0.0.53:53")
	stub.do("udpreuse 127.0.0.53:53")
	other.do("udpserve 127.0.0.54:53")
	f.trace(a)
	a.do("udpdial 127.0.0.53:53")
	f.followed(stub)
	f.notFollowed(other)
	a.exit()
	f.end(a, stub)
}

// TestFollowLocalUDPOff: with the opt-out no UDP peer is followed, in
// either direction.
func TestFollowLocalUDPOff(t *testing.T) {
	f := newFollowRig(t, "-follow-local=false")
	a, b, c := f.local(), f.local(), f.local()
	b.do("udpserve 127.0.0.1:" + followPort)
	a.do("udpserve 127.0.0.1:7010")
	f.trace(a)
	a.do("udpdial 127.0.0.1:" + followPort)
	c.do("udpdial 127.0.0.1:7010")
	f.notFollowed(b, c)
	a.exit()
	f.end(a)
}
