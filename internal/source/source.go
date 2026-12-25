// Package source finds the source code of a traced function in the
// operator's own copy of it (decision #92). A trace names a function, a
// file as the program was built with, and a line; the code itself stays
// off the trace, and what runs on a server often has none beside it. So
// the operator names the directories a project's source is in
// (`iormeshctl source`), and a file is found there by the longest common
// end of the two paths.
//
// The paths come from servers. They only choose among files an index of
// the named directories holds: no path is ever joined to a directory and
// opened, and only files that look like source are listed. No symbolic
// link is followed.
package source

import (
	"bytes"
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

// File is a source file: its path below Dir, with slashes.
type File struct{ Dir, Rel string }

// Path is where the file is on this machine.
func (f File) Path() string { return filepath.Join(f.Dir, filepath.FromSlash(f.Rel)) }

// Tree is the index of a project's source directories.
type Tree struct {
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

// Open indexes dirs.
func Open(dirs []string) (*Tree, error) {
	t := &Tree{byName: map[string][]File{}, lines: map[File][]string{}}
	n := 0
	for _, dir := range dirs {
		// The directory itself may be a link: the operator named it.
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, err
		}
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == root {
					return err
				}
				return nil // unreadable: as if it were not there
			}
			name := d.Name()
			if d.IsDir() {
				if p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__") {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !isSource(p) {
				return nil
			}
			if n++; n > maxFiles {
				return ErrTooMany
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			t.byName[name] = append(t.byName[name], File{dir, filepath.ToSlash(rel)})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("source directory %s: %w", dir, err)
		}
	}
	return t, nil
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
// every tree has a main.py.
func (t *Tree) Find(q Query) (Found, bool) {
	name := path.Base(q.File)
	if t == nil || q.File == "" {
		return Found{}, false
	}
	best, fit := 0, []File(nil)
	for _, f := range t.byName[name] {
		switch n := common(q.File, f.Rel); {
		case n > best:
			best, fit = n, []File{f}
		case n == best:
			fit = append(fit, f)
		}
	}
	var in []Found
	for _, f := range fit {
		from, to := Extent(t.Lines(f), q)
		if from > 0 {
			in = append(in, Found{f, from, to})
		}
	}
	switch {
	case len(in) == 1 && (best > 1 || !q.Runtime):
		return in[0], true
	case len(fit) == 1 && (best > 1 || !strings.Contains(q.File, "/")):
		return Found{File: fit[0]}, true
	}
	return Found{}, false
}

// common is how many path elements a and b end in alike.
func common(a, b string) int {
	x, y := strings.Split(path.Clean(a), "/"), strings.Split(b, "/")
	n := 0
	for n < len(x) && n < len(y) && x[len(x)-1-n] == y[len(y)-1-n] {
		n++
	}
	return n
}

var errUnshown = errors.New("not text, or too large")

// Lines are the lines of f, nil when it cannot be read, is no text or is
// larger than MaxSize.
func (t *Tree) Lines(f File) []string {
	if ls, ok := t.lines[f]; ok {
		return ls
	}
	ls, err := read(f.Path())
	if err != nil {
		ls = nil
	}
	t.lines[f] = ls
	return ls
}

func read(p string) ([]string, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > MaxSize {
		return nil, errUnshown
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSize || bytes.IndexByte(data, 0) >= 0 {
		return nil, errUnshown
	}
	s := strings.ReplaceAll(strings.ToValidUTF8(string(data), "\uFFFD"), "\r\n", "\n")
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n"), nil
}

// Locate is the file on this machine that rel, a File.Rel of a build's
// model, names below one of dirs, "" when it is gone.
func Locate(dirs []string, rel string) string {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return ""
	}
	i := slices.IndexFunc(dirs, func(d string) bool {
		fi, err := os.Lstat(File{d, rel}.Path())
		return err == nil && fi.Mode().IsRegular()
	})
	if i < 0 {
		return ""
	}
	return File{dirs[i], rel}.Path()
}
