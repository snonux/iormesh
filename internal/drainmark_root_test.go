package internal_test

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	proctarget "git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
	"golang.org/x/sys/unix"
)

// TestDrainMarkAfterRecords (decision #45): the mark asked for after a
// target's opens comes after the records of all of them, on a ring that
// is then idle too, and only once.
func TestDrainMarkAfterRecords(t *testing.T) {
	const pokes = 50
	tg := startTarget(t)
	tr := openTracer(t, tg.pid())
	for range 2 {
		for range pokes {
			tg.poke(t)
		}
		if err := tr.MarkDrain(); err != nil {
			t.Fatal(err)
		}
		if opens := opensUntilMark(t, tr, tg.pid()); opens != pokes {
			t.Fatalf("%d of the %d opens came before the mark", opens, pokes)
		}
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	for batch := range tr.Records() {
		for _, rec := range batch {
			if _, ok := rec.(ibpf.DrainMark); ok {
				t.Fatal("a mark nobody asked for")
			}
		}
	}
	if err := tr.MarkDrain(); err == nil {
		t.Fatal("a closed tracer takes a mark")
	}
}

// The kernel's TCP states (include/net/tcp_states.h) of a closing socket.
const (
	drainFinWait1 = 4
	drainFinWait2 = 5
	drainClose    = 7
)

// TestDrainMarkAfterEnd (phase 2 review of #45): a real target exits with
// many files and TCP connections open, in a network namespace that an
// untraced process keeps, with the connections' other ends. A mark asked
// for once the target has ended (target.ProcFS.Ended) comes after all it
// did itself: its opens, its exit record and the sockets it closed while
// exiting, whose records the kernel makes after the exit record, when
// target.ProcFS.Alive has long been false. After the mark it makes none.
// Its connections may still change state on their own: the test waits for
// all but one to close (task gq4). That one is left in FIN_WAIT2: it never
// reports a close, and only the final snapshot shows it, still named after
// the target. The kernel can keep another one there for the namespace's
// tcp_fin_timeout, which the holder therefore shortens (drainFinTimeout,
// task wv4): its close is waited for like the others'.
//
// Each attempt is the whole scenario in a subtest of its own. A second or
// third one runs only after an inconclusive attempt (drainCloseVerdict):
// closes missing while the kernel reported, in that attempt's window, at
// least as many skipped runs of handle_inet_sock_set_state as closes are
// missing. That is not a retry until it passes: the test keeps the
// connections' softirqs off the target's CPUs (startDrainEnd), but no test
// can keep the kernel from skipping a program altogether, and such an
// attempt measured nothing.
// Any other failure ends the test after its attempt. An inconclusive
// attempt's subtest reports PASS; this test's log names its verdict.
func TestDrainMarkAfterEnd(t *testing.T) {
	requireRoot(t)
	var msgs []string
	verdicts := runDrainAttempts(func(n int) drainVerdict {
		v, msg := drainVerdictNone, ""
		if !t.Run(fmt.Sprintf("attempt_%d", n), func(t *testing.T) { v, msg = drainEndAttempt(t) }) {
			v = drainVerdictFailed
		}
		msgs = append(msgs, msg)
		t.Logf("attempt %d: %s", n, drainAttemptNote(n, v, msg))
		return v
	})
	switch last := len(verdicts) - 1; {
	case drainAttemptsPassed(verdicts):
	case verdicts[last] == drainVerdictInconclusive:
		t.Errorf("INCONCLUSIVE, not a pass, in all %d attempts: %s", len(verdicts), strings.Join(msgs, "; "))
	default:
		t.Errorf("attempt %d of %d did not pass: %s", last+1, drainAttempts,
			drainAttemptNote(last+1, verdicts[last], msgs[last]))
	}
}

// drainAttemptNote describes attempt n's verdict v for the test's log.
func drainAttemptNote(n int, v drainVerdict, msg string) string {
	switch {
	case v == drainVerdictPass:
		return "pass"
	case v == drainVerdictInconclusive && n < drainAttempts:
		return fmt.Sprintf("INCONCLUSIVE (%s), measuring again", msg)
	case v == drainVerdictInconclusive:
		return fmt.Sprintf("INCONCLUSIVE (%s)", msg)
	case v == drainVerdictFailed:
		return fmt.Sprintf("failed (%s)", msg)
	}
	return "ended without a verdict"
}

// drainEndAttempt is one attempt of TestDrainMarkAfterEnd. Every check but
// the closes reports with t.Errorf or t.Fatal: the attempt fails, and the
// test stops after it. The closes' verdict is returned; a plain failure of
// theirs fails the attempt too.
func drainEndAttempt(t *testing.T) (drainVerdict, string) {
	tg, tr, start := startDrainEnd(t)
	pid := tg.pid()
	from := readDrainSkips(t, tr)
	tg.poke(t)
	endDrainTarget(t, tg, start)
	if err := tr.MarkDrain(); err != nil {
		t.Fatal(err)
	}
	before := drainRecordsOf(t, tr, pid, true)
	if before.opens != drainFiles || before.groupDead == 0 || len(before.closing) != drainConns {
		t.Errorf("before the mark: %d opens, %d exit records of the group, %d sockets closing; want %d, at least 1, %d",
			before.opens, before.groupDead, len(before.closing), drainFiles, drainConns)
	}
	after := drainRecordsOf(t, tr, pid, false)
	after.waitCloses(tr, pid, before)
	skips := readDrainSkips(t, tr).since(from)
	if after.own != 0 || len(after.closing) != 0 {
		t.Errorf("after the mark: %d records of the target's own, %d of its sockets closed by it; want none",
			after.own, len(after.closing))
	}
	finals, err := tr.FinalSockets()
	if err != nil {
		t.Fatal(err)
	}
	checkLingering(t, pid, finals, before, after)
	checkDrainLosses(t, tr)
	return checkCloses(t, before, after, finals, skips)
}

// drainAttempts bounds TestDrainMarkAfterEnd's attempts.
const drainAttempts = 3

// runDrainAttempts runs attempt, numbered from 1, until one is not
// inconclusive, at most drainAttempts times, and returns their verdicts:
// the last one is the test's.
func runDrainAttempts(attempt func(n int) drainVerdict) []drainVerdict {
	var got []drainVerdict
	for n := 1; n <= drainAttempts; n++ {
		v := attempt(n)
		got = append(got, v)
		if v != drainVerdictInconclusive {
			break
		}
	}
	return got
}

// drainAttemptsPassed reports whether the test passes: only when its last
// attempt passed. One that ended without a verdict (drainVerdictNone)
// fails it, like a failed or a third inconclusive one.
func drainAttemptsPassed(verdicts []drainVerdict) bool {
	return len(verdicts) != 0 && verdicts[len(verdicts)-1] == drainVerdictPass
}

// startDrainEnd starts TestDrainMarkAfterEnd's holder and target, and a
// tracer of the target, and returns the target's start.
//
// The two are kept off each other's CPU (task wv4). Unsteered, a loopback
// segment is processed in a softirq on its sender's CPU, and the holder's
// acknowledgement of a FIN is sent from a timer there: the socket's last
// two state changes then land on top of whatever the exiting target does
// on that CPU. On top of its close of another socket, inside
// handle_inet_sock_set_state, the kernel skips both runs (decision #71's
// guard), and the attempt is INCONCLUSIVE; on a Rocky 9.9 guest whose
// clock is slow to read (hpet) that was 55 of 78 attempts, and 4 of 50
// runs had three in a row. So the holder steers its loopback's receive
// side to one CPU (steerOwnLoopback) and the target runs on the others:
// the state changes a received segment causes are made on a CPU where the
// target never runs the program. A host with one CPU runs unsteered, and
// the test says so.
func startDrainEnd(t *testing.T) (*target, *ibpf.Tracer, uint64) {
	t.Helper()
	steering, cpus := drainNoSteering, (*unix.CPUSet)(nil)
	switch cpu, others, ok, err := skipCPUs(); {
	case err != nil:
		t.Fatal(err)
	case ok:
		steering, cpus = fmt.Sprintf("%d %s", cpu, t.TempDir()), &others
	default:
		t.Log("one CPU: the holder's loopback is not steered away from the target")
	}
	holder := startDrainProcess(t, drainHoldEnv+"="+steering,
		&syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET | syscall.CLONE_NEWNS}, nil)
	if !holder.acks.Scan() {
		t.Fatalf("the holder names no port: %v", holder.acks.Err())
	}
	tg := startDrainProcess(t, fmt.Sprintf("%s=%d %s", drainChildEnv, holder.pid(), holder.acks.Text()), nil, cpus)
	st, err := proctarget.HostProcFS().Stat(tg.pid())
	if err != nil {
		t.Fatal(err)
	}
	return tg, openTracer(t, tg.pid()), st.StartNS
}

