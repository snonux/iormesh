package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// startTick is the resolution of /proc's start times, which are rounded
// down to it (target.Stat.StartNS).
const startTick = uint64(10 * time.Millisecond)

// cloneThread is CLONE_THREAD: a task_newtask record with it is a new
// thread, not a new process.
const cloneThread = 0x00010000

// session ties one run's tracer and correlator to its target spec
// (docs/implementation.md M2 steps 1–3). It judges a pattern session's
// execs, links every match to the session's app node, keeps the set of
// live targets that decides when a PID or port session is over, and
// follows a port session's port to a restarted owner (portfollow.go).
type session struct {
	tr   tracer
	c    *correlate.Correlator
	spec target.Spec
	// pattern is a pattern session's target pattern, "" otherwise: only
	// a pattern names an app (schema.AppNodeID) that outlives its
	// processes.
	pattern string
	// match is the pattern compiled once; every exec on the host asks it.
	match target.Matcher
	// selfExe is the tracer's executable: another iormesh session's
	// command line names its pattern, but it is never a target.
	selfExe string
	// live maps each traced process to its start time (its incarnation),
	// so a PID the kernel reuses is not taken for the target that exited.
	// 0 means unknown: /proc could not be read, and over() does not take
	// whatever runs under that PID now for the target.
	live map[uint32]uint64
	// java is the -spool run's join, polled on the loop's ticker (nil
	// without -spool).
	java *javaOutput
	// seg is the -trace-dir run's segment writer, ticked on the loop's
	// ticker (nil without -trace-dir).
	seg *segOutput
	// follow is a -listen-port session's wait for a restarted owner
	// (decision #23, task mh4); nil for a PID or pattern session.
	follow *portFollow
	// local follows the targets' local peers (decision #45); nil when
	// the session does not. isSelf reports whether a process is this
	// session or another tracer, a field for tests.
	local  *localFollow
	isSelf func(pid uint32) bool
	// late loads the agent into JVMs that appear while a -agent session
	// runs (lateattach.go, task lh4); nil without -agent.
	late *lateAttacher
	// log is where the session reports what it decides on its own (a
	// followed or refused port owner, a late attach): run's stderr,
	// io.Discard in tests.
	log io.Writer
	// swept is when the last sweep ran, withdrawn how many words the
	// sweeps withdrew, sweepFailed whether a failure was named (run.go,
	// sweep).
	swept       time.Time
	withdrawn   uint64
	sweepFailed bool
	// refused counts the refusal records (#51): processes that started
	// after their entry's bound. The kernel's own count (Activations) also
	// has those whose record a full ring lost. young counts the followed
	// processes raised to targets for an unknown creator, noStart holds
	// the pids of running processes not taken on for want of exact starts,
	// and passFailed says a failed activation pass was named
	// (activation.go).
	refused, young uint64
	noStart        map[uint32]bool
	passFailed     bool
	// unmoved counts the targets' descendants the kernel did not take into
	// target_map (decision #52, promote.go).
	unmoved uint64
	// unsure holds, by pid, the start of a process whose target entry was
	// refused, until its pid's next record says whether its followed entry
	// activated (refusedLive).
	unsure map[uint32]uint64
	// draining says the session's drain has begun (decision #53), after
	// which no pattern verdict takes a process on (judgeExec), no matching
	// exec makes a followed process a target (execTraced), and no record
	// moves one to target_map (promoteDue).
	draining bool
	// bounds are the bounds of take-ons whose attach has not been made yet
	// (boundOf). taken keeps, by pid, the bound of the session's last
	// take-on of the pid, until that process's exit, so that a refusal of
	// an earlier word does not drop it (refusedLive).
	bounds, taken map[uint32]uint64
	// seeds is the seeding of the sockets of the processes taken on, once
	// per round of the trace loop and beside it (seeding.go, decision #54).
	seeds *seeding
	// marks counts the marks asked for and come (askMark); check is the
	// end check before a PID or port session ends, and lost what it and the
	// activation records found of targets the session did not see
	// (endcheck.go, decision #57).
	marks markCounts
	check endCheck
	lost  lostTargets
}

