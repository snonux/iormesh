package viewmodel

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/report"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/source"
	"git.buetow.org/iormesh/internal/termsafe"
)

// The code behind the I/O (decision #92): per process the tree of the
// calls its events were made from, every function in it, and the source of
// those that are in the directories the operator named. A tree joins the
// process's call stacks from their outermost function on, so the calls a
// function made stand below it, down to the one that made the system call.

const (
	// MaxCalls caps a process's tree; the stacks with the fewest events
	// are left out first.
	MaxCalls = 1000
	// MaxFunctions caps the functions of all trees together.
	MaxFunctions = 1 << 15
	// maxSourceBytes caps the text of the source files in a model. A file
	// past it is named, but has no lines.
	maxSourceBytes = 16 << 20
	// maxLibraryBytes is what of it libraries may take: the project's own
	// code is what one goes to read first.
	maxLibraryBytes = maxSourceBytes / 2
)

// Function is a function of a call stack, at the line it was at.
type Function struct {
	// Text is the frame in one line, "function(file:line)", as the steps'
	// Stack and `iormeshctl query -frames` have it.
	Text    string `json:"text"`
	Project string `json:"project"`
	Name    string `json:"name"`
	// File is the source file as the program names it, "" unknown; for
	// Java the class's package and file. Line is 0 when unknown.
	File string `json:"file,omitempty"`
	Line uint32 `json:"line,omitempty"`
	Lang string `json:"lang,omitempty"`
	// Runtime marks the language's own code.
	Runtime bool `json:"runtime,omitempty"`
	// Library is the library the function is of, as its language names it,
	// "" for the program's own code and where the path does not say.
	Library string `json:"library,omitempty"`
	// Source is the function's file in Model.Sources, counted from 1; 0
	// when none was found. From and To are its first and last line there,
	// 0 when the file has no such function at Line: it is then likely
	// another version than what ran.
	Source int `json:"source,omitempty"`
	From   int `json:"from,omitempty"`
	To     int `json:"to,omitempty"`
}

// SourceFile is a file of the operator's source.
type SourceFile struct {
	Project string `json:"project"`
	// Path is below the source directory it was found in. Dir is the end of
	// that directory's path, "" when the project has only the one.
	Path string `json:"path"`
	Dir  string `json:"dir,omitempty"`
	// Lines are the file's, none when it is too large to be shown.
	Lines []string `json:"lines,omitempty"`
}

// Place is where the file is: its path, and the directory it is in where
// there are several.
func (s SourceFile) Place() string {
	if s.Dir == "" {
		return s.Path
	}
	return s.Path + "  in " + s.Dir
}

// Call is a node of a process's call tree. The tree is a list in reading
// order: what a function called follows it with a Depth one larger.
type Call struct {
	// Function is an index into Model.Functions.
	Function int `json:"f"`
	Depth    int `json:"d"`
	// Events and Bytes are those made in the function and all it called.
	Events uint64 `json:"events"`
	Bytes  uint64 `json:"bytes"`
	// Did names the first calls made right from here, "openat
	// /etc/app.conf"; MoreDid says there were others.
	Did     []string `json:"did,omitempty"`
	MoreDid bool     `json:"more_did,omitempty"`
}

// FunctionKey is what a step's frame finds its function by.
type FunctionKey struct{ Project, Text string }

// ProjectOf is the project a step's ref was recorded in.
func ProjectOf(ref string) string {
	p, _, _ := strings.Cut(ref, "/")
	return p
}

// FunctionIndex finds the functions by project and text.
func FunctionIndex(m Model) map[FunctionKey]int {
	out := make(map[FunctionKey]int, len(m.Functions))
	for i, f := range m.Functions {
		out[FunctionKey{f.Project, f.Text}] = i
	}
	return out
}

// coder fills a model's functions and sources.
type coder struct {
	m     *Model
	trees map[string]*source.Tree
	funcs map[FunctionKey]int
	files map[sourceKey]int
	bytes int
}

// sourceKey names a source file of a project.
type sourceKey struct {
	Project string
	File    source.File
}

