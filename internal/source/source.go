// Package source finds the source code of a traced function in the
// operator's own copy of it (decision #92). A trace names a function, a
// file as the program was built with, and a line; the code itself stays
// off the trace, and what runs on a server often has none beside it. So
// the operator names the directories a project's source is in, and those of
// the libraries it uses (`iormeshctl source`), and a file is found there by
// the longest common end of the two paths. Detect proposes the directories
// (decision #93).
//
// The paths come from servers. They only choose among files an index of
// the named directories holds: no path is ever joined to a directory and
// opened, and only files that look like source are listed. No symbolic
// link is followed.
package source

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// maxFiles bounds one index, so that a home directory named by
	// mistake ends in an error, not in minutes of walking.
	maxFiles = 300_000
	// MaxSize is the largest file read; generated code beyond it would
	// only fill the page.
	MaxSize = 1 << 20
)

// ErrTooMany is an index past maxFiles.
var ErrTooMany = fmt.Errorf("more than %d source files: name the project's own directories", maxFiles)

// Root is a directory with source, or an archive of it (a source jar),
// that the operator named: the project's own, or a library's it uses.
type Root struct {
	Path    string
	Library bool
}

// File is a source file: its path below its root, with slashes. In an
// archive below the root, the archive's name ends in "!".
type File struct {
	Root Root
	Rel  string
}

// Path is where the file is on this machine; of one in an archive, a name
// for it.
func (f File) Path() string {
	if IsArchive(f.Root.Path) {
		return f.Root.Path + archive + "/" + f.Rel
	}
	return filepath.Join(f.Root.Path, filepath.FromSlash(f.Rel))
}

// full is Path with slashes, what a traced path is compared with. That the
// root is in it tells the roots of one project apart.
func (f File) full() string { return filepath.ToSlash(f.Path()) }

// Library is the name of the library f belongs to, "" for the project's
// own code.
func (f File) Library() string {
	if l, ok := LibraryOf(f.full()); ok {
		return l.Name
	}
	if f.Root.Library {
		return filepath.Base(f.Root.Path)
	}
	return ""
}

// Library is the name of the library that q's function is of, f being
// where its source was found: what the file's own path says, then what the
// traced one says, then the directory the operator named.
func (q Query) Library(f File) string {
	if _, ok := LibraryOf(f.full()); !ok {
		if l, ok := LibraryOf(q.File); ok {
			return l.Name
		}
	}
	return f.Library()
}

// Tree is the index of a project's source directories.
type Tree struct {
	roots  []Root
	byName map[string][]File
	lines  map[File][]string // read files, nil for one that cannot be shown
}

// extensions are the file names taken for source; a file without one
// counts when it starts with "#!".
var extensions = map[string]bool{}

func init() {
	for _, e := range strings.Fields("go rs c h cc cpp cxx c++ hh hpp hxx h++ inl ipp tcc s asm " +
		"py pyx pyi rb rake erb sh bash java kt kts scala groovy clj zig swift d f f90 m mm js ts php pl pm") {
		extensions["."+e] = true
	}
}

// Open indexes the files of roots that are called one of names, or with
// nil all of them.
func Open(roots []Root, names map[string]bool) (*Tree, error) {
	t := &Tree{roots: roots, byName: map[string][]File{}, lines: map[File][]string{}}
	n := 0
	for _, r := range roots {
		err := walk(r, names, nil, func(f File) error {
			if n++; n > maxFiles {
				return ErrTooMany
			}
			name := path.Base(f.Rel)
			t.byName[name] = append(t.byName[name], f)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("source directory %s: %w", r.Path, err)
		}
	}
	return t, nil
}

// walk calls each for the source files of r that are called one of names,
// nil for all. skip, when there is one, says which directories not to go
// into; else it is those that start with a dot.
func walk(r Root, names map[string]bool, skip func(dir string) bool, each func(File) error) error {
	if IsArchive(r.Path) {
		return list(r.Path, names, func(rel string) error { return each(File{r, rel}) })
	}
	if skip == nil {
		skip = func(dir string) bool { return strings.HasPrefix(filepath.Base(dir), ".") }
	}
	// The directory itself may be a link: the operator named it.
	root, err := filepath.EvalSymlinks(r.Path)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable: as if it were not there
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (name == "node_modules" || name == "__pycache__" || skip(p)) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if isSourceArchive(name) {
			// One that cannot be read is as if it were not there.
			var in []string
			_ = list(p, names, func(f string) error { in = append(in, f); return nil })
			for _, f := range in {
				if err := each(File{r, rel + archive + "/" + f}); err != nil {
					return err
				}
			}
			return nil
		}
		if names != nil && !names[name] || !isSource(p) {
			return nil
		}
		return each(File{r, rel})
	})
}

