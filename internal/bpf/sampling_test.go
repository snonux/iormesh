package bpf

import (
	"encoding/binary"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/types"
)

// sampleSlotBytes is one struct iormesh_sample_slot (internal/c/maps.h).
func sampleSlotBytes(count, bytes, latency, first, last uint64, id types.TraceId) []byte {
	var raw []byte
	for _, v := range []uint64{count, bytes, latency, first, last, uint64(id)} {
		raw = binary.NativeEndian.AppendUint64(raw, v)
	}
	return raw
}

func sampleSumsBytes(slots ...[]byte) []byte {
	raw := make([]byte, 0, sampleSlots*sampleSlotSize)
	for _, s := range slots {
		raw = append(raw, s...)
	}
	return raw[:cap(raw)]
}

// TestParseSampleSums: each slot with calls is one record, marked as the
// sampling's; a start a flush took away falls back to the end.
func TestParseSampleSums(t *testing.T) {
	raw := sampleSumsBytes(sampleSlotBytes(7, 700, 70, 100, 900, types.SYS_ENTER_WRITE),
		sampleSlotBytes(0, 0, 0, 0, 900, types.SYS_ENTER_READ),
		sampleSlotBytes(1, 5, 2, 0, 800, types.SYS_ENTER_SENDTO))
	recs := parseSampleSums(42, 5, raw)
	if len(recs) != 2 {
		t.Fatalf("%d records, want 2: %+v", len(recs), recs)
	}
	want := types.RwAggregateEvent{EventType: types.RW_AGGREGATE_EVENT, TraceId: types.SYS_ENTER_WRITE,
		Time: 100, EndTime: 900, TotalBytes: 700, LatencyNs: 70, Pid: 42, Fd: 5, Count: 7,
		Reserved: types.SampleSummary}
	if *recs[0] != want {
		t.Errorf("got %+v, want %+v", *recs[0], want)
	}
	if recs[1].Time != 800 || recs[1].EndTime != 800 {
		t.Errorf("span %d to %d, want 800 to 800", recs[1].Time, recs[1].EndTime)
	}
	if got := parseSampleSums(1, 1, raw[8:]); got != nil {
		t.Errorf("a short value parsed: %+v", got)
	}
}

func TestSampleDue(t *testing.T) {
	raw := sampleSumsBytes(sampleSlotBytes(0, 0, 0, 1, 1, types.SYS_ENTER_READ),
		sampleSlotBytes(3, 0, 0, 1000, 2000, types.SYS_ENTER_WRITE))
	if sampleDue(raw, 500, 1499) {
		t.Error("due before its age, or for a slot without calls")
	}
	if !sampleDue(raw, 500, 1500) {
		t.Error("not due at its age")
	}
}

// TestSampleControlBytes pins struct iormesh_sample_ctl (internal/c/maps.h).
func TestSampleControlBytes(t *testing.T) {
	raw := SampleControl{NetThreshold: 11, FileThreshold: SampleAll, KeepErrors: true, KeepSlow: time.Second,
		HasPorts: true, WallOffset: 77}.bytes()
	u32 := func(off int) uint32 { return binary.NativeEndian.Uint32(raw[off:]) }
	u64 := func(off int) uint64 { return binary.NativeEndian.Uint64(raw[off:]) }
	if len(raw) != 40 || u32(0) != 11 || u32(4) != 0xffffffff || u32(8) != 3 || u32(12) != 0 ||
		u64(16) != 1e9 || u64(24) != 77 || u64(32) != SampleBrakeBytes {
		t.Errorf("control bytes % x", raw)
	}
	if got := (SampleControl{}).bytes(); binary.NativeEndian.Uint32(got[8:]) != 0 {
		t.Error("flags without any wish")
	}
}
