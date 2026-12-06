package internal_test

// Root test of decision #48's table on the real object, in a private PID
// namespace with the tracer, its loader and every process of the test. Only
// there may a test ask for a child's pid (clone3's set_tid), so that it has
// entries before its fork hook. A second test checks that nothing of such a
// namespace is left after a time limit. Listed in gatecmd.RootBPFTests;
// `mage bpfRootTest` runs them.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"
	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// TestForkClassPidNS: in a PID namespace of its own, where the raw fork
// handler runs, see checkForkKinds and checkForkRows.
func TestForkClassPidNS(t *testing.T) {
	requireRoot(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := runInPidNS(t, classNSLimit, []string{classRoleEnv + "=" + classInit}, self, "-test.run=^$")
	if err != nil {
		t.Fatalf("namespace tracer: %v\n%s", err, out)
	}
	t.Logf("namespace tracer: %s", bytes.TrimSpace(out))
}

// classNSLimit is how long TestForkClassPidNS may take in its namespace.
const classNSLimit = 2 * time.Minute

// nsEndLimit is how long an ended namespace may take until no process of
// it is left.
const nsEndLimit = 5 * time.Second

// runInPidNS runs argv as pid 1 of a PID namespace of its own, with env
// added, for at most limit, and returns its output. It fails t if a
// process of the namespace is left then. If the command is killed, at the
// limit or with this test, unshare's --kill-child kills pid 1 and the
// kernel all others. Before pid 1 has ended, it waits for all of them
// (zap_pid_ns_processes), so its pidfd says when they are gone.
func runInPidNS(t *testing.T, limit time.Duration, env []string, argv ...string) ([]byte, error) {
	t.Helper()
	return runInNS(t, limit, nil, env, argv...)
}

// runInNS is runInPidNS with more unshare flags for namespaces that
// the command is in besides the PID one (--time --boottime=N, task xt4).
// One unshare call makes them all, so the one child it forks is pid 1 of
// the PID namespace and in the time namespace.
func runInNS(t *testing.T, limit time.Duration, flags, env []string, argv ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare",
		append(append(flags, "--pid", "--fork", "--kill-child", "--mount-proc"), argv...)...)
	var out bytes.Buffer
	cmd.Env, cmd.Stdout, cmd.Stderr = append(os.Environ(), env...), &out, &out
	cmd.WaitDelay = nsEndLimit
	// Pdeathsig is about the thread that starts the command.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	first, fd, pidErr := openFirstChild(cmd.Process.Pid)
	if pidErr != nil {
		cancel()
		return nil, errors.Join(pidErr, cmd.Wait())
	}
	defer func() { _ = unix.Close(fd) }()
	err := cmd.Wait()
	if ended, pollErr := pidfdEnded(fd, nsEndLimit); !ended {
		t.Errorf("pid %d, pid 1 of the namespace, has not ended (%v)", first, pollErr)
	}
	return out.Bytes(), errors.Join(err, ctx.Err())
}

// pidfdEnded waits until the process of the pidfd fd has ended, at most
// for limit, also if signals (Go's own) interrupt the wait.
func pidfdEnded(fd int, limit time.Duration) (bool, error) {
	for end := time.Now().Add(limit); ; {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, int(max(time.Until(end).Milliseconds(), 0)))
		if !errors.Is(err, unix.EINTR) {
			return n == 1, err
		}
	}
}

// openFirstChild returns the first child of pid and a pidfd of it.
func openFirstChild(pid int) (child uint32, pidfd int, err error) {
	if child, err = childPid(pid); err != nil {
		return 0, 0, err
	}
	pidfd, err = unix.PidfdOpen(int(child), 0)
	return child, pidfd, err
}

