package correlate

import (
	"fmt"
	"io"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// BenchmarkRenameManyOpen is one atomic file replacement (a rename onto a
// new name, then its unlink) while the traced process holds many other
// files open, as a database or a message broker does: the cost must not
// grow with the open files.
func BenchmarkRenameManyOpen(b *testing.B) {
	for _, open := range []int{10, 1000, 20000} {
		b.Run(fmt.Sprintf("open=%d", open), func(b *testing.B) {
			c := New(Config{Host: Host{ID: "h1", Project: "p"}, Sink: schema.NewNDJSONSink(io.Discard),
				ProcInfo: func(pid uint32) (string, uint64) { return "java", 1000 + uint64(pid) }})
			p := c.proc(100)
			for i := range open {
				fd := int32(10 + i)
				p.create(fd, false)
				p.setPath(fd, fmt.Sprintf("/var/lib/db/data/part-%d/segment.log", i))
			}
			b.ReportAllocs()
			for b.Loop() {
				c.renamed("/var/lib/db/meta/checkpoint.tmp", "/var/lib/db/meta/checkpoint")
				c.unlinked("/var/lib/db/meta/checkpoint.old")
			}
		})
	}
}
