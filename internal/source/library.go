package source

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// Library is the package a source file belongs to that is not the
// program's own: a module, a crate, a gem, a source jar.
type Library struct {
	// Name is the package as its language names it, with the version where
	// the path has one: "github.com/x/y@v1.2.3", "tokio-1.40.0", "requests".
	Name string
	// Root is the path up to the package's own directory or archive. For
	// Python it is the site-packages directory, whose packages belong
	// together.
	Root string
	// need is how many elements at the end of the path name the package and
	// the file in it. Fewer in common is another package's file: every crate
	// has a src/lib.rs.
	need int
}

var (
	goVersion   = regexp.MustCompile(`@v\d`)
	gemVersion  = regexp.MustCompile(`.-(\d+(\.\w+)*(-[\w.]+)?|[0-9a-f]{7,40})$`)
	versionPart = regexp.MustCompile(`(@v\d.*|-v?\d+(\.\w+)*([-+][\w.+-]+)?|-[0-9a-f]{12})$`)
)

// archive is what ends the path of an archive before that of a file in it.
const archive = "!"

// LibraryOf is the library the file at p belongs to, by the places the
// languages keep their libraries in; ok is false for a program's own file
// and for a language's own library. C and C++ have no such place, and a
// Java class does not name its jar.
func LibraryOf(p string) (l Library, ok bool) {
	e := strings.Split(p, "/")
	last := len(e) - 1 // the file
	for i := last - 1; i >= 0; i-- {
		var from, to int // the elements that name the package
		switch {
		case strings.HasSuffix(e[i], ".jar"+archive):
			name := strings.TrimSuffix(e[i], ".jar"+archive)
			return Library{Name: strings.TrimSuffix(name, "-sources"), Root: strings.TrimSuffix(join(e[:i+1]), archive)}, true
		case goVersion.MatchString(e[i]):
			from, to = moduleStart(e, i), i+1
			if e[from] == "golang.org" && strings.HasPrefix(e[i], "toolchain@") {
				return Library{}, false
			}
		case e[i] == "site-packages" || e[i] == "dist-packages":
			return Library{Name: strings.TrimSuffix(e[i+1], ".py"), Root: join(e[:i+1]), need: last - i}, true
		case e[i] == "gems" && i+1 < last && gemVersion.MatchString(e[i+1]),
			e[i] == "vendor" && i+2 < last && !strings.Contains(e[i+1], ".") && e[i+1] != "bundle":
			from, to = i+1, i+2
		case e[i] == "src" && i > 0 && e[i-1] == "registry" && i+2 < last:
			from, to = i+2, i+3
		case e[i] == "checkouts" && i > 0 && e[i-1] == "git" && i+2 < last:
			from, to = i+1, i+3
		case e[i] == "vendor" && i+3 < last && strings.Contains(e[i+1], "."):
			from, to = i+1, min(i+4, last)
		default:
			continue
		}
		name := slices.Clone(e[from:to])
		for j := range name {
			name[j] = unescape(name[j])
		}
		return Library{Name: join(name), Root: join(e[:to]), need: last - from + 1}, true
	}
	return Library{}, false
}

func join(e []string) string { return strings.Join(e, "/") }

// moduleStart is where the path of the Go module whose version is in e[i]
// begins: below pkg/mod, else at the host, the outermost element with a
// dot.
func moduleStart(e []string, i int) int {
	for j := i - 1; j > 0; j-- {
		if e[j] == "mod" && e[j-1] == "pkg" {
			return j + 1
		}
	}
	for j := range i {
		if k := strings.IndexByte(e[j], '.'); k > 0 {
			return j
		}
	}
	return i
}

// unescape is a path element of Go's module cache as the module is named:
// the cache writes "!x" for "X".
func unescape(s string) string {
	if !strings.Contains(s, "!") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '!' && i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z' {
			i++
			b.WriteByte(s[i] - 'a' + 'A')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Unversioned is a library's name without its version.
func Unversioned(name string) string { return versionPart.ReplaceAllString(name, "") }

// common is how many path elements a and b end in alike, where a directory
// of another version counts, and how many of them are the same.
func common(a, b string) (n, same int) {
	x, y := strings.Split(path.Clean(a), "/"), strings.Split(b, "/")
	for n < len(x) && n < len(y) {
		p, q := unescape(x[len(x)-1-n]), unescape(y[len(y)-1-n])
		switch {
		case p == q:
			same++
		case n > 0 && Unversioned(p) == Unversioned(q):
		default:
			return n, same
		}
		n++
	}
	return n, same
}
