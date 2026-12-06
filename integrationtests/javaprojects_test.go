package integrationtests

// Two projects on one JVM (decisions #45, #55 and #58, task tq4), on each
// JDK of followJDKs: session A of project iormesh-it-a follows
// microservices' inventory, a JVM in the rig's namespace, and loads the
// agent into it with spool A. Session B, of project iormesh-it-b with
// spool B, then meets the same JVM: as a peer of its own target, which it
// must not follow (A's claim), or as its explicit target, which gets the
// ring from A. Either way the JVM maps one ring, the agent's first, and
// each request is in one trace only.
//
// Two tracers at once skip program runs now and then: their programs share
// each CPU's guard against nested BPF runs (decision #67: a lone session
// skips too, and its few runs do not show whether a second one changes
// how often), so one's run is skipped when it fires inside the other's
// (the recursion_misses the summary counts as skipped runs; 2 in each of
// 2 of the first 4 runs). A case whose
// complete attempt lost or skipped a record is therefore tried again on a
// fresh JVM, like judge does, and skipped as unexercised after
// lossAttempts. A loss that keeps the follow from happening at all skips
// the case at once (followedOrLoss), without a retry; the gate fails on
// either skip.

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

// twoProjectRun is one attempt's two traces and its JVM.
type twoProjectRun struct {
	a, b   Run
	jvm    *Workload
	spoolB string
}

// untilNoLoss runs attempt until neither of its runs lost or skipped a
// record in the kernel, at most lossAttempts times, and skips the test as
// unexercised if every attempt did.
func untilNoLoss(t *testing.T, attempt func() twoProjectRun) twoProjectRun {
	t.Helper()
	var last string
	for i := range lossAttempts {
		r := attempt()
		last = ""
		for _, run := range []Run{r.a, r.b} {
			if run.Loss.Any() {
				last = run.Loss.String()
			}
		}
		if last == "" {
			return r
		}
		t.Logf("attempt %d lost or skipped records in the kernel (%s)", i+1, last)
	}
	SkipUnexercised(t, os.Stdout, fmt.Sprintf("every one of %d attempts lost or skipped records in the kernel "+
		"(last: %s)", lossAttempts, last))
	return twoProjectRun{}
}

// TestFollowLocalJavaTwoProjects: two projects' sessions on one JVM.
// "two followers": A's shell reveals the JVM to A, which follows it and
// loads the agent; B's shell then connects to it, and B names A's claim,
// traces nothing of the JVM, loads no agent, and A's trace has the stock
// query and the JVM's file work, attributed. "follower and target": B
// targets the JVM (-pid, spool B, no -agent): A hands the ring over, B
// reads it and has the stock query and the file work, attributed; A has
// not.
func TestFollowLocalJavaTwoProjects(t *testing.T) {
	forEachJDK(t, func(t *testing.T, jdk followJDK) {
		t.Run("two followers", func(t *testing.T) { twoFollowers(t, jdk) })
		t.Run("follower and target", func(t *testing.T) { followerAndTarget(t, jdk) })
	})
}

// twoFollowers is TestFollowLocalJavaTwoProjects's first case.
func twoFollowers(t *testing.T, jdk followJDK) {
	r := newJavaRig(t, jdk, "-follow-local")
	run := untilNoLoss(t, func() twoProjectRun { return r.twoFollowersOnce() })
	jvm := run.jvm
	assertAgentOnce(t, run.a, jvm)
	assertJavaHTTP(t, run.a, jvm, stockPath, serveMethod)
	assertJavaFile(t, run.a, jvm, filepath.Join(r.h.Tmp, "inventory.d", "reservation-42.json"), retireMethod)
	if tracedPID(run.b, jvm.PID) || agentLoads(run.b.Logged, jvm) != 0 {
		t.Errorf("project B traced the JVM %d or loaded the agent into it:\n%s", jvm.PID, run.b.Logged)
	}
	if n := strings.Count(run.b.Logged, claimedLine(r.jvmNode(jvm))); n != 1 {
		t.Errorf("project B named A's claim %d times, want once:\n%s", n, run.b.Logged)
	}
	if rings := ringsOf(run.spoolB, jvm.PID); len(rings) != 0 {
		t.Errorf("spool B holds the JVM's rings %v", rings)
	}
}

// twoFollowersOnce is one attempt of twoFollowers.
func (r *javaRig) twoFollowersOnce() twoProjectRun {
	t := r.t
	jvm, port := r.inventory("127.0.0.1")
	a, b := r.shell("127.0.0.1", port), r.shell("127.0.0.1", port)
	r.asProject(projectA)
	sa := r.session(a)
	r.asProject(projectB)
	sb := r.session(b)
	run := twoProjectRun{jvm: jvm, spoolB: r.h.Spool}
	if err := release([]*Workload{a.Workload, b.Workload}); err != nil {
		t.Fatal(err)
	}
	a.call(reserveCall)
	r.followedOrLoss(sa.tracer, sa.dir, jvm)
	r.loaded(sa.tracer, jvm)
	// B's own connection, kept open, so that the JVM still runs when B
	// looks it up: after the stock query it exits at once, and B names
	// nothing of a peer that is gone (the first runs of task tq4).
	b.call("open")
	if err := sb.tracer.waitStderr(claimedLine(r.jvmNode(jvm)), followWait); err != nil {
		t.Fatal(err)
	}
	assertRings(t, jvm, 1)
	b.call("close")
	b.call(stockCall)
	waitAll(t, jvm)
	a.exit()
	b.exit()
	run.a, run.b = sa.finish(t), sb.finish(t)
	return run
}

// followerAndTarget is TestFollowLocalJavaTwoProjects's second case; a is
// the follower's run, b the target's.
func followerAndTarget(t *testing.T, jdk followJDK) {
	r := newJavaRig(t, jdk, "-follow-local")
	run := untilNoLoss(t, func() twoProjectRun { return r.followerAndTargetOnce() })
	jvm := run.jvm
	assertAgentOnce(t, run.a, jvm)
	if agentLoads(run.b.Logged, jvm) != 0 {
		t.Errorf("project B loaded the agent:\n%s", run.b.Logged)
	}
	if n := strings.Count(run.a.Logged, fmt.Sprintf("java ring of pid %d handed over", jvm.PID)); n != 1 {
		t.Errorf("project A handed the ring over %d times, want once:\n%s", n, run.a.Logged)
	}
	assertJavaHTTP(t, run.b, jvm, stockPath, serveMethod)
	assertJavaFile(t, run.b, jvm, filepath.Join(r.h.Tmp, "inventory.d", "reservation-42.json"), retireMethod)
	noStock(t, "project A's trace", run.a, jvm)
}

// followerAndTargetOnce is one attempt of followerAndTarget.
func (r *javaRig) followerAndTargetOnce() twoProjectRun {
	t := r.t
	r.h.TracerArgs, r.h.AgentAtStart = []string{"-follow-local"}, true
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
	run := twoProjectRun{jvm: jvm, b: y.finish(t)}
	sh.exit()
	run.a = Run{Dir: r.dir}
	if err := finishRun(r.tracer, &run.a); err != nil {
		t.Fatal(err)
	}
	return run
}