func isSource(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	if ext != "" {
		return extensions[ext]
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var b [2]byte
	_, err = f.Read(b[:])
	return err == nil && string(b[:]) == "#!"
}

// Query is a traced function: its name, the program's language, and the
// file and line it was at. Runtime marks the language's own code.
type Query struct {
	Function, Lang, File string
	Line                 int
	Runtime              bool
}

// Found is where a traced function's source is.
type Found struct {
	File File
	// From and To are the function's first and last line, 0 when the file
	// has no such function at the line.
	From, To int
}

// Find is the source of q, false when the tree has none, or several files
// that fit equally well. A file that only has the name in common, and not
// one directory, counts only when the function is in it at that line:
// every tree has a main.py. A library's file must be of that library, if
// need be of another version.
//
// The project's own files and its libraries' are looked through apart. The
// function itself counts before a file without it, then the longer common
// path, then the project's own.
func (t *Tree) Find(q Query) (Found, bool) {
	if t == nil || q.File == "" {
		return Found{}, false
	}
	var own, lib []fit
	for _, f := range t.byName[path.Base(q.File)] {
		switch m, ok := q.fits(f); {
		case !ok:
		case f.Root.Library:
			lib = append(lib, m)
		default:
			own = append(own, m)
		}
	}
	a, okA := t.best(q, own)
	b, okB := t.best(q, lib)
	switch {
	case !okA && !okB:
		return Found{}, false
	case !okA, okB && (b.From > 0 && a.From == 0 || (b.From > 0) == (a.From > 0) && b.longer(a.fit) > 0):
		return b.Found, true
	}
	return a.Found, true
}

// fit is a file that may be a query's: how many elements the two paths end
// in alike, and how many of them are the same, not another version's.
type fit struct {
	file    File
	n, same int
}

// longer is above 0 when f has more in common with the path than o.
func (f fit) longer(o fit) int { return cmp.Or(cmp.Compare(f.n, o.n), cmp.Compare(f.same, o.same)) }

// fits says how well f fits q's path, false when it cannot be its file.
func (q Query) fits(f File) (fit, bool) {
	n, same := common(q.File, f.full())
	l, _ := LibraryOf(q.File)
	return fit{f, n, same}, n > 0 && n >= l.need
}

// located is a fit with what was found in it.
type located struct {
	Found
	fit
}

// best is the one file of fits that has the most in common with q.
func (t *Tree) best(q Query, fits []fit) (located, bool) {
	if len(fits) == 0 {
		return located{}, false
	}
	top := slices.MaxFunc(fits, fit.longer)
	fits = slices.DeleteFunc(fits, func(f fit) bool { return f.longer(top) < 0 })
	var in []located
	for _, f := range fits {
		if from, to := Extent(t.Lines(f.file), q); from > 0 {
			in = append(in, located{Found{f.file, from, to}, f})
		}
	}
	// A library that is there twice, for two of the machine's users or
	// interpreters, is no question.
	if len(in) > 1 && !slices.ContainsFunc(in, func(l located) bool {
		return !l.File.Root.Library || !slices.Equal(t.Lines(l.File), t.Lines(in[0].File))
	}) {
		in = in[:1]
	}
	switch {
	case len(in) == 1 && (top.n > 1 || !q.Runtime):
		return in[0], true
	case len(fits) == 1 && (top.n > 1 || !strings.Contains(q.File, "/")):
		return located{Found{File: fits[0].file}, fits[0]}, true
	}
	return located{}, false
}

var errUnshown = errors.New("not text, or too large")

// Lines are the lines of f, nil when it cannot be read, is no text or is
// larger than MaxSize.
func (t *Tree) Lines(f File) []string {
	if ls, ok := t.lines[f]; ok {
		return ls
	}
	ls, err := linesOf(f)
	if err != nil {
		ls = nil
	}
	t.lines[f] = ls
	return ls
}

func linesOf(f File) ([]string, error) {
	data, err := contents(f)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSize || bytes.IndexByte(data, 0) >= 0 {
		return nil, errUnshown
	}
	s := strings.ReplaceAll(strings.ToValidUTF8(string(data), "\uFFFD"), "\r\n", "\n")
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n"), nil
}

// contents are the bytes of f, which is at most MaxSize large.
func contents(f File) ([]byte, error) {
	if zip, name, ok := f.inArchive(); ok {
		return extract(zip, name)
	}
	fi, err := os.Lstat(f.Path())
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > MaxSize {
		return nil, errUnshown
	}
	return os.ReadFile(f.Path())
}

// In says which root f is in, by its short name (Names), "" when there is
// but one.
func (t *Tree) In(f File) string {
	if len(t.roots) < 2 {
		return ""
	}
	return Names(t.roots)[slices.Index(t.roots, f.Root)]
}

// Names are short names for roots, the ends of their paths as far as it
// takes to tell them apart, so that a page can say which one a file is in
// without the operator's directories.
func Names(roots []Root) []string {
	out := make([]string, len(roots))
	for i, r := range roots {
		e := strings.Split(strings.Trim(filepath.ToSlash(r.Path), "/"), "/")
		for n := 1; n <= len(e); n++ {
			out[i] = join(e[len(e)-n:])
			if !slices.ContainsFunc(roots, func(o Root) bool {
				return o.Path != r.Path && strings.HasSuffix(filepath.ToSlash(o.Path), "/"+out[i])
			}) {
				break
			}
		}
	}
	return out
}

// Locate is the file a build's model names: rel below the root of roots
// whose name is dir (Names). It is false when it is gone.
func Locate(roots []Root, dir, rel string) (File, bool) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return File{}, false
	}
	names := Names(roots)
	// Roots named since the build may have made the names longer: then the
	// first root that has the file.
	for _, named := range []bool{true, false} {
		for i, r := range roots {
			if f := (File{r, rel}); (!named || names[i] == dir) && f.exists() {
				return f, true
			}
		}
	}
	return File{}, false
}

func (f File) exists() bool {
	if _, _, ok := f.inArchive(); ok {
		_, err := contents(f)
		return err == nil
	}
	fi, err := os.Lstat(f.Path())
	return err == nil && fi.Mode().IsRegular()
}
