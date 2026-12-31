package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/javaattach"
)

// agentLoader live-loads the Java agent into one JVM (decision #2's
// live-attach path, task ge4); javaattach.Attacher implements it.
type agentLoader interface {
	Load(ctx context.Context, r javaattach.Request) error
}

var _ agentLoader = javaattach.Attacher{}

// newAgentLoader returns the host's attacher. A variable like
// processAlive, so the session's tests load into no real JVM.
var newAgentLoader = func() agentLoader { return javaattach.New() }

// attachConfig is a validated `iormesh attach` command line.
type attachConfig struct {
	pid uint32
	// agent and spool are absolute: the JVM resolves them, from its own
	// working directory.
	agent   string
	spool   string
	timeout time.Duration
}

// attachCommand is `iormesh attach`: it loads the agent into one running
// JVM, writing its ring into the spool of a `run -spool` already tracing
// it. Unlike `run -agent`, it attaches whenever the user (or a test) says
// so — the I/O the JVM did before stays unattributed.
func attachCommand(args []string, stderr io.Writer) error {
	cfg, err := parseAttachFlags(args, stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()
	// attach stages nothing: its spool belongs to a separate `run`, which
	// would never read a stage made here. A JVM in another mount namespace
	// must see both paths as they are; `run -agent` stages them instead.
	t := agentTarget{jar: cfg.agent, spool: cfg.spool}
	if sameMountNS(cfg.pid) {
		t.ringDir = cfg.spool
		if err := checkReach([]uint32{cfg.pid}, cfg.agent, cfg.spool); err != nil {
			return err
		}
	}
	note, err := loadAgent(ctx, newAgentLoader(), cfg.pid, t)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stderr, "iormesh: %s\n", note)
	return nil
}

// parseAttachFlags parses and validates `attach`'s arguments. Every error
// wraps errUsage. The spool must exist already: run creates it with its
// mode and owner, and an agent writing elsewhere would be read by no one.
func parseAttachFlags(args []string, stderr io.Writer) (attachConfig, error) {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pid := fs.Uint("pid", 0, "the running JVM to load the agent into")
	agent := fs.String("agent", "", "path of iormesh-agent.jar")
	spool := fs.String("spool", "", "the -spool directory of the run tracing the JVM")
	timeout := fs.Duration("timeout", javaattach.DefaultTimeout, "give up on the attach after this long")
	if err := parseArgs(fs, args); err != nil {
		return attachConfig{}, err
	}
	if fs.NArg() != 0 {
		return attachConfig{}, fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	if *pid == 0 || *pid > math.MaxUint32 || !processAlive(uint32(*pid), 0) {
		return attachConfig{}, fmt.Errorf("%w: -pid %d: no such process", errUsage, *pid)
	}
	if *timeout <= 0 {
		return attachConfig{}, fmt.Errorf("%w: -timeout %v: must be positive", errUsage, *timeout)
	}
	cfg := attachConfig{pid: uint32(*pid), timeout: *timeout}
	var err error
	if cfg.agent, cfg.spool, err = agentPaths(*agent, *spool); err != nil {
		return attachConfig{}, err
	}
	if st, err := os.Stat(cfg.spool); err != nil || !st.IsDir() {
		return attachConfig{}, fmt.Errorf("%w: -spool %s: not a directory (`iormesh run -spool` creates it)",
			errUsage, cfg.spool)
	}
	return cfg, nil
}

// agentPaths makes the agent jar and the spool absolute and checks what
// the agent's option syntax can carry: its options are comma-separated,
// so a spool path with a comma would be cut.
func agentPaths(agent, spool string) (string, string, error) {
	if agent == "" || spool == "" {
		return "", "", fmt.Errorf("%w: -agent needs -spool, and both a path", errUsage)
	}
	absAgent, err := trustedAgent(agent)
	if err != nil {
		return "", "", fmt.Errorf("%w: -agent %s: %v", errUsage, agent, err)
	}
	absSpool, err := filepath.Abs(spool)
	if err != nil {
		return "", "", fmt.Errorf("%w: -spool: %v", errUsage, err)
	}
	if strings.Contains(absSpool, ",") {
		return "", "", fmt.Errorf("%w: -spool %s: the agent's options cannot carry a comma", errUsage, absSpool)
	}
	return absAgent, absSpool, nil
}

// trustedAgent resolves the agent jar to its real absolute path and
// checks that nobody but root and the caller can change what it is: the
// tracer, root, loads it into JVMs of every user, root's own included,
// so a jar another user could rewrite or swap would run their code in
// those JVMs. The jar and every directory above it must be owned by root
// or the caller and not writable by group or others — a directory with
// the sticky bit (/tmp) excepted, since nobody else may rename or remove
// the caller's entry there. A home of its own may lie in the sudo caller's
// directory, so that user may own the home and the directories above it
// (tracerHome.userMayOwn), not lib/ or the jar. The resolved path is what
// the JVM gets, so a symlink cannot be re-pointed after the check.
func trustedAgent(agent string) (string, error) {
	abs, err := filepath.Abs(agent)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(resolved); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("not a file")
	}
	euid := uint32(os.Geteuid())
	for p := resolved; ; p = filepath.Dir(p) {
		var st unix.Stat_t
		if err := unix.Lstat(p, &st); err != nil {
			return "", err
		}
		if st.Uid != 0 && st.Uid != euid && !home.userMayOwn(p, st.Uid) {
			return "", fmt.Errorf("%s belongs to uid %d, neither root nor the caller", p, st.Uid)
		}
		sticky := st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Mode&unix.S_ISVTX != 0
		if st.Mode&0o022 != 0 && !sticky {
			return "", fmt.Errorf("%s is writable by group or others", p)
		}
		if p == "/" {
			return resolved, nil
		}
	}
}

