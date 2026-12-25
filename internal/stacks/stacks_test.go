package stacks

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/schema"
)

func TestParseMapsLine(t *testing.T) {
	cases := map[string]struct {
		line string
		want mapping
		ok   bool
	}{
		"file": {"00400000-004ac000 r-xp 00001000 fd:01 1234   /usr/bin/x",
			mapping{start: 0x400000, end: 0x4ac000, pgoff: 0x1000, dev: "fd:01", inode: 1234, path: "/usr/bin/x"}, true},
		"path with spaces": {"7f00-7f10 r-xp 0 00:25 9 /opt/my app/lib.so",
			mapping{start: 0x7f00, end: 0x7f10, dev: "00:25", inode: 9, path: "/opt/my app/lib.so"}, true},
		"anonymous jit": {"7f00-7f10 rwxp 00000000 00:00 0 ",
			mapping{start: 0x7f00, end: 0x7f10, dev: "00:00"}, true},
		"pseudo":         {"7ffc-7ffd r-xp 0 00:00 0 [vdso]", mapping{start: 0x7ffc, end: 0x7ffd, dev: "00:00", path: "[vdso]"}, true},
		"not executable": {"00400000-004ac000 r--p 0 fd:01 1234 /usr/bin/x", mapping{}, false},
		"malformed":      {"zz-004ac000 r-xp 0 fd:01 1234 /usr/bin/x", mapping{}, false},
		"short":          {"00400000-004ac000 r-xp", mapping{}, false},
	}
	for name, c := range cases {
		got, ok := parseMapsLine(c.line)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v %v", name, got, ok, c.want, c.ok)
		}
	}
}

func TestMappingIsFile(t *testing.T) {
	for path, want := range map[string]bool{"/usr/lib/libc.so.6": true, "": false, "[vdso]": false,
		"/tmp/gone (deleted)": false} {
		if got := (mapping{inode: 1, path: path}).isFile(); got != want {
			t.Errorf("%q: isFile %v, want %v", path, got, want)
		}
	}
}

func TestNoteBuildID(t *testing.T) {
	note := []byte{4, 0, 0, 0, 3, 0, 0, 0, 3, 0, 0, 0, 'G', 'N', 'U', 0, 0xab, 0xcd, 0xef, 0}
	other := []byte{4, 0, 0, 0, 4, 0, 0, 0, 1, 0, 0, 0, 'G', 'o', 0, 0, 1, 2, 3, 4}
	if got := noteBuildID(append(other, note...), binary.LittleEndian); got != "abcdef" {
		t.Errorf("build id %q, want abcdef", got)
	}
	if got := noteBuildID(note[:15], binary.LittleEndian); got != "" {
		t.Errorf("truncated note gave %q", got)
	}
}

// TestModuleSymbolize: an offset maps through its PT_LOAD segment to the
// innermost enclosing function; a sizeless symbol runs to the next one;
// past a sized symbol, or outside every segment, there is no name.
func TestModuleSymbolize(t *testing.T) {
	m := &module{
		loads: []elf.ProgHeader{{Off: 0x1000, Vaddr: 0x401000, Filesz: 0x1000}},
		syms: []symbol{{start: 0x401000, size: 0x100, name: "outer"},
			{start: 0x401200, size: 0, name: "asm"}, {start: 0x401800, size: 0x10, name: "tiny"}},
	}
	for off, want := range map[uint64]string{0x1010: "outer+0x10", 0x1150: "",
		0x1250: "asm+0x50", 0x1805: "tiny+0x5", 0x1900: "", 0x10: "", 0x2000: ""} {
		if got := m.symbolize(off); got != want {
			t.Errorf("symbolize(%#x) = %q, want %q", off, got, want)
		}
	}
}

