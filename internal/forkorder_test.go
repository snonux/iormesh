package internal_test

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"git.buetow.org/iormesh/internal"
)

// Helper numbers (include/uapi/linux/bpf.h) that the fork hook's order is
// about.
const (
	helperLookup         = 1
	helperUpdate         = 2
	helperDelete         = 3
	helperRingbufReserve = 131
	helperRingbufSubmit  = 132
	helperRingbufDiscard = 133
)

// relocBPF6464 is R_BPF_64_64, the relocation type of a 64-bit reference
// to a map or global, which debug/elf does not have.
const relocBPF6464 = 1

// forkPhase is how far a path is since its last reserve.
type forkPhase byte

const (
	// forkClosed: no reserve yet, or its record was submitted or
	// discarded.
	forkClosed forkPhase = iota
	// forkReserved: a reserve, which may have failed.
	forkReserved
	// forkLooked: then a lookup in target_map or follow_map.
	forkLooked
)

// forkState is bpfState with the map in r1, if it is known, and the phase.
type forkState struct {
	bpfState
	arg   string
	phase forkPhase
}

// forkOrder walks every path of a fork handler's insns, whose map and
// global references are refs, by instruction. The maps of the classes may
// change only after a reserve and, after that, a lookup in them, and
// before the record is submitted or discarded. The class that an insert
// gives is thus read after the reserve. It returns the inserts it found,
// by map.
//
// Calls of subprograms are stepped over (TestForkOrderObject checks that
// those use neither map). Not every path can be taken, so a wrong path may
// be reported, but none is missed. It does not see which class a lookup
// was for.
func forkOrder(insns []byte, refs map[int]string) (map[string]bool, error) {
	inserts, seen := map[string]bool{}, map[forkState]bool{}
	for todo := []forkState{{}}; len(todo) > 0; {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if s.pc < 0 || (s.pc+1)*8 > len(insns) || seen[s] {
			continue
		}
		seen[s] = true
		in := insns[s.pc*8 : s.pc*8+8]
		if in[0] == bpfCall && in[1]>>4 == 0 {
			helper := binary.LittleEndian.Uint32(in[4:])
			next, err := forkHelper(s, helper)
			if err != nil {
				return nil, fmt.Errorf("instruction %d: %w", s.pc, err)
			}
			if helper == helperUpdate && classMap(s.arg) {
				inserts[s.arg] = true
			}
			s.phase = next
		}
		for i, next := range bpfNext(s.bpfState, in) {
			if in[0] == bpfCall && i > 0 {
				break // the subprogram
			}
			todo = append(todo, forkState{next, forkArg(s, in, refs), s.phase})
		}
	}
	return inserts, nil
}

// classMap reports whether name is one of the maps of the classes.
func classMap(name string) bool { return name == "target_map" || name == "follow_map" }

// forkHelper returns the phase after a helper call, or why the call is out
// of order.
func forkHelper(s forkState, helper uint32) (forkPhase, error) {
	switch helper {
	case helperRingbufReserve:
		return forkReserved, nil
	case helperRingbufSubmit, helperRingbufDiscard:
		return forkClosed, nil
	case helperLookup, helperUpdate, helperDelete:
		if s.arg == "" {
			return s.phase, fmt.Errorf("helper %d on a map that is not known", helper)
		}
	}
	switch {
	case !classMap(s.arg):
	case helper == helperLookup && s.phase == forkReserved:
		return forkLooked, nil
	case (helper == helperUpdate || helper == helperDelete) && s.phase != forkLooked:
		return s.phase, fmt.Errorf("helper %d changes %s in phase %d, want %d (a reserve, then a lookup)",
			helper, s.arg, s.phase, forkLooked)
	}
	return s.phase, nil
}

// forkArg is the map in r1 after in: what a reference loaded last, unless
// something else wrote the register since.
func forkArg(s forkState, in []byte, refs map[int]string) string {
	writes := false
	switch in[0] & 0x07 {
	case bpfClassALU, bpfClassALU64, bpfClassLDX, 0:
		writes = in[1]&0x0f == 1
	}
	switch {
	case in[0] == bpfLdImm64 && writes:
		return refs[s.pc]
	case writes || in[0] == bpfCall:
		return ""
	}
	return s.arg
}

// sectionRefs are the symbols that f's section refers to by 64-bit
// references, by instruction.
func sectionRefs(f *elf.File, name string) (map[int]string, error) {
	rel := f.Section(".rel" + name)
	if rel == nil {
		return nil, errors.New("no relocations of " + name)
	}
	raw, err1 := rel.Data()
	symbols, err2 := f.Symbols()
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	refs := map[int]string{}
	for ; len(raw) >= 16; raw = raw[16:] {
		offset, info := binary.LittleEndian.Uint64(raw), binary.LittleEndian.Uint64(raw[8:])
		if info&0xffffffff == relocBPF6464 {
			refs[int(offset/8)] = symbols[info>>32-1].Name
		}
	}
	return refs, nil
}

