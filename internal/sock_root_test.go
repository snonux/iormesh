package internal

import (
	"encoding/binary"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.buetow.org/iormesh/internal/types"

	bpf "github.com/aquasecurity/libbpfgo"
)

// These tests need root: they load the real BPF object (the embedded one, or
// IORMESH_BPF_OBJECT), put the connect/accept handlers in their dispatch
// slots behind the raw_syscalls dispatchers, attach
// inet_sock_set_state (a raw tracepoint, decision #71), and read the ring
// buffer. They skip for any other
// user, so `mage test` passes them by; `mage bpfRootTest` runs them as root
// and fails unless each is reported as passed (a skip is not a pass).
//
// They were written before the M1 loader (step 5) and still drive libbpfgo
// directly, attaching only what TCP tracing needs. What
// they prove: the whole object passes the verifier on this kernel; a Go
// net.Dial (a non-blocking connect returning EINPROGRESS, like Java NIO)
// from a PID in target_map yields the connection's 4-tuple from the
// SYN_SENT -> ESTABLISHED transition, attributed to the connecting fd
// although that transition fires in softirq; the accept side yields the
// mirrored tuple as a snapshot record; TCP_CLOSE unregisters both sockets;
// a connect failing before any state transition and an accept of a
// connection reset in the accept queue (plain accept(2), not accept4) leave
// no registration behind; and an empty target_map, or one naming another
// PID, yields nothing. What they do not prove: the
// loader's attach set, IPv6, or anything about Java processes.

// TCP states as the kernel numbers them (include/net/tcp_states.h).
const (
	tcpEstablished = 1
	tcpSynSent     = 2
	tcpClose       = 7
)

// sockSlot is a syscall handler a TCP tuple needs and the dispatch slot it
// takes: its syscall's number in the side's program array and the array's
// traced mirror (dispatch.c).
type sockSlot struct {
	prog, progs, traced string
	nr                  uint32
}

// sockSlots are the syscall handlers a TCP tuple needs. They run as tail
// calls of the raw_syscalls dispatchers, as under the loader
// (internal/bpf/dispatch.go), not attached to their own syscalls:sys_*
// tracepoints: they read the raw_syscalls record, and el9 (Rocky 9.9)
// refuses that attachment with EACCES, so these tests could not run there
// (task if4).
var sockSlots = []sockSlot{
	{"handle_sys_enter_connect", "syscall_enter_progs", "syscall_enter_traced", syscall.SYS_CONNECT},
	{"handle_sys_exit_connect", "syscall_exit_progs", "syscall_exit_traced", syscall.SYS_CONNECT},
	{"handle_sys_exit_accept", "syscall_exit_progs", "syscall_exit_traced", syscall.SYS_ACCEPT},
	{"handle_sys_exit_accept4", "syscall_exit_progs", "syscall_exit_traced", syscall.SYS_ACCEPT4},
}

// sockTracepoints are the programs attached as tracepoints, in order: the
// state tracepoint, then the dispatchers, exit before enter (dispatch.go).
// An empty category is a raw tracepoint (attachSockTracepoint).
var sockTracepoints = [][3]string{
	{"handle_inet_sock_set_state", "", "inet_sock_set_state"},
	{"handle_raw_sys_exit", "raw_syscalls", "sys_exit"},
	{"handle_raw_sys_enter", "raw_syscalls", "sys_enter"},
}

// targetTraced is the word of a TRACED entry with an unknown start
// (IORMESH_WORD(IORMESH_STATE_TRACED, 0), maps.h), which filter() traces.
const targetTraced = 2 << 62

// targetValue mirrors struct iormesh_target (maps.h): 16 bytes, no padding.
// The map update copies the map's full value size from the pointer it is
// given, so the value written must be exactly this struct: a narrower Go
// value would have the kernel read the bytes after it - heap garbage that
// now and then made state something other than TRACED, and filter() then
// dropped every syscall of the test process (task ld4).
type targetValue struct {
	Word uint64
	Gap  uint32
	Pad  uint32
}

// sockTracer is the loaded object with the ring buffer drained into events.
type sockTracer struct {
	module *bpf.Module
	events chan []byte
}

func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root to load BPF programs (run `mage bpfRootTest`)")
	}
}

