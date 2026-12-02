package bpf

import (
	"encoding/binary"
	"fmt"
	"time"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"
	"golang.org/x/sys/unix"

	"iormesh/internal/types"
)

// opWithdraw is IORMESH_OP_WITHDRAW: make one UNANN word NONE, exactly the
// word the sweep read.
const opWithdraw = 7

// actWithdrawn is activation_stat_map's IORMESH_ACT_WITHDRAWN slot.
const actWithdrawn = 2

// SweepAge is how old an UNANN word's bound must be before the sweep may
// withdraw it (decision #51).
const SweepAge = 10 * time.Second

// ProcStart says whether pid has a process now and, if it has, when it
// started on the boot clock, rounded down as /proc has it (0 if that
// cannot be read).
type ProcStart func(pid uint32) (start uint64, exists bool)

// Sweep withdraws the words that will never activate (decision #51, flaw
// C): a take-on's word written while its process passed its exit hook
// passes the pidfd check but is never removed. An UNANN word whose bound
// is older than age is withdrawn if no process has its pid, or if the
// process that has it started after the bound (a stranger: a start that
// /proc rounds down is after the bound only if the real one is). One whose
// pid has a process that started before the bound is left to the
// activation pass, which refuses a stranger exactly. The withdrawal is an
// exchange of exactly the word read, never a delete, which could take a
// newer entry of the pid; a NONE word goes with the group-dead exit of the
// pid's next process. It returns how many it withdrew; the kernel counts
// them, too (Withdrawn).
func (t *Tracer) Sweep(age time.Duration, proc ProcStart) (int, error) {
	m, f, err := t.entryMaps()
	if err != nil {
		return 0, err
	}
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &now); err != nil {
		return 0, fmt.Errorf("read the boot clock: %w", err)
	}
	limit := uint64(now.Nano()) - uint64(age)
	withdrawn := 0
	for _, w := range unannWords(m, f) {
		if w.bound() > limit || !w.stranded(proc) {
			continue
		}
		ret, err := t.userOp(opWithdraw, uint64(w.pid), uint64(w.class), w.word)
		if err != nil {
			return withdrawn, fmt.Errorf("withdraw the word of %d: %w", w.pid, err)
		}
		withdrawn += int(ret)
	}
	return withdrawn, nil
}

// sweptWord is an UNANN word the sweep read, with its pid and class.
type sweptWord struct {
	pid   uint32
	class types.Class
	word  uint64
}

func (w sweptWord) bound() uint64 { return w.word & timeMask }

// stranded says whether no process at w's pid can activate w.
func (w sweptWord) stranded(proc ProcStart) bool {
	start, exists := proc(w.pid)
	return !exists || start > w.bound()
}

// unannWords reads the UNANN words of target_map m and of follow_map f,
// which may be nil (entryMaps). Keys are collected first, so the reads
// never disturb the walk.
func unannWords(m, f targetStore) []sweptWord {
	var words []sweptWord
	for _, c := range []struct {
		store targetStore
		class types.Class
	}{{m, types.ClassTarget}, {f, types.ClassFollowed}} {
		bm, ok := c.store.(*bpf.BPFMap)
		if !ok || bm == nil {
			continue
		}
		for _, pid := range mapPids(bm) {
			raw, err := bm.GetValue(unsafe.Pointer(&pid))
			if err != nil || len(raw) < 8 {
				continue // gone since the walk
			}
			if w := binary.NativeEndian.Uint64(raw); w>>62 == stateUnann {
				words = append(words, sweptWord{pid, c.class, w})
			}
		}
	}
	return words
}

// mapPids are the keys of m, a map keyed by pid.
func mapPids(m *bpf.BPFMap) []uint32 {
	var pids []uint32
	for it := m.Iterator(); it.Next(); {
		pids = append(pids, binary.NativeEndian.Uint32(it.Key()))
	}
	return pids
}

// Withdrawn reads how many words the sweep withdrew (IORMESH_ACT_WITHDRAWN).
func (t *Tracer) Withdrawn() (uint64, error) {
	if t.closed() {
		return 0, errClosed
	}
	m, err := t.module.GetMap(activationStatMapName)
	if err != nil {
		return 0, fmt.Errorf("get %s: %w", activationStatMapName, err)
	}
	slot := uint32(actWithdrawn)
	raw, err := m.GetValue(unsafe.Pointer(&slot))
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", activationStatMapName, err)
	}
	return sumPerCPUCounters(raw)
}