// TestForkOrderObject: in both fork handlers of the compiled object, every
// insert of a child comes after the reserve of its record and a later
// lookup of a class, and before the submit (forkOrder). A promotion that
// changes the class and then reserves its own record relies on that
// (decision #48, #52). TestForkClassOrder (internal/generate) checks the
// order in the source, and the fork harness races a promotion with each
// map call of the hook (internal/generate, modes 5 and 6).
func TestForkOrderObject(t *testing.T) {
	f, err := elf.NewFile(bytes.NewReader(internal.EmbeddedBPFObject()))
	if err != nil {
		t.Fatal(err)
	}
	// The subprograms, the activation (activate.c, decision #51), look the
	// maps of the classes up, change a word by an exchange and put their
	// own records into the ring, which they submit or discard. They must
	// insert nothing, which forkOrder, stepping over them, would not see.
	// One delete is theirs: the current process's own follow_map entry,
	// once it has activated a target word (decision #52), which changes no
	// class, as target_map wins. The sampling's flush (sample.c, decision
	// #86) deletes a dead process's sums, which are no class either, and
	// the code stacks (codestack.c, decision #91) insert into two caches
	// of their own: where an interpreter was loaded, and the code sent.
	if err := subprogramWrites(f); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"tracepoint/task/task_newtask", "raw_tracepoint/task_newtask"} {
		refs, err := sectionRefs(f, name)
		if err != nil {
			t.Fatal(err)
		}
		insns, err := f.Section(name).Data()
		if err != nil {
			t.Fatal(err)
		}
		inserts, err := forkOrder(insns, refs)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !inserts["target_map"] || !inserts["follow_map"] {
			t.Errorf("%s: it can insert into %v, want both maps of the classes", name, inserts)
		}
	}
}

// codeCaches are the maps the code stacks' subprograms fill.
var codeCaches = map[string]bool{"lang_base_map": true, "lang_seen_map": true}

// subprogramWrites returns an error for each insert in the object's
// subprograms (.text) on another map than codeCaches, and for each
// delete there on another map than follow_map and sample_sum_map. The map is the one loaded into r1 last before the call, as
// the instructions come: the subprograms are short and straight enough.
func subprogramWrites(f *elf.File) error {
	text, err := f.Section(".text").Data()
	if err != nil {
		return err
	}
	refs, err := sectionRefs(f, ".text")
	if err != nil {
		return err
	}
	var errs []error
	r1 := ""
	for pc := 0; (pc+1)*8 <= len(text); pc++ {
		in := text[pc*8 : pc*8+8]
		helper := binary.LittleEndian.Uint32(in[4:])
		switch {
		case in[0] == bpfLdImm64 && in[1]&0x0f == 1:
			r1 = refs[pc]
		case in[0] == bpfCall && in[1]>>4 == 0:
			if helper == helperUpdate && !codeCaches[r1] ||
				helper == helperDelete && r1 != "follow_map" && r1 != "sample_sum_map" {
				errs = append(errs, fmt.Errorf("subprogram instruction %d calls helper %d on %q, which forkOrder does "+
					"not see", pc, helper, r1))
			}
			r1 = ""
		}
	}
	return errors.Join(errs...)
}

// TestForkOrder: forkOrder accepts the order of the hook, also if a lookup
// comes before the reserve as well, and refuses an insert without a
// reserve, without a lookup after it, after the submit, or on one of two
// ways only.
func TestForkOrder(t *testing.T) {
	insn := func(code, regs byte, off int16, imm uint32) []byte {
		b := []byte{code, regs, 0, 0, 0, 0, 0, 0}
		binary.LittleEndian.PutUint16(b[2:], uint16(off))
		binary.LittleEndian.PutUint32(b[4:], imm)
		return b
	}
	const skip = 100 // a branch over the next call and its map
	for name, c := range map[string]struct {
		calls []uint32
		ok    bool
	}{
		"in order":             {[]uint32{helperLookup, helperRingbufReserve, helperLookup, helperUpdate, helperRingbufSubmit}, true},
		"no reserve":           {[]uint32{helperLookup, helperUpdate, helperRingbufReserve, helperRingbufSubmit}, false},
		"class read too early": {[]uint32{helperLookup, helperRingbufReserve, helperUpdate, helperRingbufSubmit}, false},
		"after the submit":     {[]uint32{helperRingbufReserve, helperLookup, helperRingbufSubmit, helperUpdate}, false},
		"on one way only":      {[]uint32{helperRingbufReserve, skip, helperLookup, helperUpdate}, false},
	} {
		var insns []byte
		refs := map[int]string{}
		for _, call := range c.calls {
			if call == skip {
				insns = append(insns, insn(0x15, 6, 3, 0)...)
				continue
			}
			refs[len(insns)/8] = "target_map"
			insns = append(insns, insn(bpfLdImm64, 1, 0, 0)...)
			insns = append(insns, insn(0, 0, 0, 0)...)
			insns = append(insns, insn(bpfCall, 0, 0, call)...)
		}
		insns = append(insns, insn(bpfExit, 0, 0, 0)...)
		if inserts, err := forkOrder(insns, refs); (err == nil) != c.ok || c.ok && !inserts["target_map"] {
			t.Errorf("%s: inserts %v, %v; want it accepted: %v", name, inserts, err, c.ok)
		}
	}
}
