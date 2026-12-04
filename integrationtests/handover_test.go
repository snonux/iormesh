package integrationtests

// The hand-over of a followed JVM's ring (decision #58, task rq4) end to
// end. A following session X traces a shell in the rig's private network
// namespace; the shell's curl calls http-plain's server there, a JVM the
// test started without an agent, so X follows the JVM and loads the agent
// into it, with X's spool. A second session Y, with -pid of the JVM, its
// own spool and -agent, then gets the JVM's ring: X hands it over, Y finds
// it among the JVM's mappings and reads it. When Y ends, X takes it back.
// The test measures the window: from Y's ready file to Y reading the ring.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// handoverWindowMax bounds the measured window: one tick of X (200 ms)
// and one poll of Y (200 ms) by decision #58, with room for a loaded host.
const handoverWindowMax = 3 * time.Second

// resyncWait is more than the agent's one resync a second plus its
// watermark tick (10 ms). A fixed wait, as no signal of the resync
// exists (see its use).
const resyncWait = 1500 * time.Millisecond

// curlScript is the traced shell: the gate protocol (its pid, then the
// startup file), then one curl per stdin line (hello, echo or missing),
// answering "ok" and the status.
const curlScript = `echo $$
while [ ! -e "$IORMESH_WORKLOAD_STARTUP_FILE" ]; do sleep 0.05; done
while read p; do
  case "$p" in
  echo) code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -X POST --data 'ping!' "$URL/plain/echo") ;;
  *) code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$URL/plain/$p") ;;
  esac
  echo "ok $code"
done`

// handoverRun is what TestFollowLocalHandover measured and the two traces.
type handoverRun struct {
	follower, target Run
	// handed is from Y's ready file to X's hand-over line, window to Y
	// reading the ring.
	handed, window time.Duration
	jvm            int
}

// TestFollowLocalHandover (decision #58): X follows the JVM and reads its
// ring; Y targets the JVM and gets the ring within the window; Y's echo
// request is Y's, attributed to Java; after Y ended, X reads the ring again
// and the last request is X's. Each session names each move once.
func TestFollowLocalHandover(t *testing.T) {
	r := handover(t)
	t.Logf("window: hand-over %v, ring read by the target's session %v after it was ready", r.handed, r.window)
	if r.window > handoverWindowMax {
		t.Errorf("the window was %v, want at most %v", r.window, handoverWindowMax)
	}
	assertPaths(t, "target's session", r.target, echoPath)
	assertPaths(t, "follower", r.follower, missingPath)
	for line, n := range map[string]int{
		fmt.Sprintf("java ring of pid %d handed over", r.jvm): 1,
		fmt.Sprintf("java ring of pid %d read again", r.jvm):  1,
	} {
		if got := strings.Count(r.follower.Logged, line); got != n {
			t.Errorf("the follower said %q %d times, want %d:\n%s", line, got, n, r.follower.Logged)
		}
	}
	if !strings.Contains(r.follower.Logged, ", handed over ") {
		t.Errorf("the follower's summary does not count the handed-over events:\n%s", r.follower.Logged)
	}
}

// handover runs TestFollowLocalHandover's choreography once: X follows
// the JVM and reads its ring (followJVM), Y takes it, and X gets it back.
func handover(t *testing.T) handoverRun {
	t.Helper()
	f, server, shell := followJVM(t)
	r := handoverRun{jvm: server.PID}
	y, yDir := f.targetSession(server)
	ready := time.Now()
	if err := f.tracer.waitStderr(fmt.Sprintf("java ring of pid %d handed over", server.PID), attachTimeout); err != nil {
		t.Fatal(err)
	}
	r.handed = time.Since(ready)
	if err := y.waitStderr(joinedLine(server), attachTimeout); err != nil {
		t.Fatal(err)
	}
	r.window = time.Since(ready)
	shell.want("echo", "200")
	if err := stopPatternTracer(y); err != nil {
		t.Fatal(err)
	}
	r.target = Run{Dir: yDir}
	if err := finishRun(y, &r.target); err != nil {
		t.Fatal(err)
	}
	if err := f.tracer.waitStderr(fmt.Sprintf("java ring of pid %d read again", server.PID), attachTimeout); err != nil {
		t.Fatal(err)
	}
	// A new reader gets the agent's dictionary again, but at most once a
	// second (java-attach/sessions.md), and Y's resync was less than a
	// second ago: a request served before X's resync has stacks X never
	// saw. Nothing says when the resync is done: the joined line is
	// printed once, at X's first probe, not after a retake, and no other
	// line or record marks a resent dictionary. So the test waits.
	time.Sleep(resyncWait)
	shell.want("missing", "404")
	if err := server.proc.wait(runTimeout); err != nil {
		t.Fatal(err)
	}
	shell.exit()
	r.follower = f.endLoose()
	return r
}

