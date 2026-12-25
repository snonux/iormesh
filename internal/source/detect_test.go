package source

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// goFile is a Go file of functions, each of three lines, with gap empty
// lines before the first: another gap is another version.
func goFile(gap int, functions ...string) string {
	s := "package p\n" + strings.Repeat("\n", gap)
	for _, f := range functions {
		s += "func " + f + "() {\n\tcall()\n}\n"
	}
	return s
}

// at is the query for the i-th function of goFile(gap, …).
func at(file string, gap, i int, name string) Query {
	return Query{Function: "x/p." + name, Lang: "go", File: file, Line: 1 + gap + 3*i + 2}
}

// text is what was detected, a line each, paths below dir.
func text(ds []Detection, dir string) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "%s %d/%d\n", d.Project, d.Fit, d.Functions)
		for _, c := range slices.Concat(d.Sources, d.Libraries) {
			fmt.Fprintf(&b, " %s %s %d/%d %s%v\n", c.State, strings.TrimPrefix(c.Path, dir+"/"), c.Fit, c.Seen, c.Library, c.Same)
		}
		for _, m := range d.Missing {
			fmt.Fprintf(&b, " missing %s%s %d %v\n", m.Library, map[bool]string{true: m.File}[m.Library == ""], m.Functions, m.Here)
		}
	}
	return b.String()
}

