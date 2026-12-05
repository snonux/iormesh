package integrationtests

// Following a running JVM end to end (decision #45, task tq4), on each JDK
// of followJDKs. Every process but the tracers lives in the mesh rig's
// client namespace, and every JVM is the test's own, started without an
// agent before the session; the sessions run with -agent, so a JVM they
// follow gets the agent late (decision #2). The JVMs are microservices'
// inventory (a server whose stock query is plain HTTP and whose exit
// unlinks its files from main) and http-plain's server and gated client.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/normalize"
	"git.buetow.org/iormesh/internal/schema"
)

const (
	// apiScript is a traced bash that calls one HTTP server at $HOST and
	// $PORT: the gate protocol (its pid, then the startup file), then one
	// curl per stdin line "METHOD PATH [BODY]", answering "ok" and the
	// status. The line "open" connects the shell itself to the server and
	// keeps the connection idle on fd 3, "close" closes it (both answer
	// "ok 200"): a connection that reveals the server without using up one
	// of the calls it answers before it exits.
	apiScript = `echo $$
URL="http://$HOST:$PORT"
while [ ! -e "$IORMESH_WORKLOAD_STARTUP_FILE" ]; do sleep 0.05; done
while read -r m p b; do
  code=failed
  if [ "$m" = open ]; then
    exec 3<>"/dev/tcp/$HOST/$PORT" && code=200
  elif [ "$m" = close ]; then
    exec 3>&- && code=200
  elif [ -n "$b" ]; then
    code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -X "$m" --data "$b" "$URL$p")
  else
    code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -X "$m" "$URL$p")
  fi
  echo "ok $code"
done`
	// The inventory's two calls (workload Service.java): the reservation,
	// which reveals the JVM, and the stock query after the agent joined.
	reserveCall = `POST /inventory/reserve {"order":42,"item":"widget","qty":2}`
	stockCall   = "GET /inventory/stock/widget"
	stockPath   = "/inventory/stock/widget"

	serveMethod  = "iormesh.workload.scenarios.HttpServe#handle"
	retireMethod = "iormesh.workload.scenarios.ServiceNode#retire"
	fetchMethod  = "iormesh.workload.scenarios.HttpFetch#call"
	gatedMethod  = "iormesh.workload.scenarios.HttpScenario$Followed#write"
	// gatedFile is HttpScenario.FOLLOWED_FILE.
	gatedFile = "http-followed.dat"
)

// javaRig is a follow rig whose JVMs run on one JDK in the rig's client
// namespace, with the agent for -agent sessions.
type javaRig struct {
	*followRig
	jdk   followJDK
	netns string // nsenter's --net argument
}

func newJavaRig(t *testing.T, jdk followJDK, args ...string) *javaRig {
	t.Helper()
	f := newFollowRig(t, args...)
	r := &javaRig{followRig: f, jdk: jdk, netns: "--net=" + filepath.Join(netnsDir, f.rig.client)}
	h := f.h
	h.Java, h.JVMWrap = jdk.exe, []string{"nsenter", r.netns, "--"}
	h.AttachAgent, h.AgentAtStart, h.Spool = trustedAgentJar(t), true, filepath.Join(h.Dir, "spool")
	return r
}

// inventory starts and releases microservices' inventory on host, checks
// its JDK and returns it with its port.
func (r *javaRig) inventory(host string) (*Workload, string) {
	r.t.Helper()
	port := freePort(r.t)
	w, err := r.h.StartWorkload("microservices", "--role", "inventory", "--bind", host, "--port", port)
	if err != nil {
		r.t.Fatal(err)
	}
	w.ReleasedWhen = "listening "
	if err := release([]*Workload{w}); err != nil {
		r.t.Fatal(err)
	}
	r.jdk.check(r.t, "inventory", w)
	return w, port
}

// shell starts a traced shell in the rig's namespace that calls the
// server at host (an IPv4 literal) and port.
func (r *javaRig) shell(host, port string) *meshNodeProc {
	r.t.Helper()
	// startGated sets the environment, so the address is in the script.
	cmd := exec.Command("nsenter", r.netns, "--", "bash", "-c",
		"HOST="+host+" PORT="+port+"\n"+apiScript)
	w, err := r.h.startGated("api-shell", cmd, true)
	if err != nil {
		r.t.Fatal(err)
	}
	return &meshNodeProc{Workload: w, t: r.t}
}

