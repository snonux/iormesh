//go:build linux

package query

import (
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/schema"
)

// TestErrnoTableMatchesTracer: the controller's errno table (it builds
// for darwin too, whose numbers differ) names every number exactly as
// the tracer's unix.ErrnoName does (internal/correlate), so -errno N
// selects the events the tracer recorded for errno N. x/sys names no
// number the tracer names itself (the restart codes, schema.RestartName),
// so the two sources never disagree.
func TestErrnoTableMatchesTracer(t *testing.T) {
	for n := 1; n < 4096; n++ {
		want := unix.ErrnoName(syscall.Errno(n))
		var got string
		if n < len(linuxErrnos) {
			got = linuxErrnos[n]
		}
		if r := schema.RestartName(int64(n)); r != "" && want != "" {
			t.Errorf("errno %d: restart code %q, and unix.ErrnoName %q", n, r, want)
		}
		if got != want {
			t.Errorf("errno %d: table %q, unix.ErrnoName %q", n, got, want)
		}
	}
}