// loadAgent loads the agent into pid with t's jar and spool and returns
// the line to report. The JVM confirms only that agentmain returned; the
// agent reports its own failures (an unsupported JDK, an unwritable
// spool) on the JVM's stderr and installs nothing, so the ring's
// appearance is checked too, in t.ringDir — the tracer's spool, or a
// stage's held descriptor; with no ringDir (attach into another mount
// namespace) it cannot be, which the line says, naming the ways that can.
// The ring is named by the pid as the JVM sees it, the tracer's own
// number in the shared PID namespace (staging refuses any other).
func loadAgent(ctx context.Context, l agentLoader, pid uint32, t agentTarget) (string, error) {
	err := l.Load(ctx, javaattach.Request{PID: pid, Jar: t.jar, Options: "spool=" + t.spool})
	if err != nil {
		return "", err
	}
	name := strconv.FormatUint(uint64(pid), 10) + ".ring"
	if t.ringDir == "" {
		return fmt.Sprintf("agent loaded into pid %d, but its ring could not be verified: the JVM is in "+
			"another mount namespace and resolves %s there (`run -agent` stages the jar and spool "+
			"inside its root; or start it with -javaagent)", pid, t.spool), nil
	}
	// A regular file only: the spool is writable by every target user,
	// and a symlink planted as the ring must not count (nor be followed)
	// — Dir rejects it at its scan anyway. The agent names its ring
	// <pid>.<hex>.ring when another user holds <pid>.ring (task 9j4), so
	// either name counts.
	// No ring there: either the JVM had the agent already, which keeps its
	// first load's spool — its ring is looked for among the JVM's mappings
	// (decision #58) — or the agent gave up.
	if !agentspool.HasRing(t.ringDir, uint64(pid)) {
		return fmt.Sprintf("agent loaded into pid %d, but it wrote no ring %s: either the JVM had the agent "+
			"already, with another spool, whose ring is looked for among its mappings, or no Java "+
			"attribution (its reason, iormesh-agent: …, is on the JVM's stderr)", pid,
			filepath.Join(t.spool, name)), nil
	}
	// JEP 451: the JVM itself prints the warning, on its own stderr.
	return fmt.Sprintf("agent loaded into pid %d; its I/O before now stays unattributed, and unless "+
		"it runs with -XX:+EnableDynamicAgentLoading the JVM printed JEP 451's warning on its stderr",
		pid), nil
}