// code fills m's call trees from the rollup's stacks, in the order of
// m.Processes, which is the rollup's, and the source of the steps' frames.
func (m *Model) code(r *report.Report, trees map[string]*source.Tree) {
	c := coder{m: m, trees: trees, funcs: map[FunctionKey]int{}, files: map[sourceKey]int{}}
	if r != nil {
		for i := range m.Processes {
			c.process(&m.Processes[i], r.Processes[i])
		}
	}
	for _, conv := range m.Conversations {
		for _, s := range conv.Steps {
			project := ProjectOf(s.Ref)
			if trees[project] == nil {
				continue
			}
			for _, text := range s.Stack {
				if f, ok := javaText(text); ok {
					c.function(project, f, true)
				}
			}
		}
	}
}

// javaText is the frame a Java frame's text describes.
func javaText(text string) (*report.Frame, bool) {
	fn, at, ok := strings.Cut(strings.TrimSuffix(text, ")"), "(")
	class, method, named := strings.Cut(fn, "#")
	if !ok || !named {
		return nil, false
	}
	m := schema.Method{Frame: text, Class: class, Method: method}
	file, line, _ := strings.Cut(at, ":")
	if n, err := strconv.ParseUint(line, 10, 32); err == nil {
		l := uint32(n)
		m.File, m.Line = file, &l
	}
	return report.JavaFrame(m), true
}

// function is f's index in the model, -1 when there is no room for it, or
// with sourced when it has no source.
func (c *coder) function(project string, f *report.Frame, sourced bool) int {
	k := FunctionKey{project, f.Text}
	if i, ok := c.funcs[k]; ok {
		return i
	}
	if len(c.m.Functions) >= MaxFunctions {
		return -1
	}
	out := Function{Text: f.Text, Project: project, Name: f.Function, File: f.File, Line: f.Line, Lang: f.Lang,
		Runtime: f.Runtime}
	t := c.trees[project]
	q := source.Query{Function: f.Function, Lang: f.Lang, File: f.File, Line: int(f.Line), Runtime: f.Runtime}
	if at, ok := t.Find(q); ok {
		out.Source, out.From, out.To = c.file(project, t, at.File), at.From, at.To
		out.Library = q.Library(at.File)
	} else if l, ok := source.LibraryOf(f.File); ok && !f.Runtime {
		out.Library = l.Name
	}
	if sourced && out.Source == 0 {
		c.funcs[k] = -1 // looked for once
		return -1
	}
	c.m.Functions = append(c.m.Functions, out)
	c.funcs[k] = len(c.m.Functions) - 1
	return c.funcs[k]
}

// file is the number of f in the model's sources.
func (c *coder) file(project string, t *source.Tree, f source.File) int {
	k := sourceKey{project, f}
	if i, ok := c.files[k]; ok {
		return i
	}
	s := SourceFile{Project: project, Path: f.Rel, Dir: t.In(f)}
	lines, n := t.Lines(f), 0
	for _, l := range lines {
		n += len(l) + 1
	}
	limit := maxSourceBytes
	if f.Root.Library {
		limit = maxLibraryBytes
	}
	if c.bytes+n <= limit {
		c.bytes += n
		s.Lines = lines
	}
	c.m.Sources = append(c.m.Sources, s)
	c.files[k] = len(c.m.Sources)
	return c.files[k]
}

// callNode is a call while its tree grows.
type callNode struct {
	Call
	kids []*callNode
}

// process makes p's tree of r's stacks, those with the most events first.
func (c *coder) process(p *Process, r report.Process) {
	p.MoreStacks, p.UnlistedStackEvents = r.MoreStacks, r.UnlistedStackEvents
	root, n := &callNode{}, 0
	for _, s := range r.Stacks {
		if n+len(s.Frames) > MaxCalls {
			p.MoreStacks++
			continue
		}
		path := make([]int, 0, len(s.Frames))
		for _, f := range slices.Backward(s.Frames) {
			path = append(path, c.function(p.Project, f, false))
		}
		if slices.Contains(path, -1) {
			p.MoreStacks++
			continue
		}
		at := root
		for _, f := range path {
			i := slices.IndexFunc(at.kids, func(k *callNode) bool { return k.Function == f })
			if i < 0 {
				i = len(at.kids)
				at.kids = append(at.kids, &callNode{Call: Call{Function: f, Depth: at.Depth + 1}})
				n++
			}
			at = at.kids[i]
			at.Events += s.Events
			at.Bytes += s.Bytes
		}
		at.addDid(s.Did, s.MoreDid)
	}
	// What the language did for itself, such as loading classes, comes last.
	slices.SortStableFunc(root.kids, func(a, b *callNode) int {
		return cmp.Or(cmp.Compare(c.ownRank(a), c.ownRank(b)), cmp.Compare(b.Events, a.Events), cmp.Compare(a.Function, b.Function))
	})
	root.list(&p.Calls)
}

