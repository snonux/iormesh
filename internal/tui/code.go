package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// The code screen (decision #92): the calls a process made its I/O from,
// as a tree, or the stack of one step of a conversation. The detail is the
// selected function's source with its callers, and e opens it in the
// operator's editor, which gets the terminal until it ends.

// codeAt is what the code screen shows: the calls of process proc, or with
// step not negative the stack of that step of conversation conv.
type codeAt struct{ proc, conv, step int }

// codeRow is a row of the code screen: a function, an index into the
// model's functions or -1 for a frame it does not know, and the call it is
// of the process's tree.
type codeRow struct {
	text     string
	function int
	call     viewmodel.Call
	runtime  bool
}

// codeList is the code screen's rows: the tree in reading order, or the
// stack, outermost function first as in the tree.
func (m *Model) codeList() []codeRow {
	var out []codeRow
	if s, ok := m.codeStep(); ok {
		project := viewmodel.ProjectOf(s.Ref)
		for i, text := range slices.Backward(s.Stack) {
			f, ok := m.functions[viewmodel.FunctionKey{Project: project, Text: text}]
			if !ok {
				f = -1
			}
			out = append(out, codeRow{text: text, function: f, call: viewmodel.Call{Depth: len(s.Stack) - 1 - i},
				runtime: ok && m.vm.Functions[f].Runtime})
		}
		return out
	}
	p, ok := m.codeProcess()
	if !ok {
		return nil
	}
	calls := p.Calls
	if !m.runtime {
		calls = viewmodel.OwnCalls(m.vm.Functions, calls)
	}
	for _, c := range calls {
		f := m.vm.Functions[c.Function]
		out = append(out, codeRow{text: f.Text, function: c.Function, call: c, runtime: f.Runtime})
	}
	return out
}

// codeStep is the step the code screen shows, if it shows one.
func (m *Model) codeStep() (viewmodel.Step, bool) {
	at := m.code
	if at.step < 0 || at.conv >= len(m.vm.Conversations) || at.step >= len(m.vm.Conversations[at.conv].Steps) {
		return viewmodel.Step{}, false
	}
	return m.vm.Conversations[at.conv].Steps[at.step], true
}

func (m *Model) codeProcess() (viewmodel.Process, bool) {
	if m.code.proc < 0 || m.code.proc >= len(m.vm.Processes) {
		return viewmodel.Process{}, false
	}
	return m.vm.Processes[m.code.proc], true
}

func (m *Model) codeRows() ([]string, [][]string, []int) {
	step, isStep := m.codeStep()
	title := "FUNCTION"
	if p, ok := m.codeProcess(); ok && !isStep {
		title += "  of " + viewmodel.CodeTitle(p)
	} else if isStep {
		title += "  behind " + step.Label
	}
	head := []string{title}
	if !isStep {
		head = []string{"EVENTS", title}
	}
	list := m.codeList()
	cells, idx := make([][]string, 0, len(list)), make([]int, 0, len(list))
	for i, r := range list {
		text := r.text
		if r.function >= 0 {
			text = m.vm.Functions[r.function].Short()
		}
		text = strings.Repeat("  ", min(r.call.Depth, 20)) + text
		if isStep {
			cells = append(cells, []string{text})
		} else {
			cells = append(cells, []string{fmt.Sprint(r.call.Events), text})
		}
		idx = append(idx, i)
	}
	return head, cells, idx
}

