package bpf

import (
	"errors"
	"syscall"
	"testing"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"
)

// fakeTargets is a target_map in memory. after, when set, runs once after
// the next read (GetValue or GetValueAndDeleteKey): the kernel acting
// between userspace's read and its next call. takeOutErr, when set, is
// what GetValueAndDeleteKey fails with (a kernel before 5.14 has no
// lookup-and-delete on hash maps); takeOuts counts its calls.
type fakeTargets struct {
	m          map[uint32]targetValue
	after      func(*fakeTargets)
	takeOutErr error
	takeOuts   int
	// full makes every insert of a new key fail as a full hash map's does.
	full bool
}

func newFakeTargets() *fakeTargets { return &fakeTargets{m: map[uint32]targetValue{}} }

func (f *fakeTargets) kernel() {
	if hook := f.after; hook != nil {
		f.after = nil
		hook(f)
	}
}

func (f *fakeTargets) GetValue(key unsafe.Pointer) ([]byte, error) {
	defer f.kernel()
	v, ok := f.m[*(*uint32)(key)]
	if !ok {
		return nil, syscall.ENOENT
	}
	return encodeTarget(v), nil
}

func (f *fakeTargets) GetValueAndDeleteKey(key unsafe.Pointer) ([]byte, error) {
	defer f.kernel()
	f.takeOuts++
	if f.takeOutErr != nil {
		return nil, f.takeOutErr
	}
	pid := *(*uint32)(key)
	v, ok := f.m[pid]
	if !ok {
		return nil, syscall.ENOENT
	}
	delete(f.m, pid)
	return encodeTarget(v), nil
}

func (f *fakeTargets) Update(key, value unsafe.Pointer) error {
	return f.UpdateValueFlags(key, value, bpf.MapFlagUpdateAny)
}

func (f *fakeTargets) UpdateValueFlags(key, value unsafe.Pointer, flags bpf.MapFlag) error {
	pid := *(*uint32)(key)
	_, ok := f.m[pid]
	switch {
	case flags == bpf.MapFlagUpdateExist && !ok:
		return syscall.ENOENT
	case flags == bpf.MapFlagUpdateNoExist && ok:
		return syscall.EEXIST
	case !ok && f.full:
		return syscall.E2BIG
	}
	f.m[pid] = *(*targetValue)(value)
	return nil
}

func (f *fakeTargets) DeleteKey(key unsafe.Pointer) error {
	pid := *(*uint32)(key)
	if _, ok := f.m[pid]; !ok {
		return syscall.ENOENT
	}
	delete(f.m, pid)
	return nil
}

func encodeTarget(v targetValue) []byte {
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(&v)), unsafe.Sizeof(v))...)
}

func pending(since uint64, gap uint32) targetValue {
	return targetValue{Word: word(statePending, since), Gap: gap}
}

// tracedValue is a TRACED entry with an unknown start, as AddTarget writes.
var tracedValue = targetValue{Word: word(stateTraced, 0)}

const execPid = 4242

func alwaysAlive() bool { return true }

// kernelVerdict is the kernel's IORMESH_OP_VERDICT on f: pid's word, if it
// is exactly PENDING(at), becomes UNANN(at).
func kernelVerdict(f *fakeTargets, pid uint32, at uint64) func() (bool, error) {
	return func() (bool, error) {
		v, ok := f.m[pid]
		if !ok || v.Word != word(statePending, at) {
			return false, nil
		}
		v.Word = word(stateUnann, at)
		f.m[pid] = v
		return true, nil
	}
}

// TestVerdictExact (decision #51): a verdict acts only on the pending word
// of the exec it judged. One on an earlier exec leaves a later exec's word
// alone, gap and all; the later exec's own verdict adopts it.
func TestVerdictExact(t *testing.T) {
	f := newFakeTargets()
	f.m[execPid] = pending(2, 3)
	if gap, adopted, err := adoptExec(f, execPid, 1, kernelVerdict(f, execPid, 1)); adopted || gap != 0 ||
		err != nil || f.m[execPid] != pending(2, 3) {
		t.Fatalf("stale verdict: %d, %v, %v, entry %+v; want nothing changed", gap, adopted, err, f.m[execPid])
	}
	gap, adopted, err := adoptExec(f, execPid, 2, kernelVerdict(f, execPid, 2))
	if !adopted || gap != 3 || err != nil || f.m[execPid].Word != word(stateUnann, 2) {
		t.Fatalf("own verdict: %d, %v, %v, entry %+v; want adopted with gap 3, UNANN(2)",
			gap, adopted, err, f.m[execPid])
	}
}

