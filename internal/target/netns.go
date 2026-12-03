package target

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// What a process's network namespace looks like from outside, read
// through its /proc/<pid>/net (decision #45). Nothing here enters the
// namespace or depends on an interface's name.

// tcpEstablishedState is the st column of an ESTABLISHED socket in
// /proc/net/tcp{,6}.
const tcpEstablishedState = "01"

// linkLocalScope is if_inet6's scope column of a link-local address.
const linkLocalScope = "20"

// tcpSocket is one line of /proc/net/tcp or tcp6, or of udp or udp6, whose
// leading columns are the same (udp4_format_sock, __ip6_dgram_sock_seq_show,
// Linux 5.14). Its addresses are unmapped; v6 says which table, so which
// family, it is of.
type tcpSocket struct {
	local, remote     netip.AddrPort
	state, uid, inode string
	v6                bool
}

// eachLine calls fn with the lines of pid's net/name until fn returns
// false. A missing file (no IPv6, a module not loaded) has no lines.
func (p ProcFS) eachLine(pid uint32, name string, fn func(line string) bool) error {
	f, err := os.Open(p.path(pid, filepath.Join("net", name)))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return scanLines(f, fn)
}

func scanLines(r io.Reader, fn func(line string) bool) error {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if !fn(sc.Text()) {
			return nil
		}
	}
	return sc.Err()
}

// tcpSockets returns the TCP sockets of pid's network namespace.
func (p ProcFS) tcpSockets(pid uint32) ([]tcpSocket, error) {
	return p.socketTables(pid, "tcp", "tcp6")
}

// udpSockets returns the UDP sockets of pid's network namespace (decision
// #56). The IPv4 table lists only IPv4 sockets, the IPv6 one the
// dual-stack ones too (udp_get_first filters by family). A connected
// socket has state 01 and its remote end, an unconnected one 07 and none.
func (p ProcFS) udpSockets(pid uint32) ([]tcpSocket, error) {
	return p.socketTables(pid, "udp", "udp6")
}