func newSession(tr tracer, c *correlate.Correlator, cfg runConfig) *session {
	s := &session{tr: tr, c: c, spec: cfg.spec, live: map[uint32]uint64{}, log: io.Discard,
		local: newLocalFollow(cfg), bounds: map[uint32]uint64{}, taken: map[uint32]uint64{},
		noStart: map[uint32]bool{}, unsure: map[uint32]uint64{}, seeds: newSeeding()}
	s.isSelf = s.tracerProcess
	if s.local != nil || cfg.spec.Mode() == target.ModePattern {
		s.selfExe = target.HostProcFS().Exe(uint32(os.Getpid()))
	}
	if cfg.spec.Mode() == target.ModeListenPort {
		s.follow = newPortFollow(cfg)
	}
	if cfg.spec.Mode() == target.ModePattern {
		s.pattern = cfg.spec.Pattern
		// The spec was validated, so the pattern compiles.
		s.match, _ = cfg.spec.Matcher()
	}
	return s
}

// start registers the targets the tracer was opened with (pids, already
// in target_map) and, for a pattern, every process that matches already.
// Each target's identity is read now and seeded into the correlator,
// which handles the target's first record only later: by then the target
// may have exited and its PID been reused, and /proc would name the new
// process. The identity includes the command line and executable
// (attachIdentity): a target already running has no exec event to carry
// them. A pattern scan runs after the probes attached, so a process
// exec'ing meanwhile is seen by the scan, by its exec record, or by both
// — adopt takes it once. A port session also remembers its owners'
// keys, by which it recognises them after a restart (portFollow). Last,
// the targets' already open TCP sockets are seeded (decision #35): start
// asks for that seeding itself, as nothing has asked for one before it,
// and waits for it, so it comes before the ready file, as it did before
// decision #54.
//
// The Java join learns when the session began to trace each process it
// takes on (javaOutput.tracedFrom, task yr4) before the process's attach
// event, with which the join reads its agent's ring: for the targets the
// tracer was opened with, the moment it had attached its programs.
//
// A start target the tracer did not take on had exited during the load
// (bpf.Tracer.StartTarget, decision #51): whatever has its pid now is
// another process, which nothing traces, so it is no target here either.
func (s *session) start(pids []uint32) error {
	if s.follow != nil {
		s.follow.remember(pids)
	}
	for _, pid := range pids {
		if !s.tr.StartTarget(pid) {
			continue
		}
		id := attachIdentity(pid)
		s.live[pid] = id.StartNS
		// A target already gone has nothing to seed: an empty identity
		// would only add a pid@0 process node with no events.
		if id.StartNS == 0 {
			continue
		}
		s.java.tracedFrom(pid, id.StartNS, s.tr.TracingFrom())
		if err := s.c.Seed(pid, id); err != nil {
			return err
		}
		if err := s.setTarget(pid, id.StartNS); err != nil {
			return err
		}
	}
	if s.pattern != "" {
		found, err := s.spec.Resolve(target.HostProcFS(), uint32(os.Getpid()))
		if err != nil {
			return fmt.Errorf("scan for %q: %w", s.spec.Pattern, err)
		}
		for _, pid := range found {
			if err := s.adoptRunning(pid); err != nil {
				return err
			}
		}
	}
	// The tracer registers the TCP sockets the targets already hold and
	// reports each in an initial snapshot (decision #35, task cm4): a
	// connection opened before the session (a keep-alive client, a pool)
	// otherwise names no connection until it reconnects. Running processes
	// taken on later ask for the same (traceHolder, takePeers); sockets
	// seeded or registered before are left alone.
	s.askSeeding()
	s.flushSeeding()
	return nil
}

// adoptRunning traces a process the start scan found (addRunning). Its
// earlier syscalls precede the session, so they are no attach gap. Its
// exec precedes the session too, so its attach carries its command line
// (attachIdentity).
func (s *session) adoptRunning(pid uint32) error {
	id := attachIdentity(pid)
	if id.StartNS == 0 {
		return nil // gone already
	}
	added, err := s.addRunning(pid, id.StartNS)
	if err != nil || !added {
		return err
	}
	return s.adopt(pid, id, 0)
}

