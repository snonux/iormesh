package tui

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// Keys (docs/visualization.md "The terminal UI", decision #84): vi's,
// with the arrows, ⏎ and esc beside them. j/k move, l opens and h goes
// back, g/G jump, H/M/L pick a visible row, ctrl+d/u and ctrl+f/b page,
// / filters the rows and n/N walk them, : takes a row number or q. tab
// and ctrl+w move the focus between the list and the detail (which then
// scrolls), 1–9 and 0 pick a screen (s the sequence), c shows the code
// behind a process or a step, e and E open it in $EDITOR, ? help, q quits. a lists
// what can be done and r refreshes (decision #89); the menu, the forms and
// the footer's questions take the keys while they are open (menu.go,
// form.go).

// bigJump is "to the end": clamp cuts it to the last row or line.
const bigJump = 1 << 30

// handleKey applies one key press: to the filter or command line being
// typed, to the open help, to a ctrl+w waiting for its second key, else
// to the screen.
func (m *Model) handleKey(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+[" { // esc, where the terminal tells the two apart
		key = "esc"
	}
	m.note = "" // a note answers the key before; the next key clears it
	switch {
	case key == "ctrl+c":
		return m.quit()
	case m.prompt != nil:
		return m.promptKey(key, k.Text)
	case m.livePanel:
		return m.liveKey(key)
	case m.page == pageMenu:
		return m.menuKey(key, k.Text)
	case m.page == pageForm:
		return m.formKey(key, k.Text)
	case m.page == pagePick:
		m.pickKey(key)
	case m.filtering:
		m.filterKey(key, k.Text)
	case m.commanding:
		return m.commandKey(key, k.Text)
	case m.help:
		half := max(1, m.bodyHeight()/2)
		switch key {
		case "j", "down":
			m.helpOffset++
		case "k", "up":
			m.helpOffset--
		case "g", "home":
			m.helpOffset = 0
		case "G", "end":
			m.helpOffset = bigJump
		case "ctrl+d", "pgdown":
			m.helpOffset += half
		case "ctrl+u", "pgup":
			m.helpOffset -= half
		case "ctrl+f":
			m.helpOffset += 2 * half
		case "ctrl+b":
			m.helpOffset -= 2 * half
		case "q":
			return m.quit()
		default:
			m.help = false
		}
		m.helpOffset = max(0, min(m.helpOffset, len(m.helpText())-m.bodyHeight()))
	case m.window:
		m.windowKey(key)
	default:
		return m.screenKey(key)
	}
	return nil
}

// screenKey applies a key to the current screen.
func (m *Model) screenKey(key string) tea.Cmd {
	if m.live != nil {
		switch key {
		case "W":
			m.livePanel = true
			return nil
		case "P", "S", "R", "U", "B":
			return m.liveKey(key)
		case "O":
			return m.liveAction("send")
		case "r":
			if m.cur == scrHosts {
				return m.liveAction("check")
			}
			return m.liveAction("refresh")
		}
	}
	switch key {
	case "q":
		return m.quit()
	case "D":
		m.numeric = !m.numeric
	case "a":
		m.openMenu()
	case "r":
		return m.refresh()
	case "x":
		m.stopJob()
	case "e", "E", "w":
		if m.cur == scrCode && key != "w" {
			return m.edit(key == "E")
		}
		if m.cur != scrOutput || key == "E" {
			break
		}
		if key == "e" {
			m.editJob()
		} else {
			m.saveJob()
		}
	case "?":
		m.help, m.helpOffset = true, 0
	case "tab":
		m.detailFocus = !m.detailFocus
	case "ctrl+w":
		m.window = true
	case "enter", "l", "right":
		return m.open()
	case "esc", "backspace", "h", "left":
		m.goBack()
	case "/":
		m.filtering = m.cur != scrHealth
		if m.cur == scrOutput {
			m.detailFocus = false // it filters the list of runs
		}
	case ":":
		m.commanding, m.command = true, ""
	case "n":
		m.nextMatch(1)
	case "N":
		m.nextMatch(-1)
	case "s":
		return m.sequenceKey()
	case "c":
		m.showCode()
	case "i":
		if m.cur == scrCode {
			m.toggleRuntime()
		}
	case "0":
		m.switchTo(scrCode)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		m.switchTo(screen(key[0] - '1'))
	default:
		m.move(key)
	}
	return nil
}

