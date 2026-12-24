package federate

import (
	"math/rand/v2"
	"testing"
)

// thinned runs recs through a thinner as timing.data does.
func thinned(recs []streamRec, send bool) ([]streamRec, *thinner) {
	var t thinner
	var out []streamRec
	for _, r := range recs {
		out = t.add(out, r, send)
	}
	return out, &t
}

// aStream makes one direction's records: sends of random sizes and
// receives that cut the same bytes elsewhere, from a sequence number
// close to the wrap.
func aStream(n, maxSize int) (sends, recvs []streamRec, iss uint32, total uint64) {
	r := rand.New(rand.NewPCG(5, 6))
	iss = 0xffff_0000
	cut := func(clock uint64) []streamRec {
		var out []streamRec
		for at := uint64(0); at < total; clock += 1000 {
			size := min(uint64(r.IntN(maxSize)+1), total-at)
			out = append(out, streamRec{seq: iss + 1 + uint32(at), n: size, enter: clock, exit: clock + 10,
				bootEnter: clock, bootExit: clock + 10})
			at += size
		}
		return out
	}
	total = uint64(n) * uint64(maxSize) / 2
	return cut(1_000_000), cut(5_000_000), iss, total
}

// TestThinnedStreamStillMatches: a direction past the cap keeps at most
// the cap on both ends, though they thin apart, and each receive kept
// pairs with the very send it paired with before.
func TestThinnedStreamStillMatches(t *testing.T) {
	for _, maxSize := range []int{100, 5000, 100000} {
		sends, recvs, iss, _ := aStream(4*maxStreamRecs, maxSize)
		all := map[uint64]uint64{}
		for _, m := range streamMessages("a", "b", "c", sends, recvs, iss, nil) {
			all[m.recv] = m.send
		}
		ks, _ := thinned(sends, true)
		// The receiving end saw more, smaller calls, so it thins further.
		kr, _ := thinned(recvs, false)
		if len(ks) > maxStreamRecs || len(kr) > maxStreamRecs || len(kr) < maxStreamRecs/8 {
			t.Fatalf("size %d: kept %d sends and %d receives", maxSize, len(ks), len(kr))
		}
		got := streamMessages("a", "b", "c", ks, kr, iss, nil)
		if len(got) < maxStreamRecs/16 {
			t.Fatalf("size %d: only %d messages left of %d receives", maxSize, len(got), len(kr))
		}
		for _, m := range got {
			if all[m.recv] != m.send {
				t.Fatalf("size %d: receive at %d pairs with the send at %d, was %d", maxSize, m.recv, m.send, all[m.recv])
			}
		}
	}
}

// TestThinnerNested: the end that thins further keeps a subset of the
// stretches, so neither end's receives are left without their sends.
func TestThinnerNested(t *testing.T) {
	loose, tight := thinner{mask: 3}, thinner{mask: 15}
	n := 0
	for s := range uint32(10000) {
		if tight.keeps(s) {
			n++
			if !loose.keeps(s) {
				t.Fatalf("stretch %d kept by the longer mask alone", s)
			}
		}
	}
	if n < 400 || n > 900 {
		t.Errorf("a mask of 4 bits keeps %d of 10000 stretches", n)
	}
}

// TestThinnerKeepsFarthest: a record past the sender's sum still shows
// after it was dropped (sumsCover).
func TestThinnerKeepsFarthest(t *testing.T) {
	sends, _, iss, total := aStream(4*maxStreamRecs, 5000)
	_, th := thinned(sends, true)
	if !th.within(iss, total) {
		t.Error("a stream inside its sum is reported past it")
	}
	last := sends[len(sends)-1]
	if th.within(iss, total-last.n-300_000) {
		t.Error("dropped records past the sum went unnoticed")
	}
}
