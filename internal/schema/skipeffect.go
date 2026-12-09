package schema

import "fmt"

// SkipEffect says what can be missing from a trace because the kernel
// skipped runs of the named BPF program (a skipped_runs drop's
// args.program, task hs4). The kernel skips a tracepoint program while
// its recursion guard is raised on the CPU (decisions.md #67 lists who
// raises the host-wide one; not every BPF program does; #71 has the TCP
// state program's own) and only counts the skip
// (recursion_misses); the run's record is never written. An exec or exit
// program does more than write a record (the pattern session's exec watch,
// the target entry's removal), so the texts name the record that can be
// missing, not every consequence. The text is derived here, not stored in
// the trace,
// so every reader (the session's summary, `iormeshctl`'s health lines)
// words it the same, and an unknown program still gets the general
// statement. A skip comes before the program's target filter, so every
// effect below is "may": the runs skipped can be of processes the trace
// never wanted.
func SkipEffect(program string) string {
	switch program {
	case "handle_inet_sock_set_state":
		return "state records of TCP connections it traced may be missing: " +
			"closes (CLOSE) and FIN_WAIT2 among them"
	case "handle_raw_sys_enter", "handle_raw_sys_exit":
		return "the enter or exit record of a traced process's syscall may be missing"
	case "handle_sched_process_exec":
		return "an exec of a traced process may be missing"
	case "handle_sched_process_exit":
		return "the exit of a traced process may be missing"
	case "handle_task_newtask":
		return "a fork of a traced process may be missing, its child untraced"
	}
	return fmt.Sprintf("records of %s may be missing", program)
}