// socketTables returns the rows of pid's net/v4 and net/v6 tables, in
// that order. A line that does not parse (the header) is skipped.
func (p ProcFS) socketTables(pid uint32, v4, v6 string) ([]tcpSocket, error) {
	var socks []tcpSocket
	for _, name := range []string{v4, v6} {
		err := p.eachLine(pid, name, func(line string) bool {
			if s, ok := parseSocket(line); ok {
				s.v6 = name == v6
				socks = append(socks, s)
			}
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	return socks, nil
}

// parseSocket parses "sl local rem st tx:rx tr:when retrnsmt uid timeout
// inode …".
func parseSocket(line string) (tcpSocket, bool) {
	f := strings.Fields(line)
	if len(f) < 10 {
		return tcpSocket{}, false
	}
	local, ok1 := parseHexAddr(f[1])
	remote, ok2 := parseHexAddr(f[2])
	return tcpSocket{local: local, remote: remote, state: f[3], uid: f[7], inode: f[9]}, ok1 && ok2
}

// parseHexAddr parses "ADDR:PORT" of a socket table: ADDR is the address's
// 32-bit words, each printed as a number in host byte order.
func parseHexAddr(s string) (netip.AddrPort, bool) {
	a, port, ok := strings.Cut(s, ":")
	n, perr := strconv.ParseUint(port, 16, 16)
	raw, herr := hex.DecodeString(a)
	if !ok || perr != nil || herr != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(raw[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	addr, ok := netip.AddrFromSlice(raw)
	return unmapped(netip.AddrPortFrom(addr, uint16(n))), ok
}

// ownedAddrs are the addresses a network namespace owns, as its kernel
// lists them, whatever interface they are on. A link-local IPv6 address
// means something only on its link: links has the interface index of each
// one, or "" for one that several interfaces have.
type ownedAddrs struct {
	all   map[netip.Addr]bool
	links map[netip.Addr]string
}

func (p ProcFS) ownAddrs(pid uint32) (*ownedAddrs, error) {
	o := &ownedAddrs{all: map[netip.Addr]bool{}, links: map[netip.Addr]string{}}
	if err := p.ownIPv4(pid, o.all); err != nil {
		return nil, err
	}
	return o, p.ownIPv6(pid, o)
}

// owns reports whether the namespace owns remote, for a connection from
// local. The kernel sends from a link-local address only on the link that
// has it, so one interface that alone has both is the connection's. A
// gateway's address that another link here has too is not this host's.
func (o *ownedAddrs) owns(local, remote netip.Addr) bool {
	if isLinkLocal(remote) {
		link := o.links[remote]
		return link != "" && o.links[local] == link
	}
	return o.all[remote]
}

// isLinkLocal reports whether a is an IPv6 address of one link. IPv4's
// (169.254/16) is an ordinary address to the kernel's routing.
func isLinkLocal(a netip.Addr) bool { return a.Is6() && a.IsLinkLocalUnicast() }

// ownIPv4 adds the "/32 host LOCAL" entries of fib_trie's Main and Local
// tables: every address of every interface has one. A wider local route
// (AnyIP) names no address, and another table's (a VRF's, a TPROXY
// rule's) applies only to some of the traffic: neither is proof. An
// entry follows the "|-- ADDR" line it belongs to.
func (p ProcFS) ownIPv4(pid uint32, addrs map[netip.Addr]bool) error {
	main, at := false, netip.Addr{}
	return p.eachLine(pid, "fib_trie", func(line string) bool {
		f := strings.Fields(line)
		switch {
		case line != "" && line[0] != ' ': // "Main:", "Local:", "Id 100:"
			main, at = line == "Main:" || line == "Local:", netip.Addr{}
		case len(f) == 2 && f[0] == "|--":
			at, _ = netip.ParseAddr(f[1])
		case main && at.IsValid() && len(f) == 3 && f[0] == "/32" && f[1] == "host" && f[2] == "LOCAL":
			addrs[at] = true
		}
		return true
	})
}

// ownIPv6 adds if_inet6's addresses ("ADDR ifindex plen scope flags
// name") that are in use (ipv6Usable). One still listed but unusable
// keeps a link-local address from being one interface's alone.
func (p ProcFS) ownIPv6(pid uint32, o *ownedAddrs) error {
	return p.eachLine(pid, "if_inet6", func(line string) bool {
		f := strings.Fields(line)
		if len(f) < 6 {
			return true
		}
		raw, err := hex.DecodeString(f[0])
		addr, ok := netip.AddrFromSlice(raw)
		usable := ipv6Usable(f[4])
		_, seen := o.links[addr]
		switch {
		case err != nil || !ok:
		case f[3] == linkLocalScope && (seen || !usable):
			o.links[addr] = ""
		case f[3] == linkLocalScope:
			o.links[addr] = f[1]
		case usable:
			o.all[addr] = true
		}
		return true
	})
}

// The address flags of if_inet6's flags column that decide whether the
// kernel uses an address (uapi/linux/if_addr.h). It prints the low 8 bits,
// which hold them (if6_seq_show).
const (
	ifaOptimistic = 0x04
	ifaDADFailed  = 0x08
	ifaTentative  = 0x40
)

// ipv6Usable reports whether an address with the flags column flags is in
// use, as the kernel's own check does (__ipv6_chk_addr_and_flags, Linux
// 5.14): not while tentative, unless optimistic (RFC 4429). One whose
// duplicate detection failed is another host's, whatever else it is. A
// deprecated one still is this host's.
func ipv6Usable(flags string) bool {
	f, err := strconv.ParseUint(flags, 16, 32)
	if err != nil || f&ifaDADFailed != 0 {
		return false
	}
	return f&ifaTentative == 0 || f&ifaOptimistic != 0
}

// conntrackFresh is how long after its record an unlisted connection
// shows that conntrack does not track its namespace. Its entry would
// still be there: by default the kernel keeps a reset connection's for
// 10 s, any other closed one's for longer.
const conntrackFresh = 2 * time.Second

// notTranslated returns nil if no NAT in pid's network namespace can have
// redirected q's closed outbound connection, or q's UDP flow, else
// ErrPeerUnproven. It is asked at the boot time now, 0 if unknown.
// netfilter's NAT needs a conntrack entry, which outlives the connection
// by some seconds, and a UDP flow's last datagram by 30 s, the default
// nf_conntrack_udp_timeout (decision #56); a lower sysctl only lets the
// entry go sooner, so the check then finds none and fails closed. A UDP flow's entry may have either end as its first
// sender, its original direction. IPVS keeps its own state, so with IPVS there
// nothing is proven.
func (p ProcFS) notTranslated(pid uint32, q PeerQuery, now uint64) error {
	if _, err := os.Stat(p.path(pid, "net/ip_vs")); err == nil {
		return ErrPeerUnproven
	}
	if _, err := os.Stat(filepath.Join(p.Root, "sys/net/netfilter/nf_conntrack_count")); os.IsNotExist(err) {
		return nil // conntrack is not loaded at all
	}
	if _, err := os.Stat(p.path(pid, "net/nf_conntrack")); err != nil {
		return fmt.Errorf("%w: conntrack's table is not readable", ErrPeerUnproven)
	}
	entries, plain, translated := 0, false, false
	proto := "tcp"
	if q.UDP {
		proto = "udp"
	}
	err := p.eachLine(pid, "nf_conntrack", func(line string) bool {
		entries++
		orig, reply, ok := conntrackTuples(line, proto)
		if ok && (orig == [2]netip.AddrPort{q.Local, q.Remote} ||
			(q.UDP && orig == [2]netip.AddrPort{q.Remote, q.Local})) {
			mirror := reply == [2]netip.AddrPort{orig[1], orig[0]}
			plain, translated = plain || mirror, translated || !mirror
		}
		return !translated
	})
	// An empty table tracks nothing in this namespace, so no NAT either,
	// while the connection's entry could not have expired yet. In one
	// that does track, a missing entry proves nothing.
	fresh := q.BootNS != 0 && now != 0 && now < q.BootNS+uint64(conntrackFresh)
	if err != nil || translated || (!plain && (entries > 0 || !fresh)) {
		return ErrPeerUnproven
	}
	return nil
}

// conntrackTuples returns the original and the reply direction of an entry
// of nf_conntrack of the protocol proto ("tcp", "udp"), each as source and
// destination. The line is ct_seq_show's (Linux 5.14): the family, its
// number, the protocol's name and number, then key=value words, of which
// src, dst, sport and dport come once for each direction.
func conntrackTuples(line, proto string) (orig, reply [2]netip.AddrPort, ok bool) {
	var vals []string
	f := strings.Fields(line)
	if len(f) < 3 || f[2] != proto {
		return orig, reply, false
	}
	for _, w := range f {
		k, v, _ := strings.Cut(w, "=")
		switch k {
		case "src", "dst", "sport", "dport":
			vals = append(vals, v)
		}
	}
	if len(vals) != 8 {
		return orig, reply, false
	}
	orig, ok1 := parseTuple(vals[:4])
	reply, ok2 := parseTuple(vals[4:])
	return orig, reply, ok1 && ok2
}

// parseTuple parses a direction's src, dst, sport and dport.
func parseTuple(v []string) (t [2]netip.AddrPort, ok bool) {
	for i := range t {
		addr, aerr := netip.ParseAddr(v[i])
		port, perr := strconv.ParseUint(v[2+i], 10, 16)
		if aerr != nil || perr != nil {
			return t, false
		}
		t[i] = netip.AddrPortFrom(addr, uint16(port))
	}
	return t, true
}
