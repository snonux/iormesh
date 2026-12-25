package stacks

import (
	"debug/elf"
	"encoding/binary"
	"os"
	"runtime"

	"git.buetow.org/iormesh/internal/ehframe"
	"git.buetow.org/iormesh/internal/types"
)

// Unwinding a stack copy (types.StackCopyEvent, decision #90). It is done on
// the correlator's goroutine: only the finished stack says whether the trace
// has it already, and the event is waiting for its id.

// unwindArch is the processor this tracer runs on, and so its targets.
var unwindArch = map[string]*ehframe.Arch{"amd64": &ehframe.AMD64, "arm64": &ehframe.ARM64}[runtime.GOARCH]

// copyRegisters are the DWARF numbers of stack_copy_event's regs[2:] by
// processor; regs[0] is the instruction pointer, regs[1] the stack pointer.
var copyRegisters = map[string][]int{
	"amd64": {6, 3, 12, 13, 14, 15},
	"arm64": {29, 30, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28},
}[runtime.GOARCH]

// unwindTable is what unwinding needs of one mapped file: its rules and its
// segments, to turn a file offset into the address the rules use.
type unwindTable struct {
	table *ehframe.Table
	segs  module
}

// loadUnwind reads an unwind table from the traced process's file; nil when
// it has none that can be read (see safeReadModule).
func loadUnwind(f *os.File) (u *unwindTable) {
	defer func() {
		if recover() != nil {
			u = nil
		}
	}()
	e, err := elf.NewFile(f)
	if err != nil {
		return nil
	}
	t, err := ehframe.Load(e)
	if err != nil {
		return nil
	}
	return &unwindTable{table: t, segs: module{loads: loadSegments(e)}}
}

// unwind returns the instruction pointers of a stack copy, innermost first,
// at most as many as the kernel's own walk gives.
func (c *mapsCache) unwind(img image, r *types.StackCopyEvent) []uint64 {
	data := r.Stack[:min(int(r.Len), len(r.Stack))]
	mem := ehframe.StackCopy(r.Regs[1], data)
	regs := ehframe.Registers{PC: r.Regs[0]}
	regs.Set(unwindArch.SP, r.Regs[1])
	for i, reg := range copyRegisters {
		regs.Set(reg, r.Regs[2+i])
	}
	ips := []uint64{regs.PC}
	for len(ips) < types.IORMESH_STACK_DEPTH {
		before, _ := regs.Get(unwindArch.SP)
		if !c.step(img, &regs, len(ips) == 1, mem) {
			break
		}
		if sp, _ := regs.Get(unwindArch.SP); sp < before || sp == before && len(ips) > 1 {
			break // a stack grows down: anything else is no caller
		}
		ips = append(ips, regs.PC)
	}
	return ips
}

// step goes to the caller of the frame in regs.
func (c *mapsCache) step(img image, regs *ehframe.Registers, innermost bool, mem ehframe.Memory) bool {
	pc := regs.PC
	if !innermost {
		pc--
	}
	m, ok := c.mapping(img, pc)
	if !ok {
		return false // not code: the walk went wrong, or the process is gone
	}
	if u := c.unwinds[m.mod]; m.mod != "" && u != nil {
		if at, ok := u.segs.vaddr(pc - m.start + m.pgoff); ok && u.table.Has(at, unwindArch) {
			return u.table.Step(regs, at, mem, unwindArch)
		}
	}
	return ehframe.StepFramePointer(regs, mem, unwindArch)
}

// mapping finds the mapping of an address of img, reading the image's maps
// when they are not known or do not cover it.
func (c *mapsCache) mapping(img image, addr uint64) (mapping, bool) {
	c.wantUnwind = true
	maps, files, exited := c.snapshot(img, []uint64{addr})
	c.keep(files)
	c.gone = c.gone || exited
	return find(maps, addr)
}

// stackKey names an unwound stack.
func stackKey(ips []uint64) string {
	return string(binary.LittleEndian.AppendUint64([]byte{'C'}, uint64(len(ips)))) + frameKey(ips)
}
