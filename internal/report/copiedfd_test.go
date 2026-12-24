package report

import (
	"maps"
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// fdTrace is a trace of one process's calls on its fds, each event
// naming its fd instance by the generation the correlator gives it.
type fdTrace struct{ trace }

func newFDTrace() *fdTrace { return &fdTrace{trace{host: "h1"}} }

// call appends a call on instance gen of fd, one boot tick after the last.
func (tr *fdTrace) call(kind string, fd int32, gen uint32, ret int64, args schema.Args) *schema.Event {
	ev := tr.add(70, 70, kind, fd, ret, "", args, nil)
	ev.FDGen, ev.BootNS = gen, tr.seq
	if !isFileRead(kind) && !isFileWrite(kind) {
		ev.Bytes = 0 // a copy returns a number, not bytes
	}
	return ev
}

func (tr *fdTrace) open(path string, fd int32, gen uint32) {
	tr.call(schema.KindOpenat, fd, gen, int64(fd), schema.Args{Path: ptr(path), Flags: ptr(uint32(0))})
}

// fileBytes is what the process read from and wrote to each file.
func (tr *fdTrace) fileBytes() map[string][2]uint64 {
	out := map[string][2]uint64{}
	for _, f := range Build(collect(&tr.trace, 0), Input{}).Processes[0].Files {
		out[f.Path] = [2]uint64{f.ReadBytes, f.WriteBytes}
	}
	return out
}

// TestCopiedFDCountsOnItsFile (task oj5): each form of copy makes the
// number it returned another instance of the old fd's file, whose bytes
// count there also once the old fd is closed. A copy that failed and an
// fcntl that returns no fd make none.
func TestCopiedFDCountsOnItsFile(t *testing.T) {
	cmd := func(n uint32) schema.Args { return schema.Args{Cmd: &n} }
	for _, tc := range []struct {
		name, kind string
		args       schema.Args
		ret        int64
		want       uint64
	}{
		{"dup", schema.KindDup, schema.Args{}, 6, 123},
		{"dup2", schema.KindDup2, schema.Args{}, 6, 123},
		{"dup3", schema.KindDup3, schema.Args{Flags: ptr(uint32(0))}, 6, 123},
		{"F_DUPFD", schema.KindFcntl, cmd(0), 6, 123},
		{"F_DUPFD_CLOEXEC", schema.KindFcntl, cmd(1030), 6, 123},
		{"failed dup2", schema.KindDup2, schema.Args{}, -9, 0},
		{"F_GETFL", schema.KindFcntl, cmd(3), 6, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newFDTrace()
			tr.open("/srv/data", 5, 1)
			tr.call(tc.kind, 5, 1, tc.ret, tc.args)
			tr.call(schema.KindClose, 5, 1, 0, schema.Args{})
			tr.call(schema.KindRead, 6, 1, 123, schema.Args{})
			if got := tr.fileBytes()["/srv/data"][0]; got != tc.want {
				t.Errorf("/srv/data: read %d bytes, want %d", got, tc.want)
			}
		})
	}
}

// TestCopiedFDIsItsOwnInstance (task oj5): a copy names its file until
// its own close, or until another call puts something else on its
// number; the instance a dup2 replaced keeps its late bytes.
func TestCopiedFDIsItsOwnInstance(t *testing.T) {
	tr, none := newFDTrace(), schema.Args{}
	tr.open("/srv/data", 5, 1)
	tr.call(schema.KindDup, 5, 1, 6, none)
	tr.call(schema.KindRead, 6, 1, 100, none)
	tr.call(schema.KindDup2, 5, 1, 5, none) // onto itself: no copy
	tr.call(schema.KindRead, 5, 1, 10, none)
	tr.call(schema.KindClose, 6, 1, 0, none)
	tr.call(schema.KindRead, 6, 2, 999, none) // the number reused by an untraced call
	tr.open("/srv/other", 6, 3)
	tr.call(schema.KindRead, 6, 3, 7, none)
	tr.call(schema.KindDup2, 5, 1, 6, none) // closes /srv/other's fd
	tr.call(schema.KindRead, 6, 3, 5, none) // another thread's folded reads of it, sent late
	tr.call(schema.KindRead, 6, 4, 20, none)
	tr.call(schema.KindDup, 6, 4, 8, none) // a copy of the copy
	tr.call(schema.KindClose, 6, 4, 0, none)
	tr.call(schema.KindWrite, 8, 1, 3, none)
	tr.call(schema.KindDup, 5, 1, 9, none)
	tr.call(schema.KindDup2, 3, 0, 9, none) // fd 3 predates the trace: no known file
	tr.call(schema.KindRead, 9, 2, 999, none)
	want := map[string][2]uint64{"/srv/data": {130, 3}, "/srv/other": {12, 0}}
	if got := tr.fileBytes(); !maps.Equal(got, want) {
		t.Errorf("bytes read and written %v, want %v", got, want)
	}
}

