package integrationtests

// Following local peers end to end (decision #45): the real tracer on a
// mesh of real processes (edgepeer mesh-node). Every process but the
// tracer lives in a private network namespace of the mesh rig (its
// client side, "the host"; its server side is a remote host), so no
// process of the machine can be a peer. The tracer itself stays in the
// machine's namespace, so every lookup must use the traced process's.

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
)

const (
	followPort = "7001"
	// followWait bounds the wait for a peer to be followed.
	followWait = 10 * time.Second
	// notFollowedWait is how long a test watches that a peer is not
	// followed: several times what following one takes.
	notFollowedWait = 2 * time.Second
	followVIP       = "10.231.9.9"
	followIPv6      = "fd00:231::1"
)

// meshNodeProc is one running mesh-node.
type meshNodeProc struct {
	*Workload
	t *testing.T
}

// followRig is one test's harness, rig and running tracer.
type followRig struct {
	t      *testing.T
	h      *Harness
	rig    meshRig
	tracer *process
	dir    string
	// forked are the traced processes' children: traced, but with a fork
	// event and no attach.
	forked []int
}

// newFollowRig returns the rig of one following test, which runs alone:
// it never calls t.Parallel, so the testing package runs it, and each of
// its subtests in turn, before the parallel tests start (task ot4).
//
// Two reasons. Most following tests judge their single run and skip as
// unexercised when that run lost or skipped records in the kernel (end,
// followedOrLoss); they have no retry, unlike the judged tests (judge)
// and TestFollowLocalJavaTwoProjects (untilNoLoss). A
// skipped program run is a host-wide event: the kernel's guard against
// nested BPF runs is one per CPU, shared by every tracer, so a skip
// counts in each tracer attached at the time - two concurrent tracers
// reported the same count - and its odds grow with the tracers and the
// JVMs beside it; in full gates a different following test skipped each
// run. And some following tests trace outside the binary's shared lock
// file (claims off, or a lock of its own), so by decision #55 every other
// following session beside them would refuse to follow anything.
func newFollowRig(t *testing.T, args ...string) *followRig {
	t.Helper()
	h := newHarness(t)
	h.TracerArgs = args
	return &followRig{t: t, h: h, rig: newMeshRig(t)}
}

// node starts a mesh-node in a network namespace of the rig.
func (f *followRig) node(netns string) *meshNodeProc {
	f.t.Helper()
	cmd := exec.Command("nsenter", "--net="+filepath.Join(netnsDir, netns), "--",
		absPath(f.t, edgePeerDefault), "mesh-node")
	w, err := f.h.startGated("mesh-node", cmd, true)
	if err != nil {
		f.t.Fatal(err)
	}
	return &meshNodeProc{Workload: w, t: f.t}
}

// local starts a mesh-node on the host.
func (f *followRig) local() *meshNodeProc { return f.node(f.rig.client) }

// do runs one command and returns its answer.
func (n *meshNodeProc) do(cmd string) string {
	n.t.Helper()
	if _, err := fmt.Fprintln(n.Stdin, cmd); err != nil {
		n.t.Fatalf("mesh-node %d: %s: %v", n.PID, cmd, err)
	}
	line, err := n.proc.waitLine("ok", releaseLineTimeout)
	if err != nil {
		n.t.Fatalf("mesh-node %d: %s: %v", n.PID, cmd, err)
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "ok"))
}

// exit ends the node.
func (n *meshNodeProc) exit() {
	n.t.Helper()
	if err := n.Stdin.Close(); err != nil {
		n.t.Fatal(err)
	}
	if err := n.proc.wait(runTimeout); err != nil {
		n.t.Fatal(err)
	}
}

// trace starts the tracer on targets.
func (f *followRig) trace(targets ...*meshNodeProc) {
	f.t.Helper()
	var ws []*Workload
	for _, n := range targets {
		ws = append(ws, n.Workload)
	}
	f.h.runs++
	f.dir = filepath.Join(f.h.Dir, fmt.Sprintf("trace-%d", f.h.runs))
	var err error
	if f.tracer, err = f.h.startTracer(ws, f.dir); err != nil {
		f.t.Fatal(err)
	}
}

