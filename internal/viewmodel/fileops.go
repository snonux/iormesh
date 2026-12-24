package viewmodel

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strconv"

	"git.buetow.org/iormesh/internal/schema"
)

// oCreat is O_CREAT: an open that may create its file says "create".
const oCreat = 0o100

// fileVerb names what a file kind does to the path it names (args.path,
// and args.new_path for the two-path kinds); fdVerb what an fd kind
// does to the file its fd was opened from. Kinds in neither — stats,
// readlink, xattr reads, close — change nothing and read no data, so a
// thread's story leaves them out. Every name here is metadata; no
// payload is ever read.
var (
	fileVerb = map[string]string{
		schema.KindOpen: "open", schema.KindOpenat: "open", schema.KindOpenat2: "open",
		schema.KindCreat: "create", schema.KindMkdir: "mkdir", schema.KindMkdirat: "mkdir",
		schema.KindMknod: "mknod", schema.KindMknodat: "mknod", schema.KindRmdir: "rmdir",
		schema.KindUnlink: "unlink", schema.KindUnlinkat: "unlink",
		schema.KindRename: "rename", schema.KindRenameat: "rename", schema.KindRenameat2: "rename",
		schema.KindLink: "link", schema.KindLinkat: "link",
		schema.KindSymlink: "symlink", schema.KindSymlinkat: "symlink",
		schema.KindTruncate: "truncate", schema.KindUtime: "touch", schema.KindUtimes: "touch",
		schema.KindFutimesat: "touch", schema.KindUtimensat: "touch",
		schema.KindChmod: "chmod", schema.KindFchmodat: "chmod", schema.KindFchmodat2: "chmod",
		schema.KindChown: "chown", schema.KindLchown: "chown", schema.KindFchownat: "chown",
		schema.KindSetxattr: "setxattr", schema.KindLsetxattr: "setxattr",
		schema.KindRemovexattr: "removexattr", schema.KindLremovexattr: "removexattr",
	}
	fdVerb = map[string]string{
		schema.KindRead: "read", schema.KindPread64: "read", schema.KindReadv: "read",
		schema.KindPreadv: "read", schema.KindPreadv2: "read",
		schema.KindWrite: "write", schema.KindPwrite64: "write", schema.KindWritev: "write",
		schema.KindPwritev: "write", schema.KindPwritev2: "write",
		schema.KindFtruncate: "truncate", schema.KindFallocate: "fallocate",
		schema.KindFchmod: "chmod", schema.KindFchown: "chown",
		schema.KindFsetxattr: "setxattr", schema.KindFremovexattr: "removexattr",
	}
	// opens create the fd instances the fd kinds name.
	opens = map[string]bool{schema.KindOpen: true, schema.KindOpenat: true,
		schema.KindOpenat2: true, schema.KindCreat: true}
)

// File is the second read: it follows the fds of the processes that
// served a kept request and records the file work of their threads
// inside those requests' spans. Call it for every event, in each
// segment's order, after Plan.
//
// A call repeating the op right before it — the same thread, verb, path
// and outcome, only the offset differing, with no client request of the
// span started in between — folds into that op as one more call
// (fileOp.fold): on a real host a JVM's serving thread loads classes
// from its runtime image on the first request, hundreds of reads of
// lib/modules back to back, and step by step they would push the
// declared story past MaxSteps (task vg4; docs/milestones.md M5 "Sequence
// view"). The fold keeps the order exact and counts every call, so nothing is
// hidden; the per-request cap counts ops after folding.
//
// "The same outcome" is success, or failure with the same errno: return
// values and byte counts may differ, so a short read or the read that
// hits EOF folds with the reads before it.
func (r *Recorder) File(o Origin, ev *schema.Event) {
	if ev.PID == 0 || !r.procs[procKey{ev.HostID, ev.PID, ev.PIDInc}] {
		return
	}
	r.trackFD(ev)
	if ev.Args.Unsampled != nil {
		return // sums of many threads' calls: no one request's step
	}
	srv, ok := r.within(ev)
	if !ok {
		return
	}
	path, base, label, ok := r.describe(ev)
	if !ok {
		return
	}
	thread, carrier, stack := javaOf(ev)
	key := runKey{base: base, thread: thread, carrier: carrier}
	if r.moreOps[srv] > 0 {
		r.drop(srv, key, ev.WallNS)
		return
	}
	if ops := r.ops[srv]; len(ops) > 0 {
		if last := &ops[len(ops)-1]; last.runKey == key && !r.callBetween(srv, last.last, ev.WallNS) {
			last.fold(ev)
			return
		}
	}
	if len(r.ops[srv]) >= MaxSteps {
		r.drop(srv, key, ev.WallNS)
		return
	}
	r.ops[srv] = append(r.ops[srv], fileOp{runKey: key, org: r.origin(o), seq: ev.Seq, lastSeq: ev.Seq,
		at: ev.WallNS, last: ev.WallNS, path: path, label: label, count: 1, bytes: ev.Bytes,
		latency: ev.LatencyNS, stack: stack})
}

