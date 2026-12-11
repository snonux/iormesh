package internal_test

// Root tests of the class and the budget (decision #48) with every kind of
// fork, a pending entry on a followed process, and many threads that exit
// at once. The processes are in forkclass_child_test.go. Listed in
// gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"reflect"
	"testing"
	"time"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"
	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// classWorker is a process that runs classCommand's commands.
type classWorker struct {
	in   io.Writer
	out  *bufio.Scanner
	pid  uint32
	stop func()
}

// startClassWorker starts one in the role classWork.
func startClassWorker() (*classWorker, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// No asynchronous preemption: the Go runtime then signals the worker's
	// own threads less, records TestActivationBySignal must tell from its
	// hook's (task os4).
	w, err := startNSWorkload("env", classRoleEnv+"="+classWork, "GODEBUG=asyncpreemptoff=1", self, "-test.run=^$")
	if err != nil {
		return nil, err
	}
	c := &classWorker{in: w.stdin, out: w.acks, pid: uint32(w.cmd.Process.Pid), stop: w.stop}
	if err := c.ready(); err != nil {
		w.stop()
		return nil, err
	}
	return c, nil
}

func (w *classWorker) ready() error {
	if !w.out.Scan() || w.out.Text() != "ready" {
		return fmt.Errorf("worker %d says %q, want ready (%v)", w.pid, w.out.Text(), w.out.Err())
	}
	return nil
}

// do runs one command. An answer other than "ok" and "ready" is a pid.
func (w *classWorker) do(format string, args ...any) (uint32, error) {
	cmd := fmt.Sprintf(format, args...)
	if _, err := io.WriteString(w.in, cmd+"\n"); err != nil {
		return 0, err
	}
	if !w.out.Scan() {
		return 0, fmt.Errorf("%s: no answer (%v)", cmd, w.out.Err())
	}
	var pid uint32
	switch answer := w.out.Text(); answer {
	case "ok", "ready":
		return 0, nil
	default:
		if _, err := fmt.Sscan(answer, &pid); err != nil {
			return 0, fmt.Errorf("%s: %s", cmd, answer)
		}
	}
	return pid, nil
}

// classEvents are copies of the fork records by the new process, of a new
// thread's record, and the classes of the group-dead exit records: of each
// process's first one. On a kernel whose exit tracepoint does not say
// which thread is last (el9), two threads that exit at once can both
// report the group dead (exec.c, ior_exit_group_dead). The first of them in
// the ring read the class before any thread removed the entries: a thread
// removes them after its own record. A later one can come after that and
// has the class unknown then (types.ClassUnknown), which is not the
// process's (task uw4). lateGroupDead counts those later records.
type classEvents struct {
	forks         map[uint32]types.TaskNewtaskEvent
	threads       []types.TaskNewtaskEvent
	exits         map[uint32]types.Class
	lateGroupDead int
}

func (e *classEvents) add(rec any) {
	switch r := rec.(type) {
	case *types.TaskNewtaskEvent:
		if r.Pid != r.Tid {
			e.threads = append(e.threads, *r)
		} else if !r.ChildOutOfScope() {
			e.forks[r.Pid] = *r
		}
	case *types.ProcessExitEvent:
		if r.GroupDead != 1 {
			return
		}
		if _, seen := e.exits[r.Pid]; seen {
			e.lateGroupDead++
			return
		}
		e.exits[r.Pid] = r.Class()
	}
}

// eventsUntilExit collects the records up to the exit of pid. The ring
// keeps their order, so a record made before it that is missing was never
// made, or was lost (which the callers check).
func eventsUntilExit(tr *ibpf.Tracer, pid uint32) (*classEvents, error) {
	e := &classEvents{forks: map[uint32]types.TaskNewtaskEvent{}, exits: map[uint32]types.Class{}}
	for deadline := time.After(5 * time.Second); ; {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return nil, errors.New("the records ended")
			}
			for _, rec := range batch {
				e.add(rec)
			}
			tr.Release(batch)
			if _, ok := e.exits[pid]; ok {
				return e, nil
			}
		case <-deadline:
			return nil, fmt.Errorf("no exit record of %d", pid)
		}
	}
}

