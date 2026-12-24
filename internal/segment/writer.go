package segment

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"git.buetow.org/iormesh/internal/schema"
)

// Rotation defaults (decision #16): a segment is published after a
// minute or at 64 MiB, whichever comes first, so one never outgrows what
// a collect moves comfortably. The disk is checked every five seconds:
// at decision #25's reference rate (18 MB a minute) that is 1.5 MB a
// check, far inside the free-bytes floor. A burst does not wait for the
// clock: every checkGrowth bytes of events the disk is checked as well, so
// a small drive cannot fill between two checks (decision #84).
const (
	DefaultInterval   = time.Minute
	DefaultMaxBytes   = 64 << 20
	DefaultCheckEvery = 5 * time.Second
	checkGrowth       = 4 << 20
)

// Config describes a Writer. Dir, FQDN, Session and Project are
// required; zero durations and sizes take the defaults.
type Config struct {
	// Dir is the project directory, <trace-dir>/<project>.
	Dir string
	// FQDN and Session name the segments (Name); Session is one run's id
	// and must not contain a dash.
	FQDN, Session string
	// Project is recorded in every file's footer.
	Project    string
	Interval   time.Duration
	MaxBytes   int64
	CheckEvery time.Duration
	// Owner, if set, owns ready/ (-ready-owner).
	Owner *Owner
	// Watchdog, if set, is checked by New, every CheckEvery and every
	// checkGrowth bytes in Tick, and before every rotation.
	Watchdog *Watchdog
	// Now is the clock New opens the first segment by; nil is time.Now.
	Now func() time.Time
}

// Writer is a schema.Sink that writes a trace as parquet segments
// (docs/milestones.md M4 "Trace files", decision #16). Only the active
// segment's files are ever open; a finished segment is renamed into ready/,
// which makes it immutable and safe to rsync while the session runs.
//
// A segment is the events file plus a file per table (methods, threads,
// classes, stacks) that got rows while it was active, so the union of a
// session's segments holds its whole tables. Tables are published before
// their segment's events: a collector that has an events segment also
// has every Java table row its events reference (the join writes those
// rows before it releases the event). Stack rows come from the stack
// table's worker and may land one segment later than the first event
// naming them.
//
// A publish that fails part-way (a rename or the disk failing) breaks
// the writer and may leave table files in ready/ whose events file never
// arrives: orphan rows naming nothing, harmless to a reader that unions
// a session's tables, and never the reverse.
//
// One Writer per project directory: New takes an exclusive lock on
// <Dir>/.lock and fails if another run holds it.
//
// Event, the table methods, Tick and Close are safe for concurrent use:
// the stack table writes from its own goroutine.
type Writer struct {
	mu        sync.Mutex
	cfg       Config
	lock      *os.File // flock on <Dir>/.lock, held until Close
	codec     *zstdCodec
	seq       int
	start     time.Time // the active segment was opened; names it
	rotateAt  time.Time
	nextCheck time.Time
	checkedAt int64 // the active segment's size at the last check
	events    *eventStream
	footer    *footerTemplate // every events file's schema footer, built once
	methods   table[schema.Method]
	threads   table[schema.Thread]
	classes   table[schema.Class]
	stacks    table[schema.Stack]
	// open lists the tables with a file in the active segment, in the
	// order their first row came.
	open   []tableFile
	err    error // sticky: the first write or publish error
	closed bool
}

var _ schema.Sink = (*Writer)(nil)

// table is one table's file in the active segment, nil until a row
// comes.
type table[T any] struct {
	name string
	s    *stream[T]
}

