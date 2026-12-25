package viewmodel

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/report"
	"git.buetow.org/iormesh/internal/source"
)

const storePy = `class Store:
	def save(self, path):
		with open(path, "w") as f:
			json.dump({}, f)


def main():
	Store().save("x")
`

// codeModel is a process that saved through json and on its own, and read
// a module, over the source of the first two.
func codeModel(t *testing.T) Model {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "store.py"), []byte(storePy), 0o600); err != nil {
		t.Fatal(err)
	}
	tree, err := source.Open([]source.Root{{Path: dir}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	frame := func(name, file string, line uint32, runtime bool) *report.Frame {
		return &report.Frame{Text: fmt.Sprintf("%s(%s:%d)", name, filepath.Base(file), line), Function: name, File: file,
			Line: line, Lang: "python", Runtime: runtime}
	}
	open, dump := frame("Store.save", "/srv/store.py", 3, false), frame("Store.save", "/srv/store.py", 4, false)
	main, json := frame("main", "/srv/store.py", 8, false), frame("dump", "/usr/lib/python3.12/json/__init__.py", 180, true)
	load := frame("_load", "<frozen importlib>", 9, true)
	r := report.Report{Processes: []report.Process{{Project: "shop", Host: "h1", PID: 7, Comm: "python3", MoreStacks: 3, Stacks: []report.Stack{
		{Frames: []*report.Frame{load}, Events: 90, Bytes: 9, Did: []string{"read /x.pyc"}},
		{Frames: []*report.Frame{json, dump, main}, Events: 5, Bytes: 50, Did: []string{"write /o"}},
		{Frames: []*report.Frame{open, main}, Events: 6, Did: []string{"openat /o"}},
	}}}}
	return New(Input{Projects: []string{"shop"}, Report: &r, Source: map[string]*source.Tree{"shop": tree}})
}

func treeText(m Model, calls []Call) string {
	var b strings.Builder
	for _, c := range calls {
		fmt.Fprintf(&b, "%s%s %d %d %v\n", strings.Repeat(".", c.Depth), m.Functions[c.Function].Text, c.Events, c.Bytes, c.Did)
	}
	return b.String()
}

// TestCallTree: stacks that begin alike share their calls, the program's
// own come before what the language did for itself, and without the
// language's code what it did is said of its caller.
func TestCallTree(t *testing.T) {
	m := codeModel(t)
	p := m.Processes[0]
	want := `main(store.py:8) 11 50 []
.Store.save(store.py:3) 6 0 [openat /o]
.Store.save(store.py:4) 5 50 []
..dump(__init__.py:180) 5 50 [write /o]
_load(<frozen importlib>:9) 90 9 [read /x.pyc]
`
	if got := treeText(m, p.Calls); got != want {
		t.Errorf("the tree:\n%swant\n%s", got, want)
	}
	want = `main(store.py:8) 11 50 []
.Store.save(store.py:3) 6 0 [openat /o]
.Store.save(store.py:4) 5 50 [write /o]
_load(<frozen importlib>:9) 90 9 [read /x.pyc]
`
	if got := treeText(m, OwnCalls(m.Functions, p.Calls)); got != want {
		t.Errorf("the program's own calls:\n%swant\n%s", got, want)
	}
	if len(m.Sources) != 1 || m.Sources[0].Path != "store.py" {
		t.Fatalf("sources %+v", m.Sources)
	}
	i := slices.IndexFunc(m.Functions, func(f Function) bool { return f.Line == 4 })
	if f := m.Functions[i]; f.Source != 1 || f.From != 2 || f.To != 4 {
		t.Errorf("Store.save is at %+v", f)
	}
}

// TestCallTreeCap: a process's tree stops at MaxCalls, whole stacks at a
// time, and says how many it left out.
func TestCallTreeCap(t *testing.T) {
	r := report.Report{Processes: []report.Process{{PID: 7}}}
	for i := range 64 {
		var fs []*report.Frame
		for k := range 40 {
			n := fmt.Sprintf("f%d_%d", i, k)
			fs = append(fs, &report.Frame{Text: n, Function: n, Lang: "c"})
		}
		r.Processes[0].Stacks = append(r.Processes[0].Stacks, report.Stack{Frames: fs, Events: 1})
	}
	p := New(Input{Report: &r}).Processes[0]
	if len(p.Calls) != MaxCalls || p.MoreStacks != 64-MaxCalls/40 {
		t.Errorf("%d calls, %d stacks more", len(p.Calls), p.MoreStacks)
	}
}

// TestWriteCode: show code prints the tree, and for one function who
// called it, what it called and its source; no escape gets through.
func TestWriteCode(t *testing.T) {
	m := codeModel(t)
	var b bytes.Buffer
	if err := WriteCode(&b, m); err != nil {
		t.Fatal(err)
	}
	want := `process    shop/h1/python3[7]
  main(store.py:8)  11 events, 50 B
    Store.save(store.py:3)  6 events, 0 B; openat /o
    Store.save(store.py:4)  5 events, 50 B; write /o
  _load(<frozen importlib>:9)  90 events, 9 B; read /x.pyc
  truncated: 3 more call stacks, the rarest
`
	if b.String() != want {
		t.Errorf("show code:\n%swant\n%s", b.String(), want)
	}
	b.Reset()
	if err := WriteFunctions(&b, m, "Store.save(store.py:4)"); err != nil {
		t.Fatal(err)
	}
	want = `function   Store.save(store.py:4)  (shop, python)
  in       shop/h1/python3[7]: 5 events, 50 B
    called by main(store.py:8)
    calls     dump(__init__.py:180)
  source   store.py
     2      def save(self, path):
     3          with open(path, "w") as f:
>    4              json.dump({}, f)
`
	if b.String() != want {
		t.Errorf("show code FUNCTION:\n%swant\n%s", b.String(), want)
	}
	for glob, n := range map[string]int{"save": 2, "Store.*": 2, "dump": 1, "main": 1} {
		if got := len(CodeOf(m, glob).Functions); got != n {
			t.Errorf("%s matches %d functions, want %d", glob, got, n)
		}
	}
	if err := WriteFunctions(&b, m, "gone"); err == nil {
		t.Error("a function that is not there was printed")
	}
	m.Sources[0].Lines[3] = "\t\x1b[31mred"
	m.Functions[0].Text += "\x1b]0;x\a"
	b.Reset()
	if err := WriteFunctions(&b, m, "*"); err != nil || strings.ContainsAny(b.String(), "\x1b\a\t") {
		t.Errorf("an escape reaches the terminal (%v): %q", err, b.String())
	}
	b.Reset()
	if err := WriteCode(&b, Model{}); err != nil || !strings.Contains(b.String(), NoCode) {
		t.Errorf("without stacks: %q, %v", b.String(), err)
	}
}

func TestSourceNote(t *testing.T) {
	m := codeModel(t)
	none := m
	none.Sources = nil
	big := m
	big.Sources = []SourceFile{{Path: "gen.py"}}
	for _, c := range []struct {
		m    Model
		f    Function
		want string
	}{
		{m, Function{File: "a.py", Source: 1, From: 2, To: 4, Line: 3}, ""},
		{m, Function{File: "a.py", Source: 1, Line: 3}, "another version"},
		{m, Function{File: "a.py"}, "not among"},
		{m, Function{}, "does not say"},
		{none, Function{File: "a.py"}, "iormeshctl source"},
		{big, Function{File: "a.py", Source: 1}, "too large"},
	} {
		if got := SourceNote(c.m, c.f); !strings.Contains(got, c.want) || c.want == "" && got != "" {
			t.Errorf("%+v: %q, want %q", c.f, got, c.want)
		}
	}
	if got := SourceLines(m, Function{Source: 1, Line: 1}, 1); len(got) != 2 {
		t.Errorf("around the first line: %q", got)
	}
	if got := SourceLines(m, Function{Source: 1, Line: 4_000_000}, 5); len(got) != 0 {
		t.Errorf("past the end: %q", got)
	}
}

func TestShort(t *testing.T) {
	for want, f := range map[string]Function{
		"ledger.(*Book).Append(ledger.go:9)": {Text: "example.org/shop/ledger.(*Book).Append(ledger.go:9)", Name: "example.org/shop/ledger.(*Book).Append", Lang: "go"},
		"Store#save(Store.java:4)":           {Text: "com.shop.Store#save(Store.java:4)", Name: "com.shop.Store#save", Lang: "java"},
		"shop::save(a.cc:1)":                 {Text: "shop::save(a.cc:1)", Name: "shop::save", Lang: "c++"},
	} {
		if got := f.Short(); got != want {
			t.Errorf("%s: %s", want, got)
		}
	}
}
