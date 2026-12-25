package stacks

import (
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// codeTexts runs records of one process through a table and returns each
// written stack's language and frames, and the ids handed out.
func codeTexts(t *testing.T, recs ...any) (langs []string, frames [][]string, ids []uint32) {
	t.Helper()
	var written []schema.Stack
	tab := testTable(nil, "/nonexistent", func(s schema.Stack) error { written = append(written, s); return nil })
	for _, rec := range recs {
		id, ok, err := tab.CodeID(rec, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			ids = append(ids, id)
		}
	}
	if err := tab.Close(); err != nil {
		t.Fatal(err)
	}
	for _, s := range written {
		if err := s.Validate(); err != nil {
			t.Error(err)
		}
		var texts []string
		for _, c := range s.Code {
			text := c.String()
			if c.Runtime {
				text += "*"
			}
			texts = append(texts, text)
		}
		langs, frames = append(langs, s.Lang), append(frames, texts)
	}
	return langs, frames, ids
}

func codeEvent(id uint64, name, file string, first int32, table int) *types.LangCodeEvent {
	ev := &types.LangCodeEvent{Pid: 7, Tid: 7, Id: id, Image: 9, FirstLine: first, TableLen: uint32(table),
		NameKind: 1, NameLen: uint32(len(name)), FileKind: 1, FileLen: uint32(len(file))}
	copy(ev.Name[:], name)
	copy(ev.File[:], file)
	return ev
}

func stackEvent(lang, minor uint32, frames ...[2]uint64) *types.LangStackEvent {
	ev := &types.LangStackEvent{Pid: 7, Tid: 7, Lang: lang, Minor: minor, Nr: uint32(len(frames)), Image: 9, Ip: 0x1000}
	for i, f := range frames {
		ev.Id[i], ev.Pos[i] = f[0], int32(f[1])
	}
	return ev
}

// TestPythonStack: frames are named from the code objects described before
// them, their lines from the line table in parts, and an object whose
// description was lost is "?". The same stack keeps its id.
func TestPythonStack(t *testing.T) {
	// 3.10: 10 bytes of code on the line after the first, then 10 two on.
	table := &types.LangTableEvent{Pid: 7, Tid: 7, Id: 1, Image: 9, Offset: 0, Len: 4}
	copy(table.Table[:], []byte{10, 1, 10, 2})
	st := stackEvent(langs.KindPython, 10, [2]uint64{2, 0}, [2]uint64{1, 12}, [2]uint64{3, 0})
	lang, frames, ids := codeTexts(t,
		codeEvent(2, "dump", "/usr/lib/python3.10/json/__init__.py", 100, 0),
		codeEvent(1, "Store.save", "/srv/shop/store.py", 7, 4), table, st, st)
	if want := []string{"dump(__init__.py)*", "Store.save(store.py:10)", "?()"}; len(frames) != 1 ||
		!slices.Equal(frames[0], want) || lang[0] != langs.Python {
		t.Errorf("%v %v, want python %v", lang, frames, want)
	}
	if len(ids) != 2 || ids[0] != ids[1] {
		t.Errorf("ids %v of one stack twice", ids)
	}
}

// TestPythonText: str objects of 1, 2 and 4 bytes a character, and a name
// longer than the record keeps its end.
func TestPythonText(t *testing.T) {
	if got := text([]byte{0xe9, 'a'}, 1, 2); got != "éa" {
		t.Errorf("latin-1: %q", got)
	}
	if got := text([]byte{0x42, 0x04, 'a', 0}, 2, 2); got != "тa" {
		t.Errorf("2 bytes: %q", got)
	}
	if got := text([]byte{0x00, 0xf6, 0x01, 0}, 4, 1); got != "😀" {
		t.Errorf("4 bytes: %q", got)
	}
}

// TestRubyStack: a position is the line; the frame below <main> that never
// ran a line is left out.
func TestRubyStack(t *testing.T) {
	lang, frames, _ := codeTexts(t,
		codeEvent(1, "save", "/srv/shop/store.rb", 0, 0), codeEvent(2, "<main>", "/srv/shop/app.rb", 0, 0),
		codeEvent(3, "loop", "<internal:kernel>", 0, 0),
		stackEvent(langs.KindRuby, 3, [2]uint64{1, 6}, [2]uint64{3, 187}, [2]uint64{2, 19}, [2]uint64{2, 0}))
	want := []string{"save(store.rb:6)", "loop(<internal:kernel>:187)*", "<main>(app.rb:19)"}
	if len(frames) != 1 || !slices.Equal(frames[0], want) || lang[0] != langs.Ruby {
		t.Errorf("%v %v, want ruby %v", lang, frames, want)
	}
}

// TestBashStack: a frame's line is where it is now, its caller's is where
// it called from; a shell outside any function or file is named by $0.
func TestBashStack(t *testing.T) {
	ev := &types.BashStackEvent{Pid: 7, Tid: 7, Nr: 3, Line: 4, Image: 9, Ip: 0x1000}
	for i, f := range []struct{ name, line string }{{"save", "9"}, {"handle", "13"}, {"main", "0"}} {
		copy(ev.Func[i*types.IORMESH_BASH_FUNC:], f.name)
		copy(ev.File[i*types.IORMESH_BASH_FILE:], "/srv/backup.sh")
		copy(ev.Lineno[i*types.IORMESH_BASH_LINE:], f.line)
	}
	inline := &types.BashStackEvent{Pid: 7, Tid: 7, Line: 1, Image: 9, Ip: 0x1000}
	copy(inline.Script[:], "bash")
	lang, frames, _ := codeTexts(t, ev, inline)
	want := []string{"save(backup.sh:4)", "handle(backup.sh:9)", "main(backup.sh:13)"}
	if len(frames) != 2 || !slices.Equal(frames[0], want) || lang[0] != langs.Bash {
		t.Fatalf("%v %v, want bash %v", lang, frames, want)
	}
	if !slices.Equal(frames[1], []string{"main(bash:1)"}) {
		t.Errorf("bash -c: %v", frames[1])
	}
}

// TestRuntimeCode: which code counts as the language's own.
func TestRuntimeCode(t *testing.T) {
	for _, c := range []struct {
		lang, name, mod string
		want            bool
	}{
		{langs.Go, "os.(*File).Write", "shop", true},
		{langs.Go, "internal/poll.(*FD).Write", "shop", true},
		{langs.Go, "main.main", "shop", false},
		{langs.Go, "example.org/shop/store.(*DB).Save", "shop", false},
		{langs.Go, "golang.org/x/sys/unix.Write", "shop", false},
		{langs.Rust, "<std::fs::File as std::io::Write>::write", "shop", true},
		{langs.Rust, "<&std::fs::File as std::io::Write>::write", "shop", true},
		{langs.Rust, "<u32 as core::fmt::Display>::fmt", "shop", true},
		{langs.Rust, "<shop::Order as core::fmt::Display>::fmt", "shop", false},
		{langs.Rust, "shop::store::save", "shop", false},
		{langs.CPP, "std::ostream::flush", "shop", true},
		{langs.CPP, "shop::Store::save", "shop", false},
		{langs.C, "write", "libc.so.6", true},
		{langs.C, "PQsendQuery", "libpq.so.5", false},
	} {
		if got := nativeRuntime(c.lang, schema.CodeFrame{Function: c.name, Module: c.mod}); got != c.want {
			t.Errorf("%s %s in %s: runtime %v", c.lang, c.name, c.mod, got)
		}
	}
	for _, c := range []struct {
		lang, file string
		want       bool
	}{
		{langs.Python, "/usr/lib64/python3.9/json/encoder.py", true},
		{langs.Python, "/usr/lib/python3/dist-packages/requests/api.py", false},
		{langs.Python, "/srv/venv/lib/python3.12/site-packages/django/db/models.py", false},
		{langs.Python, "<frozen importlib._bootstrap>", true},
		{langs.Python, "/srv/app.py", false},
		{langs.Ruby, "/usr/share/ruby/net/http.rb", true},
		{langs.Ruby, "/opt/ruby/lib/ruby/3.2.0/json/common.rb", true},
		{langs.Ruby, "/opt/ruby/lib/ruby/gems/3.2.0/gems/rails-7.1/lib/rails.rb", false},
	} {
		if got := scriptRuntime(c.lang, c.file); got != c.want {
			t.Errorf("%s %s: runtime %v", c.lang, c.file, got)
		}
	}
}

// TestReadable: C++ and Rust names lose their mangling, parameters and type
// arguments, others stay.
func TestReadable(t *testing.T) {
	for in, want := range map[string]string{
		"_ZN4shop5Store10save_orderEi":                     "shop::Store::save_order",
		"_ZNKSt6vectorIiSaIiEE4sizeEv":                     "std::vector::size",
		"_RNvMCs1234_1rNtB2_5Store10save_order":            "<r::Store>::save_order",
		"_ZN4core3fmt5Write9write_fmt17h0123456789abcdefE": "core::fmt::Write::write_fmt",
		"main.(*store).save":                               "main.(*store).save", "handle_request": "handle_request",
	} {
		if got := readable(in); got != want {
			t.Errorf("readable(%s) = %s, want %s", in, got, want)
		}
	}
}

// kernelSide records what a table tells the kernel side.
type kernelSide struct {
	mu        sync.Mutex
	set       map[langs.Exe]uint64 // the kind of walk
	forgotten int
}

func (k *kernelSide) SetLang(exe langs.Exe, w langs.Words) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.set[exe] = w[0]
	return nil
}

