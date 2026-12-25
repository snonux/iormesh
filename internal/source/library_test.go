package source

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLibraryOf: where each language keeps its libraries, on a server and
// here, and what is no library.
func TestLibraryOf(t *testing.T) {
	for p, want := range map[string]string{
		"github.com/BurntSushi/toml@v1.3.2/decode.go":                                                      "github.com/BurntSushi/toml@v1.3.2",
		"/root/go/pkg/mod/github.com/!burnt!sushi/toml@v1.3.2/internal/tz.go":                              "github.com/BurntSushi/toml@v1.3.2",
		"/cache/gopkg.in/yaml.v3@v3.0.1/decode.go":                                                         "gopkg.in/yaml.v3@v3.0.1",
		"/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.25.0.linux-amd64/src/os/file.go":                      "",
		"/src/shop/vendor/github.com/x/y/z.go":                                                             "github.com/x/y",
		"/src/shop/vendor/github.com/x/y/sub/z.go":                                                         "github.com/x/y",
		"/root/.cargo/registry/src/index.crates.io-6f17d22bba15001f/tokio-1.40.0/src/fs/file.rs":           "tokio-1.40.0",
		"/root/.cargo/git/checkouts/mio-0a1b2c3d4e5f6071/1a2b3c4/src/lib.rs":                               "mio-0a1b2c3d4e5f6071/1a2b3c4",
		"/src/shop/vendor/serde/src/lib.rs":                                                                "serde",
		"/srv/shop/.venv/lib/python3.12/site-packages/requests/api.py":                                     "requests",
		"/usr/lib/python3/dist-packages/six.py":                                                            "six",
		"/var/lib/gems/3.2.0/gems/rack-3.0.8/lib/rack/files.rb":                                            "rack-3.0.8",
		"/srv/app/vendor/bundle/ruby/3.2.0/bundler/gems/rails-0a1b2c3d4e5f/lib/x.rb":                       "rails-0a1b2c3d4e5f",
		"/h/.m2/repository/com/zaxxer/HikariCP/5.0.1/HikariCP-5.0.1-sources.jar!/com/zaxxer/hikari/P.java": "HikariCP-5.0.1",
		"/rustc/9fc6b431/library/std/src/fs.rs":                                                            "",
		"com/zaxxer/hikari/P.java":                                                                         "",
		"/srv/shop/main.py":                                                                                "",
		"/usr/lib/ruby/3.2.0/json/common.rb":                                                               "",
		"site-packages":                                                                                    "",
		"":                                                                                                 "",
	} {
		if got, _ := LibraryOf(p); got.Name != want {
			t.Errorf("%s: %q, want %q", p, got.Name, want)
		}
	}
	for name, want := range map[string]string{"github.com/x/y@v1.2.3-0.20240101000000-0a1b2c3d4e5f": "github.com/x/y",
		"tokio-1.40.0": "tokio", "HikariCP-5.0.1": "HikariCP", "guava-33.0.0-jre": "guava", "requests": "requests", "python3.12": "python3.12"} {
		if got := Unversioned(name); got != want {
			t.Errorf("Unversioned(%s) = %s, want %s", name, got, want)
		}
	}
}

