package bpf

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/types"
)

// The sampling's kernel side (internal/c/sample.c, decision #86): its
// load-time switch, its maps and the layout of their values.
const (
	samplingFlagName = "IORMESH_SAMPLING"
	sampleCtlName    = "sample_ctl_map"
	samplePortName   = "sample_port_map"
	sampleSumName    = "sample_sum_map"
	samplePidName    = "sample_pid_map"
	sampleStatName   = "sample_stat_map"

	// SampleAll is IORMESH_SAMPLE_ALL: a threshold that sends every call.
	SampleAll uint32 = 0xffffffff

	// struct iormesh_sample_slot, sampleSlots of them in a value.
	sampleSlots    = 4
	sampleSlotSize = 48
	sampleKeySize  = 8

	// opSampleSweep is IORMESH_OP_SAMPLE_SWEEP (userop.c).
	opSampleSweep = 10
)

// The flags of struct iormesh_sample_ctl (sample.c, IORMESH_SAMPLE_F_*).
const (
	sampleFlagErrors = 1
	sampleFlagPorts  = 2
)

// SamplePort is what the user wants for a TCP port at either end of a
// connection (sample.c, IORMESH_SAMPLE_PORT_*).
type SamplePort uint32

// The wishes: every call of its connections sent, or none.
const (
	SamplePortAlways SamplePort = 1
	SamplePortNever  SamplePort = 2
)

// SampleControl says which plain data calls the kernel sends one by one
// (struct iormesh_sample_ctl). NetThreshold and FileThreshold are shares of
// 2^32, SampleAll for every call.
type SampleControl struct {
	NetThreshold, FileThreshold uint32
	// KeepErrors sends a held call that failed; KeepSlow one that took at
	// least this long, 0 for none.
	KeepErrors bool
	KeepSlow   time.Duration
	// HasPorts says SetSamplePorts gave ports.
	HasPorts bool
	// WallOffset is CLOCK_REALTIME minus the boot clock, so that the time
	// slots of the connection verdict are the same on every host.
	WallOffset int64
}

// SampleStats counts what the sampling did since the start.
type SampleStats struct {
	// Summed is the held calls that went into a sum.
	Summed uint64
	// Braked is the calls held because the ring was filling.
	Braked uint64
	// Errors and Slow are the held calls sent for being that.
	Errors, Slow uint64
}

// SampleBrakeBytes is how much of the ring may wait unread before the kernel
// holds every plain data call: half of event_map, so that what is always
// sent still has the other half.
const SampleBrakeBytes = 1 << 23

// bytes is c as struct iormesh_sample_ctl.
func (c SampleControl) bytes() []byte {
	raw := make([]byte, 40)
	flags := uint32(0)
	if c.KeepErrors {
		flags |= sampleFlagErrors
	}
	if c.HasPorts {
		flags |= sampleFlagPorts
	}
	binary.NativeEndian.PutUint32(raw[0:], c.NetThreshold)
	binary.NativeEndian.PutUint32(raw[4:], c.FileThreshold)
	binary.NativeEndian.PutUint32(raw[8:], flags)
	binary.NativeEndian.PutUint64(raw[16:], uint64(max(c.KeepSlow, 0)))
	binary.NativeEndian.PutUint64(raw[24:], uint64(c.WallOffset))
	binary.NativeEndian.PutUint64(raw[32:], SampleBrakeBytes)
	return raw
}

// setSampling sets the load-time switch and, when it is off, shrinks the
// sampling's two big maps to one entry (setGlobals).
func setSampling(m *bpf.Module, on bool) error {
	if err := setFlag(m, samplingFlagName, on); err != nil || on {
		return err
	}
	for _, name := range []string{sampleSumName, samplePidName} {
		sm, err := m.GetMap(name)
		if err != nil {
			return fmt.Errorf("get %s: %w", name, err)
		}
		if err := sm.SetMaxEntries(1); err != nil {
			return fmt.Errorf("shrink %s: %w", name, err)
		}
	}
	return nil
}

// startSampling gives the kernel its first control before the probes attach,
// so no call is judged by the map's zeroes, which hold everything.
func (t *Tracer) startSampling(cfg Config) error {
	if cfg.Sampling == nil {
		return nil
	}
	if err := t.setSamplePorts(cfg.SamplePorts); err != nil {
		return err
	}
	return t.SetSampling(*cfg.Sampling)
}

// setSamplePorts writes the user's port wishes.
func (t *Tracer) setSamplePorts(ports map[uint16]SamplePort) error {
	if len(ports) == 0 {
		return nil
	}
	m, err := t.module.GetMap(samplePortName)
	if err != nil {
		return fmt.Errorf("get %s: %w", samplePortName, err)
	}
	for port, wish := range ports {
		if err := m.Update(unsafe.Pointer(&port), unsafe.Pointer(&wish)); err != nil {
			return fmt.Errorf("sampling of port %d: %w", port, err)
		}
	}
	return nil
}

