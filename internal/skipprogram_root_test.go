package internal_test

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"

	"git.buetow.org/iormesh/internal/schema"
)

// Skipped runs, per program (task hs4), forced for real.
//
// Which skip (task nu4, decision #71). handle_inet_sock_set_state is a raw
// tracepoint program: the host-wide guard (bpf_prog_active) no longer
// stops it, and the classic programs that are left (the dispatchers, exec,
// exit, host mode's fork program) all run in their task's own context, so
// skipping one needs a guard holder that lost the CPU inside the guard,
// which voluntary preemption (el9) gives rarely (tasks 4v4 and 5v4: 7
// and 2 runs of 10 saw one in 30 s). What can be forced in every
// preemption model is the skip that is left for the raw program: el9's
// kernel and current ones give a raw tracepoint program a guard of its
// own, per program and CPU (prog->active in __bpf_trace_run), and skip and
// count a run that starts on a CPU where a run of the same program is
// under way. Two threads on different CPUs make that happen:
//   - The state spinner (stateSpinner), pinned to one CPU, takes a socket
//     of its own through LISTEN and CLOSE again and again, so the program
//     runs on that CPU in the thread's own context, twice a round, a
//     round taking 1.5 to 3.4 microseconds on the laptop and 1 to 9 in
//     the el9 guest.
//   - The connecting thread, on the other CPUs, has a network namespace
//     of its own (the loopback traffic is nobody else's, and the host's
//     sockets are not in the way) and sets its loopback's receive packet
//     steering (rps_cpus) to the spinner's CPU. Then a segment it sends is
//     not processed on its own CPU after the send, as loopback does
//     without steering, but queued to the spinner's CPU and processed
//     there in a softirq, which an interrupt (the steering's IPI) starts
//     on top of whatever runs there: the spinner, now and then inside the
//     program. The TCP state changes a received segment causes (such as
//     ESTABLISHED, CLOSE_WAIT, FIN_WAIT2, CLOSE) fire the tracepoint in
//     that softirq, the program's guard is raised, and the run is
//     skipped: its recursion_misses count rises, which is what a
//     connection's lost FIN_WAIT2 and CLOSE records are (docs/schema.md).
//
// Root only; listed in gatecmd.RootBPFTests.
//
// Before decision #71 the program was a classic tracepoint program and
// the thread on the steered CPU was a guard holder (guardHolder below):
// it held bpf_prog_active in batch calls on an empty map, and the softirq
// on top of it was skipped on its first connection (task 5v4: el9 30 of
// 30 within 24 ms, laptop 30 of 30 within 23 ms). That forcing is now
// what TestSockStateKeptBesideGuardHolder (sockkept_root_test.go) runs
// to show the opposite: beside the holder no state record is lost.
//
// Measured with this form (task nu4, laptop, Linux 7.3.4, 8 CPUs, ten
// runs in one process): 10 of 10 saw a skip, the first after 16 to 456 ms
// (median 150 ms) and 4 to 49 connections; a run ends with 1 to 3 skips.
// On el9 (Rocky 9.9, 5.14.0-741.22.1.el9_9, preemption voluntary, a guest
// with 4 CPUs; 40 runs, each a process of its own): 40 of 40 saw a skip,
// the first after 6.4 to 519 ms (median 58 ms) and 1 to 58 connections; a
// run ends with 1 to 4 skips (docs/testing/el9/raw-tcp-state.md). So
// Rocky's kernel has the per-program guard, and nesting alone forces the
// skip: it does not preempt a tracepoint run. On the laptop a skip can
// also come without nesting: 7.3 runs a tracepoint preemptibly, and a
// spinner that loses the CPU inside the program leaves the guard raised.
// Which of the two a skip was is not read. A kernel without the
// per-program guard on raw tracepoints (upstream 5.14) skips nothing
// here, and has nothing to name.
//
// The forcing rests on the kernel, so a run that forces no skip proves
// nothing about the tracer, and the tracer can do nothing about it. Such
// a run fails as INCONCLUSIVE - it never passes, since nothing was named,
// and it is not skipped, because the root gate has to show that the check
// did not happen.
//
// What the test changes outside itself, and how it goes away: the
// steering is a file of the private namespace's own loopback, read
// through a sysfs mounted in a mount namespace of the connecting thread
// alone; the kernel counts steering queues host-wide (the static key
// rps_needed, which only makes other devices look for a steering map
// they do not have), so the thread writes 0 back before it ends. The
// spinner's socket is in a network namespace of its own. Both threads end
// with their goroutines and neither is the process's main thread
// (onThrowawayThread), so neither the pinning nor the namespaces reach
// another test.