// newSockTracer loads the full object, fills sockSlots, attaches
// sockTracepoints and starts polling event_map. Everything is released at
// test cleanup.
func newSockTracer(t *testing.T) *sockTracer {
	t.Helper()
	// libbpf logs every CO-RE relocation of ~1500 programs at debug level;
	// warnings (a verifier rejection among them) are all a failure needs.
	bpf.SetLoggerCbs(bpf.Callbacks{LogFilters: []func(int, string) bool{
		func(level int, _ string) bool { return level > bpf.LibbpfWarnLevel },
	}})
	module, step, err := LoadBPFModule()
	if err != nil {
		t.Fatalf("%s: %v", step, err)
	}
	t.Cleanup(module.Close)
	if err := module.BPFLoadObject(); err != nil {
		t.Fatalf("load BPF object: %v", err)
	}
	for _, slot := range sockSlots {
		fillSlot(t, module, slot)
	}
	for _, tp := range sockTracepoints {
		p, err := module.GetProgram(tp[0])
		if err != nil {
			t.Fatalf("program %s: %v", tp[0], err)
		}
		if err := attachSockTracepoint(p, tp[1], tp[2]); err != nil {
			t.Fatalf("attach %s to %s:%s: %v", tp[0], tp[1], tp[2], err)
		}
	}
	tr := &sockTracer{module: module, events: make(chan []byte, 4096)}
	rb, err := module.InitRingBuf("event_map", tr.events)
	if err != nil {
		t.Fatalf("ring buffer: %v", err)
	}
	rb.Poll(50)
	t.Cleanup(rb.Close)
	return tr
}

// attachSockTracepoint attaches p to the classic tracepoint
// category:event, or with an empty category to the raw tracepoint event,
// as the loader's attachTracepoint does.
func attachSockTracepoint(p *bpf.BPFProg, category, event string) error {
	var err error
	if category == "" {
		_, err = p.AttachRawTracepoint(event)
	} else {
		_, err = p.AttachTracepoint(category, event)
	}
	return err
}

