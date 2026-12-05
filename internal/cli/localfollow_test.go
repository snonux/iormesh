package cli

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// followTest is a -pid session over pid 10 that follows, on the fake port's
// processes. Its finder has no worker: reveal puts in the results.
type followTest struct {
	*fakePort
	t   *testing.T
	tr  *fakeTracer
	s   *session
	c   *correlate.Correlator
	dir string
	log strings.Builder
}

func newFollowTest(t *testing.T, cfg runConfig) *followTest {
	t.Helper()
	ft := &followTest{fakePort: newFakePort(t), t: t, tr: newFakeTracer(), dir: t.TempDir()}
	ft.live[10] = true
	ft.c = testCorrelator(t, ft.dir)
	cfg.project, cfg.duration, cfg.followLocal = "p", time.Hour, true
	if cfg.spec.Mode() == target.ModePIDs {
		cfg.spec.PIDs = []uint32{10}
	}
	ft.s = newSession(ft.tr, ft.c, cfg)
	ft.s.log = &ft.log
	ft.s.local.finder = &peerFinder{pending: map[target.PeerQuery]bool{},
		ready: make(chan struct{}, 1), work: make(chan struct{}, 1)}
	if err := ft.s.start([]uint32{10}); err != nil {
		t.Fatal(err)
	}
	return ft
}

// reveal is from's lookup result naming peers, each live, then followed.
func (ft *followTest) reveal(from uint32, peers ...uint32) {
	ft.t.Helper()
	q := connTo(40000, 8080, false)
	q.PID, q.StartNS = from, ft.start(from)
	res := target.PeerResult{Query: q}
	for _, p := range peers {
		res.Holders = append(res.Holders, target.Holder{PID: p, StartNS: ft.start(p)})
	}
	ft.result(res)
}

func (ft *followTest) result(res target.PeerResult) {
	ft.t.Helper()
	ft.s.local.finder.results = append(ft.s.local.finder.results, res)
	if err := ft.s.followPeers(); err != nil {
		ft.t.Fatal(err)
	}
	ft.s.flushSeeding() // the round's end: its seeding and lines (decision #54)
}

func (ft *followTest) up(pids ...uint32) {
	for _, p := range pids {
		ft.live[p] = true
	}
}

func (ft *followTest) handle(rec any) {
	ft.t.Helper()
	if err := ft.s.handle(rec); err != nil {
		ft.t.Fatal(err)
	}
	ft.s.flushSeeding()
}

func (ft *followTest) wantAdded(pids ...uint32) {
	ft.t.Helper()
	if !slices.Equal(ft.tr.added, pids) {
		ft.t.Fatalf("followed %v, want %v; stderr:\n%s", ft.tr.added, pids, ft.log.String())
	}
}

func (ft *followTest) wantLog(n int, part string) {
	ft.t.Helper()
	if got := strings.Count(ft.log.String(), part); got != n {
		ft.t.Fatalf("%q is on stderr %d times, want %d:\n%s", part, got, n, ft.log.String())
	}
}

func exitOf(pid uint32) *types.ProcessExitEvent {
	return &types.ProcessExitEvent{EventType: types.PROCESS_EXIT_EVENT, Time: 3, Pid: pid, Tid: pid, GroupDead: 1}
}

func forkOf(parent, child uint32) *types.TaskNewtaskEvent {
	return &types.TaskNewtaskEvent{EventType: types.TASK_NEWTASK_EVENT, Time: 1, Pid: child, Tid: child,
		CreatorPid: parent}
}

// tcpRecord is a state record of pid, from 127.0.0.1:local to
// 127.0.0.1:remote.
func tcpRecord(pid uint32, oldState, newState int32, local, remote uint32) *types.TcpStateEvent {
	r := &types.TcpStateEvent{EventType: types.TCP_STATE_EVENT, Time: 5, Sk: uint64(local)<<16 | uint64(remote),
		Pid: pid, Fd: 5, Oldstate: oldState, Newstate: newState, Family: 2, Sport: local, Dport: remote}
	lo := netip.MustParseAddr("127.0.0.1").As4()
	copy(r.Saddr[:], lo[:])
	copy(r.Daddr[:], lo[:])
	return r
}