func followLine(n *meshNodeProc) string { return fmt.Sprintf("following pid %d (hop ", n.PID) }

// followed waits until each node is followed.
func (f *followRig) followed(nodes ...*meshNodeProc) {
	f.t.Helper()
	for _, n := range nodes {
		if err := f.tracer.waitStderr(followLine(n), followWait); err != nil {
			f.t.Fatal(err)
		}
	}
}

// notFollowed watches for a while that none of nodes is followed.
func (f *followRig) notFollowed(nodes ...*meshNodeProc) {
	f.t.Helper()
	time.Sleep(notFollowedWait)
	for _, n := range nodes {
		if strings.Contains(f.tracer.stderr.String(), followLine(n)) {
			f.t.Fatalf("pid %d is followed:\n%s", n.PID, f.tracer.stderr)
		}
	}
}

// end waits for the tracer, whose targets have exited, and checks that
// the trace holds exactly the traced nodes, each with one attach event
// and, if followed, one line. A run that lost records is not judged.
func (f *followRig) end(traced ...*meshNodeProc) Run {
	f.t.Helper()
	run := Run{Dir: f.dir}
	if err := finishRun(f.tracer, &run); err != nil {
		f.t.Fatal(err)
	}
	if run.Loss.Any() {
		SkipUnexercised(f.t, os.Stdout, "the run lost or skipped records in the kernel ("+run.Loss.String()+")")
	}
	dumpOnFailure(f.t, tracedRun{Run: run})
	assertEndReason(f.t, run.Trace.Events, schema.EndTargetsExited)
	var pids []int
	for _, n := range traced {
		pids = append(pids, n.PID)
		if c := strings.Count(run.Logged, followLine(n)); c > 1 {
			f.t.Errorf("pid %d is followed %d times:\n%s", n.PID, c, run.Logged)
		}
	}
	assertOnlyTracedPIDs(f.t, run.Trace.Events, slices.Concat(pids, f.forked))
	attaches := map[int]int{}
	for _, e := range run.Trace.Events {
		if e.Event == schema.KindAttach {
			attaches[int(e.PID)]++
		}
	}
	for _, pid := range pids {
		if attaches[pid] != 1 {
			f.t.Errorf("pid %d has %d attach events, want 1:\n%s", pid, attaches[pid], run.Logged)
		}
	}
	assertRebuiltGraph(f.t, run)
	return run
}

// assertWrote fails unless n's creation of path is in the trace, which
// says n's own work is traced, not only its sockets.
func assertWrote(t *testing.T, run Run, n *meshNodeProc, path string) {
	t.Helper()
	if !slices.ContainsFunc(run.Trace.Events, func(e schema.Event) bool {
		return int(e.PID) == n.PID && e.Event == schema.KindOpenat && e.Args.Path != nil && *e.Args.Path == path
	}) {
		t.Errorf("no open of %s by pid %d", path, n.PID)
	}
}

// connPIDs returns, by conn_id, the pids of the events of the connection
// whose one end is addr.
func connPIDs(run Run, addr string) map[string]map[int]bool {
	conns := map[string]map[int]bool{}
	for _, e := range run.Trace.Events {
		a := e.Args
		if e.ConnID == "" {
			continue
		}
		local := a.LocalAddr != nil && net.JoinHostPort(*a.LocalAddr, fmt.Sprint(*a.LocalPort)) == addr
		remote := a.RemoteAddr != nil && net.JoinHostPort(*a.RemoteAddr, fmt.Sprint(*a.RemotePort)) == addr
		if local || remote {
			if conns[e.ConnID] == nil {
				conns[e.ConnID] = map[int]bool{}
			}
			conns[e.ConnID][int(e.PID)] = true
		}
	}
	return conns
}

