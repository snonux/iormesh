package internal_test

// Root tests of the M1 loader (internal/bpf). They live in ./internal, not
// in internal/bpf, so the one root test binary `mage bpfRootTest` builds
// runs them beside the socket tests (gatecmd.RootBPFTests); an external
// test package avoids the import cycle internal/bpf → internal.

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/tracepoints"
	"git.buetow.org/iormesh/internal/types"
)

// target is a bash process that opens, reads and closes probePath with
// shell builtins - so the syscalls run in bash's own PID, which M1 traces
// without process-tree following - each time a line arrives on its stdin.
type target struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	acks  *bufio.Scanner
}

const probePath = "/etc/hostname"

func startTarget(t *testing.T) *target {
	t.Helper()
	script := fmt.Sprintf(`while read -r _; do exec 3< %s; read -r -u 3 _; exec 3<&-; echo ok; done`, probePath)
	return startScript(t, "bash", "-c", script)
}

// startScript starts name with args as a target: each line written to its
// stdin is a poke it acknowledges with one line on stdout.
func startScript(t *testing.T, name string, args ...string) *target {
	t.Helper()
	cmd := exec.Command(name, args...)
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

func (tg *target) pid() uint32 { return uint32(tg.cmd.Process.Pid) }

// poke makes the target open, read and close probePath once, and waits
// until it has.
func (tg *target) poke(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(tg.stdin, "go\n"); err != nil {
		t.Fatal(err)
	}
	if !tg.acks.Scan() {
		t.Fatalf("target %d did not acknowledge: %v", tg.pid(), tg.acks.Err())
	}
}

// monotonic reads CLOCK_MONOTONIC in ns.
func monotonic(t *testing.T) uint64 {
	t.Helper()
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		t.Fatal(err)
	}
	return uint64(ts.Nano())
}

func openTracer(t *testing.T, pids ...uint32) *ibpf.Tracer {
	t.Helper()
	return openTracerWith(t, ibpf.Config{Pids: pids})
}

func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root to load BPF programs (run `mage bpfRootTest`)")
	}
}

