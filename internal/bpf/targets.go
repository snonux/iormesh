package bpf

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/types"
)

const targetMapName = "target_map"

// The states of an entry's word (maps.h, IORMESH_STATE_*; decision #51), in
// its top two bits, and the mask of its time below them.
const (
	stateNone    = 0
	stateUnann   = 1
	stateTraced  = 2
	statePending = 3
	timeMask     = 1<<62 - 1
)

// word is an entry's word of state and time.
func word(state, time uint64) uint64 { return state<<62 | time&timeMask }

// targetValue mirrors struct iormesh_target (maps.h): 16 bytes, no
// padding, so its memory is the kernel's value byte for byte.
type targetValue struct {
	Word uint64
	Gap  uint32
	Pad  uint32
}

// State is the word's state, one of the state* constants.
func (v targetValue) State() uint64 { return v.Word >> 62 }

// Time is the word's time: a PENDING exec's, a TRACED start or an UNANN
// bound.
func (v targetValue) Time() uint64 { return v.Word & timeMask }

// AddTarget starts tracing pid as a target, also if it was followed: its
// target_map entry comes first, so it is always in one of the maps. Its
// children are targets as well, by themselves (exec.c, iormesh_inherit),
// and the kernel drops it from the maps once it exited
// (iormesh_forget_target). pid's target hint bit is set first (setHint):
// filter() looks an entry up only behind a set bit. And it is set again
// after the entry is written, as the kernel's adoption does (userop.c,
// iormesh_adopt, task qu4): a process passing its exit hook meanwhile has
// its bit cleared, and an entry written after that would be left without
// one, which no exit removes.
//
// The word is a bare TRACED(0), written by a map update from userspace, not
// by the kernel's take-on: it has no bound, so whatever process has pid is
// traced, and a write can land after a check of the process (decision
// #51). The tracer uses it only for start targets on a kernel without exact
// starts (addStartTarget), where every word is that, as before #51.
// Everything else takes running processes on with TakeOn; the root tests
// call it to set up a traced process they started themselves.
func (t *Tracer) AddTarget(pid uint32) error {
	m, f, err := t.entryMaps()
	if err != nil {
		return err
	}
	if err := t.setHint(pid); err != nil {
		return err
	}
	if err := updateTarget(m, pid); err != nil {
		return err
	}
	return errors.Join(t.setHint(pid), deleteEntry(f, pid))
}

// RemoveTarget stops tracing pid, a target or a followed process. Records
// already in the ring buffer are still delivered. A pid the kernel already
// dropped (its process exited) is not an error: the goal, pid untraced,
// holds.
func (t *Tracer) RemoveTarget(pid uint32) error {
	m, f, err := t.entryMaps()
	if err != nil {
		return err
	}
	return errors.Join(deleteEntry(m, pid), deleteEntry(f, pid))
}

// AdoptExec adopts pid's exec made at at (an ExecArgvEvent's time) that
// matched the pattern, and returns its attach gap: how many records the
// process produced since its pending entry was made, which no trace will
// ever show (maps.h). The verdict acts only on exactly that exec's pending
// word, PENDING(at), which the kernel makes UNANN(at) (IORMESH_OP_VERDICT,
// decision #51); the process, which started before its exec, activates it
// at its next event. Any other word stays: a later exec's (a wrapper that
// exec'd the app before this verdict) is judged by its own record, and
// none means the process exited, as the kernel removed its entry, so
// adopted is false and the caller must not record an incarnation. A stale
// verdict thus never adopts a later process of the pid. The gap is read
// before the exchange, so it is a lower bound. A followed process's entry
// is left alone: the target class wins, and a removal by pid could take a
// later process's entry.
func (t *Tracer) AdoptExec(pid uint32, at uint64) (gap uint64, adopted bool, err error) {
	m, f, err := t.entryMaps()
	if err != nil {
		return 0, false, err
	}
	return adoptEntries(m, f, pid, at, func() (bool, error) {
		ret, err := t.userOp(opVerdict, uint64(pid), 0, at&timeMask)
		return ret == 1, err
	})
}

// adoptEntries is AdoptExec on target_map m and follow_map f, with verdict
// the kernel's exchange. A followed process is traced, so it counts no gap.
// So a gap here is that of the pid's earlier process, whose entry was left
// behind, and is not reported as this one's.
func adoptEntries(m, f targetStore, pid uint32, at uint64, verdict func() (bool, error)) (uint64, bool, error) {
	gap, adopted, err := adoptExec(m, pid, at, verdict)
	if err != nil || !adopted {
		return gap, adopted, err
	}
	if followed, err := hasEntry(f, pid); followed || err != nil {
		return 0, true, err
	}
	return gap, true, nil
}