// quit ends the program, after a question while a command still runs: it
// would be stopped halfway. ctrl+c on that question means yes.
func (m *Model) quit() tea.Cmd {
	j := m.running()
	if j == nil || m.prompt != nil && m.prompt.quits {
		return tea.Quit
	}
	m.prompt = &prompt{label: j.title() + " is still running. Stop it and quit?", quits: true,
		yes: func() tea.Cmd { return tea.Quit }}
	return nil
}

// promptKey answers the footer's question: y or n, or a line and ⏎.
func (m *Model) promptKey(key, text string) tea.Cmd {
	p := m.prompt
	if p.line == nil {
		switch key {
		case "y", "Y":
			m.prompt = nil
			return p.yes()
		case "n", "N", "esc", "q", "h", "left":
			m.prompt = nil
		}
		return nil // ⏎ is no answer: it is pressed too easily
	}
	switch key {
	case "enter":
		m.prompt = nil
		return p.line(strings.TrimSpace(p.text))
	case "esc":
		m.prompt = nil
	default:
		p.text = editLine(p.text, key, text)
	}
	return nil
}

// refresh is r: the hosts screen asks the tracers again, any other opens
// the form that collects and builds, ready to run.
func (m *Model) refresh() tea.Cmd {
	if m.cur == scrHosts {
		return m.readHosts()
	}
	if c := m.find("refresh"); c != nil {
		m.openForm(c, m.defaults(c))
	}
	return nil
}

// filterKey edits the current screen's filter: ⏎ keeps it, esc drops it.
func (m *Model) filterKey(key, text string) {
	p := &m.panes[m.cur]
	switch key {
	case "enter":
		m.filtering = false
	case "esc":
		m.filtering, p.filter = false, ""
	default:
		p.filter = editLine(p.filter, key, text)
	}
	p.cursor, p.offset, p.scroll = 0, 0, 0
}

// commandKey edits the : line: ⏎ runs it, esc drops it, as does ⌫ on an
// empty one.
func (m *Model) commandKey(key, text string) tea.Cmd {
	switch {
	case key == "enter":
		m.commanding = false
		return m.runCommand(strings.TrimSpace(m.command))
	case key == "esc", key == "backspace" && m.command == "":
		m.commanding = false
	case key == "tab":
		m.command = m.complete(m.command)
	default:
		m.command = editLine(m.command, key, text)
	}
	return nil
}

// runCommand runs what was typed after the colon: a row number (a line
// of the detail when it has the focus), $ for the last, a way to quit, or
// an iormeshctl subcommand as the shell takes it.
func (m *Model) runCommand(c string) tea.Cmd {
	switch c {
	case "":
	case "q", "q!", "qa", "qa!", "quit":
		return m.quit()
	case "h", "help":
		m.help, m.helpOffset = true, 0
	case "$":
		m.moveTo(bigJump)
	default:
		n, err := strconv.Atoi(c)
		if err != nil {
			return m.runTyped(c)
		}
		m.moveTo(n - 1)
	}
	return nil
}

// editLine applies one key to a line being typed: text appends, ⌫
// deletes a rune, ctrl+w a word and ctrl+u the line.
func editLine(line, key, text string) string {
	switch key {
	case "backspace", "ctrl+h":
		_, n := utf8.DecodeLastRuneInString(line)
		return line[:len(line)-n]
	case "ctrl+w":
		line = strings.TrimRight(line, " ")
		return line[:strings.LastIndex(line, " ")+1]
	case "ctrl+u":
		return ""
	}
	return line + text // empty for a special key
}