// call sends one call through a shell and wants status 200.
func (n *meshNodeProc) call(line string) {
	n.t.Helper()
	n.want(line, "200")
}

// jvmNode wraps a workload for followRig's helpers.
func (r *javaRig) jvmNode(w *Workload) *meshNodeProc { return &meshNodeProc{Workload: w, t: r.t} }

// joined waits until tracer probed the natives of w's JVM: it read its
// ring's hook table.
func (r *javaRig) joined(tracer *process, w *Workload) {
	r.t.Helper()
	if err := tracer.waitStderr(joinedLine(w), attachTimeout); err != nil {
		r.t.Fatal(err)
	}
}

// loaded waits until tracer's late load into w's JVM is done: the JVM
// answered the attach, so the agent's agentmain, which installs the hooks,
// has returned, and tracer read the ring's hook table. The join alone
// comes sooner: the ring exists before agentmain has instrumented the
// HTTP classes, and a request served in between has no http event (the
// first runs of task tq4).
func (r *javaRig) loaded(tracer *process, w *Workload) {
	r.t.Helper()
	r.joined(tracer, w)
	if err := tracer.waitStderr(fmt.Sprintf("agent loaded into pid %d;", w.PID), attachTimeout); err != nil {
		r.t.Fatal(err)
	}
}

// revealInventory starts the inventory on host and a session on a shell
// that calls it; the reservation makes the session follow the JVM, which
// it waits for, and for the agent's load.
func (r *javaRig) revealInventory(host string) (jvm *Workload, sh *meshNodeProc) {
	r.t.Helper()
	jvm, port := r.inventory(host)
	sh = r.shell(host, port)
	r.trace(sh)
	if err := release([]*Workload{sh.Workload}); err != nil {
		r.t.Fatal(err)
	}
	sh.call(reserveCall)
	r.followedOrLoss(r.tracer, r.dir, jvm)
	r.loaded(r.tracer, jvm)
	return jvm, sh
}

// followedOrLoss waits until tracer, writing into dir, follows w. If it
// does not, the tracer is stopped and its summary read: a run that lost
// or skipped records in the kernel may have lost the connection's record
// and skips as unexercised (with that summary); any other fails with it.
// Once in the first five-fold run of task tq4, the inventory was not
// followed within followWait on a loaded host, and the killed tracer left
// no summary to tell why. Task st4 found the cause of such cases: the
// lookup of the shell's curl gave up, with no line, when curl exited
// while the lookup read the namespace through it.
func (r *javaRig) followedOrLoss(tracer *process, dir string, w *Workload) {
	r.t.Helper()
	err := tracer.waitStderr(fmt.Sprintf("following pid %d (hop ", w.PID), followWait)
	if err == nil {
		return
	}
	_ = stopPatternTracer(tracer)
	run := Run{Dir: dir}
	ferr := finishRun(tracer, &run)
	if run.Loss.Any() {
		SkipUnexercised(r.t, os.Stdout, fmt.Sprintf("pid %d was not followed, and the run lost or skipped "+
			"records in the kernel (%s)", w.PID, run.Loss))
	}
	r.t.Fatalf("pid %d was not followed: %v; the stopped tracer: %v\n%s", w.PID, err, ferr, run.Logged)
}

// TestFollowLocalJavaOutbound: a JVM that ran before the session is
// followed when the target calls it, over loopback and over the rig's
// eth0 address: it gets the agent once, and its HTTP request and file
// work after the load are attributed to their Java methods.
func TestFollowLocalJavaOutbound(t *testing.T) {
	forEachJDK(t, func(t *testing.T, jdk followJDK) {
		for name, host := range map[string]string{"loopback": "127.0.0.1", "eth0": rigClientAddr} {
			t.Run(name, func(t *testing.T) {
				r := newJavaRig(t, jdk, "-follow-local")
				jvm, sh := r.revealInventory(host)
				assertRings(t, jvm, 1)
				sh.call(stockCall)
				if err := jvm.proc.wait(runTimeout); err != nil {
					t.Fatal(err)
				}
				sh.exit()
				run := r.endLoose()
				assertAgentOnce(t, run, jvm)
				assertJavaHTTP(t, run, jvm, stockPath, serveMethod)
				assertJavaFile(t, run, jvm, filepath.Join(r.h.Tmp, "inventory.d", "reservation-42.json"),
					retireMethod)
			})
		}
	})
}

