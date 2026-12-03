package bpf

import (
	"errors"
	"fmt"
	"unsafe"
)

// The drain's barrier (maps.h, decision #53): an ARRAY_OF_MAPS of one
// element and the array it holds.
const (
	drainSyncMapName   = "drain_sync_map"
	drainSyncInnerName = "drain_sync_inner"
)

// StopFollowed stops the records of every followed process at once, their
// children's included, for the rest of the session (decision #53): it sets
// the kernel's drain switch (IORMESH_OP_DRAIN), after which the kernel
// treats every followed word as absent, and then waits for a grace period.
// When it returns, every program that may have seen the switch open has
// ended, and any record it made has its place in the ring, so a mark asked
// for now (MarkDrain) comes after every record a followed process made
// itself. Their sockets' state records are not theirs and go on. Targets
// are traced as before. A tracer that follows nothing has nothing to stop.
// An error means the followed processes may still be traced, or that the
// mark proves nothing about them.
func (t *Tracer) StopFollowed() error {
	if t.closed() {
		return errClosed
	}
	if !t.follows {
		return nil
	}
	return stopFollowed(func() (uint32, error) { return t.userOp(opDrain) }, t.drainBarrier)
}

// stopFollowed is StopFollowed's order: the switch, set by op (1 when it is
// set), and only then the barrier. A switch not set has no barrier.
func stopFollowed(op func() (uint32, error), barrier func() error) error {
	ret, err := op()
	switch {
	case err != nil:
		return fmt.Errorf("set the drain switch: %w", err)
	case ret != 1:
		return errors.New("set the drain switch: no bound")
	}
	if err := barrier(); err != nil {
		return fmt.Errorf("wait for the programs that saw the switch open: %w", err)
	}
	return nil
}

// drainBarrier updates drain_sync_map's element with the array it already
// holds. The kernel answers an update of a map-in-map only after a grace
// period (maybe_wait_bpf_programs, checked in upstream v5.14's
// kernel/bpf/syscall.c; el9's not read), and every program runs its whole
// run within one RCU read-side section.
func (t *Tracer) drainBarrier() error {
	outer, err := t.module.GetMap(drainSyncMapName)
	if err != nil {
		return fmt.Errorf("get %s: %w", drainSyncMapName, err)
	}
	inner, err := t.module.GetMap(drainSyncInnerName)
	if err != nil {
		return fmt.Errorf("get %s: %w", drainSyncInnerName, err)
	}
	key, fd := uint32(0), uint32(inner.FileDescriptor())
	if err := outer.Update(unsafe.Pointer(&key), unsafe.Pointer(&fd)); err != nil {
		return fmt.Errorf("update %s: %w", drainSyncMapName, err)
	}
	return nil
}