// sameMountNS reports whether pid shares the tracer's mount namespace —
// whether the tracer's paths mean the same to it — or needs a stage
// inside its root (stage.go). A variable so tests need no real process;
// an unreadable namespace link counts as not shared.
var sameMountNS = func(pid uint32) bool {
	self, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		return false
	}
	other, err := os.Readlink(filepath.Join("/proc", strconv.FormatUint(uint64(pid), 10), "ns", "mnt"))
	return err == nil && other == self
}

// startJava readies the Java join before the ready file promises the
// tracer is live: the rings of JVMs already running get their natives
// probed (the Java mark, task td4), and with -agent the JVMs the session
// starts with get the agent loaded first (task ge4). With -agent the
// late attacher starts first too: a JVM that execs while the start-time
// loads run is tried by it (task lh4), and it reuses their stages — but
// not one of the JVMs those loads hold until its own load is done (tasks
// 7l4, 9l4).
// Without -spool it does nothing.
func (s *session) startJava(ctx context.Context, cfg runConfig, stderr io.Writer) error {
	if cfg.agent == "" {
		return s.java.poll()
	}
	s.late = newLateAttacher(ctx, cfg.agent, cfg.spool)
	if cfg.identity != "" {
		s.late.l = identityLoader{s.late.l, cfg.identity}
	}
	return s.attachAgents(ctx, cfg.agent, cfg.spool, stderr)
}

// stopLate ends the late attaches (lateAttacher.stop): their lines go to
// the session's log, their stages to the Java join, which removes them.
// run calls it before finish closes the join.
func (s *session) stopLate() {
	s.late.stop(s.java, s.log)
}

// attachAgents is `run -agent`: it loads the agent into each JVM the
// session starts with, while the main goroutine keeps handling records —
// a load takes S1's ≈150 ms or more, the JVM's own class loading is
// traced meanwhile, and a stalled reader would lose records — then reads
// the new rings, so their natives are probed before the ready file says
// the tracer is live. A JVM in another mount namespace gets the jar and
// a spool staged inside its root (decision #14), which the Java join
// reads beside -spool and removes when the session ends. A process that
// is no JVM, refuses the load or has no root to stage in is reported and
// traced on without Java attribution: decision #2 reports a refusal
// instead of retrying. However the loop ends — loads done, a signal, a
// failed record or a closed stream — the stages made so far reach the
// join, so the session removes them from the JVMs' roots (task ri4).
func (s *session) attachAgents(ctx context.Context, agent, spool string, stderr io.Writer) error {
	pids := make([]uint32, 0, len(s.live))
	for pid := range s.live {
		pids = append(pids, pid)
	}
	slices.Sort(pids)
	if err := checkReach(pids, agent, spool); err != nil {
		return err
	}
	// The late attacher runs already: it leaves each of these pids to the
	// loads below until that pid's own load is done (tasks 7l4, 9l4).
	s.late.hold(pids)
	// The loads run on their own ctx, so the loop can cancel them when it
	// gives up on an error, not only when the session's ctx ends.
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan agentLoads, 1)
	var loader agentLoader
	if s.late != nil {
		loader = s.late.l
	} else {
		loader = newAgentLoader()
	}
	go func() { done <- loadAgents(lctx, loader, pids, agent, spool, s.late.loaded) }()
	for {
		select {
		case batch, ok := <-s.tr.Records():
			if !ok {
				s.abandonLoads(cancel, done)
				return errors.New("record stream closed unexpectedly")
			}
			if err := s.handleAll(batch); err != nil {
				s.abandonLoads(cancel, done)
				return err
			}
		case r := <-done:
			for _, l := range r.lines {
				_, _ = fmt.Fprintf(stderr, "iormesh: %s\n", l)
			}
			// The late attacher got the stages and the pids as each load
			// ended (lateAttacher.loaded).
			s.java.addStages(r.stages)
			// A JVM that had the agent already keeps its first spool: its
			// ring is looked for again now (decision #58).
			for _, pid := range pids {
				s.java.lookFor(pid, s.live[pid])
			}
			return s.java.poll()
		case <-ctx.Done():
			// A signal during the loads. nil, not ctx.Err(): traceLoop
			// sees the done ctx and ends the trace as stop, which an
			// error would turn into error.
			s.abandonLoads(cancel, done)
			return nil
		}
	}
}

