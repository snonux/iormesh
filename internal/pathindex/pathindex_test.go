package pathindex

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// TestHoldsMatchesBelow: after any sequence of adds and removes, Holds
// answers what a walk with Below does, odd slashes included.
func TestHoldsMatchesBelow(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	random := func() string {
		var b strings.Builder
		for range 1 + r.IntN(6) {
			b.WriteString([]string{"/", "/", "a", "b", "ab"}[r.IntN(5)])
		}
		return "/" + b.String()
	}
	x, set := New(), []string(nil)
	for range 20_000 {
		if len(set) > 0 && r.IntN(2) == 0 {
			i := r.IntN(len(set))
			x.Remove(set[i])
			set = slices.Delete(set, i, i+1)
		} else if len(set) < 8 {
			p := random()
			x.Add(p)
			set = append(set, p)
		}
		name := random()
		want := slices.ContainsFunc(set, func(p string) bool { return Below(p, name) })
		if got := x.Holds(name); got != want {
			t.Fatalf("Holds(%q) = %v with %q, want %v", name, got, set, want)
		}
	}
	for _, p := range set {
		x.Remove(p)
	}
	if len(x.names) != 0 {
		t.Errorf("names left after every path was removed: %v", x.names)
	}
}

// TestNilIndex: a nil index takes adds and removes.
func TestNilIndex(t *testing.T) {
	var x *Index
	x.Add("/a")
	x.Remove("/a")
}
