package tui

import (
	"context"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/termsafe"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// The control center (decision #89): around the explorer's seven screens
// lie the hosts screen (hosts.go), the output screen (jobs.go), the
// actions menu (menu.go) and the commands' forms (form.go), through which
// every iormeshctl subcommand is run. The explorer itself does nothing
// outside the terminal: what a command does, reads or contacts goes
// through the Backend, which is internal/ctl, so a form and the shell run
// the very same code. Slow calls run in Bubble Tea commands and answer
// with a message, so the keys never wait for a server.

// Backend is what the control center can do outside the terminal.
type Backend interface {
	// Load reads the build that the flags of the Opens command name.
	Load(args []string) (viewmodel.Model, error)
	// Hosts lists the registry.
	Hosts() ([]Host, error)
	// States asks every registered tracer what it does.
	States(ctx context.Context) ([]HostState, error)
	// Run runs a subcommand, as the shell would, until ctx ends, and
	// returns its exit code. password answers a Secret field.
	Run(ctx context.Context, args []string, password string, stdout, stderr io.Writer) int
	// Edit is the operator's editor on a line of a source file: path is a
	// viewmodel.SourceFile's, of project. It runs on the terminal.
	Edit(project, path string, line int) (*exec.Cmd, error)
}

// Host is one registered target and project.
type Host struct {
	Pod                                  bool
	Target, Project, Traces, Flags, Note string
}

// HostState is what the tracer of one target and project answered.
type HostState struct {
	// Entry is the registry's name of the target; Target the one that
	// answered, which differs for the pods of a selector.
	Entry, Target, Project                                 string
	State, EndReason, EndsBy, Version, Uncollected, Remark string
	Failed                                                 bool
}

// Options is what the control center starts from.
type Options struct {
	Live Live
	// Model is the build to show; nil when there is none, and Missing
	// then says why.
	Model   *viewmodel.Model
	Missing string
	// Args are the Opens command's flags Model was read with. The paths
	// and projects among them are filled into every form.
	Args     []string
	Commands []Command
	Backend  Backend
	// Context ends the running commands with the program.
	Context context.Context
}

// page is what covers the screens, if anything.
type page int

const (
	pageNone page = iota
	pageMenu
	pageForm
	pagePick
)

// prompt is a question in the footer: a line to type, or with yes a
// y/n answer.
type prompt struct {
	label, text string
	// about is what a y/n question is on: the command line, short.
	about string
	line  func(string) tea.Cmd
	yes   func() tea.Cmd
	// quits marks the question whether to quit.
	quits bool
}

// NewControl returns the control center. It opens on the mesh, or on the
// hosts when there is no build to show yet.
func NewControl(o Options) *Model {
	m := New(viewmodel.Model{})
	m.live = o.Live
	m.commands, m.backend, m.ctx = o.Commands, o.Backend, o.Context
	if m.ctx == nil {
		m.ctx = context.Background()
	}
	m.showing = o.Args
	if o.Model == nil {
		m.missing = termsafe.String(o.Missing)
		m.cur = scrHosts
	} else {
		m.show(*o.Model)
	}
	return m
}

// RunControl runs the control center on the process's terminal until the
// operator quits, then ends the command still running and waits for it to
// clean up; w is told so.
func RunControl(o Options, w io.Writer) error {
	m := NewControl(o)
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	m.ctx = ctx
	_, err := tea.NewProgram(m).Run()
	if j := m.running(); j != nil {
		_, _ = io.WriteString(w, "iormeshctl: stopping "+termsafe.String(j.title())+" ...\n")
		cancel()
		<-j.done
	}
	return err
}

// hostsMsg is the registry as read.
type hostsMsg struct {
	hosts []Host
	err   error
}

// statesMsg is the tracers' answers.
type statesMsg struct {
	states []HostState
	err    error
}

// modelMsg is a build read again.
type modelMsg struct {
	revision uint64
	vm       viewmodel.Model
	args     []string
	err      error
	// opened marks a build the operator chose: it is shown, and a
	// failure is worth a note.
	opened bool
}

// readHosts reads the registry.
func (m *Model) readHosts() tea.Cmd {
	if m.backend == nil {
		return nil
	}
	b := m.backend
	return func() tea.Msg {
		hs, err := b.Hosts()
		return hostsMsg{hosts: hs, err: err}
	}
}

// checkHosts asks the tracers, unless they are being asked.
func (m *Model) checkHosts() tea.Cmd {
	if m.backend == nil || m.checking || len(m.hosts) == 0 {
		return nil
	}
	m.checking, m.stale = true, false
	b, ctx := m.backend, m.ctx
	return func() tea.Msg {
		st, err := b.States(ctx)
		return statesMsg{states: st, err: err}
	}
}

// loadBuild reads the build args name; opened when the operator asked.
func (m *Model) loadBuild(args []string, opened bool) tea.Cmd {
	if m.backend == nil {
		return nil
	}
	b, revision := m.backend, m.liveState.Revision
	return func() tea.Msg {
		vm, err := b.Load(args)
		return modelMsg{vm: vm, args: args, err: err, opened: opened, revision: revision}
	}
}

// took applies an answer of the backend.
func (m *Model) took(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case liveMsg:
		return m.tookLive(msg)
	case liveError:
		if msg.err != nil {
			m.note = errLine(msg.err)
		}
	case hostsMsg:
		m.hosts, m.hostsErr, m.hostsRead, m.stale = safeHosts(msg.hosts), errLine(msg.err), true, true
		if msg.err == nil { // what a removed host answered says nothing any more
			m.states = slices.DeleteFunc(m.states, func(s HostState) bool {
				return !slices.ContainsFunc(m.hosts, func(h Host) bool { return h.Target == s.Entry })
			})
		}
	case statesMsg:
		m.checking = false
		m.statesErr = errLine(msg.err)
		if msg.err == nil {
			m.states = safeStates(msg.states)
		}
	case modelMsg:
		m.tookModel(msg)
		if m.live == nil && msg.opened && msg.err == nil { // only offline views can change registry
			return m.readHosts()
		}
	case editedMsg:
		if msg.err != nil {
			m.note = "the editor: " + errLine(msg.err)
		}
	case jobMsg:
		return m.tookJob(msg)
	}
	return nil
}

