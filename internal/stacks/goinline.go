package stacks

import (
	"bytes"
	"debug/elf"
	"debug/gosym"
	"encoding/binary"
	"sort"

	"git.buetow.org/iormesh/internal/schema"
)

// goTable is what a Go program always has, also when it was stripped (-s
// -w): the runtime's own tables, .gopclntab. debug/gosym reads functions
// and lines from it, but not which calls were inlined, and so names the
// outer function with the inner one's line. The runtime's inline trees tell
// them apart; their address is in the runtime's moduledata.
//
// The layouts are those of Go 1.20 and later (runtime/symtab.go,
// symtabinl.go) on 64-bit little-endian processors. For anything else the
// calls stay unexpanded.
type goTable struct {
	*gosym.Table
	data  []byte // .gopclntab
	text  uint64
	nfunc int
	names []byte // the function names
	pctab []byte
	funcs []byte // the functab and the functions
	trees []byte // the program from where function data begins
}

const (
	goMagic      = 0xfffffff1 // Go 1.20 and later
	goHeader     = 72
	goInlIndex   = 2 // PCDATA_InlTreeIndex
	goInlTree    = 3 // FUNCDATA_InlTree
	goInlEntry   = 16
	goFuncFixed  = 44 // runtime._func up to pcdata
	goModuleText = 22 // moduledata's words
	goModuleLen  = 45
)

// openGoTable reads f's Go tables; nil when it has none.
func openGoTable(f *elf.File) *goTable {
	sec := f.Section(".gopclntab")
	if sec == nil {
		sec = f.Section(".data.rel.ro.gopclntab")
	}
	text := f.Section(".text")
	if sec == nil || text == nil || sec.Size > maxDebug {
		return nil
	}
	data, err := sec.Data()
	if err != nil {
		return nil
	}
	t := &goTable{data: data, text: text.Addr}
	t.inlines(f, sec.Addr)
	if t.Table, err = gosym.NewTable(nil, gosym.NewLineTable(data, t.text)); err != nil {
		return nil
	}
	return t
}

// inlines sets what expanding inlined calls needs, or leaves trees empty.
func (t *goTable) inlines(f *elf.File, addr uint64) {
	le := binary.LittleEndian
	if len(t.data) < goHeader || le.Uint32(t.data) != goMagic || t.data[7] != 8 {
		return
	}
	word := func(i int) uint64 { return le.Uint64(t.data[8+8*i:]) }
	size := uint64(len(t.data))
	if word(3) > size || word(6) > size || word(7) > size || word(0) > size/8 || word(7)+8*word(0) > size {
		return
	}
	module := findModule(f, addr, addr+word(3))
	if module == nil {
		return
	}
	t.nfunc, t.names, t.pctab, t.funcs = int(word(0)), t.data[word(3):], t.data[word(6):], t.data[word(7):]
	if v := le.Uint64(module[8*goModuleText:]); v != 0 {
		t.text = v
	}
	// gofunc's place moved between versions: word 40 to Go 1.25, 43 in 1.27.
	for i := 40; i < goModuleLen; i++ {
		if t.trees = readFrom(f, le.Uint64(module[8*i:])); t.treesRight() {
			return
		}
	}
	t.trees = nil
}

// treesRight checks the first functions with inlined calls: with a wrong
// address their trees make no sense.
func (t *goTable) treesRight() bool {
	checked := 0
	for i := 0; i < t.nfunc && checked < 20 && len(t.trees) > 0; i++ {
		info := t.info(i)
		if info == nil {
			return false
		}
		if off, ok := treeOffset(info); ok {
			if _, _, ok := t.inlined(off, 0); !ok {
				return false
			}
			checked++
		}
	}
	return checked > 0
}

// findModule returns the runtime's moduledata: it begins with the address
// of the table and the address of the names in it.
func findModule(f *elf.File, table, names uint64) []byte {
	want := binary.LittleEndian.AppendUint64(nil, table)
	want = binary.LittleEndian.AppendUint64(want, names)
	for _, name := range []string{".go.module", ".noptrdata", ".data", ".data.rel.ro"} {
		sec := f.Section(name)
		if sec == nil || sec.Size > maxDebug {
			continue
		}
		data, err := sec.Data()
		if err != nil {
			continue
		}
		if i := bytes.Index(data, want); i >= 0 && len(data)-i >= 8*goModuleLen {
			return data[i:]
		}
	}
	return nil
}

// maxTrees bounds what is read of a program for its inline trees.
const maxTrees = 64 << 20