func detect(t *testing.T, projects []Project, tops, caches []string) []Detection {
	t.Helper()
	ds, err := Detect(projects, tops, caches)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

// TestDetect: each project's checkout is found among the others by its
// functions; an older copy is said and not taken, and equal copies are the
// operator's choice.
func TestDetect(t *testing.T) {
	dir := write(t,
		"checkout-a/.git/HEAD", "", "checkout-a/store/db.go", goFile(3, "Save", "Load", "Drop"), "checkout-a/main.go", goFile(0, "main"),
		"old/.git/HEAD", "", "old/store/db.go", goFile(3, "Save", "Other"), "old/main.go", goFile(5, "main"),
		"bill-1/go.mod", "", "bill-1/bill/pay.go", goFile(1, "Pay", "Refund"),
		"bill-2/go.mod", "", "bill-2/bill/pay.go", goFile(1, "Pay", "Refund"),
		"helpers/log/log.go", goFile(2, "Log", "Flush"),
		"other/store/db.go", goFile(9, "Save"), "other/main.go", goFile(0, "main"),
		"mono/.git/HEAD", "", "mono/api/go.mod", "", "mono/api/cmd/run.go", goFile(1, "run", "stop"),
		"mono/web/go.mod", "", "mono/web/cmd/run.go", goFile(1, "run", "stop"),
	)
	projects := []Project{
		{Name: "shop", Queries: []Query{
			at("example.org/shop/store/db.go", 3, 0, "Save"), at("example.org/shop/store/db.go", 3, 1, "Load"),
			at("example.org/shop/store/db.go", 3, 2, "Drop"), at("example.org/shop/main.go", 0, 0, "main"),
			at("example.org/helpers/log/log.go", 2, 0, "Log"), at("example.org/helpers/log/log.go", 2, 1, "Flush"),
			{Function: "os.Open", Lang: "go", File: "os/file.go", Line: 3, Runtime: true}}},
		{Name: "billing", Queries: []Query{at("/build/bill/pay.go", 1, 0, "Pay"), at("/build/bill/pay.go", 1, 1, "Refund")}},
		{Name: "web", Queries: []Query{at("example.org/web/cmd/run.go", 1, 0, "run"), at("example.org/web/cmd/run.go", 1, 1, "stop")}},
		{Name: "gone", Queries: []Query{at("example.org/gone/x.go", 1, 0, "X")}},
	}
	want := `shop 6/6
 found checkout-a 4/4 []
 worse old 1/3 []
 worse other 1/4 []
 found helpers 2/2 []
billing 0/2
 tie bill-1 2/2 []
 tie bill-2 2/2 []
web 2/2
 found mono 2/2 []
gone 0/1
 missing example.org/gone/x.go 1 []
`
	if got := text(detect(t, projects, []string{dir}, nil), dir); got != want {
		t.Errorf("detected\n%swant\n%s", got, want)
	}
	// What is named stands, and is not proposed again.
	projects = projects[:2]
	projects[0].Named = own(filepath.Join(dir, "checkout-a"))
	projects[1].Named = own(filepath.Join(dir, "bill-2"))
	want = `shop 6/6
 named checkout-a 4/4 []
 worse old 1/3 []
 worse other 1/4 []
 found helpers 2/2 []
billing 2/2
 named bill-2 2/2 []
 worse bill-1 2/2 []
`
	if got := text(detect(t, projects, []string{dir}, nil), dir); got != want {
		t.Errorf("with two named\n%swant\n%s", got, want)
	}
	// A checkout named itself instead of the directory above.
	if got := text(detect(t, projects[:1], []string{filepath.Join(dir, "helpers")}, nil), dir); !strings.Contains(got, " found helpers/log 2/2") {
		t.Errorf("pointed at the checkout itself:\n%s", got)
	}
}

// TestDetectCopies: of two copies of a library the one the program used is
// named, by its place, and of a file without the function the place is
// said, not that it is missing.
func TestDetectCopies(t *testing.T) {
	const site = "lib/python3.12/site-packages/"
	dir := write(t, "a/venv/"+site+"requests/api.py", mainPy, "b/venv/"+site+"requests/api.py", mainPy)
	q := func(line int) Query {
		return Query{"load", "python", "/srv/b/venv/" + site + "requests/api.py", line, false}
	}
	got := text(detect(t, []Project{{Name: "p", Queries: []Query{q(5), q(1)}}}, []string{dir}, nil), dir)
	if want := "p 1/2\n found b/venv/lib/python3.12/site-packages 1/2 Python packages[]\n"; got != want {
		t.Errorf("%swant\n%s", got, want)
	}
}

// TestDetectWeak: a script's top level or one function under a common name
// proves nothing.
func TestDetectWeak(t *testing.T) {
	dir := write(t, "a/main.py", mainPy, "b/run.py", "print(1)\n")
	got := text(detect(t, []Project{{Name: "p", Queries: []Query{{"load", "python", "/srv/x/main.py", 5, false},
		{"<module>", "python", "/srv/x/run.py", 1, false}}}}, []string{dir}, nil), dir)
	if want := "p 0/2\n weak a 1/1 []\n missing /srv/x/run.py 1 []\n"; got != want {
		t.Errorf("%swant\n%s", got, want)
	}
}

// TestDetectLibraries: libraries are found by the version in the traced
// path, or by what fits; the ones that are not here are said with the
// versions that are.
func TestDetectLibraries(t *testing.T) {
	const venv = "/srv/shop/venv/lib/python3.12/site-packages/"
	dir := write(t,
		"src/shop/.git/HEAD", "", "src/shop/vendor/github.com/v/dep/v.go", goFile(1, "V"),
		"src/shop/.venv/pyvenv.cfg", "", "src/shop/.venv/lib/python3.12/site-packages/requests/api.py", mainPy,
		"src/shop/.cache/pkg/api.py", mainPy,
		"home/go/pkg/mod/github.com/x/http@v1.0.0/get.go", goFile(1, "Get"),
		"home/go/pkg/mod/github.com/x/http@v1.1.0/get.go", goFile(1, "Get"),
		"home/go/pkg/mod/github.com/x/sql@v2.0.0/q.go", goFile(1, "Q"),
		"home/.cargo/registry/src/idx/aio-0.1.0/src/lib.rs", libRs)
	m2 := filepath.Join(dir, "home/.m2/repository/com/pool/pool")
	for _, v := range []string{"1.9", "2.0", "2.1"} {
		text := poolJava
		if v == "1.9" {
			text = "\n\n" + text
		}
		jar(t, filepath.Join(m2, v, "pool-"+v+"-sources.jar"), "com/pool/Pool.java", text)
	}
	projects := []Project{{Name: "shop", Queries: []Query{
		at("/build/shop/vendor/github.com/v/dep/v.go", 1, 0, "V"),
		at("github.com/x/http@v1.1.0/get.go", 1, 0, "Get"),
		at("github.com/x/sql@v2.0.1/q.go", 1, 0, "Q"),
		{"aio::read", "rust", "/root/.cargo/registry/src/i/aio-0.1.0/src/lib.rs", 2, false},
		{"load", "python", venv + "requests/api.py", 5, false},
		{"load", "python", venv + "flask/app.py", 5, false},
		{"com.pool.Pool#open", "java", "com/pool/Pool.java", 4, false},
	}}}
	home := filepath.Join(dir, "home")
	caches := slices.DeleteFunc(Caches(home, func(string) string { return "" }), func(c string) bool { return !strings.HasPrefix(c, home) })
	if len(caches) != 3 {
		t.Errorf("caches %q", caches)
	}
	want := `shop 5/7
 found src/shop 1/1 []
 found src/shop/.venv/lib/python3.12/site-packages 1/1 Python packages[]
 found home/go/pkg/mod/github.com/x/http@v1.1.0 1/1 github.com/x/http@v1.1.0[]
 found home/.cargo/registry/src/idx/aio-0.1.0 1/1 aio-0.1.0[]
 found home/.m2/repository/com/pool/pool/2.0/pool-2.0-sources.jar 1/1 pool-2.0[pool-2.1]
 missing flask 1 []
 missing github.com/x/sql@v2.0.1 1 [github.com/x/sql@v2.0.0]
`
	ds := detect(t, projects, []string{filepath.Join(dir, "src")}, caches)
	if got := text(ds, dir); got != want {
		t.Errorf("detected\n%swant\n%s", got, want)
	}
	// What it proposes, Find finds.
	var roots []Root
	for _, c := range slices.Concat(ds[0].Sources, ds[0].Libraries) {
		roots = append(roots, Root{c.Path, c.Library != ""})
	}
	tree, err := Open(roots, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, q := range projects[0].Queries {
		if f, ok := tree.Find(q); ok && f.From > 0 {
			n++
		}
	}
	if n != ds[0].Fit {
		t.Errorf("%d of the functions are found in what was detected, want %d", n, ds[0].Fit)
	}
}

func TestDetectUnreadable(t *testing.T) {
	if _, err := Detect([]Project{{Name: "p", Queries: []Query{{File: "a.py", Function: "f", Lang: "python"}}}},
		[]string{filepath.Join(t.TempDir(), "gone")}, nil); !os.IsNotExist(err) {
		t.Errorf("a directory that is not there: %v", err)
	}
}
