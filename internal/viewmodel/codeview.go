package viewmodel

import (
	"fmt"
	"io"
	"strings"
)

// WriteCode prints the code view (`show code`): each process's call tree
// without the language's own code, a function a line, then where the
// source of its functions is missing from.
func WriteCode(w io.Writer, m Model) error {
	m = safeModel(m)
	var b strings.Builder
	n := 0
	for _, p := range m.Processes {
		if len(p.Calls) == 0 {
			continue
		}
		if n++; n > 1 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "process    %s\n", CodeTitle(p))
		for _, c := range OwnCalls(m.Functions, p.Calls) {
			fmt.Fprintf(&b, "  %s%s  %s\n", strings.Repeat("  ", c.Depth), m.Functions[c.Function].Text, CallNote(c))
		}
		b.WriteString(StacksNote(p, "  "))
	}
	if n == 0 {
		b.WriteString(NoCode + "\n")
	} else if len(m.Sources) == 0 {
		b.WriteString("\n" + NoSource + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// NoCode and NoSource say what is missing when there is no call tree and
// no source to show.
const (
	NoCode = "no call stacks: register the project with -java (Java) or -stacks (Go, Rust, C, C++, Python, " +
		"Ruby, Bash) and deploy it"
	NoSource = "no source: name its directories on this machine with `iormeshctl source -project P DIR`, or find it with `iormeshctl find-source DIR`, then build"
)

// CodeTitle names a process over its call tree.
func CodeTitle(p Process) string {
	return fmt.Sprintf("%s/%s/%s[%d]", p.Project, p.Host, p.Comm, p.PID)
}

// CallNote is a call's counts and what was done right from it.
func CallNote(c Call) string {
	out := fmt.Sprintf("%d events, %d B", c.Events, c.Bytes)
	if d := DidText(c); d != "" {
		out += "; " + d
	}
	return out
}

// DidText lists what was done right from c.
func DidText(c Call) string {
	d := strings.Join(c.Did, ", ")
	if c.MoreDid {
		d += ", …"
	}
	return d
}

// StacksNote says what p's tree lacks, a line each, "" when nothing.
func StacksNote(p Process, indent string) string {
	var b strings.Builder
	if p.MoreStacks > 0 {
		fmt.Fprintf(&b, "%struncated: %d more call stacks, the rarest\n", indent, p.MoreStacks)
	}
	if p.UnlistedStackEvents > 0 {
		fmt.Fprintf(&b, "%struncated: %d events of further call stacks\n", indent, p.UnlistedStackEvents)
	}
	return b.String()
}

// SourceNote says what to know of f's source before reading it: where it
// is, that it is missing, or that the copy does not fit the trace. ""
// for a function whose file is found and fits.
func SourceNote(m Model, f Function) string {
	switch {
	case f.Source == 0 && f.File == "":
		return "the program does not say where this function's source is"
	case f.Source == 0 && len(m.Sources) == 0:
		return NoSource
	case f.Source == 0:
		return NotNamed(f)
	case len(m.Sources[f.Source-1].Lines) == 0:
		return "the file is too large to show here"
	case f.From == 0:
		return "this copy has no such function at that line: what ran was likely another version"
	}
	return ""
}

// NotNamed says of a function whose file was not found where to name it.
func NotNamed(f Function) string {
	if f.Library != "" {
		return "the source of the library " + f.Library + " is not named: `iormeshctl find-source` looks for it on this machine"
	}
	return "its file is not among the project's source directories (iormeshctl source, or find-source to look for it)"
}

// SourceLines are f's lines, numbered, the one it was at marked with >;
// around says how many lines to show about a line outside any function.
// None without source.
func SourceLines(m Model, f Function, around int) []string {
	if f.Source == 0 {
		return nil
	}
	lines := m.Sources[f.Source-1].Lines
	from, to := f.From, f.To
	if from == 0 {
		from, to = int(f.Line)-around, int(f.Line)+around
	}
	from, to = max(1, from), min(to, len(lines))
	var out []string
	for n := from; n <= to; n++ {
		mark := " "
		if n == int(f.Line) {
			mark = ">"
		}
		out = append(out, fmt.Sprintf("%s%5d  %s", mark, n, lines[n-1]))
	}
	return out
}

// sourceAround is how much of a file WriteFunctions shows of a function it
// does not find.
const sourceAround = 10

// WriteFunctions prints the functions glob matches (`show code GLOB`):
// where each was called from and what it called, and its source.
func WriteFunctions(w io.Writer, m Model, glob string) error {
	m = safeModel(m)
	var b strings.Builder
	n := 0
	for i, f := range m.Functions {
		if !f.Matches(glob) {
			continue
		}
		if n++; n > 1 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "function   %s  (%s, %s)\n", f.Text, f.Project, dashed(f.Lang))
		for _, p := range m.Processes {
			writeUses(&b, m, p, i)
		}
		if f.Library != "" {
			fmt.Fprintf(&b, "  library  %s\n", f.Library)
		}
		if f.Source > 0 {
			fmt.Fprintf(&b, "  source   %s\n", m.Sources[f.Source-1].Place())
		}
		if note := SourceNote(m, f); note != "" {
			fmt.Fprintf(&b, "  note     %s\n", note)
		}
		for _, l := range SourceLines(m, f, sourceAround) {
			b.WriteString(l + "\n")
		}
	}
	if n == 0 {
		return fmt.Errorf("no function in the build's call stacks matches %q (show code lists them)", glob)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// writeUses prints where function i stands in p's tree.
func writeUses(b *strings.Builder, m Model, p Process, i int) {
	for at, c := range p.Calls {
		if c.Function != i {
			continue
		}
		fmt.Fprintf(b, "  in       %s: %s\n", CodeTitle(p), CallNote(c))
		if up := Caller(p.Calls, at); up >= 0 {
			fmt.Fprintf(b, "    called by %s\n", m.Functions[p.Calls[up].Function].Text)
		}
		for j := at + 1; j < len(p.Calls) && p.Calls[j].Depth > c.Depth; j++ {
			if p.Calls[j].Depth == c.Depth+1 {
				fmt.Fprintf(b, "    calls     %s\n", m.Functions[p.Calls[j].Function].Text)
			}
		}
	}
}

// Caller is the index of the call that calls[at] was made from, -1 for an
// outermost one.
func Caller(calls []Call, at int) int {
	for i := at - 1; i >= 0; i-- {
		if calls[i].Depth < calls[at].Depth {
			return i
		}
	}
	return -1
}

// Code is what `show code -json` prints: the processes' call trees with the
// functions they point into, and the source files.
type Code struct {
	Processes []CodeProcess `json:"processes"`
	Functions []Function    `json:"functions"`
	Sources   []SourceFile  `json:"sources"`
}

// CodeProcess is a process and its call tree.
type CodeProcess struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Calls      []Call `json:"calls"`
	MoreStacks int    `json:"more_stacks"`
}

// CodeOf is m's code; with a glob, the functions it matches alone.
func CodeOf(m Model, glob string) Code {
	out := Code{Processes: []CodeProcess{}, Functions: nonNil(m.Functions), Sources: nonNil(m.Sources)}
	if glob != "" {
		out.Functions = []Function{}
		for _, f := range m.Functions {
			if f.Matches(glob) {
				out.Functions = append(out.Functions, f)
			}
		}
		return out
	}
	for _, p := range m.Processes {
		if len(p.Calls) > 0 {
			out.Processes = append(out.Processes, CodeProcess{p.ID, CodeTitle(p), p.Calls, p.MoreStacks})
		}
	}
	return out
}