// TestFollowLocalJavaInbound: a JVM client that ran before the session is
// followed when it calls the target, http-plain's server (a JVM too): it
// gets the agent once, waits at its gate until the load is done, and its
// file work and the two requests after it are attributed. The server's
// session also has a target that never exits on its own, so the session
// outlives the client's last records.
func TestFollowLocalJavaInbound(t *testing.T) {
	forEachJDK(t, func(t *testing.T, jdk followJDK) {
		r := newJavaRig(t, jdk, "-follow-local")
		h := r.h
		port := freePort(t)
		server, _, err := startPlainServer(h, port)
		if err != nil {
			t.Fatal(err)
		}
		jdk.check(t, "server", server)
		gate := filepath.Join(h.Dir, "follow-gate")
		client, err := h.StartNoDir("http-plain", "--role", "client", "--port", port,
			"--attach-gate", gate, "--dir", h.Tmp)
		if err != nil {
			t.Fatal(err)
		}
		jdk.check(t, "client", client)
		client.ReleasedWhen = awaitingAttach
		keeper := r.local()
		r.trace(r.jvmNode(server), keeper)
		if err := release([]*Workload{client}); err != nil {
			t.Fatal(err)
		}
		r.followedOrLoss(r.tracer, r.dir, client)
		r.loaded(r.tracer, client)
		assertRings(t, client, 1)
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		waitAll(t, client, server)
		keeper.exit()
		run := r.endLoose()
		assertAgentOnce(t, run, client)
		assertJavaFile(t, run, client, filepath.Join(h.Tmp, gatedFile), gatedMethod)
		assertJavaHTTP(t, run, client, echoPath, fetchMethod)
		assertJavaHTTP(t, run, client, missingPath, fetchMethod)
	})
}

// TestFollowLocalJavaOff: with -follow-local=false and -agent, the JVM
// the target calls is not traced and gets no agent: no event, no load, no
// ring and no JEP 451 warning.
func TestFollowLocalJavaOff(t *testing.T) {
	forEachJDK(t, func(t *testing.T, jdk followJDK) {
		r := newJavaRig(t, jdk, "-follow-local=false")
		jvm, port := r.inventory("127.0.0.1")
		sh := r.shell("127.0.0.1", port)
		r.trace(sh)
		if err := release([]*Workload{sh.Workload}); err != nil {
			t.Fatal(err)
		}
		sh.call(reserveCall)
		r.notFollowed(r.jvmNode(jvm))
		assertRings(t, jvm, 0)
		sh.call(stockCall)
		waitAll(t, jvm)
		sh.exit()
		run := r.endLoose()
		if tracedPID(run, jvm.PID) {
			t.Errorf("the JVM %d is in the trace", jvm.PID)
		}
		if agentLoads(run.Logged, jvm) != 0 {
			t.Errorf("the agent was loaded into the JVM:\n%s", run.Logged)
		}
		if !strings.Contains(run.Logged, "not following local peers") {
			t.Errorf("the tracer does not say it is off:\n%s", run.Logged)
		}
		if strings.Contains(jvm.proc.stderr.String(), jep451Warning) {
			t.Errorf("the JVM warned of an agent load:\n%s", jvm.proc.stderr.String())
		}
	})
}

// waitAll waits for each workload to exit cleanly.
func waitAll(t *testing.T, ws ...*Workload) {
	t.Helper()
	for _, w := range ws {
		if err := w.proc.wait(runTimeout); err != nil {
			t.Fatal(err)
		}
	}
}

// agentLoads counts the tracer's lines about a load into w's JVM: "agent
// loaded into pid N" and then ";" or ", but …" (internal/cli attach.go),
// so another pid that only begins with N is not counted.
func agentLoads(logged string, w *Workload) int {
	line := fmt.Sprintf("agent loaded into pid %d", w.PID)
	return strings.Count(logged, line+";") + strings.Count(logged, line+",")
}