// followJVM starts http-plain's server in the rig's namespace without an
// agent, and X, with -follow-local and -agent (spool X), on the traced
// shell; the shell's first call makes X follow the JVM, load the agent
// into it and read its ring.
func followJVM(t *testing.T) (*followRig, *Workload, *meshNodeProc) {
	t.Helper()
	f := newFollowRig(t, "-follow-local")
	h := f.h
	netns := "--net=" + filepath.Join(netnsDir, f.rig.client)
	port := freePort(t)
	h.JVMWrap = []string{"nsenter", netns, "--"}
	server, _, err := startPlainServer(h, port)
	if err != nil {
		t.Fatal(err)
	}
	shell := f.curlShell(netns, port)
	h.AttachAgent, h.AgentAtStart, h.Spool = trustedAgentJar(t), true, filepath.Join(h.Dir, "spool-x")
	f.trace(shell)
	if err := release([]*Workload{shell.Workload}); err != nil {
		t.Fatal(err)
	}
	shell.want("hello", "200")
	f.followed(&meshNodeProc{Workload: server, t: t})
	if err := f.tracer.waitStderr(joinedLine(server), attachTimeout); err != nil {
		t.Fatal(err)
	}
	return f, server, shell
}

// curlShell starts the traced shell in netns, calling the server on port.
func (f *followRig) curlShell(netns, port string) *meshNodeProc {
	f.t.Helper()
	// startGated sets the environment, so the URL is in the script.
	script := "URL=http://127.0.0.1:" + port + "\n" + curlScript
	cmd := exec.Command("nsenter", netns, "--", "sh", "-c", script)
	w, err := f.h.startGated("curl-shell", cmd, true)
	if err != nil {
		f.t.Fatal(err)
	}
	return &meshNodeProc{Workload: w, t: f.t}
}

// want sends one request through the shell and checks its status.
func (n *meshNodeProc) want(path, status string) {
	n.t.Helper()
	if got := n.do(path); got != status {
		n.t.Fatalf("%s: status %s, want %s", path, got, status)
	}
}

// targetSession starts Y: -pid of the JVM, its own spool, -agent, no
// following.
func (f *followRig) targetSession(server *Workload) (*process, string) {
	f.t.Helper()
	h := f.h
	args, spool := h.TracerArgs, h.Spool
	h.TracerArgs, h.Spool = nil, filepath.Join(h.Dir, "spool-y")
	defer func() { h.TracerArgs, h.Spool = args, spool }()
	h.runs++
	dir := filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
	tr, err := h.startTracer([]*Workload{server}, dir)
	if err != nil {
		f.t.Fatal(err)
	}
	return tr, dir
}

// endLoose waits for the follower, whose targets have exited, and reads
// its trace, judged on kernel loss only.
func (f *followRig) endLoose() Run {
	f.t.Helper()
	run := Run{Dir: f.dir}
	if err := finishRun(f.tracer, &run); err != nil {
		f.t.Fatal(err)
	}
	if run.Loss.Any() {
		SkipUnexercised(f.t, os.Stdout, "the run lost or skipped records in the kernel ("+run.Loss.String()+")")
	}
	return run
}
