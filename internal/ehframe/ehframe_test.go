package ehframe

import (
	"bufio"
	"bytes"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var amd64Names = map[string]int{"rax": 0, "rdx": 1, "rcx": 2, "rbx": 3, "rsi": 4, "rdi": 5, "rbp": 6, "rsp": 7,
	"r8": 8, "r9": 9, "r10": 10, "r11": 11, "r12": 12, "r13": 13, "r14": 14, "r15": 15, "ra": 16}

// TestRowsMatchReadelf compares the rules at every address where they change,
// in this host's C and C++ libraries, with readelf's reading of the same
// tables.
func TestRowsMatchReadelf(t *testing.T) {
	libs, _ := filepath.Glob("/lib/x86_64-linux-gnu/libc.so.6")
	more, _ := filepath.Glob("/usr/lib*/x86_64-linux-gnu/libstdc++.so.6")
	el, _ := filepath.Glob("/lib64/libc.so.6")
	checked := 0
	for _, lib := range append(append(libs, more...), el...) {
		if f, err := elf.Open(lib); err != nil || f.Machine != elf.EM_X86_64 {
			continue
		}
		out, err := exec.Command("readelf", "--wide", "--debug-dump=frames-interp", lib).Output()
		if len(out) == 0 { // its status is 1 for a mere warning
			t.Skipf("no readelf: %v", err)
		}
		checked += compareRows(t, lib, out)
	}
	if checked == 0 {
		t.Skip("no x86_64 libraries here")
	}
	t.Logf("%d rows", checked)
}

func compareRows(t *testing.T, lib string, out []byte) (checked int) {
	t.Helper()
	f, err := elf.Open(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	table, err := Load(f)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	bad := 0
	for sc := bufio.NewScanner(bytes.NewReader(out)); sc.Scan() && bad < 10; {
		if strings.HasPrefix(sc.Text(), "Contents of the .debug_frame") {
			break
		}
		fields := strings.Fields(sc.Text())
		switch {
		case strings.Contains(sc.Text(), " CIE ") || strings.Contains(sc.Text(), " FDE "):
			columns = nil
			if strings.Contains(sc.Text(), " FDE ") {
				columns = []string{}
			}
		case len(fields) > 2 && fields[0] == "LOC" && columns != nil:
			columns = fields[1:]
		case len(columns) > 0 && len(fields) == len(columns)+1:
			pc, err := strconv.ParseUint(fields[0], 16, 64)
			if err != nil {
				continue
			}
			checked++
			if diff := diffRow(table.row(pc, &AMD64), columns, fields[1:]); diff != "" {
				t.Errorf("%s %#x: %s", lib, pc, diff)
				bad++
			}
		}
	}
	return checked
}

// diffRow compares a row with readelf's columns: "rsp+16", "exp", "c-8",
// "u" (unchanged or unknown: readelf does not tell them apart).
func diffRow(r *row, columns, values []string) string {
	if r == nil {
		return "no rules"
	}
	for i, name := range columns {
		want := values[i]
		got := ""
		if name == "CFA" {
			if got = "exp"; r.cfaExpr == nil {
				for n, reg := range amd64Names {
					if reg == r.cfaReg {
						got = fmt.Sprintf("%s%+d", n, r.cfaOff)
					}
				}
			}
		} else {
			switch rule := r.regs[amd64Names[name]]; rule.kind {
			case ruleSame, ruleUndefined:
				got = "u"
				if want == "s" {
					got = "s"
				}
			case ruleOffset:
				got = fmt.Sprintf("c%+d", rule.off)
			case ruleValOffset:
				got = fmt.Sprintf("v%+d", rule.off)
			case ruleExpr:
				got = "exp"
			case ruleValExpr:
				got = "vexp"
			case ruleRegister:
				continue
			}
		}
		if got != want {
			return fmt.Sprintf("%s is %s, readelf says %s", name, got, want)
		}
	}
	return ""
}

// synthetic is a table of one function at 0x1000, 0x40 bytes, that pushes
// rbx at once and then takes 0x20 bytes of stack.
func synthetic() *Table {
	cie := []byte{0, 0, 0, 0, 1, 'z', 'R', 0, 1, 0x78, 16, 1, peSdata4, // absolute 32-bit addresses
		0x0c, 7, 8, // DW_CFA_def_cfa rsp+8
		0x90, 1} // DW_CFA_offset ra at cfa-8
	fde := []byte{0, 0, 0, 0, 0x00, 0x10, 0, 0, 0x40, 0, 0, 0, 0,
		0x41, 0x0e, 16, 0x83, 2, // after 1 byte: cfa rsp+16, rbx at cfa-16
		0x44, 0x0e, 48} // after 4 more: cfa rsp+48
	var eh []byte
	put := func(rec []byte) int {
		at := len(eh)
		eh = append(eh, byte(len(rec)), 0, 0, 0)
		eh = append(eh, rec...)
		return at
	}
	put(cie)
	at := len(eh)
	fde[0] = byte(at + 4) // back to the CIE
	put(fde)
	return &Table{eh: eh, ehAddr: 0x8000, index: []entry{{0x1000, 0x8000 + uint64(at)}}, rows: map[uint64]*row{}}
}

// TestStep unwinds one frame at each stage of a prologue, and ends where the
// stack copy or the table does.
func TestStep(t *testing.T) {
	stack := make([]byte, 256)
	word := func(addr, v uint64) { stack[addr-0x7000] = byte(v); stack[addr-0x7000+1] = byte(v >> 8) }
	for _, c := range []struct{ pc, sp, cfa uint64 }{{0x1000, 0x7080, 0x7088}, {0x1001, 0x7078, 0x7088}, {0x1005, 0x7058, 0x7088}} {
		clear(stack)
		word(0x7080, 0x4321) // the return address
		word(0x7078, 0xbb)   // the caller's rbx
		regs := Registers{PC: c.pc}
		regs.Set(AMD64.SP, c.sp)
		regs.Set(3, 0xbb)
		table := synthetic()
		if !table.Step(&regs, c.pc, StackCopy(0x7000, stack), &AMD64) {
			t.Fatalf("no step at %#x", c.pc)
		}
		sp, _ := regs.Get(AMD64.SP)
		rbx, _ := regs.Get(3)
		if regs.PC != 0x4321 || sp != c.cfa || rbx != 0xbb {
			t.Errorf("at %#x: pc %#x sp %#x rbx %#x", c.pc, regs.PC, sp, rbx)
		}
		if table.Step(&regs, 0x1040, StackCopy(0x7000, stack), &AMD64) {
			t.Error("stepped past the function's end")
		}
		regs.Set(AMD64.SP, 0x9000)
		if table.Step(&regs, 0x1000, StackCopy(0x7000, stack), &AMD64) {
			t.Error("stepped with a stack that was not copied")
		}
	}
}

// TestStepFramePointer: code without rules, on both processors.
func TestStepFramePointer(t *testing.T) {
	stack := make([]byte, 64)
	stack[16], stack[24] = 0x30, 0x99 // the saved frame pointer and return address
	for _, arch := range []*Arch{&AMD64, &ARM64} {
		regs := Registers{PC: 1}
		regs.Set(arch.SP, 0x7000)
		regs.Set(arch.FP, 0x7010)
		if !StepFramePointer(&regs, StackCopy(0x7000, stack), arch) || regs.PC != 0x99 {
			t.Errorf("pc %#x", regs.PC)
		}
		if StepFramePointer(&regs, StackCopy(0x7000, stack), arch) {
			t.Error("followed a frame pointer below the stack")
		}
	}
}

// TestCorruptTables: the files are the traced process's. Whatever is in
// them, reading ends.
func TestCorruptTables(t *testing.T) {
	whole := synthetic()
	for i := range whole.eh {
		for _, v := range []byte{0, 0x7f, 0x80, 0xff, whole.eh[i] ^ 1} {
			table := synthetic()
			table.eh[i] = v
			for pc := uint64(0x0ff0); pc < 0x1050; pc += 5 {
				regs := Registers{PC: pc}
				regs.Set(AMD64.SP, 0x7000)
				table.Step(&regs, pc, StackCopy(0x7000, make([]byte, 64)), &AMD64)
			}
		}
		table := synthetic()
		table.eh = table.eh[:i]
		table.row(0x1000, &AMD64)
	}
	if _, err := readIndex([]byte{1, 0x1b, 3, 0x3b, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff}, 0); err == nil {
		t.Error("an index longer than its section was read")
	}
	if _, err := os.Stat("/proc/self/exe"); err == nil {
		f, err := elf.Open("/proc/self/exe")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		_, _ = Load(f) // a Go program may have none
	}
}
