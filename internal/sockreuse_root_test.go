package internal

import (
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.buetow.org/iormesh/internal/types"
)

// A sock_owner_map entry that outlives its socket (task if4): the kernel
// skips a tracepoint run whenever another tracing BPF program already runs
// on that CPU, so the TCP_CLOSE record that would have dropped the entry
// can be lost, and the freed struct sock's address then comes back as
// another socket - on the Rocky 9.9 M4 hosts another process's, whose
// whole life was recorded under the dead socket's pid, fd and conn id.
// These tests plant exactly the entry such a lost run leaves behind and
// check that the tracer recognizes it as belonging to an earlier life of
// the struct sock (sock.c, iormesh_sock_owner_stale): no record goes out
// under the stale owner, and the entry is dropped. Root only, like
// sock_root_test.go, whose tracer they reuse.

// sockOwnerValue mirrors struct sock_owner (sock.c): 32 bytes, no padding.
// Start and Check (ownerCheck) are 0 where a test is not about the start:
// the tracer then reads start 0, unknown.
type sockOwnerValue struct {
	Pid   uint32
	Fd    int32
	Ino   uint64
	Start uint64
	Check uint64
}

// ownerCheck mirrors iormesh_owner_check (sock.c).
func ownerCheck(sk uint64, pid uint32, start uint64) uint64 {
	return sk + uint64(pid)*0x9E3779B97F4A7C15 + start*0xC2B2AE3D27D4EB4F
}

// plantOwner writes owner as sk's sock_owner_map entry, as a registration
// whose TCP_CLOSE run the kernel skipped would have left it.
func (tr *sockTracer) plantOwner(t *testing.T, sk uint64, owner sockOwnerValue) {
	t.Helper()
	owners, err := tr.module.GetMap("sock_owner_map")
	if err != nil {
		t.Fatalf("sock_owner_map: %v", err)
	}
	if size := int(unsafe.Sizeof(owner)); owners.ValueSize() != size {
		t.Fatalf("sock_owner_map value is %d bytes, sockOwnerValue %d", owners.ValueSize(), size)
	}
	if err := owners.Update(unsafe.Pointer(&sk), unsafe.Pointer(&owner)); err != nil {
		t.Fatalf("plant owner of %#x: %v", sk, err)
	}
}

// socketIno returns the inode number of the socket file behind c - what
// the registration stores as the owner's generation.
func socketIno(t *testing.T, c *net.TCPConn) uint64 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Fstat(int(connFd(t, c)), &st); err != nil {
		t.Fatalf("fstat: %v", err)
	}
	return st.Ino
}

// drainTCPStates returns the tcp_state records that arrive within quiet of
// each other (the first wait counts too).
func (tr *sockTracer) drainTCPStates(quiet time.Duration) []*types.TcpStateEvent {
	var got []*types.TcpStateEvent
	for {
		ev := tr.waitTCPState(quiet, func(*types.TcpStateEvent) bool { return true })
		if ev == nil {
			return got
		}
		got = append(got, ev)
	}
}

// waitOwnersGone waits, sleeping between looks, until sock_owner_map is
// empty, and fails the test after timeout.
func (tr *sockTracer) waitOwnersGone(t *testing.T, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for tr.entries(t, "sock_owner_map") != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("sock_owner_map holds %d entries after the sockets closed",
				tr.entries(t, "sock_owner_map"))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// reuseSockets is how many target connections TestSockReuseAfterLostClose
// leaves stale entries for, and reuseChurn how many non-target connections
// it then makes to have the slab hand their struct socks out again.
const (
	reuseSockets = 64
	reuseChurn   = 1500
)

// TestSockReuseAfterLostClose: the target's sockets close, their entries
// are planted back as if every TCP_CLOSE run had been skipped, and this
// process - no longer a target - churns loopback connections until the
// slab reuses some of the freed struct socks for them (client, accepted
// child, listener). None of the churn may be recorded, and every reused
// socket's stale entry must be gone. Without the generation check each
// reused socket's life was recorded under the dead socket's owner, the
// M4-9 failure of task lb4.
func TestSockReuseAfterLostClose(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	pid := uint32(os.Getpid())
	tr.setTarget(t, pid, true)

	stale := targetSockets(t, tr, pid)
	tr.waitOwnersGone(t, 5*time.Second)
	tr.setTarget(t, pid, false)
	tr.drainTCPStates(200 * time.Millisecond)
	for sk, owner := range stale {
		tr.plantOwner(t, sk, owner)
	}

	churnLoopback(t, reuseChurn)
	if got := tr.drainTCPStates(500 * time.Millisecond); len(got) != 0 {
		ev := got[0]
		t.Errorf("%d records of non-target sockets under a stale owner, first: sk=%#x pid=%d fd=%d %d->%d port %d->%d",
			len(got), ev.Sk, ev.Pid, ev.Fd, ev.Oldstate, ev.Newstate, ev.Sport, ev.Dport)
	}
	reused := 0
	for sk := range stale {
		if !tr.ownerRegistered(t, sk) {
			reused++
		}
	}
	if reused == 0 {
		t.Fatalf("none of %d freed struct socks was reused by %d connections: the test proved nothing",
			len(stale), reuseChurn)
	}
	t.Logf("%d of %d stale entries met a reused struct sock and were dropped", reused, len(stale))
}

// targetSockets makes reuseSockets loopback connections as a target, closes
// them, and returns each socket's owner as registered: pid, fd and socket
// inode, keyed by struct sock address taken from its records.
func targetSockets(t *testing.T, tr *sockTracer, pid uint32) map[uint64]sockOwnerValue {
	t.Helper()
	inoOfFd := map[int32]uint64{}
	var pairs []*loopbackPair
	for range reuseSockets / 2 {
		p := dialLoopback(t)
		inoOfFd[p.clientFd] = socketIno(t, p.client)
		inoOfFd[p.serverFd] = socketIno(t, p.server)
		pairs = append(pairs, p)
	}
	owners := map[uint64]sockOwnerValue{}
	tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		if ino, ok := inoOfFd[ev.Fd]; ok && ev.Pid == pid {
			owners[ev.Sk] = sockOwnerValue{Pid: pid, Fd: ev.Fd, Ino: ino}
		}
		return len(owners) == reuseSockets
	})
	if len(owners) != reuseSockets {
		t.Fatalf("records name %d sockets, want %d", len(owners), reuseSockets)
	}
	for _, p := range pairs {
		p.close()
	}
	return owners
}

