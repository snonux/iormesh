package correlate

import (
	"net/netip"

	"git.buetow.org/iormesh/internal/agentspool"
)

// The requests a ring holds from before the session, for the connections
// already open when it began (task 0s4, decisions.md #62, the owner's
// choice). A ring whose agent was loaded at its JVM's start (premain)
// and that no other reader consumed holds every request of the JVM, so
// an end can number such a connection from the JVM's start: its
// requests from before the session take their ordinals. They complete
// before the session's snapshot names the connection (decision #35),
// and the join hands them out by time, so when one is skipped (skipOld)
// its connection is usually not known yet. So the join tallies them by
// the ends they name, and the first request of the session on such a
// connection starts its count from the tally of the connection's ends.
//
// A tally that names fewer ends than the connection has (a client's
// request to a host name, a server's behind a proxy) may or may not be
// the connection's: the count is not sure, and the end numbers none of
// the connection. A tally with a request its library retried or recorded
// out of order stops the count, as reqSeq does. A tally names a 4-tuple,
// not a connection: a connection the session saw begin takes none
// (every request on it is the session's), but an earlier connection on
// the same ends, closed before the session, is counted too. Both ends
// count it alike when the same two processes held it; one that another
// client process held, on the port reused since, the server counts and
// the client does not — the edge decision #62 names.

// oldKey is the ends an old request named, and its side; the zero
// AddrPort is an end it did not name.
type oldKey struct {
	server        bool
	local, remote netip.AddrPort
}

// oldTally is how many old requests named one oldKey, and whether one of
// them stops the count.
type oldTally struct {
	n    uint32
	stop bool
}

// noteOld tallies a request from before the session (skipOld) on a ring
// that holds its JVM's whole history; others are not needed.
func (v *jvm) noteOld(r agentspool.HTTP) {
	if !v.fromStart {
		return
	}
	if v.old == nil {
		v.old = map[oldKey]oldTally{}
	}
	k := oldKey{r.Server, parseEnd(r.Local), parseEnd(r.Remote)}
	t := v.old[k]
	t.n++
	t.stop = t.stop || r.Exchanges > 1 || r.Unordered
	v.old[k] = t
}

// oldBase is the count a connection indexed under pairs starts from on
// one side: the old requests that named its ends; ok false when the
// count is not sure (a tally that may be the connection's) or stops.
func (v *jvm) oldBase(pairs []connPair, server bool) (base uint32, ok bool) {
	for k, t := range v.old {
		if k.server != server {
			continue
		}
		switch oldOn(k, pairs) {
		case oldSure:
			if t.stop {
				return 0, false
			}
			base += t.n
		case oldMaybe:
			return 0, false
		}
	}
	return base, true
}

// How an old tally relates to a connection.
const (
	oldNot = iota
	oldMaybe
	oldSure
)

// oldOn says whether the requests of tally k were on the connection
// indexed under pairs: sure when k names both ends and a pair has them,
// maybe when no end it names contradicts a pair's, else not.
func oldOn(k oldKey, pairs []connPair) int {
	rel := oldNot
	for _, p := range pairs {
		switch {
		case k.local.IsValid() && k.remote.IsValid() && k.local == p.local && k.remote == p.remote:
			return oldSure
		case endFits(k.local, p.local) && endFits(k.remote, p.remote):
			rel = oldMaybe
		}
	}
	return rel
}

// endFits: an end a record names fits a connection's unless both are
// known and differ.
func endFits(a, b netip.AddrPort) bool {
	return !a.IsValid() || !b.IsValid() || a == b
}
