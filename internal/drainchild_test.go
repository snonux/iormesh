package internal_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
)

const (
	// drainHoldEnv makes the test binary the untraced process of
	// TestDrainMarkAfterEnd that has a network namespace of its own. Its
	// value is the CPU its loopback's receive side is steered to and an
	// empty directory for the sysfs that takes, or drainNoSteering.
	drainHoldEnv = "IORMESH_DRAIN_HOLD"
	// drainNoSteering is drainHoldEnv's value on a host with one CPU.
	drainNoSteering = "-"
	// drainChildEnv makes it the test's target. Its value is the holder's
	// pid and port.
	drainChildEnv = "IORMESH_DRAIN_CHILD"
)

// How many files and connections the target leaves open when it exits.
const (
	drainFiles = 300
	drainConns = 100
)

// drainLinger keeps the first connection in FIN_WAIT2 for a while, 40 s
// here. Only for more than 60 s (TCP_TIMEWAIT_LEN) does the kernel keep a
// closed socket in that state, for what is above that. Otherwise a
// time-wait socket takes its place (Linux 5.14, net/ipv4/tcp.c,
// __tcp_close).
const drainLinger = 100

// drainFinTimeout is the holder's namespace's tcp_fin_timeout, in seconds
// (the kernel's default is 60): how long the kernel keeps a closed socket
// in FIN_WAIT2 that it could not hand to a time-wait socket. That happens
// to a connection whose FIN is acknowledged while its close() still owns
// the socket (task wv4): the acknowledgement waits in the socket's backlog,
// tcp_close's release_sock processes it, and tcp_rcv_state_process, seeing
// the socket owned, only arms the keepalive timer for tcp_fin_timeout
// (Linux 5.14 and 7.3, net/ipv4/tcp_input.c: "Bad case. We could lose such
// FIN otherwise"). When the timer fires, the kernel resets and closes the
// socket (tcp_keepalive_timer). On a Rocky 9.9 guest 35 of 78 attempts had
// such a socket, which outlived the test's wait for the closes
// (docs/testing/el9/drain-fin-wait2.md). With 3 s it closes, and reports
// its close, well inside drainCloseMax. drainLinger's socket is not
// touched: its own TCP_LINGER2 is above the setting.
const drainFinTimeout = 3

// drainFinTimeoutFile is the setting of the caller's network namespace.
const drainFinTimeoutFile = "/proc/sys/net/ipv4/tcp_fin_timeout"

func init() {
	if os.Getenv(drainHoldEnv) != "" || os.Getenv(drainChildEnv) != "" {
		runtime.LockOSThread() // the namespace is the main thread's
	}
}

// drainHoldSetup prepares the holder's network namespace: it brings up the
// loopback device, shortens tcp_fin_timeout (drainFinTimeout) and, unless
// arg is drainNoSteering, steers the loopback's receive side to the CPU
// arg names, through a sysfs mounted on the directory it names
// (steerOwnLoopback; the holder has a mount namespace of its own for it).
// The returned function switches the steering off again.
func drainHoldSetup(arg string) (func(), error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return nil, err
	}
	ifr.SetUint16(unix.IFF_UP)
	if err := unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr); err != nil {
		return nil, fmt.Errorf("bring up lo: %w", err)
	}
	if err := os.WriteFile(drainFinTimeoutFile, []byte(strconv.Itoa(drainFinTimeout)), 0); err != nil {
		return nil, fmt.Errorf("set the namespace's tcp_fin_timeout: %w", err)
	}
	if arg == drainNoSteering {
		return func() {}, nil
	}
	var cpu int
	var dir string
	if _, err := fmt.Sscan(arg, &cpu, &dir); err != nil {
		return nil, fmt.Errorf("the steering %q: %w", arg, err)
	}
	return steerOwnLoopback(cpu, dir)
}

// drainHoldMain prepares its namespace (drainHoldSetup), prints a port it
// listens on there, and never closes what it accepts until stdin ends.
func drainHoldMain(arg string) error {
	unsteer, err := drainHoldSetup(arg)
	if err != nil {
		return err
	}
	defer unsteer()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	var held []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	fmt.Println(l.Addr().(*net.TCPAddr).Port)
	_, err = io.Copy(io.Discard, os.Stdin)
	runtime.KeepAlive(held)
	return err
}

// drainChildMain joins the holder's namespace. At the go line it opens
// drainFiles files and drainConns connections to the holder, prints a line
// and waits for another one. Then it exits and leaves them all open.
func drainChildMain(arg string) error {
	var holder, port int
	if _, err := fmt.Sscan(arg, &holder, &port); err != nil {
		return err
	}
	ns, err := unix.Open("/proc/"+strconv.Itoa(holder)+"/ns/net", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	if err := unix.Setns(ns, unix.CLONE_NEWNET); err != nil {
		return fmt.Errorf("join the holder's namespace: %w", err)
	}
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		return err
	}
	for range drainFiles {
		if _, err := unix.Open(probePath, unix.O_RDONLY|unix.O_CLOEXEC, 0); err != nil {
			return err
		}
	}
	for i := range drainConns {
		fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			return err
		}
		if i == 0 {
			if err := unix.SetsockoptInt(fd, unix.IPPROTO_TCP, unix.TCP_LINGER2, drainLinger); err != nil {
				return err
			}
		}
		if err := unix.Connect(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
			return err
		}
	}
	fmt.Println("open")
	_, err = in.ReadString('\n')
	return err
}

// drainProcess runs one of the two, if the environment says so.
func drainProcess() {
	var err error
	switch arg := os.Getenv(drainChildEnv); {
	case arg != "":
		err = drainChildMain(arg)
	case os.Getenv(drainHoldEnv) != "":
		err = drainHoldMain(os.Getenv(drainHoldEnv))
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "drain child:", err)
		os.Exit(1)
	}
	os.Exit(0)
}
