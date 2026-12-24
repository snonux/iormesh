package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"

	"git.buetow.org/iormesh/internal/boottime"
	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/sampling"
)

// The sampling's clock (decision #86): how often the governor takes the
// event rate, how often the sums of quiet descriptors are swept and how old
// they are then, and how often a change of the shares is said and written to
// state.json at most.
const (
	sampleStep     = time.Second
	sampleSweep    = 5 * time.Second
	sampleSayEvery = time.Minute
)

// sampleFlags are run's sampling flags (docs/sampling.md).
type sampleFlags struct {
	mode, always, never *string
	budget              *int
}

func addSampleFlags(fs *flag.FlagSet) sampleFlags {
	return sampleFlags{
		mode: fs.String("sample", sampling.DefaultMode,
			"share of plain reads and writes to record one by one, the rest as exact sums: auto (all, less when "+
				"over the budget), a share such as 10%, net=25%,file=1% for connections and files apart, or off"),
		budget: fs.Int("sample-budget", sampling.DefaultBudget,
			"events per second to stay under by lowering the shares (0: never lower them)"),
		always: fs.String("sample-always", sampling.DefaultAlways,
			"reads and writes to record at any share: errors, slow=DURATION, port=N, or none"),
		never: fs.String("sample-never", "",
			"ports whose connections are only summed: port=N,... (a health check, a metrics endpoint)"),
	}
}

// policy parses the flags.
func (f sampleFlags) policy() (sampling.Policy, error) {
	p, err := sampling.Parse(*f.mode, *f.budget, *f.always, *f.never)
	if err != nil {
		return p, fmt.Errorf("%w: %w", errUsage, err)
	}
	return p, nil
}

// SamplingState is the sampling's part of state.json: what `iormesh status`
// and `iormeshctl status` say about it.
type SamplingState struct {
	// NetShare and FileShare are the percentages of connections and of
	// file calls recorded one by one now.
	NetShare  float64 `json:"net_share"`
	FileShare float64 `json:"file_share"`
	// Limited says the budget holds the shares below what was asked for.
	Limited bool `json:"limited"`
	// EventsPerSecond is the last measured rate, Budget its limit.
	EventsPerSecond uint64 `json:"events_per_second"`
	Budget          uint64 `json:"budget"`
	// Summed counts the calls known only by their sums, Braked those of
	// them held because the tracer had fallen behind.
	Summed uint64 `json:"summed"`
	Braked uint64 `json:"braked"`
}

// String is the state in one line.
func (s SamplingState) String() string {
	why := "as asked"
	if s.Limited {
		why = fmt.Sprintf("held under %d events/s", s.Budget)
	}
	return fmt.Sprintf("recording %s%% of connections and %s%% of file calls one by one, %s; "+
		"%d calls so far as sums", percent(s.NetShare), percent(s.FileShare), why, s.Summed)
}

func percent(v float64) string { return strconv.FormatFloat(v, 'g', 3, 64) }

// sampleControl is the control the tracer starts with, nil without sampling.
func sampleControl(p sampling.Policy) (*bpf.SampleControl, map[uint16]bpf.SamplePort, error) {
	if !p.On {
		return nil, nil, nil
	}
	offset, err := correlate.BootToWallOffset()
	if err != nil {
		return nil, nil, fmt.Errorf("boot clock: %w", err)
	}
	ports := map[uint16]bpf.SamplePort{}
	for _, port := range p.NeverPorts {
		ports[port] = bpf.SamplePortNever
	}
	for _, port := range p.AlwaysPorts {
		ports[port] = bpf.SamplePortAlways
	}
	return &bpf.SampleControl{NetThreshold: sampling.Threshold(p.Net), FileThreshold: sampling.Threshold(p.File),
		KeepErrors: p.Errors, KeepSlow: p.Slow, HasPorts: len(ports) > 0, WallOffset: offset}, ports, nil
}

// sampler runs a session's sampling: it measures the event rate, lets the
// governor set the shares and has quiet descriptors' sums swept. nil, and
// its methods no-ops, for a session with -sample off.
type sampler struct {
	tr      tracer
	policy  sampling.Policy
	gov     *sampling.Governor
	control bpf.SampleControl
	seg     *segOutput
	log     io.Writer
	// events reads how many events the session has made.
	events func() uint64
	// lastStep, lastSweep and lastSaid are when each was last done;
	// lastEvents is the count at lastStep, stats the kernel's counters.
	lastStep, lastSweep, lastSaid time.Time
	lastEvents                    uint64
	rate                          float64
	stats                         bpf.SampleStats
	unsaid                        bool
	// side is the running sweep's answer, nil when none runs: it can take
	// long with many descriptors, and state.json's write waits for the
	// disk, so both leave the trace loop alone.
	side   chan error
	failed bool
}

