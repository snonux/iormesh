package tui

import (
	"fmt"
	"net"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// The actions menu (a): first what can be done with the selected row,
// its form filled in from it, then every command there is, by what one
// wants to do. / narrows it to the lines holding a word.

// menuItem is one line of the menu: a heading, or something to do.
type menuItem struct {
	head        bool
	title, help string
	cmd         *Command
	values      Values
}

// openMenu shows the menu.
func (m *Model) openMenu() {
	m.page, m.menuAt, m.menuTop, m.menuFilter, m.filtering = pageMenu, 0, 0, "", false
	m.menuMove(0)
}

// menuItems are the lines the filter leaves; a heading stays with a line
// under it.
func (m *Model) menuItems() []menuItem {
	var all []menuItem
	if about, items := m.actions(); len(items) > 0 {
		all = append(append(all, menuItem{head: true, title: "For " + about}), items...)
	}
	group := ""
	for i := range m.commands {
		c := &m.commands[i]
		if c.Group != group {
			group = c.Group
			all = append(all, menuItem{head: true, title: group})
		}
		all = append(all, menuItem{title: c.Title, help: c.Help, cmd: c, values: m.defaults(c)})
	}
	f := strings.ToLower(m.menuFilter)
	var out []menuItem
	for i, it := range all {
		switch {
		case !it.head && !it.holds(f):
		case it.head && !holdsUnder(all[i+1:], f):
		default:
			out = append(out, it)
		}
	}
	return out
}

// holds reports whether the line, its subcommand or its help holds f.
func (it menuItem) holds(f string) bool {
	return strings.Contains(strings.ToLower(it.title+" "+strings.Join(it.cmd.Name, " ")+" "+it.help), f)
}

// holdsUnder reports whether a line before the next heading holds f.
func holdsUnder(items []menuItem, f string) bool {
	for _, it := range items {
		if it.head {
			return false
		}
		if it.holds(f) {
			return true
		}
	}
	return false
}

// menuMove moves the menu's cursor by d lines, over the headings.
func (m *Model) menuMove(d int) {
	items := m.menuItems()
	at, step := max(0, min(m.menuAt+d, len(items)-1)), 1
	if d < 0 {
		step = -1
	}
	for i := at; i >= 0 && i < len(items); i += step {
		if !items[i].head {
			m.menuAt = i
			return
		}
	}
	if at < len(items) && items[at].head { // a heading at the end moved to: stay on its first line
		m.menuAt = at + 1
	}
}

// menuKey applies a key to the menu.
func (m *Model) menuKey(key, text string) tea.Cmd {
	if m.filtering {
		switch key {
		case "enter":
			m.filtering = false
			return m.menuOpen()
		case "down", "up", "tab":
			m.filtering = false
			return m.menuKey(key, text)
		case "esc":
			m.filtering, m.menuFilter = false, ""
		default:
			m.menuFilter = editLine(m.menuFilter, key, text)
		}
		m.menuAt = 0
		m.menuMove(0)
		return nil
	}
	switch key {
	case "esc", "h", "left", "backspace", "a":
		if m.menuFilter != "" {
			m.menuFilter, m.menuAt = "", 0
			m.menuMove(0)
			return nil
		}
		m.page = pageNone
	case "q":
		return m.quit()
	case "/":
		m.filtering = true
	case "j", "down", "tab":
		m.menuMove(1)
	case "k", "up", "shift+tab":
		m.menuMove(-1)
	case "ctrl+d", "pgdown", "space", "ctrl+f":
		m.menuMove(max(1, m.menuRows()/2))
	case "ctrl+u", "pgup", "ctrl+b":
		m.menuMove(-max(1, m.menuRows()/2))
	case "g", "home":
		m.menuMove(-bigJump)
	case "G", "end":
		m.menuMove(bigJump)
	case "enter", "l", "right":
		return m.menuOpen()
	}
	return nil
}

// menuOpen opens the selected line's form.
func (m *Model) menuOpen() tea.Cmd {
	items := m.menuItems()
	if m.menuAt >= len(items) || items[m.menuAt].head {
		return nil
	}
	it := items[m.menuAt]
	m.openForm(it.cmd, it.values)
	m.form.menu = true
	return nil
}

// menuRows is how many lines of the menu are in view: under them go a
// rule, what the selected line does and its subcommand.
func (m *Model) menuRows() int { return max(1, m.bodyHeight()-m.footRows()) }

// footRows is how many rows the menu and the forms keep for the help
// under them, fewer on a low terminal.
func (m *Model) footRows() int {
	switch h := m.bodyHeight(); {
	case h >= 14:
		return 5
	case h >= 7:
		return 2
	}
	return 0
}

// menuLines draws the menu over the body.
func (m *Model) menuLines() []string {
	items, rows := m.menuItems(), m.menuRows()
	lines := make([]string, len(items))
	for i, it := range items {
		if it.head {
			lines[i] = m.st.head.Render(fit(" "+it.title, m.width))
			continue
		}
		lines[i] = fit("   "+it.title, m.width)
		if i == m.menuAt {
			lines[i] = m.st.sel.Render(lines[i])
		}
	}
	about := []string{"no action holds " + m.menuFilter}
	if m.menuAt < len(items) {
		it := items[m.menuAt]
		about = []string{it.help, "iormeshctl " + strings.Join(it.cmd.Name, " ")}
	}
	top := m.menuTop
	if m.menuAt <= 1 { // the first heading comes into view with its first line
		top = 0
	}
	return m.pageLines(window(lines, top, rows), about)
}

// window is n lines from top on.
func window(lines []string, top, n int) []string {
	top = max(0, min(top, len(lines)-n))
	return lines[top:min(len(lines), top+n)]
}

// scrollTo is the first line in view that keeps line at in a window of n.
func scrollTo(top, at, n int) int { return max(0, min(top, at), at-n+1) }

// pageLines fills the body with lines and, under a rule, about.
func (m *Model) pageLines(lines, about []string) []string {
	h, foot := m.bodyHeight(), m.footRows()
	out := slices.Clone(lines)
	for len(out) < h-foot {
		out = append(out, fit("", m.width))
	}
	out = out[:h-foot]
	if foot > 0 {
		out = append(out, m.st.faint.Render(strings.Repeat("─", m.width)))
		for _, a := range about {
			for _, l := range wrapped(a, m.width-1) {
				out = append(out, fit(" "+l, m.width))
			}
		}
	}
	for len(out) < h {
		out = append(out, fit("", m.width))
	}
	return out[:h]
}

// actions is what can be done with the selected row: the row's name, and
// the commands with the values it gives them.
func (m *Model) actions() (string, []menuItem) {
	switch i := m.selected(m.cur); {
	case m.cur == scrHosts:
		return m.hostActions()
	case i < 0:
	case m.cur == scrServices:
		return m.serviceActions(m.vm.Services[i])
	case m.cur == scrEdges:
		return m.edgeActions(i)
	case m.cur == scrConversations:
		c := m.vm.Conversations[i]
		return "conversation " + c.ID, m.offers(offer{"Print its sequence as text", "show",
			Values{"View": "sequence", "Which one": c.ID}})
	case m.cur == scrSequence:
		c, _ := m.conversation()
		return m.stepActions(c.Steps[i], i)
	case m.cur == scrThreads:
		t := m.vm.Threads[i].Lifeline
		return "thread " + t.Thread, m.offers(offer{"Read its raw events", "query",
			Values{"thread": globWord(t.Thread), "host": globWord(t.Host)}})
	case m.cur == scrProcesses:
		p := m.vm.Processes[i]
		return fmt.Sprintf("%s[%d]", p.Comm, p.PID), m.offers(offer{"Read its raw events", "query",
			Values{"pid": fmt.Sprint(p.PID), "host": globWord(p.Host)}})
	}
	return "", nil
}

// offer is a command with values from the selected row and a title that
// says what it does to it.
type offer struct {
	title, name string
	values      Values
}

// offers are the menu lines of os; one whose subcommand the table lacks is
// left out.
func (m *Model) offers(os ...offer) []menuItem {
	var out []menuItem
	for _, o := range os {
		c := m.find(strings.Fields(o.name)...)
		if c == nil {
			continue
		}
		v := m.defaults(c)
		for k, val := range o.values {
			if val == "" {
				delete(v, k)
				continue
			}
			v[k] = val
		}
		out = append(out, menuItem{title: o.title, help: c.Help, cmd: c, values: v})
	}
	return out
}

// hostActions are the selected host's: the next step first. The project is
// filled in only where the host has several, so that one press never
// reaches further than the row.
func (m *Model) hostActions() (string, []menuItem) {
	r, ok := m.row()
	if !ok {
		if m.hostsErr != "" {
			return "", nil
		}
		return "a first host", m.offers(offer{"Add a host", "add", nil})
	}
	t, p := r.h.Target, ""
	n := 0
	for _, h := range m.hosts {
		if h.Target == t {
			n++
		}
	}
	if n > 1 {
		p = r.h.Project
	}
	word := viewmodel.ShellWord(t)
	add := offer{"Trace another project on it", "add", Values{"Host": t}}
	if !r.listed {
		add = offer{"Register it", "add", Values{"Host": t, "project": r.h.Project}}
		return t, m.offers(add)
	}
	start := "Start tracing, or bring the tracer up to date"
	os := []offer{
		{start, "deploy", Values{"Hosts": word, "project": p}},
		{"Collect its traces and rebuild the mesh", "refresh", Values{"Hosts": word, "project": ""}},
		{"Only collect its traces", "collect", Values{"Hosts": word, "project": p}},
		{"Restart it if tracing ended by itself, and collect", "ensure", Values{"Hosts": word, "project": p}},
		{"Restart tracing now", "deploy", Values{"Hosts": word, "project": p, "restart": "true"}},
		{"Install the tracer (the first time)", "bootstrap", Values{"Hosts": word}},
		add,
		{"Stop and remove it", "rm", Values{"Host": t, "project": p}},
	}
	if r.h.Pod { // a pod's tracer comes with its image, and its entry from the registry file
		os = slices.DeleteFunc(os, func(o offer) bool { return o.name == "bootstrap" || o.name == "add" })
	}
	next := m.nextCommand(r)
	if i := slices.IndexFunc(os, func(o offer) bool { return o.name == next }); i > 0 {
		o := os[i]
		os = slices.Insert(slices.Delete(os, i, i+1), 0, o)
	}
	about := t
	if p != "" {
		about += ", project " + p
	}
	return about, m.offers(os...)
}

// serviceActions are a service's.
func (m *Model) serviceActions(s viewmodel.Service) (string, []menuItem) {
	name := Values{}
	if len(s.Endpoints) > 0 {
		if host, port, err := net.SplitHostPort(s.Endpoints[0]); err == nil {
			name["Host pattern"], name["port"] = host, port
		}
	}
	return s.Name, m.offers(
		offer{"Give it a name", "services name", name},
		offer{"List what it talks to", "services edges", Values{"from": s.Name}})
}

// edgeActions are an edge's: a way to learn the unknown end, or to read
// the route map again.
func (m *Model) edgeActions(i int) (string, []menuItem) {
	kind, j := m.edgeItem(i)
	if kind != itemEdge {
		return "the route map", m.offers(offer{"Read the cluster's routes again", "routes discover", nil})
	}
	e := m.vm.Edges[j]
	os := []offer{{"List everything " + e.From + " talks to", "services edges", Values{"from": e.From}}}
	if e.Unresolved > 0 {
		os = append([]offer{{"Find the untraced hosts to trace too", "expand", nil}}, os...)
	}
	return e.From + " -> " + e.To, m.offers(os...)
}

// stepActions are a step's: its raw event, and a folded run's events.
func (m *Model) stepActions(s viewmodel.Step, i int) (string, []menuItem) {
	os := []offer{{"Read its raw event", "query", Values{"ref": s.Ref, "frames": "true"}}}
	if s.Count > 1 {
		if words, err := splitWords(s.RunQuery); err == nil && len(words) > 2 {
			if c := m.find("query"); c != nil {
				if v, err := c.Parse(words[2:]); err == nil {
					os = append(os, offer{fmt.Sprintf("Read the events of all its %d calls", s.Count), "query", v})
				}
			}
		}
	}
	return fmt.Sprintf("step %d", i+1), m.offers(os...)
}

// globWord is s as a pattern that matches only s (Go's path.Match).
func globWord(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}
