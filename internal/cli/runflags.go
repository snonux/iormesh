package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/hostid"
	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/sampling"
	"git.buetow.org/iormesh/internal/segment"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/tracepoints"
)

// runConfig is a validated `iormesh run` command line.
type runConfig struct {
	// linger keeps the process alive after the session ended (-linger,
	// linger.go): a k8s debug container's run, so the finished session's
	// segments can still be fetched through `kubectl exec`.
	linger bool
	// spec names the targets: -pid, -pattern or -listen-port, exactly
	// one (target.Spec.Validate).
	spec target.Spec
	// listenGrace is how long a -listen-port session whose owners are
	// all gone waits for a restarted owner (-listen-grace, portfollow.go;
	// 0 ends at once). Unused by the other target modes.
	listenGrace time.Duration
	// followLocal makes the session follow its targets' local peers
	// (decision #45, localfollow.go), at most followHops connections
	// away and followMax of them (0: no limit).
	followLocal bool
	// followLocalSet says -follow-local was given, followOff why a
	// session that would follow by default does not (confinement.apply,
	// optionalBool.defaultFromEnv), and followOn why a confined session
	// may follow (root's setting, decision #59).
	followLocalSet        bool
	followOff, followOn   string
	followHops, followMax int
	// hostID is the host_id a cloned host stamps instead of its
	// machine-id (-host-id, decision #77): assigned by the controller,
	// of hostid.Valid's form here, and the host's own in describeHost;
	// "" stamps the machine-id.
	hostID   string
	project  string
	out      string
	duration time.Duration
	// ready, if set, is created once every probe is attached: a harness
	// waits for it before releasing the target, since loading the object
	// takes seconds and a fixed sleep races.
	ready string
	// families are the event families to attach (-trace-families,
	// decision #7): the defaults plus whatever opt-in ones were named,
	// without file when -no-trace-families left it out (decision #72).
	families []tracepoints.TraceFamily
	// cpuProfile, if set, is where run writes a pprof CPU profile of
	// itself: how decision #25's per-event cost is found on a real trace
	// (docs/spikes/s3-overhead.md, "Follow-up (wc4)").
	cpuProfile string
	// noAggregation turns the kernel's folding of hot read/write loops off
	// (-aggregate=false, internal/c/rwagg.c): every call then reaches the
	// trace as its own event, at decision #25's per-event cost.
	noAggregation bool
	// sample is the sampling of plain reads and writes (-sample and its
	// kin, sampling.go; decision #86).
	sample sampling.Policy
	// nativeStacks captures each syscall's native user stack
	// (-native-stacks, M2 step 9): stack_id on events, the table in
	// stacks.ndjson. Off by default (decision #25).
	nativeStacks bool
	// spool is the directory the Java agent's rings appear in (-spool,
	// M3): JVMs started with -javaagent:iormesh-agent.jar=spool=DIR get
	// their I/O joined to Java stacks. "" joins nothing.
	spool string
	// agent is iormesh-agent.jar to live-load into the JVMs the session
	// starts with (-agent, decision #2, task ge4) and those that appear
	// later (lateattach.go, task lh4), absolute; "" loads nothing. It
	// needs spool.
	agent    string
	identity string
	// traceDir is where parquet segments go (-trace-dir, M4), under a
	// directory per project; "" writes none. Without -out it defaults to
	// the home's traces/.
	traceDir string
	// diskLimit and diskMinFree are the disk watchdog's limits on the
	// trace dir's partition (-disk-limit percent, -disk-min-free bytes;
	// decision #17: both). 0 is the 95% ceiling for the percentage
	// (decision #85) and off for the bytes.
	diskLimit   float64
	diskMinFree uint64
	// diskMaxBytes caps the bytes under the trace dir itself
	// (-disk-max-bytes, 0 for off): in a pod, below the emptyDir's
	// sizeLimit, so the tracer stops before the kubelet evicts the pod.
	diskMaxBytes uint64
	// readyOwner owns <traceDir>/<project>/ready (-ready-owner), so the
	// deploying user's collector reads and deletes segments unprivileged;
	// nil leaves it root's.
	readyOwner *segment.Owner
	// clockSkew is added to every wall_ns the run stamps: the test-only
	// IORMESH_TEST_CLOCK_SKEW (clockskew.go), never a flag, so neither
	// usage nor start ever carries it. 0 outside tests.
	clockSkew time.Duration
	// loseForks drops every fork record of a new process in the reader:
	// the test-only IORMESH_TEST_LOSE_FORKS (loseforks.go), never a flag.
	// false outside tests.
	loseForks bool
}

