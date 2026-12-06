package bpf

import (
	"encoding/binary"
	"fmt"
	"time"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/boottime"
	"git.buetow.org/iormesh/internal/types"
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
// pid's next process, or a fork hook or an exec watch replaces it. That
// exit finds it, whatever the process is, because no entry is without its
// hint bit: the exit hook drops the entries again after it cleared the
// bit, and an adoption sets the bit again after its write (exec.c,
// iormesh_forget_target; task qu4. Before, an adoption that raced the hook
// left a word behind a clear bit, and the element was lost to its map
// until a later process of the pid set the bit). It returns how many it
// withdrew; the kernel counts them, too (Withdrawn). On a host up for less
// than age no bound is old enough, so it withdraws nothing.
func (t *Tracer) Sweep(age time.Duration, proc ProcStart) (int, error) {
	m, f, err := t.entryMaps()
	if err != nil {
		return 0, err
	}
	limit, ok, err := bootLimit(age)
	if err != nil || !ok {
		return 0, err
	}
	return t.withdraw(stranded(liveWords(m, f), limit, proc))
}

// bootLimit is sweepLimit at the boot clock's current reading, on the
// kernel's raw clock (boottime.Now): the bounds in the words are raw, and
// in a time namespace with a boottime offset clock_gettime is not.
func bootLimit(age time.Duration) (uint64, bool, error) {
	now, err := boottime.Now()
	if err != nil {
		return 0, false, fmt.Errorf("read the boot clock: %w", err)
	}
	limit, ok := sweepLimit(now, age)
	return limit, ok, nil
}

// withdraw exchanges each of words for NONE in the kernel (opWithdraw,
// which checks that the word is still the one read) and returns how many
// the kernel withdrew, up to the first error.
func (t *Tracer) withdraw(words []Word) (int, error) {
	withdrawn := 0
	for _, w := range words {
		ret, err := t.userOp(opWithdraw, uint64(w.Pid), uint64(w.Class), w.word())
		if err != nil {
			return withdrawn, fmt.Errorf("withdraw the word of %d: %w", w.Pid, err)
		}
		withdrawn += int(ret)
	}
	return withdrawn, nil
}

// sweepLimit is the latest bound a word may have and still be age old at
// now, a boot clock reading. On a host that booted less than age ago no
// word is that old (false): the subtraction would wrap and make every word
// old, and the sweep would withdraw young ones, whose processes may still
// activate them (task vq4, found in an el9 guest just booted; SweepAge is
// 10 s, so a session started in a host's first seconds, as a boot-time
// unit may be, would meet it).
func sweepLimit(now uint64, age time.Duration) (uint64, bool) {
	if now < uint64(age) {
		return 0, false
	}
	return now - uint64(age), true
}

// stranded is the words of words that Sweep withdraws: UNANN words whose
// bound is at or before limit and that no process at their pid can
// activate (Word.stranded).
func stranded(words []Word, limit uint64, proc ProcStart) []Word {
	var out []Word
	for _, w := range words {
		if w.Unann() && w.Time <= limit && w.stranded(proc) {
			out = append(out, w)
		}
	}
	return out
}

// Word is a live word of one of the maps (decision #51): an UNANN or a
// TRACED one, of pid Pid and of Class's map, with its Time, an UNANN word's
// bound or a TRACED word's exact start (0 if unknown).
type Word struct {
	Pid   uint32
	Class types.Class
	State uint64
	Time  uint64
}

// Unann says the word is UNANN: a process at or before its bound may
// activate it.
func (w Word) Unann() bool { return w.State == stateUnann }

// Traced says the word is TRACED: its process is traced.
func (w Word) Traced() bool { return w.State == stateTraced }

// word is w as the kernel holds it.
func (w Word) word() uint64 { return word(w.State, w.Time) }

// stranded says whether no process at w's pid can activate w.
func (w Word) stranded(proc ProcStart) bool {
	start, exists := proc(w.Pid)
	return !exists || start > w.Time
}

// Words reads the live words of target_map and, in a session that follows,
// of follow_map: what the kernel traces, or would at the process's next
// event (decision #57). A NONE or PENDING word is no live one. It is one read
// of each key, out of the ring's order: a word can change right after.
func (t *Tracer) Words() ([]Word, error) {
	m, f, err := t.entryMaps()
	if err != nil {
		return nil, err
	}
	return liveWords(m, f), nil
}

// liveWords reads the UNANN and TRACED words of target_map m and of
// follow_map f, which may be nil (entryMaps). A follow_map value starts with
// its word, as a target_map value does. Keys are collected first, so the
// reads never disturb the walk.
func liveWords(m, f targetStore) []Word {
	return append(mapWords(m, types.ClassTarget), mapWords(f, types.ClassFollowed)...)
}

// mapWords is liveWords for one map, of class; nothing for a store that is
// no kernel map (nil, or a unit test's fake).
func mapWords(store targetStore, class types.Class) []Word {
	bm, ok := store.(*bpf.BPFMap)
	if !ok || bm == nil {
		return nil
	}
	return wordsOf(mapPids(bm), class, func(pid uint32) ([]byte, error) {
		return bm.GetValue(unsafe.Pointer(&pid))
	})
}

// wordsOf reads the value of each of pids with get and keeps the live words
// of class: UNANN and TRACED. A value that cannot be read, gone since the
// walk, or shorter than a word is skipped.
func wordsOf(pids []uint32, class types.Class, get func(pid uint32) ([]byte, error)) []Word {
	var words []Word
	for _, pid := range pids {
		raw, err := get(pid)
		if err != nil || len(raw) < 8 {
			continue
		}
		w := binary.NativeEndian.Uint64(raw)
		if s := w >> 62; s == stateUnann || s == stateTraced {
			words = append(words, Word{Pid: pid, Class: class, State: s, Time: w & timeMask})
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
