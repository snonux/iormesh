package internal_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
)

// TestBlockedReadBegunBeforeTracing (decision #63, task 2s4) shows from
// the real kernel what bq4's el9 run 3 saw in its a2 session: a thread
// blocked in a read when the tracer attaches returns from it with an exit
// whose enter no program saw - the call began before either dispatcher
// was attached, so the order of the two (dispatch.go) does not matter.
// The child (this test binary, inflightChildMain) blocks in read(2) on
// its stdin; the test waits until the kernel shows the thread in that
// read, opens the tracer, and then lets the read return and the child
// make a second read inside the session. The first read's exit counts as
// a call begun before tracing, not as an unpaired exit, and makes no
// event; the second pairs as always. A read the kernel restarted after a
// signal is a row of its own with a restart code (decision #76) and no
// call of the child's, so it is not counted; the child runs without the
// Go runtime's preemption signal, which caused one once (a release gate,
// 2026-12-11: ret -512 ERESTARTSYS, then the read again with 3 bytes).
// Root only.
func TestBlockedReadBegunBeforeTracing(t *testing.T) {
	requireRoot(t)
	child := startInflightChild(t)
	child.awaitBlockedRead(t)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{child.pid()}, NoAggregation: true,
		Probes: append([]ibpf.Probe{
			{Program: "handle_sys_enter_read", Category: "syscalls", Event: "sys_enter_read"},
			{Program: "handle_sys_exit_read", Category: "syscalls", Event: "sys_exit_read"},
		}, ibpf.ControlProbes()...)})
	log := collectRecords(tr)
	child.step(t, "1\n") // ends the read the thread was blocked in
	child.step(t, "22\n")
	child.wait(t)
	c, evs := log.correlated(t)
	if c.Unpaired() != 0 || c.BeforeTracing() != 1 {
		t.Fatalf("unpaired exits %d, calls begun before tracing %d; want 0 and 1",
			c.Unpaired(), c.BeforeTracing())
	}
	var reads []schema.Event
	for _, e := range evs {
		if e.PID == child.pid() && e.TID == child.tid && e.Event == schema.KindRead && !schema.Restarted(e.Ret) {
			reads = append(reads, e)
		}
	}
	if len(reads) != 1 || reads[0].FD != 0 || reads[0].Ret != 3 {
		t.Fatalf("reads of the child's thread %+v, want the second one alone (fd 0, 3 bytes)", reads)
	}
}

// inflightChildEnv makes the test binary the child of
// TestBlockedReadBegunBeforeTracing (TestMain dispatches it).
const inflightChildEnv = "IORMESH_INFLIGHT_CHILD"

// inflightChildMain prints its thread's id, then makes two reads of its
// stdin on that thread, each acknowledged with a line: the first starts
// before the tracer attaches, the second inside the session.
func inflightChildMain() int {
	runtime.LockOSThread()
	fmt.Println(unix.Gettid())
	buf := make([]byte, 64)
	for range 2 {
		if _, err := unix.Read(0, buf); err != nil {
			return 1
		}
		fmt.Println("ok")
	}
	return 0
}

// inflightChild is the running child, its reading thread and its pipes.
type inflightChild struct {
	cmd *exec.Cmd
	in  *os.File
	out *bufio.Reader
	tid uint32
}

func startInflightChild(t *testing.T) *inflightChild {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), inflightChildEnv+"=1", "GODEBUG=asyncpreemptoff=1")
	cmd.Stderr = os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = r
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	_ = r.Close()
	c := &inflightChild{cmd: cmd, in: w, out: bufio.NewReader(stdout)}
	t.Cleanup(func() {
		_ = w.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	line, err := c.out.ReadString('\n')
	tid, perr := strconv.ParseUint(strings.TrimSpace(line), 10, 32)
	if err != nil || perr != nil {
		t.Fatalf("child's tid line %q: %v %v", line, err, perr)
	}
	c.tid = uint32(tid)
	return c
}

func (c *inflightChild) pid() uint32 { return uint32(c.cmd.Process.Pid) }

// awaitBlockedRead waits until the kernel shows the child's thread inside
// read(2) on fd 0: /proc/<pid>/task/<tid>/syscall then starts with read's
// number and the fd. Up to 10 s.
func (c *inflightChild) awaitBlockedRead(t *testing.T) {
	t.Helper()
	path := fmt.Sprintf("/proc/%d/task/%d/syscall", c.pid(), c.tid)
	want := fmt.Sprintf("%d 0x0 ", unix.SYS_READ)
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, err := os.ReadFile(path)
		if err == nil && strings.HasPrefix(string(b), want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child's thread not blocked in read(0) after 10 s: %q %v", b, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// step writes one line to the child and waits for its acknowledgement.
func (c *inflightChild) step(t *testing.T, line string) {
	t.Helper()
	if _, err := c.in.WriteString(line); err != nil {
		t.Fatalf("write to the child: %v", err)
	}
	if ack, err := c.out.ReadString('\n'); err != nil || ack != "ok\n" {
		t.Fatalf("child's ack %q: %v", ack, err)
	}
}

func (c *inflightChild) wait(t *testing.T) {
	t.Helper()
	if err := c.cmd.Wait(); err != nil {
		t.Fatalf("child: %v", err)
	}
}