// TestPidNSLimit: a command that reaches runInPidNS's limit is killed, and
// so is a child of its, which ignores everything that can be ignored.
func TestPidNSLimit(t *testing.T) {
	requireRoot(t)
	out, err := runInPidNS(t, 2*time.Second, nil, "bash", "-c",
		"(trap '' TERM HUP INT PIPE; echo child; while :; do sleep 60; done) & wait")
	if !errors.Is(err, context.DeadlineExceeded) || string(out) != "child\n" {
		t.Errorf("%v, output %q; want the limit and a child that ran", err, out)
	}
}

// runClassTracer is the role classTracer. Fds 3 and 4 are for pid 1's
// commands and answers (runClassInit).
func runClassTracer() error {
	if err := inPrivatePidNS(); err != nil {
		return err
	}
	tr, err := ibpf.Open(ibpf.Config{Followed: 8})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if tr.PidNS() == 0 {
		return errors.New("the tracer reports the initial PID namespace")
	}
	first := &classWorker{in: os.NewFile(3, "commands"), out: bufio.NewScanner(os.NewFile(4, "answers")), pid: 1}
	if err := first.ready(); err != nil {
		return err
	}
	// Not checked together: the rows need a ring without older records.
	if err := checkForkKinds(tr); err != nil {
		return err
	}
	if err := checkForkRows(tr, first); err != nil {
		return err
	}
	fmt.Printf("ok: pidns %d, %d rows\n", tr.PidNS(), len(forkRows))
	return nil
}

// noRecord is the class of a child without a fork record.
const noRecord = types.Class(0xff)

// forkRow is a fork of a child with a pid that can have entries already.
type forkRow struct {
	// first says that pid 1 forks it, otherwise a worker does.
	first bool
	// creator and child are their entries before the fork: n (none, and
	// never any), N (none, but the hint bit is set), p (pending), f
	// (followed) or t (target).
	creator, child byte
	// class is the one in the fork record, or noRecord.
	class types.Class
	// entries are the child's after the fork (rawEntries). Its exit record
	// has their class, or is missing if they are not traced.
	entries string
	// full fills target_map before the fork, so the child's insert into
	// it fails. Then lost is 1, and the hint bit stays, as no entry is
	// left whose removal clears it.
	full bool
	lost uint64
	// refused is how many activations of the child were refused (decision
	// #51).
	refused uint64
}

// forkRows are decision #48's table and its cases of a child that has an
// entry. An n comes before the creator's other states. A child's own entry,
// written before it exists, is a bare word, TRACED with no start, as an
// earlier process's left by a skipped exit is: the fork hook re-arms it,
// and the child, which started after it, is refused (N), counted as such
// (refused), and makes no exit record (decision #51). A followed one is
// raised to a target with that bound by an unknown creator, and refused
// as one.
var forkRows = []forkRow{
	{creator: 'n', child: 'n', class: noRecord, entries: "--"},
	{creator: 'n', child: 'p', class: noRecord, entries: "P-"},
	{creator: 'n', child: 'f', class: types.ClassUnknown, entries: "N-", refused: 1},
	{creator: 'n', child: 't', class: types.ClassUnknown, entries: "N-", refused: 1},
	{creator: 'N', child: 'n', class: noRecord, entries: "--"},
	{creator: 'N', child: 'p', class: noRecord, entries: "P-"},
	{creator: 'N', child: 'f', class: types.ClassUnknown, entries: "N-", refused: 1},
	{creator: 'N', child: 't', class: types.ClassUnknown, entries: "N-", refused: 1},
	{creator: 'p', child: 'n', class: noRecord, entries: "--"},
	{creator: 'p', child: 'p', class: noRecord, entries: "P-"},
	{creator: 'p', child: 'f', class: types.ClassUnknown, entries: "N-", refused: 1},
	{creator: 'p', child: 't', class: types.ClassUnknown, entries: "N-", refused: 1},
	{creator: 'f', child: 'n', class: types.ClassFollowed, entries: "-F"},
	{creator: 'f', child: 'p', class: types.ClassFollowed, entries: "PF"},
	{creator: 'f', child: 'f', class: types.ClassFollowed, entries: "-F"},
	{creator: 'f', child: 't', class: types.ClassFollowed, entries: "NF", refused: 1},
	{creator: 't', child: 'n', class: types.ClassTarget, entries: "T-"},
	{creator: 't', child: 'p', class: types.ClassTarget, entries: "T-"},
	{creator: 't', child: 'f', class: types.ClassTarget, entries: "T-"},
	{creator: 't', child: 't', class: types.ClassTarget, entries: "T-"},

	{first: true, creator: 'n', child: 'n', class: noRecord, entries: "--"},
	{first: true, creator: 'n', child: 'p', class: noRecord, entries: "P-"},
	{first: true, creator: 'n', child: 'f', class: types.ClassNone, entries: "-N", refused: 1},
	{first: true, creator: 'n', child: 't', class: types.ClassNone, entries: "N-", refused: 1},
	{first: true, creator: 'N', child: 'f', class: types.ClassUnknown, entries: "N-", refused: 1},
	{first: true, creator: 'p', child: 'f', class: types.ClassUnknown, entries: "N-", refused: 1},
	{first: true, creator: 'f', child: 'n', class: types.ClassFollowed, entries: "-F"},
	{first: true, creator: 't', child: 'n', class: types.ClassTarget, entries: "T-"},

	{full: true, creator: 't', child: 'n', class: noRecord, entries: "--", lost: 1},
	{full: true, creator: 't', child: 'f', class: noRecord, entries: "--", lost: 1},
	{full: true, creator: 'N', child: 'f', class: noRecord, entries: "--", lost: 1},
	{full: true, creator: 'f', child: 'n', class: types.ClassFollowed, entries: "-F"},
}

