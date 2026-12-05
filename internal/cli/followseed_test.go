package cli

// When a followed peer gets its line (decision #45): after the round's one
// seeding, so whoever reads the line can end the connection that revealed
// the peer. followseed_root_test.go forces that order with a real session.
// A port's new owner gets its line the same way (decision #54, task 4s4).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// stepTracer is a following session's fake tracer. It notes, in order, what
// the session asks of it and each line the session prints.
type stepTracer struct {
	*fakeTracer
	ft    *followTest
	steps []string
	// at, if set, runs at each step: after an insert or a removal, but
	// before the seeding or a line.
	at func(step string)
}

// recordSteps notes ft's steps from now on. The room for followed JVMs is
// taken, so its late attaches only wait, where the test can see them.
func recordSteps(ft *followTest) *stepTracer {
	st := &stepTracer{fakeTracer: ft.tr, ft: ft}
	ft.s.tr, ft.s.log = st, stepLog{st}
	ft.s.late = &lateAttacher{ctx: context.Background(), nFollowed: lateFollowedPending}
	return st
}

func (st *stepTracer) step(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	st.steps = append(st.steps, s)
	if st.at != nil {
		st.at(s)
	}
}

func (st *stepTracer) TakeOn(pid uint32, class types.Class, same func() bool) (uint64, bpf.Adoption, error) {
	bound, a, err := st.fakeTracer.TakeOn(pid, class, same)
	if a.Taken() {
		st.step("insert %d", pid)
	}
	return bound, a, err
}

func (st *stepTracer) RemoveTarget(pid uint32) error {
	err := st.fakeTracer.RemoveTarget(pid)
	st.step("remove %d", pid)
	return err
}

// SeedSockets also notes whose agent load is scheduled by then (none
// without a late attacher).
func (st *stepTracer) SeedSockets() error {
	var agents []uint32
	if late := st.ft.s.late; late != nil {
		for _, w := range late.waiting {
			agents = append(agents, w.pid)
		}
	}
	st.step("seed, agent %v", agents)
	return st.fakeTracer.SeedSockets()
}

// stepLog is the session's stderr.
type stepLog struct{ *stepTracer }

func (l stepLog) Write(p []byte) (int, error) {
	l.step("%s", strings.TrimSuffix(strings.TrimPrefix(string(p), "iormesh: "), "\n"))
	return l.ft.log.Write(p)
}

// want checks the steps noted since the last call.
func (st *stepTracer) want(steps ...string) {
	st.ft.t.Helper()
	if !slices.Equal(st.steps, steps) {
		st.ft.t.Fatalf("the steps are\n\t%s\nwant\n\t%s",
			strings.Join(st.steps, "\n\t"), strings.Join(steps, "\n\t"))
	}
	st.steps = nil
}

// followingLine is pid's line if its open sockets were seeded, and
// unseenLine if that failed. reveal's connection by from revealed it.
func followingLine(pid uint32, hop int, from uint32) string {
	return fmt.Sprintf("following pid %d (hop %d): connection 127.0.0.1:40000 - 127.0.0.1:8080 of pid %d",
		pid, hop, from)
}

func unseenLine(pid uint32, hop int, from uint32) string {
	return fmt.Sprintf("following pid %d, but connections it had open may be missing (hop %d): "+
		"connection 127.0.0.1:40000 - 127.0.0.1:8080 of pid %d", pid, hop, from)
}

// TestFollowSeedsBeforeLine: a round inserts all its peers, which schedules
// their agents, seeds once, and only then prints each one's line. A peer
// that is traced already causes nothing more.
func TestFollowSeedsBeforeLine(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21)
	st := recordSteps(ft)
	ft.reveal(10, 20, 21)
	st.want("insert 20", "insert 21", "seed, agent [20 21]", followingLine(20, 1, 10), followingLine(21, 1, 10))
	ft.reveal(10, 20, 21)
	if err := ft.s.retryPeers(); err != nil {
		t.Fatal(err)
	}
	st.want()
}

