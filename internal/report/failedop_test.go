package report

import (
	"maps"
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestReportFailedOpWithoutName: a call that failed with a number the
// kernel has no name for (ret -524 ENOTSUPP, err empty) is a failure,
// not a change: it does not mark the file changed and its op carries
// the number, as a named failure carries its errno (task wx4). That
// holds for a call on a path and for one on an open descriptor, and a
// call that succeeded still marks its file changed.
func TestReportFailedOpWithoutName(t *testing.T) {
	tr := &trace{host: "h1"}
	tr.add(50, 50, schema.KindRename, schema.NoFD, -524, "", schema.Args{Path: ptr("/srv/a"),
		NewPath: ptr("/srv/b")}, nil).Err = ""
	tr.add(50, 50, schema.KindOpenat, schema.NoFD, -515, "", schema.Args{Path: ptr("/srv/c")}, nil).Err = ""
	tr.add(50, 50, schema.KindOpenat, 5, 5, "", schema.Args{Path: ptr("/srv/d"), Flags: ptr(uint32(0))}, nil)
	tr.add(50, 50, schema.KindFtruncate, 5, -524, "", schema.Args{}, nil).Err = ""
	tr.add(50, 50, schema.KindUnlink, schema.NoFD, 0, "", schema.Args{Path: ptr("/srv/e")}, nil)
	type file struct {
		ops     []string
		changed bool
	}
	want := map[string]file{
		"/srv/a": {ops: []string{"rename -> /srv/b (-524)"}},
		"/srv/b": {ops: []string{"renamed from /srv/a (-524)"}},
		"/srv/c": {ops: []string{"open (-515)"}},
		"/srv/d": {ops: []string{"ftruncate (-524)"}},
		"/srv/e": {ops: []string{"unlink"}, changed: true},
	}
	got := map[string]file{}
	for _, p := range collect(tr, 0).procs {
		for _, f := range p.files {
			got[f.Path] = file{ops: f.Ops, changed: f.changed}
		}
	}
	same := func(a, b file) bool { return a.changed == b.changed && slices.Equal(a.ops, b.ops) }
	if !maps.EqualFunc(got, want, same) {
		t.Errorf("files %+v; want %+v", got, want)
	}
}
