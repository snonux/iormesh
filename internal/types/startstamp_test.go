package types

import (
	"encoding/binary"
	"testing"
)

// stampCase is one record with an exact process start (decision #47) and
// its decoder. The start is the last field: size is the record's, oldSize
// its size before it had the start, legacy that of an older record the
// decoder still takes (0: none). decode returns the start and recycles the
// record, or false if it refuses the bytes.
type stampCase struct {
	name                  string
	size, oldSize, legacy int
	decode                func(raw []byte) (uint64, bool)
}

func stampCases() []stampCase {
	return []stampCase{
		{"exec", 56, 48, 40, func(raw []byte) (uint64, bool) {
			ev := NewProcessExecEventFast(raw)
			if ev == nil {
				return 0, false
			}
			defer ev.Recycle()
			return ev.LeaderStart, true
		}},
		{"exit", 40, 32, 24, func(raw []byte) (uint64, bool) {
			ev := NewProcessExitEventFast(raw)
			if ev == nil {
				return 0, false
			}
			defer ev.Recycle()
			return ev.LeaderStart, true
		}},
		{"fork", 64, 56, 48, func(raw []byte) (uint64, bool) {
			ev := NewTaskNewtaskEventFast(raw)
			if ev == nil {
				return 0, false
			}
			defer ev.Recycle()
			return ev.CreatorStart, true
		}},
		{"TCP state", 128, 120, 0, func(raw []byte) (uint64, bool) {
			ev := NewTcpStateEvent(raw)
			if ev == nil {
				return 0, false
			}
			defer ev.Recycle()
			return ev.OwnerStart, true
		}},
		{"argv", 1320, 1312, 0, func(raw []byte) (uint64, bool) {
			ev := NewExecArgvEvent(raw)
			if ev == nil {
				return 0, false
			}
			defer ev.Recycle()
			return ev.LeaderStart, true
		}},
	}
}

// stampRaw is an n-byte record filled with 0xff, so that a start read at
// another offset is wrong, with start in the last 8 of its first size bytes.
func stampRaw(n, size int, start uint64) []byte {
	raw := make([]byte, n)
	for i := range raw {
		raw[i] = 0xff
	}
	binary.LittleEndian.PutUint64(raw[size-8:size], start)
	return raw
}

// TestStartStampDecoded: every decoder reads the start at its exact offset,
// from a record of exactly its size and from a longer one, and keeps all 64
// bits. A 0 stays 0 (unknown), also if the pooled value held a start before.
func TestStartStampDecoded(t *testing.T) {
	for _, c := range stampCases() {
		t.Run(c.name, func(t *testing.T) {
			for _, n := range []int{c.size, c.size + 1, c.size + 8} {
				for _, start := range []uint64{0x0123456789abcdef, 0} {
					if got, ok := c.decode(stampRaw(n, c.size, start)); !ok || got != start {
						t.Errorf("%d bytes: start %#x, decoded %v, want %#x", n, got, ok, start)
					}
				}
			}
		})
	}
}

// TestStartStampRecordSizes: a record cut anywhere in its start is refused,
// and so is one of the size it had before it carried the start: an object of
// that build never runs with this tracer, unless IORMESH_BPF_OBJECT names
// one. The older records that were taken before still are. Their start is 0,
// not the one that the pooled value held.
func TestStartStampRecordSizes(t *testing.T) {
	for _, c := range stampCases() {
		t.Run(c.name, func(t *testing.T) {
			for n := c.oldSize; n < c.size; n++ {
				if start, ok := c.decode(make([]byte, n)); ok {
					t.Errorf("%d bytes decoded with start %#x, want refused", n, start)
				}
			}
			if c.legacy == 0 {
				return
			}
			c.decode(stampRaw(c.size, c.size, 77)) // leaves its start in the pool
			if start, ok := c.decode(make([]byte, c.legacy)); !ok || start != 0 {
				t.Errorf("%d-byte record: start %d, decoded %v, want 0 (unknown)", c.legacy, start, ok)
			}
		})
	}
}
