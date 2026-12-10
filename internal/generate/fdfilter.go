package generate

import (
	"fmt"
	"strings"
)

// fdFilterArgs names the calls of the socket family that any descriptor can
// make (tracepoints.FdFilteredSyscalls) and the descriptor arguments their
// enter judges in a run without the file family (internal/c/fdfilter.c,
// decision #72): the first argument of each, and for dup2 and dup3 the new
// number as well, since the call closes what that held. The positions are
// the syscalls' own (read(fd, ...), dup2(oldfd, newfd)), part of the ABI,
// and the handlers read them from the raw_syscalls record (handlerCtxStruct),
// which holds all six argument words whatever the syscall declares.
var fdFilterArgs = map[string][]int{
	"read":   {0},
	"write":  {0},
	"readv":  {0},
	"writev": {0},
	"close":  {0},
	"dup":    {0},
	"dup2":   {0, 1},
	"dup3":   {0, 1},
	"fcntl":  {0},
}

// renderFdFilterHook writes the descriptor filter's hook of an enter
// handler that has one: the call that drops the syscall when its descriptor
// is surely no socket. It goes right behind filter() - whose side effects,
// the activation of a process taken on and a pending entry's gap count,
// belong to every call of a traced process - and ahead of everything else
// on purpose: a dropped call must not read the clock, flush or extend the
// thread's folded calls, park a sequence number or take a stack. The exit
// handlers get no call of fdfilter.c: the verdict reaches them through the
// per-tid enter state, which they ask before their clock read
// (renderPlainExitHook).
func renderFdFilterHook(b *strings.Builder, h handlerSpec) {
	args, ok := fdFilterArgs[syscallName(h.name)]
	if !ok || !h.isEnter {
		return
	}
	second, two := "0", 0
	if len(args) > 1 {
		second, two = fmt.Sprintf("(__s32)ctx->args[%d]", args[1]), 1
	}
	fmt.Fprintf(b, "    if (iormesh_fd_filter_drops(tid, %s, (__s32)ctx->args[%d], %s, %d))\n",
		strings.ToUpper(h.name), args[0], second, two)
	b.WriteString("        return 0;\n")
	b.WriteString("\n")
}

// fdFilteredExit reports whether h is the exit handler of a call whose
// enter the descriptor filter judges (fdFilterArgs).
func fdFilteredExit(h handlerSpec) bool {
	_, ok := fdFilterArgs[syscallName(h.name)]
	return ok && !h.isEnter
}

// renderPlainExitHook writes the clock read of an exit handler that takes
// no pending pointer and returns the per-tid exit hook's call, for its
// caller to test or keep (renderSyscallHook, renderRWExitHook).
//
// For the exit of a filtered call it first writes the lookup of the
// enter's verdict and the return for a dropped call, ahead of the clock
// read (task xv4): a dropped call's exit sends nothing and so needs no
// time, and before this it still read the clock, which on an hpet
// clocksource was most of what a dropped call cost the traced process. The
// hook is then ior_on_syscall_exit_judged, which takes the state that
// lookup found instead of looking it up again, so a call that passes pays
// one lookup as before. Only these exits get the lines: no other enter can
// leave a verdict under its own trace id.
func renderPlainExitHook(b *strings.Builder, h handlerSpec) string {
	if !fdFilteredExit(h) {
		b.WriteString(clockReadLine)
		return fmt.Sprintf("ior_on_syscall_exit(tid, %s, ctx->ret, now)", h.enterName)
	}
	b.WriteString("    struct syscall_enter_state *state = ior_exit_enter_state(tid);\n")
	fmt.Fprintf(b, "    if (ior_exit_was_filtered(tid, %s, state))\n", h.enterName)
	b.WriteString("        return 0;\n")
	b.WriteString("\n")
	b.WriteString(clockReadLine)
	return fmt.Sprintf("ior_on_syscall_exit_judged(tid, %s, ctx->ret, now, state)", h.enterName)
}
