package integrationtests

// Two projects on one JVM (decisions #45, #55 and #58, task tq4), on each
// JDK of followJDKs: session A of project iormesh-it-a follows
// microservices' inventory, a JVM in the rig's namespace, and loads the
// agent into it with spool A. Session B, of project iormesh-it-b with
// spool B, then meets the same JVM: as a peer of its own target, which it
// must not follow (A's claim), or as its explicit target, which gets the
// ring from A. Either way the JVM maps one ring, the agent's first, and
// each request is in one trace only.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	projectA = "iormesh-it-a"
	projectB = "iormesh-it-b"
)

// asProject points the harness's next session at project p with its own
// spool, which that session creates (-spool with -agent or a late load).
func (r *javaRig) asProject(p string) {
	r.h.Project, r.h.Spool = p, filepath.Join(r.h.Dir, "spool-"+p)
}

// finishLoose is session.finish judged on kernel loss, as endLoose.
func (s *session) finishLoose(t *testing.T) Run {
	t.Helper()
	run := s.finish(t)
	if run.Loss.Any() {
		SkipUnexercised(t, os.Stdout, "the run lost or skipped records in the kernel ("+run.Loss.String()+")")
	}
	return run
}

// TestFollowLocalJavaTwoProjects: two projects' sessions on one JVM.
// "two followers": A's shell reveals the JVM to A, which follows it and
// loads the agent; B's shell then calls it, and B names A's claim, traces
// nothing of the JVM, loads no agent, and A's trace has the stock query
// and the JVM's file work, attributed. "follower and target": B targets
// the JVM (-pid, spool B, no -agent): A hands the ring over, B reads it
// and has the stock query and the file work, attributed; A has not.
func TestFollowLocalJavaTwoProjects(t *testing.T) {
	forEachJDK(t, func(t *testing.T, jdk followJDK) {
		t.Run("two followers", func(t *testing.T) { twoFollowers(t, jdk) })
		t.Run("follower and target", func(t *testing.T) { followerAndTarget(t, jdk) })
	})
}

// twoFollowers is TestFollowLocalJavaTwoProjects's first case.
func twoFollowers(t *testing.T, jdk followJDK) {
	r := newJavaRig(t, jdk, "-follow-local")
	jvm, url := r.inventory("127.0.0.1")
	a, b := r.shell(url), r.shell(url)
	r.asProject(projectA)
	sa := r.session(a)
	r.asProject(projectB)
	sb := r.session(b)
	spoolB := r.h.Spool
	if err := release([]*Workload{a.Workload, b.Workload}); err != nil {
		t.Fatal(err)
	}
	a.call(reserveCall)
	if err := sa.tracer.waitStderr(fmt.Sprintf("following pid %d (hop ", jvm.PID), followWait); err != nil {
		t.Fatal(err)
	}
	r.joined(sa.tracer, jvm)
	b.call(stockCall)
	if err := sb.tracer.waitStderr(claimedLine(r.jvmNode(jvm)), followWait); err != nil {
		t.Fatal(err)
	}
	assertRings(t, jvm, 1)
	waitAll(t, jvm)
	a.exit()
	b.exit()
	ra, rb := sa.finishLoose(t), sb.finishLoose(t)
	assertAgentOnce(t, ra, jvm)
	assertJavaHTTP(t, ra, jvm, stockPath, serveMethod)
	assertJavaFile(t, ra, jvm, filepath.Join(r.h.Tmp, "inventory.d", "reservation-42.json"), retireMethod)
	if tracedPID(rb, jvm.PID) || agentLoads(rb.Logged, jvm) != 0 {
		t.Errorf("project B traced the JVM %d or loaded the agent into it:\n%s", jvm.PID, rb.Logged)
	}
	if n := strings.Count(rb.Logged, claimedLine(r.jvmNode(jvm))); n != 1 {
		t.Errorf("project B named A's claim %d times, want once:\n%s", n, rb.Logged)
	}
	if rings := ringsOf(spoolB, jvm.PID); len(rings) != 0 {
		t.Errorf("spool B holds the JVM's rings %v", rings)
	}
}

// followerAndTarget is TestFollowLocalJavaTwoProjects's second case.
func followerAndTarget(t *testing.T, jdk followJDK) {
	r := newJavaRig(t, jdk, "-follow-local")
	r.asProject(projectA)
	jvm, sh := r.revealInventory("127.0.0.1")
	r.asProject(projectB)
	r.h.TracerArgs, r.h.AgentAtStart = nil, false
	y := r.session(r.jvmNode(jvm))
	if err := r.tracer.waitStderr(fmt.Sprintf("java ring of pid %d handed over", jvm.PID), attachTimeout); err != nil {
		t.Fatal(err)
	}
	r.joined(y.tracer, jvm)
	assertRings(t, jvm, 1)
	sh.call(stockCall)
	waitAll(t, jvm)
	ry := y.finishLoose(t)
	sh.exit()
	rx := r.endLoose()
	assertAgentOnce(t, rx, jvm)
	if agentLoads(ry.Logged, jvm) != 0 {
		t.Errorf("project B loaded the agent:\n%s", ry.Logged)
	}
	assertJavaHTTP(t, ry, jvm, stockPath, serveMethod)
	assertJavaFile(t, ry, jvm, filepath.Join(r.h.Tmp, "inventory.d", "reservation-42.json"), retireMethod)
	noStock(t, "project A's trace", rx, jvm)
}
