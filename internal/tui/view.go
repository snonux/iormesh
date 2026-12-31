package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/iormesh/internal/termsafe"
)

// Drawing a frame. A frame is exactly the terminal's height and no line
// is wider than the terminal: fit cuts every line to the width (ANSI-
// and wide-rune-aware) and pads it, and the body gets the rows between
// the title, the tab bar and the footer. Wide terminals show the list
// and the detail side by side, narrow ones one above the other.

// Layout bounds.
const (
	// minWidth and minHeight are the smallest frame worth drawing;
	// below them the explorer says so instead.
	minWidth, minHeight = 20, 6
	// sideBySide is the width from which list and detail share the rows.
	sideBySide = 100
	// chrome is the rows that are not body: title, tabs, footer.
	chrome = 3
)

// styles are the explorer's few text styles. Styling is applied after a
// line is cut to the width, and only to text that is already
// terminal-safe.
type styles struct {
	title, tab, head, sel, selDim, faint lipgloss.Style
}

func newStyles() styles {
	s := lipgloss.NewStyle()
	return styles{title: s.Bold(true), tab: s.Reverse(true), head: s.Bold(true).Underline(true),
		sel: s.Reverse(true), selDim: s.Underline(true), faint: s.Faint(true)}
}

// Render is the frame as text, for View and for tests.
func (m *Model) Render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	if m.width < minWidth || m.height < minHeight {
		return fit("terminal too small", m.width)
	}
	lines := make([]string, 0, m.height)
	lines = append(lines, m.st.title.Render(fit(m.title(), m.width)), m.tabs())
	switch {
	case m.livePanel:
		lines = append(lines, m.liveLines()...)
	case m.page == pageMenu:
		lines = append(lines, m.menuLines()...)
	case m.page == pageForm:
		lines = append(lines, m.formLines()...)
	case m.page == pagePick:
		lines = append(lines, m.pickLines()...)
	case m.help:
		lines = append(lines, m.helpLines()...)
	case m.cur == scrHealth:
		lines = append(lines, m.detailLines(scrHealth, m.width, m.bodyHeight())...)
	default:
		lines = append(lines, m.body()...)
	}
	return strings.Join(append(lines, m.footer()), "\n")
}

// title names the run: projects, its time span, a windowed build's
// window (task hk4), its size.
func (m *Model) title() string {
	t := ""
	if j := m.running(); j != nil { // first, so a narrow terminal still shows it
		t = "▶ " + termsafe.String(j.title()) + " " + j.tookText() + " · "
	}
	if m.live != nil {
		t = m.liveTitle() + t
	}
	if m.missing != "" {
		return t + "iormesh · no mesh yet"
	}
	r := m.vm.Run
	t += "iormesh · " + dash(strings.Join(r.Projects, "+"))
	if !r.First.IsZero() {
		t += fmt.Sprintf(" · %s – %s UTC", r.First.Format(timeLayout), r.Last.Format("15:04:05"))
	}
	if r.Window != "" { // only a windowed build: a full build's title is as before
		t += " · window " + r.Window
	}
	t += fmt.Sprintf(" · %d services · %d edges", len(m.vm.Services), len(m.vm.Edges))
	if n := len(m.vm.Routes); n > 0 { // only with routes: a routeless title is as before
		t += fmt.Sprintf(" · %d routed", n)
	}
	return t + fmt.Sprintf(" · %d conversations", len(m.vm.Conversations))
}

// tabs is the screen bar, the current screen highlighted; short names
// when the full ones do not fit, even without the blank after each.
func (m *Model) tabs() string {
	names, format := screenNames, " %d %s "
	switch w := tabsWidth(names); {
	case w-int(numScreens)-1 > m.width: // without the first blank
		names = screenShort
	case w > m.width:
		format = " %d %s"
	}
	var b strings.Builder
	for i, n := range names {
		label := fmt.Sprintf(format, (i+1)%10, n)
		if i == 0 && format == " %d %s" {
			label = label[1:]
		}
		if screen(i) == m.cur {
			label = m.st.tab.Render(label)
		}
		b.WriteString(label)
	}
	return fit(b.String(), m.width)
}

func tabsWidth(names [numScreens]string) int {
	w := 0
	for _, n := range names {
		w += len(n) + 4
	}
	return w
}

