package target

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// Which connections are proven to end on this host (decision #45, review
// of phase 1): owning the remote address alone is no proof.

// v6Addr is an if_inet6 line for addr, 32 hex digits.
func v6Addr(addr, ifindex, scope, flags, dev string) string {
	return addr + " " + ifindex + " 40 " + scope + " " + flags + "     " + dev + "\n"
}

const (
	hexABC  = "fe800000000000000000000000000abc"
	hexOne  = "fe800000000000000000000000000001"
	hexGlob = "20010db8000000000000000000000005"
)

// TestLinkLocalNeedsItsLink: a link-local connection is followed only
// while it lives, to its mirrored socket, if one interface alone has both
// addresses. A gateway with an address that another local link has too
// (docker0's fe80::1) is never taken for that link's listener, nor for
// the same addresses' connection there.
func TestLinkLocalNeedsItsLink(t *testing.T) {
	const src, dst = "[fe80::abc]:40000", "[fe80::1]:8080"
	listener := sockRow{"[::]:8080", "[::]:0", "0A", "111", 0}
	live := sockRow{dst, src, "01", "113", 0}
	pending := sockRow{dst, src, "01", "0", 0}
	here := v6Addr(hexABC, "02", "20", "80", "eth0") + v6Addr(hexOne, "02", "20", "80", "eth0")
	cases := []struct {
		name, addrs string
		rows        []sockRow
		follow      bool
	}{
		{"live on one link", here, []sockRow{listener, live}, true},
		{"not accepted yet", here, []sockRow{listener, pending}, false},
		{"closed", here, []sockRow{listener}, false},
		{"gateway's address on another link, closed", v6Addr(hexABC, "02", "20", "80", "eth0") +
			v6Addr(hexOne, "03", "20", "80", "docker0"), []sockRow{listener}, false},
		{"gateway's address on another link, live", v6Addr(hexABC, "02", "20", "80", "eth0") +
			v6Addr(hexOne, "03", "20", "80", "docker0"), []sockRow{listener, live}, false},
		{"remote address on two links", here + v6Addr(hexOne, "03", "20", "80", "docker0"), []sockRow{listener, live}, false},
		{"own address on two links", here + v6Addr(hexABC, "03", "20", "80", "docker0"), []sockRow{listener, live}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := peerHost(t)
			f.net(10, "if_inet6", c.addrs)
			f.table(10, "tcp6", c.rows...)
			got, err := localPeer(f, outbound(src, dst))
			if follow := len(got) == 1 && got[0].PID == 20; follow != c.follow || (err == nil) != c.follow {
				t.Fatalf("holders %v, %v; want followed: %v", got, err, c.follow)
			}
		})
	}
}

// TestLinkLocalVerdictNotShared: whether a link-local address is local
// depends on both ends, so it is never remembered for the remote address.
func TestLinkLocalVerdictNotShared(t *testing.T) {
	f, r, _ := resolverHost(t)
	f.net(10, "if_inet6", v6Addr(hexABC, "02", "20", "80", "eth0")+v6Addr(hexOne, "03", "20", "80", "docker0"))
	other, here := outbound("[fe80::abc]:40000", "[fe80::1]:8080"), outbound("[fe80::1]:40000", "[fe80::1]:8080")
	f.table(10, "tcp6", sockRow{"[fe80::1]:8080", "[fe80::1]:40000", "01", "113", 0})
	if res := r.Resolve([]PeerQuery{other}); !errors.Is(res[0].Err, ErrPeerRemote) {
		t.Fatalf("%+v, want ErrPeerRemote", res[0])
	}
	wantResolved(t, r, here, 1, 20)
}