// addRunning takes a running process, started at start, on as a target
// and reports whether it did (decision #51): the tracer pins it with a
// pidfd, checks that it is still that incarnation (processAlive), takes a
// bound, checks the pidfd again and only then writes its word, which the
// process activates at its next event. Nothing is undone after a failed
// take-on: a removal by pid could take the entry of the pid's next
// process, or of this one while only its leader thread had exited. A
// process taken on is traced from its activation, after this, so the
// clock is read now (no record of its JVM from before passes, task yr4);
// every caller seeds it only after this, so the Java join learns that
// moment first.
//
// The bound is kept for the attach that follows (takeOn, adopt), which
// hands it to the correlator: the activation record that settles it is
// where the correlator switches the pid (decision #51).
func (s *session) addRunning(pid uint32, start uint64) (bool, error) {
	bound, a, err := s.tr.TakeOn(pid, types.ClassTarget, func() bool { return processAlive(pid, start) })
	if err != nil || !a.Taken() {
		return false, err
	}
	s.bounds[pid], s.taken[pid] = bound, bound
	s.java.tracedFrom(pid, start, monoNow())
	return true, nil
}

// boundOf returns and forgets the bound of pid's take-on (addRunning,
// followPeer), 0 if there was none.
func (s *session) boundOf(pid uint32) uint64 {
	b := s.bounds[pid]
	delete(s.bounds, pid)
	return b
}

// handleAll handles one batch of records in order; the first error stops
// it (the trace ends there, so the rest is never needed). The session is
// the records' last consumer — neither it nor the correlator keeps a
// record's pointer — so the batch then goes back to the tracer, which
// returns the records to their decoders' pools (bpf.Tracer.Release;
// decision #25's budget).
func (s *session) handleAll(batch []any) error {
	defer s.tr.Release(batch)
	for _, rec := range batch {
		if err := s.handle(rec); err != nil {
			return err
		}
	}
	return nil
}

// handle routes one record: exec reports to the pattern judge, process
// lifecycle records to the live set and then, like everything else, to
// the correlator. A traced process's exec (a target's, a child's) may
// start a JVM, which -agent's late attach then tries (task lh4). A record
// that settles a refused process's drop does so first (refusalSettled).
func (s *session) handle(rec any) error {
	if len(s.unsure) > 0 {
		s.refusalSettled(rec)
	}
	switch r := rec.(type) {
	case *types.ExecArgvEvent:
		return s.exec(r)
	case *types.TaskNewtaskEvent:
		if done, err := s.fork(r); done || err != nil {
			return err
		}
	case *types.TcpStateEvent:
		if err := s.connection(r); err != nil {
			return err
		}
	case *types.SockAddrEvent:
		s.datagram(r) // a UDP flow's peer (decision #56)
	case *types.ProcessExitEvent:
		if !s.exit(r) {
			return nil
		}
	case *types.ActivationEvent:
		if r.EventType == types.REFUSAL_EVENT {
			s.refusal(r)
			return nil
		}
	case bpf.DrainMark:
		s.markCame()
		return nil
	case *types.JavaMarkEvent:
		// The Java join's, not the correlator's: it pairs the mark with
		// the event the correlator makes of the enter that follows.
		s.java.mark(r)
		return nil
	}
	if err := s.c.Handle(rec); err != nil {
		return err
	}
	return s.handled(rec)
}

// exec handles an exec record: a traced process's argv goes to the
// correlator (and may make it a target, or start a JVM for the late
// attach), an untraced one's to the pattern judge.
func (s *session) exec(r *types.ExecArgvEvent) error {
	if r.EventType != types.PROCESS_ARGV_EVENT {
		return s.judgeExec(r)
	}
	argv, cut := execArgv(r)
	promoted, err := s.execTraced(r, argv)
	if err != nil {
		return err
	}
	s.lateExec(r.Pid, r.Time)
	info := execInfo(r, argv, cut)
	if promoted {
		// The match that made it a target links it to the app (#52).
		info.Pattern = s.pattern
	}
	return s.c.Exec(info)
}

// fork handles a fork record's part in the session: a new process (not a
// thread, not out of scope) joins the live set, unless it is an untraced
// creator's child, whose record then goes no further (done).
func (s *session) fork(r *types.TaskNewtaskEvent) (done bool, err error) {
	if r.CloneFlags&cloneThread != 0 || r.ChildOutOfScope() {
		return false, nil
	}
	start := childStart(r)
	if s.untracedChild(r, start) {
		return true, nil
	}
	return false, s.forked(r, start)
}