// rowPid is the pid of the child of the row at index i.
func rowPid(i int) uint32 { return 20000 + uint32(i) }

func (r forkRow) String() string {
	return fmt.Sprintf("pid 1 %v, creator %c, child %c, full target_map %v", r.first, r.creator, r.child, r.full)
}

// checkForkRows runs forkRows and checks their records.
func checkForkRows(tr *ibpf.Tracer, first *classWorker) error {
	w, err := startClassWorker()
	if err != nil {
		return err
	}
	var errs error
	for i, row := range forkRows {
		creator := w
		if row.first {
			creator = first
		}
		if err := row.run(tr, creator, rowPid(i)); err != nil {
			errs = errors.Join(errs, fmt.Errorf("%v: %w", row, err))
		}
	}
	// A target's exit record ends the records of all rows.
	err = setEntry(tr, w.pid, 't')
	w.stop()
	if errs = errors.Join(errs, err); err != nil {
		return errs
	}
	e, err := eventsUntilExit(tr, w.pid)
	if err != nil {
		return errors.Join(errs, err)
	}
	for i, row := range forkRows {
		if err := row.checkRecords(e, rowPid(i)); err != nil {
			errs = errors.Join(errs, fmt.Errorf("%v: %w", row, err))
		}
	}
	return errs
}

// run forks the child pid, has the activation pass settle its entries
// (decision #51: the child may not have made an event yet), checks them,
// the losses and the refusals, and kills it. Then its entries must be gone,
// and its hint bit, also if an insert failed: the group-dead exit clears it
// whether it removed an entry or not (task kq4).
func (r forkRow) run(tr *ibpf.Tracer, creator *classWorker, pid uint32) error {
	if err := errors.Join(setEntry(tr, creator.pid, r.creator), setEntry(tr, pid, r.child)); err != nil {
		return err
	}
	if r.full {
		filled, err := fillTargets(tr)
		defer func() { _ = unfillTargets(tr, filled) }()
		if err != nil {
			return err
		}
	}
	before, err1 := tr.Losses()
	refusedBefore, _, err2 := tr.Activations()
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if _, err := creator.do("hold %d", pid); err != nil {
		return err
	}
	if err := tr.ActivationPass(); err != nil {
		return err
	}
	entries, err1 := rawEntries(tr, pid)
	after, err2 := tr.Losses()
	refused, _, err6 := tr.Activations()
	_, err3 := creator.do("kill %d", pid)
	left, err4 := rawEntries(tr, pid)
	word, err5 := hintWord(tr, "target_hint_kern", pid>>6)
	if err := errors.Join(err1, err2, err3, err4, err5, err6); err != nil {
		return err
	}
	hint := word>>(pid&63)&1 == 1
	refused -= refusedBefore
	if lost := after.Kernel - before.Kernel; entries != r.entries || lost != r.lost || after.Refused != 0 ||
		refused != r.refused || left != "--" || hint {
		return fmt.Errorf("entries %s, lost %d, budget refused %d, activations refused %d, then entries %s, hint bit %v; want %s, %d, 0, %d, --, false",
			entries, lost, after.Refused, refused, left, hint, r.entries, r.lost, r.refused)
	}
	return nil
}