// assertFused fails unless the connection from client's address addr is
// one conn_id, shared by a and b if fused says so and a's alone if not.
func assertFused(t *testing.T, run Run, addr string, fused bool, a, b *meshNodeProc) {
	t.Helper()
	conns := connPIDs(run, addr)
	if len(conns) != 1 {
		t.Fatalf("the connection from %s has conn ids %v, want one", addr, conns)
	}
	for id, pids := range conns {
		if !pids[a.PID] || pids[b.PID] != fused {
			t.Errorf("connection %s (%s) is of pids %v; want %d, and %d: %v", id, addr, pids, a.PID, b.PID, fused)
		}
	}
}

// TestFollowLocalOff: with the opt-out a peer is never traced, in either
// direction, the connection is unresolved, and the tracer says it does
// not follow.
func TestFollowLocalOff(t *testing.T) {
	f := newFollowRig(t, "-follow-local=false")
	a, b, c := f.local(), f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	a.do("listen 127.0.0.1:7002")
	f.trace(a)
	addr := a.do("open 127.0.0.1:" + followPort)
	c.do("open 127.0.0.1:7002")
	f.notFollowed(b, c)
	a.do("echo")
	a.exit()
	run := f.end(a)
	assertFused(t, run, addr, false, a, b)
	if !strings.Contains(run.Logged, "not following local peers") {
		t.Errorf("the tracer does not say it is off:\n%s", run.Logged)
	}
}

// followAddresses gives the host a secondary address, a VIP on its
// loopback interface and an IPv6 address, beside the rig's eth0 one.
func followAddresses(t *testing.T, rig meshRig) {
	t.Helper()
	rigCmd(t, "ip", "-n", rig.client, "addr", "add", "10.231.0.7/24", "dev", "eth0")
	rigCmd(t, "ip", "-n", rig.client, "addr", "add", followVIP+"/32", "dev", "lo")
	rigCmd(t, "ip", "-n", rig.client, "-6", "addr", "add", followIPv6+"/64", "dev", "eth0", "nodad")
}

// followHosts are the host's own addresses, whatever they are on. The
// tests add those on a bond, a VLAN and a bridge where their modules are
// loaded (withLinks, followlinks_test.go).
var followHosts = map[string]string{"loopback": "127.0.0.1", "eth0": rigClientAddr, "secondary": "10.231.0.7",
	"vip": followVIP, "ipv6": followIPv6, "ipv6 loopback": "::1"}

// TestFollowLocalOutbound: a server that ran before the session is
// followed when a target connects to it, at any of the host's own
// addresses. Its work from then on is traced, the connection that
// revealed it fuses, and an unrelated process stays untraced. No process
// connects to the target, so only this direction can find the server.
func TestFollowLocalOutbound(t *testing.T) {
	for name, host := range withLinks(t, followHosts) {
		t.Run(name, func(t *testing.T) {
			f := newFollowRig(t, "-follow-local")
			followAddresses(t, f.rig)
			buildLinkOf(t, f.rig, name)
			server := net.JoinHostPort(host, followPort)
			a, b, other, friend := f.local(), f.local(), f.local(), f.local()
			b.do("listen " + server)
			other.do("listen 127.0.0.1:7009")
			friend.do("open 127.0.0.1:7009")
			f.trace(a)
			addr := a.do("open " + server)
			f.followed(b)
			path := filepath.Join(f.h.Tmp, "b.dat")
			b.do("write " + path)
			a.do("echo")
			friend.do("echo")
			f.notFollowed(other, friend)
			a.exit()
			run := f.end(a, b)
			assertWrote(t, run, b, path)
			assertFused(t, run, addr, true, a, b)
		})
	}
}