// TestFollowAdoptsOnce: a peer gets one insert, one attach event and one
// line however often and from whichever side it is revealed, and the
// open sockets are seeded once for a batch.
func TestFollowAdoptsOnce(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21)
	seeds := len(ft.tr.seeded)
	ft.reveal(10, 20, 21)
	if got := len(ft.tr.seeded) - seeds; got != 1 {
		t.Fatalf("sockets seeded %d times for one batch, want 1", got)
	}
	for range 3 {
		ft.reveal(10, 20)
		ft.reveal(20, 10, 20, 21)
	}
	ft.wantAdded(20, 21)
	ft.wantLog(1, "following pid 20 (hop 1)")
	ft.wantLog(2, "of pid 10")
	if len(ft.tr.seeded) != seeds+1 {
		t.Fatal("a peer already traced seeded the sockets again")
	}
	if err := ft.c.Close(); err != nil {
		t.Fatal(err)
	}
	attaches := map[uint32]int{}
	for _, e := range readEvents(t, ft.dir) {
		if e.Event == schema.KindAttach {
			attaches[e.PID]++
		}
	}
	if attaches[10] != 1 || attaches[20] != 1 || attaches[21] != 1 {
		t.Fatalf("attach events per pid %v, want one each", attaches)
	}
}

// TestFollowTriggers: which state records start a lookup, and in which
// direction: an established connect, an accept, and connections open
// before the session; never the SSH port's, a record without an owner or
// one of a process the session does not know.
func TestFollowTriggers(t *testing.T) {
	const established, synSent = 1, 2
	cases := []struct {
		name string
		rec  *types.TcpStateEvent
		want string
	}{
		{"connect", tcpRecord(10, synSent, established, 40000, 8080), "out"},
		{"accept", tcpRecord(10, types.TCP_STATE_SNAPSHOT, established, 9090, 40000), "in"},
		{"open client", tcpRecord(10, types.TCP_STATE_INITIAL_CLIENT, established, 40000, 8080), "out"},
		{"open server", tcpRecord(10, types.TCP_STATE_INITIAL_SERVER, established, 9090, 40000), "in"},
		{"connecting", tcpRecord(10, 7, synSent, 40000, 8080), ""},
		{"still connecting", tcpRecord(10, types.TCP_STATE_INITIAL_CLIENT, synSent, 40000, 8080), ""},
		{"refused", tcpRecord(10, synSent, 7, 40000, 8080), ""},
		{"closing", tcpRecord(10, established, 4, 40000, 8080), ""},
		{"to the SSH port", tcpRecord(10, synSent, established, 40000, 22), ""},
		{"accepted on the SSH port", tcpRecord(10, types.TCP_STATE_SNAPSHOT, established, 22, 40000), ""},
		// The role of a connection open before the session is a guess.
		{"open on the SSH port, read as a client", tcpRecord(10, types.TCP_STATE_INITIAL_CLIENT, established, 22, 40000), ""},
		{"open to the SSH port, read as a server", tcpRecord(10, types.TCP_STATE_INITIAL_SERVER, established, 40000, 22), ""},
		{"no owner", tcpRecord(0, synSent, established, 40000, 8080), ""},
		{"unknown process", tcpRecord(99, synSent, established, 40000, 8080), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ft := newFollowTest(t, runConfig{})
			ft.handle(c.rec)
			got := ""
			for q := range ft.s.local.finder.pending {
				got = "out"
				if q.Inbound {
					got = "in"
				}
				if q.PID != 10 || q.StartNS != 1 || q.Local.Port() != uint16(c.rec.Sport) ||
					q.Remote.Port() != uint16(c.rec.Dport) {
					t.Errorf("query %+v does not name the record's process and ports", q)
				}
			}
			if got != c.want {
				t.Errorf("looked up %q, want %q", got, c.want)
			}
		})
	}
}