// assertAgentOnce: the session followed the JVM once, with one attach
// event, loaded the agent into it once, and the JVM warned once.
func assertAgentOnce(t *testing.T, run Run, jvm *Workload) {
	t.Helper()
	if n := strings.Count(run.Logged, fmt.Sprintf("following pid %d (hop ", jvm.PID)); n != 1 {
		t.Errorf("the session followed the JVM %d %d times, want once:\n%s", jvm.PID, n, run.Logged)
	}
	if n := agentLoads(run.Logged, jvm); n != 1 {
		t.Errorf("the session loaded the agent into the JVM %d %d times, want once:\n%s", jvm.PID, n,
			run.Logged)
	}
	attaches := 0
	for _, e := range run.Trace.Events {
		if int(e.PID) == jvm.PID && e.Event == schema.KindAttach {
			attaches++
		}
	}
	if attaches != 1 {
		t.Errorf("the JVM %d has %d attach events, want 1", jvm.PID, attaches)
	}
	if n := strings.Count(jvm.proc.stderr.String(), jep451Warning); n != 1 {
		t.Errorf("the JVM warned of %d agent loads, want 1:\n%s", n, jvm.proc.stderr.String())
	}
}

// assertRings: the running JVM maps n agent rings (distinct inodes).
func assertRings(t *testing.T, jvm *Workload, n int) {
	t.Helper()
	maps, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", jvm.PID))
	if err != nil {
		t.Fatal(err)
	}
	inodes := map[string]string{}
	for line := range strings.SplitSeq(string(maps), "\n") {
		f := strings.Fields(line)
		if len(f) >= 6 && strings.HasSuffix(f[5], ".ring") {
			inodes[f[3]+" "+f[4]] = f[5]
		}
	}
	if len(inodes) != n {
		t.Errorf("the JVM %d maps %d rings %v, want %d", jvm.PID, len(inodes), inodes, n)
	}
}

// assertJavaHTTP: the run holds one http event of the JVM for path,
// attributed to java with method as its causing method.
func assertJavaHTTP(t *testing.T, run Run, jvm *Workload, path, method string) {
	t.Helper()
	var got []schema.Event
	for _, e := range run.Trace.Events {
		if int(e.PID) == jvm.PID && e.Event == schema.KindHTTP && e.HTTP.Path == path {
			got = append(got, e)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d http events of pid %d for %s, want 1", len(got), jvm.PID, path)
	}
	assertCausedBy(t, run, got[0], method)
}

// assertJavaFile: the run holds events of the JVM naming path (its open
// or unlink), each attributed to java with method as its causing method.
func assertJavaFile(t *testing.T, run Run, jvm *Workload, path, method string) {
	t.Helper()
	n := 0
	for _, e := range run.Trace.Events {
		if int(e.PID) == jvm.PID && e.Args.Path != nil && *e.Args.Path == path {
			n++
			assertCausedBy(t, run, e, method)
		}
	}
	if n == 0 {
		t.Errorf("no event of pid %d names %s", jvm.PID, path)
	}
}

// assertCausedBy: e is attribution java and caused by method.
func assertCausedBy(t *testing.T, run Run, e schema.Event, method string) {
	t.Helper()
	got := normalize.CausingMethod(e, run.Trace.Methods)
	if e.Attribution != schema.AttributionJava || got != method {
		t.Errorf("event seq %d (%s) is attribution %s, caused by %q; want java, %q",
			e.Seq, e.Event, e.Attribution, got, method)
	}
}

// httpPaths lists the paths of the JVM's http events in run.
func httpPaths(run Run, jvm *Workload) []string {
	var out []string
	for _, e := range run.Trace.Events {
		if int(e.PID) == jvm.PID && e.Event == schema.KindHTTP {
			out = append(out, e.HTTP.Path)
		}
	}
	return out
}

// noStock fails if run has the JVM's stock query: another session's.
func noStock(t *testing.T, name string, run Run, jvm *Workload) {
	t.Helper()
	if slices.Contains(httpPaths(run, jvm), stockPath) {
		t.Errorf("%s has the stock query too: %v", name, httpPaths(run, jvm))
	}
}