// fillSlot stores slot's program in its program array and marks the slot
// traced, as the loader's attachSlot does.
func fillSlot(t *testing.T, module *bpf.Module, slot sockSlot) {
	t.Helper()
	prog, err := module.GetProgram(slot.prog)
	if err != nil {
		t.Fatalf("program %s: %v", slot.prog, err)
	}
	fd, on := uint32(prog.FileDescriptor()), uint32(1)
	for name, value := range map[string]*uint32{slot.progs: &fd, slot.traced: &on} {
		m, err := module.GetMap(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := m.Update(unsafe.Pointer(&slot.nr), unsafe.Pointer(value)); err != nil {
			t.Fatalf("fill %s slot %d with %s: %v", name, slot.nr, slot.prog, err)
		}
	}
}

// setTarget inserts (on) or removes the tgid from target_map. An insert
// sets the tgid's target hint bit first, as internal/bpf's AddTarget does:
// filter() looks target_map up only behind a set bit (targethint.c).
func (tr *sockTracer) setTarget(t *testing.T, tgid uint32, on bool) {
	t.Helper()
	targets, err := tr.module.GetMap("target_map")
	if err != nil {
		t.Fatalf("target_map: %v", err)
	}
	if !on {
		if err := targets.DeleteKey(unsafe.Pointer(&tgid)); err != nil {
			t.Fatalf("remove %d from target_map: %v", tgid, err)
		}
		return
	}
	traced := targetValue{Word: targetTraced}
	if size := int(unsafe.Sizeof(traced)); targets.ValueSize() != size {
		t.Fatalf("target_map value is %d bytes, targetValue %d", targets.ValueSize(), size)
	}
	tr.setHint(t, tgid)
	if err := targets.Update(unsafe.Pointer(&tgid), unsafe.Pointer(&traced)); err != nil {
		t.Fatalf("add %d to target_map: %v", tgid, err)
	}
}

// setHint sets tgid's target hint bit as the loader does: a test run of
// iormesh_user_op with IORMESH_OP_HINT (1) and its four u64 arguments
// (userop.c).
func (tr *sockTracer) setHint(t *testing.T, tgid uint32) {
	t.Helper()
	prog, err := tr.module.GetProgram("iormesh_user_op")
	if err != nil {
		t.Fatalf("iormesh_user_op: %v", err)
	}
	ctx := binary.NativeEndian.AppendUint64(nil, 1)
	ctx = binary.NativeEndian.AppendUint64(ctx, uint64(tgid))
	ctx = binary.NativeEndian.AppendUint64(ctx, 0)
	ctx = binary.NativeEndian.AppendUint64(ctx, 0)
	opts := bpf.RunOpts{CtxIn: ctx, CtxSizeIn: uint32(len(ctx))}
	if err := prog.Run(&opts); err != nil || opts.RetVal != 1 {
		t.Fatalf("set target hint of %d: %d, %v", tgid, opts.RetVal, err)
	}
}

// ownerRegistered reports whether sock_owner_map holds an entry for sk.
func (tr *sockTracer) ownerRegistered(t *testing.T, sk uint64) bool {
	t.Helper()
	owners, err := tr.module.GetMap("sock_owner_map")
	if err != nil {
		t.Fatalf("sock_owner_map: %v", err)
	}
	_, err = owners.GetValue(unsafe.Pointer(&sk))
	return err == nil
}

// entries returns the number of entries in the named map.
func (tr *sockTracer) entries(t *testing.T, name string) int {
	t.Helper()
	m, err := tr.module.GetMap(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	it := m.Iterator()
	n := 0
	for it.Next() {
		n++
	}
	if err := it.Err(); err != nil {
		t.Fatalf("iterate %s: %v", name, err)
	}
	return n
}

// waitTCPState returns the first tcp_state_event that match accepts, or nil
// after timeout. Records of other types (the attached syscall handlers'
// own) are skipped.
func (tr *sockTracer) waitTCPState(timeout time.Duration, match func(*types.TcpStateEvent) bool) *types.TcpStateEvent {
	deadline := time.After(timeout)
	for {
		select {
		case raw := <-tr.events:
			if len(raw) < 4 || binary.LittleEndian.Uint32(raw) != types.TCP_STATE_EVENT {
				continue
			}
			ev := types.NewTcpStateEvent(raw)
			if ev == nil {
				continue
			}
			if match(ev) {
				return ev
			}
		case <-deadline:
			return nil
		}
	}
}

// loopbackPair is one connection over 127.0.0.1, both ends in this process.
type loopbackPair struct {
	client, server         *net.TCPConn
	clientFd, serverFd     int32
	clientPort, serverPort uint32
}

// dialLoopback listens on an ephemeral port and connects to it. Go's
// net.Dial connects non-blocking and waits for writability: the connect
// syscall itself returns EINPROGRESS, as a Java NIO connect does.
func dialLoopback(t *testing.T) *loopbackPair {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan *net.TCPConn, 1)
	go func() {
		c, err := ln.AcceptTCP()
		if err != nil {
			accepted <- nil
			return
		}
		accepted <- c
	}()
	client, err := net.DialTCP("tcp4", nil, ln.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	server := <-accepted
	if server == nil {
		t.Fatal("accept failed")
	}
	p := &loopbackPair{client: client, server: server,
		clientPort: uint32(client.LocalAddr().(*net.TCPAddr).Port),
		serverPort: uint32(ln.Addr().(*net.TCPAddr).Port)}
	p.clientFd, p.serverFd = connFd(t, client), connFd(t, server)
	return p
}

// connFd returns the descriptor number behind c.
func connFd(t *testing.T, c *net.TCPConn) int32 {
	t.Helper()
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatalf("syscall conn: %v", err)
	}
	var fd int32
	if err := raw.Control(func(f uintptr) { fd = int32(f) }); err != nil {
		t.Fatalf("control: %v", err)
	}
	return fd
}

func (p *loopbackPair) close() {
	_ = p.client.Close()
	_ = p.server.Close()
}

// isLoopbackV4 reports whether ev's addresses are both 127.0.0.1 over IPv4,
// with the unused 12 bytes zeroed (the record is zeroed before filling).
func isLoopbackV4(ev *types.TcpStateEvent) bool {
	want := [16]byte{127, 0, 0, 1}
	return ev.Family == syscall.AF_INET && ev.Saddr == want && ev.Daddr == want
}

// TestSockLoopbackConnectTuple: both ends of a loopback connection of a
// target PID are reported with their 4-tuple, owner pid and fd, and both
// sockets are unregistered once they reach TCP_CLOSE.
func TestSockLoopbackConnectTuple(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	pid := uint32(os.Getpid())
	tr.setTarget(t, pid, true)

	p := dialLoopback(t)
	client := tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Oldstate == tcpSynSent && ev.Newstate == tcpEstablished &&
			ev.Sport == p.clientPort && ev.Dport == p.serverPort
	})
	if client == nil {
		t.Fatalf("no SYN_SENT -> ESTABLISHED record for 127.0.0.1:%d -> :%d", p.clientPort, p.serverPort)
	}
	checkOwner(t, "client", client, pid, p.clientFd)
	server := tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Oldstate == types.TCP_STATE_SNAPSHOT && ev.Sport == p.serverPort && ev.Dport == p.clientPort
	})
	if server == nil {
		t.Fatalf("no accept snapshot for 127.0.0.1:%d <- :%d", p.serverPort, p.clientPort)
	}
	checkOwner(t, "server", server, pid, p.serverFd)
	if server.Newstate != tcpEstablished {
		t.Errorf("accept snapshot state = %d, want ESTABLISHED", server.Newstate)
	}
	if client.Sk == server.Sk {
		t.Errorf("both ends report the same socket %#x", client.Sk)
	}
	closed := checkClosed(t, tr, p, client.Sk, server.Sk)
	checkCloseTuple(t, "client", closed[client.Sk], p.clientPort, p.serverPort)
	checkCloseTuple(t, "server", closed[server.Sk], p.serverPort, p.clientPort)
}