// TestFollowSeedsOncePerRound: taking on 50 brings 40 nearer to the target,
// so 60, which the hop limit refused, is taken on in the same round. Both
// are seeded together.
func TestFollowSeedsOncePerRound(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 3})
	ft.up(20, 30, 40, 50, 60)
	ft.reveal(10, 20)
	ft.reveal(20, 30)
	ft.reveal(30, 40)
	ft.reveal(40, 60)
	ft.tr.addErr = errors.New("no insert for now")
	ft.reveal(10, 50)
	ft.reveal(40, 50)
	ft.wantAdded(20, 30, 40)
	ft.tr.addErr = nil
	st := recordSteps(ft)
	ft.reveal(10, 50)
	st.want("insert 50", "insert 60", "seed, agent [50 60]", followingLine(50, 1, 10), followingLine(60, 3, 40))
}

// TestFollowSeedingFails: the peers stay followed. After the error, each
// one's line says that its connections may be missing. It is not the line
// of a peer whose sockets were seeded, so nobody who waits for that one
// goes on. The next round's seeding has its own result.
func TestFollowSeedingFails(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21, 22)
	ft.tr.seedErr = errors.New("no iterators")
	st := recordSteps(ft)
	ft.reveal(10, 20, 21)
	st.want("insert 20", "insert 21", "seed, agent [20 21]",
		"connections opened before the session stay unseen: no iterators",
		unseenLine(20, 1, 10), unseenLine(21, 1, 10))
	if ft.s.live[20] != 1 || ft.s.live[21] != 1 {
		t.Fatalf("live %v, want both peers among them", ft.s.live)
	}
	ft.tr.seedErr = nil
	ft.reveal(10, 22)
	st.want("insert 22", "seed, agent [20 21 22]", followingLine(22, 1, 10))
}

// ownerLine is the line about the port's new owner pid once its open
// sockets were seeded (task 4s4), and ownerUnseenLine the one if they could
// not be.
func ownerLine(pid uint32) string { return fmt.Sprintf("port 8080: following new owner pid %d", pid) }

func ownerUnseenLine(pid uint32) string {
	return ownerLine(pid) + ", but connections it had open may be missing"
}

// newOwners is a port session whose owner 10 has exited. 20 and 21 run its
// program and hold the port now, but the session has not looked yet. It
// never followed either of them.
func newOwners(t *testing.T) *followTest {
	t.Helper()
	return ownersOf(newFollowPortTest(t))
}

// ownersOf is newOwners on ft, a port session that follows local peers or
// not (newPortTest).
func ownersOf(ft *followTest) *followTest {
	t := ft.t
	t.Helper()
	ft.up(21)
	ft.owners[21] = ft.owners[20]
	ft.live[10], ft.holders = false, nil
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, false, "within the grace")
	ft.now = ft.now.Add(2 * time.Second)
	ft.holders = []uint32{20, 21}
	return ft
}

// recordOwnerSteps is recordSteps for new owners. They are targets, whose
// late attach would start at once; the attacher's context is done, so none
// starts and the seeding names no agent.
func recordOwnerSteps(ft *followTest) *stepTracer {
	st := recordSteps(ft)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ft.s.late.ctx = ctx
	return st
}

// TestPortOwnerSeededBeforeLine (task 4s4): a look at the port takes on all
// its new owners, and they share the round's one seeding (decision #54).
// Each one's line comes only once that seeding has ended, as a followed
// peer's does (decision #45), so whoever waits for it may end a connection
// the owner had open.
func TestPortOwnerSeededBeforeLine(t *testing.T) {
	ft := newOwners(t)
	st := recordOwnerSteps(ft)
	mustEnded(t, ft.s, false, "new owners")
	st.want("insert 20", "insert 21", "seed, agent []", ownerLine(20), ownerLine(21))
}

// TestPortOwnerSeededUnfollowed (task 7t4): a port session that follows no
// local peers gives its new owners' lines in the same order.
func TestPortOwnerSeededUnfollowed(t *testing.T) {
	ft := ownersOf(newPortTest(t, false))
	st := recordOwnerSteps(ft)
	mustEnded(t, ft.s, false, "new owners")
	st.want("insert 20", "insert 21", "seed, agent []", ownerLine(20), ownerLine(21))
}

