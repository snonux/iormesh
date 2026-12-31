package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"golang.org/x/term"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/tui"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// `iormeshctl tui` (docs/milestones.md M5; docs/visualization.md "The terminal
// UI"): the Bubble Tea explorer over the last build's model.json — the
// same file `show` reads, through the same flags and loadModel, so the
// TUI is no second reading of the data — and, around it, every other
// subcommand as a form (tuiforms.go, decision #89), run by the same code
// as from the shell (tuiBackend).

// errNoTerminal is tui run without a terminal on stdin and stdout: a
// full-screen UI drawn into a pipe or a file is garbage, and one reading
// keys from a pipe never ends, so it refuses and points at show.
var errNoTerminal = errors.New("tui needs a terminal on stdin and stdout; " +
	"for text use iormeshctl show (it pipes)")

// tuiFlags are tui's flags: the build to show, and the registry of the
// hosts screen and the forms.
type tuiFlags struct {
	build       buildFlags
	registry    string
	web, noOpen bool
	dist, key   string
}

func parseTUIFlags(args []string, e env) (tuiFlags, error) {
	fs := newFlagSet("tui", e.stderr)
	var f tuiFlags
	addReadBuildFlags(fs, &f.build)
	fs.BoolVar(&f.web, "web", false, "serve the live web UI and share jobs, state and updates")
	fs.BoolVar(&f.noOpen, "no-open", false, "with -web, keep the URL on the W screen")
	fs.StringVar(&f.dist, "dist", defaultDist, "signed tracer directory for -web")
	fs.StringVar(&f.key, "key", "", "pinned public key for -web")
	addDNSFlag(fs, &f.build)
	fs.StringVar(&f.build.routes, "routes", "", "route map for -web refreshes")
	fs.StringVar(&f.registry, "registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	if err := parseReadBuildFlags(fs, &f.build, args); err != nil {
		return f, err
	}
	if fs.NArg() != 0 {
		return f, fmt.Errorf("%w: tui takes no arguments", errUsage)
	}
	return f, nil
}

// tuiCommand opens the control center over the build of -project, or the
// -namespace or -windowed build of it (addReadBuildFlags, task hk4).
// Without a build it opens too: making the first one is what it is for.
func tuiCommand(args []string, e env) error {
	f, err := parseTUIFlags(args, e)
	if err != nil {
		return err
	}
	if e.terminal == nil || !e.terminal() {
		return errNoTerminal
	}
	if e.tui == nil { // an env built without one (a test): nothing to draw on
		return errNoTerminal
	}
	o := tui.Options{Args: args, Commands: tuiCommands(), Context: e.root(),
		Backend: &tuiBackend{e: e, registry: f.registry}}
	m, err := loadModel(e, f.build)
	if err != nil {
		o.Missing = errText(err)
	} else {
		o.Model = &m
	}
	if f.web {
		if f.build.namespace != "" || f.build.windowed {
			return fmt.Errorf("%w: -web needs a full project build", errUsage)
		}
		f.build.registry = f.registry
		return serveLive(e, liveConfig{buildFlags: f.build, dist: f.dist, key: f.key, noOpen: f.noOpen, terminal: &o})
	}
	return e.tui(o)
}

// tuiBackend is what the control center reaches the world through. The
// registry is the one the shown build's flags name.
type tuiBackend struct {
	e        env
	mu       sync.Mutex // Bubble Tea runs the calls beside each other
	registry string
}

// reg is the registry file, "" for the default.
func (b *tuiBackend) reg() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.registry
}

var _ tui.Backend = (*tuiBackend)(nil)

// quiet is the environment without the terminal, which belongs to the
// TUI: nothing may write to it or ask on it.
func (b *tuiBackend) quiet() env {
	e := b.e
	e.stdout, e.stderr, e.terminal, e.tui = io.Discard, io.Discard, nil, nil
	return e
}

// Load reads the model tui would open with args.
func (b *tuiBackend) Load(args []string) (viewmodel.Model, error) {
	e := b.quiet()
	f, err := parseTUIFlags(args, e)
	if err != nil {
		return viewmodel.Model{}, err
	}
	m, err := loadModel(e, f.build)
	if err == nil {
		b.mu.Lock()
		b.registry = f.registry
		b.mu.Unlock()
	}
	return m, err
}

// Hosts is the registry, as list prints it.
func (b *tuiBackend) Hosts() ([]tui.Host, error) {
	r, err := loadRegistry(b.reg(), b.quiet())
	if err != nil {
		return nil, err
	}
	var out []tui.Host
	for _, s := range r.Servers {
		for _, p := range s.Projects {
			out = append(out, tui.Host{Target: s.Host, Project: p.Name, Traces: tracesText(p.Target),
				Flags: flagsText(p.Flags), Note: hostNote(s)})
		}
	}
	for _, pod := range r.Pods {
		for _, p := range r.PodProjects(pod) {
			out = append(out, tui.Host{Pod: true, Target: r.PodRef(pod), Project: p.Name,
				Traces: tracesText(p.Target), Flags: flagsText(p.Flags), Note: podNote(r, pod)})
		}
	}
	return out, nil
}

// States asks every registered target, as status does.
func (b *tuiBackend) States(ctx context.Context) ([]tui.HostState, error) {
	return b.states(ctx, nil, true)
}

func (b *tuiBackend) states(ctx context.Context, projects []string, unlisted bool) ([]tui.HostState, error) {
	e := b.quiet()
	e.ctx = ctx
	r, err := loadRegistry(b.reg(), e)
	if err != nil {
		return nil, err
	}
	targets, err := collectTargets(r, nil, projects, &k8sFlags{})
	if err != nil {
		return nil, err
	}
	var out []tui.HostState
	for i, rows := range askTargets(e, targets, unlisted) {
		for _, row := range rows {
			state, reason, endsBy, ver, ready := row.cells()
			out = append(out, tui.HostState{Entry: targets[i].host, Target: row.target, Project: row.project,
				State: state, EndReason: reason, EndsBy: endsBy, Version: ver, Uncollected: ready,
				Remark: row.noteCell(), Failed: row.failed})
		}
	}
	return out, nil
}

// Run runs args as the shell would, but for the terminal: the password of
// keygen and sign comes from the form.
func (b *tuiBackend) Run(ctx context.Context, args []string, password string, stdout, stderr io.Writer) int {
	e := b.quiet()
	e.ctx, e.stdout, e.stderr = ctx, stdout, stderr
	e.password = func() (string, error) {
		if p := cmp.Or(password, os.Getenv(signPasswordEnv)); p != "" {
			return p, nil
		}
		return "", errors.New("fill in the key's password")
	}
	return e.run(args, e)
}

// podNote is a pod entry's mode and the container it traces.
func podNote(r federate.Registry, pod federate.Pod) string {
	return r.PodMode(pod) + " mode, container " + pod.Container
}

// stdioIsTerminal reports whether both stdin (the keys) and stdout (the
// frames) are terminals.
func stdioIsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}
