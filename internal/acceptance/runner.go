package acceptance

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	"git.buetow.org/iormesh/internal/federate"
)

// Deps are the Runner's connections to the world, injected so the unit
// tests drive the whole sequence against fakes without any host.
type Deps struct {
	Ctl Ctl
	// Dial opens the Transport to a host; the Runner only ever asks for
	// HOST1 or HOST2 (hostGate).
	Dial func(host string) (federate.Transport, error)
	Out  io.Writer
	// Sleep waits d or until ctx ends; nil is the real clock.
	Sleep func(ctx context.Context, d time.Duration) error
}

// hostInfo is what the preflight learned about a server.
type hostInfo struct {
	home, arch, kernel, machineID, addr string
}

// Runner runs the acceptance sequence once.
type Runner struct {
	cfg   Config
	ctl   Ctl
	hosts *hostGate
	// out is written by logf from the run's goroutine and from the
	// background roles javaBG starts; outMu serialises those writes.
	outMu sync.Mutex
	out   io.Writer
	sleep func(ctx context.Context, d time.Duration) error
	res   results
	info  map[string]*hostInfo
	// workloadErr is a scenario run's failure, keyed by criterion, so the
	// check of that criterion reports it instead of a confusing graph.
	workloadErr map[string]error
	// builds keeps output bytes for the offline rebuild comparison.
	crossBytes map[string][]byte
	// added are the hosts with a registry entry, the ones rm must remove;
	// diskAdded says the watchdog project exists.
	added     map[string]bool
	diskAdded bool
	// fillFile is the watchdog's fill file on HOST2 once chosen, so the
	// cleanup removes it even after an interrupt.
	fillFile string
}

// New returns a Runner for cfg.
func New(cfg Config, d Deps) *Runner {
	sleep := d.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	return &Runner{cfg: cfg, ctl: d.Ctl, hosts: newHostGate(cfg.Host1, cfg.Host2, d.Dial),
		out: d.Out, sleep: sleep, res: results{}, info: map[string]*hostInfo{},
		workloadErr: map[string]error{}, added: map[string]bool{}}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run executes every phase and prints the per-criterion results. It
// returns ErrNotAccepted unless every criterion passed, or the error that
// stopped the run.
func (r *Runner) Run(ctx context.Context) error {
	if err := r.preflight(ctx); err != nil {
		r.res.set(cPreflight, Fail, "%v", err)
		r.res.fillNotRun("blocked: preflight failed, nothing was deployed")
		r.cleanupRemote(ctx)
		return r.res.print(r.out)
	}
	if r.phaseDeploy(ctx) {
		r.phaseWorkloads(ctx)
		r.phaseStreaming(ctx)
		r.phaseMesh(ctx)
		r.phaseWatchdog(ctx)
	}
	// Teardown runs even after ^C: with the run's context cancelled, rm
	// would fail at once and leave sessions tracing for up to an hour.
	cctx, cancel := cleanupCtx(ctx)
	defer cancel()
	r.phaseRm(cctx)
	r.cleanupRemote(cctx)
	if ctx.Err() != nil {
		r.res.fillNotRun("not reached: the run was interrupted")
	}
	r.res.fillNotRun("not reached: blocked by an earlier failure above")
	return r.res.print(r.out)
}

// cleanupTimeout bounds the teardown after an interrupt: rm stops and
// syncs every session, which takes seconds per project, not minutes.
const cleanupTimeout = 5 * time.Minute

// cleanupCtx is a context for cleanup work that outlives ctx's
// cancellation (^C) but not cleanupTimeout. A second ^C ends the
// process (InterruptContext); mage's own 5-second limit after ^C does
// not apply, since InterruptContext takes SIGINT away from mage.
func cleanupCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}

// ctlRun runs iormeshctl and logs the command.
func (r *Runner) ctlRun(ctx context.Context, args ...string) (string, error) {
	r.logf("  iormeshctl %s", strings.Join(args, " "))
	return r.ctl.Run(ctx, args...)
}

// logf prints one log line. It holds outMu: a background role (javaBG)
// logs its remote commands while the run's goroutine logs its own, and an
// io.Writer such as the tests' bytes.Buffer is not safe for concurrent
// writes (go test -race reported it). res.print writes r.out unlocked
// because it runs only after every background role has been settled.
func (r *Runner) logf(format string, args ...any) {
	r.outMu.Lock()
	defer r.outMu.Unlock()
	_, _ = fmt.Fprintf(r.out, format+"\n", args...)
}

// phase prints a phase header.
func (r *Runner) phase(name string) { r.logf("\n== %s", name) }

// remoteBase is the run's directory on host (absolute: the workloads'
// --dir values appear in the traces and the golden's $tmp).
func (r *Runner) remoteBase(host string) string {
	return path.Join(r.info[host].home, remoteDir)
}

// cleanupRemote stops any workload role still running and removes the
// run's own directory (with the watchdog's fill file, if it went there)
// from both servers, also after ^C. The path is built from the home
// `pwd` printed, never from an empty one.
func (r *Runner) cleanupRemote(ctx context.Context) {
	ctx, cancel := cleanupCtx(ctx)
	defer cancel()
	for _, h := range []string{r.cfg.Host1, r.cfg.Host2} {
		if in := r.info[h]; in == nil || !strings.HasPrefix(in.home, "/") || len(in.home) < 2 {
			continue
		}
		r.stopRoles(ctx, h)
		if r.fillFile != "" && h == r.cfg.Host2 {
			_, _ = r.remote(ctx, h, "rm", "-f", "--", r.fillFile)
		}
		if _, err := r.remote(ctx, h, "rm", "-rf", "--", r.remoteBase(h)); err != nil {
			r.logf("  warning: %s: removing %s: %v", h, r.remoteBase(h), err)
		}
	}
}
