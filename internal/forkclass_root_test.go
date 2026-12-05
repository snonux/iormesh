package internal_test

// Root tests of the class the kernel gives a process, and of the budget of
// the followed ones (decision #48), on the real BPF object and on
// processes the tests start. The cases that need another process between
// two of the hook's map calls are in internal/generate's harnesses.
// Listed in gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// classRecords collects the classes of the fork records, and of the
// group-dead exit records, of pids until each has both, or until a time
// limit for those that are missing.
func classRecords(tr *ibpf.Tracer, pids ...uint32) (forks, exits map[uint32]types.Class) {
	forks, exits = map[uint32]types.Class{}, map[uint32]types.Class{}
	complete := func() bool {
		for _, pid := range pids {
			_, forked := forks[pid]
			if _, exited := exits[pid]; !forked || !exited {
				return false
			}
		}
		return true
	}
	deadline := time.After(3 * time.Second)
	for !complete() {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return forks, exits
			}
			for _, rec := range batch {
				switch r := rec.(type) {
				case *types.TaskNewtaskEvent:
					if r.Pid == r.Tid && !r.ChildOutOfScope() {
						forks[r.Pid] = r.Class()
					}
				case *types.ProcessExitEvent:
					if r.GroupDead == 1 {
						exits[r.Pid] = r.Class()
					}
				}
			}
		case <-deadline:
			return forks, exits
		}
	}
	return forks, exits
}

// wantEntry checks the class of pid's entry.
func wantEntry(t *testing.T, tr *ibpf.Tracer, what string, pid uint32, want types.Class) {
	t.Helper()
	if got, err := tr.EntryClass(pid); err != nil || got != want {
		t.Fatalf("%s: pid %d has class %d (%v), want %d", what, pid, got, err, want)
	}
}

// wantRefused checks how many children had no room, and that no record
// counts as lost for them.
func wantRefused(t *testing.T, tr *ibpf.Tracer, want uint64) {
	t.Helper()
	l, err := tr.Losses()
	if err != nil || l.Refused != want || l.Kernel != 0 {
		t.Fatalf("%d children refused, %d records lost (%v); want %d and 0", l.Refused, l.Kernel, err, want)
	}
}

// TestForkClassInherited: the child of a target is a target, and that of a
// followed process is followed, also after its exec. Its fork and exit
// records say so. Each exit frees its room: with room for one child, 20
// followed children, one after the other, are all traced.
func TestForkClassInherited(t *testing.T) {
	tg, peer := startScript(t, "bash", "-c", forkingScript), startScript(t, "bash", "-c", forkingScript)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()}, Followed: 2})
	if added, err := tr.AddFollowed(peer.pid()); !added || err != nil {
		t.Fatalf("AddFollowed: %v, %v", added, err)
	}
	wantEntry(t, tr, "the target", tg.pid(), types.ClassTarget)
	wantEntry(t, tr, "the followed process", peer.pid(), types.ClassFollowed)
	if added, err := tr.AddFollowed(tg.pid()); added || err != nil {
		t.Fatalf("AddFollowed of a target: %v, %v; want it left alone", added, err)
	}
	for i := range 20 {
		for class, parent := range map[types.Class]*target{types.ClassTarget: tg, types.ClassFollowed: peer} {
			child := pokeChild(t, parent)
			forks, exits := classRecords(tr, child)
			if forks[child] != class || exits[child] != class {
				t.Fatalf("round %d: child %d of %d: fork records %v, exit records %v; want class %d in both",
					i, child, parent.pid(), forks, exits, class)
			}
			wantEntry(t, tr, "the exited child", child, types.ClassUnknown)
		}
	}
	wantRefused(t, tr, 0)
}