// TestFollowLimits: the hop limit refuses a peer until a shorter path to
// it is found; the max counts adopted processes, not their children, and
// only the same app on the same port takes an exited one's slot. Each
// refusal is named once.
func TestFollowLimits(t *testing.T) {
	ft := newFollowTest(t, runConfig{followHops: 1})
	ft.up(20, 30)
	ft.reveal(10, 20)
	ft.reveal(20, 30)
	ft.reveal(20, 30)
	ft.wantAdded(20)
	ft.wantLog(1, "not following pid 30: more than 1 hop")
	ft.reveal(10, 30)
	ft.wantAdded(20, 30)

	ft = newFollowTest(t, runConfig{followMax: 1})
	ft.up(20, 21, 30, 31, 32)
	app, other := target.Owner{Exe: "/app", UID: 1}, target.Owner{Exe: "/other", UID: 1}
	ft.owners[20], ft.owners[30], ft.owners[31] = app, other, app
	ft.reveal(10, 20)
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	ft.reveal(10, 30)
	ft.reveal(10, 30)
	ft.wantLog(1, "not following pid 30: 1 processes are followed already")
	ft.live[20] = false
	ft.handle(exitOf(20))
	ft.reveal(10, 30)
	ft.wantAdded(20)
	ft.reveal(10, 31)
	ft.wantAdded(20, 31)
}

// TestFollowRefusedPeersForgotten (review of phase 1): a busy server's
// short-lived clients, refused because the max is taken, are bounded
// everywhere they are remembered and forgotten once they have exited.
func TestFollowRefusedPeersForgotten(t *testing.T) {
	ft := newFollowTest(t, runConfig{followMax: 1})
	ft.up(20)
	ft.reveal(10, 20)
	for p := uint32(1000); p < 1000+maxRefusedPeers+100; p++ {
		ft.up(p)
		ft.reveal(10, p)
		ft.live[p] = false // the client exits
	}
	l := ft.s.local
	if l.graph.refused != maxRefusedPeers || len(l.via) > maxRefusedPeers || len(l.waiting) != 0 {
		t.Fatalf("%d refused, %d via, %d waiting; want at most %d", l.graph.refused, len(l.via), len(l.waiting),
			maxRefusedPeers)
	}
	for range maxRefusedPeers/sweepPeers + 1 {
		if err := ft.s.retryPeers(); err != nil {
			t.Fatal(err)
		}
	}
	if l.graph.refused != 0 || len(l.via) != 0 || len(l.graph.nodes) != 2 {
		t.Fatalf("%d refused, %d via, %d nodes; want only the two traced processes", l.graph.refused, len(l.via),
			len(l.graph.nodes))
	}
}

// TestFollowForgottenPeerNotTaken: a peer the graph no longer knows is not
// traced: without its hop it would count as a target.
func TestFollowForgottenPeerNotTaken(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	if err := ft.s.takePeers([]incarnation{{20, 1}}); err != nil {
		t.Fatal(err)
	}
	ft.wantAdded()
	ft.reveal(10, 20) // now it does know it
	ft.wantAdded(20)
}

