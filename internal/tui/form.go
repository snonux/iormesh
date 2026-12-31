package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/iormesh/internal/termsafe"
)

// A command's form: one row per field, the rarely needed ones folded
// under "more options", and a Run row. Under it stand what the selected
// field means and the command line the form amounts to, so a form also
// teaches the shell command. ⏎ goes from field to field and on Run runs
// it; nothing runs before that.

// form is the open form.
type form struct {
	normal, web, vi bool
	cmd             *Command
	values          Values
	at              int
	more            bool
	caret           int
	top             int
	// menu marks a form opened from the menu, where esc returns to.
	menu bool
	// options, picked and pickAt are the list ⏎ opens on a field.
	options []string
	picked  map[string]bool
	pickAt  int
}

// formRow is a row: a field, or the more or the Run line.
type formRow struct {
	kind  int
	field Field
}

const (
	rowField = iota
	rowMore
	rowRun
)

// labelWidth is the labels' column.
const labelWidth = 22

// openForm shows c's form filled in with v: at the first needed field
// that is empty, else on Run. Folded fields with a value are shown.
func (m *Model) openForm(c *Command, v Values) {
	f := &form{cmd: c, values: Values{}}
	maps.Copy(f.values, v)
	c.fill(f.values)
	rows := f.rows()
	f.at = slices.IndexFunc(rows, func(r formRow) bool {
		return r.kind == rowField && (r.field.Required || r.field.Kind == Secret) && f.values[r.field.key()] == ""
	})
	if f.at < 0 {
		f.at = len(rows) - 1
	}
	m.form, m.page = f, pageForm
	f.toEnd()
}

// rows are the visible rows.
func (f *form) rows() []formRow {
	var out, folded []formRow
	for _, fd := range f.cmd.Fields {
		if fd.Advanced {
			folded = append(folded, formRow{field: fd})
			continue
		}
		out = append(out, formRow{field: fd})
	}
	if len(folded) > 0 {
		out = append(out, formRow{kind: rowMore})
		if f.more {
			out = append(out, folded...)
		}
	}
	return append(out, formRow{kind: rowRun})
}

func (f *form) row() formRow {
	rows := f.rows()
	f.at = max(0, min(f.at, len(rows)-1))
	return rows[f.at]
}

// typing reports whether keys write into the selected row.
func (r formRow) typing() bool {
	return r.kind == rowField && (r.field.Kind == Text || r.field.Kind == Words || r.field.Kind == Secret)
}

func (f *form) toEnd() {
	if r := f.row(); r.typing() {
		f.caret = len([]rune(f.values[r.field.key()]))
	}
}

func (f *form) move(d int) {
	n := len(f.rows())
	f.at = (f.at + d + n) % n
	f.toEnd()
}

// formKey applies a key to the form.
func (m *Model) formKey(key, text string) tea.Cmd {
	f := m.form
	r := f.row()
	if key == "ctrl+n" || key == "esc" && (f.web || f.vi) && !f.normal {
		f.normal, f.vi = true, true
		return nil
	}
	if f.normal {
		switch key {
		case "j", "k", "g", "G", "ctrl+d", "ctrl+u", "ctrl+f", "ctrl+b":
			last := len(f.rows()) - 1
			by := max(1, m.bodyHeight()/2)
			step := map[string]int{"j": 1, "k": -1, "g": -last, "G": last, "ctrl+d": by, "ctrl+u": -by, "ctrl+f": 2 * by, "ctrl+b": -2 * by}
			f.at = max(0, min(last, f.at+step[key]))
			f.toEnd()
			return nil
		case "h", "q":
			key = "esc"
		case "i", "l":
			if r.typing() {
				f.normal = false
				return nil
			}
			return m.formEnter(r)
		case "enter":
			if r.typing() && len(m.options(r.field)) == 0 {
				f.normal = false
				return nil
			}
		default:
			if len(text) > 0 && key != "space" {
				return nil
			}
		}
		if r.typing() && key != "enter" && key != "esc" && key != "ctrl+r" && key != "tab" && key != "shift+tab" && key != "up" && key != "down" {
			return nil
		}
	}
	switch key {
	case "esc":
		m.page = pageNone
		if f.menu {
			m.page = pageMenu
		}
		return nil
	case "ctrl+r":
		return m.runForm()
	case "down", "tab":
		f.move(1)
		return nil
	case "up", "shift+tab":
		f.move(-1)
		return nil
	case "enter":
		return m.formEnter(r)
	}
	if r.typing() {
		k := r.field.key()
		f.values[k], f.caret = editAt(f.values[k], f.caret, key, text)
		return nil
	}
	switch key {
	case "j":
		f.move(1)
	case "k":
		f.move(-1)
	case "space", "right", "l":
		f.change(r, 1)
	case "left", "h":
		f.change(r, -1)
	}
	return nil
}