// endDrainTarget tells the target to exit and waits until it has ended.
func endDrainTarget(t *testing.T, tg *target, start uint64) {
	t.Helper()
	if _, err := io.WriteString(tg.stdin, "exit\n"); err != nil {
		t.Fatal(err)
	}
	fs := proctarget.HostProcFS()
	for deadline := time.Now().Add(10 * time.Second); !fs.Ended(tg.pid(), start); time.Sleep(50 * time.Microsecond) {
		if time.Now().After(deadline) {
			t.Fatal("the target has not ended within 10s")
		}
	}
}

// checkLingering requires the one connection the target left in FIN_WAIT2
// (drainLinger) in the final snapshot, still named after it.
func checkLingering(t *testing.T, pid uint32, finals []*types.TcpStateEvent, before, after drainRecords) {
	t.Helper()
	var left []uint64
	for _, f := range finals {
		if f.Pid == pid && f.Newstate == drainFinWait2 && !before.closed[f.Sk] && !after.closed[f.Sk] {
			left = append(left, f.Sk)
		}
	}
	t.Logf("own records after the mark: %d; sockets closed on their own before and after it: %d and %d",
		after.own, len(before.closed), len(after.closed))
	if len(left) != 1 || !before.closing[left[0]] {
		t.Errorf("sockets %v left in FIN_WAIT2 by the target, want the one that lingers", left)
	}
}

