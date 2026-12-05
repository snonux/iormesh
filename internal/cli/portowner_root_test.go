package cli

// A followed process becomes its port's new owner in a real session
// (decision #48). Listed in gatecmd.RootCLITests; `mage bpfRootTest` runs
// it. The test binary runs itself twice over:
//   - as the session, in a network namespace of its own, so the port, and
//     every peer the session can find, belongs to this test. It has to be a
//     process of its own, as /proc/net is that of a whole process;
//   - as the session's two processes (portOwnerNode). Those run a copy of
//     the binary: a session never follows its own executable.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/tracepoints"
	"git.buetow.org/iormesh/internal/types"
)

// portOwnerEnv names the role, "session" or "node", of such a process.
const portOwnerEnv = "IORMESH_PORT_OWNER"

// portOwnerAddr is in the session's namespace only.
const (
	portOwnerPort = 7801
	portOwnerAddr = "127.0.0.1:7801"
)

// portOwnerLimit is how long the session may take.
const portOwnerLimit = time.Minute

// TestPortOwnerBudget: a session traces the owner of a port and has room
// for one followed process: the owner's client. The owner exits, the
// client takes the port, the session makes it its new owner, and it forks
// a child. As the child of a target, it is a target as well and needs none
// of that room, so no child is refused.
func TestPortOwnerBudget(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to load BPF programs (run `mage bpfRootTest`)")
	}
	switch os.Getenv(portOwnerEnv) {
	case "node":
		if err := portOwnerNode(); err != nil {
			t.Fatal(err)
		}
		return
	case "session":
		portOwnerSession(t)
		return
	}
	runPortOwnerSession(t)
}

// runPortOwnerSession runs the test t again in the role session, in a
// network namespace of its own, and checks that it passes.
func runPortOwnerSession(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), portOwnerLimit)
	defer cancel()
	cmd := portOwnerCmd(ctx, self, t.Name(), "session")
	// If this test is killed, so is the session: Pdeathsig is about the
	// thread that started it. Its processes end with it (startLineProcess).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: unix.CLONE_NEWNET, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS\n") {
		t.Fatalf("session: %v, %v\n%s", err, ctx.Err(), out)
	}
}

// portOwnerCmd is binary running test in role.
func portOwnerCmd(ctx context.Context, binary, test, role string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, "-test.run=^"+test+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), portOwnerEnv+"="+role)
	return cmd
}

// portOwnerNet checks that this process has a network namespace of its
// own, and brings up its loopback device.
func portOwnerNet() error {
	own, err1 := os.Readlink("/proc/self/ns/net")
	host, err2 := os.Readlink("/proc/1/ns/net")
	if err := errors.Join(err1, err2); err != nil || own == host {
		return fmt.Errorf("network namespace %s, pid 1's %s: want another (%w)", own, host, err)
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	ifr.SetUint16(unix.IFF_UP)
	return unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr)
}

// portOwnerTrace is a session that runs (runTrace), its real tracer, its
// stderr and the directory of its trace.
type portOwnerTrace struct {
	t    *testing.T
	tr   *bpf.Tracer
	log  *syncBuffer
	dir  string
	stop context.CancelFunc
	done chan error
}

// hookedLog is a session's stderr that calls wrote with each line, once
// that is in the buffer. The session goes on only when wrote returns.
type hookedLog struct {
	*syncBuffer
	wrote func(line string)
}

func (l hookedLog) Write(p []byte) (int, error) {
	n, err := l.syncBuffer.Write(p)
	l.wrote(string(p))
	return n, err
}

