// Package tui is `iormeshctl tui` (docs/milestones.md M5;
// docs/visualization.md "The terminal UI", step V4): a Bubble Tea explorer of
// one build's view model for SSH sessions and hosts without a browser. It
// renders the same internal/viewmodel.Model that `show` prints and the site
// draws — no reading of its own, so the three surfaces cannot disagree — and
// reuses the text views' formatting (StepText, WriteSequence, WriteThreads,
// WriteProcess, WriteSummary, WriteHealth) for its rows and details.
//
// Rules it keeps (ior's TUI rules, its AGENTS.md):
//
//   - all-pointer methods on Model, and Init is side-effect free;
//   - never wider or taller than the terminal: every line is cut to the
//     width (ANSI- and wide-rune-aware), the screen is exactly the
//     terminal's height;
//   - terminal-safe: New runs the whole model through viewmodel.Safe
//     once, so every service, thread, path or frame a server chose is
//     printable before any screen sees it;
//   - deterministic: a frame is a pure function of the model, the size,
//     the keys pressed and the backend's answers — no clock, no
//     randomness — so tests compare frames.
//
// Around the explorer lies the control center (control.go, decision #89),
// through which every other iormeshctl subcommand is run.
//
// It is cgo-free (Bubble Tea and Lip Gloss are pure Go), as iormeshctl
// must be (internal/buildgate).
package tui

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// screen is one of the explorer's screens, in tab order.
type screen int

// The screens mirror the site's (docs/visualization.md "Screens"): the
// mesh as a service table (a graph does not fit a terminal), its edges,
// the conversations, one conversation's sequence, the thread stories,
// the processes, and the run's health. The last two are the control
// center's: the registered hosts and what the commands printed. After them,
// on 0, comes the code: a process's calls or a step's stack (code.go).
const (
	scrServices screen = iota
	scrEdges
	scrConversations
	scrSequence
	scrThreads
	scrProcesses
	scrHealth
	scrHosts
	scrOutput
	scrCode
	numScreens
)

// screenNames label the tabs; screenShort when the full names do not
// fit the width.
var (
	screenNames = [numScreens]string{"services", "edges", "conversations", "sequence", "threads",
		"processes", "health", "hosts", "output", "code"}
	screenShort = [numScreens]string{"svc", "edg", "conv", "seq", "thr", "proc", "hlth", "host", "out", "code"}
)

// pane is one screen's position: the selected row and the list's first
// visible row, the detail's scroll, and the text filter on its rows.
type pane struct {
	cursor, offset, scroll int
	filter                 string
}

// scope narrows the conversations screen to the ones touching a service,
// or with a request along one edge; the zero scope is all of them.
type scope struct {
	service, from, to string
}

// place is what esc returns to: the screen ⏎ was pressed on, as it was.
// The walk may pass one screen twice (a sequence, its step's thread, that
// thread's newest conversation's sequence), so the screen alone would
// bring back the later visit's conversation, row and filter.
type place struct {
	screen screen
	pane   pane
	scope  scope
	conv   int
	code   codeAt
}

// Model is the explorer's state.
type Model struct {
	vm            viewmodel.Model
	dnsLabels     map[string]string
	numeric       bool
	width, height int
	cur           screen
	panes         [numScreens]pane
	// back is the stack ⏎ pushes and esc pops: the walk mesh →
	// conversation → step → thread can be retraced.
	back  []place
	scope scope
	// conv is the conversation the sequence screen shows (an index into
	// vm.Conversations).
	conv int
	// code is what the code screen shows, runtime whether the language's
	// own functions too; functions finds a step's frames.
	code        codeAt
	runtime     bool
	functions   map[viewmodel.FunctionKey]int
	detailFocus bool
	filtering   bool
	// commanding is the : line being typed, command its text; window a
	// ctrl+w waiting for its second key.
	commanding bool
	command    string
	window     bool
	help       bool
	helpOffset int
	// note is a one-key message in the footer: why enter found nothing
	// to open, so a key that does nothing never does so silently.
	note string
	st   styles
	control
}

// control is the control center's part of the state.
type control struct {
	live                   Live
	liveState              LiveState
	livePanel, pendingMesh bool
	logAt, logScroll       int
	commands               []Command
	backend                Backend
	ctx                    context.Context
	// showing are the flags the shown build was read with, missing says
	// why there is none.
	showing []string
	missing string

	page            page
	menuAt, menuTop int
	menuFilter      string
	form            *form
	prompt          *prompt
	jobs            []*job
	lastJob         int
	follow          bool // the output pane stays at its end
	hosts           []Host
	hostsErr        string
	hostsRead       bool
	states          []HostState
	statesErr       string
	checking        bool
	stale           bool // the tracers are to be asked, once their screen is open
}

// New returns the explorer over m, made terminal-safe once here.
func New(m viewmodel.Model) *Model {
	out := &Model{st: newStyles()}
	out.show(m)
	return out
}

// show takes vm as the build on screen, made terminal-safe.
func (m *Model) show(vm viewmodel.Model) {
	m.vm = viewmodel.Safe(vm)
	m.dnsLabels = m.vm.DNSLabels()
	m.functions = viewmodel.FunctionIndex(m.vm)
	m.code = codeAt{proc: slices.IndexFunc(m.vm.Processes, func(p viewmodel.Process) bool { return len(p.Calls) > 0 }), step: -1}
}

// Init reads the registry; the window size arrives as a message.
func (m *Model) Init() tea.Cmd {
	if m.live != nil {
		return m.watchLive(nil)
	}
	return m.readHosts()
}

// Update applies a key, pasted text, a resize or an answer of the backend.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		before := m.linkedRow()
		wasLivePanel := m.livePanel
		cmd = m.handleKey(msg)
		m.clamp()
		if after := m.linkedRow(); after >= 0 && before != after && !wasLivePanel && !m.filtering && m.prompt == nil && !m.commanding && !m.help {
			cmd = tea.Batch(cmd, m.liveAction("focus"))
		}
	case tea.PasteMsg:
		m.paste(msg.Content)
	default:
		cmd = m.took(msg)
	}
	if m.stale && m.cur == scrHosts {
		cmd = tea.Batch(cmd, m.checkHosts())
	}
	m.clamp()
	return m, cmd
}

// View draws the frame on the alternate screen, so leaving the explorer
// gives the operator's shell back as it was.
func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	return v
}