// checkCloseTuple checks that ev, a socket's TCP_CLOSE record (nil when
// none came, which checkClosed has reported), still names the connection:
// the loopback addresses and both ports. The kernel has cleared the
// socket's local port number (skc_num) by the time it reports TCP_CLOSE for
// a port the application did not bind, so the handler has to read the port
// from where the tracepoint's own record takes it (iormesh_read_inet_tuple,
// internal/c/sock.c; decision #71).
func checkCloseTuple(t *testing.T, side string, ev *types.TcpStateEvent, sport, dport uint32) {
	t.Helper()
	if ev == nil {
		return
	}
	if !isLoopbackV4(ev) || ev.Sport != sport || ev.Dport != dport {
		t.Errorf("%s: the TCP_CLOSE record names family=%d %v:%d -> %v:%d, want 127.0.0.1:%d -> 127.0.0.1:%d",
			side, ev.Family, ev.Saddr, ev.Sport, ev.Daddr, ev.Dport, sport, dport)
	}
}

// checkOwner checks that ev is attributed to pid/fd and carries a loopback
// IPv4 tuple.
func checkOwner(t *testing.T, side string, ev *types.TcpStateEvent, pid uint32, fd int32) {
	t.Helper()
	if ev.Pid != pid || ev.Fd != fd {
		t.Errorf("%s: owner pid=%d fd=%d, want pid=%d fd=%d", side, ev.Pid, ev.Fd, pid, fd)
	}
	if !isLoopbackV4(ev) {
		t.Errorf("%s: family=%d saddr=%v daddr=%v, want 127.0.0.1 both ends", side, ev.Family, ev.Saddr, ev.Daddr)
	}
	if ev.SchemaVersion != types.TCP_STATE_EVENT_SCHEMA_VERSION || ev.Sk == 0 {
		t.Errorf("%s: schema=%d sk=%#x", side, ev.SchemaVersion, ev.Sk)
	}
	if want := ownNetNS(t); ev.Netns != want {
		t.Errorf("%s: network namespace %d, want %d", side, ev.Netns, want)
	}
}

// ownNetNS is the inode of this process's network namespace, which names
// the namespace (decision #45).
func ownNetNS(t *testing.T) uint32 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat("/proc/self/ns/net", &st); err != nil {
		t.Fatalf("own network namespace: %v", err)
	}
	return uint32(st.Ino)
}

// checkClosed closes both ends and waits for each socket's TCP_CLOSE record,
// after which sock_owner_map must have forgotten it. It returns the
// TCP_CLOSE records it saw, by socket.
func checkClosed(t *testing.T, tr *sockTracer, p *loopbackPair, sks ...uint64) map[uint64]*types.TcpStateEvent {
	t.Helper()
	p.close()
	pending, closed := map[uint64]bool{}, map[uint64]*types.TcpStateEvent{}
	for _, sk := range sks {
		pending[sk] = true
	}
	tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		if ev.Newstate == tcpClose && pending[ev.Sk] {
			delete(pending, ev.Sk)
			closed[ev.Sk] = ev
		}
		return len(pending) == 0
	})
	for sk := range pending {
		t.Errorf("no TCP_CLOSE record for socket %#x", sk)
	}
	for _, sk := range sks {
		if tr.ownerRegistered(t, sk) {
			t.Errorf("socket %#x still in sock_owner_map after TCP_CLOSE", sk)
		}
	}
	return closed
}

// TestSockNonTargetPidNoEvents: with target_map empty, and then naming
// another PID, a loopback connection of this process yields no tcp_state
// record at all.
// A second connection after adding this PID is the positive control: it
// shows the same tracer would have reported the first one.
func TestSockNonTargetPidNoEvents(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	pid := uint32(os.Getpid())
	expectNoRecords(t, tr, pid, "empty target_map")
	tr.setTarget(t, uint32(os.Getppid()), true)
	expectNoRecords(t, tr, pid, "target_map naming another PID")

	tr.setTarget(t, pid, true)
	p := dialLoopback(t)
	defer p.close()
	if tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Pid == pid && ev.Sport == p.clientPort && ev.Newstate == tcpEstablished
	}) == nil {
		t.Fatal("positive control: no record once this PID is a target")
	}
}