// checkDrainLosses requires no lost record. Skipped runs (Missed) are not
// in Total, and summed over all programs: checkCloses reads the one that
// matters, per program and over the test's own window.
func checkDrainLosses(t *testing.T, tr *ibpf.Tracer) {
	t.Helper()
	l, err := tr.Losses()
	t.Logf("losses %+v", l)
	if err != nil || l.Total() != 0 {
		t.Errorf("losses %+v, %v; want none", l, err)
	}
}

// drainCloseMax bounds the wait for the target's connections to close on
// their own. Each closes once the holder's kernel has acknowledged its
// FIN, which takes milliseconds, or, if that came while its close() still
// owned the socket, after drainFinTimeout; the bound only keeps a lost
// close from hanging the test.
const drainCloseMax = 15 * time.Second

// waitCloses goes on collecting pid's records after the mark until all
// connections but the lingering one have closed, counting those closed
// before it, or until drainCloseMax has passed.
func (got *drainRecords) waitCloses(tr *ibpf.Tracer, pid uint32, before drainRecords) {
	deadline := time.After(drainCloseMax)
	for closedOf(before, *got) < drainConns-1 {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return
			}
			for _, rec := range batch {
				got.add(pid, rec)
			}
		case <-deadline:
			return
		}
	}
}

// closedOf is how many of the target's sockets were seen to close.
func closedOf(before, after drainRecords) int {
	n := len(before.closed)
	for sk := range after.closed {
		if !before.closed[sk] {
			n++
		}
	}
	return n
}

