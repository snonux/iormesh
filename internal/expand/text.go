package expand

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/termsafe"
)

// WriteText prints a proposal as `iormeshctl expand` shows it: the
// candidates, then every skipped peer with its reason and evidence, each
// with the traced apps that reached it; a candidate that inherits family
// flags (decision #74) names them and the project they come from. Host
// names, app labels and the evidence quoting them come from the traces,
// so they pass through termsafe: a compromised server's comm must not
// drive the terminal. Skipped peers that differ in their port only are
// one entry (foldPorts); the JSON lists each.
func WriteText(w io.Writer, p Proposal) error {
	b := bufio.NewWriter(w)
	_, _ = fmt.Fprintf(b, "expand: %d to deploy, %d skipped (hop limit %d, %d of %d nodes registered)\n",
		len(p.Deploy), len(p.Skipped), p.Limits.MaxHops, p.Nodes, p.Limits.MaxNodes)
	if len(p.Deploy) > 0 {
		_, _ = fmt.Fprintln(b, "\ndeploy")
	}
	for _, c := range p.Deploy {
		_, _ = fmt.Fprintf(b, "  %-21s hop %d  %s  %s\n", addrPort(c.Peer), c.Hop, peerConns(c.Peer), c.Rule)
		if len(c.Flags) > 0 {
			_, _ = fmt.Fprintf(b, "      flags %s (project %s)\n", termsafe.String(strings.Join(c.Flags, " ")),
				termsafe.String(c.Projects[0]))
		}
		writeVia(b, c.Via)
	}
	if len(p.Skipped) > 0 {
		_, _ = fmt.Fprintln(b, "\nskipped")
	}
	for _, s := range foldPorts(p.Skipped) {
		_, _ = fmt.Fprintf(b, "  %-21s %-16s %s  %s\n", s.peer(), s.Reason, peerConns(s.Peer),
			termsafe.String(s.Evidence))
		writeVia(b, s.Via)
	}
	return b.Flush()
}

// foldFrom is how many skips of one address, reason and evidence are
// folded into one: a client that connected in shows a new ephemeral port
// per connection, thousands of them for one host.
const foldFrom = 3

// folded is one line of the skipped list: a skip, or ports skips of one
// address told as one.
type folded struct {
	Skip
	ports int
}

func (f folded) peer() string {
	if f.ports < foldFrom {
		return addrPort(f.Peer)
	}
	addr := f.Addr.String()
	if f.Addr.Is6() {
		addr = "[" + addr + "]"
	}
	return fmt.Sprintf("%s:* (%d ports)", addr, f.ports)
}

// foldPorts merges the skips with one address, reason and evidence, where
// there are foldFrom or more, at the first one's place: connections and
// each app's share are summed.
func foldPorts(skips []Skip) []folded {
	type key struct {
		addr             netip.Addr
		reason, evidence string
	}
	count := map[key]int{}
	of := func(s Skip) key { return key{s.Addr, s.Reason, s.Evidence} }
	for _, s := range skips {
		count[of(s)]++
	}
	var out []folded
	at := map[key]int{}
	for _, s := range skips {
		k := of(s)
		if n := count[k]; n < foldFrom {
			out = append(out, folded{s, 1})
			continue
		}
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			s.Via = slices.Clone(s.Via)
			out = append(out, folded{s, count[k]})
			continue
		}
		f := &out[i]
		f.Conns += s.Conns
		f.Other += s.Other
		for _, v := range s.Via {
			f.addVia(v)
		}
	}
	return out
}

// addVia adds v's connections to its app's entry.
func (f *folded) addVia(v Via) {
	for i := range f.Via {
		if f.Via[i].Host == v.Host && f.Via[i].App == v.App {
			f.Via[i].Conns += v.Conns
			return
		}
	}
	f.Via = append(f.Via, v)
}

// writeVia lists the apps that reached a peer, one per line.
func writeVia(b *bufio.Writer, via []Via) {
	for _, v := range via {
		app := v.App
		if app == "" {
			app = "-"
		}
		_, _ = fmt.Fprintf(b, "      via %s %s (%s)\n", termsafe.String(v.Host), termsafe.String(app),
			conns(v.Conns))
	}
}

// addrPort prints a peer as addr:port ([v6]:port); a half that recorded
// no peer prints as "-".
func addrPort(p Peer) string {
	if !p.Addr.IsValid() {
		return "-"
	}
	return netip.AddrPortFrom(p.Addr, p.Port).String()
}

// peerConns is a peer's connection count, with those folded in from
// per-connection skips (Peer.Other) named apart.
func peerConns(p Peer) string {
	if p.Other == 0 {
		return conns(p.Conns)
	}
	return fmt.Sprintf("%s (+%d set aside)", conns(p.Conns), p.Other)
}

func conns(n int) string {
	if n == 1 {
		return "1 conn"
	}
	return fmt.Sprintf("%d conns", n)
}
