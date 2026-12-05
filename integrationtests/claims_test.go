package integrationtests

// Claims between sessions (decision #55) end to end: two real tracers that
// follow, on mesh-nodes of one private network namespace, share one lock
// file of this test binary's (TestMain) and must never both follow one
// process.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"git.buetow.org/iormesh/internal/claims"
)

// session is one more tracer of a followRig, with its own trace.
type session struct {
	tracer *process
	dir    string
}

// session starts a tracer that follows, on target.
func (f *followRig) session(target *meshNodeProc) *session {
	f.t.Helper()
	f.h.runs++
	dir := filepath.Join(f.h.Dir, fmt.Sprintf("trace-%d", f.h.runs))
	tr, err := f.h.startTracer([]*Workload{target.Workload}, dir)
	if err != nil {
		f.t.Fatal(err)
	}
	return &session{tracer: tr, dir: dir}
}

// finish waits for s, whose target has exited, and returns its run.
func (s *session) finish(t *testing.T) Run {
	t.Helper()
	run := Run{Dir: s.dir}
	if err := finishRun(s.tracer, &run); err != nil {
		t.Fatalf("%v\n%s", err, run.Logged)
	}
	return run
}

// tracedPID says whether run holds a record of pid.
func tracedPID(run Run, pid int) bool {
	for _, e := range run.Trace.Events {
		if int(e.PID) == pid {
			return true
		}
	}
	return false
}