func newSampler(tr tracer, p sampling.Policy, control *bpf.SampleControl, events func() uint64) *sampler {
	if control == nil {
		return nil
	}
	now := time.Now()
	return &sampler{tr: tr, policy: p, gov: sampling.NewGovernor(p), control: *control, events: events,
		log: io.Discard, lastStep: now, lastSweep: now, lastSaid: now.Add(-sampleSayEvery)}
}

// tick does what is due at now; the trace loop calls it from poll. An error
// is one of the control map: a share the kernel did not take would leave the
// session believing in a limit it has not.
func (s *sampler) tick(now time.Time) error {
	if s == nil {
		return nil
	}
	if took := now.Sub(s.lastStep); took >= sampleStep {
		if err := s.step(now, took); err != nil {
			return err
		}
	}
	s.collectSide()
	sweep, say := now.Sub(s.lastSweep) >= sampleSweep, s.unsaid && now.Sub(s.lastSaid) >= sampleSayEvery
	if s.side != nil || (!sweep && !say) {
		return nil
	}
	state := s.state()
	if say {
		s.unsaid, s.lastSaid = false, now
		_, _ = fmt.Fprintf(s.log, "iormesh: sampling: %s\n", state)
	}
	s.lastSweep = now
	side := make(chan error, 1)
	s.side = side
	go func() { side <- errors.Join(s.sweep(), s.seg.markSampling(state)) }()
	return nil
}

// step gives the governor the rate since the last step and the kernel its
// answer.
func (s *sampler) step(now time.Time, took time.Duration) error {
	events := s.events()
	s.rate = float64(events-s.lastEvents) / took.Seconds()
	s.lastStep, s.lastEvents = now, events
	stats, err := s.tr.SampleStats()
	if err != nil {
		return err
	}
	braked := stats.Braked > s.stats.Braked
	s.stats = stats
	wasLimited := s.gov.Limiting()
	if !s.gov.Step(s.rate, braked) {
		return nil
	}
	// The first limit and its end are said at once, what lies between at
	// most every sampleSayEvery.
	s.unsaid = true
	if wasLimited != s.gov.Limiting() {
		s.lastSaid = time.Time{}
	}
	net, file := s.gov.Shares()
	s.control.NetThreshold, s.control.FileThreshold = sampling.Threshold(net), sampling.Threshold(file)
	return s.tr.SetSampling(s.control)
}

// sweep has the kernel send the sums of descriptors that went quiet.
func (s *sampler) sweep() error {
	now, err := boottime.Now()
	if err != nil {
		return err
	}
	return s.tr.SweepSamples(sampleSweep, now)
}

// collectSide takes a finished sweep's answer. A failure is named once: the
// sums stay in the kernel and are read at the end.
func (s *sampler) collectSide() {
	select {
	case err := <-s.side:
		s.sideDone(err)
	default:
	}
}

func (s *sampler) sideDone(err error) {
	s.side = nil
	if err != nil && !s.failed {
		s.failed = true
		_, _ = fmt.Fprintf(s.log, "iormesh: sampling: some sums wait for the session's end: %v\n", err)
	}
}

// stop waits for the running sweep, so that nothing of the sampling runs
// beside the session's end.
func (s *sampler) stop() {
	if s != nil && s.side != nil {
		s.sideDone(<-s.side)
	}
}

// state is the sampling as it stands.
func (s *sampler) state() SamplingState {
	net, file := s.gov.Shares()
	return SamplingState{NetShare: 100 * net, FileShare: 100 * file, Limited: s.gov.Limiting(),
		EventsPerSecond: uint64(s.rate), Budget: uint64(s.policy.Budget), Summed: s.stats.Summed,
		Braked: s.stats.Braked}
}

// text is the sampling's part of the summary, "" if it summed nothing.
func (s *sampler) text() string {
	if s == nil {
		return ""
	}
	if stats, err := s.tr.SampleStats(); err == nil {
		s.stats = stats
	}
	if s.stats.Summed == 0 {
		return ""
	}
	return fmt.Sprintf(", calls summed by sampling %d (%d of them braked), sent for an error %d or for being slow %d",
		s.stats.Summed, s.stats.Braked, s.stats.Errors, s.stats.Slow)
}
