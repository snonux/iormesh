package viewmodel

import (
	"cmp"
	"slices"
)

// Why an older conversation is in the model (Conversation.Sampled).
const (
	// SampleFailed: its root request was answered 5xx.
	SampleFailed = "failed"
	// SampleSlow: its root request is among the slowest.
	SampleSlow = "slow"
	// SampleSpread: one of those picked evenly over the rest.
	SampleSpread = "spread"
)

// pick keeps the MaxConversations newest of roots (newest first) and,
// of the older ones, a sample of at most MaxSampled (decision #89): on
// a busy mesh the newest hundred span a second, and the run's other
// hours would not be in the model at all. As the tracer's own sampling
// does (decision #86), it prefers what is worth looking at: a quarter
// may go to failed requests (the newest), a quarter to the slowest, and
// the rest is spread evenly over what is left, by position, so a busy
// stretch gets its share. The choice is a pure function of the
// records: the same trace gives the same sample. It returns the kept
// roots, newest first, and why each sampled one is among them.
func (r *Recorder) pick(roots []int) ([]int, map[int]string) {
	why := map[int]string{}
	if len(roots) <= MaxConversations {
		return roots, why
	}
	older := roots[MaxConversations:]
	failed := 0
	for _, i := range older {
		if failed < MaxSampled/4 && r.reqs[i].status >= 500 {
			why[i] = SampleFailed
			failed++
		}
	}
	r.pickSlow(older, why)
	left := make([]int, 0, len(older))
	for _, i := range older {
		if why[i] == "" {
			left = append(left, i)
		}
	}
	n := min(MaxSampled-len(why), len(left))
	for k := range n {
		why[left[k*len(left)/n]] = SampleSpread
	}
	kept := slices.Clone(roots[:MaxConversations])
	for _, i := range older {
		if why[i] != "" {
			kept = append(kept, i)
		}
	}
	return kept, why
}

// pickSlow marks the slowest quarter of the sample among older. Ties go
// to the newer, older's own order.
func (r *Recorder) pickSlow(older []int, why map[int]string) {
	var timed []int
	for _, i := range older {
		if why[i] == "" && r.reqs[i].hasStart {
			timed = append(timed, i)
		}
	}
	slices.SortStableFunc(timed, func(a, b int) int {
		return cmp.Compare(r.reqs[b].end-r.reqs[b].start, r.reqs[a].end-r.reqs[a].start)
	})
	for _, i := range timed[:min(len(timed), MaxSampled/4)] {
		why[i] = SampleSlow
	}
}
