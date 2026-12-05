package internal_test

// Root tests of the exact process starts on internal records (decision
// #47), on the real BPF object and the real kernel. The processes are in
// startstamp_child_test.go. Listed in gatecmd.RootBPFTests; `mage
// bpfRootTest` runs them.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	tspec "git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// startPidNSEnv makes the test binary the namespace side of
// TestStartStampsPidNS (TestMain).
const startPidNSEnv = "IORMESH_START_PIDNS"

// startTickNS is the clock tick in which /proc shows a start, rounded down.
const startTickNS = 10_000_000

// TestStartStamps: see checkStartStamps.
func TestStartStamps(t *testing.T) {
	if err := checkStartStamps(openTracer(t)); err != nil {
		t.Fatal(err)
	}
}

// TestStartStampsPidNS: the same in a PID namespace of its own, where the
// raw fork handler runs instead of the classic one, and where the tracer
// names each process by its number there.
func TestStartStampsPidNS(t *testing.T) {
	requireRoot(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("unshare", "--pid", "--fork", "--mount-proc", self)
	cmd.Env = append(os.Environ(), startPidNSEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("namespace tracer: %v\n%s", err, out)
	}
	t.Logf("namespace tracer: %s", bytes.TrimSpace(out))
}

// startPidNSMain is the namespace side: checkStartStamps with a tracer that
// must be in a namespace other than the host's.
func startPidNSMain() int {
	tr, err := ibpf.Open(ibpf.Config{})
	if err == nil {
		defer func() { _ = tr.Close() }()
		if tr.PidNS() == 0 {
			err = errors.New("the tracer reports the initial PID namespace")
		} else {
			err = checkStartStamps(tr)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "start stamps:", err)
		return 1
	}
	fmt.Printf("ok: pidns %d\n", tr.PidNS())
	return 0
}

// TestStartStampExecWatch: the exec record of an untraced process in a
// pattern session carries that process's start.
func TestStartStampExecWatch(t *testing.T) {
	tr := openTracerWith(t, ibpf.Config{ExecWatch: true})
	tg := startScript(t, "sh", watchScript(fmt.Sprintf("iormesh-start-%d", time.Now().UnixNano()))...)
	ev := execOf(t, tr, tg.pid())
	st, err := tspec.HostProcFS().Stat(tg.pid())
	if err != nil {
		t.Fatal(err)
	}
	if err := inStartTick("exec watch", ev.LeaderStart, st.StartNS); err != nil {
		t.Error(err)
	}
}

// inStartTick checks that stamp, rounded down to its clock tick, is the
// start that /proc shows.
func inStartTick(what string, stamp, proc uint64) error {
	if stamp == 0 || stamp/startTickNS*startTickNS != proc {
		return fmt.Errorf("%s: start %d, /proc shows %d", what, stamp, proc)
	}
	return nil
}

// stampRun is a traced startWork process, the listener it connects to, and
// the records seen so far. proc is the process's start in /proc, exact the
// one the kernel stamps, from its first record.
type stampRun struct {
	tr          *ibpf.Tracer
	w           *nsWorkload
	ln          *net.TCPListener
	pid         uint32
	proc, exact uint64
	recs        []any
}

// checkStartStamps starts a startWork process, which runs all its commands
// on a thread that started later than its leader, and checks the start in
// every kind of record that tr reports for it and its children.
func checkStartStamps(tr *ibpf.Tracer) error {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	w, err := startNSWorkload("env", startChildEnv+"="+startWork, self, "-test.run=^$")
	if err != nil {
		return err
	}
	defer w.stop()
	r := &stampRun{tr: tr, w: w, ln: ln, pid: uint32(w.cmd.Process.Pid)}
	port, peer, err := r.connect()
	if err != nil {
		return err
	}
	defer func() { _ = peer.Close() }()
	// The other checks compare with the start that seeded finds. They all
	// run, so that one that fails does not hide what the others find.
	if err := r.seeded(port); err != nil {
		return err
	}
	return errors.Join(r.peerClosed("seeded socket", port, peer), r.connected(), r.accepted(),
		r.threadExit(), r.inherited(), r.registeredAgain(), r.execAndExit())
}

// do runs one command of the process and returns its answer.
func (r *stampRun) do(cmd string) (string, error) {
	if _, err := io.WriteString(r.w.stdin, cmd+"\n"); err != nil {
		return "", err
	}
	if !r.w.acks.Scan() {
		return "", fmt.Errorf("%s: no answer (%v)", cmd, r.w.acks.Err())
	}
	if answer := r.w.acks.Text(); len(answer) < 6 || answer[:6] != "error:" {
		return answer, nil
	}
	return "", fmt.Errorf("%s: %s", cmd, r.w.acks.Text())
}

// connect has the process connect to r.ln, and returns its local port and
// the other end.
func (r *stampRun) connect() (uint32, *net.TCPConn, error) {
	answer, err := r.do(fmt.Sprintf("connect %d", r.ln.Addr().(*net.TCPAddr).Port))
	if err != nil {
		return 0, nil, err
	}
	var port uint32
	if _, err := fmt.Sscan(answer, &port); err != nil {
		return 0, nil, err
	}
	peer, err := r.ln.AcceptTCP()
	return port, peer, err
}

// findStamped returns the first record of type T that match accepts, from
// those seen so far or that arrive within 5 seconds.
func findStamped[T any](r *stampRun, what string, match func(*T) bool) (*T, error) {
	next := 0
	for deadline := time.After(5 * time.Second); ; {
		for ; next < len(r.recs); next++ {
			if ev, ok := r.recs[next].(*T); ok && match(ev) {
				return ev, nil
			}
		}
		select {
		case batch, ok := <-r.tr.Records():
			if !ok {
				return nil, fmt.Errorf("%s: the records ended", what)
			}
			for _, rec := range batch {
				r.keep(rec)
			}
			r.tr.Release(batch)
		case <-deadline:
			return nil, fmt.Errorf("%s: no record", what)
		}
	}
}

// keep copies rec if it carries a start: rec itself is reused.
func (r *stampRun) keep(rec any) {
	switch ev := rec.(type) {
	case *types.ProcessExecEvent:
		cp := *ev
		r.recs = append(r.recs, &cp)
	case *types.ProcessExitEvent:
		cp := *ev
		r.recs = append(r.recs, &cp)
	case *types.TaskNewtaskEvent:
		cp := *ev
		r.recs = append(r.recs, &cp)
	case *types.TcpStateEvent:
		cp := *ev
		r.recs = append(r.recs, &cp)
	case *types.ExecArgvEvent:
		cp := *ev
		r.recs = append(r.recs, &cp)
	}
}

// own checks that stamp is the process's exact start.
func (r *stampRun) own(what string, stamp uint64) error {
	if stamp != r.exact {
		return fmt.Errorf("%s: start %d, want the process's, %d", what, stamp, r.exact)
	}
	return nil
}

// state checks the record of the state change from old to new of the
// connection with that local port: its owner must be the process itself.
func (r *stampRun) state(what string, port uint32, old, new int32) error {
	ev, err := findStamped(r, what, func(ev *types.TcpStateEvent) bool {
		return ev.Sport == port && ev.Oldstate == old && ev.Newstate == new
	})
	if err != nil {
		return err
	}
	if ev.Pid != r.pid {
		return fmt.Errorf("%s: owner %d, want %d", what, ev.Pid, r.pid)
	}
	return r.own(what, ev.OwnerStart)
}

// TCP states as the kernel numbers them (include/net/tcp_states.h).
const (
	stampEstablished = 1
	stampSynSent     = 2
	stampFinWait1    = 4
	stampCloseWait   = 8
)

// peerClosed closes the peer of the socket with that local port. The state
// change in the socket has the start saved when it was registered, where a
// snapshot has the one just read.
func (r *stampRun) peerClosed(what string, port uint32, peer *net.TCPConn) error {
	if err := peer.Close(); err != nil {
		return err
	}
	return r.state(what+", peer closed", port, stampEstablished, stampCloseWait)
}

// seeded: the socket with that local port, connected before the process
// becomes a target, gets its start from the seeding walk.
func (r *stampRun) seeded(port uint32) error {
	st, err := tspec.HostProcFS().Stat(r.pid)
	if err != nil {
		return err
	}
	r.proc = st.StartNS
	if err := r.tr.AddTarget(r.pid); err != nil {
		return err
	}
	if err := r.tr.SeedSockets(); err != nil {
		return err
	}
	ev, err := findStamped(r, "seeded socket", func(ev *types.TcpStateEvent) bool {
		return ev.Sport == port && ev.Oldstate == types.TCP_STATE_INITIAL_CLIENT
	})
	if err != nil {
		return err
	}
	if ev.Pid != r.pid {
		return fmt.Errorf("seeded socket: owner %d, want %d", ev.Pid, r.pid)
	}
	if err := inStartTick("seeded socket", ev.OwnerStart, r.proc); err != nil {
		return err
	}
	r.exact = ev.OwnerStart
	return nil
}

// connected: a connect's record has the start of the process that called it.
func (r *stampRun) connected() error {
	port, peer, err := r.connect()
	if err != nil {
		return err
	}
	defer func() { _ = peer.Close() }()
	return r.state("connect", port, stampSynSent, stampEstablished)
}

// accepted: an accepted socket's snapshot and its next state change have
// the start of the process that accepted it.
func (r *stampRun) accepted() error {
	answer, err := r.do("listen")
	if err != nil {
		return err
	}
	var port uint32
	if _, err := fmt.Sscan(answer, &port); err != nil {
		return err
	}
	c, err := net.DialTCP("tcp4", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if _, err := r.do("accept"); err != nil {
		return err
	}
	return errors.Join(r.state("accept", port, types.TCP_STATE_SNAPSHOT, stampEstablished),
		r.peerClosed("accept", port, c))
}

// threadExit: a thread's exit record has the process's start, not the
// thread's.
func (r *stampRun) threadExit() error {
	answer, err := r.do("thread")
	if err != nil {
		return err
	}
	var tid uint32
	if _, err := fmt.Sscan(answer, &tid); err != nil {
		return err
	}
	ev, err := findStamped(r, "thread exit", func(ev *types.ProcessExitEvent) bool {
		return ev.Pid == r.pid && ev.Tid == tid
	})
	if err != nil {
		return err
	}
	return r.own("thread exit", ev.LeaderStart)
}

// spawn runs a child of role, with the socket connected last, and returns
// its pid and its start in /proc. That start must not be in the process's
// clock tick, or it would not tell the two apart.
func (r *stampRun) spawn(role string) (pid uint32, start uint64, err error) {
	answer, err := r.do("spawn " + role)
	if err != nil {
		return 0, 0, err
	}
	if _, err := fmt.Sscan(answer, &pid, &start); err != nil {
		return 0, 0, fmt.Errorf("%s child answered %q: %w", role, answer, err)
	}
	if start == r.proc {
		return 0, 0, fmt.Errorf("the %s child started in its parent's clock tick: this proves nothing", role)
	}
	return pid, start, nil
}

// inherited: a child that uses its parent's socket changes its state in its
// own context, but the record keeps the parent, which registered the
// socket, with the parent's start. The child's fork record has the parent's
// start too, as its creator. Its exec, argv and exit records have the
// child's.
func (r *stampRun) inherited() error {
	port, peer, err := r.connect()
	if err != nil {
		return err
	}
	defer func() { _ = peer.Close() }()
	child, start, err := r.spawn(startUse)
	if err != nil {
		return err
	}
	return errors.Join(r.state("inherited socket", port, stampEstablished, stampFinWait1),
		r.forked(child), r.childStart(child, start))
}

// forked checks the fork record of a child. A thread that is not the leader
// made the child.
func (r *stampRun) forked(child uint32) error {
	fork, err := findStamped(r, "fork", func(ev *types.TaskNewtaskEvent) bool {
		return ev.Pid == child && ev.CreatorPid == r.pid
	})
	if err != nil {
		return err
	}
	return r.own("fork", fork.CreatorStart)
}

// childStart checks the exec, argv and exit records of a child.
func (r *stampRun) childStart(child uint32, start uint64) error {
	ex, err := findStamped(r, "child's exec", func(ev *types.ProcessExecEvent) bool { return ev.Pid == child })
	if err != nil {
		return err
	}
	argv, err := findStamped(r, "child's argv", func(ev *types.ExecArgvEvent) bool { return ev.Pid == child })
	if err != nil {
		return err
	}
	exit, err := findStamped(r, "child's exit", func(ev *types.ProcessExitEvent) bool {
		return ev.Pid == child && ev.GroupDead == 1
	})
	if err != nil {
		return err
	}
	if ex.LeaderStart != argv.LeaderStart || ex.LeaderStart != exit.LeaderStart {
		return fmt.Errorf("child's starts differ: exec %d, argv %d, exit %d",
			ex.LeaderStart, argv.LeaderStart, exit.LeaderStart)
	}
	return inStartTick("child's records", ex.LeaderStart, start)
}

// registeredAgain: a child that calls connect on its parent's socket becomes
// its owner, with its own start.
func (r *stampRun) registeredAgain() error {
	port, peer, err := r.connect()
	if err != nil {
		return err
	}
	defer func() { _ = peer.Close() }()
	child, start, err := r.spawn(startReconnect)
	if err != nil {
		return err
	}
	ev, err := findStamped(r, "socket registered again", func(ev *types.TcpStateEvent) bool {
		return ev.Sport == port && ev.Oldstate == stampEstablished && ev.Newstate == stampFinWait1
	})
	if err != nil {
		return err
	}
	if ev.Pid != child {
		return fmt.Errorf("socket registered again: owner %d, want the child, %d", ev.Pid, child)
	}
	return inStartTick("socket registered again", ev.OwnerStart, start)
}

// execAndExit: an exec by a thread that is not the leader, and the exit
// after it, keep the process's start. So does a state change of its socket
// after it has exited and been reaped. The peer had not read, so the socket
// could not send its FIN until this process, which is not the owner, read
// the rest.
func (r *stampRun) execAndExit() error {
	port, peer, err := r.connect()
	if err != nil {
		return err
	}
	defer func() { _ = peer.Close() }()
	if _, err := r.do("fill"); err != nil {
		return err
	}
	tid, err := r.do("exec")
	if err != nil {
		return err
	}
	if tid != fmt.Sprint(r.pid) {
		return fmt.Errorf("the thread that called exec has tid %s, want the leader's, %d", tid, r.pid)
	}
	stamps := r.execStamps()
	r.w.stop()
	if !r.w.cmd.ProcessState.Success() {
		return errors.Join(stamps, fmt.Errorf("the process ended with %s", r.w.cmd.ProcessState))
	}
	return errors.Join(stamps, r.exited(), r.afterExit(port, peer))
}

// exited checks the exit record of the process.
func (r *stampRun) exited() error {
	exit, err := findStamped(r, "exit", func(ev *types.ProcessExitEvent) bool {
		return ev.Pid == r.pid && ev.GroupDead == 1
	})
	if err != nil {
		return err
	}
	return r.own("exit", exit.LeaderStart)
}

// execStamps checks the records of the exec by a thread that is not the
// leader. Only for that one does the old tid differ from the pid.
func (r *stampRun) execStamps() error {
	ex, err := findStamped(r, "exec", func(ev *types.ProcessExecEvent) bool { return ev.Pid == r.pid })
	if err != nil {
		return err
	}
	if ex.OldTid == ex.Pid {
		return fmt.Errorf("the leader called exec itself: this proves nothing")
	}
	argv, err := findStamped(r, "argv", func(ev *types.ExecArgvEvent) bool { return ev.Pid == r.pid })
	if err != nil {
		return err
	}
	return errors.Join(r.own("exec", ex.LeaderStart), r.own("argv", argv.LeaderStart))
}

// afterExit reads all that the exited process had sent to peer, and checks
// the state change that this causes in the process's socket.
func (r *stampRun) afterExit(port uint32, peer *net.TCPConn) error {
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &now); err != nil {
		return err
	}
	reaped := uint64(now.Nano())
	if _, err := io.Copy(io.Discard, peer); err != nil {
		return err
	}
	ev, err := findStamped(r, "state change after the owner's exit", func(ev *types.TcpStateEvent) bool {
		return ev.Sport == port && ev.Time > reaped
	})
	if err != nil {
		return err
	}
	if ev.Pid != r.pid {
		return fmt.Errorf("state change after the owner's exit: owner %d, want %d", ev.Pid, r.pid)
	}
	return r.own("state change after the owner's exit", ev.OwnerStart)
}