// TestFollowLocalInbound: a client that ran before the session is
// followed when it connects to a target, at any of the host's own
// addresses. The target connects to nothing, so only this direction can
// find the client.
func TestFollowLocalInbound(t *testing.T) {
	for name, host := range withLinks(t, followHosts) {
		t.Run(name, func(t *testing.T) {
			f := newFollowRig(t, "-follow-local")
			followAddresses(t, f.rig)
			buildLinkOf(t, f.rig, name)
			server := net.JoinHostPort(host, followPort)
			s, c := f.local(), f.local()
			s.do("listen " + server)
			f.trace(s)
			addr := c.do("open " + server)
			f.followed(c)
			path := filepath.Join(f.h.Tmp, "c.dat")
			c.do("write " + path)
			c.do("echo")
			s.exit()
			run := f.end(s, c)
			assertWrote(t, run, c, path)
			assertFused(t, run, addr, true, s, c)
		})
	}
}

// TestFollowLocalPool: connections open before the session, which never
// connect again, reveal their peers in both directions and fuse.
func TestFollowLocalPool(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b, c := f.local(), f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	a.do("listen 127.0.0.1:7002")
	out := a.do("open 127.0.0.1:" + followPort)
	in := c.do("open 127.0.0.1:7002")
	f.trace(a)
	f.followed(b, c)
	a.do("echo")
	c.do("echo")
	a.exit()
	run := f.end(a, b, c)
	assertFused(t, run, out, true, a, b)
	assertFused(t, run, in, true, a, c)
}

// TestFollowLocalMesh: a client of the target A, the chain A-B-C-D, the
// loop D-A, another client of B, and connections repeated both ways:
// without limits all are followed, once each.
func TestFollowLocalMesh(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b, c, d, client, other := f.local(), f.local(), f.local(), f.local(), f.local(), f.local()
	for i, n := range []*meshNodeProc{a, b, c, d} {
		n.do(fmt.Sprintf("listen 127.0.0.1:710%d", i))
	}
	f.trace(a)
	client.do("open 127.0.0.1:7100")
	a.do("open 127.0.0.1:7101")
	f.followed(client, b)
	other.do("open 127.0.0.1:7101")
	b.do("open 127.0.0.1:7102")
	f.followed(other, c)
	c.do("open 127.0.0.1:7103")
	f.followed(d)
	for range 3 {
		d.do("open 127.0.0.1:7100")
		b.do("short 127.0.0.1:7100")
		a.do("short 127.0.0.1:7103")
		a.do("short 127.0.0.1:7100") // itself
	}
	time.Sleep(notFollowedWait)
	a.exit()
	f.end(a, b, c, d, client, other)
}

// TestFollowLocalLimits: a hop limit stops the chain A-B-C, and the max
// the number of processes; each refusal is named once.
func TestFollowLocalLimits(t *testing.T) {
	t.Run("hops", func(t *testing.T) {
		f := newFollowRig(t, "-follow-local", "-follow-local-hops=1")
		a, b, c := f.local(), f.local(), f.local()
		b.do("listen 127.0.0.1:7101")
		c.do("listen 127.0.0.1:7102")
		f.trace(a)
		a.do("open 127.0.0.1:7101")
		f.followed(b)
		b.do("open 127.0.0.1:7102")
		b.do("short 127.0.0.1:7102")
		f.notFollowed(c)
		a.exit()
		run := f.end(a, b)
		if n := strings.Count(run.Logged, fmt.Sprintf("not following pid %d: more than 1 hops", c.PID)); n != 1 {
			t.Errorf("the hop limit is named %d times, want 1:\n%s", n, run.Logged)
		}
	})
	t.Run("max", func(t *testing.T) {
		f := newFollowRig(t, "-follow-local", "-follow-local-max=1")
		a, b, c := f.local(), f.local(), f.local()
		b.do("listen 127.0.0.1:7101")
		c.do("listen 127.0.0.1:7102")
		f.trace(a)
		a.do("open 127.0.0.1:7101")
		f.followed(b)
		a.do("open 127.0.0.1:7102")
		f.notFollowed(c)
		a.exit()
		run := f.end(a, b)
		if !strings.Contains(run.Logged, fmt.Sprintf("not following pid %d: 1 processes", c.PID)) {
			t.Errorf("the max is not named:\n%s", run.Logged)
		}
	})
}