// checkRecords checks the classes in the fork and exit records of the
// child pid, and which of them are missing.
func (r forkRow) checkRecords(e *classEvents, pid uint32) error {
	fork, exit := noRecord, noRecord
	if ev, ok := e.forks[pid]; ok {
		fork = ev.Class()
	}
	if class, ok := e.exits[pid]; ok {
		exit = class
	}
	wantExit, ok := map[string]types.Class{"T-": types.ClassTarget, "-F": types.ClassFollowed, "PF": types.ClassFollowed,
		"NF": types.ClassFollowed}[r.entries]
	if !ok {
		wantExit = noRecord
	}
	if fork != r.class || exit != wantExit {
		return fmt.Errorf("pid %d: the fork record has class %d and the exit record %d; want %d and %d (%d: no record)",
			pid, fork, exit, r.class, wantExit, noRecord)
	}
	return nil
}

// setEntry gives pid, which need not exist yet, one of forkRow's states.
func setEntry(tr *ibpf.Tracer, pid uint32, state byte) error {
	if state == 'n' {
		kern, err := hintWord(tr, "target_hint_kern", pid>>6)
		if kern>>(pid&63)&1 != 0 {
			return fmt.Errorf("pid %d has a hint bit already (%v)", pid, err)
		}
		return err
	}
	if err := tr.RemoveTarget(pid); err != nil {
		return err
	}
	if state == 'f' {
		return addEntry(tr, pid, types.ClassFollowed)
	}
	if err := tr.AddTarget(pid); err != nil { // also sets the hint bit
		return err
	}
	switch state {
	case 'N':
		return tr.RemoveTarget(pid)
	case 'p':
		return putPending(tr, pid, 0, 1)
	}
	return nil
}

// firstFakePid is above any pid there can be (PID_MAX_LIMIT).
const firstFakePid = uint32(1 << 22)

// fillTargets fills target_map, at its real size, with entries of pids that
// cannot exist, and returns how many it added. The loader cannot make this
// map smaller.
func fillTargets(tr *ibpf.Tracer) (uint32, error) {
	m, err := tracerMap(tr, "target_map")
	if err != nil {
		return 0, err
	}
	v := rawTarget{Word: rawWord(rawTraced, 0)}
	for n := uint32(0); ; n++ {
		pid := firstFakePid + n
		err := m.UpdateValueFlags(unsafe.Pointer(&pid), unsafe.Pointer(&v), bpf.MapFlagUpdateNoExist)
		switch {
		case errors.Is(err, unix.E2BIG) && n > 16000:
			return n, nil
		case err != nil:
			return n, fmt.Errorf("target_map has room for %d more entries: %w", n, err)
		}
	}
}

// unfillTargets takes fillTargets' entries out again.
func unfillTargets(tr *ibpf.Tracer, n uint32) error {
	m, err := tracerMap(tr, "target_map")
	for i := uint32(0); err == nil && i < n; i++ {
		pid := firstFakePid + i
		err = m.DeleteKey(unsafe.Pointer(&pid))
	}
	return err
}