// readFrom reads f's segment from address va on.
func readFrom(f *elf.File, va uint64) []byte {
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && va >= p.Vaddr && va-p.Vaddr < p.Filesz {
			b := make([]byte, min(p.Filesz-(va-p.Vaddr), maxTrees))
			if _, err := p.ReadAt(b, int64(va-p.Vaddr)); err == nil {
				return b
			}
		}
	}
	return nil
}

// frames names the functions at va, innermost first.
func (t *goTable) frames(va uint64) []schema.CodeFrame {
	file, line, fn := t.PCToLine(va)
	if fn == nil {
		return nil
	}
	var out []schema.CodeFrame
	info := t.function(fn.Entry)
	for len(out) < maxInline && info != nil {
		ix := t.pcValue(t.pcdata(info, goInlIndex), uint32(va-fn.Entry))
		if ix < 0 {
			break
		}
		off, _ := treeOffset(info)
		name, parent, ok := t.inlined(off, uint64(ix))
		if !ok || parent >= fn.End-fn.Entry {
			break
		}
		out = append(out, withLine(schema.CodeFrame{Function: name, File: file}, int32(line)))
		va = fn.Entry + parent
		file, line, _ = t.PCToLine(va)
	}
	return append(out, withLine(schema.CodeFrame{Function: fn.Name, File: file}, int32(line)))
}

// function is the runtime._func of the function at entry.
func (t *goTable) function(entry uint64) []byte {
	if len(t.trees) == 0 || entry < t.text {
		return nil
	}
	le, off := binary.LittleEndian, uint32(entry-t.text)
	i := sort.Search(t.nfunc, func(i int) bool { return le.Uint32(t.funcs[8*i:]) >= off })
	if i == t.nfunc || le.Uint32(t.funcs[8*i:]) != off {
		return nil
	}
	return t.info(i)
}

// info is the runtime._func of function i.
func (t *goTable) info(i int) []byte {
	at := binary.LittleEndian.Uint32(t.funcs[8*i+4:])
	if uint64(at)+goFuncFixed > uint64(len(t.funcs)) {
		return nil
	}
	return t.funcs[at:]
}

// pcdata is the offset of a function's pc-value table which, 0 for none.
func (t *goTable) pcdata(info []byte, which uint32) uint32 {
	at := goFuncFixed + 4*int(which)
	if which >= binary.LittleEndian.Uint32(info[28:]) || at+4 > len(info) {
		return 0
	}
	return binary.LittleEndian.Uint32(info[at:])
}

// pcValue is the value of the pc-value table at off for the function's
// offset pc, -1 without one: pairs of varints, a zigzag step of the value
// and a step of the pc.
func (t *goTable) pcValue(off, pc uint32) int32 {
	if off == 0 || uint64(off) >= uint64(len(t.pctab)) {
		return -1
	}
	p, value, at := t.pctab[off:], int32(-1), uint64(0)
	quantum := uint64(max(t.data[6], 1))
	for first := true; ; first = false {
		step, n := binary.Uvarint(p)
		if n <= 0 || step == 0 && !first {
			return -1
		}
		run, m := binary.Uvarint(p[n:])
		if m <= 0 {
			return -1
		}
		p = p[n+m:]
		value += int32(uint32(step)>>1) ^ -int32(step&1)
		if at += run * quantum; uint64(pc) < at {
			return value
		}
	}
}

// treeOffset is where a function's inline tree is in trees, if it has one.
func treeOffset(info []byte) (uint64, bool) {
	npcdata := binary.LittleEndian.Uint32(info[28:])
	at := goFuncFixed + 4*uint64(npcdata) + 4*goInlTree
	if info[43] <= goInlTree || at+4 > uint64(len(info)) {
		return 0, false
	}
	off := binary.LittleEndian.Uint32(info[at:])
	return uint64(off), off != ^uint32(0)
}

// inlined reads entry ix of the inline tree at off (runtime.inlinedCall: the
// function's id, its name, the offset of the call in the outer function, the
// line it starts at).
func (t *goTable) inlined(off, ix uint64) (name string, parent uint64, ok bool) {
	at := off + ix*goInlEntry
	if at+goInlEntry > uint64(len(t.trees)) {
		return "", 0, false
	}
	e := t.trees[at:]
	nameOff, call := binary.LittleEndian.Uint32(e[4:]), binary.LittleEndian.Uint32(e[8:])
	// A name begins after another one's end.
	if e[1]|e[2]|e[3] != 0 || nameOff == 0 || uint64(nameOff) >= uint64(len(t.names)) || t.names[nameOff-1] != 0 {
		return "", 0, false
	}
	s, _, found := bytes.Cut(t.names[nameOff:], []byte{0})
	return string(s), uint64(call), found && len(s) > 0
}
