package report

import (
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestReportFailedOpWithoutName: a call that failed with a number the
// kernel has no name for (ret -524 ENOTSUPP, err empty) is a failure,
// not a change: it does not mark the file changed and its op carries
// the number, as a named failure carries its errno (task wx4).
func TestReportFailedOpWithoutName(t *testing.T) {
	tr := &trace{host: "h1"}
	tr.add(50, 50, schema.KindRename, schema.NoFD, -524, "", schema.Args{Path: ptr("/srv/a"),
		NewPath: ptr("/srv/b")}, nil).Err = ""
	tr.add(50, 50, schema.KindOpenat, schema.NoFD, -515, "", schema.Args{Path: ptr("/srv/c")}, nil).Err = ""
	c := collect(tr, 0)
	want := map[string][]string{
		"/srv/a": {"rename -> /srv/b (-524)"},
		"/srv/b": {"renamed from /srv/a (-524)"},
		"/srv/c": {"open (-515)"},
	}
	for _, p := range c.procs {
		for _, f := range p.files {
			if f.changed {
				t.Errorf("%s marked changed by a failed op %q", f.Path, f.Ops)
			}
			if !slices.Equal(f.Ops, want[f.Path]) {
				t.Errorf("%s ops %q; want %q", f.Path, f.Ops, want[f.Path])
			}
		}
	}
}