// footer is the line being typed, a note, else the keys: the vi ones,
// short enough for 80 columns (the help names the others).
func (m *Model) footer() string {
	p := m.panes[m.cur]
	var f string
	switch {
	case m.prompt != nil && m.prompt.line != nil:
		f = m.prompt.label + ": " + termsafe.String(m.prompt.text) + "_   ⏎ ok · esc cancel"
	case m.prompt != nil:
		return m.st.title.Render(fit(termsafe.String(m.prompt.label)+" y yes · n no   "+termsafe.String(m.prompt.about), m.width))
	case m.note != "":
		return m.st.title.Render(fit(m.note+"   (any key goes on)", m.width))
	case m.livePanel:
		f = "j/k activity · g/G ends · ctrl+d/u scroll · h close"
	case m.page == pageMenu && m.filtering:
		f = "/" + termsafe.String(m.menuFilter) + "_   ⏎ choose · ↓ ↑ move · esc clear"
	case m.page == pageMenu:
		f = "jk move · ⏎ choose · / find · esc close"
	case m.page != pageNone:
		f = m.formFooter()
	case m.filtering:
		f = "/" + termsafe.String(p.filter) + "_   ⏎ keep · esc clear"
	case m.commanding:
		f = ":" + termsafe.String(m.command) + "_   ⏎ run · tab complete · esc drop · any iormeshctl command, or a row number"
	case m.window:
		f = "ctrl+w   h k list · l j detail · w the other"
	case m.help:
		f = "j/k scroll · g/G ends · h close"
	case m.cur == scrOutput:
		f = "jk scroll · tab runs · e again · w save · x stop · h back · a actions · ? help"
		if j := m.job(); j != nil && j.appliable() {
			f = "⏎ go ahead with it · " + f
		}
	case m.cur == scrCode:
		f = "jk move · e edit · E edit at its start · l scroll code · i language's own · h back · ? help"
	case m.cur == scrHosts:
		f = "jk move · ⏎ what to do · r check again · a actions · / filter · ? help · q quit"
	default:
		f = "jk move · l open · h back · a actions · r refresh · / filter · ? help · q quit"
		if p.filter != "" {
			f = "filter " + termsafe.String(p.filter) + " · " + f
		}
	}
	return m.st.faint.Render(fit(f, m.width))
}

// helpText lists the key bindings, including the optional live controller.
func (m *Model) helpText() []string {
	help := []string{
		"a             everything there is to do; first what fits the selected row",
		"ctrl+n        normal mode in forms, i edits, h cancels",
		"r             collect and rebuild the mesh; on hosts, ask them again",
		":refresh ...  any iormeshctl command, as in a shell (tab completes)",
		"D             switch between DNS names and IPs when names are available",
		"1-9 0 s       services, edges, conversations, sequence (s), threads,",
		"              processes, health, hosts, output, code",
		"c             the code behind a process or a step: calls and source;",
		"              there e opens the line in $EDITOR, E the function's",
		"              start, and i shows the language's own code too",
		"j k  ↓ ↑      move (scrolls the detail when it has the focus)",
		"l  ⏎ →        open: service or edge -> its conversations -> sequence",
		"              -> a step's thread story -> its newest conversation;",
		"              a process -> its calls; a host -> what to do; a listed",
		"              change -> go ahead",
		"h  esc ⌫ ←    back; drops a conversations scope",
		"tab           focus the list or the detail (scroll a long stack);",
		"              ctrl+w h, ctrl+w l pick one, ctrl+w w the other",
		"/             filter the rows (⏎ keep, esc clear);  n N next, previous",
		"e w x         on output: change and run again, save it, stop it",
		"gg G          first, last (home end);  :N row N, :$ last",
		"H M L         first, middle, last row in view",
		"ctrl+d ctrl+u half a page down, up (pgdn pgup)",
		"ctrl+f ctrl+b a page down, up",
		"q :q ctrl+c   quit",
		"",
		"A step's detail holds its Java stack; a there reads its raw event.",
	}
	if m.live != nil {
		help = append([]string{"W live activity · v review web draft · x dismiss · B open browser", "P pause · R refresh · S link hosts · O send to web · U new mesh"}, help...)
	}
	return help
}

func (m *Model) helpLines() []string {
	help := m.helpText()
	help = help[max(0, min(m.helpOffset, len(help)-m.bodyHeight())):]
	out := make([]string, 0, m.bodyHeight())
	for i := range m.bodyHeight() {
		l := ""
		if i < len(help) {
			l = help[i]
		}
		out = append(out, fit(l, m.width))
	}
	return out
}

