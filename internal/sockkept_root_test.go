package internal_test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// A TCP state change is recorded although bpf_prog_active is raised on its
// CPU (task nu4, decision #71). The forcing is the one
// TestSkippedProgramNamed had until then (task 5v4;
// skipprogram_root_test.go has the guard holder and the steering): a
// guard holder pinned to one CPU and a private loopback whose receive side
// is steered to that CPU, so the state changes a received segment causes
// fire in softirq on top of the holder. Here the connections are a traced
// process's, a child of the test (a tracer does not trace its own
// process), and the holder is a thread of the test. Root only; listed in
// gatecmd.RootBPFTests.

// keptChildEnv makes the test binary the connecting child of
// TestSockStateKeptBesideGuardHolder (TestMain dispatches it); its value is
// the guard holder's CPU. keptSysfsEnv names the empty directory the child
// mounts its private sysfs on; the test owns and removes it.
const (
	keptChildEnv = "IORMESH_KEPT_CHILD"
	keptSysfsEnv = "IORMESH_KEPT_SYSFS"
)

// keptConnections is how many connections the child makes beside the guard
// holder. Each has two traced sockets, the connecting and the accepted
// one, so twice as many CLOSE records are due.
const keptConnections = 100

// keptChildMain waits for a line on stdin, makes keptConnections
// connections over a private loopback steered to the holder's CPU
// (connectsSteered), on the CPUs it may use but that one, and prints how
// many it made.
func keptChildMain(holderCPU string) int {
	holder, err := strconv.Atoi(holderCPU)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kept child:", err)
		return 1
	}
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		return 1
	}
	var others unix.CPUSet
	if err := unix.SchedGetaffinity(0, &others); err != nil {
		fmt.Fprintln(os.Stderr, "kept child:", err)
		return 1
	}
	others.Clear(holder)
	made, done := 0, make(chan error, 1)
	go onThrowawayThread(func() {
		asked := 0
		made, err = connectsSteered(&others, holder, os.Getenv(keptSysfsEnv), skipForcingBound, func() bool {
			asked++
			return asked > keptConnections
		})
		done <- err
	})
	if err := <-done; err != nil {
		fmt.Fprintln(os.Stderr, "kept child:", err)
		return 1
	}
	fmt.Println(made)
	return 0
}

// keptChild is the started child: run lets it go and returns how many
// connections it made.
type keptChild struct {
	pid uint32
	run func() (int, error)
}

// startKeptChild starts the connecting child for the guard holder's CPU;
// it waits for run before it does anything.
func startKeptChild(t *testing.T, holder int) keptChild {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), keptChildEnv+"="+strconv.Itoa(holder), keptSysfsEnv+"="+t.TempDir())
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	return keptChild{pid: uint32(cmd.Process.Pid), run: func() (int, error) {
		if _, err := stdin.Write([]byte("go\n")); err != nil {
			return 0, err
		}
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil {
			return 0, fmt.Errorf("the child's connection count: %w", err)
		}
		return strconv.Atoi(strings.TrimSpace(line))
	}}
}

// countCloses counts, until the tracer closes, the state records of pid's
// sockets that report TCP_CLOSE, and releases every batch.
func countCloses(tr *ibpf.Tracer, pid uint32) *atomic.Int64 {
	var closes atomic.Int64
	go func() {
		for batch := range tr.Records() {
			for _, rec := range batch {
				if ev, ok := rec.(*types.TcpStateEvent); ok && ev.Pid == pid && ev.Newstate == drainClose {
					closes.Add(1)
				}
			}
			tr.Release(batch)
		}
	}()
	return &closes
}

// connectBesideHolder runs the guard holder on holder, on a thread of the
// test, and once it holds the guard lets child make its connections. It
// returns how many the child made and what the holder did.
func connectBesideHolder(t *testing.T, child keptChild, holder int) (int, guardHeld) {
	t.Helper()
	stop, walking, holderDone := make(chan struct{}), make(chan struct{}), make(chan guardHeld, 1)
	go onThrowawayThread(func() { guardHolder(holder, stop, walking, holderDone) })
	select {
	case <-walking:
	case held := <-holderDone:
		t.Fatalf("the guard holder ended before its first batch call: %v", held.err)
	}
	made, err := child.run()
	close(stop)
	held := <-holderDone
	if err != nil {
		t.Fatalf("the child's connections over the steered loopback: %v", err)
	}
	if held.err != nil {
		t.Fatalf("batch calls on the guard holder's map: %v", held.err)
	}
	return made, held
}

// TestSockStateKeptBesideGuardHolder: every socket of the child's
// connections has its CLOSE record, although the last transitions of both
// (FIN_WAIT2 or LAST_ACK to CLOSE) fire in softirq on the guard holder's
// CPU. As a classic tracepoint program handle_inet_sock_set_state was not
// run there (trace_call_bpf runs no program while bpf_prog_active is
// raised) and the records were lost, counted only as its skipped runs; as
// a raw tracepoint program it does not go through trace_call_bpf.
func TestSockStateKeptBesideGuardHolder(t *testing.T) {
	holder, _ := skipForcingCPUs(t)
	child := startKeptChild(t, holder)
	tr := openTracer(t, child.pid)
	closes := countCloses(tr, child.pid)
	made, held := connectBesideHolder(t, child, holder)
	want := int64(2 * made)
	for deadline := time.Now().Add(5 * time.Second); closes.Load() < want && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	const program = "handle_inet_sock_set_state"
	missed, err := tr.ProgramMisses(program)
	if err != nil {
		t.Fatal(err)
	}
	l, err := tr.Losses()
	if err != nil {
		t.Fatal(err)
	}
	if got := closes.Load(); got != want || made == 0 {
		t.Fatalf("%d of %d CLOSE records of %d connections steered to the guard holder's CPU %d arrived (%d batch calls in %v); the kernel skipped %d runs of %s; losses: %+v",
			got, want, made, holder, held.walks, held.took.Round(time.Millisecond), missed, program, l)
	}
	t.Logf("%d CLOSE records of %d connections beside %d batch calls of the guard holder on CPU %d (%v); skipped runs of %s: %d",
		want, made, held.walks, holder, held.took.Round(time.Millisecond), program, missed)
}