// skipForcingBound is how long the test connects beside the spinner
// before it gives up as inconclusive. The slowest first skip measured is
// 456 ms on the laptop and 519 ms on el9, so the bound is not what a run
// waits for; it is what a kernel on which the forcing does not work costs.
const skipForcingBound = 30 * time.Second

// The guard holder: a thread that keeps bpf_prog_active raised on its CPU
// (TestSockStateKeptBesideGuardHolder, sockkept_root_test.go). It asks for
// a batch of an empty hash map of guardWalkBuckets buckets, again and
// again (BPF_MAP_LOOKUP_BATCH). The kernel walks the buckets with the
// guard raised (bpf_disable_instrumentation) and gives it up only to copy
// a bucket's elements out (__htab_map_lookup_and_delete_batch, read in
// upstream v5.14 and in el9's base, decision #67's trees); there are none,
// so one call holds the guard for the whole walk, with interrupts on (an
// empty bucket is counted without its lock). Measured: 0.2 to 0.9 ms a
// call on el9 and on the laptop, one call after the other (task 5v4).

// guardWalkBuckets is the size of the guard holder's empty hash map: one
// BPF_MAP_LOOKUP_BATCH call reads every bucket of it with the guard
// raised and interrupts on (see above). 2^18 buckets are
// about 4 MiB of kernel memory; no element is allocated
// (BPF_F_NO_PREALLOC).
const guardWalkBuckets = 1 << 18

// guardHeld is what the thread on the steered CPU did, the guard holder
// or the state spinner: how many batch calls or rounds it made and for how
// long, so the test can log how long one takes.
type guardHeld struct {
	walks int
	took  time.Duration
	err   error
}

// onThrowawayThread runs f on a thread that f may pin and move into
// namespaces of its own: the thread is locked to the goroutine and ends
// with it instead of going back to the Go runtime, and it is never the
// process's main thread. That one cannot end - the runtime parks it for
// good where f left it - and /proc/self and the process's pid name it:
// TestSockLoopbackConnectTuple, run after this test in one process, read
// the private network namespace as the process's own from
// /proc/self/ns/net (seen on el9 with the form before task 5v4, which
// took whatever thread it got).
func onThrowawayThread(f func()) {
	runtime.LockOSThread()
	if unix.Gettid() != unix.Getpid() {
		f()
		return
	}
	// On the main thread: keep it busy waiting here, so the goroutine
	// that does the work has to get another thread.
	done := make(chan struct{})
	go func() {
		defer close(done)
		onThrowawayThread(f)
	}()
	<-done
	runtime.UnlockOSThread()
}

// guardHolder pins its thread (onThrowawayThread's) to cpu and, until
// stop closes, asks the kernel for a batch of an empty hash map, again
// and again: each call walks all guardWalkBuckets buckets between
// bpf_disable_instrumentation and bpf_enable_instrumentation, so
// bpf_prog_active is raised on cpu for nearly all of the thread's time.
// walking is closed after the first call: from then on the guard is held
// as described. It stays open when the holder fails before, and done then
// has the error.
func guardHolder(cpu int, stop <-chan struct{}, walking chan<- struct{}, done chan<- guardHeld) {
	var held guardHeld
	held.err = func() error {
		var set unix.CPUSet
		set.Set(cpu)
		if err := unix.SchedSetaffinity(0, &set); err != nil {
			return err
		}
		// union bpf_attr's BPF_MAP_CREATE member.
		create := struct{ typ, key, value, max, flags uint32 }{
			unix.BPF_MAP_TYPE_HASH, 8, 8, guardWalkBuckets, unix.BPF_F_NO_PREALLOC}
		fd, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_MAP_CREATE, uintptr(unsafe.Pointer(&create)), unsafe.Sizeof(create))
		if errno != 0 {
			return errno
		}
		defer func() { _ = unix.Close(int(fd)) }()
		start := time.Now()
		defer func() { held.took = time.Since(start) }()
		for {
			select {
			case <-stop:
				return nil
			default:
			}
			if err := walkEmptyMap(uint32(fd)); err != nil {
				return err
			}
			if held.walks++; held.walks == 1 {
				close(walking)
			}
		}
	}()
	done <- held
}