// change flips a switch, steps a choice or folds the options.
func (f *form) change(r formRow, d int) {
	k := r.field.key()
	switch {
	case r.kind == rowMore:
		f.more = !f.more
	case r.kind == rowRun:
	case r.field.Kind == Bool:
		f.values.setBool(r.field, !f.values.enabled(r.field))
	case r.field.Kind == Choice:
		cs := r.field.options()
		f.values[k] = cs[(slices.Index(cs, f.values[k])+d+len(cs))%len(cs)]
	}
}

// options are a Choice's, with the empty one when it may be left out.
func (f Field) options() []string {
	if f.Required {
		return f.Choices
	}
	return append([]string{""}, f.Choices...)
}

// formEnter is ⏎: run on Run, flip a switch, open a field's list, else go
// on to the next row.
func (m *Model) formEnter(r formRow) tea.Cmd {
	f := m.form
	switch {
	case r.kind == rowRun:
		return m.runForm()
	case r.kind == rowMore || r.field.Kind == Bool:
		f.change(r, 1)
	case len(m.options(r.field)) > 0:
		m.openPick(r.field)
	default:
		f.move(1)
	}
	return nil
}

// runForm runs the form, or says what is missing and goes there.
func (m *Model) runForm() tea.Cmd {
	f := m.form
	for i, r := range f.rows() {
		if r.kind == rowField && r.field.Required && strings.TrimSpace(f.values[r.field.key()]) == "" {
			f.at = i
			f.toEnd()
			m.note = r.field.Label + " is needed"
			return nil
		}
	}
	if _, err := f.cmd.Args(f.values); err != nil {
		m.note = errLine(err)
		return nil
	}
	return m.ask(f.cmd, f.values)
}

