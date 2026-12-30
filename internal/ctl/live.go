package ctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"git.buetow.org/iormesh/internal/site"
	"git.buetow.org/iormesh/internal/tui"
)

// live runs the same commands as the TUI. Only this process chooses paths,
// project scope and flags. No browser input is parsed as a command line.
type liveConfig struct {
	buildFlags
	dist, key string
}

func liveCommand(args []string, e env) error {
	fs := newFlagSet("live", e.stderr)
	var c liveConfig
	addBuildFlags(fs, &c.buildFlags)
	addDNSFlag(fs, &c.buildFlags)
	addRoutesFlag(fs, &c.buildFlags)
	fs.StringVar(&c.dist, "dist", defaultDist, "signed tracer directory for host deployment")
	fs.StringVar(&c.key, "key", "", "pinned deployment public key (default ~/.iormesh/"+keyFileName+")")
	noOpen := fs.Bool("no-open", false, "print the private URL without launching the browser")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%w: live takes no arguments", errUsage)
	}
	if len(c.projects) != 0 {
		projects, err := buildProjects("", c.projects)
		if err != nil {
			return err
		}
		c.projects = projects
	}
	if *noOpen {
		e.opener = nil
	}
	return serveLive(e, c)
}

func (c liveConfig) refreshArgs() []string {
	args := []string{"refresh"}
	for _, p := range c.projects {
		args = append(args, "-project", p)
	}
	for _, f := range [][2]string{{"-registry", c.registry}, {"-store", c.store}, {"-db", c.db},
		{"-builds", c.builds}, {"-routes", c.routes}} {
		if f[1] != "" {
			args = append(args, f[0], f[1])
		}
	}
	if !c.resolveDNS {
		args = append(args, "-resolve-dns=false")
	}
	return args
}

type liveSnapshot struct {
	Hosts                        []tui.Host
	States                       []tui.HostState
	Job, StatusError, BuildError string
	Refresh, Deployment          string
	Checked, Refreshed, Next     int64
	Revision                     uint64
	Paused                       bool
}

// liveController serializes commands across all tabs. Polling reads a
// snapshot and never starts a job. Completed slices and pages are immutable.
type liveController struct {
	cfg     liveConfig
	backend *tuiBackend
	mu      sync.Mutex
	state   liveSnapshot
	index   string
	page    []byte
	jobs    sync.WaitGroup
}

func (l *liveController) hosts() ([]tui.Host, error) {
	hosts, err := l.backend.Hosts()
	if len(l.cfg.projects) > 0 {
		hosts = slices.DeleteFunc(hosts, func(h tui.Host) bool {
			return !slices.Contains(l.cfg.projects, h.Project)
		})
	}
	return hosts, err
}

func (l *liveController) check(ctx context.Context) {
	hosts, err := l.hosts()
	var states []tui.HostState
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		states, err = l.backend.states(ctx, l.cfg.projects, false)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.Hosts, l.state.States = hosts, states
	l.state.Checked, l.state.StatusError = time.Now().UnixMilli(), ""
	if err != nil {
		l.state.StatusError = errText(err)
	}
}

// A changed run directory means new content. Keep the last complete page
// if a failed or partial collection cannot produce a replacement.
func (l *liveController) load() error {
	e := l.backend.e
	index, err := latestSite(e, l.cfg.buildFlags)
	if err != nil {
		return err
	}
	l.mu.Lock()
	same, revision := l.index == index, l.state.Revision+1
	l.mu.Unlock()
	if same {
		return nil
	}
	model, err := loadModel(e, l.cfg.buildFlags)
	if err != nil {
		return err
	}
	page, err := site.LivePage(model, revision)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.index, l.page, l.state.Revision = index, page, revision
	l.mu.Unlock()
	return nil
}

type liveAction struct {
	Action, Target, Project string
	Checked                 int64
}

var errLiveBusy = errors.New("another operation is running")

// start checks the exact server/project pair against both the displayed
// registry and the current one. Pods and unregistered sessions are read only.
func (l *liveController) start(ctx context.Context, a liveAction, automatic bool) error {
	var args []string
	var selected tui.Host
	switch a.Action {
	case "refresh":
		args = l.cfg.refreshArgs()
	case "deploy":
		hosts, err := l.hosts()
		if err != nil {
			return err
		}
		for _, h := range hosts {
			if !h.Pod && h.Target == a.Target && h.Project == a.Project {
				selected = h
			}
		}
		if selected.Target == "" {
			return errors.New("select a registered host and project in this view")
		}
		args = []string{"deploy", "-project", selected.Project, "-dist", l.cfg.dist}
		if l.cfg.registry != "" {
			args = append(args, "-registry", l.cfg.registry)
		}
		if l.cfg.key != "" {
			args = append(args, "-key", l.cfg.key)
		}
		args = append(args, "--", selected.Target)
	default:
		return errors.New("unknown live action")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if automatic && l.state.Paused {
		return nil
	}
	if l.state.Job != "" {
		return errLiveBusy
	}
	if a.Action == "deploy" {
		if l.state.StatusError != "" || a.Checked != l.state.Checked || !slices.Contains(l.state.Hosts, selected) {
			return errors.New("host check changed or failed, refresh and review before deploying")
		}
		l.state.Job = "Deploying " + a.Project + " on " + a.Target
	} else {
		l.state.Job = "Checking tracers"
	}
	l.jobs.Go(func() { l.work(ctx, a, args) })
	return nil
}

// Keep the end of the command output, where failures and totals appear.
type liveLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *liveLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	const limit = 16 << 10
	n := len(p)
	if n >= limit {
		b.buf.Reset()
		p = p[n-limit:]
	}
	b.buf.Next(max(0, b.buf.Len()+len(p)-limit))
	_, _ = b.buf.Write(p)
	return n, nil
}

func (l *liveController) work(ctx context.Context, a liveAction, args []string) {
	if a.Action == "refresh" {
		l.check(ctx)
		l.mu.Lock()
		l.state.Job = "Collecting and building"
		l.mu.Unlock()
	}
	var log liveLog
	code := l.backend.Run(ctx, args, "", &log, &log)
	result := strings.TrimSpace(log.buf.String())
	if code != 0 {
		result = "Failed · " + result
	}
	var loadErr error
	if a.Action == "deploy" {
		l.check(ctx)
	} else {
		loadErr = l.load()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.Job = ""
	if a.Action == "deploy" {
		l.state.Deployment = a.Project + " on " + a.Target + " · " + result
		return
	}
	l.state.Refresh, l.state.BuildError = result, ""
	switch {
	case loadErr != nil:
		l.state.BuildError = errText(loadErr)
	case code != 0:
		l.state.BuildError = "Refresh incomplete. Check command output."
	default:
		l.state.Refreshed = time.Now().UnixMilli()
	}
}

func (l *liveController) tick(ctx context.Context, next time.Time) {
	l.mu.Lock()
	l.state.Next = next.UnixMilli()
	l.mu.Unlock()
	// A busy minute is skipped, never queued behind a slow host.
	_ = l.start(ctx, liveAction{Action: "refresh"}, true)
}

func (l *liveController) snapshot() (liveSnapshot, []byte, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state, l.page, filepath.Dir(l.index)
}