// TestIPv6AddressState: the kernel's flags decide whether an address is
// in use: failed duplicate detection never, tentative only if optimistic,
// deprecated still. (if_addr.h; __ipv6_chk_addr_and_flags, Linux 5.14)
func TestIPv6AddressState(t *testing.T) {
	for flags, usable := range map[string]bool{
		"80": true,  // permanent
		"a0": true,  // permanent, deprecated
		"c4": true,  // permanent, tentative, optimistic
		"84": true,  // permanent, optimistic
		"40": false, // tentative
		"c0": false, // permanent, tentative
		"88": false, // permanent, dadfailed
		"c8": false, // permanent, tentative, dadfailed
		"cc": false, // permanent, tentative, optimistic, dadfailed
		"zz": false, // not a number
	} {
		t.Run(flags, func(t *testing.T) {
			f := peerHost(t)
			f.net(10, "if_inet6", v6Addr(hexGlob, "02", "00", flags, "eth0"))
			f.table(10, "tcp6", sockRow{"[::]:8080", "[::]:0", "0A", "111", 0})
			q := outbound("[2001:db8::5]:40000", "[2001:db8::5]:8080")
			if usable {
				wantPeer(t, f, q, 20)
				return
			}
			wantNoPeer(t, f, q, ErrPeerRemote)
		})
	}
}

// TestClosedNeedsOneAddress: a closed connection between two different
// addresses the host owns may have left it (a device-bound socket, a
// VRF, a policy rule), and is not followed. One within loopback or with
// one address at both ends is; a live one too, by its mirrored socket.
func TestClosedNeedsOneAddress(t *testing.T) {
	for _, c := range []struct {
		src, dst string
		follow   bool
	}{
		{"10.0.0.5:40000", "10.0.0.5:8080", true},
		{"127.0.0.1:40000", "127.0.0.2:8080", true},
		{"10.0.0.5:40000", "127.0.0.1:8080", true},
		{"10.0.0.5:40000", "10.0.0.7:8080", false},
		{"127.0.0.1:40000", "10.0.0.7:8080", false},
		{"[2001:db8::5]:40000", "[2001:db8::5]:8080", true},
		{"[2001:db8::6]:40000", "[2001:db8::5]:8080", false},
	} {
		t.Run(c.src+" "+c.dst, func(t *testing.T) {
			f := peerHost(t)
			f.net(10, "fib_trie", fibTrie("10.0.0.5", "10.0.0.7"))
			f.net(10, "if_inet6", v6Addr(hexGlob, "02", "00", "80", "eth0"))
			listener := sockRow{"[::]:8080", "[::]:0", "0A", "111", 0}
			f.table(10, "tcp6", listener)
			q := outbound(c.src, c.dst)
			if c.follow {
				wantPeer(t, f, q, 20)
			} else {
				wantNoPeer(t, f, q, ErrPeerUnproven)
			}
			f.table(10, "tcp6", listener, sockRow{c.dst, c.src, "01", "113", 0})
			wantPeer(t, f, q, 20)
		})
	}
}

// TestMirrorMustBeAlone: two sockets with the mirrored addresses (in two
// VRFs, say) do not tell which one is the connection's.
func TestMirrorMustBeAlone(t *testing.T) {
	f := peerHost(t)
	const src, dst = "10.0.0.5:40000", "10.0.0.5:8080"
	f.table(10, "tcp", sockRow{dst, src, "01", "113", 0}, sockRow{dst, src, "01", "114", 0})
	wantNoPeer(t, f, outbound(src, dst), ErrPeerAmbiguous)
}

// TestEmptyConntrackExpires: an empty conntrack table rules NAT out only
// while an entry of the connection could not have expired yet.
func TestEmptyConntrackExpires(t *testing.T) {
	const recorded = 1000 * uint64(time.Second)
	for name, c := range map[string]struct {
		record, now uint64
		err         error
	}{
		"fresh":         {recorded, recorded + uint64(conntrackFresh) - 1, nil},
		"old":           {recorded, recorded + uint64(conntrackFresh), ErrPeerUnproven},
		"clock unknown": {recorded, 0, ErrPeerUnproven},
		"time unknown":  {0, recorded, ErrPeerUnproven},
	} {
		t.Run(name, func(t *testing.T) {
			f, r, _ := resolverHost(t)
			f.write(filepath.Join(f.root, "sys/net/netfilter"), "nf_conntrack_count", "0\n")
			f.net(10, "nf_conntrack", "")
			r.bootNow = func() uint64 { return c.now }
			q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
			q.BootNS = c.record
			if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, c.err) {
				t.Fatalf("%+v, want error %v", res[0], c.err)
			}
		})
	}
}
