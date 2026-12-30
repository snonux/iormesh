package integrationtests

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/source"
)

const codeStacksDir = "testdata/codestacks"

// codeProgram is one program of TestCodeStacks: how it is started and what
// the code behind its open must say.
type codeProgram struct {
	name, lang string
	source     string // in codeStacksDir
	// build compiles source to the path given last; nil runs argv.
	build []string
	argv  []string // of an interpreter, before source
	// open and call are the functions at the lines marked "the open" and
	// "the call". Without debug information (stripped) they have no line.
	open, call string
	noLines    bool
	nativeOnly bool // unsupported interpreter versions show their native stack
}

func codePrograms(t *testing.T) []codeProgram {
	// A new system interpreter may have a layout the stack walker
	// does not yet know. Exercise its native fallback in that case.
	var rubyNative bool
	if ruby, err := exec.LookPath("ruby"); err == nil {
		v, err := exec.Command(ruby, "-e", `print RUBY_VERSION.match?(/^3\.[0-3]\./)`).Output()
		if err != nil {
			t.Fatal(err)
		}
		rubyNative = string(v) == "false"
	}
	programs := []codeProgram{
		{name: "c", lang: "c", source: "save.c", build: []string{"cc", "-O2", "-g"}, open: "save_order", call: "handle"},
		{name: "c without debug info", lang: "c", source: "save.c", build: []string{"cc", "-O2"},
			open: "save_order", call: "handle", noLines: true},
		{name: "c++", lang: "c++", source: "save.cc", build: []string{"c++", "-O2", "-g"},
			open: "shop::Store::save_order", call: "handle"},
		{name: "rust", lang: "rust", source: "save.rs", build: []string{"rustc", "-O", "-g"},
			open: "<save::Store>::save_order", call: "save::handle"},
		{name: "go", lang: "go", source: "save.go", build: []string{"go", "build"},
			open: "main.store.saveOrder", call: "main.handle"},
		{name: "go stripped", lang: "go", source: "save.go", build: []string{"go", "build", "-ldflags=-s -w"},
			open: "main.store.saveOrder", call: "main.handle"},
		{name: "ruby", lang: "ruby", source: "save.rb", argv: []string{"ruby"}, nativeOnly: rubyNative, open: "save_order", call: "handle"},
		{name: "bash", lang: "bash", source: "save.sh", argv: []string{"bash"}, open: "save_order", call: "handle"},
	}
	pythons, _ := filepath.Glob("/usr/bin/python3.[0-9]*")
	if p, err := exec.LookPath("python3"); err == nil {
		pythons = append(pythons, p)
	}
	for _, p := range pythons {
		if strings.HasSuffix(p, "-config") {
			continue
		}
		open := "Store.save_order"
		v, err := exec.Command(p, "-c", "import sys; print(sys.version_info[1])").Output()
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		minor, err := strconv.Atoi(strings.TrimSpace(string(v)))
		if err != nil {
			t.Fatal(err)
		}
		if minor < 11 {
			open = "save_order" // code objects have no qualified name yet
		}
		programs = append(programs, codeProgram{name: p, lang: "python", source: "save.py", argv: []string{p},
			open: open, call: "handle", nativeOnly: minor < 9 || minor > 14})
	}
	return programs
}

// command builds the program if need be and returns how to run it on file;
// nil when this host cannot.
func (p codeProgram) command(t *testing.T, dir, file string) *exec.Cmd {
	t.Helper()
	source := absPath(t, filepath.Join(codeStacksDir, p.source))
	tool := append(p.build[:len(p.build):len(p.build)], p.argv...)[0]
	if _, err := exec.LookPath(tool); err != nil {
		t.Logf("%s: no %s on this host", p.name, tool)
		return nil
	}
	if p.build == nil {
		return exec.Command(p.argv[0], append(p.argv[1:len(p.argv):len(p.argv)], source, file)...)
	}
	binary := filepath.Join(dir, strings.Map(func(r rune) rune {
		if r == ' ' || r == '/' {
			return '-'
		}
		return r
	}, p.name))
	build := exec.Command(tool, append(p.build[1:len(p.build):len(p.build)], "-o", binary, source)...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", p.name, err, out)
	}
	return exec.Command(binary, file)
}

