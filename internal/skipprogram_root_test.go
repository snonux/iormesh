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
// and a task inside a bpf() map syscall raises it
// (bpf_disable_instrumentation). So two threads share one CPU: one updates
// a BPF map in a tight loop - it spends most of its time inside the guard -
// and the other, in a private network namespace (the loopback traffic is
// nobody else's, and the host's sockets are not in the way), sleeps a
// little and then connects and closes a TCP connection. When the
// inet_sock_set_state tracepoint fires on that CPU while the first thread
// is inside the guard, handle_inet_sock_set_state is not run at all: its
// recursion_misses count rises, which is what the connection's lost
// FIN_WAIT2 and CLOSE records are (docs/schema.md).
// Root only; listed in gatecmd.RootBPFTests.
//
// The forcing depends on timing, and no way without timing was found
// (task gu4; reasoned from what holds the guard, decision #67, not from
// a search of the kernel): a BPF program cannot make the kernel change a
// TCP state or enter a syscall while it runs, and no bpf() map call is
// known to do so inside the guard, so the tracepoint has to fire from
// another context that interrupts the holder. What is known of that
// timing (decision #67 has the kernel sources):
//   - No kernel's code keeps a task from being preempted while it holds
//     the guard in a map call; whether it is preempted is the kernel's
//     preemption model. And in every model a tracepoint that fires from
//     an interrupt on that CPU while the guard is held is skipped.
//   - Linux 7.3 (the laptop, preemption "full (lazy)"): the holder is
//     preempted inside the guard. Measured in task gu4, 30 runs alone and
//     30 beside a loop of go test: 60 of 60 saw a skip, the first after
//     8 ms to 1.5 s (median 0.24 s alone, 0.23 s loaded), against the
//     bound of skipForcingBound. The holder is what makes it fast, not
//     what makes it possible: without it the first skip came after 1 to
//     12 s (four runs), the tracer's own programs holding the guard.
//   - el9 (Rocky 9.9, 5.14): the default preemption mode is "voluntary",
//     so the holder is likely not preempted there and the skip comes
//     from interrupt context; which way it comes is not measured. How
//     long it needs is (task 4v4, a 4-CPU KVM guest, 11 runs): 8 saw a
//     skip, the first after 3.5 to 28.7 s (median 21.5 s), and 3 saw
//     none in skipForcingBound and failed as INCONCLUSIVE. So the bound
//     is at its edge there (task 5v4; docs/testing/el9/review-fixes.md).
//
// So a run that forces no skip proves nothing about the tracer, and the
// tracer can do nothing about it: whether the kernel skips is the
// kernel's scheduling. Such a run fails as INCONCLUSIVE - it never
// passes, since nothing was named, and it is not skipped, because the
// root gate has to show that the check did not happen.

// skipForcingBound is how long the test connects beside the guard holder
// before it gives up as inconclusive: 20 times the slowest first skip
// measured with the holder (see above).
const skipForcingBound = 30 * time.Second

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
// It returns how many connections it made.
func connectsInPrivateNetns(cpu int, timeout time.Duration, enough func() bool) (int, error) {
	runtime.LockOSThread()
	// The thread's namespace is not restored: it is thrown away with the
	// thread instead of being handed back to the Go runtime.
	var set unix.CPUSet
	set.Set(cpu)
	if err := unix.SchedSetaffinity(0, &set); err != nil {
		return 0, err
	}
	if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
		return 0, err
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return 0, errors.New("ip link set lo up: " + err.Error() + ": " + string(out))
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	deadline, made := time.Now().Add(timeout), 0
	for time.Now().Before(deadline) && !enough() {
		time.Sleep(100 * time.Microsecond)
		c, err := net.DialTCP("tcp4", nil, ln.Addr().(*net.TCPAddr))
		if err != nil {
			return made, err
		}
		s, err := ln.AcceptTCP()
		if err != nil {
			return made, err
		}
		_ = c.Close()
		_ = s.Close()
		made++
	}
	return made, nil
}

// skipForcing is what one forcing of skipped runs did: how long it
// connected, over how many connections, and the program's skips when it
// stopped.
type skipForcing struct {
	took        time.Duration
	connections int
	missed      uint64
}

// forceSkips runs the guard holder and the connecting thread on one CPU
// until the kernel has skipped program once or skipForcingBound is over.
// A failure of the forcing itself (the map, the namespace, the sockets)
// fails the test; having forced nothing does not, the caller judges it.
func forceSkips(t *testing.T, tr *ibpf.Tracer, program string) skipForcing {
	t.Helper()
	cpu := runtime.NumCPU() - 1
	stop, holderDone := make(chan struct{}), make(chan error, 1)
	go guardHolder(cpu, stop, holderDone)
	// The connecting thread is a goroutine of its own: it ends pinned and
	// in the private namespace, and is thrown away with its goroutine.
	var f skipForcing
	connectDone := make(chan error, 1)
	go func() {
		start := time.Now()
		made, err := connectsInPrivateNetns(cpu, skipForcingBound, func() bool {
			n, err := tr.ProgramMisses(program)
			return err != nil || n > 0
		})
		f.took, f.connections = time.Since(start), made
		connectDone <- err
	}()
	err := <-connectDone
	close(stop)
	if err != nil {
		t.Fatalf("connecting in a private namespace: %v", err)
	}
	if err := <-holderDone; err != nil {
		t.Fatalf("map updates: %v", err)
	}
	if f.missed, err = tr.ProgramMisses(program); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestSkippedProgramNamed: with runs of handle_inet_sock_set_state skipped
// for real, the tracer's losses name that program with its own count, the
// per-program counts add up to the total, and the program's count agrees
// with what ProgramMisses reads. When the kernel skipped no run within
// skipForcingBound the test fails as INCONCLUSIVE (see the top of the
// file): it passes only after it has seen the program named.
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
	forced := forceSkips(t, tr, program)
	l, err := tr.Losses()
	if err != nil {
		t.Fatal(err)
	}
	if forced.missed == 0 {
		t.Fatalf("INCONCLUSIVE: the kernel skipped no run of %s in %v over %d connections beside the guard holder, so nothing was checked; skips seen: %+v",
			program, forced.took.Round(time.Millisecond), forced.connections, l.Skipped)
	}
	t.Logf("first skip of %s after %v and %d connections", program, forced.took.Round(time.Millisecond), forced.connections)
	missed, err := tr.ProgramMisses(program)
	if err != nil {
		t.Fatal(err)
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
