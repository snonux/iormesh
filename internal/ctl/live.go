package ctl

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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
	terminal  *tui.Options
	noOpen    bool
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
	Draft                        string
	DraftID                      uint64
	Hosts                        []tui.Host
	States                       []tui.HostState
	Job, StatusError, BuildError string
	Refresh, Deployment          string
	Checked, Refreshed, Next     int64
	Revision                     uint64
	Paused                       bool
	Activity                     []liveEntry
	Interval                     int
	Terminal, Sync, DNS          bool
	Focus, FocusProject, Origin  string
	Selection                    uint64
	Run                          string
}

// liveController serializes commands across all tabs. Polling reads a
// snapshot and never starts a job. Completed slices and pages are immutable.
type liveController struct {
	draft     tui.Values
	files     sync.Mutex
	cfg       liveConfig
	backend   *tuiBackend
	mu        sync.Mutex
	state     liveSnapshot
	index     string
	page      []byte
	jobs      sync.WaitGroup
	changed   chan struct{}
	reset     chan struct{}
	nextID    int
	queue     []liveTask
	endpoints map[string]bool
	url       string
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
	defer l.signal()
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
	l.state.Run = filepath.Base(filepath.Dir(index))
	l.endpoints = observedEndpoints(model)
	l.signal()
	l.mu.Unlock()
	return nil
}

type liveAction struct {
	Action, Target, Project string
	Checked                 int64
	Revision                uint64
	Interval                int
	Label                   string
}

var errLiveBusy = errors.New("another operation is running")

// Commands are prepared from fixed operations and the scoped registry.
func (l *liveController) start(ctx context.Context, a liveAction, automatic bool) error {
	task := liveTask{ctx: ctx, action: a, source: "Web"}
	if automatic {
		task.source = "Timer"
	}
	switch a.Action {
	case "refresh", "build", "check":
		task.title = map[string]string{"refresh": "Refresh mesh", "build": "Rebuild mesh", "check": "Check tracers"}[a.Action]
	case "project":
		if err := l.projectTargets(a); err != nil {
			return err
		}
		task.title = "Collect project " + a.Project
	case "deploy", "collect":
		h, err := l.target(a)
		if err != nil {
			return err
		}
		task.host = h
		task.title = a.Action + " " + h.Project + " on " + h.Target
	case "dns", "name":
		if err := l.validateEndpoint(a); err != nil {
			return err
		}
		task.title = map[string]string{"dns": "Retry DNS for ", "name": "Name endpoint "}[a.Action] + a.Target
	default:
		return errors.New("unknown live action")
	}
	return l.enqueue(task)
}

func (l *liveController) projectTargets(a liveAction) error {
	hosts, err := l.hosts()
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.Project == "" || a.Checked != l.state.Checked || !slices.Equal(l.state.Hosts, hosts) ||
		!slices.ContainsFunc(hosts, func(h tui.Host) bool { return h.Project == a.Project }) {
		return errors.New("review a registered project in the latest host check")
	}
	return nil
}