// TestFollowBudget: with no room left, a followed process's children are
// not traced and each is counted, apart from lost records. The session
// cannot follow another process either. A target, its child and another
// explicit target still get their room. A followed process that becomes a
// target frees its own.
func TestFollowBudget(t *testing.T) {
	tg, peer := startScript(t, "bash", "-c", forkingScript), startScript(t, "bash", "-c", forkingScript)
	other, last := startTarget(t), startTarget(t)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()}, Followed: 1})
	if added, err := tr.AddFollowed(peer.pid()); !added || err != nil {
		t.Fatalf("AddFollowed: %v, %v", added, err)
	}
	if added, err := tr.AddFollowed(other.pid()); added || !errors.Is(err, ibpf.ErrFollowedFull) {
		t.Fatalf("AddFollowed without room: %v, %v; want ErrFollowedFull", added, err)
	}
	for n := range uint64(3) {
		child := pokeChild(t, peer)
		wantEntry(t, tr, "the refused child", child, types.ClassUnknown)
		wantRefused(t, tr, n+1)
	}
	child := pokeChild(t, tg)
	if forks, exits := classRecords(tr, child); len(forks) != 1 || forks[child] != types.ClassTarget ||
		exits[child] != types.ClassTarget {
		t.Fatalf("fork records %v, exit records %v; want those of the target's child %d alone", forks, exits, child)
	}
	if err := errors.Join(tr.AddTarget(other.pid()), tr.AddTarget(peer.pid())); err != nil {
		t.Fatal(err)
	}
	wantEntry(t, tr, "another explicit target", other.pid(), types.ClassTarget)
	wantEntry(t, tr, "the followed process made a target", peer.pid(), types.ClassTarget)
	if added, err := tr.AddFollowed(last.pid()); !added || err != nil {
		t.Fatalf("AddFollowed after the move: %v, %v; want its room", added, err)
	}
	child = pokeChild(t, peer)
	if forks, _ := classRecords(tr, child); forks[child] != types.ClassTarget {
		t.Fatalf("fork records %v; want a target's child %d", forks, child)
	}
	wantRefused(t, tr, 3)
}

// TestPromotedFreesSlot (decision #52): a followed process taken on as a
// target frees its followed room when it activates its target word itself,
// at its own event (its fork here). With room for two, a and b are
// followed; a is taken on and has not activated its followed word yet. a's
// target word is activated by the activation pass, an iterator, which
// deletes nothing: the pid could be another process's by then. a keeps its
// room (a known limit) until it exits. b's own fork activates its word and
// frees b's room, which a third process then gets; a fourth finds none.
func TestPromotedFreesSlot(t *testing.T) {
	a, b := startScript(t, "bash", "-c", forkingScript), startScript(t, "bash", "-c", forkingScript)
	third, fourth := startTarget(t), startTarget(t)
	tr := openTracerWith(t, ibpf.Config{Followed: 2})
	takeOn := func(p *target, class types.Class) {
		t.Helper()
		if _, ad, err := tr.TakeOn(p.pid(), class, func() bool { return true }); err != nil || !ad.Taken() {
			t.Fatalf("take %d on as class %d: %d, %v", p.pid(), class, ad, err)
		}
	}
	takeOn(a, types.ClassFollowed)
	if added, err := tr.AddFollowed(b.pid()); !added || err != nil {
		t.Fatalf("AddFollowed %d: %v, %v", b.pid(), added, err)
	}
	takeOn(a, types.ClassTarget)
	if err := tr.ActivationPass(); err != nil {
		t.Fatal(err)
	}
	takeOn(b, types.ClassTarget)
	child := pokeChild(t, b)
	if forks, _ := classRecords(tr, child); forks[child] != types.ClassTarget {
		t.Fatalf("fork records %v; want b's child %d a target", forks, child)
	}
	ea, err1 := rawEntries(tr, a.pid())
	eb, err2 := rawEntries(tr, b.pid())
	if err := errors.Join(err1, err2); err != nil || ea != "TU" || eb != "T-" {
		t.Fatalf("entries of a %s, of b %s (%v); want TU (an iterator activated it) and T- (its own fork did)",
			ea, eb, err)
	}
	if added, err := tr.AddFollowed(third.pid()); !added || err != nil {
		t.Fatalf("AddFollowed in b's room: %v, %v", added, err)
	}
	if added, err := tr.AddFollowed(fourth.pid()); added || !errors.Is(err, ibpf.ErrFollowedFull) {
		t.Fatalf("AddFollowed without room: %v, %v; want ErrFollowedFull", added, err)
	}
}

