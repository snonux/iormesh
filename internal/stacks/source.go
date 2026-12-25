package stacks

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/ianlancetaylor/demangle"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/schema"
)

// Source-level names of native code (decision #90): function, file and line
// of an address, from the module's DWARF, Go's line table or the symbol
// table, whichever says most. It runs on the table's worker and trusts
// nothing: the files are the traced process's.

const (
	// maxDebug bounds the debug information read of one module, and
	// maxDebugTotal of all of a session: beyond it functions keep their
	// names and lose their lines.
	maxDebug      = 256 << 20
	maxDebugTotal = 1 << 30
	// maxInline bounds the inlined calls shown for one address.
	maxInline = 32
	// maxEntries bounds the debug entries looked at for one address.
	maxEntries = 4 << 20
	// debugDir is where distributions install separate debug files.
	debugDir = "/usr/lib/debug/.build-id"
)

// source is a module's line information, read at the first address looked
// up in it.
type source struct {
	dwarf *dwarf.Data
	gotab *goTable
	syms  []symbol // of a separate debug file
	seen  map[uint64][]schema.CodeFrame
	lines map[dwarf.Offset]*lineTable // by compilation unit
	rows  int                         // in lines
}

// openSource reads f's line information, at most room bytes of it, and
// returns what it took.
func openSource(f *os.File, buildID string, room int64) (s *source, used int64) {
	s = &source{seen: map[uint64][]schema.CodeFrame{}, lines: map[dwarf.Offset]*lineTable{}}
	defer func() {
		if recover() != nil {
			s.dwarf, s.gotab = nil, nil
		}
	}()
	e, err := elf.NewFile(f)
	if err != nil {
		return s, 0
	}
	s.gotab = openGoTable(e)
	if used = s.readDWARF(e, room); s.dwarf != nil || len(buildID) < 3 {
		return s, used
	}
	d, err := langs.OpenRegular(path.Join(debugDir, buildID[:2], buildID[2:]+".debug"))
	if err != nil {
		return s, used
	}
	defer func() { _ = d.Close() }()
	if e, err = elf.NewFile(d); err != nil || readBuildID(e) != buildID {
		return s, used
	}
	s.syms = functionSymbols(e)
	return s, s.readDWARF(e, room)
}

// readDWARF loads e's debug information if it has line numbers and fits.
func (s *source) readDWARF(e *elf.File, room int64) int64 {
	var size int64
	lines := false
	for _, sec := range e.Sections {
		if len(sec.Name) > 7 && (sec.Name[:7] == ".debug_" || sec.Name[:7] == ".zdebug") {
			size += int64(sec.Size) // the size decompressed
			lines = lines || sec.Name == ".debug_line" || sec.Name == ".zdebug_line"
		}
	}
	if !lines || size > maxDebug || size > room {
		return 0
	}
	d, err := e.DWARF()
	if err != nil {
		return 0
	}
	s.dwarf = d
	return size
}

// frames names the functions at address va of the module, innermost first:
// more than one where the compiler inlined calls. symbol is the enclosing
// function by the module's own symbol table, "" when unknown.
func (s *source) frames(va uint64, symbol string) []schema.CodeFrame {
	if f, ok := s.seen[va]; ok {
		return f
	}
	f := s.find(va, symbol)
	s.seen[va] = f
	return f
}

func (s *source) find(va uint64, symbol string) (out []schema.CodeFrame) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	if s.dwarf != nil {
		if out = s.dwarfFrames(va, symbol); len(out) > 0 {
			return out
		}
	}
	if s.gotab != nil {
		if out = s.gotab.frames(va); len(out) > 0 {
			return out
		}
	}
	if symbol == "" {
		symbol = nameAt(s.syms, va)
	}
	if symbol == "" {
		return nil
	}
	return []schema.CodeFrame{{Function: readable(symbol)}}
}

// readable demangles a C++ or Rust symbol, without its parameters and type
// arguments; any other name comes back as it is.
func readable(symbol string) string {
	name := demangle.Filter(symbol, demangle.NoParams, demangle.NoEnclosingParams, demangle.NoTemplateParams)
	return strings.ReplaceAll(strings.ReplaceAll(name, "::<>", ""), "<>", "") // Rust's keep the brackets
}

