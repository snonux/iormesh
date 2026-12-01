package internal_test

import (
	"encoding/binary"
	"testing"
)

// BPF instruction encodings (include/uapi/linux/bpf.h) reachablePoison
// tells apart.
const (
	bpfClassALU   = 0x04
	bpfClassJMP   = 0x05
	bpfClassJMP32 = 0x06
	bpfClassALU64 = 0x07
	bpfClassLDX   = 0x01
	bpfClassSTX   = 0x03
	bpfOpMov      = 0xb0
	bpfOpJA       = 0x00
	bpfOpJEQ      = 0x10
	bpfOpJNE      = 0x50
	bpfSrcReg     = 0x08
	bpfCall       = 0x85
	bpfExit       = 0x95
	bpfLdImm64    = 0x18
	bpfModeAtomic = 0xc0
	bpfPoison     = 0xbad2310
)

// bpfState is an instruction to look at, with the registers known to hold
// 0 or 1 there, as bpf_core_field_exists does after relocation: 1 + the
// value, 0 if not known.
type bpfState struct {
	pc   int
	regs [11]byte
}

// reachablePoison reports the first instruction libbpf poisoned that
// insns, a program with its subprograms behind it, can reach, and whether
// there is one. It takes a branch as decided only if it compares a
// register known to hold 0 or 1 with a constant; otherwise both ways
// count. So it may report poison that the verifier would not reach, but
// misses none that it would.
func reachablePoison(insns []byte) (int, bool) {
	seen := map[bpfState]bool{}
	for todo := []bpfState{{}}; len(todo) > 0; {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if s.pc < 0 || (s.pc+1)*8 > len(insns) || seen[s] {
			continue
		}
		seen[s] = true
		in := insns[s.pc*8 : s.pc*8+8]
		if in[0] == bpfCall && in[1]>>4 == 0 && binary.LittleEndian.Uint32(in[4:]) == bpfPoison {
			return s.pc, true
		}
		todo = append(todo, bpfNext(s, in)...)
	}
	return 0, false
}

// bpfNext returns the states that can follow s, whose instruction is in.
func bpfNext(s bpfState, in []byte) []bpfState {
	code, dst, src := in[0], in[1]&0x0f, in[1]>>4
	imm := int32(binary.LittleEndian.Uint32(in[4:]))
	next := bpfState{s.pc + 1, s.regs}
	switch class := code & 0x07; {
	case code == bpfExit:
		return nil
	case code == bpfCall:
		clear(next.regs[:6])
		if src == 1 { // a subprogram
			return []bpfState{next, {pc: s.pc + 1 + int(imm)}}
		}
	case code == bpfLdImm64:
		next.pc++
		next.regs[dst] = 0
	case class == bpfClassJMP || class == bpfClassJMP32:
		return bpfJump(s, in)
	case class == bpfClassALU || class == bpfClassALU64:
		next.regs[dst] = 0
		// A move with a nonzero offset sign-extends, so it is no plain copy.
		if code&0xf0 == bpfOpMov && binary.LittleEndian.Uint16(in[2:]) == 0 {
			if code&bpfSrcReg != 0 {
				next.regs[dst] = s.regs[src]
			} else if imm == 0 || imm == 1 {
				next.regs[dst] = byte(imm) + 1
			}
		}
	case class == bpfClassSTX && code&0xe0 == bpfModeAtomic:
		next.regs[src], next.regs[0] = 0, 0 // it may fetch
	case class == bpfClassLDX || class == 0:
		next.regs[dst] = 0
		next.regs[0] = 0
	}
	return []bpfState{next}
}

// bpfJump is bpfNext for a jump.
func bpfJump(s bpfState, in []byte) []bpfState {
	code, dst := in[0], in[1]&0x0f
	imm := int32(binary.LittleEndian.Uint32(in[4:]))
	next := bpfState{s.pc + 1, s.regs}
	taken := bpfState{s.pc + 1 + int(int16(binary.LittleEndian.Uint16(in[2:]))), s.regs}
	op := code & 0xf0
	if op == bpfOpJA {
		if code&0x07 == bpfClassJMP32 {
			taken.pc = s.pc + 1 + int(imm)
		}
		return []bpfState{taken}
	}
	if known := s.regs[dst]; known != 0 && code&bpfSrcReg == 0 && (op == bpfOpJEQ || op == bpfOpJNE) {
		if (int32(known-1) == imm) == (op == bpfOpJEQ) {
			return []bpfState{taken}
		}
		return []bpfState{next}
	}
	return []bpfState{next, taken}
}

// TestReachablePoison: poison behind a branch on a field that is missing
// is out of reach. It is in reach without the branch, if the field is
// there, if the register was overwritten, by a load or a call, and in a
// subprogram.
func TestReachablePoison(t *testing.T) {
	insn := func(code, regs byte, off int16, imm uint32) []byte {
		b := []byte{code, regs, 0, 0, 0, 0, 0, 0}
		binary.LittleEndian.PutUint16(b[2:], uint16(off))
		binary.LittleEndian.PutUint32(b[4:], imm)
		return b
	}
	mov := func(reg byte, imm uint32) []byte { return insn(0xb7, reg, 0, imm) }
	skipIfZero, poison, exit := insn(0x15, 6, 1, 0), insn(bpfCall, 0, 0, bpfPoison), insn(bpfExit, 0, 0, 0)
	for name, c := range map[string]struct {
		prog [][]byte
		want bool
	}{
		"guarded":       {[][]byte{mov(6, 0), skipIfZero, poison, exit}, false},
		"copied guard":  {[][]byte{mov(7, 0), insn(0xbf, 6|7<<4, 0, 0), skipIfZero, poison, exit}, false},
		"unguarded":     {[][]byte{poison, exit}, true},
		"field exists":  {[][]byte{mov(6, 1), skipIfZero, poison, exit}, true},
		"unknown":       {[][]byte{skipIfZero, poison, exit}, true},
		"loaded over":   {[][]byte{mov(6, 0), insn(0x79, 6|1<<4, 0, 0), skipIfZero, poison, exit}, true},
		"call clobbers": {[][]byte{mov(1, 0), insn(bpfCall, 0, 0, 5), insn(0x15, 1, 1, 0), poison, exit}, true},
		"subprogram":    {[][]byte{insn(bpfCall, 1<<4, 0, 1), exit, poison, exit}, true},
		"hoisted":       {[][]byte{mov(6, 0), poison, skipIfZero, exit, exit}, true},
	} {
		var insns []byte
		for _, in := range c.prog {
			insns = append(insns, in...)
		}
		if at, got := reachablePoison(insns); got != c.want {
			t.Errorf("%s: poison in reach %v (at %d), want %v", name, got, at, c.want)
		}
	}
}