// TestFollowWalk (decision #52): follow_map is full, room for two, with p
// and its child d, both followed. p is taken on as a target, and d has not
// been moved (no session does it here). d forks e: the fork hook walks d's
// link to p, whose target word has p's start at or before its bound, and
// puts e into target_map instead of refusing it. Without the walk, e is
// refused, counted, and untraced.
func TestFollowWalk(t *testing.T) {
	p := startScript(t, "bash", "-c", "read -r _; ("+forkingScript+"); true")
	tr := openTracerWith(t, ibpf.Config{Followed: 2})
	if _, a, err := tr.TakeOn(p.pid(), types.ClassFollowed, func() bool { return true }); err != nil || !a.Taken() {
		t.Fatalf("take p on as followed: %d, %v", a, err)
	}
	if _, err := p.stdin.Write([]byte("start\n")); err != nil {
		t.Fatal(err)
	}
	d, err := forkedBy(tr, p.pid())
	if err != nil {
		t.Fatal(err)
	}
	if _, a, err := tr.TakeOn(p.pid(), types.ClassTarget, func() bool { return true }); err != nil || !a.Taken() {
		t.Fatalf("take p on as a target: %d, %v", a, err)
	}
	e := pokeChild(t, p)
	if forks, exits := classRecords(tr, e); forks[e] != types.ClassTarget || exits[e] != types.ClassTarget {
		t.Fatalf("d %d forked e %d: fork records %v, exit records %v; want e a target", d, e, forks, exits)
	}
	wantRefused(t, tr, 0)
}

// forkedBy returns the pid of the first new process creator forks, a
// followed one, from its fork record.
func forkedBy(tr *ibpf.Tracer, creator uint32) (uint32, error) {
	var child *types.TaskNewtaskEvent
	_, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if r, ok := rec.(*types.TaskNewtaskEvent); ok && r.CreatorPid == creator && r.Pid == r.Tid {
			child = r
		}
		return child != nil
	})
	if err == nil && child.Class() != types.ClassFollowed {
		err = errors.New("the child is not followed")
	}
	if err != nil {
		return 0, err
	}
	return child.Pid, nil
}

// TestFullTargetMapKeepsFollowed: a followed process cannot become a
// target, as target_map is full. It stays followed, and so are its new
// children: AddTarget removes the followed entry only after its insert.
func TestFullTargetMapKeepsFollowed(t *testing.T) {
	peer := startScript(t, "bash", "-c", forkingScript)
	tr := openTracerWith(t, ibpf.Config{Followed: 2})
	if err := addEntry(tr, peer.pid(), types.ClassFollowed); err != nil {
		t.Fatal(err)
	}
	if _, err := fillTargets(tr); err != nil {
		t.Fatal(err)
	}
	if err := tr.AddTarget(peer.pid()); !errors.Is(err, unix.E2BIG) {
		t.Fatalf("AddTarget with a full target_map: %v, want %v", err, unix.E2BIG)
	}
	if got, err := rawEntries(tr, peer.pid()); err != nil || got != "-F" {
		t.Errorf("its entries are %s (%v), want -F", got, err)
	}
	child := pokeChild(t, peer)
	if forks, _ := classRecords(tr, child); forks[child] != types.ClassFollowed {
		t.Errorf("fork records %v; want a followed child %d", forks, child)
	}
	wantRefused(t, tr, 0)
}

// TestFollowOffHasNoRoom: without room for followed processes there is no
// followed class, and a target's child is a target, as ever.
func TestFollowOffHasNoRoom(t *testing.T) {
	tg := startScript(t, "bash", "-c", forkingScript)
	tr := openTracer(t, tg.pid())
	if added, err := tr.AddFollowed(tg.pid()); added || err == nil {
		t.Fatalf("AddFollowed: %v, %v; want an error", added, err)
	}
	child := pokeChild(t, tg)
	if forks, exits := classRecords(tr, child); forks[child] != types.ClassTarget || exits[child] != types.ClassTarget {
		t.Fatalf("fork records %v, exit records %v; want class target for %d", forks, exits, child)
	}
	wantRefused(t, tr, 0)
}