// adoptExec is AdoptExec on m.
func adoptExec(m targetStore, pid uint32, at uint64, verdict func() (bool, error)) (uint64, bool, error) {
	v, ok, err := lookupTarget(m, pid)
	if err != nil || !ok || v.Word != word(statePending, at) {
		return 0, false, err
	}
	switch adopted, err := verdict(); {
	case err != nil:
		return 0, false, fmt.Errorf("adopt the exec of %d: %w", pid, err)
	case !adopted:
		return 0, false, nil // a later exec's word, or exited since the read
	}
	return uint64(v.Gap), true, nil
}

// IgnoreExec dismisses the exec reported by an ExecArgvEvent, made at
// since: its pending word becomes NONE, so no gap is counted for the
// process any more. It still costs what its set hint bit costs, the map
// lookups of each of its syscalls, as before wt4, and now one element of
// target_map until it exits (maps.h has the budget, task tu4).
// A word that is traced, or pending for a later exec of pid, stays — the
// process was adopted already, or a newer exec (jspawnhelper's JVM, sh -c
// 'exec java …') still awaits its own verdict. The kernel does it, by a
// compare-and-exchange from exactly PENDING(since) (IORMESH_OP_DISMISS,
// task wt4), as the verdict does (AdoptExec): the words are unique, so a
// later exec's cannot match. Before wt4 userspace read the entry, took it
// out of the map and put it back if a later exec had replaced it, and that
// lost the records the process made while the entry was out, uncounted,
// and could delete a newcomer's entry (a process reusing the pid) in the
// put-back's last step. The entry stays as a NONE word, as after a watch's
// withdrawal, until the process's exit removes it; a later exec's watch
// replaces the word in place.
// It needs no lookup-and-delete (hash maps, 5.14): the operation is a
// program's test run (5.10), so el9 and older kernels take the same path.
func (t *Tracer) IgnoreExec(pid uint32, since uint64) error {
	if _, err := t.userOp(opDismiss, uint64(pid), 0, since&timeMask); err != nil {
		return fmt.Errorf("dismiss exec of %d: %w", pid, err)
	}
	return nil
}

// Targeted reports whether pid is traced right now (a pending exec
// awaiting its verdict is not). For tests and diagnostics: the kernel
// changes the set by itself (children join, exited processes leave), so
// the answer can be stale by the time the caller acts on it.
func (t *Tracer) Targeted(pid uint32) (bool, error) {
	class, err := t.EntryClass(pid)
	return class != types.ClassUnknown, err
}

// targetStore is what this file needs of target_map: *bpf.BPFMap in the
// tracer, a fake in unit tests, which can land a kernel update between
// two of userspace's calls.
type targetStore interface {
	GetValue(key unsafe.Pointer) ([]byte, error)
	Update(key, value unsafe.Pointer) error
	UpdateValueFlags(key, value unsafe.Pointer, flags bpf.MapFlag) error
	DeleteKey(key unsafe.Pointer) error
}

var _ targetStore = (*bpf.BPFMap)(nil)

// entryMaps returns target_map and, in a session that follows, follow_map;
// otherwise that one is nil, as nothing is ever in it.
func (t *Tracer) entryMaps() (targets, followed targetStore, err error) {
	targets, err = t.targetMap()
	if err != nil || !t.follows {
		return targets, nil, err
	}
	m, err := t.module.GetMap(followMapName)
	if err != nil {
		return nil, nil, fmt.Errorf("get %s: %w", followMapName, err)
	}
	return targets, m, nil
}

// targetMap returns target_map, or errClosed once Close has started.
func (t *Tracer) targetMap() (targetStore, error) {
	if t.closed() {
		return nil, errClosed
	}
	m, err := t.module.GetMap(targetMapName)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", targetMapName, err)
	}
	return m, nil
}

// updateTarget makes pid a traced entry with an unknown start (TRACED(0)),
// replacing a pending one.
func updateTarget(m targetStore, pid uint32) error {
	v := targetValue{Word: word(stateTraced, 0)}
	if err := m.Update(unsafe.Pointer(&pid), unsafe.Pointer(&v)); err != nil {
		return fmt.Errorf("add target %d: %w", pid, err)
	}
	return nil
}

// lookupTarget reads pid's entry; ok is false when there is none.
func lookupTarget(m targetStore, pid uint32) (targetValue, bool, error) {
	raw, err := m.GetValue(unsafe.Pointer(&pid))
	if errors.Is(err, syscall.ENOENT) {
		return targetValue{}, false, nil
	}
	if err != nil {
		return targetValue{}, false, fmt.Errorf("look up target %d: %w", pid, err)
	}
	return decodeTargetValue(raw)
}

// decodeTargetValue reads a struct iormesh_target in host byte order,
// the order the kernel wrote it in.
func decodeTargetValue(raw []byte) (targetValue, bool, error) {
	if len(raw) != int(unsafe.Sizeof(targetValue{})) {
		return targetValue{}, false, fmt.Errorf("target value of %d bytes, want %d",
			len(raw), unsafe.Sizeof(targetValue{}))
	}
	return *(*targetValue)(unsafe.Pointer(&raw[0])), true, nil
}