func (l *liveController) target(a liveAction) (tui.Host, error) {
	hosts, err := l.hosts()
	if err != nil {
		return tui.Host{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, h := range hosts {
		if !h.Pod && h.Target == a.Target && h.Project == a.Project {
			if l.state.StatusError != "" || a.Checked != l.state.Checked || !slices.Contains(l.state.Hosts, h) {
				return tui.Host{}, errors.New("host check changed or failed, refresh and review again")
			}
			return h, nil
		}
	}
	return tui.Host{}, errors.New("select a registered host and project in this view")
}

type liveEntry struct {
	ID                                                    int
	Title, Source, State, Output, Action, Target, Project string
	Started, Ended                                        int64
}

type liveTask struct {
	readArgs      []string
	ctx           context.Context
	action        liveAction
	host          tui.Host
	title, source string
	id            int
	terminal      func() int
	done          chan int
}

// signal wakes all listeners. A slow reader gets the newest snapshot.
func (l *liveController) signal() {
	if l.changed != nil {
		close(l.changed)
	}
	l.changed = make(chan struct{})
}

func (l *liveController) watch() (liveSnapshot, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.changed == nil {
		l.signal()
	}
	return l.copyState(), l.changed
}

func (l *liveController) copyState() liveSnapshot {
	s := l.state
	s.Activity = slices.Clone(s.Activity)
	return s
}

func (l *liveController) entry(id int) *liveEntry {
	for i := range l.state.Activity {
		if l.state.Activity[i].ID == id {
			return &l.state.Activity[i]
		}
	}
	return nil
}

func (l *liveController) enqueue(t liveTask) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return err
	}
	busy := l.state.Job != ""
	if t.source == "Timer" && (l.state.Paused || busy) {
		return nil
	}
	if len(l.queue) >= 10 {
		return errLiveBusy
	}
	if busy && t.terminal == nil {
		for _, j := range l.state.Activity {
			if j.Ended == 0 && j.Action == t.action.Action && j.Project == t.action.Project && j.Target == t.action.Target {
				return errLiveBusy
			}
		}
	}
	l.nextID++
	t.id = l.nextID
	a := t.action
	l.state.Activity = append([]liveEntry{{ID: t.id, Title: t.title, Source: t.source, State: "queued", Action: a.Action, Target: a.Target, Project: a.Project}}, l.state.Activity...)
	// Do not evict a running job when queued work is repeatedly cancelled.
	if len(l.state.Activity) > 24 {
		for i := len(l.state.Activity) - 1; i >= 0; i-- {
			if l.state.Activity[i].Ended != 0 {
				l.state.Activity = slices.Delete(l.state.Activity, i, i+1)
				break
			}
		}
	}
	if busy {
		l.queue = append(l.queue, t)
		l.signal()
		return nil
	}
	l.begin(t)
	l.jobs.Go(func() { l.drain(t) })
	return nil
}

func (l *liveController) begin(t liveTask) {
	l.state.Job = t.title
	e := l.entry(t.id)
	e.Started = time.Now().UnixMilli()
	e.State = "running"
	l.signal()
}

func (l *liveController) drain(t liveTask) {
	for {
		code, output := l.execute(t)
		l.mu.Lock()
		j := l.entry(t.id)
		j.Ended = time.Now().UnixMilli()
		j.State, j.Output = "done", output
		if code != 0 {
			j.State = "failed"
		}
		if t.ctx.Err() != nil {
			j.State = "cancelled"
		}
		if t.done != nil {
			t.done <- code
		}
		if len(l.queue) == 0 {
			l.state.Job = ""
			l.signal()
			l.mu.Unlock()
			return
		}
		t, l.queue = l.queue[0], l.queue[1:]
		l.begin(t)
		l.mu.Unlock()
	}
}

// Keep the end of the command output, where failures and totals appear.
type liveLog struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	last     time.Time
	progress func(string)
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
	if b.progress != nil && time.Since(b.last) > 250*time.Millisecond {
		b.progress(b.buf.String())
		b.last = time.Now()
	}
	return n, nil
}