// TestFollowNever: the session itself, another tracer, the SSH/rsync
// transport and its connections, and a reused pid are not followed.
func TestFollowNever(t *testing.T) {
	setup := func(t *testing.T, comms map[uint32]string) *followTest {
		ft := newFollowTest(t, runConfig{})
		ft.up(20, 30)
		processIdentity = func(pid uint32) correlate.Identity {
			return correlate.Identity{Comm: comms[pid], StartNS: ft.start(pid)}
		}
		return ft
	}
	// Each refused process is revealed beside pid 30, which is followed.
	t.Run("transport", func(t *testing.T) {
		ft := setup(t, map[uint32]string{20: "sshd-session"})
		ft.reveal(10, 20, 30)
		ft.wantAdded(30)
	})
	t.Run("another tracer", func(t *testing.T) {
		ft := setup(t, nil)
		ft.s.isSelf = func(pid uint32) bool { return pid == 20 }
		ft.reveal(10, 20, 30)
		ft.wantAdded(30)
	})
	t.Run("reused pid", func(t *testing.T) {
		ft := setup(t, nil)
		ft.result(target.PeerResult{Query: connTo(40000, 8080, false),
			Holders: []target.Holder{{PID: 20, StartNS: 7}, {PID: 30, StartNS: 1}}})
		ft.wantAdded(30)
	})
	t.Run("the transport's own connection", func(t *testing.T) {
		comms := map[uint32]string{10: "rsync"}
		ft := setup(t, comms)
		ft.reveal(10, 20)
		ft.wantAdded()
		comms[10] = "x" // the same connection of another program
		ft.reveal(10, 20)
		ft.wantAdded(20)
	})
}

// TestFollowInsertRaces: a peer the kernel has an entry for is asked
// about again later: its fork record then makes it traced without a
// second attach, or, if none comes, it is adopted. One that exited
// before its take-on is not taken on, and nothing is removed.
func TestFollowInsertRaces(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 30)
	ft.tr.entries = map[uint32]bool{20: true, 30: true}
	ft.reveal(10, 20, 30)
	ft.wantAdded()
	ft.handle(forkOf(10, 20))
	delete(ft.tr.entries, 30) // its exec was dismissed
	if err := ft.s.retryPeers(); err != nil {
		t.Fatal(err)
	}
	ft.wantAdded(30)
	if h, ok := ft.s.local.graph.traced(incarnation{20, 1}); !ok || h != 0 {
		t.Fatalf("the forked child is at hop %d, traced %v; want 0, true", h, ok)
	}
	ft.reveal(10, 40) // gone by the liveness check
	if len(ft.tr.removed) != 0 || ft.s.live[40] != 0 {
		t.Fatalf("removed %v, live %v; want the exited peer neither taken on nor removed (decision #51)",
			ft.tr.removed, ft.s.live)
	}
}

// TestFollowWaitingEnds: a peer tried again is no longer waiting once
// something else refuses it, nor after maxPeerRetries tries.
func TestFollowWaitingEnds(t *testing.T) {
	ft := newFollowTest(t, runConfig{followMax: 1})
	ft.up(20, 30)
	ft.tr.entries = map[uint32]bool{20: true}
	ft.reveal(10, 20)
	ft.wantWaiting(1)
	ft.reveal(10, 30) // takes the only slot
	ft.wantAdded(30)
	if err := ft.s.retryPeers(); err != nil {
		t.Fatal(err)
	}
	ft.wantWaiting(0)

	ft = newFollowTest(t, runConfig{})
	ft.up(20)
	ft.tr.entries = map[uint32]bool{20: true}
	ft.reveal(10, 20)
	for i := range maxPeerRetries + 2 {
		if i < maxPeerRetries {
			ft.wantWaiting(1)
		}
		if err := ft.s.retryPeers(); err != nil {
			t.Fatal(err)
		}
	}
	ft.wantWaiting(0)
	// Named once when it is given up on (task wq4), not silently dropped.
	ft.wantLog(1, "not following pid 20: still waiting after 5s for its fork record or exec verdict")
}

func (ft *followTest) wantWaiting(n int) {
	ft.t.Helper()
	if got := len(ft.s.local.waiting); got != n {
		ft.t.Fatalf("%d peers wait to be tried again, want %d", got, n)
	}
}