// TestFollowLocalNotRemote: a connection to another host over the same
// link, or within another network namespace, never leads to the local
// process that listens on the same port. A local peer of the same
// process is followed in the same run, so the session does follow.
func TestFollowLocalNotRemote(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b, peer, remote := f.local(), f.local(), f.local(), f.node(f.rig.server)
	peer.do("listen 127.0.0.1:7009")
	b.do("listen 0.0.0.0:" + followPort)
	remote.do("listen 0.0.0.0:" + followPort)
	elsewhere := f.node(f.rig.server)
	f.trace(a, elsewhere)
	a.do("open " + net.JoinHostPort(rigServerAddr, followPort))
	elsewhere.do("open " + net.JoinHostPort(rigClientAddr, followPort))
	a.do("open 127.0.0.1:7009")
	f.followed(peer)
	f.notFollowed(b, remote)
	elsewhere.exit()
	a.exit()
	f.end(a, elsewhere, peer)
}

// childPID parses a pid a mesh-node answered with.
func (n *meshNodeProc) childPID(cmd string) int {
	n.t.Helper()
	pid, err := strconv.Atoi(n.do(cmd))
	if err != nil {
		n.t.Fatalf("mesh-node %d: %s: %v", n.PID, cmd, err)
	}
	return pid
}

// TestFollowLocalForkingServer: the child a server forked to serve the
// target's connection is followed, not the server that listens.
func TestFollowLocalForkingServer(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b := f.local(), f.local()
	b.do("forklisten 127.0.0.1:" + followPort)
	addr := a.do("open 127.0.0.1:" + followPort)
	child := &meshNodeProc{Workload: &Workload{PID: b.childPID("forked")}, t: t}
	f.trace(a)
	f.followed(child)
	f.notFollowed(b)
	a.do("echo")
	a.exit()
	run := f.end(a, child)
	assertFused(t, run, addr, true, a, child)
}

// TestFollowLocalTwoInstances: while an old instance of a server still
// serves the target and a new one listens on its port, a connection leads
// to the instance that serves it.
func TestFollowLocalTwoInstances(t *testing.T) {
	const server = "127.0.0.1:" + followPort
	f := newFollowRig(t, "-follow-local")
	a, before, after := f.local(), f.local(), f.local()
	before.do("listen " + server)
	first := a.do("open " + server)
	before.do("unlisten")
	after.do("listen " + server)
	f.trace(a)
	f.followed(before)
	f.notFollowed(after)
	second := a.do("open " + server)
	f.followed(after)
	a.exit()
	run := f.end(a, before, after)
	assertFused(t, run, first, true, a, before)
	assertFused(t, run, second, true, a, after)
}

// paused runs do with the tracer stopped, so that it handles the records
// of whatever do does, forks included, only after do is done.
func (f *followRig) paused(do func()) {
	f.t.Helper()
	if err := f.tracer.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		f.t.Fatal(err)
	}
	defer func() {
		if err := f.tracer.cmd.Process.Signal(syscall.SIGCONT); err != nil {
			f.t.Error(err)
		}
	}()
	do()
}

// TestFollowLocalGoneChild: the server a target's child connected to is
// followed, though the child had exited before any of its records was
// handled. A child that did the same in another network namespace leads
// to nobody: not to the process that listens on that port here.
func TestFollowLocalGoneChild(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, peer, sameport, remote := f.local(), f.local(), f.local(), f.node(f.rig.server)
	peer.do("listen 127.0.0.1:7009")
	sameport.do("listen 127.0.0.1:" + followPort)
	remote.do("listen 127.0.0.1:" + followPort)
	// Before its first exec, Go forks a child of its own to probe for
	// pidfds (os.checkClonePidfd). It must not be in the trace.
	a.childPID("child 127.0.0.1:7009")
	f.trace(a)
	f.paused(func() {
		f.forked = append(f.forked,
			a.childPID("childin "+filepath.Join(netnsDir, f.rig.server)+" 127.0.0.1:"+followPort),
			a.childPID("child 127.0.0.1:7009"))
	})
	f.followed(peer)
	f.notFollowed(sameport, remote)
	a.exit()
	f.end(a, peer)
}

