package internal_test

import (
	"errors"
	"net"
	"os/exec"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"

	"git.buetow.org/iormesh/internal/schema"
)

// Skipped runs, per program (task hs4), forced for real. The kernel skips
// a classic tracepoint program while bpf_prog_active is raised on the CPU,
// and a task inside a bpf() map syscall raises it (bpf_disable_instrumentation)
// and can be preempted there. So two threads share one CPU: one updates a
// BPF map in a tight loop - it spends most of its time inside the guard -
// and the other, in a private network namespace (the loopback traffic is
// nobody else's, and the host's sockets are not in the way), sleeps a
// little and then connects and closes a TCP connection. Each wake-up of the
// second thread preempts the first one, often inside the guard, and the
// inet_sock_set_state tracepoint it hits then runs handle_inet_sock_set_state
// not at all: its recursion_misses count rises, which is what the
// connection's lost FIN_WAIT2 and CLOSE records are (docs/schema.md).
// Root only; listed in gatecmd.RootBPFTests.

// guardHolder updates a hash map in a loop on cpu until stop closes: the
// thread is pinned, so every preemption of it is on that CPU.
func guardHolder(cpu int, stop <-chan struct{}, done chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	done <- func() error {
		var set unix.CPUSet
		set.Set(cpu)
		if err := unix.SchedSetaffinity(0, &set); err != nil {
			return err
		}
		// union bpf_attr's BPF_MAP_CREATE and BPF_MAP_*_ELEM members.
		create := struct{ typ, key, value, max, flags uint32 }{unix.BPF_MAP_TYPE_HASH, 8, 8, 1024, 0}
		fd, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_MAP_CREATE, uintptr(unsafe.Pointer(&create)), unsafe.Sizeof(create))
		if errno != 0 {
			return errno
		}
		defer func() { _ = unix.Close(int(fd)) }()
		var key, value uint64
		elem := struct {
			fd, pad    uint32
			key, value uint64
			flags      uint64
		}{fd: uint32(fd), key: uint64(uintptr(unsafe.Pointer(&key))), value: uint64(uintptr(unsafe.Pointer(&value)))}
		for {
			select {
			case <-stop:
				return nil
			default:
			}
			for range 256 {
				key = (key + 1) % 1024
				if _, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_MAP_UPDATE_ELEM, uintptr(unsafe.Pointer(&elem)), unsafe.Sizeof(elem)); errno != 0 {
					return errno
				}
			}
		}
	}()
}

// connectsInPrivateNetns pins the calling thread to cpu, moves it into a
// network namespace of its own, and connects and closes TCP connections
// there, each after a short sleep, until enough returns true or timeout.
func connectsInPrivateNetns(cpu int, timeout time.Duration, enough func() bool) error {
	runtime.LockOSThread()
	// The thread's namespace is not restored: it is thrown away with the
	// thread instead of being handed back to the Go runtime.
	var set unix.CPUSet
	set.Set(cpu)
	if err := unix.SchedSetaffinity(0, &set); err != nil {
		return err
	}
	if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
		return err
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return errors.New("ip link set lo up: " + err.Error() + ": " + string(out))
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && !enough() {
		time.Sleep(100 * time.Microsecond)
		c, err := net.DialTCP("tcp4", nil, ln.Addr().(*net.TCPAddr))
		if err != nil {
			return err
		}
		s, err := ln.AcceptTCP()
		if err != nil {
			return err
		}
		_ = c.Close()
		_ = s.Close()
	}
	return nil
}

// TestSkippedProgramNamed: with runs of handle_inet_sock_set_state skipped
// for real, the tracer's losses name that program with its own count, the
// per-program counts add up to the total, and the program's count agrees
// with what ProgramMisses reads.
func TestSkippedProgramNamed(t *testing.T) {
	requireRoot(t)
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("needs ip to bring the private namespace's loopback up")
	}
	if runtime.NumCPU() < 2 {
		t.Skip("needs a CPU to pin both threads to, with others for the test")
	}
	tr := openTracer(t, uint32(unix.Getpid()))
	go func() {
		for batch := range tr.Records() {
			tr.Release(batch)
		}
	}()
	const program = "handle_inet_sock_set_state"
	cpu := runtime.NumCPU() - 1
	stop, holderDone := make(chan struct{}), make(chan error, 1)
	go guardHolder(cpu, stop, holderDone)
	connectDone := make(chan error, 1)
	go func() {
		connectDone <- connectsInPrivateNetns(cpu, 30*time.Second, func() bool {
			n, err := tr.ProgramMisses(program)
			return err != nil || n > 0
		})
	}()
	if err := <-connectDone; err != nil {
		close(stop)
		t.Fatalf("connecting in a private namespace: %v", err)
	}
	close(stop)
	if err := <-holderDone; err != nil {
		t.Fatalf("map updates: %v", err)
	}
	l, err := tr.Losses()
	if err != nil {
		t.Fatal(err)
	}
	missed, err := tr.ProgramMisses(program)
	if err != nil {
		t.Fatal(err)
	}
	if missed == 0 {
		t.Fatalf("no skipped run of %s in 30s; skips seen: %+v", program, l.Skipped)
	}
	var sum, named uint64
	for _, s := range l.Skipped {
		sum += s.Runs
		if s.Program == program {
			named = s.Runs
		}
	}
	// The counter may have grown between the two reads, never shrunk.
	if named == 0 || named > missed || sum != l.Missed {
		t.Fatalf("losses name %+v (total %d); %s was skipped %d times", l.Skipped, l.Missed, program, missed)
	}
	if schema.SkipEffect(program) == "" {
		t.Fatalf("no effect text for %s", program)
	}
	t.Logf("%s skipped %d times; all programs: %+v", program, named, l.Skipped)
	logLossPollCost(t, tr)
}

// logLossPollCost logs what one loss poll costs with the tracer's
// programs attached (task hs4): Losses() reads every attached program's
// recursion misses and names the skipped ones. It is logged, not asserted:
// the figure is the cost of the 200 ms poll.
func logLossPollCost(t *testing.T, tr *ibpf.Tracer) {
	t.Helper()
	const polls = 2000
	start := time.Now()
	for range polls {
		if _, err := tr.Losses(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("one loss poll: %v on average over %d polls", time.Since(start)/polls, polls)
}