// TestFollowLateForkRecord: the fork record of a process the session took
// on already does not make it look exited; one of a reused pid, whose
// exit record was lost, does.
func TestFollowLateForkRecord(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21)
	ft.reveal(10, 20)
	ft.wantAdded(20)
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	if past := ft.s.local.past; len(past) != 0 {
		t.Fatalf("%d pids' live processes count as exited", len(past))
	}
	ft.starts[21] = 2
	late := forkOf(20, 21)
	late.Time = 5
	ft.handle(classed(types.ClassFollowed, late))
	if got := ft.s.local.past[21]; len(got) != 1 || got[0].p != (incarnation{21, 1}) {
		t.Fatalf("exited %v, want the pid's earlier process", got)
	}
}

// TestFollowFullMap: no room for another followed process, or any other
// failing insert, is named once, ends nothing and leaves the targets
// traced.
func TestFollowFullMap(t *testing.T) {
	for _, err := range []error{bpf.ErrFollowedFull, errors.New("boom")} {
		ft := newFollowTest(t, runConfig{})
		ft.up(20)
		ft.tr.addErr = err
		ft.reveal(10, 20)
		ft.reveal(10, 20)
		ft.wantLog(1, err.Error())
		if len(ft.s.live) != 1 || len(ft.tr.removed) != 0 {
			t.Fatalf("live %v, removed %v; want the target alone, untouched", ft.s.live, ft.tr.removed)
		}
		ft.tr.addErr = nil
		ft.reveal(10, 20)
		ft.wantAdded(20)
	}
}

// TestFollowUnresolved: why a local connection is not followed is named
// once; a remote peer, and one that is gone, are not worth a line.
func TestFollowUnresolved(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	for _, err := range []error{target.ErrPeerUnproven, target.ErrPeerAmbiguous, target.ErrPeerRemote, target.ErrPeerGone} {
		for range 2 {
			ft.result(target.PeerResult{Query: connTo(40000, 8080, false), Err: err})
		}
	}
	ft.wantLog(1, target.ErrPeerUnproven.Error())
	ft.wantLog(1, target.ErrPeerAmbiguous.Error())
	ft.wantLog(2, "iormesh:")
	ft.wantAdded()
}

// TestFollowSessionEnd: followed processes and their children do not keep
// a session going, its target does. (followdrain_test.go: its last drain.)
func TestFollowSessionEnd(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20, 21)
	ft.reveal(10, 20)
	ft.handle(classed(types.ClassFollowed, forkOf(20, 21)))
	mustEnded(t, ft.s, false, "the target is alive")
	ft.live[10] = false
	ft.handle(exitOf(10))
	mustEnded(t, ft.s, true, "only followed processes are left")
}

// newFollowPortTest is a -listen-port session that follows, with the
// port's owner 10 as its target. Pid 20 runs the same program.
func newFollowPortTest(t *testing.T) *followTest {
	t.Helper()
	return newPortTest(t, true)
}

// newPortTest is newFollowPortTest's session, which follows local peers
// only if follow says so.
func newPortTest(t *testing.T, follow bool) *followTest {
	t.Helper()
	f := newFakePort(t)
	app := target.Owner{Exe: "/usr/bin/app", UID: 1000}
	f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
	ft := &followTest{fakePort: f, t: t, tr: newFakeTracer(), dir: t.TempDir()}
	ft.c = testCorrelator(t, ft.dir)
	ft.s = newSession(ft.tr, ft.c, runConfig{spec: target.Spec{ListenPort: 8080},
		project: "p", listenGrace: time.Minute, followLocal: follow})
	if follow {
		ft.s.local.finder = &peerFinder{}
	}
	ft.s.follow.now = func() time.Time { return f.now }
	ft.s.log = &ft.log
	if err := ft.s.start([]uint32{10}); err != nil {
		t.Fatal(err)
	}
	ft.up(20)
	ft.owners[20] = app
	return ft
}