// tookModel shows a build that was read. The rows of the old one mean
// nothing in the new one, so every place in it is forgotten; the current
// screen stays, but for a build the operator asked to see.
func (m *Model) tookModel(msg modelMsg) {
	// A slow disk read can finish after the next live revision. Only
	// acknowledge the revision that was requested and actually loaded.
	if m.live != nil && msg.revision != m.liveState.Revision {
		return
	}
	if msg.err != nil {
		if m.missing != "" {
			m.missing = errLine(msg.err)
		}
		if msg.opened {
			m.note = errLine(msg.err)
		}
		return
	}
	m.pendingMesh = false
	if m.live != nil && !msg.opened && m.cur == scrServices {
		if i := m.selected(scrServices); i >= 0 {
			defer m.restoreService(m.vm.Services[i].Name)
		}
	}
	m.show(msg.vm)
	m.showing, m.missing = msg.args, ""
	m.scope, m.conv = scope{}, 0
	for i, p := range m.back {
		m.back[i] = place{screen: p.screen, pane: pane{filter: p.pane.filter}}
	}
	for s := range scrHosts {
		m.panes[s] = pane{filter: m.panes[s].filter}
	}
	m.panes[scrCode] = pane{filter: m.panes[scrCode].filter}
	if msg.opened {
		m.switchTo(scrServices)
	}
}

// errLine is an error as one printable line, "" for nil.
func errLine(err error) string {
	if err == nil {
		return ""
	}
	return termsafe.String(err.Error())
}

// opens is the command that chooses the build, nil without one.
func (m *Model) opens() *Command {
	i := slices.IndexFunc(m.commands, func(c Command) bool { return c.Opens })
	if i < 0 {
		return nil
	}
	return &m.commands[i]
}

// defaults are the values of the shown build that fit c: the same store,
// database, build directory, registry and projects, so that a form works
// on what is on screen. -namespace is left out for a command that does
// not write or read a build: there it names a cluster's namespace.
func (m *Model) defaults(c *Command) Values {
	v := Values{}
	o := m.opens()
	if o == nil {
		return v
	}
	shown, err := o.Parse(m.showing)
	if err != nil {
		return v
	}
	for _, f := range c.Fields {
		val := shown[f.Flag]
		if f.Flag == "" || val == "" || f.Flag == "windowed" && !c.reads() ||
			f.Flag == "namespace" && !c.reads() && !c.is("build") || f.Flag == "project" && !c.reads() && !c.Build {
			continue
		}
		v[f.key()] = val
	}
	return v
}

// reads reports whether c reads the builds the explorer reads.
func (c *Command) reads() bool { return c.Opens || c.is("show") || c.is("open") }

// is reports whether c is the subcommand called name.
func (c *Command) is(name ...string) bool { return slices.Equal(c.Name, name) }