// windowKey is the key after ctrl+w: the list is left of the detail, or
// above it, so h and k focus the list, l and j the detail, and w the
// other one. Any other key only ends the wait.
func (m *Model) windowKey(key string) {
	m.window = false
	switch key {
	case "h", "k", "left", "up":
		m.detailFocus = false
	case "l", "j", "right", "down":
		m.detailFocus = true
	case "w", "ctrl+w":
		m.detailFocus = !m.detailFocus
	}
}

// onDetail reports whether the movement keys scroll the detail: it has
// the focus, or the screen is all detail (health).
func (m *Model) onDetail() bool { return m.detailFocus || m.cur == scrHealth }

// position is where the focused pane stands: the list's cursor or the
// detail's scroll.
func (m *Model) position() int {
	if m.onDetail() {
		return m.panes[m.cur].scroll
	}
	return m.panes[m.cur].cursor
}

// moveTo puts the focused pane at i, cut to its rows or lines by clamp.
func (m *Model) moveTo(i int) {
	if m.onDetail() {
		m.follow = i >= bigJump
		m.panes[m.cur].scroll = i
		return
	}
	m.selectRow(i)
}

// selectRow moves the list's cursor; a new row's detail starts at its
// top.
func (m *Model) selectRow(i int) {
	p := &m.panes[m.cur]
	if i != p.cursor {
		p.cursor, p.scroll, m.follow = i, 0, false
	}
}

// move moves the cursor, or scrolls the detail when it has the focus.
func (m *Model) move(key string) {
	at, page, seen := m.position(), max(1, m.bodyHeight()/2), m.visible()
	switch key {
	case "up", "k":
		m.moveTo(at - 1)
	case "down", "j":
		m.moveTo(at + 1)
	case "pgup":
		m.moveTo(at - page)
	case "pgdown", "space":
		m.moveTo(at + page)
	case "ctrl+u":
		m.moveTo(at - max(1, seen/2))
	case "ctrl+d":
		m.moveTo(at + max(1, seen/2))
	case "ctrl+b": // vi keeps two lines of the page before in sight
		m.moveTo(at - max(1, seen-2))
	case "ctrl+f":
		m.moveTo(at + max(1, seen-2))
	case "home", "g": // the second g of vi's gg changes nothing
		m.moveTo(0)
	case "end", "G":
		m.moveTo(bigJump)
	case "H", "M", "L":
		m.moveInView(key)
	}
}

// moveInView moves the cursor to the first, middle or last row in view.
// The detail has no cursor to move.
func (m *Model) moveInView(key string) {
	if m.onDetail() {
		return
	}
	first := m.panes[m.cur].offset
	last := max(first, min(first+m.visible(), len(m.listing(m.cur).rows))-1)
	switch key {
	case "H":
		m.selectRow(first)
	case "M":
		m.selectRow((first + last) / 2)
	case "L":
		m.selectRow(last)
	}
}

// nextMatch moves the list's cursor by d among the rows the filter kept,
// around the ends as vi's search does, also while the detail has the
// focus.
func (m *Model) nextMatch(d int) {
	p := m.panes[m.cur]
	if p.filter == "" {
		m.note = "no filter to walk: / sets one"
		return
	}
	if n := len(m.listing(m.cur).rows); n > 0 {
		m.selectRow((p.cursor + d + n) % n)
	}
}

// sequenceKey: on the conversations screen s opens the selected one, as
// ⏎ does; elsewhere it shows the sequence screen.
func (m *Model) sequenceKey() tea.Cmd {
	if m.cur == scrConversations {
		return m.open()
	}
	m.switchTo(scrSequence)
	return nil
}

// switchTo jumps to screen s from the tab keys: a fresh start, so the
// back stack and the conversations' scope are dropped.
func (m *Model) switchTo(s screen) {
	m.cur, m.back, m.scope, m.detailFocus = s, nil, scope{}, false
}

