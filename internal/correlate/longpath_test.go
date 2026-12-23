package correlate

import (
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// longFixup is the exit's record of a whole path.
func longFixup(id types.TraceId, slot uint32, path string) *types.LongNameFixupEvent {
	ev := &types.LongNameFixupEvent{EventType: types.LONG_NAME_FIXUP_EVENT, TraceId: id, Tid: 11, Slot: slot}
	copy(ev.Filename[:], path)
	return ev
}

// cutPath fills field with path's head, as an enter record holds a path that
// does not fit it.
func cutPath(field []byte, path string) { copy(field[:len(field)-1], path) }

// TestLongPath: a path that did not fit its enter record is the exit's
// long record, never the head the enter holds; without that record the
// open's path is unknown, and it emits no event but still tracks its fd.
func TestLongPath(t *testing.T) {
	c, sink := newTest(t)
	f := feeder{t, c, 10, 11, new(uint64)}
	dir := "/" + strings.Repeat("d", 200) + "/" + strings.Repeat("e", 100)
	open := func(path string, fixed bool, fd int64) {
		ev := &types.OpenEvent{EventType: types.ENTER_OPEN_EVENT, TraceId: types.SYS_ENTER_OPENAT,
			Time: f.tick(), Pid: 10, Tid: 11, Dirfd: atFDCWD, FilenameStatus: types.PATH_READ_CUT}
		cutPath(ev.Filename[:], path)
		f.handle(ev)
		if fixed {
			f.handle(longFixup(types.SYS_ENTER_OPENAT, types.OPEN_NAME_FIXUP_SLOT_FIRST, path))
		}
		f.exit(types.SYS_EXIT_OPENAT, fd)
	}
	open(dir+"/a", true, 4)
	open(dir+"/b", true, 5)
	open(dir+"/c", false, 6)
	f.read(6, 1)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	opens := byKind(sink.events, schema.KindOpenat)
	if len(opens) != 2 || *opens[0].Args.Path != dir+"/a" || *opens[1].Args.Path != dir+"/b" {
		t.Fatalf("opens %+v; want the two whole paths", opens)
	}
	if reads := byKind(sink.events, schema.KindRead); c.NoPath() != 1 || len(reads) != 1 || reads[0].FDGen != 1 {
		t.Fatalf("unfixed long path: noPath %d, reads %+v; want 1 and a read on gen 1", c.NoPath(), reads)
	}
}

// TestLongRename: both paths of a rename may be too long; each has a record
// of its own, told apart by its slot.
func TestLongRename(t *testing.T) {
	c, sink := newTest(t)
	f := feeder{t, c, 10, 11, new(uint64)}
	from, to := "/"+strings.Repeat("a", 254)+"/old", "/"+strings.Repeat("a", 254)+"/new"
	ev := &types.NameEvent{EventType: types.ENTER_NAME_EVENT, TraceId: types.SYS_ENTER_RENAME,
		Time: f.tick(), Pid: 10, Tid: 11, Olddirfd: atFDCWD, Newdirfd: atFDCWD,
		OldnameStatus: types.PATH_READ_CUT, NewnameStatus: types.PATH_READ_CUT}
	cutPath(ev.Oldname[:], from)
	cutPath(ev.Newname[:], to)
	f.handle(ev)
	f.handle(longFixup(types.SYS_ENTER_RENAME, types.OPEN_NAME_FIXUP_SLOT_FIRST, from))
	f.handle(longFixup(types.SYS_ENTER_RENAME, types.OPEN_NAME_FIXUP_SLOT_SECOND, to))
	f.exit(types.SYS_EXIT_RENAME, 0)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	r := byKind(sink.events, schema.KindRename)
	if len(r) != 1 || r[0].Args.Path == nil || r[0].Args.NewPath == nil ||
		*r[0].Args.Path != from || *r[0].Args.NewPath != to {
		t.Fatalf("rename %+v; want both whole paths", r)
	}
}
