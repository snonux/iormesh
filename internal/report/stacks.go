package report

import (
	"cmp"
	"encoding/binary"
	"slices"

	"git.buetow.org/iormesh/internal/normalize"
	"git.buetow.org/iormesh/internal/schema"
)

// The call stacks behind a process's I/O (decision #92): every distinct
// one with the events and bytes made from it, for Java from the agent's
// frames and for other languages from the native stacks (#91). The view
// model makes the call tree of them. They are not in report.json, which
// is the short document read before the events: its methods name the
// innermost function only.

// Caps of the stacks: distinct ones followed per process and in all while
// reading, and kept per process.
const (
	maxProcStacks = 1 << 13
	maxAllStacks  = 1 << 18
	MaxStacks     = 64
	// MaxStackDid caps what one stack is said to have done.
	MaxStackDid = 4
)

// Frame is one function of a stack, at the line it was at.
type Frame struct {
	// Text is the frame in one line, "function(file:line)", as the steps
	// and query print it.
	Text     string
	Function string
	// File is the source file as the program names it: a path, or for
	// Java the class's directory and the file.
	File    string
	Line    uint32
	Lang    string
	Runtime bool // the language's own code: its library, the JDK
}

// Stack is one distinct call stack of a process, innermost frame first.
type Stack struct {
	Frames []*Frame
	Events uint64
	Bytes  uint64
	// Did are the first distinct calls made from it, "openat /etc/app.conf".
	Did     []string
	MoreDid bool
}

// CodeFrame is the frame f of a native stack; lang is the program's.
func CodeFrame(f schema.CodeFrame, lang string) Frame {
	out := Frame{Text: f.String(), Function: f.Function, File: f.File, Lang: lang, Runtime: f.Runtime}
	if f.Line != nil {
		out.Line = *f.Line
	}
	return out
}

// stackKey names a distinct stack: a session's native one by its id, a
// Java one by its method ids.
type stackKey struct {
	session string
	id      uint32
	java    string
}

type stackAcc struct {
	key stackKey
	Stack
}

// stack counts ev on the call stack it was made from. A stack past the
// caps is counted on the process (moreStacks), not in Untracked: the
// rollup's own lists have ev all the same.
func (c *Collector) stack(p *procAcc, src Source, ev *schema.Event) {
	k := stackKey{session: src.Session}
	switch {
	case ev.Attribution == schema.AttributionJava && ev.Java != nil && len(ev.Java.Stack) > 0:
		b := make([]byte, 0, 8*len(ev.Java.Stack))
		for _, id := range ev.Java.Stack {
			b = binary.LittleEndian.AppendUint64(b, id)
		}
		k.java = string(b)
	case ev.StackID != nil && len(c.code[src.Session][*ev.StackID].Frames) > 0:
		k.id = *ev.StackID
	default:
		return
	}
	s := p.stacks[k]
	if s == nil {
		if len(p.stacks) >= maxProcStacks || c.stacks >= maxAllStacks {
			p.moreStacks++
			return
		}
		c.stacks++
		s = &stackAcc{key: k}
		if k.id != 0 {
			s.Frames = c.code[src.Session][k.id].Frames
		} else {
			s.Frames = c.javaFrames(src.Session, ev.Java.Stack)
		}
		if p.stacks == nil {
			p.stacks = map[stackKey]*stackAcc{}
		}
		p.stacks[k] = s
	}
	s.Events++
	s.Bytes += ev.StreamBytes()
	s.did(c.didText(p, ev))
}

// javaFrames resolves a Java stack; an id without a method ends it, as
// what it called is then not known to be called from the rest.
func (c *Collector) javaFrames(session string, ids []uint64) []*Frame {
	var out []*Frame
	for _, id := range ids {
		m, ok := c.methods[session][id]
		if !ok {
			break
		}
		k := methodKey{session, id}
		f := c.frames[k]
		if f == nil {
			f = JavaFrame(m)
			c.frames[k] = f
		}
		out = append(out, f)
	}
	return out
}

// methodKey names a method of a session's table.
type methodKey struct {
	session string
	id      uint64
}

// JavaFrame is the frame of a row of the methods table.
func JavaFrame(m schema.Method) *Frame {
	f := &Frame{Text: m.Frame, Function: m.Class + "#" + m.Method, Lang: schema.AttributionJava,
		File: normalize.JavaPath(m.Class, m.File), Runtime: normalize.IsJDK(m.Class)}
	if m.Line != nil {
		f.Line = *m.Line
	}
	return f
}

// didText is what ev did, for a stack's list: the call and its file or
// far end. It is asked before the event is folded into the fds, while a
// close still has its file.
func (c *Collector) didText(p *procAcc, ev *schema.Event) string {
	switch {
	case ev.HTTP != nil:
		return ev.HTTP.Method + " " + ev.HTTP.Path
	case ev.Args.Path != nil:
		return ev.Event + " " + *ev.Args.Path
	}
	if ev.ConnID != "" {
		if to := addrPort(ev.Args.RemoteAddr, ev.Args.RemotePort); to != "" {
			return ev.Event + " " + to
		}
		for _, i := range p.ends[ev.ConnID] {
			if a := p.conns[i]; a.addrR != "" && a.fd == (fdKey{ev.FD, ev.FDGen}) {
				return ev.Event + " " + a.addrR
			}
		}
		return ev.Event
	}
	if ev.FD >= 0 {
		if i, ok := p.fdFile(ev); ok {
			return ev.Event + " " + p.files[i].Path
		}
	}
	return ev.Event
}

func (s *stackAcc) did(what string) {
	switch {
	case slices.Contains(s.Did, what):
	case len(s.Did) < MaxStackDid:
		s.Did = append(s.Did, what)
	default:
		s.MoreDid = true
	}
}

// topStacks are a process's stacks by events, bytes and text, cut at
// MaxStacks, and how many distinct ones that left out.
func topStacks(p *procAcc) ([]Stack, int) {
	all := make([]*stackAcc, 0, len(p.stacks))
	for _, s := range p.stacks {
		if len(s.Frames) > 0 {
			all = append(all, s)
		}
	}
	slices.SortFunc(all, func(a, b *stackAcc) int {
		return cmp.Or(cmp.Compare(b.Events, a.Events), cmp.Compare(b.Bytes, a.Bytes),
			slices.CompareFunc(a.Frames, b.Frames, func(x, y *Frame) int { return cmp.Compare(x.Text, y.Text) }),
			cmp.Compare(a.key.session, b.key.session), cmp.Compare(a.key.id, b.key.id), cmp.Compare(a.key.java, b.key.java))
	})
	more := max(0, len(all)-MaxStacks)
	out := make([]Stack, 0, len(all)-more)
	for _, s := range all[:len(all)-more] {
		out = append(out, s.Stack)
	}
	return out, more
}
