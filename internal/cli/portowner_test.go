package cli

// A followed process becomes its port's new owner (decision #48): the
// kernel has to make it a target, or its new children get the followed
// class and need room in the followed ones' budget.

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"
	"time"

	"iormesh/internal/schema"
	"iormesh/internal/target"
	"iormesh/internal/types"
)

// followedOwner is a port session whose target has exited. The followed
// pid 20 holds the port now, but the session has not looked yet.
func followedOwner(t *testing.T) *followTest {
	t.Helper()
	ft := newFollowPortTest(t)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	ft.live[10], ft.holders = false, nil
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, false, "within the grace")
	ft.now = ft.now.Add(2 * time.Second)
	ft.holders = []uint32{20}
	return ft
}

// wantNotOwner checks that pid 20 has not become a target, neither in the
// session nor on stderr, and which targets were added and entries removed.
func (ft *followTest) wantNotOwner(targeted, removed []uint32) {
	ft.t.Helper()
	ft.wantLog(0, "following new owner")
	if hop, ok := ft.s.local.graph.traced(incarnation{20, 1}); ok && hop == 0 {
		ft.t.Error("the process is a target of the session")
	}
	if !slices.Equal(ft.tr.targeted, targeted) || !slices.Equal(ft.tr.removed, removed) {
		ft.t.Errorf("targets added %v, entries removed %v; want %v and %v", ft.tr.targeted, ft.tr.removed, targeted, removed)
	}
}

// TestPortOwnerOnce: the new owner is named once. What following it has
// done already is not repeated: the seeding and the attach event.
func TestPortOwnerOnce(t *testing.T) {
	ft := followedOwner(t)
	seeds := len(ft.tr.seeded)
	mustEnded(t, ft.s, false, "the followed process owns the port")
	mustEnded(t, ft.s, false, "the owner runs")
	ft.wantClass(20, 0)
	ft.wantLog(1, "port 8080: following new owner pid 20")
	if !slices.Equal(ft.tr.targeted, []uint32{20}) || len(ft.tr.seeded) != seeds {
		t.Errorf("targets added %v, %d more seedings; want 20 once and none", ft.tr.targeted, len(ft.tr.seeded)-seeds)
	}
	if err := ft.c.Close(); err != nil {
		t.Fatal(err)
	}
	attaches := 0
	for _, e := range readEvents(t, ft.dir) {
		if e.Event == schema.KindAttach && e.PID == 20 {
			attaches++
		}
	}
	if attaches != 1 {
		t.Errorf("%d attach events, want 1", attaches)
	}
}

// TestPortOwnerChildren: the fork record of a child the new owner forked
// before its move says followed, also if it is handled later, and a later
// child's says target. Both are targets and linked to their parent, which
// lookups go through (target.PeerQuery.Kin).
func TestPortOwnerChildren(t *testing.T) {
	ft := followedOwner(t)
	mustEnded(t, ft.s, false, "the followed process owns the port")
	for child, class := range map[uint32]types.Class{21: types.ClassFollowed, 22: types.ClassTarget} {
		ft.up(child)
		ft.handle(classed(class, forkOf(20, child)))
		ft.wantClass(child, 0)
		if kin := ft.s.local.graph.kin(incarnation{child, 1}); kin[0] != (target.Holder{PID: 20, StartNS: 1}) {
			t.Errorf("child %d, class %d: its nearest ancestor is %+v, want the new owner", child, class, kin[0])
		}
	}
}

// TestPortOwnerGone: the followed process exits while it becomes the
// owner. Before the insert, the kernel has removed its entry, and its pid
// can be another process's, so neither is touched. After it, the entry is
// taken back, as for any process taken on. Neither is a new owner.
func TestPortOwnerGone(t *testing.T) {
	t.Run("before the insert", func(t *testing.T) {
		ft := followedOwner(t)
		owner := procOwner // the last look before the session acts on it
		procOwner = func(pid uint32) (target.Owner, error) {
			o, err := owner(pid)
			ft.live[pid] = false
			return o, err
		}
		defer func() { procOwner = owner }()
		mustEnded(t, ft.s, false, "within the grace")
		ft.wantNotOwner(nil, nil)
		if ft.s.follow.since.IsZero() {
			t.Error("the grace has ended without a new owner")
		}
	})
	t.Run("after the insert", func(t *testing.T) {
		ft := followedOwner(t)
		ft.tr.inserted = func(pid uint32) { ft.live[pid] = false }
		mustEnded(t, ft.s, false, "within the grace")
		ft.wantNotOwner([]uint32{20}, []uint32{20})
	})
	t.Run("its entry cannot be taken back", func(t *testing.T) {
		ft := followedOwner(t)
		boom := errors.New("boom")
		ft.tr.inserted, ft.tr.removeErr = func(pid uint32) { ft.live[pid] = false }, boom
		const text = "port 8080: the followed pid 20, its new owner, exited while it was moved to the targets: boom"
		if _, err := ft.s.ended(); !errors.Is(err, boom) || err.Error() != text {
			t.Errorf("ended: %v; want %s, as the pid's next process would be traced", err, text)
		}
		ft.wantNotOwner([]uint32{20}, []uint32{20})
	})
}

