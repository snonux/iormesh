package langs

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// LibraryFinder opens the shared library an executable needs by its soname;
// runpath is the executable's own search path, $ORIGIN not yet replaced.
type LibraryFinder func(soname string, runpath []string) (io.ReaderAt, error)

// maxSymbols bounds the symbol tables read for an interpreter's variables:
// the files are the traced process's.
const maxSymbols = 4 << 20

var (
	libPython  = regexp.MustCompile(`^libpython3\.(\d+)[a-z]*\.so`)
	libRuby    = regexp.MustCompile(`^libruby(-[\d.]+)?\.so`)
	namePython = regexp.MustCompile(`^python3\.(\d+)`)
)

// Describe identifies the program in the ELF file exe, whose path is name.
// find opens the shared library an interpreter may live in. An executable
// nobody recognises is C with stack copies, which suits any native code; an
// error means exe is no ELF file this tracer can read.
func Describe(exe io.ReaderAt, name string, find LibraryFinder) (info Info, err error) {
	// debug/elf is not hardened against hostile files and may panic.
	defer func() {
		if r := recover(); r != nil {
			info, err = Info{}, fmt.Errorf("langs: %s: malformed ELF file", name)
		}
	}()
	f, err := elf.NewFile(exe)
	if err != nil {
		return Info{}, fmt.Errorf("langs: %w", err)
	}
	if f.Class != elf.ELFCLASS64 || f.ByteOrder.String() != "LittleEndian" {
		return Info{}, errors.New("langs: not a 64-bit little-endian program")
	}
	needed, _ := f.DynString(elf.DT_NEEDED)
	p := program{file: f, name: path.Base(name), needed: needed, find: find}
	info = p.describe()
	info.Words[wExeCode] = lowestCode(f)
	info.Words[wExeDebug] = debugEntry(f)
	return info, nil
}

// program is the executable being described.
type program struct {
	file   *elf.File
	name   string
	needed []string
	find   LibraryFinder
}

func (p program) describe() Info {
	if lang := p.compiled(); lang == Go || lang == Java {
		return native(lang, KindFramePtr)
	}
	// One pass over the symbol tables for every interpreter's variables.
	if syms := lookup(p.file, "_PyRuntime", "ruby_current_ec", "global_variables", "line_number", "dollar_vars", "BASH_version"); len(syms) > 0 {
		if _, ok := syms["_PyRuntime"]; ok {
			return python(p.file, syms, p.minorOfName(), 0)
		}
		if _, ok := syms["ruby_current_ec"]; ok {
			return ruby(p.file, 0)
		}
		if info, ok := bash(syms); ok {
			return info
		}
	}
	if soname := p.neededLike(libPython); soname != "" {
		minor, _ := strconv.Atoi(libPython.FindStringSubmatch(soname)[1])
		return p.library(soname, Python, func(f *elf.File, dyn uint64) Info {
			return python(f, lookup(f, "_PyRuntime"), minor, dyn)
		})
	}
	if soname := p.neededLike(libRuby); soname != "" {
		return p.library(soname, Ruby, ruby)
	}
	return native(p.compiled(), KindCopy)
}

// library describes an interpreter that lives in the shared library soname.
func (p program) library(soname, lang string, describe func(f *elf.File, dyn uint64) Info) Info {
	run, _ := p.file.DynString(elf.DT_RUNPATH)
	if len(run) == 0 {
		run, _ = p.file.DynString(elf.DT_RPATH)
	}
	var dirs []string
	for _, r := range run {
		dirs = append(dirs, strings.Split(r, ":")...)
	}
	r, err := p.find(soname, dirs)
	if err != nil {
		return unreadable(lang, soname+" not found")
	}
	if c, ok := r.(io.Closer); ok {
		defer func() { _ = c.Close() }()
	}
	f, err := elf.NewFile(r)
	if err != nil {
		return unreadable(lang, soname+" is no ELF file")
	}
	dyn := dynamicSection(f)
	if dyn == 0 {
		return unreadable(lang, soname+" has no dynamic section")
	}
	return describe(f, dyn)
}

func (p program) needs(match func(string) bool) bool {
	for _, n := range p.needed {
		if match(n) {
			return true
		}
	}
	return false
}

func (p program) neededLike(re *regexp.Regexp) string {
	for _, n := range p.needed {
		if re.MatchString(n) {
			return n
		}
	}
	return ""
}

