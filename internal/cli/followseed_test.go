package cli

// When a followed peer gets its line (decision #45): after the round's one
// seeding, so whoever reads the line can end the connection that revealed
// the peer. followseed_root_test.go forces that order with a real session.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"iormesh/internal/target"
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

func (st *stepTracer) AddFollowed(pid uint32) (bool, error) {
	added, err := st.fakeTracer.AddFollowed(pid)
	if added {
		st.step("insert %d", pid)
	}
	return added, err
}

func (st *stepTracer) RemoveTarget(pid uint32) error {
	err := st.fakeTracer.RemoveTarget(pid)
	st.step("remove %d", pid)
	return err
}

// SeedSockets also notes whose agent load is scheduled by then.
func (st *stepTracer) SeedSockets() error {
	var agents []uint32
	for _, w := range st.ft.s.late.waiting {
		agents = append(agents, w.pid)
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

// TestFollowPeerExits: pid 20 exits at each step of the round that takes it
// on with 21. Until it is taken on, it gets no line. From then on it gets
// its one line, also if it is gone by then: its attach event is in the
// trace. Its exit record changes nothing about that.
func TestFollowPeerExits(t *testing.T) {
	both := []string{"insert 20", "insert 21", "seed, agent [20 21]",
		followingLine(20, 1, 10), followingLine(21, 1, 10)}
	for _, c := range []struct {
		name, at string
		want     []string
	}{
		{"before its insert", "", []string{"insert 21", "seed, agent [21]", followingLine(21, 1, 10)}},
		{"after its insert", "insert 20",
			[]string{"insert 20", "remove 20", "insert 21", "seed, agent [21]", followingLine(21, 1, 10)}},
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

// TestFollowRoundCutShort: 21 exits after its insert, and its entry cannot
// be taken back, which ends the session. Pid 20 was taken on before that,
// so it gets its line all the same. But nothing was seeded, and the line
// says what that means.
func TestFollowRoundCutShort(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21)
	boom := errors.New("boom")
	ft.tr.removeErr = boom
	st := recordSteps(ft)
	st.at = func(step string) {
		if step == "insert 21" {
			ft.live[21] = false
		}
	}
	ft.s.local.finder.results = []target.PeerResult{{Query: connTo(40000, 8080, false),
		Holders: []target.Holder{{PID: 20, StartNS: 1}, {PID: 21, StartNS: 1}}}}
	if err := ft.s.followPeers(); !errors.Is(err, boom) {
		t.Fatalf("followPeers: %v, want %v", err, boom)
	}
	st.want("insert 20", "insert 21", "remove 21", unseenLine(20, 1, 10))
}
