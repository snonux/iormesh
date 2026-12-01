package internal_test

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"syscall"
	"testing"
	"time"

	ibpf "iormesh/internal/bpf"
	proctarget "iormesh/internal/target"
	"iormesh/internal/types"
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
// Its connections may still change state on their own. One is left in
// FIN_WAIT2: it never reports a close, and only the final snapshot shows
// it, still named after the target.
func TestDrainMarkAfterEnd(t *testing.T) {
	requireRoot(t)
	holder := startDrainProcess(t, drainHoldEnv+"=1", &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET})
	if !holder.acks.Scan() {
		t.Fatalf("the holder names no port: %v", holder.acks.Err())
	}
	tg := startDrainProcess(t, fmt.Sprintf("%s=%d %s", drainChildEnv, holder.pid(), holder.acks.Text()), nil)
	pid, fs := tg.pid(), proctarget.HostProcFS()
	st, err := fs.Stat(pid)
	if err != nil {
		t.Fatal(err)
	}
	tr := openTracer(t, pid)
	tg.poke(t)
	if _, err := io.WriteString(tg.stdin, "exit\n"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !fs.Ended(pid, st.StartNS); time.Sleep(50 * time.Microsecond) {
		if time.Now().After(deadline) {
			t.Fatal("the target has not ended within 10s")
		}
	}
	if err := tr.MarkDrain(); err != nil {
		t.Fatal(err)
	}
	before := drainRecordsOf(t, tr, pid, true)
	if before.opens != drainFiles || before.groupDead == 0 || len(before.closing) != drainConns {
		t.Errorf("before the mark: %d opens, %d exit records of the group, %d sockets closing; want %d, at least 1, %d",
			before.opens, before.groupDead, len(before.closing), drainFiles, drainConns)
	}
	after := drainRecordsOf(t, tr, pid, false)
	if after.own != 0 || len(after.closing) != 0 {
		t.Errorf("after the mark: %d records of the target's own, %d of its sockets closed by it; want none",
			after.own, len(after.closing))
	}
	finals, err := tr.FinalSockets()
	if err != nil {
		t.Fatal(err)
	}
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
	// Runs the kernel skipped, anywhere on the host, are not in Total: a
	// socket's own closing may be missing for one (sock_owner_map).
	l, err := tr.Losses()
	t.Logf("losses %+v", l)
	if err != nil || l.Total() != 0 {
		t.Errorf("losses %+v, %v; want none", l, err)
	}
}

// startDrainProcess starts the test binary with env, as one of
// TestDrainMarkAfterEnd's processes.
func startDrainProcess(t *testing.T, env string, attr *syscall.SysProcAttr) *target {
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
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	return &target{cmd: cmd, stdin: stdin, acks: bufio.NewScanner(stdout)}
}

// drainRecords are a target's records: opens of probePath, exits of the
// whole group, and how many are its own, which its sockets' state changes
// are not. closing are the sockets its exit closed (to FIN_WAIT1), closed
// those that went on to TCP_CLOSE.
type drainRecords struct {
	opens, groupDead, own int
	closing, closed       map[uint64]bool
}

// drainRecordsOf collects pid's records up to the mark, or, without one,
// for half a second.
func drainRecordsOf(t *testing.T, tr *ibpf.Tracer, pid uint32, mark bool) drainRecords {
	t.Helper()
	got := drainRecords{closing: map[uint64]bool{}, closed: map[uint64]bool{}}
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
