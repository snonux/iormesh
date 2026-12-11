package viewmodel

import (
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestDescribeFailedCall: a failed file call's label ends in its errno
// name, and in the negative number when the kernel's number has no
// name (ret -524 ENOTSUPP, err empty), as the report's file ops do
// (task yx4); a call that succeeded has neither.
func TestDescribeFailedCall(t *testing.T) {
	path := "/srv/a"
	for _, c := range []struct {
		ret  int64
		err  string
		want string
	}{
		{0, "", "unlink /srv/a"},
		{-2, "ENOENT", "unlink /srv/a (ENOENT)"},
		{-524, "", "unlink /srv/a (-524)"},
	} {
		ev := schema.Event{Event: schema.KindUnlink, Ret: c.ret, Err: c.err, Args: schema.Args{Path: &path}}
		_, base, label, ok := (&Recorder{}).describe(&ev)
		if !ok || base != c.want || label != c.want {
			t.Errorf("ret %d err %q: base %q label %q ok %v, want %q", c.ret, c.err, base, label, ok, c.want)
		}
	}
}