func openTracerWith(t *testing.T, cfg ibpf.Config) *ibpf.Tracer {
	t.Helper()
	requireRoot(t)
	tr, err := ibpf.Open(cfg)
	if err != nil {
		t.Fatalf("open tracer: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

// opensOf collects, for wait, the paths of open records of pid.
func opensOf(tr *ibpf.Tracer, pid uint32, wait time.Duration) []string {
	var paths []string
	deadline := time.After(wait)
	for {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return paths
			}
			for _, rec := range batch {
				if ev, isOpen := rec.(*types.OpenEvent); isOpen && ev.Pid == pid {
					paths = append(paths, types.StringValue(ev.Filename[:]))
				}
			}
		case <-deadline:
			return paths
		}
	}
}

// TestLoaderDeliversRecords: the default probe set, attached by Open, turns
// a target's open of probePath into a decoded *types.OpenEvent, and the loss
// counters read without error and show no lost record for this light load:
// no failed ring reservation, nothing undecodable. Skipped program runs
// (Losses.Missed) are only logged - the attached tracepoint programs run
// for every syscall on the host and the kernel skips them before the
// target filter, so other BPF activity makes them grow during any trace
// (691 on a two-record load, task vd4). They are possible loss, reported
// as skipped_runs drops, not loss of this target. Open notes when it began
// to trace (TracingFrom, task yr4) on CLOCK_MONOTONIC, within its own run.
func TestLoaderDeliversRecords(t *testing.T) {
	tg := startTarget(t)
	before := monotonic(t)
	tr := openTracer(t, tg.pid())
	if from, after := tr.TracingFrom(), monotonic(t); from <= before || from > after {
		t.Fatalf("TracingFrom %d, want in (%d, %d], the Open call", from, before, after)
	}
	tg.poke(t)
	if paths := opensOf(tr, tg.pid(), 2*time.Second); !contains(paths, probePath) {
		t.Fatalf("no open of %s from pid %d; opens seen: %v", probePath, tg.pid(), paths)
	}
	l, err := tr.Losses()
	if err != nil {
		t.Fatalf("losses: %v", err)
	}
	if l.Total() != 0 {
		t.Fatalf("lost records on a two-record load: %+v", l)
	}
	if l.Missed != 0 {
		t.Logf("program runs skipped host-wide (possible loss, not asserted): %d", l.Missed)
	}
	if s := tr.Skipped(); len(s) != 0 {
		t.Logf("tracepoints missing on this kernel: %v", s)
	}
}

// TestLoaderAttachesEveryFamily: every event family (M2 step 7) loads and
// attaches on this kernel - the opt-in ones' programs pass the verifier
// too - and the signal family's raw signal_generate reports a signal sent
// to a target from outside the trace (the test process), attributed to the
// target. The only probes it lets the loader skip are those of the
// syscalls this arch has none of (tracepoints.ArchAbsentSyscalls): none on
// amd64, the legacy calls of the generic syscall table on arm64, whose
// replacements must then attach like every other probe (task jl4).
func TestLoaderAttachesEveryFamily(t *testing.T) {
	tg := startTarget(t)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()},
		Probes: ibpf.ProbesFor(tracepoints.AllFamilies())})
	if s := unexpectedSkips(tr.Skipped(), runtime.GOARCH); len(s) != 0 {
		t.Fatalf("probes skipped with every family on %s: %v", runtime.GOARCH, s)
	}
	if s := tr.Skipped(); len(s) != 0 {
		t.Logf("probes of syscalls %s lacks, skipped as expected: %v", runtime.GOARCH, s)
	}
	// SIGWINCH: bash ignores it, so the target lives on; the record is
	// emitted whatever the result.
	if err := syscall.Kill(int(tg.pid()), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				t.Fatal("records closed before the signal record")
			}
			for _, rec := range batch {
				ev, isSig := rec.(*types.SignalEvent)
				if isSig && ev.TargetPid == tg.pid() && ev.Sig == int32(syscall.SIGWINCH) &&
					ev.Scope&types.SIGNAL_SCOPE_TARGET != 0 && ev.Scope&types.SIGNAL_SCOPE_USER != 0 &&
					ev.Pid == uint32(os.Getpid()) {
					return
				}
			}
		case <-deadline:
			t.Fatalf("no signal_generate record for SIGWINCH to pid %d", tg.pid())
		}
	}
}

// TestKernelSignalHasNoSender: a traced bash runs a followed child; the
// child's exit raises SIGCHLD for bash in the child's own context, where
// the traced child is the current task. The kernel sent it, so the record
// must not name the child as a traced sender (no SIGNAL_SCOPE_USER, no
// SIGNAL_SCOPE_SENDER) - else the correlator would draw a signaled edge
// child → parent that no task ever sent.
func TestKernelSignalHasNoSender(t *testing.T) {
	tg := startScript(t, "bash", "-c", `while read -r _; do /bin/true; echo ok; done`)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()},
		Probes: ibpf.ProbesFor(tracepoints.AllFamilies())})
	tg.poke(t)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				t.Fatal("records closed before the SIGCHLD record")
			}
			for _, rec := range batch {
				ev, isSig := rec.(*types.SignalEvent)
				if !isSig || ev.TargetPid != tg.pid() || ev.Sig != int32(syscall.SIGCHLD) {
					continue
				}
				if ev.Scope&(types.SIGNAL_SCOPE_USER|types.SIGNAL_SCOPE_SENDER) != 0 {
					t.Fatalf("SIGCHLD from a child's exit has scope %#x: a sender was named", ev.Scope)
				}
				return
			}
		case <-deadline:
			t.Fatalf("no SIGCHLD record for pid %d", tg.pid())
		}
	}
}

