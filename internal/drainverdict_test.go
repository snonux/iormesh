package internal_test

import (
	"strings"
	"testing"
)

// TestDrainCloseVerdict: how TestDrainMarkAfterEnd judges the closes it
// saw (task gq4). All of them pass, skipped runs or not. Missing ones fail:
// as INCONCLUSIVE only when the program that makes the close records was
// skipped in the test's window, since one of its skips may have been a
// close; plainly when it was not, even if another program was skipped.
func TestDrainCloseVerdict(t *testing.T) {
	for _, c := range []struct {
		name          string
		closed        int
		from, to      drainSkips
		fails, inconc bool
	}{
		{"all closed", 99, drainSkips{}, drainSkips{}, false, false},
		{"all closed despite skips", 99, drainSkips{}, drainSkips{drainCloseProgram: 4}, false, false},
		{"closes hidden", 97, drainSkips{}, drainSkips{}, true, false},
		{"close program skipped", 94, drainSkips{}, drainSkips{drainCloseProgram: 1}, true, true},
		{"another program skipped", 94, drainSkips{},
			drainSkips{"handle_raw_sys_enter": 500, "handle_raw_sys_exit": 7}, true, false},
		{"skips before the window", 94, drainSkips{drainCloseProgram: 6}, drainSkips{drainCloseProgram: 6}, true, false},
	} {
		got := drainCloseVerdict(c.closed, drainConns-1, c.to.since(c.from))
		if (got != "") != c.fails || strings.Contains(got, "INCONCLUSIVE") != c.inconc {
			t.Errorf("%s: verdict %q, want failing %v, inconclusive %v", c.name, got, c.fails, c.inconc)
		}
	}
}