// dwarfFrames finds va in the debug information: the line it is at, and the
// chain of calls inlined there.
func (s *source) dwarfFrames(va uint64, symbol string) []schema.CodeFrame {
	d := s.dwarf
	r := d.Reader()
	cu, err := r.SeekPC(va)
	if err != nil {
		return nil
	}
	t := s.lineTable(cu)
	file, line, ok := t.at(va)
	if !ok {
		return nil
	}
	chain := callChain(d, r, va)
	if len(chain) == 0 {
		if symbol == "" {
			return nil
		}
		return []schema.CodeFrame{withLine(schema.CodeFrame{Function: readable(symbol), File: file}, line)}
	}
	// From the innermost out: each function is at the line its inlined
	// callee was called from.
	var out []schema.CodeFrame
	for i := len(chain) - 1; i >= 0; i-- {
		name := entryName(d, chain[i])
		if i == 0 && symbol != "" {
			name = symbol // the linker's name also has the namespace
		}
		if name == "" {
			name = "?"
		}
		out = append(out, withLine(schema.CodeFrame{Function: readable(name), File: file}, line))
		n, _ := chain[i].Val(dwarf.AttrCallFile).(int64)
		at, _ := chain[i].Val(dwarf.AttrCallLine).(int64)
		file, line = t.file(n), int32(at)
	}
	return out
}

// callChain walks the compilation unit r stands in for the function at va
// and the calls inlined into it there, outermost first.
func callChain(d *dwarf.Data, r *dwarf.Reader, va uint64) []*dwarf.Entry {
	var chain []*dwarf.Entry
	depth, floor := 0, 0
	for range maxEntries {
		e, err := r.Next()
		if err != nil || e == nil {
			return chain
		}
		if e.Tag == 0 {
			if depth--; depth < floor || depth < 0 {
				return chain
			}
			continue
		}
		enter := false
		switch e.Tag {
		case dwarf.TagCompileUnit:
			return chain
		case dwarf.TagSubprogram, dwarf.TagInlinedSubroutine:
			if len(chain) < maxInline && covers(d, e, va) {
				chain, enter, floor = append(chain, e), true, depth+1
			}
		case dwarf.TagLexDwarfBlock:
			enter = len(chain) > 0 && covers(d, e, va)
		case dwarf.TagNamespace, dwarf.TagModule, dwarf.TagStructType, dwarf.TagClassType, dwarf.TagEnumerationType:
			enter = len(chain) == 0
		}
		switch {
		case enter && e.Children:
			depth++
		case enter && len(chain) > 0:
			return chain
		case !enter:
			r.SkipChildren()
		}
	}
	return chain
}

func covers(d *dwarf.Data, e *dwarf.Entry, va uint64) bool {
	ranges, err := d.Ranges(e)
	if err != nil {
		return false
	}
	for _, r := range ranges {
		if va >= r[0] && va < r[1] {
			return true
		}
	}
	return false
}

// entryName is a function entry's linkage name, else its plain one, which an
// inlined or out-of-line copy keeps at the entry it refers to.
func entryName(d *dwarf.Data, e *dwarf.Entry) string {
	plain := ""
	for range 4 {
		if s, ok := e.Val(dwarf.AttrLinkageName).(string); ok {
			return s
		}
		if s, ok := e.Val(dwarf.AttrName).(string); ok && plain == "" {
			plain = s
		}
		off, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset)
		if !ok {
			off, ok = e.Val(dwarf.AttrSpecification).(dwarf.Offset)
		}
		if !ok {
			break
		}
		r := d.Reader()
		r.Seek(off)
		next, err := r.Next()
		if err != nil || next == nil {
			break
		}
		e = next
	}
	return plain
}

// code is the source view of a native stack: its frames in modules, the
// inlined calls between them, and the language of the executable at exe.
func (r *resolver) code(maps []mapping, exe string, ips []uint64) (lang string, out []schema.CodeFrame) {
	for _, m := range maps {
		if mod := r.modules[m.mod]; m.path == exe && mod != nil {
			lang = mod.lang
			break
		}
	}
	for i, ip := range ips {
		m, ok := find(maps, ip)
		if !ok || m.path == "" {
			continue
		}
		at := ip - m.start + m.pgoff
		if i > 0 && at > 0 {
			at-- // the call, not the instruction after it
		}
		for _, f := range r.lookup(m, at) {
			f.Module = path.Base(m.path)
			f.Runtime = nativeRuntime(lang, f.Function, f.Module)
			out = append(out, f)
		}
	}
	return lang, out
}

// lookup names what is at file offset off of mapping m.
func (r *resolver) lookup(m mapping, off uint64) []schema.CodeFrame {
	unknown := []schema.CodeFrame{{Function: fmt.Sprintf("%s+0x%x", path.Base(m.path), off)}}
	mod := r.modules[m.mod]
	if mod == nil {
		return unknown
	}
	va, ok := mod.vaddr(off)
	if !ok {
		return unknown
	}
	if mod.src == nil {
		var used int64
		mod.src, used = openSource(mod.file, mod.buildID, maxDebugTotal-r.debug)
		r.debug += used
		mod.close()
		r.open--
	}
	if f := mod.src.frames(va, nameAt(mod.syms, va)); len(f) > 0 {
		return f
	}
	return unknown
}
