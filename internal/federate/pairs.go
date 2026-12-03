package federate

import (
	"cmp"
	"net/netip"
	"slices"
)

// A connection one session saw both ends of (decision #58, task rq4). Its
// correlator fused the two ends under one conn id, so the trace holds no
// half of it to fuse. But another session of the same host may trace one
// of its processes too — overlapping explicit sessions, or a target another
// session followed — and report that end under its own conn id: unfolded,
// that half would be a second connection, no_match. foldPairs makes it an
// alias of the pair's id, as foldSessions makes two sessions' halves of
// one socket one. The pair's ends carry no key (the correlator hashed
// both into one id, and the merge does not rebuild a pair's keys), so
// they match by what one host's socket is: host, role and the exact
// 4-tuple, with Established within the window (one host is one network
// namespace, as foldSessions assumes).

// pairKey is what a pair end shares with another session's half of it.
type pairKey struct {
	host, role  string
	local, peer netip.AddrPort
}

// foldPairs folds the halves of out that are one of pairs' ends into
// that pair (and a later pair of the same socket into the earlier), and
// returns the halves left and the pair ends that took aliases. A half
// joins the pair end of its role whose Established lies within window of
// its own, or before it when the half was open before its session (Before).
func foldPairs(pairs, out []Half, window uint64) (left, folded []Half) {
	ends := foldPairEnds(pairs, window)
	byKey := map[pairKey][]int{}
	for i, p := range ends {
		k := pairKey{p.Host, p.Role, p.Local, p.Peer}
		byKey[k] = append(byKey[k], i)
	}
	took := map[string][]string{} // pair id → aliases, over both roles
	for _, h := range out {
		i, ok := pairOf(ends, byKey[pairKey{h.Host, h.Role, h.Local, h.Peer}], h, window)
		if !ok {
			left = append(left, h)
			continue
		}
		id := ends[i].Host + "\x00" + ends[i].ConnID
		took[id] = append(took[id], append([]string{h.ConnID}, h.Aliases...)...)
		ends[i].Procs = append(ends[i].Procs, h.Procs...)
	}
	for _, p := range ends {
		aliases := append(slices.Clone(p.Aliases), took[p.Host+"\x00"+p.ConnID]...)
		if len(aliases) == 0 {
			continue
		}
		slices.Sort(aliases)
		slices.Sort(p.Procs)
		p.Aliases, p.Procs = slices.Compact(aliases), slices.Compact(p.Procs)
		folded = append(folded, p)
	}
	slices.SortFunc(folded, func(a, b Half) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.ConnID, b.ConnID), cmp.Compare(a.Role, b.Role))
	})
	return left, folded
}

// pairOf finds the pair end among cands (indexes into ends) that h is
// one of: the nearest in time within window.
func pairOf(ends []Half, cands []int, h Half, window uint64) (int, bool) {
	best, found := 0, false
	var gap uint64
	for _, i := range cands {
		d, ok := nearPair(ends[i].Established, h, window)
		if ok && (!found || d < gap) {
			best, gap, found = i, d, true
		}
	}
	return best, found
}

// nearPair says whether h's Established lies within window of at, and
// how far; a half open before its session only bounds its time from above.
func nearPair(at uint64, h Half, window uint64) (uint64, bool) {
	d := max(at, h.Established) - min(at, h.Established)
	if h.Before && h.Established >= at {
		return 0, true
	}
	return d, d <= window
}

// foldPairEnds folds pair ends of one socket that two sessions both saw
// whole: same host, role and tuple, Established within window of the
// group's earliest. The smallest conn id stays, the others are aliases.
func foldPairEnds(pairs []Half, window uint64) []Half {
	groups := map[pairKey][]Half{}
	for _, p := range pairs {
		k := pairKey{p.Host, p.Role, p.Local, p.Peer}
		groups[k] = append(groups[k], p)
	}
	var out []Half
	for _, g := range groups {
		slices.SortFunc(g, func(a, b Half) int {
			return cmp.Or(cmp.Compare(a.Established, b.Established), cmp.Compare(a.ConnID, b.ConnID))
		})
		for len(g) > 0 {
			n := 1
			for n < len(g) && g[n].Established-g[0].Established <= window {
				n++
			}
			out = append(out, foldPairGroup(g[:n]))
			g = g[n:]
		}
	}
	return out
}

// foldPairGroup keeps the smallest conn id of one socket's pair ends and
// lists the others as its aliases.
func foldPairGroup(g []Half) Half {
	keep := slices.MinFunc(g, func(a, b Half) int { return cmp.Compare(a.ConnID, b.ConnID) })
	keep.Established = g[0].Established
	keep.Procs = slices.Clone(keep.Procs)
	for _, p := range g {
		if p.ConnID != keep.ConnID {
			keep.Aliases = append(keep.Aliases, p.ConnID)
			keep.Procs = append(keep.Procs, p.Procs...)
		}
	}
	return keep
}
