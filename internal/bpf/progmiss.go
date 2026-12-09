package bpf

/*
#include <bpf/bpf.h>
#include <linux/bpf.h>

// iormesh_prog_misses returns the recursion_misses counter of the BPF
// program behind fd, or -1 when its info cannot be read. A kernel whose
// bpf_prog_info has no such field leaves it 0.
static long long iormesh_prog_misses(int fd) {
    struct bpf_prog_info info = {};
    __u32 len = sizeof(info);

    if (bpf_prog_get_info_by_fd(fd, &info, &len))
        return -1;
    return (long long)info.recursion_misses;
}
*/
import "C"

import (
	"cmp"
	"fmt"
	"slices"
)

// Program runs the kernel skipped (task vc4). The kernel does not run a
// tracepoint program while its recursion guard is raised, and the skip is
// visible only as the program's recursion_misses counter: a skip of a
// target's call loses the enter or exit record it would have written (or,
// for a held read/write, the call itself). So the misses are reported, as
// skipped_runs drops.
//
// They are not lost records, though (task vd4): the guard skips the
// program before its target filter runs, so the count includes every
// untraced process's syscalls that hit the guard. Nothing runs that could
// tell whose call it was, so the count is only an upper bound on the
// target records lost and stays out of Losses.Total.
//
// Which guard (task 8e4): on Linux 7.2 a per-syscall tracepoint program
// ran preemptibly behind a per-program guard, so a task preempted inside
// it skipped the same syscall of every other task on that CPU - up to a
// time slice of calls per preemption, the target's among them. Syscall
// handlers therefore run behind the raw_syscalls dispatchers
// (internal/c/dispatch.c), which run with preemption disabled; what can
// still skip them, and the other classic tracepoint programs (exec, exit,
// host mode's newtask), is the host-wide bpf_prog_active guard, held by a
// kprobe or another classic tracepoint program on that CPU (raw
// tracepoint, fentry, XDP and tc programs do not hold it, decision #67) or
// by a task inside a bpf() map syscall, preempted or interrupted there.
// All of those run in a task's own context, so only a holder that lost
// the CPU inside the guard skips them.
//
// The TCP state program runs wherever a state changes, in softirq on top
// of such a holder too, so it is a raw tracepoint program, which that
// guard does not stop (handle_inet_sock_set_state, internal/c/sock.c;
// decision #71). A raw tracepoint program has a guard of its own, per
// program and CPU, in el9's kernel and current ones (upstream 5.14 has
// none): a run on top of a run of the same program is skipped, and so is
// every run on a CPU where a preempted run holds it (7.3 can preempt
// one, el9's kernel cannot). Those skips are that program's
// recursion_misses, as before; they mean lost state records all the same.
//
// The misses read here are those of every program the kernel runs itself
// (Tracer.progs: the classic tracepoint programs and the raw tracepoint
// ones); the tail-called handlers are never skipped on their own. A
// dispatcher is skipped before it reads the syscall number, so its misses
// count every syscall of every process on that CPU, traced kind or not.

// attachedProg is an attached program the kernel runs itself, by name and
// file descriptor.
type attachedProg struct {
	name string
	fd   int
}

// noteProg records an attached program for the miss counters. A program
// attached to several events is one program with one counter: it is
// noted once, or its misses would be summed once per attachment.
func (t *Tracer) noteProg(name string, fd int) {
	for _, p := range t.progs {
		if p.name == name {
			return
		}
	}
	t.progs = append(t.progs, attachedProg{name: name, fd: fd})
}

// readProgSkips reads the recursion misses of progs through read: their
// sum, and the programs with at least one miss, sorted by name (task hs4).
// The first unreadable program fails the read: a loss counter that cannot
// be read must not read as 0.
func readProgSkips(progs []attachedProg, read func(fd int) (uint64, error)) (uint64, []ProgramSkips, error) {
	var total uint64
	var skips []ProgramSkips
	for _, p := range progs {
		n, err := read(p.fd)
		if err != nil {
			return total, skips, err
		}
		total += n
		if n > 0 {
			skips = append(skips, ProgramSkips{Program: p.name, Runs: n})
		}
	}
	slices.SortFunc(skips, func(a, b ProgramSkips) int { return cmp.Compare(a.Program, b.Program) })
	return total, skips, nil
}

// ProgramMisses is how often the kernel has skipped one of the tracer's
// programs, by name, so far (its recursion_misses). Losses.Missed sums all
// attached programs; this tells which one lost runs, so that a test can
// read the program behind a missing record over its own window (task gq4).
// A classic tracepoint program's skips are counted only by kernels with
// commit dd8657894c11 ("bpf: Count missed stats in trace_call_bpf"),
// posted to bpf-next in September 2023, so presumably Linux 6.7 (no
// release tag was checked); a kernel without it reads 0 whatever it
// skipped. el9's 5.14.0-741.22.1 carries a backport: its trace_call_bpf
// and bpf_trace_run2 call bpf_prog_inc_misses_counter (read from
// /proc/kcore in task vq4; no skip was forced there).
func (t *Tracer) ProgramMisses(program string) (uint64, error) {
	if t.closed() {
		return 0, errClosed
	}
	prog, err := t.module.GetProgram(program)
	if err != nil {
		return 0, fmt.Errorf("program %s: %w", program, err)
	}
	return progMisses(prog.FileDescriptor())
}

// progMisses reads one program's recursion_misses through
// BPF_OBJ_GET_INFO_BY_FD.
func progMisses(fd int) (uint64, error) {
	n := C.iormesh_prog_misses(C.int(fd))
	if n < 0 {
		return 0, fmt.Errorf("read info of BPF program fd %d", fd)
	}
	return uint64(n), nil
}