// startPortOwnerTrace starts the session on the port, with room for one
// followed process, and waits until it traces. wrote gets its stderr lines
// (hookedLog). This process runs nothing else, so openTracer is not put
// back. The wait for the attached line is attachLimit, as the load alone
// can take longer than waitFor's 5 s.
func startPortOwnerTrace(t *testing.T, wrote func(line string)) *portOwnerTrace {
	t.Helper()
	testFollowLock(t)
	opened := make(chan *bpf.Tracer, 1)
	openTracer = func(cfg bpf.Config) (tracer, error) {
		tr, err := openWithRoomForOne(cfg)
		if err != nil {
			return nil, err
		}
		opened <- tr
		return tr, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &portOwnerTrace{t: t, log: &syncBuffer{}, dir: t.TempDir(), stop: cancel, done: make(chan error, 1)}
	t.Cleanup(func() {
		cancel()
		if t.Failed() {
			t.Logf("the session's stderr:\n%s", p.log)
		}
	})
	cfg := runConfig{project: "p", out: p.dir, duration: portOwnerLimit, listenGrace: portOwnerLimit,
		followLocal: true, families: tracepoints.DefaultFamilies(), spec: target.Spec{ListenPort: portOwnerPort}}
	go func() { p.done <- runTrace(ctx, cfg, hookedLog{p.log, wrote}) }()
	// The load takes seconds, so the attached line has a limit of its own.
	waitWithin(t, attachLimit, "iormesh: attached", func() bool { return strings.Contains(p.log.String(), "iormesh: attached") })
	p.tr = <-opened
	return p
}

// logged waits until the session has said text on stderr.
func (p *portOwnerTrace) logged(format string, args ...any) {
	p.t.Helper()
	text := fmt.Sprintf(format, args...)
	waitFor(p.t, text, func() bool { return strings.Contains(p.log.String(), text) })
}

// wantClass checks the class of pid's entry in the kernel, which is also
// the one in the records of pid's forks.
func (p *portOwnerTrace) wantClass(what string, pid uint32, want types.Class) {
	p.t.Helper()
	if got, err := p.tr.EntryClass(pid); err != nil || got != want {
		p.t.Errorf("%s, pid %d, has class %d (%v), want %d", what, pid, got, err, want)
	}
}

// portOwnerSession is the role session.
func portOwnerSession(t *testing.T) {
	if err := portOwnerNet(); err != nil {
		t.Fatal(err)
	}
	binary := copyOfSelf(t)
	owner, peer := startPortOwnerNode(t, binary), startPortOwnerNode(t, binary)
	owner.must(t, "listen")
	p := startPortOwnerTrace(t, func(string) {})
	peer.must(t, "connect")
	p.logged("following pid %d (hop 1)", peer.pid)
	p.wantClass("the followed client", peer.pid, types.ClassFollowed)
	owner.stop()
	peer.must(t, "listen")
	p.logged("port %d: following new owner pid %d", portOwnerPort, peer.pid)
	child := peer.must(t, "child")
	p.wantClass("the new owner", peer.pid, types.ClassTarget)
	p.wantClass("the new owner's child", child, types.ClassTarget)
	if l, err := p.tr.Losses(); err != nil || l.Refused != 0 {
		t.Errorf("%d children refused (%v), want none", l.Refused, err)
	}
	p.stop()
	if err := <-p.done; err != nil {
		t.Error(err)
	}
	if got := p.log.String(); !strings.Contains(got, "children of followed processes refused 0 (follow_limit)") ||
		strings.Contains(got, "iormesh: follow_limit: ") {
		t.Error("the session says that children were refused, or has no summary")
	}
}

// copyOfSelf is a copy of the test binary at another path.
func copyOfSelf(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "port-owner")
	if err := os.WriteFile(path, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func startPortOwnerNode(t *testing.T, binary string) *lineProcess {
	t.Helper()
	p := startLineProcess(t, portOwnerCmd(context.Background(), binary, "TestPortOwnerBudget", "node"))
	if !p.out.Scan() || p.out.Text() != "ready" {
		t.Fatalf("node %d says %q, want ready (%v)", p.pid, p.out.Text(), p.out.Err())
	}
	return p
}

// must has p, a portOwnerNode, run cmd, and returns its answer: the pid of
// the child, or 0.
func (p *lineProcess) must(t *testing.T, cmd string) uint32 {
	t.Helper()
	var pid uint32
	if _, err := io.WriteString(p.in, cmd+"\n"); err != nil || !p.out.Scan() {
		t.Fatalf("node %d: %s: %v, %v", p.pid, cmd, err, p.out.Err())
	}
	if _, err := fmt.Sscanf(p.out.Text(), "ok %d", &pid); err != nil {
		t.Fatalf("node %d: %s: %s", p.pid, cmd, p.out.Text())
	}
	return pid
}

// portOwnerNode is the role node. It says "ready", runs each command on
// its stdin and answers "ok" and a pid or 0, until its stdin ends:
//   - "listen" listens on the port and keeps what it accepts;
//   - "connect" connects to the port and keeps the connection;
//   - "child" starts a child, which ends with this process, as its stdin
//     closes then.
//
// Before its first exec, Go forks a child of its own to probe for pidfds
// (os.checkClonePidfd). That must not be one the test counts.
func portOwnerNode() error {
	if err := exec.Command("/bin/true").Run(); err != nil {
		return err
	}
	var keep []any
	defer func() { runtime.KeepAlive(keep) }()
	fmt.Println("ready")
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		pid, kept, err := portOwnerCommand(lines.Text())
		if err != nil {
			fmt.Println("error:", err)
			continue
		}
		keep = append(keep, kept)
		fmt.Println("ok", pid)
	}
	return nil
}

// portOwnerCommand runs one command, and returns what must not be closed.
func portOwnerCommand(name string) (pid int, kept any, err error) {
	switch name {
	case "listen":
		l, err := net.Listen("tcp4", portOwnerAddr)
		if err == nil {
			go acceptAndKeep(l)
		}
		return 0, l, err
	case "connect":
		c, err := net.Dial("tcp4", portOwnerAddr)
		return 0, c, err
	case "child":
		cmd := exec.Command("cat")
		in, err := cmd.StdinPipe()
		if err != nil {
			return 0, nil, err
		}
		if err := cmd.Start(); err != nil {
			return 0, nil, err
		}
		return cmd.Process.Pid, []any{cmd, in}, nil
	}
	return 0, nil, fmt.Errorf("unknown command %q", name)
}

// acceptAndKeep accepts l's connections and keeps them open.
func acceptAndKeep(l net.Listener) {
	var conns []net.Conn
	for {
		c, err := l.Accept()
		if err != nil {
			runtime.KeepAlive(conns)
			return
		}
		conns = append(conns, c)
	}
}
