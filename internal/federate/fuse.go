package federate

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"time"
)

// DefaultWindow bounds how far apart (wall clock) two halves' Established
// times may lie and still be candidates for each other. It only guards
// against the ISN clock wrapping (~275 s at 64 ns a tick), which could
// hand a later connection the same pair: the pair itself already tells
// reused 4-tuples apart (S2). Two minutes is far wider than any NTP
// offset and well inside one wrap. The window assumes NTP-disciplined
// hosts: two wall clocks skewed by more than it put the two ends of a
// connection outside each other's window, and both stay no_match.
const DefaultWindow = 2 * time.Minute

// Reasons a half stays unresolved. Every one is a fact about the traces,
// never a judgment call: the merge fuses only a unique, mutual match.
const (
	// ReasonNoRole: no record said whether the half connected or accepted,
	// so the key's SYN correction is unknown.
	ReasonNoRole = "no_role"
	// ReasonNoKey: no record at ESTABLISHED or later carried the tcp_sock
	// fields (a pre-M4 trace, or a connect that was never answered).
	ReasonNoKey = "no_key"
	// ReasonKeyConflict: the half's records rebuilt different keys.
	ReasonKeyConflict = "key_conflict"
	// ReasonNoMatch: no other trace has the key in the window — the far
	// end is untraced, or a sequence-randomizing firewall or SYN proxy
	// sits between the two (S2 "Limits"). No 4-tuple fallback: across
	// NAT and port reuse that would be a guess.
	ReasonNoMatch = "no_match"
	// ReasonAmbiguous: more than one partner has the key in the window.
	ReasonAmbiguous = "ambiguous"
	// ReasonPending: no_match so far, but the far end may still come:
	// the half lies in the build's last minute and another running
	// session's collected trace ends before it, so that session's next
	// segment, not collected yet, may hold the far end (Merge marks it,
	// pending.go; task cn4). It is not counted as unresolved: a later
	// build fuses it or calls it no_match.
	ReasonPending = "pending"
)

// Conn is one connection fused across traces: a client half and the
// server half that, alone among all halves, has the same ISN pair.
type Conn struct {
	ID             string // the merged conn_id both ends now share
	Key            ISNPair
	Client, Server Half
}

// CrossProject reports whether the two ends were traced by sessions of
// different projects: project A's app calling project B's (docs/milestones.md
// M4, "Build is project-aware").
func (c Conn) CrossProject() bool { return c.Client.Project != c.Server.Project }

// Unresolved is a half the merge could not fuse, and why.
type Unresolved struct {
	Half   Half
	Reason string
}

// Fusion is what Fuse found: fused connections sorted by ID, unresolved
// halves sorted by (host, conn_id). After Merge, an unresolved half's
// reason may be ReasonPending: not fused yet, and not counted as
// unresolved by the views and the service database.
type Fusion struct {
	Conns      []Conn
	Unresolved []Unresolved
	// Pairs are the ends of connections one session saw both ends of
	// (Half.Pair) that took other sessions' halves of the same socket as
	// aliases (foldPairs, decision #58), sorted by (host, conn_id, role):
	// no connection of their own, only names the merge renames.
	Pairs []Half
}

