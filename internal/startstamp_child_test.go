package internal_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	tspec "git.buetow.org/iormesh/internal/target"
)

// The processes of startstamp_root_test.go (decision #47): the test binary
// re-run with startChildEnv set to one of the roles below (TestMain).

// startChildEnv names the role of a startstamp child.
const startChildEnv = "IORMESH_START_CHILD"

const (
	// startWork runs the commands on its stdin, one per line, and answers
	// each with one line (startWorker.run).
	startWork = "work"
	// startUse gets a connected socket as fd 3, from the process that
	// registered it, and shuts its sending side down.
	startUse = "use"
	// startReconnect is startUse, but it calls connect on the socket first.
	// That fails with EISCONN and registers the socket again.
	startReconnect = "reconnect"
	// startAfter is what the "exec" command of startWork execs. It waits
	// until its stdin closes.
	startAfter = "after"
)

// init keeps the main goroutine on the main thread, the leader, so that no
// other goroutine ever runs there.
func init() {
	if os.Getenv(startChildEnv) != "" {
		runtime.LockOSThread()
	}
}

// startChildMain runs role and turns its verdict into an exit status.
func startChildMain(role string) int {
	var err error
	switch role {
	case startWork:
		err = runStartWork(os.Stdin, os.Stdout)
	case startUse, startReconnect:
		err = useInherited(role == startReconnect)
	case startAfter:
		fmt.Println(unix.Gettid())
		_, err = io.Copy(io.Discard, os.Stdin)
	default:
		err = errors.New("unknown role")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "start child %s: %v\n", role, err)
		return 1
	}
	return 0
}

// useInherited shuts down the sending side of fd 3, after a connect on it if
// reconnect is set, and prints its own pid and start (field 22, in ns).
func useInherited(reconnect bool) error {
	st, err := tspec.HostProcFS().Stat(uint32(os.Getpid()))
	if err != nil {
		return err
	}
	if reconnect {
		peer, err := unix.Getpeername(3)
		if err != nil {
			return err
		}
		if err := unix.Connect(3, peer); err != unix.EISCONN {
			return fmt.Errorf("second connect: %v, want EISCONN", err)
		}
	}
	if err := unix.Shutdown(3, unix.SHUT_WR); err != nil {
		return err
	}
	fmt.Println(os.Getpid(), st.StartNS)
	return nil
}

// runStartWork runs each command of in on one thread that is not the leader
// and started in a later clock tick than the process.
func runStartWork(in io.Reader, out io.Writer) error {
	cmds, replies := make(chan string), make(chan string)
	go lateThread(func() {
		w := &startWorker{ln: -1, fd: -1}
		for cmd := range cmds {
			reply, err := w.run(cmd)
			if err != nil {
				reply = "error: " + err.Error()
			}
			replies <- reply
		}
	})
	for lines := bufio.NewScanner(in); lines.Scan(); {
		cmds <- lines.Text()
		if _, err := fmt.Fprintln(out, <-replies); err != nil {
			return err
		}
	}
	return nil
}

// lateThread runs fn on a thread whose start, in the clock ticks of /proc,
// is later than its process's, so a thread's start never passes for the
// leader's. A thread that is too early stays taken, so the next try gets
// another one. The thread ends with fn.
func lateThread(fn func()) {
	runtime.LockOSThread()
	own, err1 := os.ReadFile(fmt.Sprintf("/proc/self/task/%d/stat", unix.Gettid()))
	thread, err2 := tspec.ParseStat(own)
	leader, err3 := tspec.HostProcFS().Stat(uint32(os.Getpid()))
	if err := errors.Join(err1, err2, err3); err != nil {
		fmt.Fprintln(os.Stderr, "start of a thread:", err)
		os.Exit(1)
	}
	if thread.StartNS <= leader.StartNS {
		go lateThread(fn)
		select {}
	}
	fn()
}

// startWorker is what the commands work on: a listener and the socket that
// was connected or accepted last. Earlier sockets stay open. None of them
// has FD_CLOEXEC, so they survive the "exec" command.
type startWorker struct{ ln, fd int }

// run runs one command and returns its answer:
//   - "connect PORT" connects to that loopback port and gives the local port;
//   - "listen" gives the port of a new loopback listener;
//   - "accept" accepts one connection of it;
//   - "fill" writes to the socket until it would block;
//   - "spawn ROLE" runs a child of that role with the socket as fd 3, and
//     gives the child's answer once it has exited;
//   - "thread" ends a thread and gives its tid;
//   - "exec" execs startAfter from this thread, which answers instead.
func (w *startWorker) run(cmd string) (string, error) {
	name, arg, _ := strings.Cut(cmd, " ")
	switch name {
	case "connect":
		return w.connect(arg)
	case "listen":
		return w.listen()
	case "accept":
		fd, _, err := unix.Accept(w.ln)
		w.fd = fd
		return "ok", err
	case "fill":
		return w.fill()
	case "spawn":
		return w.spawn(arg)
	case "thread":
		tid := make(chan int)
		go lateThread(func() { tid <- unix.Gettid() })
		return fmt.Sprint(<-tid), nil
	case "exec":
		if err := os.Setenv(startChildEnv, startAfter); err != nil {
			return "", err
		}
		return "", syscall.Exec("/proc/self/exe", []string{os.Args[0], "-test.run=^$"}, os.Environ())
	}
	return "", fmt.Errorf("unknown command %q", cmd)
}

var startLoopback = [4]byte{127, 0, 0, 1}

func (w *startWorker) connect(arg string) (string, error) {
	var port int
	if _, err := fmt.Sscan(arg, &port); err != nil {
		return "", err
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
	if err != nil {
		return "", err
	}
	w.fd = fd
	if err := unix.Connect(fd, &unix.SockaddrInet4{Addr: startLoopback, Port: port}); err != nil {
		return "", err
	}
	return localPort(fd)
}

func (w *startWorker) listen() (string, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
	if err != nil {
		return "", err
	}
	w.ln = fd
	if err := unix.Bind(fd, &unix.SockaddrInet4{Addr: startLoopback}); err != nil {
		return "", err
	}
	if err := unix.Listen(fd, 4); err != nil {
		return "", err
	}
	return localPort(fd)
}

func localPort(fd int) (string, error) {
	sa, err := unix.Getsockname(fd)
	if err != nil {
		return "", err
	}
	return fmt.Sprint(sa.(*unix.SockaddrInet4).Port), nil
}

// fill writes until the peer, which does not read, has no room left and
// neither has the send buffer.
func (w *startWorker) fill() (string, error) {
	if err := unix.SetNonblock(w.fd, true); err != nil {
		return "", err
	}
	buf := make([]byte, 1<<16)
	for {
		if _, err := unix.Write(w.fd, buf); err == unix.EAGAIN {
			return "ok", nil
		} else if err != nil {
			return "", err
		}
	}
}

func (w *startWorker) spawn(role string) (string, error) {
	dup, err := unix.Dup(w.fd)
	if err != nil {
		return "", err
	}
	sock := os.NewFile(uintptr(dup), "socket")
	defer func() { _ = sock.Close() }()
	cmd := exec.Command("/proc/self/exe", "-test.run=^$")
	cmd.Env = append(os.Environ(), startChildEnv+"="+role)
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{sock}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