// checkCloses judges the closes of every connection but the lingering one
// (drainCloseVerdict): a plain failure fails t, an inconclusive verdict is
// logged and returned. It names each socket of the target that has records
// but no close, with its state in finals, the final snapshot, or that it
// is not in there, and logs the runs skipped in the attempt's window.
func checkCloses(t *testing.T, before, after drainRecords, finals []*types.TcpStateEvent, skips drainSkips) (drainVerdict, string) {
	t.Helper()
	states := map[uint64]int32{}
	for _, f := range finals {
		states[f.Sk] = f.Newstate
	}
	seen := maps.Clone(before.seen)
	maps.Copy(seen, after.seen)
	for sk := range seen {
		switch state, ok := states[sk]; {
		case before.closed[sk] || after.closed[sk]:
		case ok:
			t.Logf("socket %#x: no close seen, in state %d at the end", sk, state)
		default:
			t.Logf("socket %#x: no close seen, not in the final snapshot", sk)
		}
	}
	if len(seen) < drainConns {
		t.Logf("%d of the target's %d connections left no record at all", drainConns-len(seen), drainConns)
	}
	t.Logf("closes seen: %d of %d; runs skipped in the attempt's window, per program: %v",
		closedOf(before, after), drainConns-1, skips)
	v, msg := drainCloseVerdict(closedOf(before, after), drainConns-1, skips)
	switch v {
	case drainVerdictFailed:
		t.Error(msg)
	case drainVerdictInconclusive:
		t.Log(msg)
	}
	return v, msg
}

// drainCloseProgram makes the target's sockets' state records, their
// closes among them (sock.c). Once a socket has a record, its entry in
// sock_owner_map is proven, and nothing but this program's own runs stands
// between it and the close record: a skipped run of it, which the kernel
// counts only as the program's recursion misses, is the one way the
// kernel can lose a close without counting a lost record.
const drainCloseProgram = "handle_inet_sock_set_state"

// drainSkipPrograms are the programs whose skipped runs the test reads
// over its own window: drainCloseProgram, which decides, and the
// dispatchers, which registered the sockets (connect's enter) and are
// only logged. A dispatcher's skips count every syscall of every process
// on that CPU, and none of a socket that has records can be missing for
// one.
var drainSkipPrograms = []string{drainCloseProgram, "handle_raw_sys_enter", "handle_raw_sys_exit"}

// drainSkips are runs the kernel skipped, per program.
type drainSkips map[string]uint64

// readDrainSkips reads tr's skipped runs of drainSkipPrograms so far.
func readDrainSkips(t *testing.T, tr *ibpf.Tracer) drainSkips {
	t.Helper()
	got := drainSkips{}
	for _, p := range drainSkipPrograms {
		n, err := tr.ProgramMisses(p)
		if err != nil {
			t.Fatal(err)
		}
		got[p] = n
	}
	return got
}

// since is the runs skipped after from, per program.
func (s drainSkips) since(from drainSkips) drainSkips {
	got := drainSkips{}
	for p, n := range s {
		got[p] = n - from[p]
	}
	return got
}

// drainVerdict is how an attempt's closes are judged. The zero value is
// none at all - an attempt that ended before its closes were judged - so
// that it can never read as a pass.
type drainVerdict int

const (
	drainVerdictNone drainVerdict = iota
	drainVerdictPass
	drainVerdictInconclusive
	drainVerdictFailed
)

// drainCloseVerdict judges the closes seen of the want expected, and says
// why when not all came. Each skipped run of drainCloseProgram loses at
// most one record, and the count includes runs for other processes'
// sockets: only when the window holds at least as many skips as closes are
// missing can they explain the loss, and then the attempt measured
// nothing and is INCONCLUSIVE - never a pass, and never a skip, which the
// gate would count as a pass. Fewer skips leave closes unexplained, and
// skips of other programs cannot have lost a close: those fail plainly.
// A kernel that counts no skips of a tracepoint program (ProgramMisses)
// reads 0, and every missing close then fails plainly.
func drainCloseVerdict(closed, want int, skips drainSkips) (drainVerdict, string) {
	if closed >= want {
		return drainVerdictPass, ""
	}
	missing, n := want-closed, skips[drainCloseProgram]
	switch {
	case n >= uint64(missing):
		return drainVerdictInconclusive, fmt.Sprintf(
			"INCONCLUSIVE, not a pass: %d of %d closes seen, and the kernel skipped %s of %s meanwhile",
			closed, want, drainRuns(n), drainCloseProgram)
	case n != 0:
		return drainVerdictFailed, fmt.Sprintf(
			"%d of %d closes seen; the kernel skipped only %s of %s, which can't explain %d",
			closed, want, drainRuns(n), drainCloseProgram, missing)
	}
	return drainVerdictFailed, fmt.Sprintf("%d of %d closes seen, and the kernel counted no skipped run of %s",
		closed, want, drainCloseProgram)
}

