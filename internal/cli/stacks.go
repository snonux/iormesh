package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/stacks"
)

// procRoot is where the symbolizer reads /proc/<pid>/maps and the mapped
// files (through /proc/<pid>/root).
const procRoot = "/proc"

// stackOutput is a -native-stacks run's stack table and where it goes
// (M2 step 9): stacks.ndjson in -out, the segments' stacks tables with
// -trace-dir. A nil *stackOutput is a run without native stacks; its
// methods are no-ops then, so the run's code paths stay one.
type stackOutput struct {
	table *stacks.Table
	w     *schema.StackWriter // nil without -out
	// skips counts the syscalls without a stack because the ring buffer was
	// filling up (bpf.Tracer.StackSkips).
	skips func() (uint64, error)
}

// openStacks creates the table that fills cfg.out/stacks.ndjson (with
// -out) and the segments' stacks tables (seg, nil without -trace-dir)
// from tr's stack map, or, without -native-stacks, removes a stale
// stacks.ndjson a previous run left in cfg.out: it would describe stack
// ids no event of this trace carries.
func openStacks(cfg runConfig, tr tracer, seg *segOutput, log io.Writer) (*stackOutput, error) {
	path := filepath.Join(cfg.out, StacksFile)
	if !cfg.nativeStacks {
		if cfg.out == "" {
			return nil, nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("stale %s: %w", StacksFile, err)
		}
		return nil, nil
	}
	o := &stackOutput{}
	if cfg.out != "" {
		if err := os.MkdirAll(cfg.out, 0o755); err != nil {
			return nil, err
		}
		f, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		o.w = schema.NewStackWriter(f)
	}
	stacks.DescribeInterpreters(tr)
	o.table = stacks.NewTable(stacks.Config{Lookup: tr.StackTrace, ProcRoot: procRoot, Write: o.writer(seg),
		To: tr, Warn: func(msg string) { _, _ = fmt.Fprintln(log, "iormesh: "+msg) }})
	o.skips = tr.StackSkips
	return o, nil
}

// writer is the table worker's write: each new stack to stacks.ndjson
// and to the segments, whichever the run has.
func (s *stackOutput) writer(seg *segOutput) func(schema.Stack) error {
	return func(st schema.Stack) error {
		if s.w != nil {
			if err := s.w.Stack(st); err != nil {
				return err
			}
		}
		return seg.stack(st)
	}
}

// ids is the correlator's view of the table; a true nil interface without
// native stacks (a nil *stacks.Table in an interface would not be nil).
func (s *stackOutput) ids() correlate.StackIDs {
	if s == nil {
		return nil
	}
	return s.table
}

// close waits for the table's last stacks to be written, then flushes and
// closes stacks.ndjson.
func (s *stackOutput) close() error {
	if s == nil {
		return nil
	}
	err := s.table.Close()
	if s.w != nil {
		err = errors.Join(err, s.w.Close())
	}
	return err
}

// summary is the stack part of the run's summary line: how many distinct
// stacks the table holds, how many of them came inline because the stack
// map refused them (bucket collisions), how many were read from an
// interpreter (scripts), how many have only bare addresses
// because their process was gone when the tracer went to read its
// mappings (exited before read: stacks.Stats.Exited defines it, and what
// it leaves out), and how many syscalls got no stack, split by why (a
// collision whose inline walk failed too, a faulted walk, other, and those
// not even tried because the ring buffer was filling up), so a
// trace with missing or unsymbolized stacks says what went wrong.
func (s *stackOutput) summary() string {
	if s == nil {
		return ""
	}
	st := s.table.Stats()
	skipped := ""
	if n, err := s.skips(); err == nil && n > 0 {
		skipped = fmt.Sprintf(", skipped while busy %d", n)
	}
	return fmt.Sprintf(", native stacks %d (inline %d, scripts %d, exited before read %d%s; uncaptured %d: collisions %d, faults %d, other %d%s)",
		st.Stacks, st.Inline, st.Scripts, st.Exited, exitedDetail(s.table.ExitedByPID()),
		st.Uncaptured, st.Collisions, st.Faults, st.Other, skipped)
}

// exitedDetail says whose stacks the exited count holds, as
// " (pid 4711: 29, pid 4712: 1)": the count is run-wide, and a reader who
// wonders about one process's bare stacks (integrationtests'
// TestNativeStacks does) should not have to guess that they are among
// them. The table names the first few pids only; the stacks of the rest
// follow as "other pids: N". Empty when nothing was counted.
func exitedDetail(pids []stacks.PIDCount, others uint64) string {
	if len(pids) == 0 {
		return ""
	}
	parts := make([]string, 0, len(pids)+1)
	for _, p := range pids {
		parts = append(parts, fmt.Sprintf("pid %d: %d", p.PID, p.Stacks))
	}
	if others != 0 {
		parts = append(parts, fmt.Sprintf("other pids: %d", others))
	}
	return " (" + strings.Join(parts, ", ") + ")"
}