// TestLoaderTargetsOnlyTheMap: a process outside target_map yields nothing;
// after AddTarget it does; after RemoveTarget it stops; after a second
// AddTarget it is traced again. Each negative phase is followed by a
// positive one, so a dead pipeline cannot pass it.
func TestLoaderTargetsOnlyTheMap(t *testing.T) {
	tg := startTarget(t)
	tr := openTracer(t)
	tg.poke(t)
	if paths := opensOf(tr, tg.pid(), 500*time.Millisecond); len(paths) != 0 {
		t.Fatalf("untargeted pid %d traced: %v", tg.pid(), paths)
	}
	if err := tr.AddTarget(tg.pid()); err != nil {
		t.Fatal(err)
	}
	tg.poke(t)
	if paths := opensOf(tr, tg.pid(), 2*time.Second); !contains(paths, probePath) {
		t.Fatalf("after AddTarget: no open of %s; got %v", probePath, paths)
	}
	if err := tr.RemoveTarget(tg.pid()); err != nil {
		t.Fatal(err)
	}
	tg.poke(t)
	if paths := opensOf(tr, tg.pid(), 500*time.Millisecond); len(paths) != 0 {
		t.Fatalf("after RemoveTarget pid %d still traced: %v", tg.pid(), paths)
	}
	if err := tr.AddTarget(tg.pid()); err != nil {
		t.Fatal(err)
	}
	tg.poke(t)
	if paths := opensOf(tr, tg.pid(), 2*time.Second); !contains(paths, probePath) {
		t.Fatalf("after re-adding: no open of %s; got %v", probePath, paths)
	}
}

// TestLoaderCloseEndsRecords: Close closes Records even with nobody
// reading and both channels full (Buffer 1, many records unread), a second
// Close is harmless, and the map methods refuse to touch the freed module.
func TestLoaderCloseEndsRecords(t *testing.T) {
	tg := startTarget(t)
	tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()}, Buffer: 1})
	for range 20 {
		tg.poke(t)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if _, err := tr.Losses(); err == nil {
		t.Fatal("Losses after Close read a freed module")
	}
	if err := tr.AddTarget(tg.pid()); err == nil {
		t.Fatal("AddTarget after Close touched a freed module")
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-tr.Records():
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("Records not closed after Close")
		}
	}
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if strings.HasSuffix(x, want) {
			return true
		}
	}
	return false
}

// TestLoaderRefusesEmptyAttach: when every probe's tracepoint is missing
// (what an unmounted tracefs looks like too), Open fails instead of running
// a session that traces nothing.
// TestCmpxchgProbe: the floor's probe off amd64 (decision #50) loads its
// compare-and-exchange on this host, above the floor. It runs here because
// nothing runs on arm64; the probe's refusal of a bad instruction was shown
// by a mutation (task kq4).
func TestCmpxchgProbe(t *testing.T) {
	requireRoot(t)
	if err := ibpf.ProbeCmpxchg(); err != nil {
		t.Fatalf("the compare-and-exchange probe was refused on %s: %v", runtime.GOARCH, err)
	}
}

func TestLoaderRefusesEmptyAttach(t *testing.T) {
	requireRoot(t)
	tr, err := ibpf.Open(ibpf.Config{Probes: []ibpf.Probe{{
		Program: "handle_sys_enter_openat", Category: "syscalls", Event: "sys_enter_no_such_call",
	}}})
	if err == nil {
		_ = tr.Close()
		t.Fatal("Open with only missing tracepoints succeeded")
	}
	if tr != nil {
		t.Fatal("Open returned a tracer together with its error")
	}
}