// TestPortOwnerNotMoved: the insert fails, with a full target_map or
// otherwise. The session ends with an error that names the process, as for
// an owner that was not followed. AddTarget removes the followed entry
// only after its insert (TestFullTargetMapKeepsFollowed, internal), so the
// process was traced until then.
func TestPortOwnerNotMoved(t *testing.T) {
	for _, cause := range []error{fmt.Errorf("add target 20: %w", syscall.E2BIG), errors.New("boom")} {
		ft := followedOwner(t)
		ft.tr.targetErr = cause
		_, err := ft.s.ended()
		const text = "port 8080: the followed pid 20, its new owner, could not be moved to the targets and " +
			"stays in the followed ones only until the session ends, which is now: "
		if !errors.Is(err, cause) || err.Error() != text+cause.Error() {
			t.Errorf("ended: %v; want %s%v", err, text, cause)
		}
		ft.wantNotOwner(nil, nil)
		ft.wantClass(20, 1)
	}
}

// TestPortOwnerReused: the followed process's pid is another process's.
// If the listing saw the earlier one, nothing is done. If it saw the new
// one, that is taken on as any new owner, with its own attach event.
func TestPortOwnerReused(t *testing.T) {
	ft := followedOwner(t)
	ft.starts[20], ft.listed[20] = 5, 1
	mustEnded(t, ft.s, false, "within the grace")
	ft.wantNotOwner(nil, nil)
	delete(ft.listed, 20)
	ft.now = ft.now.Add(2 * time.Second)
	mustEnded(t, ft.s, false, "the new process owns the port")
	if ft.s.live[20] != 5 || !ft.s.isTarget(20, 5) || !slices.Equal(ft.tr.targeted, []uint32{20}) {
		t.Errorf("live since %d, a target %v, targets added %v; want the new process",
			ft.s.live[20], ft.s.isTarget(20, 5), ft.tr.targeted)
	}
}

// TestPortOwnerLostChild: the new owner, which was followed, forks 21, and
// 21 forks 22. The fork record of 21 is lost, so the session does not know
// the creator of 22, and only the class in the record says whose it is.
//
// The kernel gives a child its creator's class. The owner forks after the
// session has handled its new role, so 21 and 22 have the class that the
// owner's entry has then: target if it was added as one, else followed.
func TestPortOwnerLostChild(t *testing.T) {
	ft := followedOwner(t)
	mustEnded(t, ft.s, false, "the followed process owns the port")
	class := types.ClassFollowed
	if slices.Contains(ft.tr.targeted, 20) {
		class = types.ClassTarget
	}
	ft.up(21, 22)
	ft.handle(classed(class, forkOf(21, 22)))
	if hop, ok := ft.s.local.graph.traced(incarnation{22, 1}); !ok || hop != 0 {
		t.Errorf("the owner's grandchild is at hop %s, traced %v; want a target", hopText(hop), ok)
	}
	ft.live[20], ft.live[21], ft.holders = false, false, nil
	ft.handle(exitOf(20))
	mustEnded(t, ft.s, false, "the grandchild runs")
	ft.now = ft.now.Add(2 * time.Minute)
	mustEnded(t, ft.s, false, "the grandchild still runs")
	ft.live[22] = false
	mustEnded(t, ft.s, false, "nothing runs, within the grace")
}

// TestAdoptGivesOneClass: a process that a pattern's verdict takes on was
// not followed, so a followed process's fork record is not its own, also
// if it names its pid. Here it is of a later process of that pid, as the
// pid's exit record and that process's fork record are lost. With
// movedTarget in adopt, the child would become a target (decision #48).
func TestAdoptGivesOneClass(t *testing.T) {
	ft := newFollowTest(t, runConfig{spec: target.Spec{Pattern: "*app*"}})
	ft.up(20, 21)
	if err := ft.s.adopt(20, processIdentity(20), 0); err != nil {
		t.Fatal(err)
	}
	ft.wantClass(20, 0)
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	ft.wantClass(21, farHop)
}
