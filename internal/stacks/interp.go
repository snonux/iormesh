package stacks

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"unicode/utf16"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// The interpreters' stacks (internal/c/codestack.c). A stack record names
// code objects by an id; each was described once, in a record before it.

// codeKey is one code object of a process image. Like a stack it belongs to
// the image: another process's object may have the same id.
type codeKey struct {
	img image
	id  uint64
}

// codeObject is a Python function or a Ruby method as the kernel side
// described it.
type codeObject struct {
	name, file string
	firstLine  int32
	table      []byte // Python's line table, filled by the records after
	have       int    // bytes of table received, in order
}

// maxTable is the most of a line table the kernel side sends.
const maxTable = types.IORMESH_LANG_TABLE * types.IORMESH_LANG_TABLES

// addCode keeps a described code object.
func (t *Table) addCode(r *types.LangCodeEvent, inc uint64) {
	o := &codeObject{firstLine: r.FirstLine,
		name: text(r.Name[:], r.NameKind, r.NameLen), file: text(r.File[:], r.FileKind, r.FileLen)}
	o.table = make([]byte, min(r.TableLen, maxTable))
	if t.codes[r.Pid] == nil {
		t.codes[r.Pid] = map[codeKey]*codeObject{}
	}
	t.codes[r.Pid][codeKey{image{r.Pid, inc, r.Image}, r.Id}] = o
}

// addTable adds a part to its code object's line table. A part missing
// before it leaves the rest unused: lines past the gap stay unknown.
func (t *Table) addTable(r *types.LangTableEvent, inc uint64) {
	o := t.codes[r.Pid][codeKey{image{r.Pid, inc, r.Image}, r.Id}]
	n := int(min(r.Len, uint32(len(r.Table))))
	if o != nil && int(r.Offset) == o.have && o.have+n <= len(o.table) {
		copy(o.table[o.have:], r.Table[:n])
		o.have += n
	}
}

// text decodes a string of n characters whose last bytes are in b: kind 0
// is UTF-8, else Python's fixed width in bytes. A cut one starts with "…".
func text(b []byte, kind, n uint32) string {
	size := uint64(n) * uint64(max(kind, 1))
	cut := ""
	if size > uint64(len(b)) {
		cut = "…"
	} else {
		b = b[:size]
	}
	switch kind {
	case 1:
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return cut + string(r)
	case 2:
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return cut + string(utf16.Decode(u))
	case 4:
		r := make([]rune, len(b)/4)
		for i := range r {
			r[i] = rune(binary.LittleEndian.Uint32(b[4*i:]))
		}
		return cut + string(r)
	}
	return cut + string(bytes.ToValidUTF8(b, []byte("\uFFFD")))
}

// langStack returns the id of a Python or Ruby stack.
func (t *Table) langStack(r *types.LangStackEvent, inc uint64) (uint32, bool, error) {
	img := image{r.Pid, inc, r.Image}
	n := min(int(r.Nr), len(r.Id))
	k := make([]byte, 0, 12*n+16)
	k = binary.LittleEndian.AppendUint64(append(k, 'L'), r.Ip)
	for i := range n {
		k = binary.LittleEndian.AppendUint64(k, r.Id[i])
		k = binary.LittleEndian.AppendUint32(k, uint32(r.Pos[i]))
	}
	return t.assignCode(key{img: img, frames: string(k)}, r.Ip, func() (string, []schema.CodeFrame) {
		lang := langs.Python
		if r.Lang == langs.KindRuby {
			lang = langs.Ruby
		}
		code := make([]schema.CodeFrame, 0, n)
		for i := range n {
			code = append(code, codeFrame(lang, int(r.Minor), t.codes[r.Pid][codeKey{img, r.Id[i]}], r.Pos[i]))
		}
		// Below a Ruby script's <main> is a frame of the same name that never
		// ran a line.
		if n := len(code) - 1; lang == langs.Ruby && n > 0 && code[n].Line == nil &&
			code[n].Function == code[n-1].Function && code[n].File == code[n-1].File {
			code = code[:n]
		}
		return lang, code
	})
}

// codeFrame is a frame in o at pos, Python's bytecode offset or Ruby's line.
// An object whose description was lost to a full ring is "?".
func codeFrame(lang string, minor int, o *codeObject, pos int32) schema.CodeFrame {
	if o == nil || o.name == "" {
		return schema.CodeFrame{Function: "?"}
	}
	f := schema.CodeFrame{Function: o.name, File: o.file, Runtime: scriptRuntime(lang, o.file)}
	line := pos
	if lang == langs.Python {
		line = pythonLine(minor, o.table[:o.have], o.firstLine, pos)
	}
	return withLine(f, line)
}

func withLine(f schema.CodeFrame, line int32) schema.CodeFrame {
	if line > 0 {
		v := uint32(line)
		f.Line = &v
	}
	return f
}

// bashStack returns the id of a Bash call stack.
func (t *Table) bashStack(r *types.BashStackEvent, inc uint64) (uint32, bool, error) {
	n := min(int(r.Nr), types.IORMESH_BASH_FRAMES)
	k := binary.LittleEndian.AppendUint64([]byte{'B'}, r.Ip)
	k = binary.LittleEndian.AppendUint32(k, uint32(r.Line))
	var code []schema.CodeFrame
	line := r.Line
	for i := range n {
		f := withLine(schema.CodeFrame{
			Function: slot(r.Func[:], i, types.IORMESH_BASH_FUNC),
			File:     slot(r.File[:], i, types.IORMESH_BASH_FILE)}, line)
		if f.Function == "" {
			f.Function = "?"
		}
		code = append(code, f)
		at, _ := strconv.ParseInt(slot(r.Lineno[:], i, types.IORMESH_BASH_LINE), 10, 32)
		line = int32(at)
		k = fmt.Appendf(k, "%s\x00%s\x00%d\x00", f.Function, f.File, line)
	}
	if n == 0 {
		// bash -c and an interactive shell have no frames: $0 names them.
		f := withLine(schema.CodeFrame{Function: "main", File: slot(r.Script[:], 0, len(r.Script))}, r.Line)
		code = append(code, f)
		k = append(k, f.File...)
	}
	return t.assignCode(key{img: image{r.Pid, inc, r.Image}, frames: string(k)}, r.Ip,
		func() (string, []schema.CodeFrame) { return langs.Bash, code })
}

// slot is the NUL-terminated string in slot i of size bytes.
func slot(b []byte, i, size int) string {
	b = b[i*size : (i+1)*size]
	if end := bytes.IndexByte(b, 0); end >= 0 {
		b = b[:end]
	}
	return string(bytes.ToValidUTF8(b, []byte("\uFFFD")))
}