// codeDetail is row i's function: its source, then the counts and the
// callers.
func (m *Model) codeDetail(b *strings.Builder, i int) {
	list := m.codeList()
	r := list[i]
	_, isStep := m.codeStep()
	fmt.Fprintf(b, "function   %s\n", r.text)
	if r.function >= 0 {
		f := m.vm.Functions[r.function]
		if f.File != "" {
			b.WriteString("at         " + f.File)
			if f.Line > 0 {
				fmt.Fprintf(b, ":%d", f.Line)
			}
			b.WriteString("\n")
		}
		if f.Library != "" {
			fmt.Fprintf(b, "library    %s\n", f.Library)
		}
		if f.Source > 0 {
			fmt.Fprintf(b, "source     %s   (e opens it in your editor)\n", m.vm.Sources[f.Source-1].Place())
		}
	}
	if !isStep {
		fmt.Fprintf(b, "made       %s\n", viewmodel.CallNote(r.call))
	}
	var from []string
	for j, depth := i-1, r.call.Depth; j >= 0; j-- {
		if list[j].call.Depth < depth {
			from, depth = append(from, list[j].text), list[j].call.Depth
		}
	}
	for j, c := range from {
		label := "called by  "
		if j > 0 {
			label = "           "
		}
		b.WriteString(label + c + "\n")
	}
	b.WriteString("\n")
	if r.function < 0 {
		b.WriteString("no source: " + m.noSourceFor() + "\n")
		return
	}
	f := m.vm.Functions[r.function]
	if note := viewmodel.SourceNote(m.vm, f); note != "" {
		b.WriteString(note + "\n\n")
	}
	for _, l := range viewmodel.SourceLines(m.vm, f, m.bodyHeight()) {
		b.WriteString(l + "\n")
	}
}

// noSourceFor says why a step's frame leads to no function.
func (m *Model) noSourceFor() string {
	if len(m.vm.Sources) == 0 {
		return strings.TrimPrefix(viewmodel.NoSource, "no source: ")
	}
	return viewmodel.NotNamed(viewmodel.Function{})
}

// showCode is c, and ⏎ on a process: the code screen for the selected
// process or step.
func (m *Model) showCode() {
	i := m.selected(m.cur)
	switch {
	case m.cur == scrCode:
	case i >= 0 && m.cur == scrProcesses:
		if len(m.vm.Processes[i].Calls) == 0 {
			m.note = "no call stacks of this process: register it with -java or -stacks"
			return
		}
		m.push(scrCode)
		m.code = codeAt{proc: i, step: -1}
	case i >= 0 && m.cur == scrSequence:
		c, _ := m.conversation()
		if len(c.Steps[i].Stack) == 0 {
			m.note = "no code: this step has no recorded stack"
			return
		}
		m.push(scrCode)
		at := slices.IndexFunc(m.vm.Conversations, func(x viewmodel.Conversation) bool { return x.ID == c.ID })
		m.code = codeAt{conv: at, step: i}
		m.panes[scrCode].cursor = bigJump // the innermost function
		m.toOwn()
	default:
		m.note = "c shows the code behind a process (6) or a step of a sequence (4)"
	}
}

// toOwn moves the cursor from the innermost function to the innermost one
// of the program's own whose source is known.
func (m *Model) toOwn() {
	list := m.codeList()
	for i, r := range slices.Backward(list) {
		if r.function >= 0 && !r.runtime && m.vm.Functions[r.function].Source > 0 {
			m.panes[scrCode].cursor = i
			return
		}
	}
}

// toggleRuntime lists the language's own functions too, or no longer; the
// cursor stays on its function where that is still listed.
func (m *Model) toggleRuntime() {
	i := m.selected(scrCode)
	at := -1
	if i >= 0 {
		at = m.codeList()[i].function
	}
	m.runtime = !m.runtime
	if j := slices.IndexFunc(m.codeList(), func(r codeRow) bool { return r.function == at }); j >= 0 && m.panes[scrCode].filter == "" {
		m.selectRow(j)
	}
}

// editedMsg is the editor's end.
type editedMsg struct{ err error }

// edit is e: the selected function in the operator's editor, at the line
// it was at, or with start at its first line. The explorer waits, off the
// screen, until the editor ends.
func (m *Model) edit(start bool) tea.Cmd {
	i := m.selected(scrCode)
	if i < 0 || m.backend == nil {
		return nil
	}
	r := m.codeList()[i]
	if r.function < 0 {
		m.note = "nothing to edit: " + m.noSourceFor()
		return nil
	}
	f := m.vm.Functions[r.function]
	if f.Source == 0 {
		m.note = "nothing to edit: " + strings.TrimPrefix(viewmodel.SourceNote(m.vm, f), "no source: ")
		return nil
	}
	line := int(f.Line)
	if start && f.From > 0 {
		line = f.From
	}
	cmd, err := m.backend.Edit(m.vm.Sources[f.Source-1], max(1, line))
	if err != nil {
		m.note = errLine(err)
		return nil
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{err} })
}
