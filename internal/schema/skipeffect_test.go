package schema

import (
	"strings"
	"testing"
)

// TestSkipEffect pins what a skipped run of each program the tracer
// attaches as a classic tracepoint may cost the trace (task hs4; this
// package had no test of its own for the text, only its readers in
// internal/cli did). Each known program names its own records, and an
// unknown one still gets the general statement with its name, so a
// program added later is never reported with another's effect.
func TestSkipEffect(t *testing.T) {
	for program, want := range map[string]string{
		"handle_inet_sock_set_state": "closes (CLOSE)",
		"handle_raw_sys_enter":       "enter or exit record",
		"handle_raw_sys_exit":        "enter or exit record",
		"handle_sched_process_exec":  "an exec of a traced process",
		"handle_sched_process_exit":  "the exit of a traced process",
		"handle_task_newtask":        "its child untraced",
		"handle_something_new":       "records of handle_something_new",
	} {
		got := SkipEffect(program)
		if !strings.Contains(got, want) || !strings.Contains(got, "may be missing") {
			t.Errorf("SkipEffect(%q) = %q, want it to hold %q and \"may be missing\"", program, got, want)
		}
	}
}
