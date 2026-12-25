// Package bpf loads the iormesh BPF object, attaches the probe set, keeps
// the target PID map and turns the ring buffer into a channel of decoded
// internal/types records — nothing more (docs/implementation.md, M1 step
// 5). It is the tracer's cgo boundary (libbpfgo); everything downstream of
// Records is plain Go.
package bpf

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"

	bpf "github.com/aquasecurity/libbpfgo"
	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal"
)

// Config is what a tracing session asks of the kernel side.
type Config struct {
	// Pids are the initial target processes (tgids), numbered in the
	// tracer's PID namespace like every pid here (pidns.go). Each is taken
	// on before the probes attach (TakeOn, decision #51); one that has
	// exited by then is not (StartTarget). More can be taken on with
	// TakeOn; an empty set traces nothing (filter.c).
	Pids []uint32
	// Probes is the attach set; nil means DefaultProbes().
	Probes []Probe
	// ExecWatch turns on the pattern session's exec watch (M2 step 2):
	// every exec of an untraced process is reported as a
	// *types.ExecArgvEvent and waits PENDING in target_map until the
	// caller decides with AdoptExec or IgnoreExec. Off, an untraced
	// process's exec costs nothing.
	ExecWatch bool
	// Followed is how many processes, their children included, the
	// session may trace because it follows its targets' local peers
	// (AddFollowed, decision #48): DefaultFollowed, or fewer in tests. 0
	// follows none, and the kernel side does without follow_map.
	Followed uint32
	// NoAggregation sends every read and write as its own enter and exit
	// records instead of folding hot loops in the kernel (rwagg.c, M2
	// step 11): a debugging switch (iormesh run -aggregate=false), which
	// gives up decision #25's loss budget on a busy loop.
	NoAggregation bool
	// Sampling lets the kernel hold plain data calls back and send their
	// sums (sample.c, decision #86), from the first call on as it says;
	// SetSampling changes it later. nil: every call is sent, and the
	// hooks are pruned at load. SamplePorts are the user's wishes for TCP
	// ports, Sampling.HasPorts whether there are any.
	Sampling    *SampleControl
	SamplePorts map[uint16]SamplePort
	// NativeStacks makes every emitted syscall enter be followed by the
	// code behind it (codestack.c, decision #91): a frame-pointer walk
	// (*types.StackEvent, or *types.StackInlineEvent for a stack stack_map
	// refused; StackTrace reads the stack behind an id), a stack copy, or
	// an interpreter's frames, as SetLang says for the executable. Off,
	// the maps shrink to one entry and the walkers are not loaded.
	NativeStacks bool
	// JavaMarks makes every emitted syscall enter of a thread inside a
	// hooked JDK native send that native's mark first, as a
	// *types.JavaMarkEvent (javamark.c, M3, task td4); AttachJavaMarks
	// probes one JVM's natives. Off, java_mark_map shrinks to one entry,
	// the uprobe programs are not loaded and the handlers' lookup is
	// pruned at load.
	JavaMarks bool
	// FdFilter is the descriptor filter of a run without the file family
	// (FdFilterFor, decision #72): the nine calls any descriptor can make
	// send nothing for one that is no socket (fdfilter.c). The zero value
	// is off, and the handlers' walk is pruned at load.
	FdFilter FdFilter
	// TestWiden widens the activation's window between its record's
	// reserve and its exchange, and the fork hook's between a followed
	// creator's look at the drain switch and its reserve
	// (IORMESH_TEST_WIDEN, flags.h): for the two root tests that show
	// those orders (tasks kq4 and nq4) and nothing else.
	TestWiden bool
	// Buffer is how many decoded records may wait for the consumer (in
	// batches of up to 256); 0 means 4096. A full channel is
	// backpressure: the ring buffer then fills and the kernel counts
	// drops (Losses.Kernel) instead of blocking the traced app.
	Buffer int
	// TestLoseForks drops every fork record of a new process the reader
	// decodes, and counts it as lost (Losses.Forced), as a full ring loses
	// one: the session's end-to-end test of decision #57 (the test-only
	// IORMESH_TEST_LOSE_FORKS, internal/cli). Never set otherwise.
	TestLoseForks bool
	// TestFullOwnerMap loads sock_owner_map as a plain hash of one entry,
	// taken at load by a key no socket has, so every socket registration
	// fails (ownerfull.go): the root test of a failed seeding's count
	// (task 3s4). Never set otherwise.
	TestFullOwnerMap bool
}

const (
	defaultBuffer = 4096
	// pollTimeoutMs bounds how long the reader sleeps in epoll before it
	// re-checks for Close, i.e. how long Close can wait.
	pollTimeoutMs  = 50
	ringbufMapName = "event_map"
)

