package bpf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/types"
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
	// opBound is IORMESH_OP_BOUND: take a bound into clock_map's output
	// slot.
	opBound = 2
	// opAdopt is IORMESH_OP_ADOPT: write a pid's UNANN(bound) word.
	opAdopt = 3
	// opEpoch is IORMESH_OP_EPOCH: take the session's epoch once.
	opEpoch = 4
	// opStarts is IORMESH_OP_STARTS: whether the kernel reads exact starts.
	opStarts = 5
	// opVerdict is IORMESH_OP_VERDICT: adopt exactly one exec's pending
	// word (targets.go, AdoptExec).
	opVerdict = 6
	// opDrain is IORMESH_OP_DRAIN: set the drain switch once
	// (drainswitch.go, StopFollowed; decision #53).
	opDrain = 8
	// opDismiss is IORMESH_OP_DISMISS: make exactly one exec's pending
	// word NONE (targets.go, IgnoreExec).
	opDismiss = 9
	// clockMapName and clockOut are clock_map and its IORMESH_CLOCK_OUT
	// slot, where opBound leaves the bound.
	clockMapName = "clock_map"
	clockOut     = 2
)

// Adoption is IORMESH_OP_ADOPT's answer, by the word the kernel found
// (userop.c, IORMESH_ADOPT_*).
type Adoption uint32

const (
	// AdoptFailed: nothing written (a full map, or every exchange lost).
	AdoptFailed Adoption = iota
	// AdoptWritten: the pid had no live word; it is UNANN(bound) now.
	AdoptWritten
	// AdoptKept: the pid's UNANN word was raised to bound, or kept as it
	// was newer.
	AdoptKept
	// AdoptRearmed: a TRACED word that started at or before bound is
	// UNANN(bound) again: the process activates once more.
	AdoptRearmed
	// AdoptStale: a TRACED word of a process that started after bound;
	// nothing written.
	AdoptStale
	// AdoptFull: no room in the class's map; nothing written.
	AdoptFull
	// AdoptBusy: a followed adoption of a pid whose target entry is traced
	// or pending; nothing written, ask again later.
	AdoptBusy
	// AdoptStopped: a followed adoption after the drain switch (decision
	// #53); nothing written, as the word would never activate.
	AdoptStopped
)

// TakeOn's answers that the kernel never gives: nothing was written.
const (
	// AdoptGone: the process had exited, or was not the one meant, by the
	// time its word would have been written.
	AdoptGone Adoption = 100 + iota
	// AdoptUnbound: no bound could be taken (counted, Activations); ask
	// again later.
	AdoptUnbound
)

// Taken says whether the adoption's word lets the process activate it.
func (a Adoption) Taken() bool {
	return a == AdoptWritten || a == AdoptKept || a == AdoptRearmed
}

// TakeBound returns a bound for an adoption (decision #51): the kernel's
// boot clock, above every bound taken before, so no two words are equal.
// Only a process that started at or before it can activate a word written
// with it. ok is false if the kernel could take none (counted, Activations).
func (t *Tracer) TakeBound() (bound uint64, ok bool, err error) {
	t.opMu.Lock()
	defer t.opMu.Unlock()
	ret, err := t.userOp(opBound)
	if err != nil || ret == 0 {
		return 0, false, err
	}
	m, err := t.module.GetMap(clockMapName)
	if err != nil {
		return 0, false, fmt.Errorf("get %s: %w", clockMapName, err)
	}
	key := uint32(clockOut)
	raw, err := m.GetValue(unsafe.Pointer(&key))
	if err != nil || len(raw) != 8 {
		return 0, false, fmt.Errorf("read %s: %d bytes, %w", clockMapName, len(raw), err)
	}
	return binary.NativeEndian.Uint64(raw), true, nil
}

// Adopt writes pid's word of class (target or followed) as UNANN(bound):
// pid's process activates it at its next event, if it started at or before
// bound (decision #51). The caller took bound with TakeBound and checked,
// with a pidfd opened before it, that the process still lives.
func (t *Tracer) Adopt(pid uint32, class types.Class, bound uint64) (Adoption, error) {
	ret, err := t.userOp(opAdopt, uint64(pid), uint64(class), bound)
	if err != nil {
		return AdoptFailed, fmt.Errorf("adopt %d: %w", pid, err)
	}
	return Adoption(ret), nil
}

// takeEpoch has the kernel take the session's epoch, before the first
// entry is written (exec.c, iormesh_older_than_session).
func (t *Tracer) takeEpoch() error {
	ret, err := t.userOp(opEpoch)
	if err == nil && ret == 0 {
		err = errors.New("no bound")
	}
	if err != nil {
		return fmt.Errorf("take the session's epoch: %w", err)
	}
	return nil
}

// readStartsKnown asks the loaded object whether the kernel reads exact
// starts (IORMESH_OP_STARTS).
func (t *Tracer) readStartsKnown() error {
	ret, err := t.userOp(opStarts)
	if err != nil {
		return fmt.Errorf("ask for exact starts: %w", err)
	}
	t.startsKnown = ret == 1
	return nil
}

// activationStatMapName is activation_stat_map (maps.h), with its slots.
const (
	activationStatMapName = "activation_stat_map"
	actRefused            = 0
	actNoBound            = 1
)

// Activations reads the activation's counters (decision #51): refused is
// how many processes started after their entry's bound, strangers or real
// children the clock difference refused, which the kernel cannot tell
// apart; unbound how many bounds could not be taken, each a child lost (and
// counted as a kernel drop, Losses).
func (t *Tracer) Activations() (refused, unbound uint64, err error) {
	if t.closed() {
		return 0, 0, errClosed
	}
	m, err := t.module.GetMap(activationStatMapName)
	if err != nil {
		return 0, 0, fmt.Errorf("get %s: %w", activationStatMapName, err)
	}
	read := func(slot uint32) (uint64, error) {
		raw, err := m.GetValue(unsafe.Pointer(&slot))
		if err != nil {
			return 0, fmt.Errorf("read %s: %w", activationStatMapName, err)
		}
		return sumPerCPUCounters(raw)
	}
	if refused, err = read(actRefused); err != nil {
		return 0, 0, err
	}
	unbound, err = read(actNoBound)
	return refused, unbound, err
}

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
// looks an entry up only behind a set bit (targethint.c). A writer calls it
// again after the write, so no entry is left without its bit by an exit
// hook that ran meanwhile (AddTarget).
func (t *Tracer) setHint(pid uint32) error {
	if _, err := t.userOp(opHint, uint64(pid)); err != nil {
		return fmt.Errorf("set target hint of %d: %w", pid, err)
	}
	return nil
}