// TestFollowLocalShort: a connection closed before its server is followed
// still reveals it, and is not fused with what the server never traced.
func TestFollowLocalShort(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b := f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	f.trace(a)
	first := a.do("short 127.0.0.1:" + followPort)
	f.followed(b)
	second := a.do("open 127.0.0.1:" + followPort)
	a.exit()
	run := f.end(a, b)
	assertFused(t, run, first, false, a, b)
	assertFused(t, run, second, true, a, b)
}

// TestFollowLocalAddressChanges: an address the host gets during the
// session counts as its own from then on, and one that moved to the
// other host no longer does, though a local process still listens on
// that port.
func TestFollowLocalAddressChanges(t *testing.T) {
	const moving = "10.231.0.50"
	f := newFollowRig(t, "-follow-local")
	a, b, c, remote := f.local(), f.local(), f.local(), f.node(f.rig.server)
	b.do("listen 0.0.0.0:7101")
	c.do("listen 0.0.0.0:7102")
	remote.do("listen 0.0.0.0:7102")
	f.trace(a)
	rigCmd(t, "ip", "-n", f.rig.client, "addr", "add", moving+"/24", "dev", "eth0")
	a.do("open " + moving + ":7101")
	f.followed(b)
	rigCmd(t, "ip", "-n", f.rig.client, "addr", "del", moving+"/24", "dev", "eth0")
	rigCmd(t, "ip", "-n", f.rig.server, "addr", "add", moving+"/24", "dev", "eth0")
	a.do("open " + moving + ":7102")
	f.notFollowed(c, remote)
	a.exit()
	f.end(a, b)
}

// TestFollowLocalRestart: a followed server that restarts is a new
// process, followed at its next connection, once more.
func TestFollowLocalRestart(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b := f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	f.trace(a)
	a.do("open 127.0.0.1:" + followPort)
	f.followed(b)
	b.exit()
	a.do("close")
	again := f.local()
	again.do("listen 127.0.0.1:" + followPort)
	a.do("open 127.0.0.1:" + followPort)
	f.followed(again)
	a.exit()
	f.end(a, b, again)
}

// TestFollowLocalOtherUser: a peer of another user is followed too.
func TestFollowLocalOtherUser(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b := f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	b.do(fmt.Sprintf("setuid %d", nobody))
	f.trace(a)
	a.do("open 127.0.0.1:" + followPort)
	f.followed(b)
	a.exit()
	f.end(a, b)
}

// TestFollowLocalSessionEnd: the session ends when its target exits,
// though a followed process runs on, unharmed. That is a server that forks
// a child per connection, as decision #48 has it: its children are
// followed as well, so one of them that still runs does not keep the
// session going, and it is traced. Another one, which has exited, has the
// server's hop, 1: a peer that only it connected to is at hop 2.
func TestFollowLocalSessionEnd(t *testing.T) {
	const fork, outbound = "127.0.0.1:7003", "127.0.0.1:7009"
	f := newFollowRig(t, "-follow-local")
	// c comes before b, as a failed test kills them in this order: b's
	// child has b's stderr until c's connection ends, and the harness
	// waits for that.
	a, c, b, d := f.local(), f.local(), f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	b.do("forklisten " + fork)
	d.do("listen " + outbound)
	b.childPID("child " + outbound) // as in TestFollowLocalGoneChild
	f.trace(a)
	a.do("open 127.0.0.1:" + followPort)
	f.followed(b)
	f.forked = append(f.forked, b.childPID("child "+outbound))
	if err := f.tracer.waitStderr(followLine(d)+"2)", followWait); err != nil {
		t.Error(err)
	}
	c.do("open " + fork)
	serving := b.childPID("forked")
	f.forked = append(f.forked, serving)
	f.followed(c)
	c.do("echo")
	a.exit()
	run := f.end(a, b, c, d)
	if b.proc.exited() {
		t.Fatal("the followed process is gone")
	}
	if err := syscall.Kill(serving, 0); err != nil {
		t.Errorf("the child %d, which serves a connection, is gone: %v", serving, err)
	}
	if !slices.ContainsFunc(run.Trace.Events, func(e schema.Event) bool {
		return int(e.PID) == serving && e.Event == schema.KindOpenat
	}) {
		t.Errorf("the child %d is not traced: it has no openat event", serving)
	}
	c.exit()
	later := f.local()
	later.do("open 127.0.0.1:" + followPort)
	b.exit()
}