// process checks the class in pid's fork and exit records, and its
// creator.
func (e *classEvents) process(what string, pid, creator uint32, class types.Class) error {
	fork, forked := e.forks[pid]
	exit, exited := e.exits[pid]
	if !forked || !exited || fork.CreatorPid != creator || fork.Class() != class || exit != class {
		return fmt.Errorf("%s: pid %d has a fork record %v (creator %d, class %d) and an exit record %v (class %d); want both, creator %d, class %d",
			what, pid, forked, fork.CreatorPid, fork.Class(), exited, exit, creator, class)
	}
	return nil
}

// tree checks the records of pid and of the one child it forked itself.
func (e *classEvents) tree(what string, pid, creator uint32, class types.Class) error {
	err := e.process(what, pid, creator, class)
	found := 0
	for child, fork := range e.forks {
		if fork.CreatorPid == pid {
			found++
			err = errors.Join(err, e.process(what+"'s child", child, pid, class))
		}
	}
	if found != 1 {
		err = errors.Join(err, fmt.Errorf("%s: %d has %d children, want 1", what, pid, found))
	}
	return err
}

// addEntry makes pid a target or a followed process.
func addEntry(tr *ibpf.Tracer, pid uint32, class types.Class) error {
	if class == types.ClassTarget {
		return tr.AddTarget(pid)
	}
	if added, err := tr.AddFollowed(pid); !added || err != nil {
		return fmt.Errorf("AddFollowed(%d): %v, %v", pid, added, err)
	}
	return nil
}

// checkForkKinds: the children of a target are targets, and those of a
// followed process are followed, and so are their own children. This holds
// for clone3, from the leader and from another thread, for vfork, and
// after the process itself has exec'd. Its new threads' records have its
// class.
func checkForkKinds(tr *ibpf.Tracer) error {
	var errs error
	for _, class := range []types.Class{types.ClassTarget, types.ClassFollowed} {
		if err := checkKindsOf(tr, class); err != nil {
			errs = errors.Join(errs, fmt.Errorf("class %d: %w", class, err))
		}
	}
	l, err := tr.Losses()
	if l.Refused != 0 || l.Total() != 0 {
		err = errors.Join(err, fmt.Errorf("refused children or lost records: %+v", l))
	}
	return errors.Join(errs, err)
}

func checkKindsOf(tr *ibpf.Tracer, class types.Class) error {
	w, err := startClassWorker()
	if err != nil {
		return err
	}
	stopped := false
	defer func() {
		if !stopped {
			w.stop()
		}
	}()
	if err := addEntry(tr, w.pid, class); err != nil {
		return err
	}
	pids := map[string]uint32{}
	for _, cmd := range []string{"tree", "thread-tree", "vfork", "exec"} {
		if pids[cmd], err = w.do("%s", cmd); err != nil {
			return err
		}
	}
	if pids["after exec"], err = w.do("tree"); err != nil {
		return err
	}
	if got, err := tr.EntryClass(w.pid); err != nil || got != class {
		return fmt.Errorf("after its exec, %d has class %d (%v)", w.pid, got, err)
	}
	stopped = true
	w.stop()
	e, err := eventsUntilExit(tr, w.pid)
	if err != nil {
		return err
	}
	if e.lateGroupDead > 0 {
		// For a series: how often two threads both reported the group dead.
		fmt.Printf("class %d: %d group-dead exit records after a process's first\n", class, e.lateGroupDead)
	}
	return e.kinds(w.pid, pids, class)
}

// kinds checks what checkKindsOf's commands, whose answers are pids, left.
func (e *classEvents) kinds(worker uint32, pids map[string]uint32, class types.Class) error {
	var errs error
	for _, cmd := range []string{"tree", "thread-tree", "after exec"} {
		errs = errors.Join(errs, e.tree(cmd, pids[cmd], worker, class))
	}
	errs = errors.Join(errs, e.process("vfork", pids["vfork"], worker, class))
	const vfork = unix.CLONE_VM | unix.CLONE_VFORK
	if flags := e.forks[pids["vfork"]].CloneFlags; flags&vfork != vfork {
		errs = errors.Join(errs, fmt.Errorf("the vfork child has clone flags %#x, want %#x in them", flags, vfork))
	}
	if len(e.threads) == 0 {
		errs = errors.Join(errs, errors.New("no record of a new thread"))
	}
	for _, r := range e.threads {
		if r.Pid == worker && r.Class() != class {
			errs = errors.Join(errs, fmt.Errorf("thread %d of %d has class %d", r.Tid, r.Pid, r.Class()))
		}
	}
	if got := e.exits[worker]; got != class {
		errs = errors.Join(errs, fmt.Errorf("the exit record of %d has class %d", worker, got))
	}
	return errs
}