// TestIgnoreExecRacingNextExec: the process execs again (jspawnhelper,
// then the JVM) right after the dismissal of its first exec read the
// entry. The second exec's pending entry must survive, so the verdict on
// the second exec adopts it, with the gap that entry counted.
func TestIgnoreExecRacingNextExec(t *testing.T) {
	f := newFakeTargets()
	f.m[execPid] = pending(1, 0)
	f.after = func(f *fakeTargets) { f.m[execPid] = pending(2, 7) }
	if err := ignoreExec(f, execPid, 1, alwaysAlive); err != nil {
		t.Fatal(err)
	}
	gap, adopted, err := adoptExec(f, execPid, 2, kernelVerdict(f, execPid, 2))
	if err != nil || !adopted || gap != 7 {
		t.Fatalf("adoptExec after a racing exec = %d, %v, %v: want adopted with gap 7", gap, adopted, err)
	}
}

// TestIgnoreExecKeepsLaterExec: the entry already belongs to a later exec
// when the first one is dismissed; it stays, gap and all, and is never
// taken out (records made while it was out would miss the gap).
func TestIgnoreExecKeepsLaterExec(t *testing.T) {
	f := newFakeTargets()
	f.m[execPid] = pending(2, 3)
	if err := ignoreExec(f, execPid, 1, alwaysAlive); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.m[execPid]; !ok || got != pending(2, 3) || f.takeOuts != 0 {
		t.Fatalf("entry after dismissing an older exec = %+v, %v (%d take-outs): want %+v, none taken out",
			got, ok, f.takeOuts, pending(2, 3))
	}
}

// TestIgnoreExecKeepsTraced: an adopted process is not dismissed by a
// stale record of an earlier exec, and its entry is never taken out —
// its syscalls in that window would be lost without a count.
func TestIgnoreExecKeepsTraced(t *testing.T) {
	f := newFakeTargets()
	f.m[execPid] = tracedValue
	if err := ignoreExec(f, execPid, 1, alwaysAlive); err != nil {
		t.Fatal(err)
	}
	if got := f.m[execPid]; got.State() != stateTraced || f.takeOuts != 0 {
		t.Fatalf("traced entry after a dismissal = %+v (%d take-outs): want traced, never taken out",
			got, f.takeOuts)
	}
}

// TestIgnoreExecWithoutLookupAndDelete: a kernel before 5.14 has no
// lookup-and-delete on hash maps (ENOTSUPP, 524, or EINVAL). The
// dismissal still removes its own pending entry and never fails — an
// error would end the session at the first exec that does not match.
func TestIgnoreExecWithoutLookupAndDelete(t *testing.T) {
	for _, errno := range []syscall.Errno{errENOTSUPP, syscall.EINVAL} {
		f := newFakeTargets()
		f.takeOutErr = errno
		f.m[execPid] = pending(1, 5)
		if err := ignoreExec(f, execPid, 1, alwaysAlive); err != nil {
			t.Fatalf("errno %d: dismissal failed: %v", errno, err)
		}
		if _, ok := f.m[execPid]; ok {
			t.Fatalf("errno %d: dismissed entry still there: %+v", errno, f.m[execPid])
		}
	}
}

// TestIgnoreExecRemovesOwnEntry: the dismissed exec's own entry goes.
func TestIgnoreExecRemovesOwnEntry(t *testing.T) {
	f := newFakeTargets()
	f.m[execPid] = pending(1, 5)
	if err := ignoreExec(f, execPid, 1, alwaysAlive); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.m[execPid]; ok {
		t.Fatalf("dismissed entry still there: %+v", f.m[execPid])
	}
	if err := ignoreExec(f, execPid, 1, alwaysAlive); err != nil {
		t.Fatalf("dismissing a missing entry: %v", err)
	}
}