// minorOfName reads "python3.9" as 9, 0 for another name.
func (p program) minorOfName() int {
	if m := namePython.FindStringSubmatch(p.name); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// Compiled is the language an ELF file was compiled from, as far as it can
// be told: C for everything not recognised.
func Compiled(f *elf.File) string {
	needed, _ := f.DynString(elf.DT_NEEDED)
	return program{file: f, needed: needed}.compiled()
}

// compiled knows Go by its line table, a JVM by its launcher's library,
// Rust by the compiler's note in .comment and C++ by its library.
func (p program) compiled() string {
	switch {
	case p.file.Section(".gopclntab") != nil || p.file.Section(".note.go.buildid") != nil:
		return Go
	case p.needs(func(s string) bool { return strings.HasPrefix(s, "libjli.so") || strings.HasPrefix(s, "libjvm.so") }):
		return Java
	}
	if s := p.file.Section(".comment"); s != nil && s.Size < 1<<16 {
		if data, err := s.Data(); err == nil && bytes.Contains(data, []byte("rustc version")) {
			return Rust
		}
	}
	if p.needs(func(s string) bool { return strings.HasPrefix(s, "libstdc++.so") || strings.HasPrefix(s, "libc++.so") }) {
		return CPP
	}
	return C
}

func native(lang string, kind uint64) Info {
	var w Words
	w[wKind] = kind
	return Info{Lang: lang, Words: w}
}

// unreadable is an interpreter whose frames cannot be walked.
func unreadable(lang, note string) Info {
	info := native(lang, KindCopy)
	info.Note = note
	return info
}

func bash(syms map[string]elf.Symbol) (Info, bool) {
	vars, line, args := syms["global_variables"], syms["line_number"], syms["dollar_vars"]
	if vars.Value == 0 || line.Value == 0 || args.Value == 0 {
		return Info{}, false
	}
	info := native(Bash, KindBash)
	info.Words[wSym0], info.Words[wSym1], info.Words[wSym2] = vars.Value, line.Value, args.Value
	return info, true
}

// lookup finds the named symbols of f, defined ones only.
func lookup(f *elf.File, names ...string) map[string]elf.Symbol {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	out := map[string]elf.Symbol{}
	for _, read := range []func() ([]elf.Symbol, error){f.DynamicSymbols, f.Symbols} {
		if tooManySymbols(f) {
			return out
		}
		syms, _ := read()
		for _, s := range syms {
			if want[s.Name] && s.Section != elf.SHN_UNDEF {
				if _, ok := out[s.Name]; !ok {
					out[s.Name] = s
				}
			}
		}
	}
	return out
}

func tooManySymbols(f *elf.File) bool {
	for _, s := range f.Sections {
		if (s.Type == elf.SHT_SYMTAB || s.Type == elf.SHT_DYNSYM) && s.Size/elf.Sym64Size > maxSymbols {
			return true
		}
	}
	return false
}

// lowestCode is what the kernel calls start_code, before relocation.
func lowestCode(f *elf.File) uint64 {
	low, found := uint64(0), false
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && (!found || p.Vaddr < low) {
			low, found = p.Vaddr, true
		}
	}
	return low
}

func dynamicSection(f *elf.File) uint64 {
	for _, p := range f.Progs {
		if p.Type == elf.PT_DYNAMIC {
			return p.Vaddr
		}
	}
	return 0
}

// debugEntry is the address of the word the dynamic linker fills with its
// list of loaded libraries.
func debugEntry(f *elf.File) uint64 {
	for _, p := range f.Progs {
		if p.Type != elf.PT_DYNAMIC || p.Filesz > 1<<16 {
			continue
		}
		data, err := io.ReadAll(p.Open())
		if err != nil {
			return 0
		}
		for off := 0; off+16 <= len(data); off += 16 {
			if elf.DynTag(f.ByteOrder.Uint64(data[off:])) == elf.DT_DEBUG {
				return p.Vaddr + uint64(off) + 8
			}
		}
	}
	return 0
}

// dataAt reads n bytes the file holds for virtual address addr.
func dataAt(f *elf.File, addr uint64, n int) ([]byte, bool) {
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && addr >= p.Vaddr && addr-p.Vaddr < p.Filesz {
			buf := make([]byte, n)
			got, err := p.ReadAt(buf, int64(addr-p.Vaddr))
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, false
			}
			return buf[:got], got == n
		}
	}
	return nil, false
}
