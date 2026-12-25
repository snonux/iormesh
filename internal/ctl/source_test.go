package ctl

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/source"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// sourceDir holds the source of codeTrace's Python program.
func sourceDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shop")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := strings.Repeat("\n", 5) + "class Store:\n    def save(self, order):\n        path = name(order)\n" +
		"        with open(path, 'w') as f:\n            json.dump(order, f)\n"
	for name, text := range map[string]string{"store.py": store, "app.py": strings.Repeat("\n", 29) + "Store().save(7)\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestSourceCommand names, lists and forgets source directories.
func TestSourceCommand(t *testing.T) {
	f := newBuildFixture(t)
	dir := sourceDir(t)
	if out := f.mustRun(t, "source"); !strings.Contains(out, "no source directories") {
		t.Errorf("none named: %q", out)
	}
	t.Setenv("HOME", filepath.Dir(dir))
	f.mustRun(t, "source", "-project", "shop", dir, "~/shop") // one directory twice
	if out := f.mustRun(t, "source"); out != "shop  "+dir+"\n" {
		t.Errorf("listed %q", out)
	}
	for _, bad := range [][]string{{dir}, {"-project", "shop", filepath.Join(dir, "gone")},
		{"-project", "shop", filepath.Join(dir, "app.py")}, {"-rm"}, {"-rm", "-project", "shop", "/elsewhere"}} {
		if code := f.run(append([]string{"source"}, bad...)...); code == exitOK {
			t.Errorf("source %v was taken", bad)
		}
	}
	f.mustRun(t, "source", "-rm", "-project", "shop")
	if out := f.mustRun(t, "source"); !strings.Contains(out, "no source directories") {
		t.Errorf("after -rm: %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.py")); err != nil {
		t.Errorf("-rm touched the files: %v", err)
	}
}

// TestShowCode: a build has the call trees, and the source of what it
// finds in the project's directories; one that is gone is said and does
// not stop it.
func TestShowCode(t *testing.T) {
	f := newBuildFixture(t)
	h, stacks := codeTrace()
	writeStackSegment(t, f.store, "appP", h, stacks)
	dir := sourceDir(t)
	f.mustRun(t, "source", "-project", "shop", dir)
	with := func(args ...string) []string { return slices.Concat(args, queryProjects) }
	f.mustRun(t, with("build")...)
	show := slices.Clip([]string{"show", "code"})
	tree := f.mustRun(t, with(show...)...)
	for _, want := range []string{"  <module>(app.py:30)  2 events, 12 B\n    Store.save(store.py:10)  1 events, 12 B; write /data/order-7.json\n" +
		"    Store.save(store.py:9)  1 events, 0 B; openat /data/order-7.json\n",
		"  example.org/shop/store.(*DB).Save(db.go:41)  1 events, 0 B; openat /data/go.json\n"} {
		if !strings.Contains(tree, want) {
			t.Errorf("no %q in\n%s", want, tree)
		}
	}
	one := f.mustRun(t, with(append(show, "Store.save(store.py:9)")...)...)
	if !strings.Contains(one, "called by <module>(app.py:30)") || !strings.Contains(one, ">    9          with open(path, 'w') as f:\n") {
		t.Errorf("the function:\n%s", one)
	}
	var js viewmodel.Code
	if err := json.Unmarshal([]byte(f.mustRun(t, with("show", "code", "-json")...)), &js); err != nil {
		t.Fatal(err)
	}
	if len(js.Sources) != 2 || len(js.Processes) != 2 || len(js.Functions) != 6 {
		t.Errorf("-json: %d files, %d processes, %d functions", len(js.Sources), len(js.Processes), len(js.Functions))
	}
	if code := f.run(with(append(show, "nothing*")...)...); code != exitError {
		t.Errorf("a function that is not there: exit %d", code)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	f.mustRun(t, with("build")...)
	if !strings.Contains(f.stderr.String(), dir+" is gone") {
		t.Errorf("no word of the missing directory: %s", f.stderr)
	}
	if out := f.mustRun(t, with(show...)...); !strings.Contains(out, viewmodel.NoSource) {
		t.Errorf("without source:\n%s", out)
	}
}

// TestEditorArgs: an editor gets the line in its own way; one that is not
// known gets the file alone.
func TestEditorArgs(t *testing.T) {
	for editor, want := range map[string]string{
		"vi": "+7 /s/a.go", "/usr/bin/nvim -R": "+7 /s/a.go", "emacsclient -nw": "+7 /s/a.go",
		"code --wait": "--goto /s/a.go:7", "hx": "/s/a.go:7", "goland": "--line 7 /s/a.go",
		"ed": "/s/a.go", "~/bin/my-editor": "/s/a.go", `"/Applications/My Vim/vim"`: "/s/a.go", " ": "/s/a.go",
	} {
		if got := strings.Join(editorArgs(editor, "/s/a.go", 7), " "); got != want {
			t.Errorf("%s: %s, want %s", editor, got, want)
		}
	}
}

// TestEdit runs $EDITOR, options and all, on a file of the project's
// source, whatever the file is called; $VISUAL and vi stand in for it.
func TestEdit(t *testing.T) {
	f := newBuildFixture(t)
	dir := sourceDir(t)
	name := `a b;$(touch hacked)'".py`
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.mustRun(t, "source", "-project", "shop", dir)
	b := &tuiBackend{e: f.e}
	t.Setenv("EDITOR", `printf '%s|' -w`)
	cmd, err := b.Edit(shopFile(name), 7)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = t.TempDir()
	if out, err := cmd.Output(); err != nil || string(out) != "-w|"+filepath.Join(dir, name)+"|" {
		t.Errorf("the editor got %q (%v)", out, err)
	}
	if left, _ := os.ReadDir(cmd.Dir); len(left) > 0 {
		t.Errorf("the file's name ran a command: %v", left)
	}
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "nano -v")
	if cmd, err = b.Edit(shopFile("app.py"), 3); err != nil || !slices.Contains(cmd.Args, "+3") || !strings.HasPrefix(cmd.Args[2], "nano -v ") {
		t.Errorf("with $VISUAL: %v, %v", cmd, err)
	}
	t.Setenv("VISUAL", "")
	if cmd, err = b.Edit(shopFile("app.py"), 3); err != nil || !strings.HasPrefix(cmd.Args[2], "vi ") {
		t.Errorf("without either: %v, %v", cmd, err)
	}
	for _, bad := range [][2]string{{"shop", "gone.py"}, {"shop", "../shop/app.py"}, {"shop", "/etc/passwd"}, {"other", "app.py"}} {
		if cmd, err := b.Edit(viewmodel.SourceFile{Project: bad[0], Path: bad[1]}, 1); err == nil {
			t.Errorf("%v opened: %v", bad, cmd.Args)
		}
	}
}

func shopFile(path string) viewmodel.SourceFile {
	return viewmodel.SourceFile{Project: "shop", Path: path}
}

// TestSourceOfProjects: directories are named for several projects at
// once, and libraries for some or for all, a jar by itself too.
func TestSourceOfProjects(t *testing.T) {
	f := newBuildFixture(t)
	dir := sourceDir(t)
	jar := filepath.Join(dir, "pool-2.0-sources.jar")
	writeJar(t, jar, "com/pool/Pool.java", "class Pool {}\n")
	f.mustRun(t, "source", "-project", "shop", "-project", "billing", dir)
	f.mustRun(t, "source", "-library", dir)
	f.mustRun(t, "source", "-library", "-project", "shop", jar)
	want := "billing  " + dir + "\nshop  " + dir + "\nevery project  " + dir + "  (library)\nshop  " + jar + "  (library)\n"
	if out := f.mustRun(t, "source"); out != want {
		t.Errorf("listed\n%swant\n%s", out, want)
	}
	for _, bad := range [][]string{{"-project", "shop", jar}, {"-library", filepath.Join(dir, "app.py")}, {"-project", "*", dir}} {
		if code := f.run(append([]string{"source"}, bad...)...); code == exitOK {
			t.Errorf("source %v was taken", bad)
		}
	}
	f.mustRun(t, "source", "-rm", "-library")
	f.mustRun(t, "source", "-rm", "-project", "shop")
	if out := f.mustRun(t, "source"); out != "billing  "+dir+"\n" {
		t.Errorf("after -rm: %q", out)
	}
}

func writeJar(t *testing.T, file, name, text string) {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create(name)
	if err == nil {
		_, err = w.Write([]byte(text))
	}
	if err = errors.Join(err, z.Close(), os.WriteFile(file, b.Bytes(), 0o600)); err != nil {
		t.Fatal(err)
	}
}

// TestFindSource: the checkout below the directory named is listed, and
// written down only with -apply; the build after it has the source.
func TestFindSource(t *testing.T) {
	f := newBuildFixture(t)
	h, stacks := codeTrace()
	writeStackSegment(t, f.store, "appP", h, stacks)
	shop := sourceDir(t)
	src := filepath.Dir(shop)
	t.Setenv("HOME", t.TempDir())
	for _, v := range []string{"GOMODCACHE", "GOPATH", "CARGO_HOME", "GRADLE_USER_HOME", "GEM_HOME"} {
		t.Setenv(v, "")
	}
	with := func(args ...string) []string { return slices.Concat(args, queryProjects) }
	if code := f.run(with("find-source")...); code != exitError || !strings.Contains(f.stderr.String(), "no build") {
		t.Errorf("before a build: exit %d, %s", code, f.stderr)
	}
	f.mustRun(t, "build")
	out := f.mustRun(t, "find-source", "-project", "shop", src)
	for _, want := range []string{"project shop: the source of 3 of 4 functions\n", "  source   " + shop + "  3 functions, found\n",
		"  missing  file /src/store/db.go (go)  1 functions\n", "-apply writes down"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if out := f.mustRun(t, "source"); !strings.Contains(out, "no source directories") {
		t.Errorf("listing wrote %q", out)
	}
	var js struct {
		LookedIn []string `json:"looked_in"`
		Projects []source.Detection
	}
	if err := json.Unmarshal([]byte(f.mustRun(t, "find-source", "-json", "-apply", src)), &js); err != nil ||
		len(js.Projects) != 1 || js.Projects[0].Sources[0].State != source.Detected || js.LookedIn[0] != src {
		t.Errorf("-json: %+v, %v", js, err)
	}
	if out := f.mustRun(t, "source"); out != "shop  "+shop+"\n" {
		t.Errorf("-apply wrote %q", out)
	}
	if out := f.mustRun(t, "find-source", "-apply", src); !strings.Contains(out, "named already") || !strings.Contains(out, "nothing new") {
		t.Errorf("a second time:\n%s", out)
	}
	f.mustRun(t, "build")
	if out := f.mustRun(t, "show", "code", "Store.save*"); !strings.Contains(out, ">    9          with open(path, 'w') as f:\n") {
		t.Errorf("after a build:\n%s", out)
	}
	if code := f.run("find-source", filepath.Join(src, "gone")); code == exitOK {
		t.Error("a directory that is not there was taken")
	}
}

// TestEditArchived: a file of a source jar opens as a read-only copy, in
// iormeshctl's own directory, again and again.
func TestEditArchived(t *testing.T) {
	f := newBuildFixture(t)
	home := t.TempDir()
	t.Setenv("IORMESH_HOME", home)
	t.Setenv("EDITOR", "cat")
	jar := filepath.Join(t.TempDir(), "pool-2.0-sources.jar")
	writeJar(t, jar, "com/pool/Pool.java", "class Pool {}\n")
	f.mustRun(t, "source", "-library", jar)
	b := &tuiBackend{e: f.e}
	for range 2 {
		cmd, err := b.Edit(shopFile("com/pool/Pool.java"), 1)
		if err != nil {
			t.Fatal(err)
		}
		file := cmd.Args[len(cmd.Args)-1]
		fi, err := os.Stat(file)
		if err != nil || fi.Mode().Perm() != 0o400 || !strings.HasPrefix(file, home) || filepath.Base(file) != "Pool.java" {
			t.Errorf("the copy %s: %v, %v", file, fi, err)
		}
		if out, err := cmd.Output(); err != nil || string(out) != "class Pool {}\n" {
			t.Errorf("the editor got %q (%v)", out, err)
		}
	}
}