// TestOtherInstanceIsNoCopy (task oj5): a dup does not say its copy's
// generation (3 here: the process inherited the count at its fork), so
// the copy's next event does. An event of another instance of the number
// must not: the last state of the socket closed there before, a folded
// read begun before the copy, or what an exec'd program puts on the
// number of a close-on-exec copy.
func TestOtherInstanceIsNoCopy(t *testing.T) {
	tr, none := newFDTrace(), schema.Args{}
	tr.open("/srv/data", 5, 1)
	tr.call(schema.KindDup, 5, 1, 6, none)
	tr.call(schema.KindTCPState, 6, 2, 0, schema.Args{SockState: ptr("CLOSE")}).ConnID = "c1"
	tr.call(schema.KindRead, 6, 1, 999, none).BootNS = 1
	tr.call(schema.KindRead, 6, 3, 100, none)
	tr.call(schema.KindDup3, 5, 1, 7, schema.Args{Flags: ptr(uint32(0o2000000))})
	tr.call(schema.KindFcntl, 5, 1, 8, schema.Args{Cmd: ptr(uint32(1030))})
	tr.call(schema.KindDup2, 5, 1, 1, none)
	tr.call(schema.KindExec, schema.NoFD, 0, 0, schema.Args{Path: ptr("/bin/cat")})
	tr.call(schema.KindRead, 7, 2, 999, none)
	tr.call(schema.KindRead, 8, 2, 999, none)
	tr.call(schema.KindWrite, 1, 1, 8, none) // the exec kept this one
	want := map[string][2]uint64{"/srv/data": {100, 8}}
	if got := tr.fileBytes(); !maps.Equal(got, want) {
		t.Errorf("bytes read and written %v, want %v", got, want)
	}
}

// TestCopiedFDsReturnTheirBudget (tasks 2i4, oj5): a number a dup2 fills
// again and again holds one tracked entry, not one per copy; a copy that
// finds no room is one untracked event.
func TestCopiedFDsReturnTheirBudget(t *testing.T) {
	tr, none := newFDTrace(), schema.Args{}
	for gen := uint32(1); gen <= 100; gen++ { // a shell loop's "echo > out"
		tr.open("/srv/out", 3, gen)
		tr.call(schema.KindDup2, 3, gen, 1, none)
		tr.call(schema.KindClose, 3, gen, 0, none)
		tr.call(schema.KindWrite, 1, gen, 10, none)
	}
	c := collect(&tr.trace, 20)
	// Live: the process, its thread, the file and fd 1.
	if w := Build(c, Input{}).Processes[0].Files[0].WriteBytes; w != 1000 || c.tracked != 4 || c.untracked != 0 {
		t.Errorf("wrote %d bytes, %d entries tracked, %d events untracked; want 1000, 4, 0", w, c.tracked, c.untracked)
	}
	tr.events = tr.events[:2] // the open and its copy
	if c := collect(&tr.trace, 4); c.tracked != 4 || c.untracked != 1 {
		t.Errorf("at the cap: %d entries tracked, %d events untracked; want 4, 1", c.tracked, c.untracked)
	}
}

// TestChangeThroughDirfdIsThePaths (task oj5): a change of a path
// relative to a dirfd is that path's, not the directory's, whether the
// dirfd is an open's or a copy (rm -r and SecureDirectoryStream use a
// copy). Without a path, as for utimensat's NULL form on a file opened by
// a relative one, it is the fd's own file's.
func TestChangeThroughDirfdIsThePaths(t *testing.T) {
	tr, none := newFDTrace(), schema.Args{}
	tr.open("/srv", 5, 1)
	tr.call(schema.KindDup, 5, 1, 6, none)
	tr.call(schema.KindMkdirat, 5, 1, 0, schema.Args{Path: ptr("/srv/new")})
	tr.call(schema.KindUnlinkat, 6, 1, 0, schema.Args{Path: ptr("/srv/old")})
	tr.open("out", 7, 1)
	tr.call(schema.KindDup2, 7, 1, 0, none)
	tr.call(schema.KindUtimensat, 0, 1, 0, none)
	want := map[string][]string{"/srv": {}, "/srv/new": {"mkdirat"}, "/srv/old": {"unlinkat"}, "out": {"utimensat"}}
	got := map[string][]string{}
	for _, f := range Build(collect(&tr.trace, 0), Input{}).Processes[0].Files {
		got[f.Path] = f.Ops
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("ops %v, want %v", got, want)
	}
}