// movedOwner is a port session that took on the followed pid 20 in a round
// whose seeding has not begun (peersOf). Then its owner 10 exits, and 20
// holds the port, but the session has not looked yet. Its steps are noted
// from the take-on of 20 on. It has no late attacher: its move would start
// an agent load at once (latefollow.go's promote).
func movedOwner(t *testing.T) (*followTest, *stepTracer) {
	t.Helper()
	ft := newFollowPortTest(t)
	st := recordSteps(ft)
	ft.s.late = nil
	ft.peersOf(10, 20)
	ft.live[10], ft.holders = false, nil
	if err := ft.s.handle(exitOf(10)); err != nil {
		t.Fatal(err)
	}
	endedNoFlush(ft, "within the grace")
	ft.now = ft.now.Add(2 * time.Second)
	ft.holders = []uint32{20}
	return ft, st
}

// endedNoFlush is mustEnded that leaves the round's seeding alone.
func endedNoFlush(ft *followTest, why string) {
	ft.t.Helper()
	if got, err := endedWithMarks(ft.s); got || err != nil {
		ft.t.Fatalf("%s: ended() = %v, %v; want false", why, got, err)
	}
}

// TestPortOwnerMovedWaits (task 7t4): the followed pid 20 becomes the port's
// owner (moveHolder) while its peer line waits for a seeding that has not
// begun. Its owner line waits behind it, so it does not come before its
// sockets were seeded; no seeding is added for it.
func TestPortOwnerMovedWaits(t *testing.T) {
	ft, st := movedOwner(t)
	st.want("insert 20")
	endedNoFlush(ft, "the followed process owns the port")
	st.want("insert 20")
	ft.s.flushSeeding()
	st.want("seed, agent []", followingLine(20, 1, 10), ownerLine(20))
	if len(ft.tr.seeded) != 2 {
		t.Fatalf("seedings after %v processes taken on, want one at start and one for 20", ft.tr.seeded)
	}
}

// TestPortOwnerMovedWhileSeeding (task 7t4): the same while that seeding
// runs. The owner line comes once it has ended, after the peer line.
func TestPortOwnerMovedWhileSeeding(t *testing.T) {
	ft := newFollowPortTest(t)
	b := newBlockedSeeding(ft.tr)
	ft.s.tr = b
	ft.peersOf(10, 20)
	ft.endRoundWithin()
	waitEntered(t, b)
	ft.live[10], ft.holders = false, nil
	if err := ft.s.handle(exitOf(10)); err != nil {
		t.Fatal(err)
	}
	endedNoFlush(ft, "within the grace")
	ft.now = ft.now.Add(2 * time.Second)
	ft.holders = []uint32{20}
	endedNoFlush(ft, "the followed process owns the port")
	ft.wantLog(0, "following")
	b.release <- struct{}{}
	ft.s.seedEnded(<-ft.s.seedDone())
	peer, owner := strings.Index(ft.log.String(), "following pid 20 (hop 1)"), strings.Index(ft.log.String(), ownerLine(20))
	if peer < 0 || owner < peer || ft.s.seeds.asked || ft.s.seeds.running {
		t.Fatalf("seeding asked %v, running %v; stderr:\n%s\nwant the peer line, then the owner line, and no seeding",
			ft.s.seeds.asked, ft.s.seeds.running, ft.log.String())
	}
}

// TestPortOwnerMovedAtOnce: once the followed pid's seeding has ended, the
// owner line comes at once (TestPortOwnerOnce has the rest).
func TestPortOwnerMovedAtOnce(t *testing.T) {
	ft := followedOwner(t)
	st := recordSteps(ft)
	ft.s.late = nil // as in movedOwner
	endedNoFlush(ft, "the followed process owns the port")
	st.want("insert 20", ownerLine(20))
}

