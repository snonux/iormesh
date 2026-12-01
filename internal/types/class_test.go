package types

import (
	"encoding/binary"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// classCases are flag words, by what their bits 8 to 15 mean: no other bit
// counts, and a value without a name is unknown.
var classCases = map[uint32]Class{
	0: ClassUnknown, 0x100: ClassNone, 0x200: ClassTarget, 0x300: ClassFollowed,
	0x400: ClassUnknown, 0xff00: ClassUnknown,
	0x1: ClassUnknown, 0x201: ClassTarget, 0xffff0300: ClassFollowed, 0x10000: ClassUnknown,
}

// TestForkRecordClass (decision #48): scope_flags has the class next to the
// scope bit, at 52..56. A legacy record is unknown, also after a record
// with a class was decoded into the same pooled event.
func TestForkRecordClass(t *testing.T) {
	for flags, want := range classCases {
		raw := taskNewtaskRaw(taskNewtaskEventSize)
		binary.LittleEndian.PutUint32(raw[52:56], flags)
		ev := NewTaskNewtaskEventFast(raw)
		if ev == nil || ev.Class() != want || ev.ChildOutOfScope() != (flags&1 != 0) {
			t.Fatalf("scope_flags %#x: %+v, want class %d", flags, ev, want)
		}
		ev.Recycle()
		legacy := NewTaskNewtaskEventFast(taskNewtaskRaw(taskNewtaskEventLegacySize))
		if legacy == nil || legacy.Class() != ClassUnknown {
			t.Fatalf("legacy record after %#x: %+v, want an unknown class", flags, legacy)
		}
		legacy.Recycle()
	}
}

// TestExitRecordClass (decision #48): exit_flags has the class next to the
// inherited-tid bit, at 28..32, and a legacy record is unknown.
func TestExitRecordClass(t *testing.T) {
	for flags, want := range classCases {
		raw := make([]byte, processExitEventSize)
		binary.LittleEndian.PutUint32(raw[28:32], flags)
		ev := NewProcessExitEventFast(raw)
		if ev == nil || ev.Class() != want || ev.TidInherited() != (flags&1 != 0) {
			t.Fatalf("exit_flags %#x: %+v, want class %d", flags, ev, want)
		}
		ev.Recycle()
		legacy := NewProcessExitEventFast(make([]byte, processExitEventLegacySize))
		if legacy == nil || legacy.Class() != ClassUnknown {
			t.Fatalf("legacy record after %#x: %+v, want an unknown class", flags, legacy)
		}
		legacy.Recycle()
	}
}

// TestClassMatchesTheBPFDefines ties the hand-kept values to filter.c's.
func TestClassMatchesTheBPFDefines(t *testing.T) {
	src, err := os.ReadFile("../c/filter.c")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint32{
		"CLASS_UNKNOWN": uint32(ClassUnknown), "CLASS_NONE": uint32(ClassNone),
		"CLASS_TARGET": uint32(ClassTarget), "CLASS_FOLLOWED": uint32(ClassFollowed),
		"CLASS_SHIFT": classShift,
	} {
		m := regexp.MustCompile(`(?m)^#define IORMESH_` + name + ` (\d+)$`).FindSubmatch(src)
		if m == nil {
			t.Errorf("IORMESH_%s is not defined in filter.c", name)
			continue
		}
		if got, err := strconv.ParseUint(string(m[1]), 10, 32); err != nil || uint32(got) != want {
			t.Errorf("IORMESH_%s is %s, the Go value %d", name, m[1], want)
		}
	}
	for c := ClassUnknown; c <= ClassFollowed; c++ {
		if got := classOf(c.Flags()); got != c {
			t.Errorf("class %d reads back as %d", c, got)
		}
	}
}
