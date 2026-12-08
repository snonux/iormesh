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

// Skipped runs, per program (task hs4), forced for real. The kernel skips
// a classic tracepoint program while bpf_prog_active is raised on the CPU,
// and a task inside a bpf() map syscall raises it
// (bpf_disable_instrumentation). The test makes the inet_sock_set_state
// tracepoint fire on a CPU while a thread there holds the guard, with two
// threads on different CPUs (task 5v4):
//   - The guard holder, pinned to one CPU, asks for a batch of an empty
//     hash map of guardWalkBuckets buckets, again and again
//     (BPF_MAP_LOOKUP_BATCH). The kernel walks the buckets with the guard
//     raised and gives it up only to copy a bucket's elements out
//     (__htab_map_lookup_and_delete_batch, read in upstream v5.14 and in
//     el9's base, decision #67's trees); there are none, so one call
//     holds the guard for the whole walk, with interrupts on (an empty
//     bucket is counted without its lock). Measured: 0.2 to 0.9 ms a
//     call on el9 and on the laptop, one call after the other.
//   - The connecting thread, on the other CPUs, has a network namespace
//     of its own (the loopback traffic is nobody else's, and the host's
//     sockets are not in the way) and sets its loopback's receive packet
//     steering (rps_cpus) to the holder's CPU. Then a segment it sends is
//     not processed on its own CPU after the send, as loopback does
//     without steering, but queued to the holder's CPU and processed
//     there in a softirq, which an interrupt (the steering's IPI) starts
//     on top of whatever runs there: the holder, inside its walk. The TCP
//     state changes a received segment causes (such as ESTABLISHED,
//     CLOSE_WAIT, FIN_WAIT2, CLOSE) fire the tracepoint in that softirq,
//     bpf_prog_active is raised, and handle_inet_sock_set_state is not
//     run at all: its recursion_misses count rises, which is what a
//     connection's lost FIN_WAIT2 and CLOSE records are (docs/schema.md).
//
// Root only; listed in gatecmd.RootBPFTests.
//
// This needs no preemption of the holder, which is the point: a skip
// from interrupt context comes in every preemption model (decision #67),
// while a holder that is preempted inside the guard is the kernel's
// choice. The form before task 5v4 put both threads on one CPU, the
// holder updating single elements, and waited for the holder to lose the
// CPU inside the guard: on the laptop (Linux 7.3, preemption "full
// (lazy)") the first skip came after 8 ms to 1.5 s (60 runs, task gu4),
// on el9 (Rocky 9.9, 5.14, preemption "voluntary", a 4-CPU KVM guest)
// after 0.6 to 28.7 s, with 3 of 10 runs (task 4v4) and 8 of 10 (task
// 5v4, another boot) seeing none in 30 s.
//
// Measured with this form (task 5v4, each run a process of its own; the
// time runs from before the namespace is made, so it includes that and
// the `ip` call):
//   - el9, in the guest of task 5v4's 8-of-10 control: 30 of 30 saw a
//     skip, the first after 2.7 to 24 ms (median 20 ms), each on its
//     first connection; a run ends with 3 to 7 skips of the program.
//     With the process held to two CPUs (taskset, 0-1 and 2-3): 10 of
//     10, on the first to the sixth connection.
//   - laptop (Linux 7.3.4, 8 CPUs): 30 of 30, 2.5 to 23 ms (median
//     15 ms), each on its first connection; 4 to 7 skips a run. In an
//     earlier series of 30 one run saw its skip before it had connected
//     at all, from the host's other TCP traffic: the tracepoint is
//     host-wide, and the holder's CPU serves the host too.
//
// Which part does the work was measured on el9 with variants of this
// file that are not in the repository, 10 runs each. With the steering
// and a holder that updates single elements, as before, all 10 saw a
// skip, after 2.7 to 46 ms and one to four connections. With the walk
// and no steering (the connecting thread on the other CPUs) 8 saw one,
// after 0.3 to 24 s, and 2 saw none in 30 s. So the steering is what
// brings the tracepoint to the holder's CPU, and the walk makes the
// first connection enough.
//
// What is reasoned and not measured: that the skip comes from the
// steering's interrupt and not from a preemption (el9's mode leaves none
// inside the walk as far as decision #67 read it; the laptop's kernel
// may do either).
//
// The forcing still rests on the kernel, so a run that forces no skip
// proves nothing about the tracer, and the tracer can do nothing about
// it. Such a run fails as INCONCLUSIVE - it never passes, since nothing
// was named, and it is not skipped, because the root gate has to show
// that the check did not happen.
//
// What the test changes outside itself, and how it goes away: the
// steering is a file of the private namespace's own loopback, read
// through a sysfs mounted in a mount namespace of the connecting thread
// alone; the kernel counts steering queues host-wide (the static key
// rps_needed, which only makes other devices look for a steering map
// they do not have), so the thread writes 0 back before it ends. Both
// threads end with their goroutines and neither is the process's main
// thread (onThrowawayThread), so neither the pinning nor the namespaces
// reach another test.