// drop counts a call past server request srv's cap. MoreSteps counts
// steps, so the calls cut fold as the kept ones do: only a call that
// starts a new run is one more step. Once anything is cut no call folds
// into a kept op either — it would join that op across the calls cut
// between them.
func (r *Recorder) drop(srv int, key runKey, at uint64) {
	d, ok := r.dropped[srv]
	if !ok || d.runKey != key || r.callBetween(srv, d.last, at) {
		r.moreOps[srv]++
		d.runKey = key
	}
	d.last = at
	r.dropped[srv] = d
}

// fold adds ev to op as one more call of its run: bytes and latency
// summed, the label without the first call's offset. The first call
// stays the op's instant, stack and raw event (its Ref); the last call
// is kept as lastSeq and last, which bound the run for a query.
func (op *fileOp) fold(ev *schema.Event) {
	op.count++
	op.bytes += ev.Bytes
	op.latency += ev.LatencyNS
	op.last, op.lastSeq = ev.WallNS, ev.Seq
	op.label = op.base
}

// callBetween reports whether a client request of server request srv
// starts in [from, to): the emitter places an op at or before a call's
// start ahead of that call (emitter.body), so a run folded across the
// start would move its later calls before the request they followed.
func (r *Recorder) callBetween(srv int, from, to uint64) bool {
	kids := r.links.children[srv] // in start order
	i := sort.Search(len(kids), func(i int) bool { return r.reqs[kids[i]].start >= from })
	return i < len(kids) && r.reqs[kids[i]].start < to
}

// trackFD keeps the path each open fd instance was opened from, until
// its close. The table is capped (maxOpenFiles): a trace opening
// millions of files without closing them must not grow it unbounded.
func (r *Recorder) trackFD(ev *schema.Event) {
	k := fdKey{procKey{ev.HostID, ev.PID, ev.PIDInc}, ev.FD, ev.FDGen}
	switch {
	case opens[ev.Event] && ev.Ret >= 0 && ev.Args.Path != nil && len(r.fds) < maxOpenFiles:
		r.fds[k] = *ev.Args.Path
	case ev.Event == schema.KindClose:
		delete(r.fds, k)
	}
}

// within finds the kept server request of ev's thread whose span holds
// ev's start. Spans of one thread do not overlap unless requests nest,
// so the last one starting no later than ev is the one to check.
func (r *Recorder) within(ev *schema.Event) (int, bool) {
	ws := r.wanted[threadOf(ev)]
	n := sort.Search(len(ws), func(i int) bool { return r.reqs[ws[i]].start > ev.WallNS })
	if n == 0 {
		return 0, false
	}
	q := r.reqs[ws[n-1]]
	return ws[n-1], ev.WallNS <= q.end
}

// describe labels a file event: "read /etc/orders.conf @0", "rename a
// -> b", with the error when the call failed: its errno name, or the
// negative number when the kernel's number has none (empty err), as the
// report's file ops show it (task yx4). path is the file it names
// (the first of two); base is the label without the offset: what a run
// of repeated calls folds on (File). Socket and pipe I/O, and an fd
// whose open the trace never showed, are no file work it can name.
func (r *Recorder) describe(ev *schema.Event) (path, base, label string, ok bool) {
	offset := ""
	if verb, ok := fileVerb[ev.Event]; ok && ev.Args.Path != nil {
		if opens[ev.Event] && ev.Args.Flags != nil && *ev.Args.Flags&oCreat != 0 {
			verb = "create"
		}
		path = *ev.Args.Path
		base = verb + " " + path
		if ev.Args.NewPath != nil {
			base += " -> " + *ev.Args.NewPath
		}
	} else if verb, ok := fdVerb[ev.Event]; ok && ev.ConnID == "" {
		p, known := r.fds[fdKey{procKey{ev.HostID, ev.PID, ev.PIDInc}, ev.FD, ev.FDGen}]
		if !known {
			return "", "", "", false
		}
		path, base = p, verb+" "+p
		if ev.Args.Offset != nil {
			offset = " @" + strconv.FormatInt(*ev.Args.Offset, 10)
		}
	} else {
		return "", "", "", false
	}
	label = base + offset
	if ev.Ret < 0 {
		errno := " (" + cmp.Or(ev.Err, strconv.FormatInt(ev.Ret, 10)) + ")"
		base, label = base+errno, label+errno
	}
	return path, base, label, true
}

// Methods lists, per session, the method ids the kept conversations'
// stacks name, sorted: the build reads just these from the sessions'
// methods tables.
func (r *Recorder) Methods() map[string][]uint64 {
	want := map[string]map[uint64]bool{}
	add := func(org int, stack []uint64) {
		s := r.origins[org].Session
		if want[s] == nil {
			want[s] = map[uint64]bool{}
		}
		for _, id := range stack {
			want[s][id] = true
		}
	}
	for _, root := range r.kept {
		r.links.walk(root, func(i int) {
			add(r.reqs[i].org, r.reqs[i].stack)
			for _, op := range r.ops[i] {
				add(op.org, op.stack)
			}
		})
	}
	out := map[string][]uint64{}
	for s, ids := range want {
		if len(ids) > 0 {
			out[s] = slices.Sorted(maps.Keys(ids))
		}
	}
	return out
}

// Frame names one method id of a session's table ("class#method(file:
// line)"). An id never named stays a bare "method#<id>" in the model.
func (r *Recorder) Frame(session string, id uint64, frame string) {
	if r.frames[session] == nil {
		r.frames[session] = map[uint64]string{}
	}
	r.frames[session][id] = frame
}
