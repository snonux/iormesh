package generate

import (
	"fmt"
	"strings"
)

// sampledCall says how the sampling (internal/c/sample.c, decision #86)
// treats one data call: whether it receives, and which argument holds its
// MSG_* flags, -1 for a call without any. The flags matter for receives
// alone: a peek returns bytes it does not take, and must not be summed.
type sampledCall struct {
	recv     bool
	flagsArg int
}

// sampledCalls are the calls the sampling may hold: those that move the
// caller's bytes through one descriptor, their first argument, and return
// how many. sendfile and its kin have two descriptors, and sendmmsg and
// recvmmsg return messages, so they are always sent.
var sampledCalls = map[string]sampledCall{
	"read":     {recv: true, flagsArg: -1},
	"write":    {flagsArg: -1},
	"readv":    {recv: true, flagsArg: -1},
	"writev":   {flagsArg: -1},
	"pread64":  {recv: true, flagsArg: -1},
	"pwrite64": {flagsArg: -1},
	"preadv":   {recv: true, flagsArg: -1},
	"pwritev":  {flagsArg: -1},
	"preadv2":  {recv: true, flagsArg: -1},
	"pwritev2": {flagsArg: -1},
	"sendto":   {flagsArg: -1},
	"recvfrom": {recv: true, flagsArg: 3},
	"sendmsg":  {flagsArg: -1},
	"recvmsg":  {recv: true, flagsArg: 2},
}

// sampleFlushArg names the calls after which a descriptor number stands for
// another file or none, and the argument that number is in: the sums kept
// under it are sent ahead of the call's own record.
var sampleFlushArg = map[string]int{"close": 0, "dup2": 1, "dup3": 1}

// renderSampleHook writes the sampling's hook of the handler h, if it has
// one. It goes behind the scope gate, the descriptor filter, which drops
// what the run does not trace at all, and the address hook, whose parked
// argument every exit must clear; and ahead of the clock read, the fold and
// every record, since a held call does none of their work.
func renderSampleHook(b *strings.Builder, h handlerSpec) {
	syscall := syscallName(h.name)
	if arg, ok := sampleFlushArg[syscall]; ok && h.isEnter {
		fmt.Fprintf(b, "    iormesh_sample_flush_fd(pid, (__s32)ctx->args[%d]);\n\n", arg)
		return
	}
	call, ok := sampledCalls[syscall]
	if !ok {
		return
	}
	if h.isEnter {
		flags := "0"
		if call.flagsArg >= 0 {
			flags = fmt.Sprintf("(__u32)ctx->args[%d]", call.flagsArg)
		}
		fmt.Fprintf(b, "    if (iormesh_sample_holds(tid, %s, (__s32)ctx->args[0], %s))\n",
			strings.ToUpper(h.name), flags)
	} else {
		recv := 0
		if call.recv {
			recv = 1
		}
		fmt.Fprintf(b, "    if (iormesh_sample_settles(ctx, pid, tid, %s, ctx->ret, %d))\n", h.enterName, recv)
	}
	b.WriteString("        return 0;\n\n")
}