// options are what field fd can be picked from: its choices, or the
// registered hosts or projects.
func (m *Model) options(fd Field) []string {
	if fd.Kind == Choice {
		return fd.options()
	}
	var out []string
	for _, h := range m.hosts {
		name := h.Target
		switch fd.Source {
		case SourceNone:
			return nil
		case SourceProjects:
			name = h.Project
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// openPick opens fd's list, what the field holds ticked.
func (m *Model) openPick(fd Field) {
	f := m.form
	f.options, f.picked, f.pickAt = m.options(fd), map[string]bool{}, 0
	words, err := splitWords(f.values[fd.key()])
	if fd.Kind != Words || err != nil {
		words = []string{f.values[fd.key()]}
	}
	for _, w := range words {
		if i := slices.Index(f.options, w); i >= 0 {
			f.picked[w], f.pickAt = true, i
		}
	}
	m.page = pagePick
}

// pickKey applies a key to the list: ⏎ takes the row, or where several
// can be, the ticked ones.
func (m *Model) pickKey(key string) {
	f := m.form
	fd := f.row().field
	switch key {
	case "esc", "h", "left":
		m.page = pageForm
	case "j", "down", "tab":
		f.pickAt = min(f.pickAt+1, len(f.options)-1)
	case "k", "up", "shift+tab":
		f.pickAt = max(f.pickAt-1, 0)
	case "ctrl+d", "ctrl+f", "pgdown":
		f.pickAt = min(len(f.options)-1, f.pickAt+max(1, m.bodyHeight()/2))
	case "ctrl+u", "ctrl+b", "pgup":
		f.pickAt = max(0, f.pickAt-max(1, m.bodyHeight()/2))
	case "g", "home":
		f.pickAt = 0
	case "G", "end":
		f.pickAt = len(f.options) - 1
	case "space", "x":
		if fd.Kind == Words {
			o := f.options[f.pickAt]
			f.picked[o] = !f.picked[o]
		}
	case "enter", "l", "right":
		m.takePicked(fd)
	}
}

// takePicked fills the field in: values typed into it that the list does
// not know stay.
func (m *Model) takePicked(fd Field) {
	f := m.form
	m.page = pageForm
	if fd.Kind != Words {
		f.values[fd.key()] = f.options[f.pickAt]
		f.move(1)
		return
	}
	v := Values{}
	words, _ := splitWords(f.values[fd.key()])
	for _, w := range words {
		if !slices.Contains(f.options, w) {
			v.add(fd, w)
		}
	}
	any := false
	for _, o := range f.options {
		if f.picked[o] {
			v.add(fd, o)
			any = true
		}
	}
	if !any && v[fd.key()] == "" { // nothing ticked: the row the cursor is on
		v.add(fd, f.options[f.pickAt])
	}
	f.values[fd.key()] = v[fd.key()]
	f.move(1)
}

// formLines draws the form over the body.
func (m *Model) formLines() []string {
	f := m.form
	title := f.cmd.Title
	if f.web {
		title = "Web draft · review before running · " + title
	}
	lines := []string{m.st.title.Render(fit(" "+title, m.width))}
	for _, l := range wrapped(f.cmd.Help, m.width-1) {
		lines = append(lines, m.st.faint.Render(fit(" "+l, m.width)))
	}
	lines = append(lines, fit("", m.width))
	at := 0
	for i, r := range f.rows() {
		if r.kind == rowRun {
			lines = append(lines, fit("", m.width))
		}
		l := fit(m.formRow(r, i == f.at), m.width)
		if i == f.at {
			at = len(lines)
			if f.normal || !r.typing() {
				l = m.st.sel.Render(l)
			}
		}
		lines = append(lines, l)
	}
	n := max(1, m.bodyHeight()-m.footRows())
	f.top = scrollTo(f.top, at, n)
	if at < n {
		f.top = 0
	}
	return m.pageLines(window(lines, f.top, n), []string{m.fieldHelp(f.row()), "$ " + m.preview()})
}

// formRow is one row's text.
func (m *Model) formRow(r formRow, on bool) string {
	f := m.form
	switch r.kind {
	case rowMore:
		n := 0
		for _, fd := range f.cmd.Fields {
			if fd.Advanced {
				n++
			}
		}
		if f.more {
			return " ▾ Fewer options"
		}
		return fmt.Sprintf(" ▸ More options (%d)", n)
	case rowRun:
		return "   [ Run ]"
	}
	fd := r.field
	mark := "   "
	if on {
		mark = " › "
	}
	label := fd.Label
	if fd.Required {
		label += " *"
	}
	return mark + fit(label, labelWidth) + " " + m.fieldText(fd, on && !f.normal)
}

// fieldText is a field's value as shown: with the caret while it is
// typed in, and what leaving it empty means otherwise.
func (m *Model) fieldText(fd Field, on bool) string {
	v := m.form.values[fd.key()]
	switch fd.Kind {
	case Bool:
		if m.form.values.enabled(fd) {
			return "[x]"
		}
		return "[ ]"
	case Choice:
		if v == "" {
			v = "(" + dash(fd.Default) + ")"
		}
		return "‹ " + v + " ›"
	case Secret:
		v = strings.Repeat("•", len([]rune(v)))
	}
	switch {
	case on:
		return m.typedText(v, m.form.caret, m.width-labelWidth-6)
	case v == "" && fd.Default != "":
		return m.st.faint.Render("(" + fd.Default + ")")
	}
	return termsafe.String(v)
}

// typedText is a line being typed, its caret shown, cut on the left when
// it is wider than w.
func (m *Model) typedText(v string, caret, w int) string {
	rs := append([]rune(v), ' ')
	caret = max(0, min(caret, len(rs)-1))
	left, at, right := string(rs[:caret]), string(rs[caret]), string(rs[caret+1:])
	if over := ansi.StringWidth(left) - max(1, w-2); over > 0 {
		left = "…" + ansi.TruncateLeft(left, over+1, "")
	}
	return left + m.st.sel.Render(at) + right
}

// fieldHelp says what the selected row wants.
func (m *Model) fieldHelp(r formRow) string {
	switch r.kind {
	case rowMore:
		return "Options that are rarely needed."
	case rowRun:
		return "⏎ runs it. This is the same as typing in a shell:"
	}
	h := r.field.Help
	if r.field.Default != "" {
		h += " Empty: " + r.field.Default + "."
	}
	return h
}

// preview is the command line the form amounts to; what is still missing
// is named in it.
func (m *Model) preview() string {
	f := m.form
	v := maps.Clone(f.values)
	for _, fd := range f.cmd.Fields {
		if fd.Required && strings.TrimSpace(v[fd.key()]) == "" {
			v[fd.key()] = strings.ToUpper(strings.ReplaceAll(fd.Label, " ", "-"))
		}
	}
	args, err := f.cmd.Args(v)
	if err != nil {
		return errLine(err)
	}
	return termsafe.String(commandLine(args))
}

// pickLines draws a field's list over the body.
func (m *Model) pickLines() []string {
	f := m.form
	fd := f.row().field
	n := max(1, m.bodyHeight()-m.footRows())
	lines := []string{m.st.title.Render(fit(" "+fd.Label, m.width))}
	for i, o := range f.options {
		if o == "" {
			o = "(" + dash(fd.Default) + ")"
		}
		box := ""
		if fd.Kind == Words {
			box = "[ ] "
			if f.picked[o] {
				box = "[x] "
			}
		}
		l := fit("   "+box+o, m.width)
		if i == f.pickAt {
			l = m.st.sel.Render(l)
		}
		lines = append(lines, l)
	}
	return m.pageLines(window(lines, scrollTo(0, f.pickAt+1, n), n), []string{fd.Help})
}

// formFooter is the keys of the selected row.
func (m *Model) formFooter() string {
	if m.page == pagePick {
		if m.form.row().field.Kind == Words {
			return "jk move · space tick · ⏎ take the ticked ones · esc back"
		}
		return "jk move · ⏎ take it · esc back"
	}
	if m.form.normal {
		return "NORMAL · jk move · g/G ends · i edit · l open · ⏎ choose · h cancel"
	}
	if m.form.web || m.form.vi {
		return "INSERT · esc normal · ⏎ next · ctrl+r run"
	}
	r := m.form.row()
	switch {
	case r.kind == rowRun:
		return "⏎ run · ↑↓ change something · esc cancel"
	case r.kind == rowMore:
		return "⏎ show or hide them · ↑↓ move · esc cancel"
	case r.field.Kind == Bool:
		return "space switch · ↑↓ move · ctrl+r run · esc cancel"
	case len(m.options(r.field)) > 0:
		return "⏎ choose from a list · ↑↓ move · ctrl+r run · esc cancel"
	}
	return "type · ctrl+n normal · ⏎ next · ↑↓ move · ctrl+r run · esc cancel"
}

// editAt applies a key to line, a text field with its caret at rune pos.
func editAt(line string, pos int, key, text string) (string, int) {
	rs := []rune(line)
	pos = max(0, min(pos, len(rs)))
	switch key {
	case "left", "ctrl+b":
		return line, max(0, pos-1)
	case "right", "ctrl+f":
		return line, min(len(rs), pos+1)
	case "home", "ctrl+a":
		return line, 0
	case "end", "ctrl+e":
		return line, len(rs)
	case "delete", "ctrl+d":
		if pos < len(rs) {
			rs = slices.Delete(rs, pos, pos+1)
		}
		return string(rs), pos
	case "backspace", "ctrl+h", "ctrl+w", "ctrl+u":
		left := editLine(string(rs[:pos]), key, "")
		return left + string(rs[pos:]), len([]rune(left))
	}
	in := []rune(text)
	return string(slices.Insert(rs, pos, in...)), pos + len(in)
}

// paste adds pasted text to whatever is being typed, as one line.
func (m *Model) paste(text string) {
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text))
	switch {
	case m.prompt != nil && m.prompt.line != nil:
		m.prompt.text += text
	case m.prompt != nil:
	case m.page == pageForm && !m.form.normal && m.form.row().typing():
		k := m.form.row().field.key()
		m.form.values[k], m.form.caret = editAt(m.form.values[k], m.form.caret, "", text)
	case m.page != pageNone:
	case m.commanding:
		m.command += text
	case m.filtering:
		m.panes[m.cur].filter += text
	}
}