// built are the Opens flags of the build that c wrote when run with v.
func (m *Model) built(c *Command, v Values) []string {
	o := m.opens()
	if o == nil {
		return nil
	}
	w := Values{}
	for _, k := range []string{"project", "store", "db", "builds", "registry"} {
		if v[k] != "" {
			w[k] = v[k]
		}
	}
	if c.is("build") {
		w["namespace"] = v["namespace"]
		if v["from"]+v["to"]+v["last"] != "" {
			w["windowed"] = "true"
		}
	}
	args, err := o.Args(w)
	if err != nil {
		return nil
	}
	return args[len(o.Name):]
}

// find returns the subcommand called name.
func (m *Model) find(name ...string) *Command {
	for i := range m.commands {
		if m.commands[i].is(name...) {
			return &m.commands[i]
		}
	}
	return nil
}

// typed finds the subcommand a typed line starts with, the longest name
// first, and the words after it. A subcommand with verbs answers to its
// bare name when it has a default verb, which is the first in the table.
func (m *Model) typed(words []string) (*Command, []string) {
	var best *Command
	for i := range m.commands {
		c := &m.commands[i]
		if len(words) >= len(c.Name) && slices.Equal(words[:len(c.Name)], c.Name) &&
			(best == nil || len(c.Name) > len(best.Name)) {
			best = c
		}
	}
	if best != nil {
		return best, words[len(best.Name):]
	}
	for i := range m.commands {
		c := &m.commands[i]
		if len(words) > 0 && c.Name[0] == words[0] && (len(words) == 1 || strings.HasPrefix(words[1], "-")) {
			return c, words[1:]
		}
	}
	return nil, nil
}

// runTyped runs a typed command line: a known subcommand with its flags.
// What needs a yes in a form needs it here too, and what the line leaves
// out is taken from the build on screen, as in a form. A line that lacks
// something needed opens the form instead.
func (m *Model) runTyped(line string) tea.Cmd {
	words, err := splitWords(line)
	if err != nil {
		m.note = err.Error()
		return nil
	}
	if len(words) > 0 && words[0] == "iormeshctl" { // pasted from a shell
		words = words[1:]
	}
	c, rest := m.typed(words)
	if c == nil {
		m.note = "not a command: :" + termsafe.String(line) + " (a lists them all, ? helps)"
		return nil
	}
	v, err := c.Parse(rest)
	if err != nil {
		m.note = errLine(err)
		return nil
	}
	c.fill(v)
	if !c.Opens {
		for k, d := range m.defaults(c) {
			if v[k] == "" {
				v[k] = d
			}
		}
	}
	if _, err := c.Args(v); err != nil || c.hasSecret() {
		m.openForm(c, v)
		if err != nil {
			m.note = errLine(err)
		}
		return nil
	}
	return m.ask(c, v)
}

// fill sets the choices that have to be made to their first, which is what
// the subcommand does without them.
func (c *Command) fill(v Values) {
	for _, f := range c.Fields {
		if f.Kind == Choice && f.Required && v[f.key()] == "" {
			v[f.key()] = f.Choices[0]
		}
	}
}

// hasSecret reports whether c asks for something that cannot be typed on
// a command line.
func (c *Command) hasSecret() bool {
	return slices.ContainsFunc(c.Fields, func(f Field) bool { return f.Kind == Secret })
}

// ask runs c with v, after its question when it has one.
func (m *Model) ask(c *Command, v Values) tea.Cmd {
	run := func() tea.Cmd {
		m.page = pageNone
		return m.start(c, v)
	}
	q := c.confirms(v)
	if q == "" {
		return run()
	}
	m.prompt = &prompt{label: q, about: c.short(v), yes: run}
	return nil
}

// short is the command line of v without the folded options.
func (c *Command) short(v Values) string {
	w := maps.Clone(v)
	for _, f := range c.Fields {
		if f.Advanced {
			delete(w, f.key())
		}
	}
	args, err := c.Args(w)
	if err != nil {
		return strings.Join(c.Name, " ")
	}
	return strings.TrimPrefix(commandLine(args), "iormeshctl ")
}

// complete finishes the subcommand being typed on the : line: as far as
// the names that start with it agree, and the names in the footer.
func (m *Model) complete(line string) string {
	var hits []string
	for _, c := range m.commands {
		if n := strings.Join(c.Name, " "); strings.HasPrefix(n, line) {
			hits = append(hits, n)
		}
	}
	if len(hits) == 0 {
		return line
	}
	p := hits[0]
	for _, h := range hits[1:] {
		for !strings.HasPrefix(h, p) {
			p = p[:len(p)-1]
		}
	}
	if len(hits) == 1 {
		return p + " "
	}
	return p
}