// drainSwitchEnd bounds TestFollowLocalDrainSwitch's end, from the target's
// exit to the tracer's: well below the drain's limits (30 s each for its
// first two parts), which a cut-off would reach.
const drainSwitchEnd = 15 * time.Second

// TestFollowLocalDrainSwitch (decision #53): a whole session ends on its
// own as its target exits with connections open, while a followed process
// keeps the stream busy and forks all the time. The end is
// targets_exited, without a cut-off and well within the drain's limits;
// the target's last write is in the trace. The followed process runs on.
// The trace holds the target, the followed process and only children
// that one forked, each with its fork event.
func TestFollowLocalDrainSwitch(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b := f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	f.trace(a)
	for range 8 {
		a.do("open 127.0.0.1:" + followPort)
	}
	f.followed(b)
	b.do("busy " + filepath.Join(f.h.Tmp, "busy"))
	last := filepath.Join(f.h.Tmp, "last")
	a.do("write " + last)
	exited := time.Now()
	a.exit()
	run := Run{Dir: f.dir}
	if err := finishRun(f.tracer, &run); err != nil {
		t.Fatal(err)
	}
	took := time.Since(exited)
	if run.Loss.Any() {
		SkipUnexercised(t, os.Stdout, "the run lost or skipped records in the kernel ("+run.Loss.String()+")")
	}
	dumpOnFailure(t, tracedRun{Run: run})
	assertEndReason(t, run.Trace.Events, schema.EndTargetsExited)
	if strings.Contains(run.Logged, "cut off") || took > drainSwitchEnd {
		t.Errorf("the session ended %v after its target, want within %v and without a cut-off:\n%s",
			took, drainSwitchEnd, run.Logged)
	}
	assertWrote(t, run, a, last)
	assertForkedBy(t, run.Trace.Events, a.PID, b.PID)
	if b.proc.exited() {
		t.Error("the followed process is gone")
	}
	b.exit()
}

// assertForkedBy fails for an event of a process other than target and
// followed, unless a fork event names followed, or a process forked by it,
// as its parent. followed must have forked some.
func assertForkedBy(t *testing.T, events []schema.Event, target, followed int) {
	t.Helper()
	parent := map[uint32]uint32{}
	for _, e := range events {
		if e.Event == schema.KindFork && e.Args.ParentPID != nil {
			parent[e.PID] = *e.Args.ParentPID
		}
	}
	descends := func(pid uint32) bool {
		for range len(parent) + 1 {
			if int(pid) == followed {
				return true
			}
			up, ok := parent[pid]
			if !ok {
				return false
			}
			pid = up
		}
		return false
	}
	children := 0
	for pid := range parent {
		if int(pid) != followed && descends(pid) {
			children++
		}
	}
	if children == 0 {
		t.Errorf("no child of the followed process %d is in the trace", followed)
	}
	for _, e := range events {
		if e.PID != 0 && int(e.PID) != target && !descends(e.PID) {
			t.Fatalf("event %d (%s) of pid %d, neither the target %d nor of the followed process %d's tree",
				e.Seq, e.Event, e.PID, target, followed)
		}
	}
}