// defaultDuration bounds every run, ior-style: no unbounded tracer on a
// server (docs/milestones.md, M4's 4h auto-exit, here from M1 on).
const defaultDuration = 4 * time.Hour

// maxDuration caps -duration: still no unbounded tracer, and start's
// RuntimeMaxSec (duration + 5 min) stays far from any overflow.
const maxDuration = 7 * 24 * time.Hour

// processAlive reports whether pid is a live process, and when startNS
// is not 0 the incarnation that started then (target.ProcFS.Alive). It
// is a variable so flag and loop tests need no real processes.
var processAlive = func(pid uint32, startNS uint64) bool {
	return target.HostProcFS().Alive(pid, startNS)
}

// processEnded reports whether the process pid, started at startNS, can
// make no more records of its own (target.ProcFS.Ended), which is later
// than when processAlive turns false. A variable like processAlive.
var processEnded = func(pid uint32, startNS uint64) bool {
	return target.HostProcFS().Ended(pid, startNS)
}

// processIdentity reads pid's comm and start time on the boot clock (its
// incarnation) in one /proc read, both zero when it cannot be read. It is
// what the correlator is seeded with (correlate.Seed). A variable like
// processAlive.
var processIdentity = func(pid uint32) correlate.Identity {
	comm, start := correlate.ReadProcInfo(pid)
	return correlate.Identity{Comm: comm, StartNS: start}
}

// procCommand reads the argv (bounded, cut says its last element is a
// fragment) and executable of pid while it is still the incarnation that
// started at startNS (target.ProcFS.Command), both empty when they
// cannot be read. A variable like processAlive.
var procCommand = func(pid uint32, startNS uint64) ([]string, string, bool) {
	return target.HostProcFS().Command(pid, startNS)
}

// attachIdentity is processIdentity plus the command line and executable
// of a process already running when the session takes it on (task nh4):
// a -pid or port target at start, a pattern's start-scan match. It has
// no exec event to carry them, so the correlator puts them, redacted, on
// its attach (correlate.Identity). A process adopted by its exec does
// not need it: the exec event follows.
func attachIdentity(pid uint32) correlate.Identity {
	id := processIdentity(pid)
	if id.StartNS != 0 {
		id.Argv, id.Exe, id.ArgvCut = procCommand(pid, id.StartNS)
	}
	return id
}

// processStart returns pid's start time (processIdentity), 0 when it
// cannot be read.
func processStart(pid uint32) uint64 {
	return processIdentity(pid).StartNS
}

// runFlags are run's flags, registered by addRunFlags on a flag set of
// its own (run) or one shared with start's (startCommand), which forwards
// what was set to the unit's run.
type runFlags struct {
	pids, pattern, project, out, ready, families, cpuProfile, spool, agent, identity, hostID *string
	// noFamilies is -no-trace-families: the default family a run leaves
	// out (decision #72).
	noFamilies              *string
	port                    *uint
	duration, listenGrace   *time.Duration
	aggregate, nativeStacks *bool
	followLocal             *optionalBool
	followHops, followMax   *int
	seg                     segmentFlags
	sample                  sampleFlags
}

// optionalBool is a boolean flag that knows whether it was given: a
// confined session refuses -follow-local, but not its default. why says
// what turned its default off, if anything did.
type optionalBool struct {
	value, set bool
	why        string
}

// followOffEnv is why a run that k8s.EnvFollowLocal turned off does not
// follow.
const followOffEnv = k8s.EnvFollowLocal + " is set and not true; -follow-local overrides it"

// followOffPod is why a run in a pod does not follow by default.
const followOffPod = "not in a pod unless -follow-local asks for it"

// envKubernetes is set by the kubelet in every container of a pod, also
// in one without the downward-API variables.
const envKubernetes = "KUBERNETES_SERVICE_HOST"