// TestNativeStacksOnlyWhenAsked (M2 step 9, decision #91): without
// -native-stacks the kernel holds a one-entry stack_map and sends no stack
// record; with it, the map has its full size and the target's open is
// followed by a stack record stamped with the open's own time and image tag.
// While nobody has said how to read the target's executable, that is a copy
// of its registers and stack, and a question about the executable; once
// answered with "it keeps frame pointers", a stack the kernel walked: read
// back by its id, or carried inline when the stack's bucket was taken (task
// kd4).
func TestNativeStacksOnlyWhenAsked(t *testing.T) {
	for _, on := range []bool{false, true} {
		tg := startTarget(t)
		tr := openTracerWith(t, ibpf.Config{Pids: []uint32{tg.pid()}, NativeStacks: on})
		entries, err := tr.StackMapEntries()
		if want := map[bool]uint32{false: 1, true: 8192}[on]; err != nil || entries != want {
			t.Fatalf("native stacks %v: stack_map holds %d (%v), want %d", on, entries, err, want)
		}
		tg.poke(t)
		s := stackOfOpen(tr, tg.pid(), on, 2*time.Second)
		if s.open == nil {
			t.Fatalf("native stacks %v: no open of %s", on, probePath)
		}
		if !on {
			if s.stack != nil || s.exe != nil {
				t.Fatalf("a stack record without native stacks: %+v %+v", s.stack, s.exe)
			}
			_ = tr.Close()
			continue
		}
		c, ok := s.stack.(*types.StackCopyEvent)
		if !ok || s.exe == nil || c.Regs[0] == 0 || c.Regs[1] == 0 || c.Len == 0 || c.Image == 0 {
			t.Fatalf("the first open's stack is %+v, asked %+v; want a stack copy and a question", s.stack, s.exe)
		}
		exe := langs.Exe{Ino: s.exe.Ino, Dev: s.exe.Dev, Size: s.exe.Size}
		if err := tr.SetLang(exe, langs.Words{langs.KindFramePtr}); err != nil {
			t.Fatal(err)
		}
		tg.poke(t)
		s = stackOfOpen(tr, tg.pid(), on, 2*time.Second)
		if s.open == nil {
			t.Fatalf("no second open of %s", probePath)
		}
		checkStackRecord(t, tr, s.stack)
		_ = tr.Close()
	}
}

// checkStackRecord: stack names a non-empty stack of one process image,
// either a stack_map id that reads back or frames inline.
func checkStackRecord(t *testing.T, tr *ibpf.Tracer, stack any) {
	t.Helper()
	switch s := stack.(type) {
	case *types.StackEvent:
		if s.StackId < 0 || s.Image == 0 {
			t.Fatalf("stack record %+v", s)
		}
		if ips, err := tr.StackTrace(uint32(s.StackId)); err != nil || len(ips) == 0 {
			t.Fatalf("stack %d reads back %v, %v", s.StackId, ips, err)
		}
	case *types.StackInlineEvent:
		if s.Nr == 0 || s.Image == 0 {
			t.Fatalf("inline stack record %+v", s)
		}
	default:
		t.Fatalf("no stack record the kernel walked: %+v", stack)
	}
}

// openStack is pid's open of probePath, the stack record with its thread and
// time, and the last question about pid's executable.
type openStack struct {
	open  *types.OpenEvent
	stack any
	exe   *types.LangExeEvent
}

// stackOfOpen reads records until it has pid's next open of probePath and,
// when stacks are on, that open's stack record.
func stackOfOpen(tr *ibpf.Tracer, pid uint32, on bool, wait time.Duration) (s openStack) {
	deadline := time.After(wait)
	of := func(tid uint32, at uint64) bool { return s.open != nil && tid == s.open.Tid && at == s.open.Time }
	for {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				return s
			}
			for _, rec := range batch {
				switch ev := rec.(type) {
				case *types.StackEvent:
					if of(ev.Tid, ev.Time) {
						cp := *ev
						s.stack = &cp
					}
				case *types.StackInlineEvent:
					if of(ev.Tid, ev.Time) {
						cp := *ev
						s.stack = &cp
					}
				case *types.StackCopyEvent:
					if of(ev.Tid, ev.Time) {
						cp := *ev
						s.stack = &cp
					}
				case *types.LangExeEvent:
					if ev.Pid == pid {
						cp := *ev
						s.exe = &cp
					}
				case *types.OpenEvent:
					if s.open == nil && ev.Pid == pid && types.StringValue(ev.Filename[:]) == probePath {
						cp := *ev
						s.open = &cp
					}
				}
			}
			if s.open != nil && (!on || s.stack != nil) {
				return s
			}
		case <-deadline:
			return s
		}
	}
}
