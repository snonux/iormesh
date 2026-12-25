package bpf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/langs"
)

// The code behind a syscall enter (internal/c/codestack.c, decision #91):
// one program behind the enter dispatcher, which tail-calls the walker of
// the executable's kind.
const (
	codeStackProg  = "handle_code_stack"
	codeProgsMap   = "code_stack_progs"
	langExeMap     = "lang_exe_map"
	codeSkipMap    = "code_stack_skip"
	langExeKeySize = 16
)

// codeWalkers are the walkers by their slot in code_stack_progs.
var codeWalkers = map[uint32]string{
	langs.KindCopy:     "handle_code_copy",
	langs.KindFramePtr: "handle_code_frameptr",
	langs.KindPython:   "handle_code_python",
	langs.KindRuby:     "handle_code_ruby",
	langs.KindBash:     "handle_code_bash",
}

// codeMaps are the maps only a session with native stacks uses.
var codeMaps = []string{stackMapName, langExeMap, "lang_base_map", "lang_seen_map"}

// dropCodeStacks keeps the walkers of a session without native stacks out
// of the kernel and shrinks their maps to one entry.
func (t *Tracer) dropCodeStacks() error {
	progs := []string{codeStackProg}
	for _, name := range codeWalkers {
		progs = append(progs, name)
	}
	for _, name := range progs {
		prog, err := t.module.GetProgram(name)
		if err != nil {
			return fmt.Errorf("program %s: %w", name, err)
		}
		if err := prog.SetAutoload(false); err != nil {
			return fmt.Errorf("no autoload for %s: %w", name, err)
		}
	}
	for _, name := range codeMaps {
		m, err := t.module.GetMap(name)
		if err != nil {
			return fmt.Errorf("get %s: %w", name, err)
		}
		if err := m.SetMaxEntries(1); err != nil {
			return fmt.Errorf("shrink %s: %w", name, err)
		}
	}
	return nil
}

// attachCodeStacks fills the walkers' slots and attaches their program.
// Call it after attachDispatchers: programs on one tracepoint run in the
// order they were attached, and this one reads the note the dispatched
// handler leaves.
func (t *Tracer) attachCodeStacks() error {
	if !t.codeStacks || t.slots == 0 {
		return nil
	}
	slots, err := t.module.GetMap(codeProgsMap)
	if err != nil {
		return fmt.Errorf("get %s: %w", codeProgsMap, err)
	}
	for kind, name := range codeWalkers {
		prog, err := t.module.GetProgram(name)
		if err != nil {
			return fmt.Errorf("program %s: %w", name, err)
		}
		fd := uint32(prog.FileDescriptor())
		if err := slots.Update(unsafe.Pointer(&kind), unsafe.Pointer(&fd)); err != nil {
			return fmt.Errorf("fill %s with %s: %w", codeProgsMap, name, err)
		}
	}
	prog, err := t.module.GetProgram(codeStackProg)
	if err != nil {
		return fmt.Errorf("program %s: %w", codeStackProg, err)
	}
	// Not noted for Losses.Missed: a skipped run costs a stack, no record.
	l, err := prog.AttachTracepoint(rawSyscalls, "sys_enter")
	if err != nil {
		return fmt.Errorf("attach %s: %w", codeStackProg, err)
	}
	t.links = append(t.links, l)
	return nil
}

// SetLang tells the kernel side how to read the code stack of processes
// running the executable with inode ino on device dev, the kernel's own
// numbers (types.LangExeEvent).
func (t *Tracer) SetLang(ino, dev uint64, w langs.Words) error {
	m, key, err := t.langEntry(ino, dev)
	if err != nil {
		return err
	}
	value := make([]byte, 0, 8*len(w))
	for _, v := range w {
		value = binary.LittleEndian.AppendUint64(value, v)
	}
	if err := m.Update(unsafe.Pointer(&key[0]), unsafe.Pointer(&value[0])); err != nil {
		return fmt.Errorf("describe executable %d:%d: %w", dev, ino, err)
	}
	return nil
}

// ForgetLang drops an executable's entry, so the kernel side asks again.
func (t *Tracer) ForgetLang(ino, dev uint64) error {
	m, key, err := t.langEntry(ino, dev)
	if err != nil {
		return err
	}
	if err := m.DeleteKey(unsafe.Pointer(&key[0])); err != nil && !errors.Is(err, syscall.ENOENT) {
		return fmt.Errorf("forget executable %d:%d: %w", dev, ino, err)
	}
	return nil
}

func (t *Tracer) langEntry(ino, dev uint64) (*bpf.BPFMap, []byte, error) {
	if t.closed() {
		return nil, nil, errClosed
	}
	m, err := t.module.GetMap(langExeMap)
	if err != nil {
		return nil, nil, fmt.Errorf("get %s: %w", langExeMap, err)
	}
	key := binary.LittleEndian.AppendUint64(make([]byte, 0, langExeKeySize), ino)
	return m, binary.LittleEndian.AppendUint64(key, dev), nil
}

// StackSkips is how many syscalls got no stack because the ring buffer was
// filling up (codestack.c, iormesh_copy_room).
func (t *Tracer) StackSkips() (uint64, error) {
	if t.closed() || !t.codeStacks {
		return 0, nil
	}
	m, err := t.module.GetMap(codeSkipMap)
	if err != nil {
		return 0, fmt.Errorf("get %s: %w", codeSkipMap, err)
	}
	zero := uint32(0)
	raw, err := m.GetValue(unsafe.Pointer(&zero))
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", codeSkipMap, err)
	}
	var n uint64
	for ; len(raw) >= 8; raw = raw[8:] {
		n += binary.LittleEndian.Uint64(raw)
	}
	return n, nil
}