// exit handles a group-dead exit record's part in the session and reports
// whether the correlator gets it: not an earlier process's exit that only
// the clock ticks found, which the correlator would take for the live
// one's.
func (s *session) exit(r *types.ProcessExitEvent) bool {
	if r.GroupDead == 0 {
		return true
	}
	s.java.exited(r.Pid, r.Time)
	earlier, byStamp := s.earlierExit(r)
	s.exitRecord(r.Pid, r.Time, earlier)
	if earlier && !byStamp {
		return false
	}
	if !earlier {
		// A take-on's bound no longer matters: a later process of the
		// pid started after it (refusedLive), so this only frees it.
		delete(s.live, r.Pid)
		delete(s.taken, r.Pid)
	}
	return true
}

// handled is what the session does once the correlator has a record: a
// fork record it holds back gets the activation pass that bounds the hold,
// and an activation record may raise a followed process (decision #51).
func (s *session) handled(rec any) error {
	switch r := rec.(type) {
	case *types.TaskNewtaskEvent:
		if s.c.Holds(r.Pid) {
			s.passFor(r.Pid)
		}
	case *types.ActivationEvent:
		return s.activated(r)
	}
	return nil
}

// earlierExit reports whether r is the exit of another process of its pid
// than the one the session traces: an earlier one, as the session found a
// process running and took it on (a port's new owner, a followed peer)
// before this record was handled. Then neither the live set nor the
// correlator may take it for that process's exit.
//
// The record's stamp, its process's exact start, decides first, by the
// one table the correlator keeps (correlate.Correlator.StampOf, decision
// #51); byStamp says it did, and the correlator then applies the record by
// the same table. Without a stamp, or one the table cannot place, the
// clock ticks decide: a start time after the exit says so. /proc rounds
// start times down, so one within a tick before it proves nothing, and the
// process is asked: it counts as alive only while that record cannot be
// its own (target.ProcFS.Alive, PF_EXITING).
func (s *session) earlierExit(r *types.ProcessExitEvent) (earlier, byStamp bool) {
	start := s.live[r.Pid]
	if start == 0 {
		return false, false
	}
	if same, known := s.c.StampOf(r.Pid, start, r.LeaderStart); known {
		return !same, true
	}
	if start+startTick <= r.Time {
		return false, false
	}
	return start > r.Time || processAlive(r.Pid, start), false
}

// execTraced makes a followed process whose exec matches the session's
// pattern a target, and reports whether it did (promoted): the exec event
// then links it to the app. It moves to target_map with its descendants
// (decision #52), with the exec's leader_start, its exact start, as its
// bound: the record may be old, and only that process passes it, never the
// pid's next one. The session's live process of the pid must be the
// record's (execOfLive): an old record of an exited process neither makes
// the pid's next process a target in the session nor links it to the app,
// nor moves its children (review U1 of task oq4). A process that is a
// target already, a target's child, stays unlinked, as before. Once a
// drain has begun no exec promotes (decision #53): the process stays
// followed, and its exec is recorded without the app link.
func (s *session) execTraced(r *types.ExecArgvEvent, argv []string) (promoted bool, err error) {
	if s.local == nil || s.pattern == "" || s.draining || !s.match.Match(types.StringValue(r.Exe[:]), argv) {
		return false, nil
	}
	p := incarnation{r.Pid, s.live[r.Pid]}
	if !s.execOfLive(r, p.start) {
		return false, nil
	}
	if hop, traced := s.local.graph.traced(p); !traced || hop == 0 {
		return false, nil
	}
	s.local.graph.setBound(p, r.LeaderStart, true)
	return true, s.setTarget(r.Pid, p.start)
}

// execOfLive reports whether exec record r can be the record of the
// session's live process of its pid, whose /proc start is start. The
// record's stamp, its process's exact start, decides by the correlator's
// table first, as for an exit (earlierExit, Correlator.StampOf): another
// tick, or another exact start the correlator knows for the pid, is
// another process (task ps4: the tick alone passed an earlier process that
// started within the live one's tick). If the table cannot place it, the
// tick decides. A record without a stamp (a failed start read, or a kernel
// without the fields) is an earlier process's if the live process started
// after the exec, as an exec keeps its process's start (task ps4: such a
// record was taken as the live process's). Within the live process's start
// tick that proves nothing, and the record is taken as its own: a known
// limit of decision #52.
func (s *session) execOfLive(r *types.ExecArgvEvent, start uint64) bool {
	if r.LeaderStart == 0 {
		return start <= r.Time
	}
	if same, known := s.c.StampOf(r.Pid, start, r.LeaderStart); known {
		return same
	}
	return r.LeaderStart-r.LeaderStart%startTick == start
}