// walkEmptyMap makes one BPF_MAP_LOOKUP_BATCH call on the empty hash map
// fd. The kernel answers ENOENT once it has read the last bucket, which
// is the wanted outcome here; it holds the guard from the first bucket to
// the last, because it lets go of it only to copy a bucket's elements out
// and there are none.
func walkEmptyMap(fd uint32) error {
	// The kernel writes through these three, so they must not move: the
	// pinner keeps them on the heap and in place for the call.
	out, key, value := new(uint32), new(uint64), new(uint64)
	var pin runtime.Pinner
	pin.Pin(out)
	pin.Pin(key)
	pin.Pin(value)
	defer pin.Unpin()
	// union bpf_attr's batch member. count is the room in keys and values
	// on the way in (0 would return before the guard is taken) and the
	// elements copied on the way out.
	batch := struct {
		inBatch, outBatch, keys, values uint64
		count, fd                       uint32
		elemFlags, flags                uint64
	}{
		outBatch: uint64(uintptr(unsafe.Pointer(out))),
		keys:     uint64(uintptr(unsafe.Pointer(key))),
		values:   uint64(uintptr(unsafe.Pointer(value))),
		count:    1, fd: fd,
	}
	_, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_MAP_LOOKUP_BATCH, uintptr(unsafe.Pointer(&batch)), unsafe.Sizeof(batch))
	if errno != 0 && errno != unix.ENOENT {
		return errno
	}
	return nil
}

// stateSpinner pins its thread (onThrowawayThread's) to cpu and, until
// stop closes, takes one TCP socket of a network namespace of its own
// through LISTEN and back to CLOSE, again and again: listen(), then a
// connect() to AF_UNSPEC, which disconnects a listening socket. Each of the
// two calls fires the inet_sock_set_state tracepoint once in the thread's
// own context, so handle_inet_sock_set_state runs on cpu, twice a round,
// with its per-program guard raised for the length of the run. The socket
// is nobody's (the tracer does not trace the test), so a run ends at the
// owner lookup. The socket is bound to port 0 first; that does not keep
// the port over a disconnect, so each listen() takes one again. done gets
// how many rounds it made (as walks).
func stateSpinner(cpu int, stop <-chan struct{}, done chan<- guardHeld) {
	var held guardHeld
	held.err = func() error {
		var set unix.CPUSet
		set.Set(cpu)
		if err := unix.SchedSetaffinity(0, &set); err != nil {
			return err
		}
		if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
			return err
		}
		fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
		if err != nil {
			return err
		}
		defer func() { _ = unix.Close(fd) }()
		if err := unix.Bind(fd, &unix.SockaddrInet4{}); err != nil {
			return err
		}
		start := time.Now()
		defer func() { held.took = time.Since(start) }()
		unspec := unix.RawSockaddr{Family: unix.AF_UNSPEC}
		for {
			select {
			case <-stop:
				return nil
			default:
			}
			if err := unix.Listen(fd, 1); err != nil {
				return err
			}
			if _, _, errno := unix.Syscall(unix.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(&unspec)), unsafe.Sizeof(unspec)); errno != 0 {
				return errno
			}
			held.walks++
		}
	}()
	done <- held
}

// rpsMask is cpu alone as sysfs wants a CPU mask: hexadecimal, in groups
// of 32 bits, the highest first.
func rpsMask(cpu int) string {
	return fmt.Sprintf("%x", uint32(1)<<(cpu%32)) + strings.Repeat(",00000000", cpu/32)
}

