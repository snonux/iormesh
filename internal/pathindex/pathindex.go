// Package pathindex answers, without a walk, whether any path of a set is
// a name or lies under it. The correlator (internal/correlate paths.go)
// and the controller's graph rebuild (internal/federate rebuild_fds.go)
// ask it before a rename or an unlink walks a process's open files: a
// database or a message broker holds thousands open while it replaces
// others all the time, and nearly every such name is none of theirs.
package pathindex

import "strings"

// MinPaths is the set size below which a caller should just walk its
// paths: an index costs a few map operations per path added or removed,
// so it pays only where the walk is long.
const MinPaths = 64

// Index counts, for a multiset of paths, how many of them are each name
// or lie under it. The nil Index is a caller that keeps none: Add and
// Remove do nothing on it.
type Index struct{ names map[string]int32 }

// New returns an empty index.
func New() *Index { return &Index{names: map[string]int32{}} }

// Add counts path once more.
func (x *Index) Add(path string) { x.count(path, 1) }

// Remove undoes one Add of path.
func (x *Index) Remove(path string) { x.count(path, -1) }

// Holds reports whether a path of the set is name or lies under it, by
// Below's rule. Name must not be empty.
func (x *Index) Holds(name string) bool { return x.names[name] > 0 }

// count adds n to every name path is or lies under: path itself and each
// part of it that a slash follows.
func (x *Index) count(path string, n int32) {
	if x == nil {
		return
	}
	for i := 1; i < len(path); i++ {
		if path[i] == '/' {
			x.add(path[:i], n)
		}
	}
	x.add(path, n)
}

func (x *Index) add(name string, n int32) {
	if c := x.names[name] + n; c > 0 {
		x.names[name] = c
	} else {
		delete(x.names, name)
	}
}

// Below reports whether path is name or lies under it.
func Below(path, name string) bool {
	return path == name ||
		(len(path) > len(name) && strings.HasPrefix(path, name) && path[len(name)] == '/')
}