// TestPortOwnerSeedingFails: the owners stay targets. After the error, each
// one's line says that its connections may be missing, so nobody who waits
// for the plain line goes on.
func TestPortOwnerSeedingFails(t *testing.T) {
	ft := newOwners(t)
	ft.tr.seedErr = errors.New("no iterators")
	st := recordOwnerSteps(ft)
	mustEnded(t, ft.s, false, "new owners")
	st.want("insert 20", "insert 21", "seed, agent []",
		"connections opened before the session stay unseen: no iterators",
		ownerUnseenLine(20), ownerUnseenLine(21))
	if !ft.s.isTarget(20, 1) || !ft.s.isTarget(21, 1) {
		t.Fatalf("live %v, want both owners as targets", ft.s.live)
	}
}

// TestPortOwnerExits: an owner that exits once it was taken on still gets
// its one line, as its attach event is in the trace.
func TestPortOwnerExits(t *testing.T) {
	for _, at := range []string{"insert 21", "seed, agent []"} {
		t.Run(at, func(t *testing.T) {
			ft := newOwners(t)
			st := recordOwnerSteps(ft)
			st.at = func(step string) {
				if step == at {
					ft.live[20] = false
				}
			}
			mustEnded(t, ft.s, false, "new owners")
			st.want("insert 20", "insert 21", "seed, agent []", ownerLine(20), ownerLine(21))
		})
	}
}

// TestPortOwnerErrorEndsRound: an error after an owner was taken on ends the
// session before the round's seeding. The owner gets the second form at
// once, and nothing asks for a seeding.
func TestPortOwnerErrorEndsRound(t *testing.T) {
	ft := newOwners(t)
	if err := ft.c.Close(); err != nil { // its attach event cannot be written
		t.Fatal(err)
	}
	st := recordOwnerSteps(ft)
	if _, err := endedWithMarks(ft.s); err == nil {
		t.Fatal("ended: no error, want the correlator's")
	}
	st.want("insert 20", ownerUnseenLine(20))
	if ft.s.seeds.asked || ft.s.seeds.running {
		t.Fatalf("seeding asked %v, running %v; want none", ft.s.seeds.asked, ft.s.seeds.running)
	}
}

// TestFollowPeerExits: pid 20 exits at each step of the round that takes it
// on with 21. Until it is taken on, it gets no line. From then on it gets
// its one line, also if it is gone by then: its attach event is in the
// trace. Its exit record changes nothing about that. Gone after its bound,
// it is not taken on (the pidfd check), and nothing is taken back
// (decision #51): the round goes on with 21.
func TestFollowPeerExits(t *testing.T) {
	both := []string{"insert 20", "insert 21", "seed, agent [20 21]",
		followingLine(20, 1, 10), followingLine(21, 1, 10)}
	only21 := []string{"insert 21", "seed, agent [21]", followingLine(21, 1, 10)}
	for _, c := range []struct {
		name, at string
		want     []string
	}{
		{"before its insert", "", only21},
		{"after its bound", "bound", only21},
		{"after its insert", "insert 20", both},
		{"before the seeding", "insert 21", both},
		{"at the seeding", "seed, agent [20 21]", both},
		{"at its line", followingLine(20, 1, 10), both},
	} {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{})
			ft.up(20, 21)
			st := recordSteps(ft)
			st.at = func(step string) {
				if step == c.at {
					ft.live[20] = false
				}
			}
			ft.tr.bounded = func(pid uint32) {
				if pid == 20 && c.at == "bound" {
					ft.live[20] = false
				}
			}
			if c.at == "" {
				ft.live[20], ft.starts[20] = false, 0 // its start can no longer be read
			}
			q := connTo(40000, 8080, false)
			ft.result(target.PeerResult{Query: q, Holders: []target.Holder{{PID: 20, StartNS: 1}, {PID: 21, StartNS: 1}}})
			ft.handle(exitOf(20))
			if err := errors.Join(ft.s.followPeers(), ft.s.retryPeers()); err != nil {
				t.Fatal(err)
			}
			st.want(c.want...)
		})
	}
}