// SetSampling changes which plain data calls the kernel sends, from the next
// call on. The tracer must have been opened with Config.Sampling.
func (t *Tracer) SetSampling(c SampleControl) error {
	if t.closed() {
		return errClosed
	}
	m, err := t.module.GetMap(sampleCtlName)
	if err != nil {
		return fmt.Errorf("get %s: %w", sampleCtlName, err)
	}
	key, raw := uint32(0), c.bytes()
	if err := m.Update(unsafe.Pointer(&key), unsafe.Pointer(&raw[0])); err != nil {
		return fmt.Errorf("set %s: %w", sampleCtlName, err)
	}
	return nil
}

// SampleStats reads the sampling's counters.
func (t *Tracer) SampleStats() (SampleStats, error) {
	if t.closed() {
		return SampleStats{}, errClosed
	}
	m, err := t.module.GetMap(sampleStatName)
	if err != nil {
		return SampleStats{}, fmt.Errorf("get %s: %w", sampleStatName, err)
	}
	var s SampleStats
	for i, to := range []*uint64{&s.Summed, &s.Braked, &s.Errors, &s.Slow} {
		key := uint32(i)
		raw, err := m.GetValue(unsafe.Pointer(&key))
		if err != nil {
			return SampleStats{}, fmt.Errorf("read %s: %w", sampleStatName, err)
		}
		for cpu := 0; cpu+8 <= len(raw); cpu += 8 {
			*to += binary.NativeEndian.Uint64(raw[cpu:])
		}
	}
	return s, nil
}

// SweepSamples has the kernel send the sums whose first call is at least age
// old: those of descriptors that went quiet, which no further call would
// send. now is the boot clock. It must not run beside Close.
func (t *Tracer) SweepSamples(age time.Duration, now uint64) error {
	var errs []error
	err := t.eachSampleSum(func(pid uint32, fd int32, raw []byte) {
		if len(errs) > 0 || !sampleDue(raw, age, now) {
			return
		}
		if _, err := t.userOp(opSampleSweep, uint64(pid), uint64(uint32(fd))); err != nil {
			errs = append(errs, err)
		}
	})
	return errors.Join(append(errs, err)...)
}

// sampleDue says whether any slot of a sum's value has calls the first of
// which is at least age old.
func sampleDue(raw []byte, age time.Duration, now uint64) bool {
	for i := range len(raw) / sampleSlotSize {
		s := raw[i*sampleSlotSize:]
		count, first := binary.NativeEndian.Uint64(s), binary.NativeEndian.Uint64(s[24:])
		if count > 0 && first+uint64(age) <= now {
			return true
		}
	}
	return false
}

// eachSampleSum calls fn for every entry of sample_sum_map.
func (t *Tracer) eachSampleSum(fn func(pid uint32, fd int32, raw []byte)) error {
	if t.closed() {
		return errClosed
	}
	m, err := t.module.GetMap(sampleSumName)
	if err != nil {
		return fmt.Errorf("get %s: %w", sampleSumName, err)
	}
	it := m.Iterator()
	for it.Next() {
		key := slices.Clone(it.Key())
		if len(key) != sampleKeySize {
			return fmt.Errorf("%s: key of %d bytes", sampleSumName, len(key))
		}
		raw, err := m.GetValue(unsafe.Pointer(&key[0]))
		if err != nil {
			continue // its process exited meanwhile
		}
		fn(binary.NativeEndian.Uint32(key), int32(binary.NativeEndian.Uint32(key[4:])), raw)
	}
	if err := it.Err(); err != nil {
		return fmt.Errorf("iterate %s: %w", sampleSumName, err)
	}
	return nil
}

// pendingSamples returns the sums the kernel still holds at the session's
// end, oldest first; StopAggregation froze them (PendingAggregates).
func (t *Tracer) pendingSamples() ([]*types.RwAggregateEvent, error) {
	if !t.sampling {
		return nil, nil
	}
	var recs []*types.RwAggregateEvent
	err := t.eachSampleSum(func(pid uint32, fd int32, raw []byte) {
		recs = append(recs, parseSampleSums(pid, fd, raw)...)
	})
	slices.SortFunc(recs, func(a, b *types.RwAggregateEvent) int {
		return cmp.Compare(a.Time, b.Time)
	})
	return recs, err
}

// parseSampleSums turns one struct iormesh_sample_sums into the records
// sample.c's iormesh_sample_send would have sent. A value of another size
// yields nothing: it is not the layout this package knows.
func parseSampleSums(pid uint32, fd int32, raw []byte) []*types.RwAggregateEvent {
	if len(raw) != sampleSlots*sampleSlotSize {
		return nil
	}
	var recs []*types.RwAggregateEvent
	for i := range sampleSlots {
		u64 := func(field int) uint64 {
			return binary.NativeEndian.Uint64(raw[i*sampleSlotSize+8*field:])
		}
		count, traceID := u64(0), u64(5)
		if count == 0 || traceID == 0 {
			continue
		}
		first, last := u64(3), u64(4)
		if first == 0 || first > last {
			first = last
		}
		recs = append(recs, &types.RwAggregateEvent{
			EventType: types.RW_AGGREGATE_EVENT, TraceId: types.TraceId(traceID),
			Time: first, EndTime: last, TotalBytes: u64(1), LatencyNs: u64(2),
			Pid: pid, Fd: fd, Count: uint32(count), Reserved: types.SampleSummary,
		})
	}
	return recs
}
