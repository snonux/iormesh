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
	// TestDrainMarkAfterEnd that has a network namespace of its own.
	drainHoldEnv = "IORMESH_DRAIN_HOLD"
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

func init() {
	if os.Getenv(drainHoldEnv) != "" || os.Getenv(drainChildEnv) != "" {
		runtime.LockOSThread() // the namespace is the main thread's
	}
}

// drainHoldMain brings up its namespace's loopback device, prints a port
// it listens on there, and never closes what it accepts until stdin ends.
func drainHoldMain() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	ifr.SetUint16(unix.IFF_UP)
	if err := unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr); err != nil {
		return fmt.Errorf("bring up lo: %w", err)
	}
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
		err = drainHoldMain()
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "drain child:", err)
		os.Exit(1)
	}
	os.Exit(0)
}