// TestCodeStacks (decision #91): with -native-stacks, the open of a file by
// a program in each language is attributed to the function and line of that
// program that made it, its caller next to it. All programs are traced by
// one session. Those whose compiler or interpreter is missing are left out.
func TestCodeStacks(t *testing.T) {
	h := newHarness(t)
	h.NativeStacks = true
	files := map[string]codeProgram{}
	start := func(h *Harness) ([]*Workload, error) {
		var ws []*Workload
		for i, p := range codePrograms(t) {
			file := filepath.Join(h.Tmp, "order-"+string(rune('a'+i)))
			cmd := p.command(t, h.Tmp, file)
			if cmd == nil {
				continue
			}
			w, err := h.startGated("codestacks", cmd, false)
			if err != nil {
				return nil, err
			}
			files[file] = p
			ws = append(ws, w)
		}
		return ws, nil
	}
	run := traceJudged(t, h, start)
	logStackSummary(t, run.Logged)
	table := readStacks(t, run)
	assertStackRefs(t, run.Trace.Events, table)
	// The last open counts: a program's first calls can come before the
	// tracer has read its executable.
	last := map[string]schema.Event{}
	for _, e := range run.Trace.Events {
		if e.Args.Path != nil && e.FD >= 0 && strings.HasPrefix(e.Event, "open") {
			last[*e.Args.Path] = e
		}
	}
	for file, p := range files {
		t.Run(p.name, func(t *testing.T) {
			e, ok := last[file]
			if !ok || e.StackID == nil {
				t.Fatalf("no open of %s with a stack: %+v", file, e)
			}
			assertCode(t, p, table[*e.StackID])
		})
	}
}

func assertCode(t *testing.T, p codeProgram, st schema.Stack) {
	t.Helper()
	if p.nativeOnly {
		for _, f := range st.Code {
			if strings.Contains(f.Module, p.lang) && f.Function != "" {
				return
			}
		}
		t.Fatalf("%s: expected native interpreter frames, got %+v", p.name, st)
	}
	var frames []string
	at := -1
	for i, f := range st.Code {
		frames = append(frames, f.String())
		if at < 0 && !f.Runtime {
			at = i
		}
	}
	text := strings.Join(frames, "\n  ")
	if st.Lang != p.lang || at < 0 || at+1 >= len(st.Code) {
		t.Fatalf("a %q stack without the program's code:\n  %s", st.Lang, text)
	}
	for i, want := range []struct{ function, mark string }{{p.open, "the open"}, {p.call, "the call"}} {
		f := st.Code[at+i]
		if f.Function != want.function {
			t.Errorf("%s in %s, want %s:\n  %s", want.mark, f.Function, want.function, text)
		}
		if p.noLines {
			continue
		}
		if line := markedLine(t, p.source, want.mark); f.Line == nil || int(*f.Line) != line || filepath.Base(f.File) != p.source {
			t.Errorf("%s at %s, want %s:%d:\n  %s", want.mark, f, p.source, line, text)
		} else {
			assertSource(t, st.Lang, f, line)
		}
	}
}

// assertSource: the function's source is found from what the trace says
// (decision #92), and holds the line.
func assertSource(t *testing.T, lang string, f schema.CodeFrame, line int) {
	t.Helper()
	tree, err := source.Open([]string{codeStacksDir})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := tree.Find(source.Query{Function: f.Function, Lang: lang, File: f.File, Line: line})
	if !ok || got.From == 0 || got.From > line || got.To < line || got.To-got.From > 12 {
		t.Errorf("the source of %s in %s: %+v, %v", f, f.File, got, ok)
	}
}

// markedLine is the number of source's line that ends in the comment mark.
func markedLine(t *testing.T, source, mark string) int {
	t.Helper()
	f, err := os.Open(filepath.Join(codeStacksDir, source))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n := 0
	for sc := bufio.NewScanner(f); sc.Scan(); {
		n++
		if strings.Contains(sc.Text(), " "+mark) {
			return n
		}
	}
	t.Fatalf("%s: no line marked %q", source, mark)
	return 0
}