// ownRank is 0 when n or a call below it is the program's own code, else 1.
func (c *coder) ownRank(n *callNode) int {
	if !c.m.Functions[n.Function].Runtime || slices.ContainsFunc(n.kids, func(k *callNode) bool { return c.ownRank(k) == 0 }) {
		return 0
	}
	return 1
}

func (c *Call) addDid(did []string, more bool) {
	c.MoreDid = c.MoreDid || more
	for _, d := range did {
		switch {
		case slices.Contains(c.Did, d):
		case len(c.Did) < report.MaxStackDid:
			c.Did = append(slices.Clip(c.Did), d)
		default:
			c.MoreDid = true
		}
	}
}

// list appends what n called to out, the most events first. The root is
// no call; its calls have depth 0.
func (n *callNode) list(out *[]Call) {
	for _, k := range n.kids {
		slices.SortStableFunc(k.kids, func(a, b *callNode) int {
			return cmp.Or(cmp.Compare(b.Events, a.Events), cmp.Compare(a.Function, b.Function))
		})
		k.Depth--
		*out = append(*out, k.Call)
		k.Depth++
		k.list(out)
	}
}

// OwnCalls is the tree calls without the language's own code: a function
// of it is left out, what it did is said of the program's function that
// called it, and what it called moves up. Where no code of the program is
// involved, the outermost function stands for the rest. The site's
// ownCalls (assets/app.js) does the same.
func OwnCalls(fs []Function, calls []Call) []Call {
	own := make([]bool, len(calls)) // the call or one below it is the program's
	for i := len(calls) - 1; i >= 0; i-- {
		own[i] = own[i] || !fs[calls[i].Function].Runtime
		for j := i - 1; own[i] && j >= 0; j-- {
			if calls[j].Depth < calls[i].Depth {
				own[j] = true
				break
			}
		}
	}
	var out []Call
	type level struct{ depth, at int } // of a listed call: its depth in calls, its place in out
	var up []level
	for i, c := range calls {
		for len(up) > 0 && up[len(up)-1].depth >= c.Depth {
			up = up[:len(up)-1]
		}
		if fs[c.Function].Runtime && (len(up) > 0 || own[i]) {
			if len(up) > 0 {
				out[up[len(up)-1].at].addDid(c.Did, c.MoreDid)
			}
			continue
		}
		up = append(up, level{c.Depth, len(out)})
		c.Depth = len(up) - 1
		out = append(out, c)
	}
	return out
}

// Matches reports whether glob names f: the whole frame, the function, or
// the function without its package and class.
func (f Function) Matches(glob string) bool {
	short := f.Name[strings.LastIndexAny(f.Name, ".#:")+1:]
	for _, s := range []string{f.Text, f.Name, short} {
		if ok, err := path.Match(glob, s); s == glob || ok && err == nil {
			return true
		}
	}
	return false
}

// Short is f's name without the directories or packages before its class,
// and where it was: what fits a list.
func (f Function) Short() string {
	name := f.Name
	switch f.Lang {
	case schema.AttributionJava:
		class, _, _ := strings.Cut(name, "#")
		name = name[strings.LastIndexByte(class, '.')+1:]
	case langs.Go:
		name = name[strings.LastIndexByte(name, '/')+1:]
	}
	if rest, ok := strings.CutPrefix(f.Text, f.Name); ok {
		return name + rest
	}
	return f.Text
}

// safeCode makes the functions and sources terminal-safe. A tab in a
// source line becomes blanks: it is no attack, and a line of code is read
// by its indent.
func safeCode(m *Model) {
	s := termsafe.String
	m.Functions = slices.Clone(m.Functions)
	for i := range m.Functions {
		f := &m.Functions[i]
		f.Text, f.Project, f.Name, f.File, f.Lang = s(f.Text), s(f.Project), s(f.Name), s(f.File), s(f.Lang)
		f.Library = s(f.Library)
	}
	m.Sources = slices.Clone(m.Sources)
	for i := range m.Sources {
		f := &m.Sources[i]
		f.Project, f.Path, f.Dir, f.Lines = s(f.Project), s(f.Path), s(f.Dir), slices.Clone(f.Lines)
		for j, l := range f.Lines {
			f.Lines[j] = s(strings.ReplaceAll(l, "\t", "    "))
		}
	}
}
