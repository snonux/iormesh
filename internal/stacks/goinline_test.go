package stacks

import (
	"debug/elf"
	"os"
	"runtime"
	"testing"
)

// Three calls the compiler inlines into goOuter, one of them twice deep.
func goInner(pcs []uintptr) int { return runtime.Callers(1, pcs) }

func goMiddle(pcs []uintptr) int { return goInner(pcs) }

//go:noinline
func goOuter(pcs []uintptr) int { return goMiddle(pcs) + 0 }

// TestGoInlines: the runtime's tables in the file give the same functions,
// inlined calls included, files and lines as the runtime itself finds in
// memory.
func TestGoInlines(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	table := openGoTable(f)
	if table == nil {
		t.Fatal("no Go table in the test binary")
	}
	if f.Type == elf.ET_DYN {
		t.Skip("a position-independent test binary (-race on some hosts): its table's addresses are not in the file")
	}
	if len(table.trees) == 0 {
		t.Fatal("the inline trees were not found: has runtime.moduledata changed in this Go release?")
	}
	pcs := make([]uintptr, 1)
	n := goOuter(pcs)
	if n != 1 {
		t.Fatalf("%d pcs", n)
	}
	type frame struct {
		function, file string
		line           int
	}
	var want, got []frame
	for it := runtime.CallersFrames(pcs); ; {
		fr, more := it.Next()
		want = append(want, frame{fr.Function, fr.File, fr.Line})
		if !more {
			break
		}
	}
	for _, c := range table.frames(uint64(pcs[0]) - 1) {
		got = append(got, frame{c.Function, c.File, int(*c.Line)})
	}
	if len(got) < 3 {
		t.Fatalf("goInner and goMiddle not inlined into goOuter: %v", got)
	}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("frame %d: got %v, the runtime says %v", i, got, want)
		}
	}
}