// TestForkClassKinds: see checkForkKinds. TestForkClassPidNS runs it with
// the other fork handler.
func TestForkClassKinds(t *testing.T) {
	if err := checkForkKinds(openTracerWith(t, ibpf.Config{Followed: 8})); err != nil {
		t.Fatal(err)
	}
}

// newClassWorker is startClassWorker for a host test.
func newClassWorker(t *testing.T) *classWorker {
	t.Helper()
	requireRoot(t)
	w, err := startClassWorker()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.stop)
	return w
}

// must runs one of w's commands.
func (w *classWorker) must(t *testing.T, cmd string) uint32 {
	t.Helper()
	pid, err := w.do("%s", cmd)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// TestFollowBudgetGrandchildren: a followed process forks a child, which
// forks one. Its entry leaves room for none or one of them. The first
// without room is refused and counted. With no room, that is the child,
// and its own child is not traced either, but not counted, as the kernel
// does not know its creator. Only those with room have records. The
// counter is the one the session's message and summary show
// (TestFollowLimitNamed, internal/cli).
func TestFollowBudgetGrandchildren(t *testing.T) {
	for room := range uint32(2) {
		t.Run(fmt.Sprintf("room for %d", room), func(t *testing.T) {
			w := newClassWorker(t)
			tr := openTracerWith(t, ibpf.Config{Followed: 1 + room})
			if err := addEntry(tr, w.pid, types.ClassFollowed); err != nil {
				t.Fatal(err)
			}
			child := w.must(t, "tree")
			wantRefused(t, tr, 1)
			if err := tr.RemoveTarget(w.pid); err != nil {
				t.Fatal(err)
			}
			if err := tr.AddTarget(w.pid); err != nil {
				t.Fatal(err)
			}
			last := w.must(t, "tree") // a target's: the end of the records
			e, err := eventsUntilExit(tr, last)
			if err != nil {
				t.Fatal(err)
			}
			if room == 1 {
				if err := e.process("the child with room", child, w.pid, types.ClassFollowed); err != nil {
					t.Error(err)
				}
			}
			if n := len(e.forks); n != int(room)+2 {
				t.Errorf("%d processes have fork records, want %d and the target's two: %+v", n, room, e.forks)
			}
			wantRefused(t, tr, 1)
		})
	}
}

// tracerMap is one of tr's maps. The tracer offers no access to the raw
// entries, so this reads its module, which is not exported. The map stays
// usable until the tracer is closed.
func tracerMap(tr *ibpf.Tracer, name string) (*bpf.BPFMap, error) {
	module := reflect.ValueOf(tr).Elem().FieldByName("module")
	return (*bpf.Module)(module.UnsafePointer()).GetMap(name)
}

// rawTarget mirrors struct iormesh_target (maps.h): a word of state (bits
// 62 and 63) and time, the gap and a pad.
type rawTarget struct {
	Word     uint64
	Gap, Pad uint32
}

// The states of a word (maps.h, IORMESH_STATE_*).
const (
	rawNone    = 0
	rawUnann   = 1
	rawTraced  = 2
	rawPending = 3
)

// rawWord is the word of state and time.
func rawWord(state, time uint64) uint64 { return state<<62 | time&(1<<62-1) }

// putPending gives pid a pending entry, as its exec in a pattern session
// does. The caller has set its hint bit.
func putPending(tr *ibpf.Tracer, pid uint32, gap uint32, since uint64) error {
	m, err := tracerMap(tr, "target_map")
	if err != nil {
		return err
	}
	v := rawTarget{Word: rawWord(rawPending, since), Gap: gap}
	return m.Update(unsafe.Pointer(&pid), unsafe.Pointer(&v))
}

// getTarget is pid's entry in target_map, and whether there is one.
func getTarget(tr *ibpf.Tracer, pid uint32) (rawTarget, bool, error) {
	m, err := tracerMap(tr, "target_map")
	if err != nil {
		return rawTarget{}, false, err
	}
	raw, err := m.GetValue(unsafe.Pointer(&pid))
	if errors.Is(err, unix.ENOENT) {
		return rawTarget{}, false, nil
	}
	if err != nil || len(raw) != int(unsafe.Sizeof(rawTarget{})) {
		return rawTarget{}, false, fmt.Errorf("target_map's entry of %d: %d bytes, %w", pid, len(raw), err)
	}
	return *(*rawTarget)(unsafe.Pointer(&raw[0])), true, nil
}

// followedSize is the size of a follow_map value, struct iormesh_followed
// (maps.h): the word, which comes first, and the creator's link (decision
// #52).
const followedSize = 32

// rawEntries shows pid's entries in both maps: "T" (traced), "P" (pending),
// "U" (not announced yet), "N" (withdrawn) or "-", then "F" (traced), "U",
// "N" or "-".
func rawEntries(tr *ibpf.Tracer, pid uint32) (string, error) {
	s := "-"
	v, ok, err := getTarget(tr, pid)
	if ok {
		s = map[uint64]string{rawTraced: "T", rawPending: "P", rawUnann: "U", rawNone: "N"}[v.Word>>62]
	}
	f, err2 := tracerMap(tr, "follow_map")
	if err := errors.Join(err, err2); err != nil {
		return "", err
	}
	raw, err := f.GetValue(unsafe.Pointer(&pid))
	switch {
	case err == nil && len(raw) == followedSize:
		w := *(*uint64)(unsafe.Pointer(&raw[0]))
		return s + map[uint64]string{rawTraced: "F", rawUnann: "U", rawNone: "N"}[w>>62], nil
	case errors.Is(err, unix.ENOENT):
		return s + "-", nil
	}
	return "", fmt.Errorf("follow_map's entry of %d: %d bytes, %w", pid, len(raw), err)
}

// hintWord is the word at index word of one of the hint bitmaps.
func hintWord(tr *ibpf.Tracer, name string, word uint32) (uint64, error) {
	m, err := tracerMap(tr, name)
	if err != nil {
		return 0, err
	}
	raw, err := m.GetValue(unsafe.Pointer(&word))
	if err != nil || len(raw) != 8 {
		return 0, fmt.Errorf("%s word %d: %d bytes, %w", name, word, len(raw), err)
	}
	return *(*uint64)(unsafe.Pointer(&raw[0])), nil
}

// TestPendingOnFollowed: a followed process also has a pending entry, put
// into the map here, as no exec can be timed to leave one. It is traced,
// and so are its children, so the entry's gap does not grow. A dismissal
// removes only that entry. A match makes the process a target and reports
// no gap, as the entry's gap is not its own; its followed entry stays
// until the process activates its target word itself, at its fork here,
// which frees its followed room (decision #52; nothing else removes an
// entry by pid, #51). The exec's time is a bound taken after the worker
// started, as a real exec's is, so the match's UNANN word lets it activate.
func TestPendingOnFollowed(t *testing.T) {
	const gap = 7
	w := newClassWorker(t)
	tr := openTracerWith(t, ibpf.Config{Followed: 4, ExecWatch: true})
	since, ok, err := tr.TakeBound()
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := func(what, entries string) {
		t.Helper()
		if got, err := rawEntries(tr, w.pid); err != nil || got != entries {
			t.Fatalf("%s: entries %s (%v), want %s", what, got, err, entries)
		}
	}
	tree := func(what string, class types.Class) {
		t.Helper()
		child := w.must(t, "tree")
		e, err := eventsUntilExit(tr, child)
		if err == nil {
			err = e.tree(what, child, w.pid, class)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	pending := func() {
		t.Helper()
		if err := putPending(tr, w.pid, gap, since); err != nil {
			t.Fatal(err)
		}
		tree("pending and followed", types.ClassFollowed)
		want("after its work", "PF")
		if v, _, err := getTarget(tr, w.pid); err != nil || v.Gap != gap {
			t.Fatalf("the pending entry is %+v (%v), want gap %d", v, err, gap)
		}
	}
	if err := addEntry(tr, w.pid, types.ClassFollowed); err != nil {
		t.Fatal(err)
	}
	pending()
	if err := tr.IgnoreExec(w.pid, since); err != nil {
		t.Fatal(err)
	}
	want("dismissed", "NF")
	tree("dismissed", types.ClassFollowed)
	pending()
	if got, adopted, err := tr.AdoptExec(w.pid, since); got != 0 || !adopted || err != nil {
		t.Fatalf("AdoptExec: gap %d, adopted %v (%v); want it adopted with gap 0", got, adopted, err)
	}
	want("matched", "UF")
	tree("matched", types.ClassTarget)
	want("activated", "T-")
}

// mapKeys are the keys of one of tr's maps.
func mapKeys(t *testing.T, tr *ibpf.Tracer, name string) []uint32 {
	t.Helper()
	m, err := tracerMap(tr, name)
	if err != nil {
		t.Fatal(err)
	}
	var keys []uint32
	it := m.Iterator()
	for it.Next() {
		keys = append(keys, *(*uint32)(unsafe.Pointer(&it.Key()[0])))
	}
	if it.Err() != nil {
		t.Fatal(it.Err())
	}
	return keys
}

// stormCycles times, both processes of TestExitStorm run stormProcesses
// processes at once.
const (
	stormCycles    = 25
	stormProcesses = 4
)

// TestExitStorm: processes with many threads, children of a target and of
// a followed process, exit at the same time, each with all its threads at
// once. After all cycles, both maps have just the two parents, and the
// kernel's hint bitmap has no bit: none was left, and none was cleared
// twice, which would borrow from another bit. The parents' bits are in
// userspace's bitmap.
//
// Nothing forces two threads to take their process for dead at once, and
// on a kernel whose exit tracepoint says which thread is last, they
// cannot. The harness of the hint bits (internal/generate) forces it.
func TestExitStorm(t *testing.T) {
	tg, peer := newClassWorker(t), newClassWorker(t)
	tr := openTracerWith(t, ibpf.Config{Followed: 2 * stormProcesses})
	defer func() {
		// A skipped exit hook leaves an entry and a hint bit. Missed is how
		// often the kernel skipped a program, for any process on the host.
		if t.Failed() {
			l, err := tr.Losses()
			t.Logf("runs the kernel skipped (Missed): %d, all losses: %+v (%v)", l.Missed, l, err)
		}
	}()
	if err := errors.Join(addEntry(tr, tg.pid, types.ClassTarget), addEntry(tr, peer.pid, types.ClassFollowed)); err != nil {
		t.Fatal(err)
	}
	go func() { // ends with the tracer
		for batch := range tr.Records() {
			tr.Release(batch)
		}
	}()
	done := make(chan error)
	for _, w := range []*classWorker{tg, peer} {
		go func() {
			var err error
			for cycle := 0; cycle < stormCycles && err == nil; cycle++ {
				_, err = w.do("storm %d", stormProcesses)
			}
			done <- err
		}()
	}
	if err := errors.Join(<-done, <-done); err != nil {
		t.Fatal(err)
	}
	if got := mapKeys(t, tr, "target_map"); !reflect.DeepEqual(got, []uint32{tg.pid}) {
		t.Errorf("target_map has %v, want the target %d alone", got, tg.pid)
	}
	if got := mapKeys(t, tr, "follow_map"); !reflect.DeepEqual(got, []uint32{peer.pid}) {
		t.Errorf("follow_map has %v, want the followed process %d alone", got, peer.pid)
	}
	// The two live processes keep their bits, which userspace set in the
	// same bitmap (decision #51); every child's went at its exit.
	set, live := 0, 0
	for word := range uint32(1 << 16) {
		v, err := hintWord(tr, "target_hint_kern", word)
		if err != nil {
			t.Fatal(err)
		}
		for _, pid := range []uint32{tg.pid, peer.pid} {
			if pid>>6 == word && v>>(pid&63)&1 == 1 {
				v &^= 1 << (pid & 63)
				live++
			}
		}
		set += bits.OnesCount64(v)
	}
	if set != 0 || live != 2 {
		t.Errorf("%d bits are left in the hint bitmap besides the live processes' (%d of 2 set), want none",
			set, live)
	}
	if l, err := tr.Losses(); err != nil || l.Refused != 0 {
		t.Errorf("%d children refused (%v), want none", l.Refused, err)
	}
}
