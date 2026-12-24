package report

import "git.buetow.org/iormesh/internal/schema"

// The files behind a process's open fds, by the correlator's rules
// (internal/correlate/fdtable.go): an open, and a copy of an fd that names
// a file (dup, dup2, dup3, fcntl F_DUPFD and F_DUPFD_CLOEXEC), each put a
// new instance on their number, which names the file until its own close.
// The fds a forked child inherits are not followed.

// fdAcc is the live instance of an open fd number.
type fdAcc struct {
	file int // index into procAcc.files
	// gen is the instance's generation, once known. An open's event says
	// it; a copy's says only the copy's number, so the copy's own next
	// event does (first). Counting it, as the correlator does, would need
	// every closed number's last generation kept, and a forked child goes
	// on with its parent's count, which its own events do not show.
	gen   uint32
	known bool
	// made is when the call that made a copy began, and cloexec whether
	// an exec closes the copy: what tells its first event from those of
	// the number's other instances.
	made    uint64
	cloexec bool
	// prev is the instance this one replaced on the open number, if its
	// generation was known: another thread's folded reads and writes on
	// it can arrive after the call that replaced it.
	prev *fdAcc
}

// fdFile finds the file of the fd instance ev acts on; false when the
// rollup knows none.
func (p *procAcc) fdFile(ev *schema.Event) (int, bool) {
	f := p.fds[ev.FD]
	if f == nil {
		return 0, false
	}
	if !f.known && f.first(ev) {
		f.gen, f.known = ev.FDGen, true
	}
	switch {
	case f.known && f.gen == ev.FDGen:
		return f.file, true
	case f.prev != nil && f.prev.gen == ev.FDGen:
		return f.prev.file, true
	}
	return 0, false
}

// first reports whether ev, on the number of a copy no event has named
// yet, is the copy's own. Not so are the late events of what the number
// held before: an older generation, folded calls that began before the
// copy was made, and the last states of a closed socket, which have a conn
// id where an opened file's events have none.
func (f *fdAcc) first(ev *schema.Event) bool {
	last := uint32(0) // an fd older than the trace: never a copy's
	if f.prev != nil {
		last = f.prev.gen
	}
	return ev.FDGen > last && ev.BootNS >= f.made && ev.ConnID == ""
}

// hold makes f the live instance of fd number n. An open number holds one
// tracked entry (fdEvent gives it back on close), so f takes one only on a
// closed number — false when there is none left — and takes over that of
// the instance it replaces: a dup2's target, or one whose close was lost.
func (c *Collector) hold(p *procAcc, n int32, f *fdAcc) bool {
	old := p.fds[n]
	switch {
	case old == nil && !c.take():
		return false
	case old != nil && old.known:
		old.prev, f.prev = nil, old
	}
	p.fds[n] = f
	return true
}

// forget ends what fd number n names, if anything, and returns its
// tracked entry.
func (c *Collector) forget(p *procAcc, n int32) {
	if _, open := p.fds[n]; open {
		delete(p.fds, n)
		c.tracked--
	}
}

// dup follows a call that copied ev's fd (copiesFD): the number it
// returned names the same file from then on, or none the rollup knows if
// the old fd does not either. False when the cap leaves no room for it.
func (c *Collector) dup(p *procAcc, ev *schema.Event, method string) bool {
	n := int32(ev.Ret)
	i, ok := p.fdFile(ev)
	if !ok {
		c.forget(p, n)
		return true
	}
	p.files[i].method(method)
	a := ev.Args
	return c.hold(p, n, &fdAcc{file: i, made: ev.BootNS,
		cloexec: (a.Flags != nil && *a.Flags&oCloexec != 0) || (a.Cmd != nil && *a.Cmd == fDupFDCloexec)})
}

// exec forgets the close-on-exec copies no event has named yet: the exec
// closed them, and the next event on their number is the new program's. A
// known generation needs no such care, as no other instance has it.
func (c *Collector) exec(p *procAcc) {
	for n, f := range p.fds {
		if f.cloexec && !f.known {
			c.forget(p, n)
		}
	}
}

// copiesFD reports whether ev made a copy of its fd, whose number is its
// ret. A failed call made none, nor did a dup2 onto itself.
func copiesFD(ev *schema.Event) bool {
	if ev.Ret < 0 || ev.Ret == int64(ev.FD) {
		return false
	}
	switch ev.Event {
	case schema.KindDup, schema.KindDup2, schema.KindDup3:
		return true
	case schema.KindFcntl:
		return ev.Args.Cmd != nil && (*ev.Args.Cmd == fDupFD || *ev.Args.Cmd == fDupFDCloexec)
	}
	return false
}