// push enters screen s from the current one (⏎), at its top. It
// remembers the current place, so the caller sets the new scope or
// conversation only after it.
func (m *Model) push(s screen) {
	m.back = append(m.back, place{screen: m.cur, pane: m.panes[m.cur], scope: m.scope, conv: m.conv, code: m.code})
	m.cur, m.detailFocus = s, false
	m.panes[s] = pane{}
}

// goBack returns to the place ⏎ came from: its screen, row, filter,
// scope and conversation. With nothing to go back to, esc drops the
// scope in place.
func (m *Model) goBack() {
	if m.detailFocus && (m.cur != scrOutput || len(m.back) == 0) { // a run's output is left at once
		m.detailFocus = false
		return
	}
	if len(m.back) == 0 {
		if m.cur == scrConversations && m.scope != (scope{}) {
			m.scope, m.panes[scrConversations] = scope{}, pane{}
		}
		return
	}
	p := m.back[len(m.back)-1]
	m.back = m.back[:len(m.back)-1]
	m.cur, m.scope, m.conv, m.code = p.screen, p.scope, p.conv, p.code
	m.panes[p.screen] = p.pane
	m.detailFocus = false
}

// open is ⏎: one step further down the walk mesh → conversation → step →
// thread (and a thread back to a conversation). On a host it lists what
// can be done with it, on a run it goes ahead with what that listed.
func (m *Model) open() tea.Cmd {
	switch m.cur {
	case scrHosts:
		m.openMenu()
		return nil
	case scrOutput:
		return m.openJob()
	}
	if i := m.selected(m.cur); i >= 0 {
		m.openRow(i)
	}
	return nil
}

// openRow opens the explorer's row i.
func (m *Model) openRow(i int) {
	switch m.cur {
	case scrServices:
		m.push(scrConversations)
		m.scope = scope{service: m.vm.Services[i].Name}
	case scrEdges:
		if kind, _ := m.edgeItem(i); kind != itemEdge {
			m.note = "nothing to open: the route map's hops carry no conversations of their own"
			return
		}
		m.push(scrConversations)
		m.scope = scope{from: m.vm.Edges[i].From, to: m.vm.Edges[i].To}
	case scrConversations:
		m.push(scrSequence)
		m.conv = i
	case scrSequence:
		m.openThread(i)
	case scrThreads:
		m.openStory(i)
	case scrProcesses:
		m.showCode()
	case scrCode:
		m.detailFocus = true
	}
}

// openThread opens the story of step i's own thread; without one it
// says why in the footer instead of doing nothing silently.
func (m *Model) openThread(i int) {
	c, _ := m.conversation()
	s := c.Steps[i]
	if s.Lane < 0 || s.Lane >= len(c.Lifelines) || c.Lifelines[s.Lane].Thread == "" {
		m.note = "no thread story: no traced thread on this step's side"
		return
	}
	lane := c.Lifelines[s.Lane]
	t := slices.IndexFunc(m.vm.Threads, func(t viewmodel.ThreadStory) bool { return t.Lifeline == lane })
	if t < 0 {
		m.note = "no thread story: the model holds none for this lifeline"
		return
	}
	m.push(scrThreads)
	m.panes[scrThreads].cursor = t
}

// openStory opens the conversation of story i's newest entry, at that
// step, or notes why it cannot.
func (m *Model) openStory(i int) {
	es := m.vm.Threads[i].Entries
	if len(es) == 0 {
		m.note = "no conversation: the story kept no entries"
		return
	}
	e := es[len(es)-1]
	c := slices.IndexFunc(m.vm.Conversations, func(c viewmodel.Conversation) bool { return c.ID == e.Conversation })
	if c < 0 { // the entry's conversation is past the model's cap
		m.note = "no conversation: " + e.Conversation + " is past the model's cap of kept conversations"
		return
	}
	m.push(scrSequence)
	m.conv = c
	m.panes[scrSequence].cursor = e.Step - 1
}