// churnLoopback makes n short loopback connections, one at a time, each
// on a fresh listener so listeners are churned too.
func churnLoopback(t *testing.T, n int) {
	t.Helper()
	for range n {
		dialLoopback(t).close()
	}
}

// The two owners of ownerPairCases. Their pids differ in one bit, and so do
// their starts. Sockets close together in memory can have addresses that
// differ in the same bit.
const (
	ownPid, otherPid     = uint32(4242), uint32(4242 ^ 1<<12)
	ownStart, otherStart = uint64(123456789012345678), uint64(123456789012345678 ^ 1<<13)
)

// ownerPairCase is an owner that a read of the map can give for the socket
// at sk, and the start its records must have. Its fd is 99. Its inode is
// the socket's own, unless noFile is set: the socket is then closed but
// still sending, so it has no file, and the owner has another socket's
// inode, which nothing compares.
type ownerPairCase struct {
	name       string
	noFile     bool
	owner      func(sk uint64) (pid uint32, start, check uint64)
	wantsStart uint64
}

// ownerPairCases are two controls, owners of another socket, and mixes of
// two owners. In the last three, the two values that differ from the
// check's cancel out under a plain XOR of all three.
func ownerPairCases() []ownerPairCase {
	// mix is pid and start with the check of checkPid, checkStart and the
	// address sk ^ skBits.
	mix := func(pid uint32, start uint64, checkPid uint32, checkStart, skBits uint64) func(uint64) (uint32, uint64, uint64) {
		return func(sk uint64) (uint32, uint64, uint64) {
			return pid, start, ownerCheck(sk^skBits, checkPid, checkStart)
		}
	}
	const near = 1 << 11 // another socket's address differs in this bit
	pidBits, startBits := uint64(ownPid^otherPid), ownStart^otherStart
	return []ownerPairCase{
		{"own start", false, mix(ownPid, ownStart, ownPid, ownStart, 0), ownStart},
		{"own start, no file", true, mix(ownPid, ownStart, ownPid, ownStart, 0), ownStart},
		{"start of another owner", false, mix(ownPid, ownStart, ownPid, otherStart, 0), 0},
		{"pid of another owner", false, mix(ownPid, ownStart, otherPid, ownStart, 0), 0},
		{"check of an owner without a start", false, mix(ownPid, ownStart, ownPid, 0, 0), 0},
		{"whole owner of another socket", true, mix(otherPid, otherStart, otherPid, otherStart, near), 0},
		{"later process with the same pid, of another socket", false,
			mix(ownPid, otherStart, ownPid, otherStart, near), 0},
		{"pid and address cancel", false, mix(ownPid, otherStart, otherPid, otherStart, pidBits), 0},
		{"start and address cancel", false, mix(otherPid, ownStart, otherPid, otherStart, startBits), 0},
		{"pid and start cancel", false, mix(otherPid, ownStart^pidBits, ownPid, ownStart, 0), 0},
	}
}

// TestSockOwnerStartPair (decision #47): a state change and the final
// snapshot carry an owner's start only if its check holds for the owner's
// pid and start and for this socket's address. A read across the reuse of
// a map element can give another socket's owner, or a mix of two owners
// (ownerPairCases). If the check does not hold, as in these cases, the
// start is 0, unknown, and the rest of the record stays as it was read, so
// its pid can still be wrong. Other mixes can pass the check by chance.
func TestSockOwnerStartPair(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	tr.setTarget(t, uint32(os.Getpid()), true)
	for _, c := range ownerPairCases() {
		t.Run(c.name, func(t *testing.T) { tr.checkOwnerPair(t, c) })
	}
}

