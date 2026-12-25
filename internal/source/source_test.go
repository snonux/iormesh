package source

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write makes files below a new directory: name and text in turn.
func write(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		p := filepath.Join(dir, files[i])
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(files[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func open(t *testing.T, dirs ...string) *Tree {
	t.Helper()
	tree, err := Open(own(dirs...), nil)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// own are dirs as a project's own source.
func own(dirs ...string) []Root {
	var out []Root
	for _, d := range dirs {
		out = append(out, Root{Path: d})
	}
	return out
}

const mainPy = "import os\n\n\ndef load(path):\n    return open(path)\n"

// TestFind: a traced path finds the file that has the most of its end in
// common; two that fit alike, or a name alone in another program, find
// nothing.
func TestFind(t *testing.T) {
	dir := write(t,
		"shop/api/main.py", mainPy,
		"shop/jobs/main.py", "print(1)\n",
		"billing/ledger.go", "package billing\n\nfunc Save() {\n\twrite()\n}\n",
		"a/x/twin.py", mainPy, "b/x/twin.py", mainPy,
		"tool", "#!/bin/bash\nrun() {\n    cp a b\n}\n",
		"notes.txt", "def load(path):\n",
		"README", "no script\n",
		"node_modules/dep/index.js", "x\n", ".git/hooks/pre-commit", "#!/bin/sh\n")
	tree := open(t, dir)
	for _, c := range []struct {
		name string
		q    Query
		rel  string // "" none
		from int
	}{
		{"by the longest end", Query{"load", "python", "/srv/app/shop/api/main.py", 5, false}, "shop/api/main.py", 4},
		{"a file where the function is not", Query{"other", "python", "/srv/shop/jobs/main.py", 1, false}, "shop/jobs/main.py", 0},
		{"a name alone, with the function in it", Query{"load", "python", "/opt/x/main.py", 5, false}, "shop/api/main.py", 4},
		{"a name alone, another function", Query{"gone", "python", "/opt/x/main.py", 5, false}, "", 0},
		{"a name alone of the language's own", Query{"load", "python", "/usr/lib/python3.12/main.py", 5, true}, "", 0},
		{"two alike", Query{"load", "python", "/srv/x/twin.py", 5, false}, "", 0},
		{"a script without an extension", Query{"run", "bash", "/usr/local/bin/tool", 3, false}, "tool", 2},
		{"no source file", Query{"load", "python", "/srv/notes.txt", 1, false}, "", 0},
		{"below node_modules", Query{"x", "js", "dep/index.js", 1, false}, "", 0},
		{"no file known", Query{Function: "load", Lang: "python"}, "", 0},
		{"a hostile path", Query{"load", "python", "../../../../etc/passwd", 1, false}, "", 0},
	} {
		got, ok := tree.Find(c.q)
		if ok != (c.rel != "") || got.File.Rel != c.rel || got.From != c.from {
			t.Errorf("%s: %+v, %v; want %q from %d", c.name, got, ok, c.rel, c.from)
		}
	}
	if _, ok := (*Tree)(nil).Find(Query{Function: "f", File: "f.py"}); ok {
		t.Error("a project without source has some")
	}
}

// TestOpenStaysInside: no link in a source directory leads out of it,
// and what is no text or too large has no lines.
func TestOpenStaysInside(t *testing.T) {
	outside := write(t, "secret.py", "key = 1\n", "d/more.py", "key = 2\n")
	dir := write(t, "real.py", "def f():\n    pass\n", "bin.py", "a\x00b", "big.py", strings.Repeat("x\n", MaxSize/2+1))
	for from, to := range map[string]string{"secret.py": "secret.py", "d": "d"} {
		if err := os.Symlink(filepath.Join(outside, to), filepath.Join(dir, from)); err != nil {
			t.Fatal(err)
		}
	}
	tree := open(t, dir)
	for _, name := range []string{"secret.py", "more.py"} {
		if fs := tree.byName[name]; len(fs) > 0 {
			t.Errorf("%s is indexed through a link: %v", name, fs)
		}
		if p := locate([]string{dir}, name); p != "" {
			t.Errorf("%s is opened through a link: %s", name, p)
		}
	}
	for _, name := range []string{"bin.py", "big.py", "gone.py"} {
		if ls := tree.Lines(File{Root{Path: dir}, name}); ls != nil {
			t.Errorf("%s has %d lines", name, len(ls))
		}
	}
	for rel, want := range map[string]string{"real.py": filepath.Join(dir, "real.py"), "../real.py": "", "/etc/passwd": "", "gone.py": ""} {
		if got := locate([]string{"/nonexistent", dir}, rel); got != want {
			t.Errorf("locate(%q) = %q, want %q", rel, got, want)
		}
	}
	if _, err := Open(own(filepath.Join(dir, "gone")), nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing directory: %v", err)
	}
}

func TestLines(t *testing.T) {
	dir := write(t, "crlf.c", "a\r\n\tb\r\n", "latin.py", "# caf\xe9")
	tree := open(t, dir)
	for name, want := range map[string]string{"crlf.c": "a|\tb", "latin.py": "# caf\uFFFD"} {
		if got := strings.Join(tree.Lines(File{Root{Path: dir}, name}), "|"); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// locate is the path of rel in the first of dirs, "" when it is gone.
func locate(dirs []string, rel string) string {
	f, ok := Locate(own(dirs...), "", rel)
	if !ok {
		return ""
	}
	return f.Path()
}
