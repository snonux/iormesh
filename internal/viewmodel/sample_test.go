package viewmodel

import (
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestSampleOlder: past the newest MaxConversations the model keeps
// MaxSampled of the older ones: failed, slow and spread over the whole
// run, newest first, and counts the rest.
func TestSampleOlder(t *testing.T) {
	const total = 5000
	var evs []*schema.Event
	for i := range uint64(total) {
		took := uint64(1000)
		if i == 40 { // the one slow request, early in the run
			took = 900 * ms
		}
		ev := httpEv("a", uint32(i+1), base+i*ms, base+i*ms+took, "", false, 0)
		if i%1000 == 7 {
			ev.HTTP.Status = 503
		}
		evs = append(evs, ev)
	}
	r := record(nil, evs, nil)
	cs := convs(r)
	if len(cs) != MaxConversations+MaxSampled || r.more != total-len(cs) {
		t.Fatalf("%d conversations, %d more", len(cs), r.more)
	}
	if !slices.IsSortedFunc(cs, func(a, b Conversation) int { return b.Start.Compare(a.Start) }) {
		t.Error("not newest first")
	}
	count := map[string]int{}
	oldest := map[int]int{} // sampled per tenth of the run
	for i, c := range cs {
		if (i < MaxConversations) != (c.Sampled == "") {
			t.Fatalf("conversation %d: sampled %q", i, c.Sampled)
		}
		count[c.Sampled]++
		oldest[int(c.Start.Sub(wallTime(base)).Milliseconds())*10/total]++
	}
	if count[SampleFailed] != 5 || count[SampleSlow] != MaxSampled/4 {
		t.Errorf("sampled %v", count)
	}
	slow := slices.IndexFunc(cs, func(c Conversation) bool { return c.Start.Equal(wallTime(base + 40*ms)) })
	if slow < 0 || cs[slow].Sampled != SampleSlow {
		t.Error("the slowest request is not in the sample")
	}
	for tenth := range 10 {
		if oldest[tenth] < 20 {
			t.Errorf("tenth %d of the run has %d conversations", tenth, oldest[tenth])
		}
	}
}