func (k *kernelSide) ForgetLang(exe langs.Exe) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.set, exe)
	k.forgotten++
	return nil
}

// TestExecutablesAnswered: a question about a running program is answered,
// one whose process is gone is taken back so that the next process asks
// again, but not once the answer is known: a shell's children are often gone
// before their question arrives.
func TestExecutablesAnswered(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(self)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("no inode numbers")
	}
	exe := langs.Exe{Ino: st.Ino, Dev: 5, Size: uint64(st.Size)}
	side := &kernelSide{set: map[langs.Exe]uint64{}}
	tab := NewTable(Config{ProcRoot: "/proc", Write: func(schema.Stack) error { return nil }, To: side})
	ask := func(pid uint32) {
		if _, ok, err := tab.CodeID(&types.LangExeEvent{Pid: pid, Ino: exe.Ino, Dev: exe.Dev, Size: exe.Size}, 1); ok || err != nil {
			t.Fatalf("a question got a stack: %v %v", ok, err)
		}
	}
	const gone = 1<<31 - 1 // above any pid
	ask(gone)
	if side.forgotten != 1 {
		t.Errorf("the question of a process that is gone was not taken back")
	}
	ask(uint32(os.Getpid()))
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		side.mu.Lock()
		_, ok = side.set[exe]
		side.mu.Unlock()
		if ok {
			break
		}
	}
	ask(gone)
	if err := tab.Close(); err != nil {
		t.Fatal(err)
	}
	if kind, ok := side.set[exe]; !ok || kind != langs.KindFramePtr || side.forgotten != 1 {
		t.Errorf("a Go program is answered with %d %v, forgotten %d times", kind, ok, side.forgotten)
	}
}
