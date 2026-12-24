package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/sampling"
)

// sampleTest is a sampler on a fake tracer, stepped by a test's own clock.
type sampleTest struct {
	tr     *fakeTracer
	s      *sampler
	log    bytes.Buffer
	now    time.Time
	events uint64
}

func newSampleTest(t *testing.T, args ...string) *sampleTest {
	t.Helper()
	cfg, err := parseRunFlags(append([]string{"-pid", "1", "-project", "p", "-out", t.TempDir()}, args...), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sampleControl(cfg.sample)
	if err != nil {
		t.Fatal(err)
	}
	st := &sampleTest{tr: newFakeTracer()}
	st.s = newSampler(st.tr, cfg.sample, control, func() uint64 { return st.events })
	if st.s != nil {
		st.s.log, st.now = &st.log, st.s.lastStep
	}
	return st
}

// second lets a second with that many events pass.
func (st *sampleTest) second(t *testing.T, events uint64) {
	t.Helper()
	st.events += events
	st.now = st.now.Add(time.Second)
	if err := st.s.tick(st.now); err != nil {
		t.Fatal(err)
	}
	st.s.stop() // a sweep never outlives the step in these tests
}

// TestSamplerFollowsTheLoad: under the budget the kernel's control stays as
// it was; a flood lowers it within a second and says so once; when the flood
// ends the shares go back to all, which is said too.
func TestSamplerFollowsTheLoad(t *testing.T) {
	st := newSampleTest(t)
	for range 10 {
		st.second(t, sampling.DefaultBudget/2)
	}
	if len(st.tr.samples) != 0 || st.log.Len() != 0 {
		t.Fatalf("moved under the budget: %+v, log %q", st.tr.samples, st.log.String())
	}
	if st.tr.sampleSweeps != 2 {
		t.Errorf("%d sweeps in 10 s, want 2", st.tr.sampleSweeps)
	}
	st.second(t, 40*sampling.DefaultBudget)
	if len(st.tr.samples) != 1 {
		t.Fatalf("%d controls after the flood's first second, want 1", len(st.tr.samples))
	}
	c := st.tr.samples[0]
	if c.NetThreshold == bpf.SampleAll || c.FileThreshold != c.NetThreshold || !c.KeepErrors ||
		c.KeepSlow != 100*time.Millisecond || c.WallOffset == 0 {
		t.Errorf("control %+v", c)
	}
	if n := strings.Count(st.log.String(), "held under 2000 events/s"); n != 1 {
		t.Errorf("the limit is said %d times: %q", n, st.log.String())
	}
	for range 60 {
		st.second(t, 100)
	}
	if c := st.tr.samples[len(st.tr.samples)-1]; c.NetThreshold != bpf.SampleAll {
		t.Errorf("control %+v after the flood, want everything", c)
	}
	if !strings.Contains(st.log.String(), "100% of connections and 100% of file calls one by one, as asked") {
		t.Errorf("the end of the limit is not said: %q", st.log.String())
	}
}

// TestSamplerBrake: a second in which the kernel braked lowers the shares
// though few events came.
func TestSamplerBrake(t *testing.T) {
	st := newSampleTest(t)
	st.tr.sampleStats.Braked = 5
	st.second(t, 10)
	if len(st.tr.samples) != 1 || st.tr.samples[0].NetThreshold != sampling.Threshold(0.5) {
		t.Errorf("controls %+v, want one of half", st.tr.samples)
	}
}

// TestSamplerOff: -sample off loads nothing, ticks nothing and says nothing.
func TestSamplerOff(t *testing.T) {
	st := newSampleTest(t, "-sample=off")
	if st.s != nil {
		t.Fatal("a sampler with -sample off")
	}
	if err := st.s.tick(time.Now()); err != nil || st.s.text() != "" {
		t.Errorf("off: %v, %q", err, st.s.text())
	}
	st.s.stop()
}

// TestSampleControlPorts: a port named both ways is kept: missing data the
// user asked for is the worse mistake.
func TestSampleControlPorts(t *testing.T) {
	p, err := sampling.Parse("auto", 1, "port=80,port=81", "port=81,port=82")
	if err != nil {
		t.Fatal(err)
	}
	c, ports, err := sampleControl(p)
	if err != nil || !c.HasPorts || len(ports) != 3 || ports[80] != bpf.SamplePortAlways ||
		ports[81] != bpf.SamplePortAlways || ports[82] != bpf.SamplePortNever {
		t.Errorf("control %+v, ports %v, %v", c, ports, err)
	}
}

func TestSampleFlagsRefused(t *testing.T) {
	_, err := parseRunFlags([]string{"-pid", "1", "-project", "p", "-out", t.TempDir(), "-sample", "10"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "0% to 100%") {
		t.Errorf("-sample 10: %v", err)
	}
}

// TestMarkSampling: the state reaches state.json of the running session and
// no other's, and the end keeps it.
func TestMarkSampling(t *testing.T) {
	dir := t.TempDir()
	o := &segOutput{dir: dir, session: "s1"}
	want := SamplingState{NetShare: 5, FileShare: 5, Limited: true, Budget: 10}
	if err := o.markSampling(want); err != nil {
		t.Fatalf("without a state: %v", err)
	}
	if err := o.markRunning(runConfig{project: "p"}, "pid 1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := (&segOutput{dir: dir, session: "other"}).markSampling(want); err != nil {
		t.Fatal(err)
	}
	if st, err := readState(dir); err != nil || st.Sampling != nil {
		t.Fatalf("another session wrote %+v, %v", st.Sampling, err)
	}
	if err := o.markSampling(want); err != nil {
		t.Fatal(err)
	}
	if err := o.markEnded("stop", time.Now()); err != nil {
		t.Fatal(err)
	}
	if st, err := readState(dir); err != nil || st.Sampling == nil || *st.Sampling != want {
		t.Errorf("state %+v, %v, want sampling %+v", st, err, want)
	}
}