// checkOwnerPair plants c's owner for a new socket, and checks the final
// snapshot and the next state change.
func (tr *sockTracer) checkOwnerPair(t *testing.T, c ownerPairCase) {
	t.Helper()
	p := dialLoopback(t)
	defer p.close()
	client := tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Newstate == tcpEstablished && ev.Sport == p.clientPort && ev.Dport == p.serverPort
	})
	if client == nil {
		t.Fatalf("no ESTABLISHED record for 127.0.0.1:%d -> :%d", p.clientPort, p.serverPort)
	}
	pid, start, check := c.owner(client.Sk)
	owner := sockOwnerValue{Pid: pid, Fd: 99, Ino: socketIno(t, p.client), Start: start, Check: check}
	oldstate, change := int32(tcpEstablished), p.client.Close
	if c.noFile {
		closeFull(t, p.client)
		owner.Ino++
		oldstate, change = tcpFinWait1, func() error {
			_, err := io.Copy(io.Discard, p.server)
			return err
		}
	}
	tr.plantOwner(t, client.Sk, owner)
	final, ok := tr.finalSnapshot(t, client.Sk)
	if !ok {
		t.Fatal("no final snapshot")
	}
	if err := change(); err != nil {
		t.Fatal(err)
	}
	changed := tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Sk == client.Sk && ev.Oldstate == oldstate
	})
	if changed == nil {
		t.Fatalf("no state change from %d", oldstate)
	}
	checkOwnerStart(t, "final snapshot", final, owner, c.wantsStart)
	checkOwnerStart(t, "state change", changed, owner, c.wantsStart)
}

// checkOwnerStart checks that ev has owner's pid and fd, and this start.
func checkOwnerStart(t *testing.T, what string, ev *types.TcpStateEvent, owner sockOwnerValue, start uint64) {
	t.Helper()
	if ev.OwnerStart != start || ev.Pid != owner.Pid || ev.Fd != owner.Fd {
		t.Errorf("%s: pid %d, fd %d, start %d, want pid %d, fd %d, start %d",
			what, ev.Pid, ev.Fd, ev.OwnerStart, owner.Pid, owner.Fd, start)
	}
}

// closeFull writes to c until it would block and closes it. The peer does
// not read, so the socket stays in FIN_WAIT1, without a file, until it does.
func closeFull(t *testing.T, c *net.TCPConn) {
	t.Helper()
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatalf("syscall conn: %v", err)
	}
	buf := make([]byte, 1<<16)
	var full error
	if err := raw.Write(func(fd uintptr) bool {
		for full == nil {
			_, full = syscall.Write(int(fd), buf)
		}
		return true
	}); err != nil {
		t.Fatalf("raw write: %v", err)
	}
	if full != syscall.EAGAIN {
		t.Fatalf("write until it would block: %v", full)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestSockStaleOwnerOfLiveSocket: an entry naming another socket file's
// generation is stale even when its socket shows no new-life transition
// (the CLOSE -> SYN_SENT or LISTEN -> SYN_RECV run lost as well). The
// client's close then reaches FIN_WAIT1 with its socket file still
// attached, whose inode differs from the planted owner's: nothing is
// recorded, and the entry is dropped.
func TestSockStaleOwnerOfLiveSocket(t *testing.T) {
	requireRoot(t)
	tr := newSockTracer(t)
	pid := uint32(os.Getpid())
	tr.setTarget(t, pid, true)

	p := dialLoopback(t)
	defer p.close()
	client := tr.waitTCPState(5*time.Second, func(ev *types.TcpStateEvent) bool {
		return ev.Newstate == tcpEstablished && ev.Sport == p.clientPort && ev.Dport == p.serverPort
	})
	if client == nil {
		t.Fatalf("no ESTABLISHED record for 127.0.0.1:%d -> :%d", p.clientPort, p.serverPort)
	}
	tr.setTarget(t, pid, false)
	tr.drainTCPStates(200 * time.Millisecond)
	ghost := sockOwnerValue{Pid: 1, Fd: 999, Ino: socketIno(t, p.client) + 1}
	tr.plantOwner(t, client.Sk, ghost)

	_ = p.client.Close()
	for _, ev := range tr.drainTCPStates(500 * time.Millisecond) {
		if ev.Sk == client.Sk {
			t.Errorf("record under the stale owner: pid=%d fd=%d %d->%d", ev.Pid, ev.Fd, ev.Oldstate, ev.Newstate)
		}
	}
	if tr.ownerRegistered(t, client.Sk) {
		t.Errorf("stale entry of %#x still in sock_owner_map after its FIN_WAIT1", client.Sk)
	}
}
