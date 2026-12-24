package report

import (
	"maps"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestSymlinkChangesTheLink (task pj5): a symlink call makes its
// new_path. Its path is only the text the link holds, which may name
// nothing, and never a file the call changed. So a failed call is an op
// of the link and changes nothing, a link whose text the trace does not
// know is listed too, and one whose name it does not know is no file's.
func TestSymlinkChangesTheLink(t *testing.T) {
	type file struct {
		ops     string
		changed bool
	}
	for _, kind := range []string{schema.KindSymlink, schema.KindSymlinkat} {
		t.Run(kind, func(t *testing.T) {
			tr := &trace{host: "h1"}
			call := func(ret int64, args schema.Args) { tr.add(60, 60, kind, schema.NoFD, ret, "", args, nil) }
			call(0, schema.Args{Path: ptr("../target"), NewPath: ptr("/srv/name")})
			call(-2, schema.Args{Path: ptr("../target"), NewPath: ptr("/none/name")})
			call(0, schema.Args{NewPath: ptr("/srv/textless")})
			call(0, schema.Args{Path: ptr("../target")})
			want := map[string]file{"/srv/name": {kind, true}, "/none/name": {kind + " (ENOENT)", false},
				"/srv/textless": {kind, true}}
			got := map[string]file{}
			for _, p := range collect(tr, 0).procs {
				for _, f := range p.files {
					got[f.Path] = file{strings.Join(f.Ops, ", "), f.changed}
				}
			}
			if !maps.Equal(got, want) {
				t.Errorf("files %v, want %v", got, want)
			}
		})
	}
}
