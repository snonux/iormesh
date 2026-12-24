package federate

// A half keeps its data records to bound the clocks with, and a busy
// connection has millions: at 48 bytes each, a day of one host's traffic
// would be gigabytes held through the whole merge (decision #86). So past
// maxStreamRecs a direction keeps the records of some stretches of the
// byte stream only. Both ends pick the stretches by the same hash of the
// TCP sequence number, and one that keeps fewer keeps a subset of what
// the other does, so a receive that was kept still finds its send.
//
// What a bound rests on is unchanged. The sums and counters count every
// record. A send is kept if any stretch it touches is, so a second send
// recorded over a kept stretch still makes the offset ambiguous
// (sendIndex). And the farthest offsets are kept apart, for sumsCover.

const (
	// maxStreamRecs is how many records one direction of a half keeps:
	// far more than a bound a minute needs.
	maxStreamRecs = 1 << 14
	// stretchBits is a stretch's size, 1 KiB: small, so that the ones
	// kept are spread over the connection's life.
	stretchBits = 10
	// farBits says how the sequence space is cut to keep the farthest
	// record of each part (farRecs).
	farBits = 28
)

// thinner decides which records of one direction stay.
type thinner struct {
	// mask is 0 while all do; then a stretch stays whose hash has none of
	// the mask's bits, so a longer mask keeps a subset.
	mask uint32
	far  [1 << (32 - farBits)]farRec
}

// farRec is the range of a dropped record.
type farRec struct {
	seq uint32
	n   uint64
}

// add appends r to recs, or drops it, and thins recs when they are too
// many. whole says that r stays if any stretch it touches does (a send),
// not only its last byte's (a receive, which is matched by that byte).
func (t *thinner) add(recs []streamRec, r streamRec, whole bool) []streamRec {
	if !t.stays(r, whole) {
		t.drop(r)
		return recs
	}
	recs = append(recs, r)
	for len(recs) > maxStreamRecs && t.mask != 1<<31-1 {
		t.mask = t.mask<<1 | 1
		kept := recs[:0]
		for _, r := range recs {
			if t.stays(r, whole) {
				kept = append(kept, r)
			} else {
				t.drop(r)
			}
		}
		recs = kept
	}
	return recs
}

func (t *thinner) stays(r streamRec, whole bool) bool {
	if t.mask == 0 {
		return true
	}
	last := r.seq + uint32(max(r.n, 1)) - 1
	if !whole {
		return t.keeps(last >> stretchBits)
	}
	// In sequence space, which wraps; n is under 4 GiB (a call's return).
	const stretches = 1 << (32 - stretchBits)
	first := r.seq >> stretchBits
	for i := range (last>>stretchBits-first)%stretches + 1 {
		if t.keeps((first + i) % stretches) {
			return true
		}
	}
	return false
}

// keeps hashes a stretch's number (a multiplicative mix, so that a
// protocol's fixed message sizes do not line up with it).
func (t *thinner) keeps(stretch uint32) bool {
	h := uint64(stretch+1) * 0x9e3779b97f4a7c15
	return uint32(h>>32)&t.mask == 0
}

// drop remembers r if it ends farther than any record dropped from its
// part of the sequence space: in each part, sequence order is offset
// order, so the direction's farthest dropped offset is among them.
func (t *thinner) drop(r streamRec) {
	f := &t.far[r.seq>>farBits]
	if f.n == 0 || uint64(r.seq)+r.n > uint64(f.seq)+f.n {
		*f = farRec{seq: r.seq, n: r.n}
	}
}

// within reports whether every dropped record ends within sum bytes of a
// stream with initial sequence number iss.
func (t *thinner) within(iss uint32, sum uint64) bool {
	for _, f := range t.far {
		if f.n != 0 && uint64(f.seq-iss-1)+f.n > sum {
			return false
		}
	}
	return true
}