// steerLoopbackTo moves the calling thread (onThrowawayThread's) into a
// network and a mount namespace of its own, brings the new loopback up
// and sets its receive packet steering to rpsCPU alone: every segment
// sent over this loopback is then processed in a softirq on rpsCPU, not
// on the sender's CPU. The setting is a file of the namespace's own lo in
// sysfs, and a sysfs shows the network namespace of whoever mounted it,
// hence the mount namespace: sysfs is mounted on dir there, where nobody
// else sees it. The returned function switches the steering off again;
// the namespaces end with the thread.
func steerLoopbackTo(rpsCPU int, dir string) (func(), error) {
	if err := unix.Unshare(unix.CLONE_NEWNET | unix.CLONE_NEWNS); err != nil {
		return nil, err
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return nil, errors.New("ip link set lo up: " + err.Error() + ": " + string(out))
	}
	return steerOwnLoopback(rpsCPU, dir)
}

// steerOwnLoopback is steerLoopbackTo for a caller that already has a
// network and a mount namespace of its own (TestDrainMarkAfterEnd's
// holder, which is started in them): it mounts the sysfs on dir and sets
// the steering of the namespace's loopback to rpsCPU alone. The returned
// function switches the steering off again.
func steerOwnLoopback(rpsCPU int, dir string) (func(), error) {
	// Without this a mount below a shared mount would show on the host.
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return nil, fmt.Errorf("making the namespace's mounts private: %w", err)
	}
	if err := unix.Mount("sysfs", dir, "sysfs", 0, ""); err != nil {
		return nil, fmt.Errorf("mounting sysfs on %s: %w", dir, err)
	}
	rps := filepath.Join(dir, "class/net/lo/queues/rx-0/rps_cpus")
	if err := os.WriteFile(rps, []byte(rpsMask(rpsCPU)), 0); err != nil {
		return nil, err
	}
	// The kernel drops CPUs it keeps isolated from the mask without an
	// error, and an empty mask steers nothing.
	if got, err := os.ReadFile(rps); err != nil || strings.Trim(string(got), "0,\n") == "" {
		return nil, fmt.Errorf("the kernel did not take CPU %d as %s (it reads %q, %v)", rpsCPU, rps, got, err)
	}
	// The kernel counts the queues that steer in a host-wide static key
	// (rps_needed); writing 0 takes this queue out of it again.
	return func() { _ = os.WriteFile(rps, []byte("0"), 0) }, nil
}