// judgeExec matches an untraced process's exec against the pattern
// (decision #23: argv and exe, never the comm) and adopts or dismisses
// it. An adopted exec is also recorded (redacted, by the correlator):
// it is how the app came to be traced, and its argv is the app's; and
// with -agent its JVM gets the agent once it is ready (task lh4).
//
// Once the drain has begun, nothing is judged: a process taken on then
// would be traced while the session ends (decision #53). Its pending word
// stays until the tracer closes; its exec is not in the trace.
func (s *session) judgeExec(ev *types.ExecArgvEvent) error {
	if s.draining {
		return nil
	}
	argv, cut := execArgv(ev)
	exe := types.StringValue(ev.Exe[:])
	if !s.match.Match(exe, argv) || s.isTracer(ev.Pid, exe) {
		return s.tr.IgnoreExec(ev.Pid, ev.Time, execAlive(ev))
	}
	gap, adopted, err := s.tr.AdoptExec(ev.Pid, ev.Time)
	if err != nil || !adopted {
		// Not adopted: the process exited before the verdict, and the
		// kernel already dropped its entry, or it exec'd again, and that
		// exec's own record decides (decision #51). It is no incarnation.
		return err
	}
	// The session watched the process from its exec on: its agent's
	// records since are the session's, those of the attach gap included
	// (task yr4). A ring cannot be older than the exec's new image.
	id := processIdentity(ev.Pid)
	id.Bound = ev.Time // the word the verdict made UNANN has the exec's time (#51)
	s.java.tracedFrom(ev.Pid, id.StartNS, execMono(ev.Time))
	if err := s.adopt(ev.Pid, id, gap); err != nil {
		return err
	}
	s.late.execBoot(ev.Pid, ev.Time)
	return s.c.Exec(execInfo(ev, argv, cut))
}

// execMono is an exec record's boot time on CLOCK_MONOTONIC, the Java
// agent's clock, by an offset sampled now; between the exec and now the
// two clocks part only by a suspend, which makes the result earlier, never
// later than the exec. Without an offset it is now: later than the exec,
// so the Java join drops more of the process's records, never shows one
// from before it.
func execMono(boot uint64) uint64 {
	off, err := monoOffset()
	if err != nil || int64(boot) <= off {
		return monoNow()
	}
	return uint64(int64(boot) - off)
}

// execAlive returns IgnoreExec's liveness check: whether the process that
// made the exec ev reports still runs. It started no later than the exec
// (a later start is a reused PID's) and is alive with that start time,
// not a zombie (processAlive). IgnoreExec asks only when it had to put
// back the entry of a later exec it took out, so the /proc reads cost
// nothing on the common path.
func execAlive(ev *types.ExecArgvEvent) func() bool {
	return func() bool {
		start := processStart(ev.Pid)
		return start != 0 && start <= ev.Time && processAlive(ev.Pid, start)
	}
}

// procCmdline reads a process's command line, bounded
// (target.ProcFS.CmdlineBounded: cut says it was longer); a variable so
// tests need no /proc.
var procCmdline = func(pid uint32) ([]string, bool, error) {
	return target.HostProcFS().CmdlineBounded(pid)
}

// execArgv returns an exec record's argv and whether it is a cut copy. A
// cut block (a Java main class sits behind the class path) is completed
// from /proc/<pid>/cmdline — but only when that still starts with the
// bytes the record copied: by the time userspace reads it, the process
// may have exec'd again or its PID been reused, and another program's
// command line must not be recorded as this exec's. Otherwise the cut
// argv is all there is, and cut is true (the correlator masks its
// partial last element). The completion is bounded too
// (target.MaxCmdline), so an event line stays far below the NDJSON
// readers' 1 MiB; a completion cut there is cut as well. The argv is a
// secret's carrier: the record and this result are never logged.
func execArgv(ev *types.ExecArgvEvent) (argv []string, cut bool) {
	block := ev.Argv[:min(int(ev.ArgvLen), len(ev.Argv))]
	argv = target.SplitArgv(block)
	if ev.ArgvLen >= ev.ArgvTotal {
		return argv, false
	}
	full, fullCut, err := procCmdline(ev.Pid)
	if err == nil && len(block) > 0 && sameArgvStart(full, block) {
		return full, fullCut
	}
	return argv, true
}