// Fuse pairs client and server halves by ISN pair. A client and a server
// fuse only when each is the other's single candidate: equal keys and
// Established times at most window apart, from one side only for a half
// whose socket was open before its session (Half.Before, countRun).
// Anything else — no key, no
// partner, or two — leaves every half involved unresolved, so a fused
// edge is always a fact and never a coin toss. The 4-tuples are not
// compared across hosts: NAT rewrites them. Within one host they are:
// first, the halves several sessions of the host reported for one
// socket, under different conn ids, fold into one (foldSessions), so a
// second session tracing the same process does not make its
// connections ambiguous.
func Fuse(halves []Half, window time.Duration) Fusion {
	var f Fusion
	// A negative window admits nothing rather than wrapping into a huge
	// unsigned one that would admit everything.
	ns := uint64(max(window, 0))
	groups := map[ISNPair][]Half{}
	for _, h := range foldSessions(halves, ns) {
		if h.Pair { // fused by its correlator; it only names aliases
			f.Pairs = append(f.Pairs, h)
			continue
		}
		if reason := unkeyed(h); reason != "" {
			f.Unresolved = append(f.Unresolved, Unresolved{h, reason})
			continue
		}
		groups[h.Key] = append(groups[h.Key], h)
	}
	for _, g := range groups {
		f.fuseGroup(g, ns)
	}
	slices.SortFunc(f.Conns, func(a, b Conn) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(f.Unresolved, func(a, b Unresolved) int {
		return cmp.Or(cmp.Compare(a.Half.Host, b.Half.Host),
			cmp.Compare(a.Half.ConnID, b.Half.ConnID))
	})
	return f
}

// unkeyed returns why h cannot take part in the join, or "".
func unkeyed(h Half) string {
	switch {
	case h.Role == "":
		return ReasonNoRole
	case h.KeyConflict:
		return ReasonKeyConflict
	case !h.HasKey:
		return ReasonNoKey
	}
	return ""
}

// fuseGroup fuses within one key's halves. Usually a group is one client
// and one server; more appear only after an ISN-clock wrap (kept apart
// by the window) or when something is wrong (reported as ambiguous).
// A hostile segment can put tens of thousands of halves on one key, so
// the group is never walked pairwise: candidates only need counting
// (0, 1 or more), and naming only when there is exactly one.
func (f *Fusion) fuseGroup(g []Half, window uint64) {
	m := countCandidates(g, window)
	for i, h := range g {
		switch c := m[i]; {
		case c.n == 0:
			f.Unresolved = append(f.Unresolved, Unresolved{h, ReasonNoMatch})
		case c.n > 1 || m[c.only].n > 1:
			f.Unresolved = append(f.Unresolved, Unresolved{h, ReasonAmbiguous})
		case h.Role == RoleClient: // a mutual single match, added once
			f.Conns = append(f.Conns, newConn(h, g[c.only]))
		}
	}
}

// candidates is how many opposite-role halves of the group lie within
// the window of one half, and, when n == 1, that one's index in g.
type candidates struct{ n, only int }

// roleSet is one role's halves of a group, as indexes into it, each part
// sorted by Established: exact are the halves whose connect or accept
// the trace saw, before those whose socket was open before their session
// (Half.Before).
type roleSet struct{ exact, before []int }

// countCandidates counts every half's candidates in O(n log n) time and
// O(n) memory: each role's halves sorted by Established, a half's
// candidates in each part of the other role's are one contiguous run,
// found by two binary searches. Unkeyed halves are already gone, so a
// role is client or server.
func countCandidates(g []Half, window uint64) []candidates {
	var clients, servers roleSet
	for i, h := range g {
		set := &servers
		if h.Role == RoleClient {
			set = &clients
		}
		if h.Before {
			set.before = append(set.before, i)
		} else {
			set.exact = append(set.exact, i)
		}
	}
	byTime := func(a, b int) int { return cmp.Compare(g[a].Established, g[b].Established) }
	for _, s := range [][]int{clients.exact, clients.before, servers.exact, servers.before} {
		slices.SortFunc(s, byTime)
	}
	m := make([]candidates, len(g))
	countRun(g, clients, servers, window, m)
	countRun(g, servers, clients, window, m)
	return m
}

// countRun fills m for each half of own from opp. Two exact halves are
// candidates when their Established times differ by at most window. A
// Before half's time t is only an upper bound — its connection was
// established at t or earlier — so it is a candidate for an exact half
// established no later than t + window, and for every Before half: both
// were open at their sessions' starts, whenever those were. The ISN pair
// already tells reused tuples apart (S2); the window only guards the ISN
// clock's wrap, which a pair of halves dated from one side cannot.
func countRun(g []Half, own, opp roleSet, window uint64, m []candidates) {
	count := func(i int, before bool) {
		t := g[i].Established
		from := t - min(t, window)
		to := t + min(window, math.MaxUint64-t)
		var e, b run
		if before {
			e, b = span(g, opp.exact, 0, to), run{n: len(opp.before)}
		} else {
			e, b = span(g, opp.exact, from, to), span(g, opp.before, from, math.MaxUint64)
		}
		m[i] = candidates{n: e.n + b.n}
		switch {
		case e.n > 0:
			m[i].only = opp.exact[e.lo]
		case b.n > 0:
			m[i].only = opp.before[b.lo]
		}
	}
	for _, i := range own.exact {
		count(i, false)
	}
	for _, i := range own.before {
		count(i, true)
	}
}

// run is a contiguous run of a sorted index list: its start and length.
type run struct{ lo, n int }

// span returns the run of idx, sorted by Established, whose times lie in
// [from, to].
func span(g []Half, idx []int, from, to uint64) run {
	lo, _ := slices.BinarySearchFunc(idx, from, func(j int, v uint64) int {
		return cmp.Compare(g[j].Established, v)
	})
	// n is the run's length: searching idx[lo:], with equal times counted
	// as smaller, lands just past the last half at exactly to.
	n, _ := slices.BinarySearchFunc(idx[lo:], to, func(j int, v uint64) int {
		if g[j].Established <= v {
			return -1
		}
		return 1
	})
	return run{lo: lo, n: n}
}

// newConn names a fused connection. The id hashes the key and both
// ends' hosts and host-local ids, so it is the same on every rebuild of
// the same traces, and two connections can share it only if they share
// all of that.
func newConn(client, server Half) Conn {
	return Conn{Key: client.Key, Client: client, Server: server,
		ID: hashID("tcp-isn|" + client.Key.String() + "|" + client.Host + "|" +
			client.ConnID + "|" + server.Host + "|" + server.ConnID)}
}

// hashID is the first 16 hex digits of the SHA-256 of s: the length the
// tracer's own conn ids have, so merged and host-local ids look alike.
func hashID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}