// TestIgnoreExecExitedWhilePutBack: a later exec's entry was taken out
// and the process exited before it was put back — its exit found nothing
// to remove, so the put-back entry must go again, or a process reusing
// the PID would be adopted on the later exec's verdict.
func TestIgnoreExecExitedWhilePutBack(t *testing.T) {
	f := newFakeTargets()
	f.m[execPid] = pending(1, 0)
	f.after = func(f *fakeTargets) { f.m[execPid] = pending(2, 3) }
	if err := ignoreExec(f, execPid, 1, func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.m[execPid]; ok {
		t.Fatalf("entry of an exited process left behind: %+v", f.m[execPid])
	}
	if _, adopted, err := adoptExec(f, execPid, 2, kernelVerdict(f, execPid, 2)); err != nil || adopted {
		t.Fatalf("adoptExec of an exited process = %v, %v: want not adopted", adopted, err)
	}
}

// fakeFollowed is a follow_map in memory. Its values are a followedValue,
// so it has its own insert, which keeps the word in a targetValue.
type fakeFollowed struct{ fakeTargets }

func (f *fakeFollowed) UpdateValueFlags(key, value unsafe.Pointer, flags bpf.MapFlag) error {
	v := targetValue{Word: (*followedValue)(value).Word}
	return f.fakeTargets.UpdateValueFlags(key, unsafe.Pointer(&v), flags)
}

// TestAddFollowed (decisions #45, #48): a followed peer's insert goes into
// follow_map and never replaces an entry of either map - the kernel added
// a traced one already, and a pending one awaits its verdict. A full
// follow_map is an error of its own and leaves both maps alone; a full
// target_map does not matter.
func TestAddFollowed(t *testing.T) {
	m, f := newFakeTargets(), &fakeFollowed{*newFakeTargets()}
	m.full = true
	if added, err := addFollowed(m, f, 1); !added || err != nil || len(f.m) != 1 || len(m.m) != 0 ||
		f.m[1].Word != word(stateTraced, 0) {
		t.Fatalf("new pid: %v, %v, followed %v, targets %v", added, err, f.m, m.m)
	}
	m.m[2], m.m[3] = pending(7, 3), tracedValue
	for _, pid := range []uint32{1, 2, 3} {
		before := m.m[pid]
		if added, err := addFollowed(m, f, pid); added || err != nil || m.m[pid] != before || len(f.m) != 1 {
			t.Errorf("pid %d: %v, %v, target %+v, followed %v; want nothing changed", pid, added, err, m.m[pid], f.m)
		}
	}
	f.full = true
	if added, err := addFollowed(m, f, 4); added || !errors.Is(err, ErrFollowedFull) || len(f.m) != 1 || len(m.m) != 2 {
		t.Errorf("full map: %v, %v, followed %v, targets %v; want ErrFollowedFull and both as before",
			added, err, f.m, m.m)
	}
}

// TestAdoptFollowedGap (decision #48): a followed process is traced, so the
// gap in its pending entry is that of the pid's earlier process, whose
// exit hook was skipped. The match makes it a target without that gap; its
// followed entry stays (decision #51: no removal by pid), as the target
// class wins. Without following, and for a process that is not followed,
// the gap stays.
func TestAdoptFollowedGap(t *testing.T) {
	for _, c := range []struct {
		followed, off bool
		gap           uint64
	}{{followed: true}, {gap: 7}, {off: true, gap: 7}} {
		m, f := newFakeTargets(), &fakeFollowed{*newFakeTargets()}
		m.m[execPid] = pending(1, 7)
		if c.followed {
			f.m[execPid] = targetValue{}
		}
		var follow targetStore
		if !c.off {
			follow = f
		}
		kept := 0
		if c.followed {
			kept = 1
		}
		gap, adopted, err := adoptEntries(m, follow, execPid, 1, kernelVerdict(m, execPid, 1))
		if err != nil || !adopted || gap != c.gap || m.m[execPid].Word != word(stateUnann, 1) || len(f.m) != kept {
			t.Errorf("%+v: gap %d, adopted %v (%v), target %+v, followed %v; want gap %d, UNANN(1), followed kept",
				c, gap, adopted, err, m.m[execPid], f.m, c.gap)
		}
	}
}

// TestAddFollowedRace: the kernel adds a target_map entry, a target's child
// or a pending exec, between the first look and the insert. That entry
// decides, so the insert is taken back, and its room is free again.
func TestAddFollowedRace(t *testing.T) {
	for _, v := range []targetValue{tracedValue, pending(7, 0)} {
		m, f := newFakeTargets(), &fakeFollowed{*newFakeTargets()}
		m.after = func(m *fakeTargets) { m.m[1] = v }
		if added, err := addFollowed(m, f, 1); added || err != nil || m.m[1] != v || len(f.m) != 0 {
			t.Errorf("entry %+v: %v, %v, target %+v, followed %v; want the entry alone", v, added, err, m.m[1], f.m)
		}
	}
}