// skipForcingBound is how long the test connects beside the guard holder
// before it gives up as inconclusive. The slowest first skip measured is
// 24 ms on el9 and 27 ms on the laptop, so the bound is not what a run
// waits for; it is what a kernel on which the forcing does not work
// costs.
const skipForcingBound = 30 * time.Second

// guardWalkBuckets is the size of the guard holder's empty hash map: one
// BPF_MAP_LOOKUP_BATCH call reads every bucket of it with the guard
// raised and interrupts on (see the top of the file). 2^18 buckets are
// about 4 MiB of kernel memory; no element is allocated
// (BPF_F_NO_PREALLOC).
const guardWalkBuckets = 1 << 18

// guardHeld is what the guard holder did: how many batch calls it made
// and for how long, so the test can log how long one call holds the guard.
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
func guardHolder(cpu int, stop <-chan struct{}, done chan<- guardHeld) {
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
			held.walks++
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
	// Without this a mount below a shared mount would show on the host.
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return nil, fmt.Errorf("making the namespace's mounts private: %w", err)
	}
	if err := unix.Mount("sysfs", dir, "sysfs", 0, ""); err != nil {
		return nil, fmt.Errorf("mounting sysfs on %s: %w", dir, err)
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return nil, errors.New("ip link set lo up: " + err.Error() + ": " + string(out))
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
// affinity) into the guard holder's, the highest, and the others, for
// the connecting thread. ok is false with fewer than two.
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
// stopped, and what the guard holder did meanwhile.
type skipForcing struct {
	took        time.Duration
	connections int
	missed      uint64
	held        guardHeld
}

// forceSkips runs the guard holder on holder and the connecting thread on
// others, its loopback's receive side steered to holder, until the kernel
// has skipped program once or skipForcingBound is over. A failure of the
// forcing itself (the map, the namespaces, the steering, the sockets)
// fails the test; having forced nothing does not, the caller judges it.
func forceSkips(t *testing.T, tr *ibpf.Tracer, program string, holder int, others *unix.CPUSet) skipForcing {
	t.Helper()
	sysfs := t.TempDir()
	stop, holderDone := make(chan struct{}), make(chan guardHeld, 1)
	go onThrowawayThread(func() { guardHolder(holder, stop, holderDone) })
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
		t.Fatalf("batch calls on the guard holder's map: %v", f.held.err)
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
	holder, others, ok, err := skipCPUs()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Skip("needs two CPUs: one for the guard holder, another for the connecting thread")
	}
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
		t.Fatalf("INCONCLUSIVE: the kernel skipped no run of %s in %v over %d connections steered to the guard holder's CPU %d (%d batch calls in %v), so nothing was checked; skips seen: %+v",
			program, forced.took.Round(time.Millisecond), forced.connections, holder, forced.held.walks, forced.held.took.Round(time.Millisecond), l.Skipped)
	}
	t.Logf("first skip of %s after %v and %d connections", program, forced.took.Round(time.Microsecond), forced.connections)
	if forced.held.walks > 0 {
		t.Logf("the guard holder on CPU %d made %d batch calls, %v each on average", holder, forced.held.walks, forced.held.took/time.Duration(forced.held.walks))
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