// drainRuns counts n skipped runs in words: "1 run", "4 runs".
func drainRuns(n uint64) string {
	if n == 1 {
		return "1 run"
	}
	return fmt.Sprintf("%d runs", n)
}

// startOnCPUs starts cmd from a thread that may run on cpus only and ends
// after the start. The new process inherits the thread's CPUs, and every
// thread it makes does: no part of it, its exit included, runs elsewhere.
func startOnCPUs(cmd *exec.Cmd, cpus *unix.CPUSet) error {
	started := make(chan error)
	go onThrowawayThread(func() {
		err := unix.SchedSetaffinity(0, cpus)
		if err == nil {
			err = cmd.Start()
		}
		started <- err
	})
	return <-started
}

// startDrainProcess starts the test binary with env, as one of
// TestDrainMarkAfterEnd's processes, on cpus only if they are given.
func startDrainProcess(t *testing.T, env string, attr *syscall.SysProcAttr, cpus *unix.CPUSet) *target {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), env)
	cmd.Stderr, cmd.SysProcAttr = os.Stderr, attr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	start := cmd.Start
	if cpus != nil {
		start = func() error { return startOnCPUs(cmd, cpus) }
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	return &target{cmd: cmd, stdin: stdin, acks: bufio.NewScanner(stdout)}
}

// drainRecords are a target's records: opens of probePath, exits of the
// whole group, and how many are its own, which its sockets' state changes
// are not. seen are the sockets with any state record, closing those its
// exit closed (to FIN_WAIT1), closed those that went on to TCP_CLOSE.
type drainRecords struct {
	opens, groupDead, own int
	seen, closing, closed map[uint64]bool
}

// drainRecordsOf collects pid's records up to the mark, or, without one,
// for half a second.
func drainRecordsOf(t *testing.T, tr *ibpf.Tracer, pid uint32, mark bool) drainRecords {
	t.Helper()
	got := drainRecords{seen: map[uint64]bool{}, closing: map[uint64]bool{}, closed: map[uint64]bool{}}
	wait := 500 * time.Millisecond
	if mark {
		wait = 5 * time.Second
	}
	for deadline := time.After(wait); ; {
		select {
		case batch := <-tr.Records():
			for _, rec := range batch {
				if _, ok := rec.(ibpf.DrainMark); ok {
					return got
				}
				got.add(pid, rec)
			}
		case <-deadline:
			if mark {
				t.Fatal("no mark within 5s")
			}
			return got
		}
	}
}

// add counts rec if it is pid's. Every kind a process makes itself has a
// field Pid, as its sockets' records do.
func (got *drainRecords) add(pid uint32, rec any) {
	f := reflect.Indirect(reflect.ValueOf(rec)).FieldByName("Pid")
	if !f.IsValid() || uint32(f.Uint()) != pid {
		return
	}
	switch r := rec.(type) {
	case *types.TcpStateEvent:
		got.seen[r.Sk] = true
		if r.Newstate == drainFinWait1 {
			got.closing[r.Sk] = true
		}
		if r.Newstate == drainClose {
			got.closed[r.Sk] = true
		}
		return
	case *types.OpenEvent:
		if types.StringValue(r.Filename[:]) == probePath {
			got.opens++
		}
	case *types.ProcessExitEvent:
		if r.GroupDead != 0 {
			got.groupDead++
		}
	}
	got.own++
}

// opensUntilMark counts pid's opens of probePath up to the next mark.
func opensUntilMark(t *testing.T, tr *ibpf.Tracer, pid uint32) int {
	t.Helper()
	opens := 0
	deadline := time.After(5 * time.Second)
	for {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				t.Fatal("records closed before the mark")
			}
			for _, rec := range batch {
				switch r := rec.(type) {
				case ibpf.DrainMark:
					return opens
				case *types.OpenEvent:
					if r.Pid == pid && types.StringValue(r.Filename[:]) == probePath {
						opens++
					}
				}
			}
		case <-deadline:
			t.Fatalf("no mark within 5s, after %d opens", opens)
		}
	}
}
