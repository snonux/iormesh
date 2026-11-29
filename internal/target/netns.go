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
)

// What a process's network namespace looks like from outside, read
// through its /proc/<pid>/net (decision #45). Nothing here enters the
// namespace or depends on an interface's name.

// tcpEstablishedState is the st column of an ESTABLISHED socket in
// /proc/net/tcp{,6}.
const tcpEstablishedState = "01"

// linkLocalScope is if_inet6's scope column of a link-local address.
const linkLocalScope = "20"

// tcpSocket is one line of /proc/net/tcp or tcp6. Its addresses are
// unmapped; v6 says which table, so which family, it is of.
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

// tcpSockets returns the TCP sockets of pid's network namespace. A line
// that does not parse (the header) is skipped.
func (p ProcFS) tcpSockets(pid uint32) ([]tcpSocket, error) {
	var socks []tcpSocket
	for _, name := range []string{"tcp", "tcp6"} {
		err := p.eachLine(pid, name, func(line string) bool {
			if s, ok := parseSocket(line); ok {
				s.v6 = name == "tcp6"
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

// ownAddrs returns the addresses pid's network namespace owns, as its
// kernel lists them, whatever interface they are on.
func (p ProcFS) ownAddrs(pid uint32) (map[netip.Addr]bool, error) {
	addrs := map[netip.Addr]bool{}
	if err := p.ownIPv4(pid, addrs); err != nil {
		return nil, err
	}
	return addrs, p.ownIPv6(pid, addrs)
}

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
// name"). A link-local address means something only on its link, and the
// connection's records carry no scope id: it counts only if exactly one
// interface has it.
func (p ProcFS) ownIPv6(pid uint32, addrs map[netip.Addr]bool) error {
	links := map[netip.Addr]int{}
	err := p.eachLine(pid, "if_inet6", func(line string) bool {
		f := strings.Fields(line)
		if len(f) < 6 {
			return true
		}
		raw, err := hex.DecodeString(f[0])
		addr, ok := netip.AddrFromSlice(raw)
		switch {
		case err != nil || !ok:
		case f[3] == linkLocalScope:
			links[addr]++
		default:
			addrs[addr] = true
		}
		return true
	})
	for addr, n := range links {
		if n == 1 {
			addrs[addr] = true
		}
	}
	return err
}

// notTranslated returns nil if no NAT in pid's network namespace can have
// redirected q's closed outbound connection, else ErrPeerUnproven. netfilter's NAT needs a
// conntrack entry, which outlives the connection by seconds, and IPVS
// keeps its own state, so with IPVS there nothing is proven.
func (p ProcFS) notTranslated(pid uint32, q PeerQuery) error {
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
	err := p.eachLine(pid, "nf_conntrack", func(line string) bool {
		entries++
		orig, reply, ok := conntrackTuples(line)
		if ok && orig == [2]netip.AddrPort{q.Local, q.Remote} {
			mirror := reply == [2]netip.AddrPort{q.Remote, q.Local}
			plain, translated = plain || mirror, translated || !mirror
		}
		return !translated
	})
	// An empty table tracks nothing in this namespace, so no NAT either.
	// In one that does track, a missing entry proves nothing.
	if err != nil || translated || (!plain && entries > 0) {
		return ErrPeerUnproven
	}
	return nil
}

// conntrackTuples returns the original and the reply direction of a TCP
// entry of nf_conntrack, each as source and destination.
func conntrackTuples(line string) (orig, reply [2]netip.AddrPort, ok bool) {
	var vals []string
	f := strings.Fields(line)
	if len(f) < 3 || f[2] != "tcp" {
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