// Tracer is one loaded BPF object with its links and ring-buffer reader.
type Tracer struct {
	module *bpf.Module
	links  []link
	// slots counts the filled dispatch slots (attachSlot): with none, the
	// raw_syscalls dispatchers stay detached.
	slots int
	// javaLinks are the Java mark's uprobe links per JVM pid
	// (AttachJavaMarks), guarded by javaMu.
	javaLinks map[uint32][]*bpf.BPFLink
	javaMu    sync.Mutex
	// progs are the attached programs, whose recursion misses Losses
	// counts in total and per program (progmiss.go). Written while
	// attaching, before any reader.
	progs   []attachedProg
	skipped []Probe
	ring    *ringReader
	records chan []any
	// mark is the ring position MarkDrain asked for, plus one; 0 is none.
	mark atomic.Uint64
	// spent carries handled batches back to the reader (Release); free is
	// the reader's own stock of empty batches, touched by it alone.
	spent   chan []any
	free    [][]any
	done    chan struct{}
	decoded sync.WaitGroup
	losses  decodeLosses
	closing sync.Once
	// pidNS is the inode of the tracer's PID namespace, 0 on the host
	// (pidns.go): every pid of the session is numbered there.
	pidNS uint32
	// follows says whether follow_map is in use (Config.Followed).
	follows bool
	// seedMu keeps two seedings (seedsock.go) from emptying and filling
	// seed_listen_map under each other.
	seedMu sync.Mutex
	// iterLinks are the iterator programs' links by program name, attached
	// on first use and kept (iterLink); iterMu guards them and keeps two
	// attaches from appending to the module's link list at once: a seeding
	// runs beside the session's loop (decision #54), which may run an
	// activation pass meanwhile.
	iterLinks map[string]*bpf.BPFLink
	iterMu    sync.Mutex
	// opMu keeps two TakeBound calls (userop.go) from reading each other's
	// bound out of clock_map.
	opMu sync.Mutex
	// startsKnown says whether the kernel reads exact starts (StartsKnown);
	// started are the start targets taken on at load (StartTarget). Both
	// are written before Open returns.
	startsKnown bool
	started     map[uint32]bool
	// from is CLOCK_MONOTONIC once every probe was attached (TracingFrom).
	from uint64
	// codeStacks says whether the object was loaded with
	// Config.NativeStacks.
	codeStacks bool
	// sampling says whether the object was loaded with Config.Sampling.
	sampling bool
	// loseForks is Config.TestLoseForks, set before the reader starts.
	loseForks bool
}

// Open loads the object, excludes the tracer itself, takes the start
// targets on, attaches cfg.Probes - the syscall ones through the
// raw_syscalls dispatch (dispatch.go) -, activates the start targets,
// notes when tracing began (TracingFrom) and starts
// delivering records. On any error
// everything acquired so far is released again. A kernel below the floor
// or a tick-resolution clocksource is refused first (kernelfloor.go), so
// the message names the reason instead of a verifier log.
func Open(cfg Config) (_ *Tracer, err error) {
	if err := checkKernel(); err != nil {
		return nil, err
	}
	quietLibbpf()
	module, step, err := internal.LoadBPFModule()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", step, err)
	}
	t := &Tracer{module: module, done: make(chan struct{}), loseForks: cfg.TestLoseForks,
		sampling: cfg.Sampling != nil}
	defer func() {
		if err != nil {
			err = errors.Join(err, t.Close())
		}
	}()
	if err := t.load(cfg); err != nil {
		return nil, err
	}
	probes := cfg.Probes
	if probes == nil {
		probes = DefaultProbes()
	}
	probes = probesForPidNS(probes, t.pidNS != 0)
	t.links, t.skipped, err = attachProbes(probes, t.attachProbe, destroyLink)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(t.attachDispatchers(), t.attachCodeStacks()); err != nil {
		return nil, err
	}
	// The start targets were taken on before the attach (decision #51); a
	// blocked one makes no event of its own, so it is activated here, and
	// is traced from Open on, also as the recipient of a signal.
	if len(t.started) > 0 {
		if err := t.ActivationPass(); err != nil {
			return nil, err
		}
	}
	t.from = monoNow()
	if err := t.startReader(cfg.Buffer); err != nil {
		return nil, err
	}
	return t, nil
}

// load sets the load-time globals, loads the object into the kernel and
// seeds target_map.
func (t *Tracer) load(cfg Config) error {
	if err := t.setGlobals(cfg); err != nil {
		return err
	}
	if err := t.module.BPFLoadObject(); err != nil {
		// A permission refusal gets a hint naming SELinux or another LSM
		// rather than libbpf's usually wrong RLIMIT_MEMLOCK (lsmhint.go).
		return fmt.Errorf("load BPF object: %w", withLoadHint(err, hostHintEnv()))
	}
	// Before the first entry: a creator that started before the epoch was
	// forked before any entry existed (decision #51). The full owner map's
	// filler too, a test's (Config.TestFullOwnerMap).
	if err := errors.Join(t.takeEpoch(), t.readStartsKnown(), t.startSampling(cfg),
		t.fillOwnerMap(cfg.TestFullOwnerMap)); err != nil {
		return err
	}
	t.started = map[uint32]bool{}
	for _, pid := range cfg.Pids {
		if err := t.addStartTarget(pid); err != nil {
			return err
		}
	}
	return nil
}