// fakeProc builds a /proc tree for one process: a stat line with the
// incarnation inc (ns) and image tag, a maps file and map_files entries
// made by each setup function from its range name ("400000-4ac000").
func fakeProc(t *testing.T, pid uint32, inc, tag uint64, maps string,
	files map[string]func(path string) error) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, fmt.Sprint(pid))
	if err := os.MkdirAll(filepath.Join(dir, "map_files"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "stat"), fakeStat(pid, inc, tag))
	writeFile(t, filepath.Join(dir, "maps"), maps)
	for name, setup := range files {
		if err := setup(filepath.Join(dir, "map_files", name)); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fakeStat is a /proc/<pid>/stat line with start time inc (ns) and image
// tag (field 48, arg_start).
func fakeStat(pid uint32, inc, tag uint64) string {
	return fmt.Sprintf("%d (x) S 1%s %d%s %d%s\n", pid, strings.Repeat(" 0", 17), inc/10_000_000,
		strings.Repeat(" 0", 25), tag, strings.Repeat(" 0", 4))
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// selfMaps is a maps line mapping the running test binary at 0x400000.
func selfMaps(t *testing.T) (line, exe string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return "00400000-00500000 r-xp 00000000 00:25 1234 " + exe + "\n", exe
}

const (
	fakePid = 4242
	fakeInc = 7_000_000_000
	fakeTag = 0x7ffd1000
)

// TestSnapshotOpensThroughMapFiles: the module file is opened through
// /proc/<pid>/map_files, never by the maps path, parsed on the resolver
// and the frame gets module, offset and the binary's build id.
func TestSnapshotOpensThroughMapFiles(t *testing.T) {
	line, exe := selfMaps(t)
	root := fakeProc(t, fakePid, fakeInc, fakeTag, line, map[string]func(string) error{
		"400000-500000": func(p string) error { return os.Symlink(exe, p) }})
	c := newMapsCache(root)
	maps, files, _ := c.snapshot(image{fakePid, fakeInc, fakeTag}, []uint64{0x401000})
	if len(files) != 1 || maps[0].mod == "" {
		t.Fatalf("files %v, maps %+v: want the binary opened and keyed", files, maps)
	}
	f := newResolver().frames(maps, files, []uint64{0x401000})[0]
	if f.Module != exe || f.Offset == nil || *f.Offset != 0x1000 || f.BuildID == "" {
		t.Fatalf("frame %+v, want %s at offset 0x1000 with a build id", f, exe)
	}
}

// TestSnapshotRefusesNonRegularFiles: a FIFO where the mapped file should
// be neither blocks the correlator nor reaches the ELF parser; the frame
// keeps module and offset only.
func TestSnapshotRefusesNonRegularFiles(t *testing.T) {
	line, _ := selfMaps(t)
	root := fakeProc(t, fakePid, fakeInc, fakeTag, line, map[string]func(string) error{
		"400000-500000": func(p string) error { return unix.Mkfifo(p, 0o600) }})
	type result struct {
		maps  []mapping
		files map[string]*os.File
	}
	done := make(chan result, 1)
	go func() {
		m, f, _ := newMapsCache(root).snapshot(image{fakePid, fakeInc, fakeTag}, []uint64{0x401000})
		done <- result{m, f}
	}()
	select {
	case r := <-done:
		if len(r.files) != 0 || r.maps[0].mod != "" {
			t.Fatalf("a FIFO was kept as a module: %+v %v", r.maps, r.files)
		}
		f := newResolver().frames(r.maps, r.files, []uint64{0x401000})[0]
		if f.Offset == nil || f.BuildID != "" || f.Symbol != "" {
			t.Fatalf("frame %+v, want module and offset only", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot blocked on a FIFO")
	}
}

// TestSnapshotOnlyOfTheRecordsImage: maps are believed only while stat
// shows the record's incarnation and image tag — after an exec (another
// tag) or a pid reuse (another start) the frames stay bare addresses. Only
// a process that is gone makes such a stack an exited one: an exec'd image
// is not, nor a record without an image tag, which /proc is not asked
// about even when the process is gone (the last case).
func TestSnapshotOnlyOfTheRecordsImage(t *testing.T) {
	line, exe := selfMaps(t)
	root := fakeProc(t, fakePid, fakeInc, fakeTag, line, map[string]func(string) error{
		"400000-500000": func(p string) error { return os.Symlink(exe, p) }})
	for name, c := range map[string]struct {
		img        image
		wantExited bool
	}{
		"exec'd":       {image{fakePid, fakeInc, fakeTag + 0x1000}, false},
		"pid reused":   {image{fakePid, fakeInc + 10_000_000, fakeTag}, true},
		"no tag":       {image{fakePid, fakeInc, 0}, false},
		"gone":         {image{fakePid + 1, fakeInc, fakeTag}, true},
		"no tag, gone": {image{fakePid + 1, fakeInc, 0}, false},
	} {
		maps, files, exited := newMapsCache(root).snapshot(c.img, []uint64{0x401000})
		frames := newResolver().frames(maps, files, []uint64{0x401000})
		if maps != nil || files != nil || !reflect.DeepEqual(frames, []schema.StackFrame{{Addr: "0x401000"}}) {
			t.Errorf("%s: maps %+v, frames %+v; want a bare address", name, maps, frames)
		}
		if exited != c.wantExited {
			t.Errorf("%s: exited %v, want %v", name, exited, c.wantExited)
		}
	}
}

// TestRefusedReadKeepsModulesForLater: a read refused because the process
// exec'd while its maps were read hands nothing out — and must not count
// the files it opened as handed to the resolver, or the binary would never
// be symbolized again. The maps are a FIFO so the test can exec the
// process (rewrite stat) between the maps read and the second stat check.
func TestRefusedReadKeepsModulesForLater(t *testing.T) {
	line, exe := selfMaps(t)
	root := fakeProc(t, fakePid, fakeInc, fakeTag, line, map[string]func(string) error{
		"400000-500000": func(p string) error { return os.Symlink(exe, p) }})
	dir := filepath.Join(root, fmt.Sprint(fakePid))
	mapsPath, statPath := filepath.Join(dir, "maps"), filepath.Join(dir, "stat")
	execd := execDuringMapsRead(t, mapsPath, statPath, line, fakeStat(fakePid, fakeInc, fakeTag+0x1000))
	c := newMapsCache(root)
	if maps, files, exited := c.snapshot(image{fakePid, fakeInc, fakeTag}, []uint64{0x401000}); maps != nil || files != nil || exited {
		t.Fatalf("a read racing an exec was believed: %+v %v", maps, files)
	}
	if err := <-execd; err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(mapsPath); err != nil {
		t.Fatal(err)
	}
	writeFile(t, mapsPath, line)
	maps, files, _ := c.snapshot(image{fakePid, fakeInc, fakeTag + 0x1000}, []uint64{0x401000})
	if len(files) != 1 {
		t.Fatalf("new image: files %v, maps %+v; want the binary handed to the resolver", files, maps)
	}
	if f := newResolver().frames(maps, files, []uint64{0x401000})[0]; f.BuildID == "" {
		t.Fatalf("frame %+v, want a build id", f)
	}
	writeFile(t, statPath, fakeStat(fakePid, fakeInc, fakeTag+0x2000))
	if _, files, _ := c.snapshot(image{fakePid, fakeInc, fakeTag + 0x2000}, []uint64{0x401000}); len(files) != 0 {
		t.Fatalf("a handed-out module was handed out again: %v", files)
	}
}

// execDuringMapsRead turns mapsPath into a FIFO whose writer, once a
// reader opened it, writes maps, rewrites statPath to stat (the exec) and
// only then ends the read; the channel reports the writer's error.
func execDuringMapsRead(t *testing.T, mapsPath, statPath, maps, stat string) <-chan error {
	t.Helper()
	if err := os.Remove(mapsPath); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(mapsPath, 0o600); err != nil {
		t.Fatal(err)
	}
	execd := make(chan error, 1)
	go func() {
		w, err := os.OpenFile(mapsPath, os.O_WRONLY, 0)
		if err != nil {
			execd <- err
			return
		}
		_, err = w.WriteString(maps)
		err = errors.Join(err, os.WriteFile(statPath, []byte(stat), 0o644))
		execd <- errors.Join(err, w.Close())
	}()
	return execd
}

// TestExitedProcessIsCounted reproduces integrationtests' TestNativeStacks
// flake (task it4): the traced peer lives a few milliseconds, and a tracer
// starved of CPU reads its stacks after the process is gone, a zombie or
// reaped, or its pid reused. /proc then holds nothing to symbolize with:
// the frames stay bare addresses and the table counts the stack as exited.
// A process that merely exec'd is still alive and is not counted, and a
// live one is symbolized.
func TestExitedProcessIsCounted(t *testing.T) {
	line, exe := selfMaps(t)
	files := map[string]func(string) error{"400000-500000": func(p string) error { return os.Symlink(exe, p) }}
	// The record names fakeInc and fakeTag; stat shows what is left of
	// the process when the tracer looks.
	cases := []struct {
		name         string
		statInc, tag uint64 // stat's start time and arg_start
		reaped       bool   // no /proc/<pid> at all
		wantBare     bool
		wantExited   uint64
	}{
		{"alive", fakeInc, fakeTag, false, false, 0},
		{"reaped", fakeInc, fakeTag, true, true, 1},
		{"zombie: arg_start is 0 once the mm is gone", fakeInc, 0, false, true, 1},
		{"pid reused", fakeInc + 10_000_000, fakeTag, false, true, 1},
		{"exec'd", fakeInc, fakeTag + 0x1000, false, true, 0},
	}
	for _, c := range cases {
		root := fakeProc(t, fakePid, c.statInc, c.tag, line, files)
		if c.reaped {
			if err := os.RemoveAll(filepath.Join(root, fmt.Sprint(fakePid))); err != nil {
				t.Fatal(err)
			}
		}
		var written []schema.Stack
		tab := testTable(func(uint32) ([]uint64, error) { return []uint64{0x401000}, nil }, root,
			func(s schema.Stack) error { written = append(written, s); return nil })
		if _, ok, err := tab.ID(fakePid, fakeInc, 1, fakeTag); !ok || err != nil {
			t.Fatalf("%s: ID = %v, %v", c.name, ok, err)
		}
		if err := tab.Close(); err != nil {
			t.Fatal(err)
		}
		bare := len(written) == 1 && written[0].Frames[0].Module == ""
		if bare != c.wantBare || tab.Stats().Exited != c.wantExited {
			t.Errorf("%s: bare %v, exited %d; want bare %v, exited %d",
				c.name, bare, tab.Stats().Exited, c.wantBare, c.wantExited)
		}
	}
}

// noLangs is a kernel side that is told nothing.
type noLangs struct{}

func (noLangs) SetLang(_, _ uint64, _ langs.Words) error { return nil }
func (noLangs) ForgetLang(_, _ uint64) error             { return nil }

func testTable(lookup Lookup, root string, write func(schema.Stack) error) *Table {
	return NewTable(Config{Lookup: lookup, ProcRoot: root, Write: write, To: noLangs{}})
}

// exitedTable is a table over the fake /proc root whose kernel stacks are
// stacks[kid], collecting what it writes.
func exitedTable(root string, stacks map[uint32][]uint64) (*Table, *[]schema.Stack) {
	written := &[]schema.Stack{}
	return testTable(func(kid uint32) ([]uint64, error) { return stacks[kid], nil }, root,
		func(s schema.Stack) error { *written = append(*written, s); return nil }), written
}

// TestExitedCountsOnlyWhollyBareStacks (task ku4, it4's review): Exited
// means "no mappings, so every frame is a bare address". An image whose
// mappings were read while it lived keeps them: a later stack with an
// address they do not cover makes the tracer look again, and if the
// process is gone by then the stack is still symbolized from the old
// mappings and must not be counted. The same stack after an exec (the
// table forgot the image's mappings) and the exit of the new image has
// nothing left and is counted, under its pid.
func TestExitedCountsOnlyWhollyBareStacks(t *testing.T) {
	line, exe := selfMaps(t)
	stacks := map[uint32][]uint64{1: {0x401000}, 2: {0x401000, 0x900000}}
	for _, c := range []struct {
		name       string
		execd      bool // an exec (Forget) between the two stacks
		wantModule string
		wantExited uint64
	}{
		{"mappings read while alive", false, exe, 0},
		{"exec'd, then exited", true, "", 1},
	} {
		root := fakeProc(t, fakePid, fakeInc, fakeTag, line,
			map[string]func(string) error{"400000-500000": func(p string) error { return os.Symlink(exe, p) }})
		tab, written := exitedTable(root, stacks)
		if _, ok, err := tab.ID(fakePid, fakeInc, 1, fakeTag); !ok || err != nil {
			t.Fatalf("%s: first ID = %v, %v", c.name, ok, err)
		}
		if c.execd {
			tab.Forget(fakePid)
		}
		if err := os.RemoveAll(filepath.Join(root, fmt.Sprint(fakePid))); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := tab.ID(fakePid, fakeInc, 2, fakeTag); !ok || err != nil {
			t.Fatalf("%s: second ID = %v, %v", c.name, ok, err)
		}
		if err := tab.Close(); err != nil {
			t.Fatal(err)
		}
		if len(*written) != 2 {
			t.Fatalf("%s: %d stacks written, want 2", c.name, len(*written))
		}
		got := (*written)[1].Frames
		if got[0].Module != c.wantModule || got[1].Module != "" || tab.Stats().Exited != c.wantExited {
			t.Errorf("%s: modules %q and %q, exited %d; want %q and \"\", exited %d",
				c.name, got[0].Module, got[1].Module, tab.Stats().Exited, c.wantModule, c.wantExited)
		}
		pids, others := tab.ExitedByPID()
		var want []PIDCount
		if c.wantExited != 0 {
			want = []PIDCount{{PID: fakePid, Stacks: c.wantExited}}
		}
		if !reflect.DeepEqual(pids, want) || others != 0 {
			t.Errorf("%s: exited by pid %+v, others %d; want %+v, 0", c.name, pids, others, want)
		}
	}
}

// TestReapedDuringMapsReadIsCounted (task ku4): a process alive at the
// first look at its stat and reaped before its maps are opened leaves the
// stack as bare as one that was gone from the start, so it is counted
// too. The stat is a FIFO whose writer removes /proc/<pid> before it ends
// the read, so the maps are gone exactly between the two.
func TestReapedDuringMapsReadIsCounted(t *testing.T) {
	line, _ := selfMaps(t)
	root := fakeProc(t, fakePid, fakeInc, fakeTag, line, nil)
	dir := filepath.Join(root, fmt.Sprint(fakePid))
	statPath := filepath.Join(dir, "stat")
	if err := os.Remove(statPath); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(statPath, 0o600); err != nil {
		t.Fatal(err)
	}
	reaped := make(chan error, 1)
	go func() {
		w, err := os.OpenFile(statPath, os.O_WRONLY, 0)
		if err != nil {
			reaped <- err
			return
		}
		_, err = w.WriteString(fakeStat(fakePid, fakeInc, fakeTag))
		reaped <- errors.Join(err, os.RemoveAll(dir), w.Close())
	}()
	tab, written := exitedTable(root, map[uint32][]uint64{1: {0x401000}})
	if _, ok, err := tab.ID(fakePid, fakeInc, 1, fakeTag); !ok || err != nil {
		t.Fatalf("ID = %v, %v", ok, err)
	}
	if err := errors.Join(<-reaped, tab.Close()); err != nil {
		t.Fatal(err)
	}
	if len(*written) != 1 || (*written)[0].Frames[0].Module != "" || tab.Stats().Exited != 1 {
		t.Fatalf("written %+v, exited %d; want one bare stack, counted as exited", *written, tab.Stats().Exited)
	}
}

// TestExitedByPIDIsBounded: the summary names the first exitedPIDs
// processes whose stacks were read after their exit and lumps the rest,
// so a long session with many short-lived processes keeps a fixed list.
func TestExitedByPIDIsBounded(t *testing.T) {
	tab, _ := exitedTable(t.TempDir(), map[uint32][]uint64{1: {0x401000}, 2: {0x402000}})
	for pid := uint32(100); pid < 100+exitedPIDs+2; pid++ {
		for kid := int32(1); kid <= 2; kid++ {
			if _, ok, err := tab.ID(pid, fakeInc, kid, fakeTag); !ok || err != nil {
				t.Fatalf("ID = %v, %v", ok, err)
			}
		}
	}
	if err := tab.Close(); err != nil {
		t.Fatal(err)
	}
	pids, others := tab.ExitedByPID()
	if len(pids) != exitedPIDs || pids[0] != (PIDCount{PID: 100, Stacks: 2}) || others != 4 ||
		tab.Stats().Exited != 2*(exitedPIDs+2) {
		t.Fatalf("exited by pid %+v, others %d, exited %d", pids, others, tab.Stats().Exited)
	}
}

// TestUncoveredAddressesReadOnce: an address no mapping covers re-reads
// the maps once; later stacks with it alone do not, a new one does.
func TestUncoveredAddressesReadOnce(t *testing.T) {
	line, _ := selfMaps(t)
	root := fakeProc(t, fakePid, fakeInc, fakeTag, line, nil)
	c := newMapsCache(root)
	img := image{fakePid, fakeInc, fakeTag}
	c.snapshot(img, []uint64{0x401000, 0x900000}) // 0x900000: uncovered, remembered
	mapsPath := filepath.Join(root, fmt.Sprint(fakePid), "maps")
	writeFile(t, mapsPath, line+"00900000-00a00000 r-xp 00000000 00:00 0 \n")
	if maps, _, _ := c.snapshot(img, []uint64{0x900000}); len(maps) != 1 {
		t.Fatalf("a known miss re-read the maps: %+v", maps)
	}
	if maps, _, _ := c.snapshot(img, []uint64{0xa00000}); len(maps) != 2 {
		t.Fatalf("a new miss did not re-read the maps: %+v", maps)
	}
}

// TestSafeReadModuleSurvivesGarbage: non-ELF, truncated and corrupted ELF
// input yields no module and no panic.
func TestSafeReadModuleSurvivesGarbage(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 4096)
	f, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.ReadAt(head, 0)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	corrupt := append([]byte(nil), head...)
	for i := 0x20; i < 0x40; i++ { // section and program header offsets
		corrupt[i] = 0xff
	}
	for name, data := range map[string][]byte{"empty": nil, "text": []byte("#!/bin/sh\n"),
		"truncated": head[:100], "corrupt headers": corrupt} {
		if mod := safeReadModule(bytes.NewReader(data)); mod != nil && len(mod.syms) != 0 {
			t.Errorf("%s: parsed symbols out of garbage", name)
		}
	}
}

// FuzzSafeReadModule: no input panics the parser's caller, and whatever
// it yields symbolizes without panicking either.
func FuzzSafeReadModule(f *testing.F) {
	f.Add([]byte("\x7fELF\x02\x01\x01"))
	f.Add([]byte{})
	f.Fuzz(func(_ *testing.T, data []byte) {
		if mod := safeReadModule(bytes.NewReader(data)); mod != nil {
			_ = mod.symbolize(0x1000)
		}
	})
}

// TestTableIDs drives the id rules: one id per stack and image, a new
// image (another tag) or a forgotten process gets new ids, failed walks
// and unreadable stacks are counted by reason, stacks are written once in
// id order.
func TestTableIDs(t *testing.T) {
	var written []schema.Stack
	lookup := func(kid uint32) ([]uint64, error) {
		if kid == 99 {
			return nil, errors.New("gone")
		}
		return []uint64{0x1000 + uint64(kid)}, nil
	}
	tab := testTable(lookup, "/nonexistent", func(s schema.Stack) error { written = append(written, s); return nil })
	steps := []struct {
		pid  uint32
		kid  int32
		tag  uint64
		want uint32
	}{{7, 1, 1, 1}, {7, 1, 1, 1}, {8, 1, 1, 2}, {7, 2, 1, 3}, {7, 1, 2, 4}, {7, -14, 1, 0}, {7, -17, 1, 0}, {7, 99, 1, 0}}
	for _, s := range steps {
		id, ok, err := tab.ID(s.pid, 5, s.kid, s.tag)
		if err != nil || ok != (s.want != 0) || id != s.want {
			t.Fatalf("ID(%d, %d, tag %d) = %d %v %v, want %d", s.pid, s.kid, s.tag, id, ok, err, s.want)
		}
	}
	tab.Forget(7)
	if id, _, _ := tab.ID(7, 5, 1, 1); id != 5 {
		t.Fatalf("stack 1 after Forget got id %d, want a new one (5)", id)
	}
	if id, _, _ := tab.ID(8, 5, 1, 1); id != 2 {
		t.Fatalf("Forget(7) dropped pid 8's id: got %d, want 2", id)
	}
	if err := tab.Close(); err != nil {
		t.Fatal(err)
	}
	// Every stack is bare: there is no /proc/7 under /nonexistent, as for a
	// process that exited, so each counts as exited.
	want := Stats{Stacks: 5, Uncaptured: 3, Collisions: 1, Faults: 1, Other: 1, Exited: 5}
	if st := tab.Stats(); st != want || len(written) != 5 {
		t.Fatalf("stats %+v, %d written; want %+v, 5 written", st, len(written), want)
	}
	for i, s := range written {
		if s.StackID != uint32(i+1) || s.Frames[0].Addr == "" {
			t.Errorf("written[%d] = %+v", i, s)
		}
	}
}

// TestTableInlineIDs: a stack sent inline gets one id per distinct frames
// and image, never shares one with a stack map stack (even kernel id 0,
// whose frames could be the same), and is counted as inline; an empty one
// is uncaptured.
func TestTableInlineIDs(t *testing.T) {
	var written []schema.Stack
	lookup := func(kid uint32) ([]uint64, error) { return []uint64{0x10, 0x20}, nil }
	tab := testTable(lookup, "/nonexistent", func(s schema.Stack) error { written = append(written, s); return nil })
	ips := []uint64{0x10, 0x20}
	steps := []struct {
		ips  []uint64
		tag  uint64
		want uint32
	}{{ips, 1, 1}, {ips, 1, 1}, {[]uint64{0x10, 0x21}, 1, 2}, {ips, 2, 3}, {nil, 1, 0}}
	for _, s := range steps {
		id, ok, err := tab.InlineID(7, 5, s.ips, s.tag)
		if err != nil || ok != (s.want != 0) || id != s.want {
			t.Fatalf("InlineID(%#x, tag %d) = %d %v %v, want %d", s.ips, s.tag, id, ok, err, s.want)
		}
	}
	if id, _, _ := tab.ID(7, 5, 0, 1); id != 4 {
		t.Fatalf("stack map id 0 got trace id %d, want its own (4)", id)
	}
	if err := tab.Close(); err != nil {
		t.Fatal(err)
	}
	// No /proc/7 under /nonexistent: every stack counts as exited, as above.
	want := Stats{Stacks: 4, Inline: 3, Uncaptured: 1, Other: 1, Exited: 4}
	if st := tab.Stats(); st != want || len(written) != 4 {
		t.Fatalf("stats %+v, %d written; want %+v, 4 written", st, len(written), want)
	}
	if got := written[1].Frames[1].Addr; got != "0x21" {
		t.Fatalf("inline stack 2's outer frame %q, want 0x21", got)
	}
}

// TestTableWriteErrorEndsTrace: a failed write comes back from a later ID
// and from Close, so the trace ends instead of naming stacks it lacks.
func TestTableWriteErrorEndsTrace(t *testing.T) {
	boom := errors.New("disk full")
	tab := testTable(func(uint32) ([]uint64, error) { return []uint64{1}, nil }, "/nonexistent",
		func(schema.Stack) error { return boom })
	if _, _, err := tab.ID(1, 1, 1, 1); err != nil {
		t.Fatalf("first ID: %v", err)
	}
	if err := tab.Close(); !errors.Is(err, boom) {
		t.Fatalf("Close = %v, want %v", err, boom)
	}
	if _, _, err := tab.ID(1, 1, 2, 1); !errors.Is(err, boom) {
		t.Fatalf("ID after a failed write = %v, want %v", err, boom)
	}
}
