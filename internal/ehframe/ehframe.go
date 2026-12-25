// Package ehframe unwinds a native stack with the tables compilers put into
// every program for exceptions, .eh_frame (decision #91): most C, C++ and
// Rust code keeps no frame pointers, so its callers can be found in no other
// way. It works on bytes only: the tables of an ELF file, a thread's
// registers and a copy of its stack. The files belong to the traced process,
// so every read is bounds-checked and every loop limited.
package ehframe

import (
	"debug/elf"
	"encoding/binary"
	"errors"
	"slices"
)

// maxTable bounds the .eh_frame kept in memory for one file.
const maxTable = 64 << 20

// ErrNoTable is a file without .eh_frame or its index.
var ErrNoTable = errors.New("ehframe: no .eh_frame")

// Arch names the registers of a processor by their DWARF numbers.
type Arch struct {
	// SP and FP are the stack and frame pointer, RA the column of the
	// return address.
	SP, FP, RA int
	// RAInRegister says a call leaves the return address in RA, not on the
	// stack.
	RAInRegister bool
	// AddrMask clears a return address's signature bits.
	AddrMask uint64
}

// The two processors iormesh runs on.
var (
	AMD64 = Arch{SP: 7, FP: 6, RA: 16, AddrMask: ^uint64(0)}
	ARM64 = Arch{SP: 31, FP: 29, RA: 30, RAInRegister: true, AddrMask: 1<<48 - 1}
)

// Regs is how many registers are followed: all that a rule can name on both
// processors.
const Regs = 32

// Registers is a frame's register file; Known has a bit per register whose
// value is known.
type Registers struct {
	PC    uint64
	R     [Regs]uint64
	Known uint64
}

// Set gives register i a value.
func (r *Registers) Set(i int, v uint64) {
	r.R[i] = v
	r.Known |= 1 << i
}

// Get returns register i's value, if known.
func (r *Registers) Get(i int) (uint64, bool) {
	if i < 0 || i >= Regs || r.Known&(1<<i) == 0 {
		return 0, false
	}
	return r.R[i], true
}

// Table is one ELF file's unwind information. It is safe for one goroutine.
type Table struct {
	eh     []byte
	ehAddr uint64
	index  []entry
	rows   map[uint64]*row // by pc: a return address is looked up again and again
}

// entry is one function of the sorted index: its first address and the
// address of its description.
type entry struct{ start, fde uint64 }

// Load reads f's .eh_frame and its index, .eh_frame_hdr.
func Load(f *elf.File) (*Table, error) {
	eh, hdr := f.Section(".eh_frame"), f.Section(".eh_frame_hdr")
	if eh == nil || hdr == nil || eh.Type == elf.SHT_NOBITS || eh.Size > maxTable || hdr.Size > maxTable {
		return nil, ErrNoTable
	}
	data, err := eh.Data()
	if err != nil {
		return nil, err
	}
	head, err := hdr.Data()
	if err != nil {
		return nil, err
	}
	index, err := readIndex(head, hdr.Addr)
	if err != nil {
		return nil, err
	}
	return &Table{eh: data, ehAddr: eh.Addr, index: index, rows: map[uint64]*row{}}, nil
}

// readIndex decodes .eh_frame_hdr's binary search table in the one encoding
// linkers write: pairs of 32-bit offsets from the section's own address.
func readIndex(b []byte, addr uint64) ([]entry, error) {
	if len(b) < 12 || b[0] != 1 || b[2] != peUdata4 || b[3] != peDatarel|peSdata4 {
		return nil, ErrNoTable
	}
	c := cursor{b: b, off: 4, addr: addr}
	c.pointer(b[1], addr)
	n := c.u32()
	if c.bad || uint64(n)*8 > uint64(len(b)-c.off) {
		return nil, ErrNoTable
	}
	index := make([]entry, n)
	for i := range index {
		index[i].start = addr + uint64(int64(int32(c.u32())))
		index[i].fde = addr + uint64(int64(int32(c.u32())))
	}
	if !slices.IsSortedFunc(index, func(a, b entry) int { return cmpU64(a.start, b.start) }) {
		return nil, ErrNoTable
	}
	return index, nil
}

func cmpU64(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// maxRows bounds the remembered rows of one file.
const maxRows = 1 << 16

// row returns the unwind rules at pc, nil when the file has none.
func (t *Table) row(pc uint64, arch *Arch) *row {
	if r, ok := t.rows[pc]; ok {
		return r
	}
	i, found := slices.BinarySearchFunc(t.index, pc, func(e entry, pc uint64) int { return cmpU64(e.start, pc) })
	if !found {
		i--
	}
	var r *row
	if i >= 0 {
		r = t.build(t.index[i].fde, pc, arch)
	}
	if len(t.rows) >= maxRows {
		clear(t.rows)
	}
	t.rows[pc] = r
	return r
}

// Memory reads the 8 bytes at an address of the traced thread's stack, if
// the copy has them.
type Memory func(addr uint64) (uint64, bool)

// StackCopy is the Memory of a copy that begins at address base.
func StackCopy(base uint64, data []byte) Memory {
	return func(addr uint64) (uint64, bool) {
		off := addr - base
		if addr < base || off > uint64(len(data)) || uint64(len(data))-off < 8 {
			return 0, false
		}
		return binary.LittleEndian.Uint64(data[off:]), true
	}
}

// Step turns regs, the registers in a function, into those of its caller at
// the return from the call. pc is regs.PC as an address of the table's file;
// for every frame but the innermost the caller passes the address before the
// return address, since a call can be a function's last instruction. False
// means the walk ends: no rules for pc, the outermost frame, or a value the
// stack copy does not have.
func (t *Table) Step(regs *Registers, pc uint64, mem Memory, arch *Arch) bool {
	r := t.row(pc, arch)
	if r == nil {
		return false
	}
	cfa, ok := r.cfaValue(regs, mem)
	if !ok {
		return false
	}
	next := Registers{}
	for i := range Regs {
		if v, ok := r.regs[i].value(i, cfa, regs, mem); ok {
			next.Set(i, v)
		}
	}
	next.Set(arch.SP, cfa)
	ra, ok := next.Get(arch.RA)
	if !ok || ra&arch.AddrMask == 0 {
		return false
	}
	next.PC = ra & arch.AddrMask
	if !arch.RAInRegister {
		next.Known &^= 1 << arch.RA
	}
	*regs = next
	return true
}

// StepFramePointer is Step for code without rules, such as a JIT's: the
// frame pointer's convention, a saved frame pointer and a return address
// side by side.
func StepFramePointer(regs *Registers, mem Memory, arch *Arch) bool {
	fp, ok := regs.Get(arch.FP)
	sp, _ := regs.Get(arch.SP)
	if !ok || fp < sp || fp%8 != 0 {
		return false
	}
	saved, ok1 := mem(fp)
	ra, ok2 := mem(fp + 8)
	if !ok1 || !ok2 || ra&arch.AddrMask == 0 {
		return false
	}
	next := Registers{PC: ra & arch.AddrMask}
	next.Set(arch.SP, fp+16)
	next.Set(arch.FP, saved)
	*regs = next
	return true
}

// Has reports whether the table describes the function at pc: where it does
// not, StepFramePointer may still work.
func (t *Table) Has(pc uint64, arch *Arch) bool {
	return t.row(pc, arch) != nil
}