// expectNoRecords makes a loopback connection that must yield no
// tcp_state record and no socket registration.
func expectNoRecords(t *testing.T, tr *sockTracer, pid uint32, phase string) {
	t.Helper()
	ignored := dialLoopback(t)
	ignored.close()
	stray := tr.waitTCPState(time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Pid == pid || ev.Sport == ignored.clientPort || ev.Sport == ignored.serverPort
	})
	if stray != nil {
		t.Fatalf("%s: non-target PID reported: %v", phase, stray)
	}
	if n := tr.entries(t, "sock_owner_map"); n != 0 {
		t.Fatalf("%s: sock_owner_map holds %d entries, want 0", phase, n)
	}
}

// TestSockFailedConnectUnregisters: a connect that fails before the kernel
// sets SYN_SENT (ENETUNREACH for the broadcast address) has no state
// transition, and neither has the close that follows; the connect exit
// must drop the registration, or a later socket reusing the freed struct
// sock's address would be attributed to this pid/fd.
func TestSockFailedConnectUnregisters(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	tr.setTarget(t, uint32(os.Getpid()), true)

	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	err = syscall.Connect(fd, &syscall.SockaddrInet4{Port: 9, Addr: [4]byte{255, 255, 255, 255}})
	if err != syscall.ENETUNREACH {
		_ = syscall.Close(fd)
		t.Fatalf("connect to 255.255.255.255 = %v, want ENETUNREACH (the early-failure path)", err)
	}
	if n := tr.entries(t, "sock_owner_map"); n != 0 {
		t.Errorf("after the failed connect sock_owner_map holds %d entries, want 0", n)
	}
	if err := syscall.Close(fd); err != nil {
		t.Fatalf("close: %v", err)
	}
	if n := tr.entries(t, "sock_owner_map"); n != 0 {
		t.Errorf("after close sock_owner_map holds %d entries, want 0", n)
	}
	if n := tr.entries(t, "connect_sock_map"); n != 0 {
		t.Errorf("connect_sock_map holds %d entries after the exit, want 0", n)
	}
}

// TestSockResetBeforeAcceptNotRegistered: a connection the peer resets while
// it waits in the accept queue is TCP_CLOSE when accept(2) returns it and
// never transitions again. Its snapshot is still reported (state
// TCP_CLOSE), but it must not be registered. The accept is the raw
// accept(2) syscall, so sys_exit_accept is exercised (Go's own accepts use
// accept4).
func TestSockResetBeforeAcceptNotRegistered(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	tr.setTarget(t, uint32(os.Getpid()), true)
	lfd, port := rawListener(t)

	client, err := net.DialTCP("tcp4", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	clientPort := uint32(client.LocalAddr().(*net.TCPAddr).Port)
	_ = client.SetLinger(0) // close sends RST instead of FIN
	_ = client.Close()
	time.Sleep(100 * time.Millisecond) // let the RST reach the queued child

	nfd, _, errno := syscall.Syscall(syscall.SYS_ACCEPT, uintptr(lfd), 0, 0)
	if errno != 0 {
		t.Fatalf("accept: %v", errno)
	}
	defer func() { _ = syscall.Close(int(nfd)) }()
	snap := tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Oldstate == types.TCP_STATE_SNAPSHOT && ev.Dport == clientPort
	})
	if snap == nil {
		t.Fatal("no accept snapshot from accept(2)")
	}
	if snap.Newstate != tcpClose || snap.Fd != int32(nfd) {
		t.Errorf("snapshot state=%d fd=%d, want TCP_CLOSE fd=%d", snap.Newstate, snap.Fd, nfd)
	}
	if n := tr.entries(t, "sock_owner_map"); n != 0 {
		t.Errorf("sock_owner_map holds %d entries, want 0 (reset child registered?)", n)
	}
}

// rawListener returns a listening IPv4 loopback socket made with raw
// syscalls (closed at cleanup) and its port.
func rawListener(t *testing.T) (int, uint32) {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := syscall.Listen(fd, 8); err != nil {
		t.Fatalf("listen: %v", err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatalf("getsockname: %v", err)
	}
	return fd, uint32(sa.(*syscall.SockaddrInet4).Port)
}
