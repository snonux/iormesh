package langs

import (
	"debug/elf"
	"encoding/binary"
	"fmt"
)

// python describes a CPython whose _PyRuntime is in f; dyn is f's dynamic
// section when f is a library. minor is the version by the file's name, 0
// when that does not say.
func python(f *elf.File, syms map[string]elf.Symbol, minor int, dyn uint64) Info {
	rt, ok := syms["_PyRuntime"]
	if !ok {
		return unreadable(Python, "no _PyRuntime symbol")
	}
	if v, ok := pythonVersion(f); ok {
		minor = v
	}
	w, note := pythonWords(f, rt.Value, minor)
	if note != "" {
		info := unreadable(Python, note)
		info.Minor = minor
		return info
	}
	w[wKind], w[wLibDyn], w[wMinor] = KindPython, dyn, uint64(minor)
	w[wSym0] += rt.Value
	return Info{Lang: Python, Minor: minor, Words: w}
}

// pythonVersion reads Py_Version (0x030c10f0 for 3.12.16), which Python has
// since 3.11.
func pythonVersion(f *elf.File) (minor int, ok bool) {
	s, found := lookup(f, "Py_Version")["Py_Version"]
	if !found {
		return 0, false
	}
	data, ok := dataAt(f, s.Value, 8)
	if !ok {
		return 0, false
	}
	v := binary.LittleEndian.Uint64(data)
	return int(v >> 16 & 0xff), v>>24 == 3
}

// pythonWords is the memory layout of Python 3.minor. Up to 3.12 it is
// fixed per minor version (checked against the headers and debug info of
// 3.9.25, 3.10.20, 3.11.13 and 3.12.16); from 3.13 on, _PyRuntime starts
// with a table of it, made for tools like this one. w[wSym0] is relative to
// _PyRuntime.
func pythonWords(f *elf.File, runtime uint64, minor int) (w Words, note string) {
	switch minor {
	case 9, 10:
		w[wSym0], w[wIThreads], w[wTNext], w[wTFrame], w[wTID] = 32, 8, 8, 24, 176
		w[wFBack], w[wFCode] = 24, 32
		w[wFInstr], w[wInstrMode] = 104, instrBytes
		if minor == 10 {
			w[wFInstr], w[wInstrMode] = 96, instrUnits
		}
		w[wCOFirst], w[wCOFile], w[wCOName], w[wCOTable] = 40, 104, 112, 120
		w[wStrASCII], w[wStrCompact] = 48, 72
	case 11:
		w[wSym0], w[wIThreads], w[wTNext], w[wTID], w[wTNative] = 40, 16, 8, 152, 160
		w[wCFrame], w[wCFrameCur] = 56, 8
		w[wFBack], w[wFCode], w[wFInstr], w[wInstrMode] = 48, 32, 56, instrPointer
		w[wCOFirst], w[wCOFile], w[wCOName], w[wCOTable], w[wCOAdaptive] = 72, 112, 128, 136, 184
		w[wStrASCII], w[wStrCompact] = 48, 72
	case 12:
		w[wSym0], w[wIThreads], w[wTNext], w[wTID], w[wTNative] = 40, 72, 8, 136, 144
		w[wCFrame], w[wCFrameCur] = 56, 0
		w[wFBack], w[wFCode], w[wFInstr], w[wFOwner], w[wInstrMode] = 8, 0, 56, 70, instrPointer
		w[wCOFirst], w[wCOFile], w[wCOName], w[wCOTable], w[wCOAdaptive] = 68, 112, 128, 136, 192
		w[wStrASCII], w[wStrCompact] = 40, 56
	case 13, 14:
		return debugOffsets(f, runtime, minor)
	default:
		return w, fmt.Sprintf("Python 3.%d is not supported (3.9 to 3.14 are)", minor)
	}
	return w, ""
}

// debugOffsets reads _Py_DebugOffsets (pycore_debug_offsets.h), a struct of
// 64-bit words behind an 8-byte cookie. at names the words used here; 3.14
// inserted some.
func debugOffsets(f *elf.File, runtime uint64, minor int) (w Words, note string) {
	at := map[int]int{wSym0: 5, wIThreads: 9, wTNext: 21, wTFrame: 23, wTID: 24, wTNative: 25,
		wFBack: 29, wFCode: 30, wFInstr: 31, wFOwner: 33,
		wCOFile: 35, wCOName: 37, wCOTable: 38, wCOFirst: 39, wCOAdaptive: 43}
	words, ascii := 73, 70
	if minor == 14 {
		at = map[int]int{wSym0: 5, wIThreads: 9, wTNext: 24, wTFrame: 26, wTID: 27, wTNative: 28,
			wFBack: 32, wFCode: 33, wFInstr: 34, wFOwner: 36,
			wCOFile: 40, wCOName: 42, wCOTable: 43, wCOFirst: 44, wCOAdaptive: 48}
		words, ascii = 95, 80
	}
	data, ok := dataAt(f, runtime, words*8)
	if !ok || string(data[:8]) != "xdebugpy" {
		return w, "no debug offsets in _PyRuntime"
	}
	word := func(i int) uint64 { return binary.LittleEndian.Uint64(data[i*8:]) }
	if v := int(word(1) >> 16 & 0xff); v != minor {
		return w, fmt.Sprintf("debug offsets of Python 3.%d", v)
	}
	for i, from := range at {
		if w[i] = word(from); w[i] > 1<<20 {
			return Words{}, "implausible debug offsets"
		}
	}
	w[wStrASCII] = word(ascii)
	w[wStrCompact] = w[wStrASCII] + 16
	w[wInstrMode] = instrPointer
	if word(2) != 0 {
		// A free-threaded build runs a copy of the bytecode per thread, so
		// the instruction pointer says nothing about the line.
		w[wInstrMode] = instrNone
	}
	return w, ""
}
