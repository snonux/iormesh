package internal_test

import (
	"slices"
	"testing"
)

// TestDrainCloseVerdict: how TestDrainMarkAfterEnd judges the closes an
// attempt saw (task gq4). All of them pass, skipped runs or not. Missing
// ones are INCONCLUSIVE only when the program that makes the close records
// was skipped in the attempt's window, since one of its skips may have
// been a close; else they fail plainly, even if another program was
// skipped.
func TestDrainCloseVerdict(t *testing.T) {
	for _, c := range []struct {
		name     string
		closed   int
		from, to drainSkips
		want     drainVerdict
	}{
		{"all closed", 99, drainSkips{}, drainSkips{}, drainVerdictPass},
		{"all closed despite skips", 99, drainSkips{}, drainSkips{drainCloseProgram: 4}, drainVerdictPass},
		{"closes hidden", 97, drainSkips{}, drainSkips{}, drainVerdictFailed},
		{"close program skipped", 94, drainSkips{}, drainSkips{drainCloseProgram: 1}, drainVerdictInconclusive},
		{"another program skipped", 94, drainSkips{},
			drainSkips{"handle_raw_sys_enter": 500, "handle_raw_sys_exit": 7}, drainVerdictFailed},
		{"skips before the window", 94, drainSkips{drainCloseProgram: 6}, drainSkips{drainCloseProgram: 6},
			drainVerdictFailed},
	} {
		got, msg := drainCloseVerdict(c.closed, drainConns-1, c.to.since(c.from))
		if got != c.want || (msg == "") != (got == drainVerdictPass) {
			t.Errorf("%s: verdict %d %q, want %d", c.name, got, msg, c.want)
		}
	}
}

// TestDrainAttempts: TestDrainMarkAfterEnd measures again only after an
// inconclusive attempt, at most three times in all, and the last verdict
// is the test's: a plain failure ends it at once.
func TestDrainAttempts(t *testing.T) {
	const (
		pass = drainVerdictPass
		inc  = drainVerdictInconclusive
		fail = drainVerdictFailed
	)
	for _, c := range []struct {
		name    string
		results []drainVerdict // what the attempts would yield, in order
		want    []drainVerdict // the attempts that ran
	}{
		{"first passes", []drainVerdict{pass, pass}, []drainVerdict{pass}},
		{"inconclusive, then pass", []drainVerdict{inc, pass, pass}, []drainVerdict{inc, pass}},
		{"three inconclusive", []drainVerdict{inc, inc, inc, pass}, []drainVerdict{inc, inc, inc}},
		{"plain failure first", []drainVerdict{fail, pass}, []drainVerdict{fail}},
		{"inconclusive, then plain failure", []drainVerdict{inc, fail, pass}, []drainVerdict{inc, fail}},
	} {
		var calls []int
		got := runDrainAttempts(func(n int) drainVerdict {
			calls = append(calls, n)
			return c.results[n-1]
		})
		if !slices.Equal(got, c.want) || len(calls) != len(c.want) || calls[0] != 1 {
			t.Errorf("%s: attempts %v (calls %v), want %v", c.name, got, calls, c.want)
		}
	}
}