// sameArgvStart reports whether argv, NUL-joined as in the argument block,
// starts with block.
func sameArgvStart(argv []string, block []byte) bool {
	joined := strings.Join(argv, "\x00") + "\x00"
	return strings.HasPrefix(joined, string(block))
}

// execInfo is the correlator's view of an exec record with its argv.
func execInfo(ev *types.ExecArgvEvent, argv []string, cut bool) correlate.ExecInfo {
	return correlate.ExecInfo{PID: ev.Pid, TID: ev.Tid, BootNS: ev.Time,
		Exe: types.StringValue(ev.Exe[:]), Argv: argv, Cut: cut}
}

// isTracer reports whether a matching exec is another iormesh session —
// "iormesh run -pattern X" matches X by its own argv. The record's exe is
// the path as exec'd; /proc/<pid>/exe resolves it.
func (s *session) isTracer(pid uint32, exe string) bool {
	return target.IsTracer(exe, s.selfExe) ||
		target.IsTracer(target.HostProcFS().Exe(pid), s.selfExe)
}

// adopt makes pid, read as id at adoption, an incarnation of the
// session's app, once per process incarnation: the start scan and the
// exec record may both report it. id seeds the correlator
// (correlate.Seed), which may meet the process's records only after it
// is gone.
//
// A new one is set with setTarget, not movedTarget. One with a pending
// entry of its own was never followed, so a followed fork record that names
// its pid is another process's. After a stale match of a process that was,
// its earlier children have an unknown hop (decision #48, kq4).
func (s *session) adopt(pid uint32, id correlate.Identity, gap uint64) error {
	if b := s.boundOf(pid); id.Bound == 0 {
		id.Bound = b // a start-scan match's take-on (addRunning)
	}
	if seen, ok := s.live[pid]; ok && seen == id.StartNS {
		// It can be a followed process whose exec was reported before
		// the session took it on. The verdict made it a target.
		if s.isTarget(pid, seen) {
			return nil
		}
		return s.movedTarget(pid, seen)
	}
	s.setLive(pid, id.StartNS)
	if err := s.setTarget(pid, id.StartNS); err != nil {
		return err
	}
	return s.c.Incarnation(s.pattern, pid, id, gap)
}

// childStart is a followed child's start time, read when the session
// handles its task_newtask record — possibly after the child exited and
// its PID was reused. The child started before its record (the kernel
// sets the start time first, /proc rounds it down), so a later start is
// another process's, and the child counts as unknown (0): over() takes it
// for gone, which it is. The correlator reads /proc for the child on its
// own (correlate's childIdentity, same check), a second read that may
// disagree with this one only if the PID is reused in between.
func childStart(r *types.TaskNewtaskEvent) uint64 {
	start := processStart(r.Pid)
	if start > r.Time {
		return 0
	}
	return start
}

// over reports whether a PID or port session has nothing left to trace:
// every target and child of one exited; the local peers it follows
// (isTarget) do not count. Exit records remove most processes; this also
// drops those whose exit record was lost, by asking /proc whether that
// incarnation still lives (a reused PID, a zombie, a thread id or an
// unknown start time does not). A pattern session is never over: it
// waits for the app to re-appear (decision #23) until its duration or a
// stop. A port session that is over may still go on: it waits for a
// restarted owner (ended, followPort).
func (s *session) over() bool {
	if s.pattern != "" {
		return false
	}
	over := true
	for pid, start := range s.live {
		// An unknown start time could not tell the target from a
		// process that reused its PID: the read failed because the
		// target was gone, so it counts as gone.
		if start == 0 || !processAlive(pid, start) {
			s.exited(pid, start)
			delete(s.live, pid)
		} else if s.isTarget(pid, start) {
			over = false
		}
	}
	return over
}