// defaultFromEnv turns b's default off in a pod or any other container,
// and if k8s.EnvFollowLocal is set to anything but true: a value that is
// no boolean is no consent, and no error either, which would crash-loop a
// sidecar. It never turns following on, and changes nothing once the
// flag was given. getenv reads the environment and exists says whether a
// file exists (podEnv and containerFile in production).
//
// A pod is known by any of its downward-API variables. The files in
// deploy/ have set them since they were added, so a sidecar made from
// them before k8s.EnvFollowLocal stays off when only its image is
// updated. A run started by hand in such a container cannot be told
// apart, and needs the flag too; so does one in any other container
// (containerSign; decision #45, as the owner closed it in task xq4).
func (b *optionalBool) defaultFromEnv(getenv func(string) string, exists func(string) bool) {
	if b.set || !b.value {
		return
	}
	if v := getenv(k8s.EnvFollowLocal); v != "" {
		if on, err := strconv.ParseBool(v); err != nil || !on {
			b.value, b.why = false, followOffEnv
			return
		}
	}
	if getenv(k8s.EnvPodName)+getenv(k8s.EnvPodNamespace)+getenv(k8s.EnvPodUID) != "" {
		b.value, b.why = false, followOffPod
		return
	}
	if sign := containerSign(getenv, exists); sign != "" {
		b.value, b.why = false, "inside a container ("+sign+") unless -follow-local asks for it"
	}
}

// containerSign names the first sign that the run is inside a container,
// "" if there is none: Kubernetes' variable, the variable container
// (podman, and systemd-nspawn and LXC for a container's init), Docker's
// /.dockerenv or podman's /run/.containerenv. An empty variable is no
// sign. Cgroups and namespaces are none either: every systemd service has
// a cgroup, and a host's own processes may run in network namespaces.
func containerSign(getenv func(string) string, exists func(string) bool) string {
	for _, v := range []string{envKubernetes, "container"} {
		if getenv(v) != "" {
			return v + " is set"
		}
	}
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if exists(f) {
			return f + " exists"
		}
	}
	return ""
}

func (b *optionalBool) String() string { return strconv.FormatBool(b.value) }

// IsBoolFlag lets -follow-local stand for -follow-local=true.
func (b *optionalBool) IsBoolFlag() bool { return true }

// Set parses the flag's value.
func (b *optionalBool) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return errors.New("want true or false")
	}
	b.value, b.set = v, true
	return nil
}

