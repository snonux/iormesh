package internal_test

import (
	"slices"
	"strings"
	"testing"
)

// TestDrainCloseVerdict: how TestDrainMarkAfterEnd judges the closes an
// attempt saw (task gq4). All of them pass, skipped runs or not. Missing
// ones are INCONCLUSIVE only when the program that makes the close records
// was skipped in the attempt's window at least once per missing close:
// fewer skips cannot explain the loss, and skips of another program none
// of it. Those fail plainly.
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
		{"one skip, five missing", 94, drainSkips{}, drainSkips{drainCloseProgram: 1}, drainVerdictFailed},
		{"four skips, five missing", 94, drainSkips{}, drainSkips{drainCloseProgram: 4}, drainVerdictFailed},
		{"five skips, five missing", 94, drainSkips{}, drainSkips{drainCloseProgram: 5}, drainVerdictInconclusive},
		{"more skips than missing", 43, drainSkips{}, drainSkips{drainCloseProgram: 112}, drainVerdictInconclusive},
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

// TestDrainCloseVerdictWords: the verdict counts skipped runs in plain
// words, "1 run" but "4 runs", and names the missing closes it cannot
// explain.
func TestDrainCloseVerdictWords(t *testing.T) {
	for skips, want := range map[uint64]string{
		1: "94 of 99 closes seen; the kernel skipped only 1 run of handle_inet_sock_set_state, which can't explain 5",
		4: "94 of 99 closes seen; the kernel skipped only 4 runs of handle_inet_sock_set_state, which can't explain 5",
		5: "INCONCLUSIVE, not a pass: 94 of 99 closes seen, and the kernel skipped 5 runs of handle_inet_sock_set_state meanwhile",
	} {
		if _, got := drainCloseVerdict(94, drainConns-1, drainSkips{drainCloseProgram: skips}); got != want {
			t.Errorf("%d skips: %q, want %q", skips, got, want)
		}
	}
	if _, got := drainCloseVerdict(98, drainConns-1, drainSkips{drainCloseProgram: 1}); !strings.HasSuffix(got,
		"skipped 1 run of handle_inet_sock_set_state meanwhile") {
		t.Errorf("1 skip, 1 missing: %q", got)
	}
}

// TestDrainAttempts: TestDrainMarkAfterEnd measures again only after an
// inconclusive attempt, at most three times in all, and passes only when
// the last attempt passed: a plain failure ends it at once, and so does an
// attempt that ended without a verdict.
func TestDrainAttempts(t *testing.T) {
	const (
		none = drainVerdictNone
		pass = drainVerdictPass
		inc  = drainVerdictInconclusive
		fail = drainVerdictFailed
	)
	for _, c := range []struct {
		name    string
		results []drainVerdict // what the attempts would yield, in order
		want    []drainVerdict // the attempts that ran
		passed  bool
	}{
		{"first passes", []drainVerdict{pass, pass}, []drainVerdict{pass}, true},
		{"inconclusive, then pass", []drainVerdict{inc, pass, pass}, []drainVerdict{inc, pass}, true},
		{"three inconclusive", []drainVerdict{inc, inc, inc, pass}, []drainVerdict{inc, inc, inc}, false},
		{"plain failure first", []drainVerdict{fail, pass}, []drainVerdict{fail}, false},
		{"inconclusive, then plain failure", []drainVerdict{inc, fail, pass}, []drainVerdict{inc, fail}, false},
		{"no verdict", []drainVerdict{none, pass}, []drainVerdict{none}, false},
		{"inconclusive, then no verdict", []drainVerdict{inc, none, pass}, []drainVerdict{inc, none}, false},
	} {
		var calls []int
		got := runDrainAttempts(func(n int) drainVerdict {
			calls = append(calls, n)
			return c.results[n-1]
		})
		if !slices.Equal(got, c.want) || len(calls) != len(c.want) || calls[0] != 1 {
			t.Errorf("%s: attempts %v (calls %v), want %v", c.name, got, calls, c.want)
		}
		if passed := drainAttemptsPassed(got); passed != c.passed {
			t.Errorf("%s: passed %v, want %v", c.name, passed, c.passed)
		}
	}
	if drainAttemptsPassed(nil) {
		t.Error("no attempt at all passes")
	}
}
