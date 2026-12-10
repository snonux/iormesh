package generate

import (
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/tracepoints"
)

// TestFdFilterCoversTheSharedCalls: the handlers that judge their
// descriptor (fdFilterArgs) are those of the socket family's calls any
// descriptor can make (tracepoints.FdFilteredSyscalls), no more and no
// fewer: one the attach set holds and the generator forgot would send a
// file's calls in a run that asked for none, and one the generator holds
// alone would never attach.
func TestFdFilterCoversTheSharedCalls(t *testing.T) {
	var have []string
	for name := range fdFilterArgs {
		have = append(have, name)
	}
	want := tracepoints.FdFilteredSyscalls()
	slices.Sort(have)
	slices.Sort(want)
	if !slices.Equal(have, want) {
		t.Errorf("fdFilterArgs names %v, tracepoints.FdFilteredSyscalls %v", have, want)
	}
}

// TestFdFilterHookInCommittedHandlers pins where the committed artifact
// calls fdfilter.c's hook (decision #72, task gv4): once in the enter
// handler of each filtered call and nowhere else - no exit handler, whose
// verdict comes through the per-tid enter state
// (TestFdFilterVerdictBeforeTheExitClock) - right behind the scope
// gate and ahead of the clock read and every other hook, so a dropped call
// does none of their work; dup2 and dup3 pass both descriptors.
func TestFdFilterHookInCommittedHandlers(t *testing.T) {
	artifact, err := readGeneratedTracepointsC()
	if err != nil {
		t.Fatalf("read generated tracepoints C: %v", err)
	}
	if got := strings.Count(artifact, "iormesh_fd_filter_drops("); got != len(fdFilterArgs) {
		t.Errorf("artifact calls the descriptor filter %d times, want %d", got, len(fdFilterArgs))
	}
	for syscall, args := range fdFilterArgs {
		name := "sys_enter_" + syscall
		body := handlerBody(t, artifact, name)
		call := "if (iormesh_fd_filter_drops(tid, " + strings.ToUpper(name) + ", (__s32)ctx->args[0], 0, 0))"
		if len(args) == 2 {
			call = "if (iormesh_fd_filter_drops(tid, " + strings.ToUpper(name) +
				", (__s32)ctx->args[0], (__s32)ctx->args[1], 1))"
		}
		scopeAt, hookAt := strings.Index(body, "if (filter(&pid, &tid))"), strings.Index(body, call)
		if scopeAt < 0 || hookAt < scopeAt {
			t.Errorf("%s: scope gate=%d filter hook=%d, want the hook after the gate:\n%s", name, scopeAt, hookAt, body)
			continue
		}
		for _, later := range []string{"bpf_ktime_get_boot_ns()", "ior_on_syscall_enter", "ior_on_rw_syscall_enter",
			"iormesh_rw_on_enter(", "iormesh_seq_on_enter(", "iormesh_stack_on_enter(", "bpf_ringbuf_reserve("} {
			if at := strings.Index(body, later); at >= 0 && at < hookAt {
				t.Errorf("%s: %s comes before the descriptor filter:\n%s", name, later, body)
			}
		}
		if exit := handlerBody(t, artifact, "sys_exit_"+syscall); strings.Contains(exit, "iormesh_fd_filter") {
			t.Errorf("sys_exit_%s calls the descriptor filter:\n%s", syscall, exit)
		}
	}
}

// TestFdFilterHookOnlyForSharedCalls: exits, and enters of calls that take
// a socket or a path, render none.
func TestFdFilterHookOnlyForSharedCalls(t *testing.T) {
	for _, name := range []string{"sys_exit_read", "sys_exit_dup2", "sys_enter_pread64", "sys_enter_sendto",
		"sys_enter_openat", "sys_enter_connect", "sys_enter_epoll_ctl"} {
		var b strings.Builder
		renderFdFilterHook(&b, handlerSpec{name: name, isEnter: strings.HasPrefix(name, "sys_enter_")})
		if b.Len() != 0 {
			t.Errorf("%s renders %q, want nothing", name, b.String())
		}
	}
}

// TestFdFilterVerdictBeforeTheExitClock pins the exit side of the filter
// in the committed artifact (task xv4): the exit handler of each filtered
// call looks its enter's verdict up and returns for a dropped call before
// it reads the clock, so a dropped call reads no clock at either end, and
// what follows judges the state that one lookup found instead of looking
// it up again. No other exit handler has the check: only these nine enters
// can leave a verdict under their own trace id.
func TestFdFilterVerdictBeforeTheExitClock(t *testing.T) {
	artifact, err := readGeneratedTracepointsC()
	if err != nil {
		t.Fatalf("read generated tracepoints C: %v", err)
	}
	for _, call := range []string{"ior_exit_enter_state(", "ior_exit_was_filtered(", "ior_on_syscall_exit_judged("} {
		if got := strings.Count(artifact, call); got != len(fdFilterArgs) {
			t.Errorf("artifact calls %s %d times, want %d", call, got, len(fdFilterArgs))
		}
	}
	for syscall := range fdFilterArgs {
		name := "sys_exit_" + syscall
		body := handlerBody(t, artifact, name)
		enter := "SYS_ENTER_" + strings.ToUpper(syscall)
		order := []string{
			"if (filter(&pid, &tid))",
			"    struct syscall_enter_state *state = ior_exit_enter_state(tid);\n",
			"    if (ior_exit_was_filtered(tid, " + enter + ", state))\n        return 0;\n",
			clockReadLine,
			"ior_on_syscall_exit_judged(tid, " + enter + ", ctx->ret, now, state)",
			"bpf_ringbuf_reserve(",
		}
		last := -1
		for _, part := range order {
			at := strings.Index(body, part)
			if at < 0 || at < last {
				t.Errorf("%s: %q is missing or out of order (at %d, after %d):\n%s", name, part, at, last, body)
				break
			}
			last = at
		}
	}
}