// New prepares cfg.Dir (ready/ owned by cfg.Owner, stale active files
// removed), checks the disk — a partition already over the limit fails
// here, before the trace starts — and opens segment 0.
func New(cfg Config) (*Writer, error) {
	cfg, err := withDefaults(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.Watchdog != nil {
		if err := cfg.Watchdog.Check(); err != nil {
			return nil, err
		}
	}
	if err := prepareDir(cfg.Dir, cfg.Owner); err != nil {
		return nil, err
	}
	lock, err := lockDir(cfg.Dir)
	if err != nil {
		return nil, err
	}
	if err := sweepActive(cfg.Dir); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	footer, err := newFooterTemplate()
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	w := &Writer{cfg: cfg, lock: lock, codec: newZstdCodec(), footer: footer,
		methods: table[schema.Method]{name: TableMethods},
		threads: table[schema.Thread]{name: TableThreads},
		classes: table[schema.Class]{name: TableClasses},
		stacks:  table[schema.Stack]{name: TableStacks}}
	now := cfg.Now()
	w.nextCheck = now.Add(cfg.CheckEvery)
	if err := w.openSegment(now); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return w, nil
}

// Event implements schema.Sink. The event is validated (readers are
// strict; a writer must not produce what they reject; the error names the
// rejected event, schema.Event.Brief) and encoded into
// the open row group's columns at once (eventStream), which copies what
// it keeps: the Sink contract lets the caller reuse the Event and
// everything it points to after the call.
func (w *Writer) Event(ev *schema.Event) error {
	if err := ev.Validate(); err != nil {
		return fmt.Errorf("segment: event seq %d (%s): %w", ev.Seq, ev.Brief(), err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.usable(); err != nil {
		return err
	}
	if err := w.events.add(ev); err != nil {
		return w.fail(err)
	}
	return nil
}

// Method adds a Java method row to the active segment's methods table,
// validated as the NDJSON tables are; Thread, Class and Stack do the
// same for theirs.
func (w *Writer) Method(m schema.Method) error {
	if err := m.Validate(); err != nil {
		return fmt.Errorf("segment: %w", err)
	}
	return writeRow(w, &w.methods, m)
}

// Thread adds a Java thread row (see Method).
func (w *Writer) Thread(t schema.Thread) error {
	if err := t.Validate(); err != nil {
		return fmt.Errorf("segment: %w", err)
	}
	return writeRow(w, &w.threads, t)
}

// Class adds a Java class row (see Method).
func (w *Writer) Class(c schema.Class) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("segment: %w", err)
	}
	return writeRow(w, &w.classes, c)
}

// Stack adds a native stack row (see Method); the stack table's worker
// goroutine calls it.
func (w *Writer) Stack(s schema.Stack) error {
	if err := s.Validate(); err != nil {
		return fmt.Errorf("segment: %w", err)
	}
	return writeRow(w, &w.stacks, s)
}

// Tick is the writer's clock, called from the tracer's loop (every
// 200 ms): it checks the disk (Config.Watchdog) and rotates once the
// segment is a minute old or over the size cap. Rotation lives here, not
// in Event, so the per-event path reads no clock, and an idle stream
// still publishes its last events on time.
//
// ErrDiskLimit is returned (wrapped) but does not break the writer: the
// tracer ends the trace on it, writes the end event, and Close publishes
// the last segment.
func (w *Writer) Tick(now time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.usable(); err != nil {
		return err
	}
	if size := w.events.size(); !now.Before(w.nextCheck) || size-w.checkedAt >= checkGrowth {
		w.nextCheck, w.checkedAt = now.Add(w.cfg.CheckEvery), size
		if err := w.checkDisk(); err != nil {
			return err
		}
	}
	if now.Before(w.rotateAt) && w.events.size() < w.cfg.MaxBytes {
		return nil
	}
	return w.rotate(now)
}

// Close implements schema.Sink: it publishes the active segment (an
// empty one is removed instead) and releases the encoder. After a
// write error nothing more is published — the broken segment is removed
// and the error returned.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	defer w.codec.release()
	// Released only after the publish below, so a next run cannot sweep
	// the files this one is still publishing.
	defer func() { _ = w.lock.Close() }()
	if w.err != nil {
		return errors.Join(w.err, w.abortSegment())
	}
	if w.empty() {
		return w.abortSegment()
	}
	return w.publish()
}
