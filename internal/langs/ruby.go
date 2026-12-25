package langs

import (
	"bytes"
	"debug/elf"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ruby describes a CRuby whose ruby_current_ec, the thread-local pointer to
// a thread's execution context, is in f; dyn is f's dynamic section when f
// is a library.
func ruby(f *elf.File, dyn uint64) Info {
	syms := lookup(f, "ruby_current_ec", "ruby_version")
	ec, ok := syms["ruby_current_ec"]
	minor := rubyMinor(f, syms["ruby_version"])
	fail := func(note string) Info {
		info := unreadable(Ruby, note)
		info.Minor = minor
		return info
	}
	switch {
	case !ok:
		return fail("no ruby_current_ec symbol: the library is stripped of its symbols")
	case f.Machine != elf.EM_X86_64:
		return fail("Ruby frames are read on x86_64 only")
	}
	w, ok := rubyWords(minor)
	if !ok {
		return fail(fmt.Sprintf("Ruby 3.%d is not supported (3.0 to 3.3 are)", minor))
	}
	w[wKind], w[wLibDyn], w[wMinor] = KindRuby, dyn, uint64(minor)
	if dyn == 0 {
		// The executable's TLS block ends at the thread pointer.
		size, ok := tlsSize(f)
		if !ok {
			return fail("no TLS segment")
		}
		w[wSym1] = ec.Value - size
	} else {
		slot, ok := moduleIDSlot(f)
		if !ok {
			return fail("no TLS module id in the library's GOT")
		}
		w[wSym0], w[wSym1] = slot, ec.Value
	}
	return Info{Lang: Ruby, Minor: minor, Words: w}
}

// rubyMinor reads ruby_version, "3.0.7".
func rubyMinor(f *elf.File, s elf.Symbol) int {
	data, _ := dataAt(f, s.Value, 6)
	v, _, _ := bytes.Cut(data, []byte{0})
	parts := strings.Split(string(v), ".")
	if len(parts) < 2 || parts[0] != "3" {
		return -1
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil {
		return -1
	}
	return n
}

// rubyWords is the memory layout of Ruby 3.minor, from the debug info of
// 3.0.7, 3.1.6, 3.2.6 and 3.3.6. What did not change between them is in
// codestack.c.
func rubyWords(minor int) (w Words, ok bool) {
	switch minor {
	case 0:
		w[wCFPSize], w[wInsnsInfo], w[wEntrySize] = 56, 120, 8
	case 1:
		w[wCFPSize], w[wInsnsInfo], w[wEntrySize] = 64, 120, 12
	case 2:
		w[wCFPSize], w[wInsnsInfo], w[wEntrySize], w[wStrNew] = 64, 112, 12, 1
	case 3:
		w[wCFPSize], w[wInsnsInfo], w[wEntrySize], w[wStrNew] = 56, 112, 12, 1
	default:
		return w, false
	}
	return w, true
}

// tlsSize is the TLS segment's size as the thread pointer is offset by it.
func tlsSize(f *elf.File) (uint64, bool) {
	for _, p := range f.Progs {
		if p.Type == elf.PT_TLS {
			a := max(p.Align, 1)
			return (p.Memsz + a - 1) / a * a, true
		}
	}
	return 0, false
}

// moduleIDSlot is the address of a GOT word the dynamic linker sets to the
// library's TLS module id: any R_X86_64_DTPMOD64 of a symbol the library
// defines, or of none.
func moduleIDSlot(f *elf.File) (uint64, bool) {
	syms, _ := f.DynamicSymbols()
	for _, s := range f.Sections {
		if s.Type != elf.SHT_RELA || s.Flags&elf.SHF_ALLOC == 0 || s.Size > 64<<20 {
			continue
		}
		data, err := io.ReadAll(s.Open())
		if err != nil {
			continue
		}
		for ; len(data) >= 24; data = data[24:] {
			info := f.ByteOrder.Uint64(data[8:])
			if elf.R_X86_64(info&0xffffffff) != elf.R_X86_64_DTPMOD64 {
				continue
			}
			sym := int(info >> 32)
			if sym == 0 || sym <= len(syms) && syms[sym-1].Section != elf.SHN_UNDEF {
				return f.ByteOrder.Uint64(data), true
			}
		}
	}
	return 0, false
}