// setGlobals sets the object's load-time globals from cfg (load).
func (t *Tracer) setGlobals(cfg Config) error {
	// Before anything names a pid: the kernel side numbers every pid in the
	// tracer's PID namespace (pidns.go), os.Getpid's below included.
	if err := t.setPidNS(); err != nil {
		return err
	}
	// The tracer's own I/O (ring buffer, segment writes) must never reach
	// its trace, even if a target spec ever matched it (filter.c).
	if err := t.module.InitGlobalVariable("IOR_PID_FILTER", uint32(os.Getpid())); err != nil {
		return fmt.Errorf("set IOR_PID_FILTER: %w", err)
	}
	if err := errors.Join(setFlag(t.module, "IORMESH_EXEC_WATCH", cfg.ExecWatch),
		setFlag(t.module, "IORMESH_RW_AGGREGATE", !cfg.NoAggregation),
		setFdFilter(t.module, cfg.FdFilter), setSampling(t.module, cfg.Sampling != nil)); err != nil {
		return err
	}
	if err := t.setFollowed(cfg.Followed); err != nil {
		return err
	}
	if err := t.setNativeStacks(cfg.NativeStacks); err != nil {
		return err
	}
	if err := t.setJavaMarks(cfg.JavaMarks); err != nil {
		return err
	}
	// The test's full owner map is shaped here, before the load, too.
	return errors.Join(setFlag(t.module, "IORMESH_TEST_WIDEN", cfg.TestWiden),
		t.shrinkOwnerMap(cfg.TestFullOwnerMap))
}

// setFlag sets the load-time switch name to 1 if on, else 0.
func setFlag(m *bpf.Module, name string, on bool) error {
	v := uint32(0)
	if on {
		v = 1
	}
	if err := m.InitGlobalVariable(name, v); err != nil {
		return fmt.Errorf("set %s: %w", name, err)
	}
	return nil
}

// quietLibbpf keeps libbpf's warnings (a verifier rejection among them) and
// drops its debug chatter: it logs every CO-RE relocation of ~1500
// programs.
func quietLibbpf() {
	bpf.SetLoggerCbs(bpf.Callbacks{LogFilters: []func(int, string) bool{
		func(level int, _ string) bool { return level > bpf.LibbpfWarnLevel },
	}})
}

// Records delivers decoded records in ring-buffer order, in batches of
// those that arrived together (never empty). Each value is a pointer to
// an internal/types record (e.g. *types.OpenEvent); the receiver owns
// batch and records until it hands the batch back with Release (or, if it
// never does, for good). The channel is closed by Close.
func (t *Tracer) Records() <-chan []any {
	return t.records
}

// TracingFrom is when the tracer began to trace the targets it was opened
// with (Config.Pids), on CLOCK_MONOTONIC, the Java agent's clock: read
// right after the last program was attached, the syscall dispatchers. The
// Java join shows an agent's HTTP or DNS record of such a target only if
// it completed at or after this moment (task yr4). Read after the attach,
// not before, so no record from before tracing passes; a request that
// completed in the microseconds between the attach and the read is the
// cost. 0 when the clock could not be read: no cutoff.
func (t *Tracer) TracingFrom() uint64 {
	return t.from
}

// monoNow reads CLOCK_MONOTONIC in ns, 0 on a failure (impossible on
// Linux).
func monoNow() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return uint64(ts.Nano())
}

// Skipped lists the probes whose tracepoint this kernel lacks; they were
// left out instead of failing the session (docs/build.md).
func (t *Tracer) Skipped() []Probe {
	return append([]Probe(nil), t.skipped...)
}

// errClosed is what the map-touching methods return after Close: the maps
// live in the module Close freed.
var errClosed = errors.New("bpf: tracer closed")

// closed reports whether Close has started. AddTarget, RemoveTarget and
// Losses check it, but must still not race Close itself: a call that passed
// the check while Close frees the module would touch freed memory.
func (t *Tracer) closed() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// Losses reads the cumulative loss counters. Read them before Close: the
// records Close drops in flight are counted nowhere, by design, since the
// counters die with the module.
func (t *Tracer) Losses() (Losses, error) {
	if t.closed() {
		return Losses{}, errClosed
	}
	l := Losses{
		Unknown:   t.losses.unknown.Load(),
		Malformed: t.losses.malformed.Load(),
		Short:     t.losses.short.Load(),
		Forced:    t.losses.forced.Load(),
	}
	m, err := t.module.GetMap(ringbufDropMapName)
	if err != nil {
		return l, fmt.Errorf("get %s: %w", ringbufDropMapName, err)
	}
	if l.Kernel, err = readKernelDrops(m); err != nil {
		return l, err
	}
	if l.Refused, err = t.readRefused(); err != nil {
		return l, err
	}
	l.Missed, l.Skipped, err = readProgSkips(t.progs, progMisses)
	return l, err
}
