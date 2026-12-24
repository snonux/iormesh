package correlate

import (
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// markerRoot is the reserved, never-existing directory the workload opens
// to bracket a scenario (workload/src/iormesh/workload/Marker.java).
const markerRoot = "/iormesh-marker/"

// shape is the record layout an enter came in, which decides how its exit
// becomes an event: the layout says which arguments the enter carries.
type shape uint8

const (
	shapeFd   shape = iota // fd_event and its widened forms: one fd argument
	shapeOpen              // open_event: dirfd, path, flags; returns an fd
	shapePath              // path_event: dirfd, path, flags (files.go)
	shapeName              // name_event: two dirfd/path pairs (files.go)
	// shapeIPC: the M2 step 7 records with their own layout — pipe and
	// socketpair, kill's null_event, epoll_ctl, the poll waits, epoll
	// create (ipc.go). bind, sendto, recvfrom, the msghdr calls (task
	// oh4) and the zero-copy calls are plain fd records and stay shapeFd.
	shapeIPC
)

// enter is a syscall enter waiting for its exit on the same thread. A
// thread runs one syscall at a time, so the tid alone keys it. fd is the
// fd argument, or the dirfd of the path shapes; newDirfd and newPath are
// the second name of a name_event. flags holds the syscall's flags (open,
// accept4, dup3, the peekable receives) or fcntl's command, arg fcntl's
// third argument. fd2 is a
// second descriptor (a pipe's write end, epoll_ctl's target); addr and sig
// are the side records of M2 step 7 that arrived while the call ran
// (sock_addr_event, signal_event), nil when none did.
type enter struct {
	name     string // syscall name, e.g. "openat"
	shape    shape
	time     uint64
	pid      uint32
	fd       int32
	newDirfd int32
	path     string
	newPath  string
	// pathKnown is false when the path read faulted or was cut (and no
	// fixup came yet): an empty path then is unknown, not
	// AT_EMPTY_PATH's "the fd itself".
	pathKnown bool
	flags     int32
	arg       uint64
	fd2       int32
	addr      *sockAddr
	sig       *sigInfo
	// 120 bytes; keep it at most 128: a Go map stores larger values out
	// of line, one allocation per insert, and c.enters takes one per
	// call. Two tcp_seq fields here (task xe4) cost +17 % tracer
	// instructions per event on the burst that way, so the exit's
	// sequence number goes to exitSeq as arguments instead.
}

func (c *Correlator) enterOpen(r *types.OpenEvent) {
	c.advance(r.Time)
	p := c.proc(r.Pid)
	if comm := types.StringValue(r.Comm[:]); comm != "" && p.comm == "" {
		p.comm = comm
	}
	c.enters[r.Tid] = enter{name: r.TraceId.Name(), shape: shapeOpen, time: r.Time,
		pid: r.Pid, fd: r.Dirfd, path: pathIfRead(r.Filename[:], r.FilenameStatus),
		pathKnown: pathRead(r.FilenameStatus), flags: r.Flags}
}

// pathRead reports whether an enter record holds its path: the read did
// not fault, and the path was not longer than the record's field.
func pathRead(status uint32) bool {
	return status != types.PATH_READ_FAILED && status != types.PATH_READ_CUT
}

// pathIfRead is an enter record's path, or "" for one that is not the whole
// path: a cut path names another file, or none.
func pathIfRead(name []byte, status uint32) string {
	if !pathRead(status) {
		return ""
	}
	return types.StringValue(name)
}

// fixupName applies the path the BPF side read at sys_exit after the
// enter-time read faulted or did not fit the enter record. It is submitted
// before the exit record, so the enter is still pending (filter.c,
// ior_emit_name_fixup). The second slot is a name_event's new name.
func (c *Correlator) fixupName(tid uint32, id types.TraceId, slot uint32, name []byte) {
	en, ok := c.enters[tid]
	if !ok || en.name != id.Name() {
		return
	}
	switch slot {
	case types.OPEN_NAME_FIXUP_SLOT_FIRST:
		en.path, en.pathKnown = types.StringValue(name), true
	case types.OPEN_NAME_FIXUP_SLOT_SECOND:
		en.newPath = types.StringValue(name)
	default:
		return
	}
	c.enters[tid] = en
}

// enterFd keeps an fd call's descriptor and, for the receives that take
// flags (recvfrom, recvmsg, recvmmsg: fd_size_event's flags word), their
// flags, whose MSG_PEEK the exit marks (socketFdDetail, task ok4). The
// word means nothing for any other kind: an fd_size_event of the xattr
// reads writes 0, and an older object left padding there.
func (c *Correlator) enterFd(r *types.FdEvent) {
	c.advance(r.Time)
	name := r.TraceId.Name()
	en := enter{name: name, shape: shapeFd, time: r.Time, pid: r.Pid, fd: r.Fd}
	if schema.IsPeekable(name) {
		en.flags = int32(r.Flags)
	}
	c.enters[r.Tid] = en
}

// accept handles both halves: the enter carries nothing the exit needs
// but its start time; the exit's ret is the new fd.
func (c *Correlator) accept(r *types.AcceptEvent) {
	c.advance(r.Time)
	if r.EventType == types.ENTER_ACCEPT_EVENT {
		c.enters[r.Tid] = enter{name: r.TraceId.Name(), time: r.Time, pid: r.Pid,
			fd: schema.NoFD, flags: r.Flags}
		return
	}
	c.exit(r.Tid, r.TraceId.Name(), r.Ret, r.Time)
}

func (c *Correlator) exitRet(r *types.RetEvent) {
	c.advance(r.Time)
	c.exit(r.Tid, r.TraceId.Name(), r.Ret, r.Time)
}

// exit pairs an exit with its thread's pending enter and queues the event.
// An exit without a matching enter is counted, not guessed at.
func (c *Correlator) exit(tid uint32, name string, ret int64, at uint64) {
	c.exitSeq(tid, name, ret, at, 0, 0)
}

// exitSeq is exit for an exit record that may carry a TCP sequence number
// (a tcp_seq_event, streamseq.go): seqSk is its socket, 0 for none.
func (c *Correlator) exitSeq(tid uint32, name string, ret int64, at uint64, seqSk uint64, seq uint32) {
	var ev schema.Event
	sock, ok := c.pair(&ev, tid, name, ret, at)
	if !ok {
		return
	}
	if seqSk != 0 {
		c.streamSeq(&ev, sock, seqSk, seq)
	}
	c.enqueue(ev, sock)
}

// pair pairs an exit with its thread's pending enter and fills ev from
// both (base, syscallDetail). It returns the socket the event acts on and
// false when there is no event to emit: the exit came without its enter
// (counted, not guessed at) or the detail dropped it. The exit records
// that carry more than a ret (tcp_seq_event, mmsg_event) add theirs to ev
// before it is queued.
//
// A consumed enter is not deleted but left as a spent one (an empty
// name), so the thread keeps its entry: an exit of a thread with no
// entry at all is the thread's first syscall record, a call begun
// before the thread was traced (decision #63, counted apart from the
// unpaired exits), and every later exit without its enter is unpaired.
// Updating the entry costs no more than deleting and re-inserting it;
// exitTask drops it with the thread.
func (c *Correlator) pair(ev *schema.Event, tid uint32, name string, ret int64, at uint64) (*sockState, bool) {
	en, ok := c.enters[tid]
	c.enters[tid] = enter{}
	if !ok {
		c.before++
		return nil, false
	}
	if en.name != name {
		c.unpaired++
		return nil, false
	}
	*ev = c.base(en, tid, ret, at)
	return c.syscallDetail(ev, en, ret)
}

// errName is the err of a negative return value: the errno name x/sys
// has for it, or the kernel's name of a restart code (-512 to -514 and
// -516), which x/sys does not list because no program ever gets one
// (decision #76). Any other number without a name leaves err empty.
func errName(ret int64) string {
	if name := schema.RestartName(-ret); name != "" {
		return name
	}
	return unix.ErrnoName(syscall.Errno(-ret))
}

// base fills the envelope fields every syscall event shares.
func (c *Correlator) base(en enter, tid uint32, ret int64, at uint64) schema.Event {
	p := c.proc(en.pid)
	ev := schema.Event{
		SchemaVersion: schema.Version, Project: c.cfg.Host.Project, HostID: c.cfg.Host.ID,
		BootNS: en.time, WallNS: c.wall(en.time), PID: en.pid, PIDInc: p.inc, TID: tid,
		Comm: p.comm, Event: en.name, FD: schema.NoFD, Ret: ret,
		Attribution: schema.AttributionNone,
	}
	if at > en.time {
		ev.LatencyNS = at - en.time
	}
	if ret < 0 {
		ev.Err = errName(ret)
	}
	// Native stacks are opt-in: without them the map is always empty and
	// the length check is all an event pays (decision #25).
	if len(c.stacks) != 0 {
		ev.StackID = c.takeStack(tid, en.time)
	}
	return ev
}

func (c *Correlator) wall(bootNS uint64) uint64 {
	return uint64(int64(bootNS) + c.cfg.WallOffsetNS)
}

// syscallDetail sets the kind-specific fields and updates fd state. It
// returns the socket the event acts on, if any, so the queue can hold the
// event until that socket's conn id is known, and false when the event
// must not be emitted. The shape switch comes first and is an integer
// compare: read and write, the hot kinds, pay for nothing they don't use
// (decision #25). The calls on one fd, the rest, go to fdDetail.
func (c *Correlator) syscallDetail(ev *schema.Event, en enter, ret int64) (*sockState, bool) {
	p := c.proc(en.pid)
	switch en.shape {
	case shapeOpen:
		return nil, c.openDetail(ev, p, en, ret)
	case shapePath:
		return nil, c.pathDetail(ev, p, en, ret)
	case shapeName:
		c.nameDetail(ev, p, en, ret)
		return nil, true
	case shapeIPC:
		return c.ipcDetail(ev, p, en, ret)
	}
	switch en.name {
	case schema.KindAccept, schema.KindAccept4:
		return c.acceptDetail(ev, p, en, ret), true
	}
	return c.fdDetail(ev, p, en, ret), true
}

// fdDetail sets the fields of a call on one fd (read, write, close,
// connect, the socket calls, the other fd calls) and returns the socket
// the event acts on, if any. Every such event is emitted.
func (c *Correlator) fdDetail(ev *schema.Event, p *procState, en enter, ret int64) *sockState {
	// A negative fd (fstat(-1), close(-1): EBADF) names no instance, so
	// the event keeps NoFD and gen 0, as the path and ipc shapes do. Never
	// use() it: the number would enter the table, an exec would close it
	// (survivesExec) and the next call on it would get gen 1 - the
	// schema-invalid "fd_gen 1 without an fd" that ended el9 sessions,
	// where NSS fstat(-1)s in a JVM and again in its spawned child (task
	// mf4). An fd below -1 has no schema form either.
	var sock *sockState
	if en.fd >= 0 {
		ev.FD, ev.FDGen = en.fd, p.use(en.fd)
		sock = p.sockOf[en.fd]
	}
	switch en.name {
	case schema.KindRead, schema.KindWrite:
		if ret > 0 {
			ev.Bytes = uint64(ret)
		}
	case schema.KindClose:
		// Linux releases the fd even when close fails (EINTR, EIO); only
		// EBADF means there was nothing to release.
		if ret != -int64(syscall.EBADF) {
			p.close(en.fd)
			c.dropFlows(p, en.fd)
		}
	case schema.KindConnect:
		sock = c.connectDetail(ev, p, en, sock)
	case schema.KindBind, schema.KindSendto, schema.KindRecvfrom,
		schema.KindSendmsg, schema.KindRecvmsg, schema.KindSendmmsg, schema.KindRecvmmsg,
		schema.KindSendfile64, schema.KindSplice, schema.KindTee, schema.KindCopyFileRange:
		sock = c.socketFdDetail(ev, p, en, ret, sock)
	default:
		c.fdFileDetail(ev, p, en, ret)
	}
	return sock
}

// openDetail turns an open into a file event, or a marker event when it
// targets the reserved marker root. A dirfd-relative path is resolved
// against the dirfd's path when the trace knows it. An open whose path is
// unknown (the read faulted and was not recovered) still creates its fd,
// but is not emitted: schema requires args.path, and a file node "" would
// be a lie.
func (c *Correlator) openDetail(ev *schema.Event, p *procState, en enter, ret int64) bool {
	if name, ok := strings.CutPrefix(en.path, markerRoot); ok && name != "" {
		ev.Event, ev.Args.Marker = schema.KindMarker, &name
		return true
	}
	if ret >= 0 {
		ev.FD, ev.FDGen = int32(ret), p.create(int32(ret), false)
	}
	if en.path == "" {
		c.noPath++
		return false
	}
	path, flags := p.resolve(en.fd, en.path, true), uint32(en.flags)
	ev.Args.Path, ev.Args.Flags = &path, &flags
	if ret >= 0 {
		p.setPath(int32(ret), path)
		p.openCloexec(int32(ret), en.flags)
		c.graph.opened(ev.PID, ev.PIDInc, path)
	}
	return true
}

// acceptDetail registers the accepted fd. A TCP socket was bound by the
// snapshot record the BPF side emits right before the accept exit; an
// AF_UNIX one by its sock_addr record (en.addr), which joins it with the
// connecting client's end (ipc.go). Its close-on-exec state is accept4's
// SOCK_CLOEXEC (accept's enter flags are 0).
func (c *Correlator) acceptDetail(ev *schema.Event, p *procState, en enter, ret int64) *sockState {
	if ret < 0 {
		return nil
	}
	fd := int32(ret)
	ev.FD, ev.FDGen = fd, p.create(fd, true)
	p.openCloexec(fd, en.flags)
	if en.addr != nil {
		return c.unixEnd(p, fd, en, true)
	}
	sock := p.sockOf[fd]
	sock.fillArgs(&ev.Args)
	return sock
}
