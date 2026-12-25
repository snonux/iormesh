package ctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/query"
	"git.buetow.org/iormesh/internal/report"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/segment"
)

// The sessions' stacks tables (iormesh run -native-stacks, decision #91):
// the Go, Rust, C, C++, Python, Ruby or Bash code behind an event, by its
// stack_id. Build names what did the I/O from them, query -method and
// -frames select and print it. They are read as the methods tables are
// (loadMethodTables): checked in the memory-capped child first, held to
// their name and place, a failing one left out whole and named.

// maxStacks bounds the stacks kept across all sessions: the tables come
// from servers.
const maxStacks = 1 << 21

var errStacksCap = fmt.Errorf("stacks table left out: the stacks read exceed %d", maxStacks)

// stackTables reads every stacks table of the loaded sessions and keeps
// what keep returns of each stack, per session; keep borrows the row.
func stackTables[T any](ctx context.Context, segs *federate.Segments,
	keep func(*schema.Stack) (T, bool)) (map[string]map[uint32]T, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	check := childChecker(exe, checkAddressSpace)
	sessions := map[string]bool{}
	for _, s := range segs.Sources {
		sessions[s.Session()] = true
	}
	out := map[string]map[uint32]T{}
	n := 0
	for _, t := range segs.TableFiles {
		if t.File.Table != segment.TableStacks || !sessions[t.Session()] || isBad(segs.Bad, t.Name()) {
			continue
		}
		rows := map[uint32]T{}
		err := readStackTable(ctx, check, t, func(s *schema.Stack) error {
			v, ok := keep(s)
			if !ok {
				return nil
			}
			if n+len(rows) >= maxStacks {
				return errStacksCap
			}
			rows[s.StackID] = v
			return nil
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			segs.Bad = append(segs.Bad, federate.BadSegment{Name: t.Name(), Err: err})
			continue
		}
		if out[t.Session()] == nil {
			out[t.Session()] = map[uint32]T{}
		}
		for id, v := range rows {
			out[t.Session()][id] = v
		}
		n += len(rows)
	}
	return out, nil
}

// readStackTable checks one stacks table in the child, then streams its
// rows to fn. An error names the table, never its local path.
func readStackTable(ctx context.Context, check federate.Checker, t federate.TableFile,
	fn func(*schema.Stack) error) error {
	sum, err := check(ctx, t.Path)
	if err == nil {
		err = t.WantMeta(sum.Meta)
	}
	if err == nil {
		_, err = segment.ReadStacks(ctx, t.Path, t.WantMeta, fn)
	}
	if err == nil || errors.Is(err, errStacksCap) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), t.Path, t.Name()))
}

// interner keeps one copy of each string: thousands of stacks share their
// frames.
type interner map[string]string

func (in interner) of(s string) string {
	if v, ok := in[s]; ok {
		return v
	}
	s = strings.Clone(s)
	in[s] = s
	return s
}

// maxStackFrames bounds the frames kept across all stacks, eight bytes
// each: a stack past it keeps only its cause.
const maxStackFrames = 1 << 24

// loadCode reads what the rollup shows of each stack: its language, the
// program's own frame that caused the call, and the whole stack, whose
// frames the stacks share.
func loadCode(ctx context.Context, segs *federate.Segments) (map[string]map[uint32]report.Code, error) {
	in := interner{}
	frames := map[report.Frame]*report.Frame{}
	n := 0
	return stackTables(ctx, segs, func(s *schema.Stack) (report.Code, bool) {
		c := report.Code{Lang: in.of(s.Lang)}
		if f, ok := s.CausingFrame(); ok {
			c.Cause = in.of(f.String())
		}
		if n += len(s.Code); n <= maxStackFrames {
			c.Frames = make([]*report.Frame, 0, len(s.Code))
			for _, f := range s.Code {
				k := report.CodeFrame(f, c.Lang)
				p := frames[k]
				if p == nil {
					k.Text, k.Function, k.File = in.of(k.Text), in.of(k.Function), in.of(k.File)
					p = &k
					frames[k] = p
				}
				c.Frames = append(c.Frames, p)
			}
		}
		return c, c.Lang != "" || c.Cause != ""
	})
}

// queryStacks fills in's stacks: with -method the ids whose code it names,
// with -frames every stack's code.
func queryStacks(ctx context.Context, segs *federate.Segments, filter query.Filter, frames bool,
	in *query.Input) error {
	var err error
	if filter.Method != "" {
		in.Stacks, err = stackTables(ctx, segs, func(s *schema.Stack) (bool, bool) {
			ok := filter.MatchesCode(s)
			return ok, ok
		})
	}
	if err != nil || !frames {
		return err
	}
	texts := interner{}
	in.Code, err = stackTables(ctx, segs, func(s *schema.Stack) ([]string, bool) {
		out := make([]string, len(s.Code))
		for i, f := range s.Code {
			out[i] = texts.of(f.String())
		}
		return out, len(out) > 0
	})
	return err
}