func (l *liveController) execute(t liveTask) (int, string) {
	ctx, a := t.ctx, t.action
	if ctx.Err() != nil {
		return 1, "Cancelled"
	}
	if t.terminal != nil {
		code := t.terminal()
		if ctx.Err() == nil {
			switch t.title {
			case "refresh", "collect", "deploy", "add", "rm", "bootstrap", "ensure", "status":
				l.check(ctx)
			}
			_ = l.load()
		}
		return code, "See terminal output"
	}
	log := &liveLog{progress: func(s string) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.entry(t.id).Output = s
		l.signal()
	}}
	run := func(args []string) int { return l.backend.Run(ctx, args, "", log, log) }
	if t.readArgs != nil {
		code := run(t.readArgs)
		return code, strings.TrimSpace(log.buf.String())
	}
	if a.Action == "check" || a.Action == "refresh" {
		l.phase("Checking tracers")
		l.check(ctx)
		if a.Action == "check" {
			s, _, _ := l.snapshot()
			if s.StatusError != "" {
				return 1, s.StatusError
			}
			return 0, fmt.Sprintf("Checked %d sessions", len(s.States))
		}
	}
	cfg := l.cfg
	build := cfg.refreshArgs()
	build[0] = "build"
	code := 0
	switch a.Action {
	case "project", "deploy", "collect":
		// A queued action must still address the reviewed registration.
		if a.Action == "project" {
			if err := l.projectTargets(a); err != nil {
				return 1, errText(err)
			}
		} else if h, err := l.target(a); err != nil || h != t.host {
			return 1, "Host check changed. Review the host and try again."
		}
		verb := "collect"
		if a.Action == "deploy" {
			verb = "deploy"
		}
		args := []string{verb, "-project", a.Project}
		if cfg.registry != "" {
			args = append(args, "-registry", cfg.registry)
		}
		if a.Action == "deploy" {
			args = append(args, "-dist", cfg.dist)
			if cfg.key != "" {
				args = append(args, "-key", cfg.key)
			}
		} else {
			if cfg.store != "" {
				args = append(args, "-store", cfg.store)
			}
			if cfg.db != "" {
				args = append(args, "-db", cfg.db)
			}
		}
		if a.Action != "project" {
			args = append(args, "--", a.Target)
		}
		code = run(args)
		l.check(ctx)
		if a.Action == "deploy" {
			result := strings.TrimSpace(log.buf.String())
			l.mu.Lock()
			l.state.Deployment = a.Project + " on " + a.Target + " · " + result
			l.mu.Unlock()
			return code, result
		}
	case "name", "dns":
		if err := l.editEndpoint(ctx, a, log); err != nil {
			return 1, log.buf.String() + errText(err)
		}
	}
	if a.Action == "refresh" {
		l.phase("Collecting and building")
		code = run(cfg.refreshArgs())
	} else {
		l.phase("Rebuilding mesh")
		code = cmp.Or(run(build), code)
	}
	loadErr := l.load()
	result := strings.TrimSpace(log.buf.String())
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.Refresh, l.state.BuildError = result, ""
	switch {
	case loadErr != nil:
		l.state.BuildError = errText(loadErr)
		code = 1
	case code != 0:
		l.state.BuildError = "Refresh incomplete. Check command output."
	default:
		l.state.Refreshed = time.Now().UnixMilli()
	}
	return code, result
}

func (l *liveController) phase(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.Job = s
	l.signal()
}

// Run is the TUI's gateway. Never forward a terminal's flags, password
// or command output to a browser.
func (l *liveController) Run(ctx context.Context, args []string, password string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "live" || args[0] == "tui" {
		_, _ = fmt.Fprintln(stderr, "The live controller is already running. Press W for its URL.")
		return 1
	}
	t := liveTask{source: "Terminal", title: args[0], ctx: ctx, done: make(chan int, 1),
		terminal: func() int { return l.backend.Run(ctx, args, password, stdout, stderr) }}
	if err := l.enqueue(t); err != nil {
		_, _ = fmt.Fprintln(stderr, errText(err))
		return 1
	}
	select {
	case code := <-t.done:
		return code
	case <-ctx.Done():
		// A terminal can quit while its first job waits behind a lengthy
		// collection. Remove only queued work. Running commands must
		// release their output writers before the terminal exits.
		l.mu.Lock()
		idx := slices.IndexFunc(l.queue, func(q liveTask) bool { return q.done == t.done })
		if idx >= 0 {
			j := l.entry(l.queue[idx].id)
			j.State, j.Ended = "cancelled", time.Now().UnixMilli()
			l.queue = slices.Delete(l.queue, idx, idx+1)
			l.signal()
		}
		l.mu.Unlock()
		if idx >= 0 {
			return 1
		}
		return <-t.done
	}
}

func (l *liveController) tick(ctx context.Context, next time.Time) {
	l.mu.Lock()
	l.state.Next = next.UnixMilli()
	l.signal()
	l.mu.Unlock()
	// A busy minute is skipped, never queued behind a slow host.
	_ = l.start(ctx, liveAction{Action: "refresh"}, true)
}

func (l *liveController) snapshot() (liveSnapshot, []byte, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.copyState(), l.page, filepath.Dir(l.index)
}