// jar writes an archive: name and text in turn.
func jar(t *testing.T, p string, files ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for i := 0; i < len(files); i += 2 {
		w, err := z.Create(files[i])
		if err == nil {
			_, err = w.Write([]byte(files[i+1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

const (
	poolJava = "package com.pool;\nclass Pool {\n    void open() {\n        connect();\n    }\n}\n"
	getGo    = "package http\n\nfunc Get() {\n\tdo()\n}\n"
	libRs    = "pub fn read() {\n    inner()\n}\n"
)

// TestFindLibrary: a library's file is that of its version, another
// version's only when that is all there is, and never another library's or
// the project's own; a jar is read like a directory.
func TestFindLibrary(t *testing.T) {
	proj := write(t, "src/lib.rs", "fn main() {}\n", "http/get.go", getGo, "Pool.java", "class Pool {}\n")
	libs := write(t, "pkg/mod/github.com/!x/http@v1.0.0/get.go", getGo, "pkg/mod/github.com/!x/http@v1.1.0/get.go", "package http\n",
		"registry/src/idx/aio-0.1.0/src/lib.rs", libRs, "registry/src/idx/bio-0.1.0/src/lib.rs", libRs)
	jar(t, filepath.Join(libs, "m2/pool-2.0-sources.jar"), "com/pool/Pool.java", poolJava, "../../evil/Pool.java", "x",
		"com/pool/Big.java", strings.Repeat("x\n", MaxSize/2+1))
	jar(t, filepath.Join(libs, "m2/pool-2.0.jar"), "com/pool/Pool.java", "binary jars are not looked into")
	tree, err := Open([]Root{{Path: proj}, {libs, true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		q    Query
		lib  string
		from int
	}{
		{"its version", Query{"github.com/X/http.Get", "go", "github.com/X/http@v1.0.0/get.go", 4, false}, "github.com/X/http@v1.0.0", 3},
		{"its version, without the function", Query{"github.com/X/http.Get", "go", "/go/pkg/mod/github.com/!x/http@v1.1.0/get.go", 4, false}, "github.com/X/http@v1.1.0", 0},
		{"another library's", Query{"github.com/Y/http.Get", "go", "github.com/Y/http@v1.0.0/get.go", 4, false}, "", 0},
		{"the crate among crates", Query{"bio::read", "rust", "/root/.cargo/registry/src/i/bio-0.1.0/src/lib.rs", 2, false}, "bio-0.1.0", 1},
		{"another version of it", Query{"bio::read", "rust", "/root/.cargo/registry/src/i/bio-0.2.0/src/lib.rs", 2, false}, "bio-0.1.0", 1},
		{"a crate that is not here", Query{"cio::read", "rust", "/root/.cargo/registry/src/i/cio-0.1.0/src/lib.rs", 2, false}, "", 0},
		{"in a jar", Query{"com.pool.Pool#open", "java", "com/pool/Pool.java", 4, false}, "pool-2.0", 3},
	} {
		got, ok := tree.Find(c.q)
		if ok != (c.lib != "") || ok && c.q.Library(got.File) != c.lib || got.From != c.from {
			t.Errorf("%s: %+v, %v, library %q; want %q from %d", c.name, got, ok, got.File.Library(), c.lib, c.from)
		}
	}
	for _, f := range tree.byName["Pool.java"] {
		if strings.Contains(f.Rel, "..") {
			t.Errorf("an archive's path leads out of it: %s", f.Rel)
		}
	}
	if ls := tree.Lines(tree.byName["Big.java"][0]); ls != nil {
		t.Errorf("a file of %d lines from an archive", len(ls))
	}
	in := tree.byName["Pool.java"]
	f, ok := Locate(tree.roots, "", in[len(in)-1].Rel)
	if data, archived, err := f.Text(); !ok || !archived || err != nil || string(data) != poolJava {
		t.Errorf("the archived file: %v, %v, %v, %q", ok, archived, err, data)
	}
	if _, err := Open([]Root{{filepath.Join(proj, "Pool.jar"), true}}, nil); err == nil {
		t.Error("an archive that is not there opened")
	}
	if _, err := Open([]Root{{filepath.Join(libs, "m2/pool-2.0-sources.jar"), true}}, nil); err != nil {
		t.Errorf("a jar named by itself: %v", err)
	}
}

// TestUnpackedLibrary: a library in a directory of the operator's own is
// matched and named by the traced path.
func TestUnpackedLibrary(t *testing.T) {
	dir := write(t, "rack-3.0.8/lib/rack/files.rb", "def call(env)\n  env\nend\n", "rackup-3.0.8/lib/rack/files.rb", "def call(env)\n  env\nend\n")
	tree, err := Open([]Root{{dir, true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := Query{"Rack::Files#call", "ruby", "/var/lib/gems/3.2.0/gems/rack-3.0.8/lib/rack/files.rb", 2, false}
	got, ok := tree.Find(q)
	if !ok || got.File.Rel != "rack-3.0.8/lib/rack/files.rb" || q.Library(got.File) != "rack-3.0.8" {
		t.Errorf("found %+v, %v", got, ok)
	}
}

// TestSeveralRoots: of a project's directories the one the program was
// built in is taken, by its name; each has a short name of its own.
func TestSeveralRoots(t *testing.T) {
	dir := write(t, "a/shop/main.py", mainPy, "a/billing/main.py", mainPy, "b/shop/x.py", mainPy)
	roots := own(filepath.Join(dir, "a/shop"), filepath.Join(dir, "a/billing"), filepath.Join(dir, "b/shop"))
	tree, err := Open(roots, map[string]bool{"main.py": true})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := tree.Find(Query{"load", "python", "/srv/billing/main.py", 5, false})
	if !ok || got.File.Root != roots[1] || tree.In(got.File) != "billing" {
		t.Errorf("found %+v, %v", got, ok)
	}
	if len(tree.byName["x.py"]) > 0 {
		t.Error("a file nobody asked for is indexed")
	}
	if n := Names(roots); strings.Join(n, " ") != "a/shop billing b/shop" {
		t.Errorf("names %q", n)
	}
	if f, ok := Locate(roots, "billing", "main.py"); !ok || f.Root != roots[1] {
		t.Errorf("located %+v, %v", f, ok)
	}
}