// parseRunFlags parses and validates `run`'s arguments. Every error wraps
// errUsage.
func parseRunFlags(args []string, stderr io.Writer) (runConfig, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	f := addRunFlags(fs)
	// -linger is run's alone, not addRunFlags': a systemd unit (start)
	// must end with its session, so start can neither take nor forward it.
	linger := fs.Bool("linger", false,
		"after the session ends (BPF freed, last segment published), wait for SIGTERM instead of exiting, "+
			"so a pod's tracer container stays enterable for `iormesh ready`")
	if err := parseArgs(fs, args); err != nil {
		return runConfig{}, err
	}
	if fs.NArg() != 0 {
		return runConfig{}, fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	if err := f.podDefaults(podEnv); err != nil {
		return runConfig{}, err
	}
	f.followLocal.defaultFromEnv(podEnv, containerFile)
	cfg, err := f.config()
	cfg.linger = *linger
	return cfg, err
}

// podEnv reads the downward-API variables podDefaults looks at, and the
// variables that mark a container (containerSign). A variable like
// processAlive, so flag tests do not depend on the test's own
// environment.
var podEnv = os.Getenv

// containerFile reports whether a file that marks a container exists
// (containerSign). A variable like podEnv, so flag tests do not depend on
// the machine they run on. Any Lstat error counts as no marker, so a
// marker the run may not see (EACCES) leaves the host default; as root,
// which a tracer runs as, that does not happen for / and /run.
var containerFile = func(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// podDefaults fills in what a run in a pod (all three downward-API
// variables set, k8s.PodFromEnv) needs no flag for: the project is the
// pod's namespace (decision #21), and without -out or -trace-dir the
// segments go to k8s.TraceRoot inside the pod's emptyDir — not the
// server default, where the image has no volume, nor the volume root,
// which the kubelet makes 0777. A -host-id is refused in a pod: it is a
// cloned host's (decision #77). Outside a pod nothing changes, and a
// missing -project is then validateRun's usage error. Only run defaults
// them: start's unit is a systemd one, and there is no systemd in a pod
// (docs/milestones.md M7). A partial or malformed pod environment is refused
// here, at the flags, before anything starts (k8s.PodFromEnv says why it is
// never ignored); describeHost refuses it again for the host identity.
func (f runFlags) podDefaults(getenv func(string) string) error {
	pod, ok, err := k8s.PodFromEnv(getenv)
	if err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	if !ok {
		return nil
	}
	if *f.hostID != "" {
		return errHostIDInPod
	}
	if *f.project == "" {
		label, err := k8s.ProjectForNamespace(pod.Namespace)
		if err != nil {
			return fmt.Errorf("%w: no -project and the pod's %v", errUsage, err)
		}
		*f.project = label
	}
	if *f.seg.traceDir == "" && *f.out == "" {
		*f.seg.traceDir = k8s.TraceRoot
	}
	return nil
}

func addRunFlags(fs *flag.FlagSet) runFlags {
	follow := &optionalBool{value: followLocalDefault}
	fs.Var(follow, "follow-local",
		"also trace the local processes the targets talk to over TCP or connected UDP, in both "+
			"directions, and theirs in turn, whoever runs them; -follow-local=false turns it off. "+
			"A confined session refuses -follow-local and accepts only -follow-local=false")
	return runFlags{
		followLocal: follow,
		followHops: fs.Int("follow-local-hops", 0,
			"with -follow-local: follow processes at most this many connections from a target (0: no limit)"),
		followMax: fs.Int("follow-local-max", 0,
			"with -follow-local: follow at most this many processes, not counting their children (0: no limit)"),
		pids:    fs.String("pid", "", "comma-separated PIDs to trace, with their children"),
		pattern: fs.String("pattern", "", "glob over the command line or executable, matched on exec"),
		port:    fs.Uint("listen-port", 0, "trace the owners of the TCP socket listening on this port"),
		listenGrace: fs.Duration("listen-grace", defaultListenGrace,
			"with -listen-port: how long to wait for the same program (executable, or its base name "+
				"in the same cgroup, and uid) "+
				"to own the port again after its owners exited; 0 ends at once"),
		project: fs.String("project", "",
			"project label (required; in a pod run defaults to the pod's namespace, from the downward API)"),
		out:      fs.String("out", "", "directory for the NDJSON trace files"),
		duration: fs.Duration("duration", defaultDuration, "stop after this long"),
		ready:    fs.String("ready", "", "create this file once the probes are attached"),
		families: fs.String("trace-families", "",
			"opt-in event families to add to file and socket: ipc, signal, poll, zerocopy, or all"),
		noFamilies: fs.String("no-trace-families", "",
			"default event family to leave out: file (a network-only run; socket cannot be left out)"),
		cpuProfile: fs.String("cpuprofile", "", "write a CPU profile of the tracer to this file"),
		aggregate: fs.Bool("aggregate", true,
			"fold hot read/write loops into one event with args.count (false: one event per call, for debugging)"),
		nativeStacks: fs.Bool("native-stacks", false,
			"record the code behind each syscall: function, file and line in Go, Rust, C, C++, Python, Ruby and Bash "+
				"programs (stack_id, stacks.ndjson); Java's comes from -agent"),
		spool: fs.String("spool", "",
			"directory for the Java agent's rings (created, mode 1733); join their JVMs' I/O to Java stacks"),
		identity: fs.String("identity-rules", "", "trusted Java caller identity rules (requires -spool)"),
		agent: fs.String("agent", "",
			"live-load this iormesh-agent.jar into the traced JVMs, at start and as they appear "+
				"(needs -spool; JEP 451 warns)"),
		hostID: fs.String("host-id", "",
			"stamp this host_id instead of /etc/machine-id: a cloned host's, as iormeshctl deploy assigns it "+
				"(decision #77); only the id this host's machine-id and hostname derive is accepted"),
		seg:    addSegmentFlags(fs),
		sample: addSampleFlags(fs),
	}
}

// config validates the parsed flags into a runConfig.
func (f runFlags) config() (runConfig, error) {
	cfg := runConfig{project: *f.project, out: *f.out, duration: *f.duration, ready: *f.ready,
		spec: target.Spec{Pattern: *f.pattern}, cpuProfile: *f.cpuProfile, noAggregation: !*f.aggregate,
		nativeStacks: *f.nativeStacks, spool: *f.spool, listenGrace: *f.listenGrace,
		followLocal: f.followLocal.value, followLocalSet: f.followLocal.set,
		followOff: f.followLocal.why, followHops: *f.followHops, followMax: *f.followMax, hostID: *f.hostID}
	if *f.port > math.MaxUint16 {
		return runConfig{}, fmt.Errorf("%w: -listen-port %d: want 1-65535", errUsage, *f.port)
	}
	// The form only: whether it is this host's is describeHost's (and
	// start's) check, against the machine-id and hostname.
	if cfg.hostID != "" && !hostid.Valid(cfg.hostID) {
		return runConfig{}, fmt.Errorf("%w: -host-id %q: want <machine-id>-<16 hex digits> (decision #77)",
			errUsage, cfg.hostID)
	}
	cfg.spec.ListenPort = uint16(*f.port)
	cfg, err := f.seg.apply(cfg)
	if err != nil {
		return runConfig{}, err
	}
	if cfg.families, err = tracepoints.SelectFamilies(*f.families, *f.noFamilies); err != nil {
		return runConfig{}, fmt.Errorf("%w: -trace-families, -no-trace-families: %v", errUsage, err)
	}
	if cfg.sample, err = f.sample.policy(); err != nil {
		return runConfig{}, err
	}
	if *f.identity != "" {
		if err := cfg.identityRules(*f.identity); err != nil {
			return runConfig{}, err
		}
	}
	return parseRunLists(cfg, *f.pids, *f.agent)
}

// parseRunLists finishes parseRunFlags with the arguments that need more
// than a copy: the PID list and the agent jar (whose path, like the
// spool's, the JVM resolves: both become absolute).
func parseRunLists(cfg runConfig, pids, agent string) (runConfig, error) {
	var err error
	if pids != "" {
		if cfg.spec.PIDs, err = parsePids(pids); err != nil {
			return runConfig{}, err
		}
	}
	if agent != "" {
		if cfg.agent, cfg.spool, err = agentPaths(agent, cfg.spool); err != nil {
			return runConfig{}, err
		}
	}
	return cfg, validateRun(cfg)
}

func validateRun(cfg runConfig) error {
	if err := cfg.spec.Validate(); err != nil {
		return fmt.Errorf("%w: %v (-pid, -pattern and -listen-port exclude each other)", errUsage, err)
	}
	switch {
	case !project.Valid(cfg.project):
		// The registry (iormeshctl add) checks the same rule, so a
		// label the controller stored is one the tracer accepts.
		return fmt.Errorf("%w: -project %q: want %s", errUsage, cfg.project, project.Rule)
	case cfg.duration <= 0 || cfg.duration > maxDuration:
		return fmt.Errorf("%w: -duration %v: want more than 0, at most %v", errUsage, cfg.duration, maxDuration)
	case cfg.listenGrace < 0 || cfg.listenGrace > maxDuration:
		return fmt.Errorf("%w: -listen-grace %v: want 0 to %v", errUsage, cfg.listenGrace, maxDuration)
	case cfg.followHops < 0 || cfg.followMax < 0:
		return fmt.Errorf("%w: -follow-local-hops and -follow-local-max must not be negative", errUsage)
	case !cfg.followLocal && (cfg.followHops > 0 || cfg.followMax > 0):
		return fmt.Errorf("%w: -follow-local-hops and -follow-local-max need -follow-local", errUsage)
	}
	return nil
}

// parsePids parses "-pid 12,34": every entry a positive integer naming a
// running process (not a thread, not a zombie), no duplicates.
func parsePids(s string) ([]uint32, error) {
	seen := map[uint32]bool{}
	var pids []uint32
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.ParseUint(strings.TrimSpace(f), 10, 32)
		if err != nil || n == 0 {
			return nil, fmt.Errorf("%w: -pid %q: not a positive integer", errUsage, f)
		}
		pid := uint32(n)
		if seen[pid] {
			return nil, fmt.Errorf("%w: -pid %d given twice", errUsage, pid)
		}
		if !processAlive(pid, 0) {
			return nil, fmt.Errorf("%w: -pid %d: no such process", errUsage, pid)
		}
		seen[pid] = true
		pids = append(pids, pid)
	}
	return pids, nil
}
