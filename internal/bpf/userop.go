package bpf

import (
	"encoding/binary"
	"fmt"

	bpf "github.com/aquasecurity/libbpfgo"
)

// Userspace's writes of the kernel's shared state go through the program
// iormesh_user_op (internal/c/userop.c), run with BPF_PROG_TEST_RUN and
// never attached: the kernel writes the same words with atomics, which a
// map update's read-modify-write from here would undo (decision #51).
const (
	userOpProg = "iormesh_user_op"
	// userOpArgs is IORMESH_OP_ARGS: every run passes this many u64s, as
	// the program reads them all.
	userOpArgs = 4
	// opHint is IORMESH_OP_HINT: set a pid's target hint bit.
	opHint = 1
)

// userOp runs operation op with its arguments and returns the program's
// return value.
func (t *Tracer) userOp(op uint64, args ...uint64) (uint32, error) {
	if t.closed() {
		return 0, errClosed
	}
	if len(args) >= userOpArgs {
		return 0, fmt.Errorf("user op %d: %d arguments, at most %d", op, len(args), userOpArgs-1)
	}
	prog, err := t.module.GetProgram(userOpProg)
	if err != nil {
		return 0, fmt.Errorf("get %s: %w", userOpProg, err)
	}
	ctx := make([]byte, 0, 8*userOpArgs)
	ctx = binary.NativeEndian.AppendUint64(ctx, op)
	for i := range userOpArgs - 1 {
		var v uint64
		if i < len(args) {
			v = args[i]
		}
		ctx = binary.NativeEndian.AppendUint64(ctx, v)
	}
	// A raw tracepoint's test run takes its arguments as the context and
	// nothing else: no data, no repeat.
	opts := bpf.RunOpts{CtxIn: ctx, CtxSizeIn: uint32(len(ctx))}
	if err := prog.Run(&opts); err != nil {
		return 0, fmt.Errorf("run %s op %d: %w", userOpProg, op, err)
	}
	return opts.RetVal, nil
}

// setHint sets pid's target hint bit before its entry is written: filter()
// looks an entry up only behind a set bit (targethint.c).
func (t *Tracer) setHint(pid uint32) error {
	if _, err := t.userOp(opHint, uint64(pid)); err != nil {
		return fmt.Errorf("set target hint of %d: %w", pid, err)
	}
	return nil
}