// abandonLoads stops the loads attachAgents gave up on and hands their
// stages to the join, which removes them when the session ends. The
// loads end on the cancelled ctx, and loadAgents stages nothing more
// once it is done, so the wait is short; it is needed for the stages
// already made — and one still being made — which would otherwise stay
// in the JVMs' roots. Their lines are dropped: the session is ending,
// and so are the claims on the pids not released yet, which hand
// nothing to the late attacher (lateAttacher.releaseAll); nor does the
// load cut short by the cancel (loadAgents).
func (s *session) abandonLoads(cancel context.CancelFunc, done <-chan agentLoads) {
	cancel()
	s.java.addStages((<-done).stages)
	s.late.releaseAll()
}

// agentLoads is what loadAgents did: one line per pid, and the stages it
// made inside JVMs' roots (decision #14), for the session to read and
// remove.
type agentLoads struct {
	lines  []string
	stages []agentStage
}

// loadedFunc is told, as each pid's start-time load ends, the stages
// made since the last call and whether the load failed before any
// SIGQUIT could be sent (retry), so the late attacher may try that pid
// if it exec'd meanwhile (lateAttacher.loaded). It may be nil.
type loadedFunc func(pid uint32, retry bool, fresh []agentStage)

// loadAgents loads the agent into each pid in turn, each attach bounded
// by javaattach.DefaultTimeout, with the tracer's jar and spool or, for a
// JVM in another mount namespace, a stage inside its root. It runs beside
// the record loop, so it reports instead of writing stderr, and stops
// once ctx is done. Each pid's end goes to loaded at once, not when every
// load is done: a JVM loaded early that execs a new JVM while a later
// pid's load still runs gets the late attach in its new image (task
// 9l4). A load ending after ctx is done (the session gave the loads up)
// is never a retry.
func loadAgents(ctx context.Context, l agentLoader, pids []uint32, agent, spool string,
	loaded loadedFunc) agentLoads {
	var lines []string
	st := newAgentStages(agent)
	shared := 0 // st.all[:shared] went to loaded already
	for _, pid := range pids {
		if ctx.Err() != nil {
			break
		}
		note, err := loadOne(ctx, l, st, pid, spool)
		if loaded != nil {
			retry := (errors.Is(err, javaattach.ErrNotJVM) || javaattach.NotYet(err)) &&
				ctx.Err() == nil
			loaded(pid, retry, st.all[shared:])
			shared = len(st.all)
		}
		switch {
		case errors.Is(err, javaattach.ErrNotJVM):
			note = fmt.Sprintf("pid %d is not a JVM, no agent loaded", pid)
		case err != nil:
			note = loadRefusal(pid, err)
		}
		lines = append(lines, note)
	}
	return agentLoads{lines: lines, stages: st.all}
}

// loadRefusal is the line naming a load that failed with err. A JVM that
// closed the attach socket without a reply and is gone by now exited
// during the load: some of its events, from before the exit, may well
// carry Java attribution, so the line says what happened instead of
// claiming there is none. Any other failure is a refusal that leaves the
// JVM without the agent.
func loadRefusal(pid uint32, err error) string {
	switch {
	case errors.Is(err, javaattach.ErrNoReply) && !processAlive(pid, 0):
		return fmt.Sprintf("pid %d: its JVM exited while the agent was loading "+
			"(its events from before the exit may still carry Java attribution)", pid)
	case stagingFailed(err):
		return fmt.Sprintf("no Java attribution for pid %d: %v (start it with -javaagent instead)", pid, err)
	}
	return fmt.Sprintf("no Java attribution for pid %d: %v", pid, err)
}

// loadOne stages (if pid needs it) and loads the agent into one JVM.
func loadOne(ctx context.Context, l agentLoader, st *agentStages, pid uint32, spool string) (string, error) {
	t, err := st.target(pid, spool)
	if err != nil {
		return "", err
	}
	actx, cancel := context.WithTimeout(ctx, javaattach.DefaultTimeout)
	defer cancel()
	return loadAgent(actx, l, pid, t)
}