// connectsSteered pins the calling thread (onThrowawayThread's) to cpus,
// steers a private loopback's receive side to rpsCPU (steerLoopbackTo;
// dir is an empty directory for it) and connects and closes TCP
// connections there until enough returns true or timeout. It returns how
// many connections it made.
func connectsSteered(cpus *unix.CPUSet, rpsCPU int, dir string, timeout time.Duration, enough func() bool) (int, error) {
	if err := unix.SchedSetaffinity(0, cpus); err != nil {
		return 0, err
	}
	unsteer, err := steerLoopbackTo(rpsCPU, dir)
	if err != nil {
		return 0, err
	}
	defer unsteer()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	deadline, made := time.Now().Add(timeout), 0
	for time.Now().Before(deadline) && !enough() {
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

// skipCPUs splits the CPUs the process may run on (its main thread's
// affinity) into the one the receive side is steered to, the highest
// (the state spinner's, the guard holder's, or the drain test's
// holder's), and the others, for the connecting thread or the drain
// test's target. ok is false with fewer than two.
func skipCPUs() (holder int, others unix.CPUSet, ok bool, err error) {
	if err := unix.SchedGetaffinity(os.Getpid(), &others); err != nil {
		return 0, others, false, err
	}
	if others.Count() < 2 {
		return 0, others, false, nil
	}
	for cpu := len(others)*64 - 1; cpu >= 0; cpu-- {
		if others.IsSet(cpu) {
			others.Clear(cpu)
			return cpu, others, true, nil
		}
	}
	return 0, others, false, nil
}

// skipForcing is what one forcing of skipped runs did: how long it
// connected, over how many connections, the program's skips when it
// stopped, and what the state spinner did meanwhile.
type skipForcing struct {
	took        time.Duration
	connections int
	missed      uint64
	held        guardHeld
}

// forceSkips runs the state spinner on holder and the connecting thread on
// others, its loopback's receive side steered to holder, until the kernel
// has skipped program once or skipForcingBound is over. A failure of the
// forcing itself (the spinner's socket, the namespaces, the steering, the
// sockets) fails the test; having forced nothing does not, the caller
// judges it.
func forceSkips(t *testing.T, tr *ibpf.Tracer, program string, holder int, others *unix.CPUSet) skipForcing {
	t.Helper()
	sysfs := t.TempDir()
	stop, holderDone := make(chan struct{}), make(chan guardHeld, 1)
	go onThrowawayThread(func() { stateSpinner(holder, stop, holderDone) })
	var f skipForcing
	connectDone := make(chan error, 1)
	go onThrowawayThread(func() {
		start := time.Now()
		made, err := connectsSteered(others, holder, sysfs, skipForcingBound, func() bool {
			n, err := tr.ProgramMisses(program)
			return err != nil || n > 0
		})
		f.took, f.connections = time.Since(start), made
		connectDone <- err
	})
	err := <-connectDone
	close(stop)
	if err != nil {
		t.Fatalf("connecting over the steered loopback: %v", err)
	}
	if f.held = <-holderDone; f.held.err != nil {
		t.Fatalf("the state spinner's socket: %v", f.held.err)
	}
	if f.missed, err = tr.ProgramMisses(program); err != nil {
		t.Fatal(err)
	}
	return f
}

// skipForcingCPUs is skipCPUs for a test: it skips the test where the
// forcing cannot run (not root, no `ip`, fewer than two CPUs).
func skipForcingCPUs(t *testing.T) (holder int, others unix.CPUSet) {
	t.Helper()
	requireRoot(t)
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("needs ip to bring the private namespace's loopback up")
	}
	holder, others, ok, err := skipCPUs()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Skip("needs two CPUs: one the receive side is steered to, another for the connecting thread")
	}
	return holder, others
}

// TestSkippedProgramNamed: with runs of handle_inet_sock_set_state skipped
// for real, the tracer's losses name that program with its own count, the
// per-program counts add up to the total, and the program's count agrees
// with what ProgramMisses reads. When the kernel skipped no run within
// skipForcingBound the test fails as INCONCLUSIVE (see the top of the
// file): it passes only after it has seen the program named.
func TestSkippedProgramNamed(t *testing.T) {
	holder, others := skipForcingCPUs(t)
	tr := openTracer(t, uint32(unix.Getpid()))
	go func() {
		for batch := range tr.Records() {
			tr.Release(batch)
		}
	}()
	const program = "handle_inet_sock_set_state"
	forced := forceSkips(t, tr, program, holder, &others)
	l, err := tr.Losses()
	if err != nil {
		t.Fatal(err)
	}
	if forced.missed == 0 {
		t.Fatalf("INCONCLUSIVE: the kernel skipped no run of %s in %v over %d connections steered to the state spinner's CPU %d (%d rounds in %v), so nothing was checked; skips seen: %+v",
			program, forced.took.Round(time.Millisecond), forced.connections, holder, forced.held.walks, forced.held.took.Round(time.Millisecond), l.Skipped)
	}
	t.Logf("first skip of %s after %v and %d connections", program, forced.took.Round(time.Microsecond), forced.connections)
	if forced.held.walks > 0 {
		t.Logf("the state spinner on CPU %d made %d rounds, %v each on average", holder, forced.held.walks, forced.held.took/time.Duration(forced.held.walks))
	}
	checkSkipNamed(t, tr, l, program)
	logLossPollCost(t, tr)
}

// checkSkipNamed is what the test is for, once a skip was forced: l, the
// tracer's losses, name program with a count of its own, no larger than
// what ProgramMisses reads now, the programs' counts add up to the total,
// and the schema has a text for what the skip can cost.
func checkSkipNamed(t *testing.T, tr *ibpf.Tracer, l ibpf.Losses, program string) {
	t.Helper()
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