// openAtOnce has every node open server, all commands written before any
// answer is read, so the connections start together.
func openAtOnce(t *testing.T, server string, nodes ...*meshNodeProc) {
	t.Helper()
	for _, n := range nodes {
		if _, err := fmt.Fprintln(n.Stdin, "open "+server); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range nodes {
		if _, err := n.proc.waitLine("ok", releaseLineTimeout); err != nil {
			t.Fatalf("mesh-node %d: open: %v", n.PID, err)
		}
	}
}

// claimedLine is what a session says of a peer another session traces.
func claimedLine(n *meshNodeProc) string {
	return fmt.Sprintf("not following pid %d: another iormesh session traces it", n.PID)
}

// twoSessions runs two following sessions whose targets connect to one
// server at once, and returns how many of them followed it. env goes to
// both tracers. With the claims, the one that did not says why. Like every
// following test it runs alone (newFollowRig), which a run with env (the
// claims off) needs.
func twoSessions(t *testing.T, env ...string) int {
	t.Helper()
	return countFollowers(t, newFollowRig(t, "-follow-local"), env)
}

// countFollowers is twoSessions on rig f.
func countFollowers(t *testing.T, f *followRig, env []string) int {
	t.Helper()
	f.h.TracerEnv = env
	a, b, p := f.local(), f.local(), f.local()
	const server = "127.0.0.1:" + followPort
	p.do("listen " + server)
	sa, sb := f.session(a), f.session(b)
	openAtOnce(t, server, a, b)
	line, followers := followLine(p), 0
	if len(env) == 0 {
		// One follows, the other names the claim; both lines must come.
		for _, text := range []string{line, claimedLine(p)} {
			if err := waitAny(text, sa.tracer, sb.tracer); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		for _, s := range []*session{sa, sb} {
			_ = s.tracer.waitStderr(line, followWait) // judged below
		}
	}
	a.exit()
	b.exit()
	ra, rb := sa.finish(t), sb.finish(t)
	for _, r := range []Run{ra, rb} {
		said := strings.Contains(r.Logged, line)
		if said {
			followers++
		}
		if said != tracedPID(r, p.PID) {
			t.Errorf("a session said %v that it follows pid %d, and its trace says %v:\n%s", said, p.PID,
				tracedPID(r, p.PID), r.Logged)
		}
	}
	return followers
}

// waitAny waits until one of the tracers says text on stderr, each for
// followWait at most.
func waitAny(text string, tracers ...*process) error {
	errs := make(chan error, len(tracers))
	for _, tr := range tracers {
		go func() { errs <- tr.waitStderr(text, followWait) }()
	}
	var last error
	for range tracers {
		if last = <-errs; last == nil {
			return nil
		}
	}
	return last
}

// TestFollowLocalClaims: of two following sessions whose targets connect
// to one server at the same moment, exactly one follows it, and the other
// says that another session traces it. Its control, with the claims off,
// shows that both would follow, so the test can fail.
func TestFollowLocalClaims(t *testing.T) {
	if n := twoSessions(t); n != 1 {
		t.Errorf("%d sessions followed the server, want 1", n)
	}
}

// TestFollowLocalClaimsControl is TestFollowLocalClaims with the claims
// off (claims.TestOffEnv): both sessions follow the server.
func TestFollowLocalClaimsControl(t *testing.T) {
	if n := twoSessions(t, claims.TestOffEnv+"=1"); n != 2 {
		t.Errorf("without claims %d sessions followed the server, want 2", n)
	}
}

// TestFollowLocalClaimsKill9: a session that follows a server is killed
// with SIGKILL; another session then follows that server when its target
// connects to it, so nothing of the dead session's claims is left.
func TestFollowLocalClaimsKill9(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b, p := f.local(), f.local(), f.local()
	const server = "127.0.0.1:" + followPort
	p.do("listen " + server)
	sa := f.session(a)
	a.do("open " + server)
	if err := sa.tracer.waitStderr(followLine(p), followWait); err != nil {
		t.Fatal(err)
	}
	if err := sa.tracer.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = sa.tracer.wait(runTimeout)
	sb := f.session(b)
	b.do("open " + server)
	if err := sb.tracer.waitStderr(followLine(p), followWait); err != nil {
		t.Fatalf("%v\n%s", err, sb.tracer.stderr)
	}
	a.exit()
	b.exit()
	if r := sb.finish(t); !tracedPID(r, p.PID) {
		t.Errorf("the second session's trace lacks the server:\n%s", r.Logged)
	}
}

// TestFollowLocalClaimsKill9Idle: as TestFollowLocalClaimsKill9, with a
// third session that read the killed one's maps in a round of its own and
// then stays idle. Its read-only copies must not keep the dead session's
// maps alive: it prunes them on its next tick, so the second session
// follows the server without the line that it cannot look.
func TestFollowLocalClaimsKill9Idle(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b, d, p, q := f.local(), f.local(), f.local(), f.local(), f.local()
	const server = "127.0.0.1:" + followPort
	p.do("listen " + server)
	q.do("listen 127.0.0.1:7002")
	sa := f.session(a)
	a.do("open " + server)
	if err := sa.tracer.waitStderr(followLine(p), followWait); err != nil {
		t.Fatal(err)
	}
	sd := f.session(d)
	d.do("open 127.0.0.1:7002") // d's session reads a's maps in this round
	if err := sd.tracer.waitStderr(followLine(q), followWait); err != nil {
		t.Fatal(err)
	}
	if err := sa.tracer.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = sa.tracer.wait(runTimeout)
	sb := f.session(b)
	b.do("open " + server)
	if err := sb.tracer.waitStderr(followLine(p), followWait); err != nil {
		t.Fatalf("%v\n%s", err, sb.tracer.stderr)
	}
	a.exit()
	b.exit()
	d.exit()
	for _, s := range []*session{sb, sd} {
		if r := s.finish(t); strings.Contains(r.Logged, "following no new local peer") {
			t.Errorf("a session could not look:\n%s", r.Logged)
		}
	}
}

// TestFollowLocalClaimsForked: a session follows a server that forks a
// child for each client: the server connected to the session's target.
// Another session's target connects to the server 10 times; each child is
// the first session's from its fork on, so the other session follows none
// of them, though it finds each as the holder of its target's peer socket,
// perhaps before the first session's fork hook ran (the parent rule's
// one-round wait).
func TestFollowLocalClaimsForked(t *testing.T) {
	f := newFollowRig(t, "-follow-local")
	a, b, s := f.local(), f.local(), f.local()
	const server = "127.0.0.1:" + followPort
	a.do("listen 127.0.0.1:7002")
	s.do("forklisten " + server)
	sa := f.session(a)
	s.do("open 127.0.0.1:7002")
	if err := sa.tracer.waitStderr(followLine(s), followWait); err != nil {
		t.Fatal(err)
	}
	sb := f.session(b)
	var children []*meshNodeProc
	for range 10 {
		b.do("open " + server)
		children = append(children, &meshNodeProc{Workload: &Workload{PID: s.childPID("forked")}, t: t})
	}
	for _, c := range children {
		if err := sb.tracer.waitStderr(claimedLine(c), followWait); err != nil {
			t.Errorf("pid %d: %v", c.PID, err)
		}
	}
	a.exit()
	b.exit()
	rb := sb.finish(t)
	for _, c := range children {
		if tracedPID(rb, c.PID) || strings.Contains(rb.Logged, followLine(c)) {
			t.Errorf("the second session followed pid %d:\n%s", c.PID, rb.Logged)
		}
	}
}

// TestFollowLocalClaimsScanFails: a session whose lock file it cannot
// trust follows nothing and says why once, while its target is traced as
// always.
func TestFollowLocalClaimsScanFails(t *testing.T) {
	dir := t.TempDir()
	// A lock file of its own, which the rig's running alone allows
	// (newFollowRig).
	f := newFollowRig(t, "-follow-local")
	f.h.TracerEnv = []string{claims.TestLockEnv + "=" + filepath.Join(dir, "follow.lock")}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	a, p := f.local(), f.local()
	const server = "127.0.0.1:" + followPort
	p.do("listen " + server)
	f.trace(a)
	a.do("open " + server)
	if err := f.tracer.waitStderr("following no new local peer for now", followWait); err != nil {
		t.Fatal(err)
	}
	f.notFollowed(p)
	path := filepath.Join(f.h.Tmp, "a.dat")
	a.do("write " + path)
	a.exit()
	run := f.end(a)
	assertWrote(t, run, a, path)
	if n := strings.Count(run.Logged, "following no new local peer"); n != 1 {
		t.Errorf("the failure is named %d times, want 1:\n%s", n, run.Logged)
	}
}