// TestFollowPortRestart: a followed process does not hold up a port
// session's wait for a new owner, and one that turns out to be the new
// owner becomes a target, in the kernel too, without a second attach.
// (portowner_test.go has the cases in which that fails.)
func TestFollowPortRestart(t *testing.T) {
	ft := newFollowPortTest(t)
	f, s := ft.fakePort, ft.s
	ft.reveal(10, 20)
	ft.wantAdded(20) // followed, before it owns the port
	ft.wantLog(1, "following pid 20 (hop 1)")
	ft.live[10], ft.holders = false, nil
	ft.handle(exitOf(10))
	mustEnded(t, s, false, "within the grace")
	if s.follow.since.IsZero() {
		t.Fatal("the grace did not start: the followed process held it up")
	}
	f.now = f.now.Add(2 * time.Second)
	f.holders = []uint32{20}
	mustEnded(t, s, false, "the followed process owns the port")
	ft.wantAdded(20, 20) // once as followed, then as a target
	if !slices.Equal(ft.tr.targeted, []uint32{20}) || len(ft.tr.removed) != 0 {
		t.Fatalf("targets added %v, entries removed %v; want 20 and none", ft.tr.targeted, ft.tr.removed)
	}
	if h, _ := s.local.graph.traced(incarnation{20, 1}); h != 0 || !s.follow.since.IsZero() {
		t.Fatalf("the new owner is at hop %d, grace since %v; want a target", h, s.follow.since)
	}
}

// TestPortGraceUnfollowed (review of phase 1): without following, a new
// owner that the session adopted but that died at once ends the grace,
// as before following existed: the rule asks whether a target is in the
// live set, not whether it still runs.
func TestPortGraceUnfollowed(t *testing.T) {
	f := newFakePort(t)
	app := target.Owner{Exe: "/usr/bin/app", UID: 1000}
	f.live[10], f.owners[10], f.holders = true, app, []uint32{10}
	s := newSession(newFakeTracer(), testCorrelator(t, t.TempDir()), runConfig{
		spec: target.Spec{ListenPort: 8080}, project: "p", listenGrace: time.Minute})
	s.follow.now = func() time.Time { return f.now }
	if err := s.start([]uint32{10}); err != nil {
		t.Fatal(err)
	}
	f.live[10] = false
	f.owners[20], f.holders = app, []uint32{20}
	asked := 0
	processAlive = func(pid uint32, _ uint64) bool {
		if pid != 20 {
			return false
		}
		asked++
		return asked == 1 // alive when it was adopted, dead after
	}
	mustEnded(t, s, false, "the new owner was adopted")
	if !s.follow.since.IsZero() || asked != 1 {
		t.Fatalf("grace since %v after %d liveness checks; want it ended after one", s.follow.since, asked)
	}
}

// TestFollowRevealerExits: a process that exits while its peer is looked
// up still reveals it; after a while it is forgotten.
func TestFollowRevealerExits(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(11, 20)
	ft.handle(forkOf(10, 11))
	ft.live[11] = false
	ft.handle(exitOf(11))
	ft.reveal(11, 20)
	ft.wantAdded(20)
	ft.s.local.now = func() time.Time { return time.Now().Add(2 * exitedPeerFor) }
	if err := ft.s.retryPeers(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ft.s.local.graph.traced(incarnation{11, 1}); ok {
		t.Fatal("an exited process is remembered for good")
	}
}

// TestFollowOff: without following, no record starts a lookup, and no
// worker runs.
func TestFollowOff(t *testing.T) {
	fakeProcs(t, 10)
	s, _ := pidSession(t, newFakeTracer(), testCorrelator(t, t.TempDir()), 10)
	if s.local != nil {
		t.Fatal("a session that does not follow has a finder")
	}
	for _, rec := range []any{tcpRecord(10, 2, 1, 40000, 8080), forkOf(10, 11), exitOf(11)} {
		if err := s.handle(rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(s.followPeers(), s.retryPeers()); err != nil {
		t.Fatal(err)
	}
}