// body is the list and the detail, side by side or stacked.
func (m *Model) body() []string {
	lw, lh, dw, dh := m.layout()
	list, det := m.listLines(lw, lh), m.detailLines(m.cur, dw, dh)
	out := make([]string, 0, m.bodyHeight())
	if m.sideBySide() {
		for i := range list {
			out = append(out, list[i]+m.st.faint.Render("│")+det[i])
		}
		return out
	}
	out = append(out, list...)
	out = append(out, m.st.faint.Render(strings.Repeat("─", m.width)))
	return append(out, det...)
}

// sideBySide reports whether list and detail share the rows. A command's
// output is a table made for a whole line, so it always goes below.
func (m *Model) sideBySide() bool { return m.width >= sideBySide && m.cur != scrOutput }

// layout is the list's and the detail's width and height.
func (m *Model) layout() (lw, lh, dw, dh int) {
	h := m.bodyHeight()
	if m.cur == scrOutput { // the few runs above what the selected one printed
		lh = max(2, min(h/3, 1+min(5, len(m.jobs))))
		return m.width, lh, m.width, max(0, h-lh-1)
	}
	if m.sideBySide() {
		lw = m.width * 2 / 5
		return lw, h, m.width - lw - 1, h
	}
	lh = max(2, (h-1)/2)
	return m.width, lh, m.width, max(0, h-lh-1)
}

func (m *Model) bodyHeight() int { return max(0, m.height-chrome) }

// visible is how many rows of the focused pane are in view: the list's
// under its header, or the detail's lines.
func (m *Model) visible() int {
	_, lh, _, dh := m.layout()
	switch {
	case m.cur == scrHealth:
		return max(1, m.bodyHeight())
	case m.detailFocus:
		return max(1, dh)
	}
	return max(1, lh-1)
}

// listLines is the column header and the visible rows, the cursor's
// highlighted (underlined only while the detail has the focus).
func (m *Model) listLines(w, h int) []string {
	l, p := m.listing(m.cur), m.panes[m.cur]
	head := l.head
	if m.cur == scrConversations && m.scope != (scope{}) {
		head = "conversations " + m.scope.String() + " (esc: all)"
	}
	// One column of indent, as the rows have, so the header sits over
	// its columns.
	out := []string{m.st.head.Render(fit(" "+head, w))}
	for i := p.offset; i < len(l.rows) && len(out) < h; i++ {
		row := fit(" "+l.rows[i], w)
		switch {
		case i != p.cursor:
		case m.detailFocus:
			row = m.st.selDim.Render(row)
		default:
			row = m.st.sel.Render(row)
		}
		out = append(out, row)
	}
	for len(out) < h {
		out = append(out, fit("", w))
	}
	return out[:h]
}

// detailLines is screen s's detail, wrapped to w, from its scroll, h
// lines.
func (m *Model) detailLines(s screen, w, h int) []string {
	lines := m.detailText(s, w)
	out := make([]string, 0, h)
	for i := m.panes[s].scroll; i < len(lines) && len(out) < h; i++ {
		out = append(out, fit(lines[i], w))
	}
	for len(out) < h {
		out = append(out, fit("", w))
	}
	return out
}

// wrapped is text wrapped to w columns, as lines.
func wrapped(text string, w int) []string {
	if w <= 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(ansi.Wrap(text, w, ""), "\n"), "\n")
}

// fit cuts s to w columns and pads it to exactly w.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// clamp keeps the current screen's cursor on a row, the list scrolled
// to it, and the detail's scroll inside its text.
func (m *Model) clamp() {
	p := &m.panes[m.cur]
	n := len(m.listing(m.cur).rows)
	p.cursor = max(0, min(p.cursor, n-1))
	if m.width < minWidth || m.height < minHeight {
		return
	}
	if m.page == pageMenu {
		m.menuTop = scrollTo(m.menuTop, m.menuAt, m.menuRows())
	}
	_, lh, dw, dh := m.layout()
	if m.cur == scrHealth || m.help {
		dw, dh = m.width, m.bodyHeight()
	}
	vis := max(1, lh-1) // the header takes a row
	p.offset = max(0, min(p.offset, p.cursor), p.cursor-vis+1)
	lines := len(m.detailText(m.cur, dw))
	if m.cur == scrOutput && m.follow {
		p.scroll = lines
	}
	p.scroll = max(0, min(p.scroll, lines-dh))
}
