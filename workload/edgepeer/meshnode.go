package main

// The mesh-node role (decision #45): one process of a local mesh whose
// every step the test decides, so each connection happens when, and in
// the direction, the test means it to.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// nodeTimeout bounds each network step of a mesh-node.
const nodeTimeout = 10 * time.Second

// meshNode prints its PID, then runs one command per stdin line until
// EOF and answers each on stdout ("ok …"). It has no startup gate: it
// runs before, and without, any tracer. Its commands:
//
//	listen A      listen on A and echo what every client sends
//	forklisten A  the same, with a child forked to serve each client
//	forked        answer with the next such child's pid, once only the
//	              child holds its connection
//	unlisten      stop listening, and keep serving
//	open A        connect to A, echo a byte and keep the connection
//	short A       connect to A, echo a byte and close the connection
//	child A       have a child do short A and exit, answer with its pid
//	childin N A   the same, with the child in the network namespace file N
//	echo          echo a byte on every connection open keeps
//	close         close the connections open keeps
//	write P       create the file P
//	busy P        from now on, round after round, create and remove the
//	              file P and have a child run true
//	setuid N      become user and group N
//
// and the UDP commands of meshudp.go. At EOF it closes its UDP sockets,
// which ends the children that share one.
func meshNode() error {
	if _, err := fmt.Println(os.Getpid()); err != nil {
		return err
	}
	n := node{forked: make(chan int, 16)}
	defer func() { _ = n.close() }() // only the children matter here
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		cmd, arg, _ := strings.Cut(sc.Text(), " ")
		answer, err := n.run(cmd, arg)
		if err != nil {
			return fmt.Errorf("%s %s: %w", cmd, arg, err)
		}
		if _, err := fmt.Println(strings.TrimSpace("ok " + answer)); err != nil {
			return err
		}
	}
	return sc.Err()
}

// node holds the connections open made, the listeners, the pids of the
// children that serve a connection, and the UDP sockets.
type node struct {
	conns     []net.Conn
	listeners []net.Listener
	forked    chan int
	udpNode
}

// run runs one command: a UDP one (meshudp.go), else one of do's.
func (n *node) run(cmd, arg string) (string, error) {
	if command, ok := udpCommands[cmd]; ok {
		return command(&n.udpNode, arg)
	}
	return n.do(cmd, arg)
}

// do runs one of the TCP, file and process commands.
func (n *node) do(cmd, arg string) (string, error) {
	switch cmd {
	case "listen":
		return "", n.listen(arg, echoConn)
	case "forklisten":
		return "", n.listen(arg, n.forkServe)
	case "forked":
		return n.nextForked()
	case "unlisten":
		return "", n.unlisten()
	case "child":
		return dialInChild(arg)
	case "childin":
		netns, addr, _ := strings.Cut(arg, " ")
		return dialInChild(addr, "nsenter", "--net="+netns, "--")
	case "open", "short":
		return n.dial(arg, cmd == "open")
	case "echo":
		return fmt.Sprint(len(n.conns)), n.each(echoByte)
	case "close":
		err := n.each(net.Conn.Close)
		n.conns = nil
		return "", err
	case "write":
		return "", writeFile(arg, []byte("node\n"))
	case "busy":
		go busy(arg)
		return "", nil
	case "setuid":
		return "", setUser(arg)
	}
	return "", errors.New("unknown command")
}

// dial connects to addr, echoes a byte, then keeps or closes the
// connection, and returns its local address.
func (n *node) dial(addr string, keep bool) (string, error) {
	c, err := dialEcho(addr)
	if err != nil {
		return "", err
	}
	if keep {
		n.conns = append(n.conns, c)
		return c.LocalAddr().String(), nil
	}
	return c.LocalAddr().String(), c.Close()
}

// each calls fn with each connection open keeps, until it fails.
func (n *node) each(fn func(net.Conn) error) error {
	for _, c := range n.conns {
		if err := fn(c); err != nil {
			return err
		}
	}
	return nil
}

// listen listens on addr and serves each client with serve.
func (n *node) listen(addr string, serve func(net.Conn)) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	n.listeners = append(n.listeners, l)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return nil
}

// unlisten closes the listeners. Accepted connections stay.
func (n *node) unlisten() error {
	var errs []error
	for _, l := range n.listeners {
		errs = append(errs, l.Close())
	}
	n.listeners = nil
	return errors.Join(errs...)
}

// echoConn echoes c's bytes until its other end closes it.
func echoConn(c net.Conn) {
	_, _ = io.Copy(c, c)
	_ = c.Close()
}

// meshServe echoes on the connection inherited as descriptor 3: the child
// forkServe starts.
func meshServe() error {
	f := os.NewFile(3, "connection")
	c, err := net.FileConn(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	echoConn(c)
	return nil
}

// forkServe starts a child that serves c, and closes its own copies: then
// only the child holds the connection, which forked waits for. A failure
// closes c, so the client's echo fails.
func (n *node) forkServe(c net.Conn) {
	cmd, err := startServer(c)
	if err := errors.Join(err, c.Close()); err != nil {
		fmt.Fprintln(os.Stderr, "edgepeer: serve in a child:", err)
		return
	}
	n.forked <- cmd.Process.Pid
	_ = cmd.Wait() // it ends with its connection
}

func startServer(c net.Conn) (*exec.Cmd, error) {
	tcp, ok := c.(*net.TCPConn)
	if !ok {
		return nil, errors.New("not a TCP connection")
	}
	f, err := tcp.File()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(os.Args[0], "mesh-serve")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Stderr = os.Stderr
	return cmd, errors.Join(cmd.Start(), f.Close())
}

func (n *node) nextForked() (string, error) {
	select {
	case pid := <-n.forked:
		return fmt.Sprint(pid), nil
	case <-time.After(nodeTimeout):
		return "", errors.New("no child serves a connection")
	}
}

// meshAddrEnv names the address a mesh-dial child connects to.
const meshAddrEnv = "IORMESH_MESH_ADDR"

// meshDial connects to $IORMESH_MESH_ADDR, echoes a byte and exits.
func meshDial() error {
	c, err := dialEcho(os.Getenv(meshAddrEnv))
	if err != nil {
		return err
	}
	return c.Close()
}

// dialInChild runs mesh-dial to addr in a child, started through wrapper
// if given (which execs it), and answers with its pid once it has exited.
func dialInChild(addr string, wrapper ...string) (string, error) {
	argv := append(wrapper, os.Args[0], "mesh-dial")
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), meshAddrEnv+"="+addr)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return fmt.Sprint(cmd.Process.Pid), nil
}

// dialEcho connects to addr and proves the other end answers.
func dialEcho(addr string) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", addr, nodeTimeout)
	if err != nil {
		return nil, err
	}
	if err := echoByte(c); err != nil {
		_ = c.Close() // already failing
		return nil, err
	}
	return c, nil
}

func echoByte(c net.Conn) error {
	if err := c.SetDeadline(time.Now().Add(nodeTimeout)); err != nil {
		return err
	}
	if _, err := c.Write([]byte("x")); err != nil {
		return err
	}
	_, err := io.ReadFull(c, make([]byte, 1))
	return err
}

// busy creates and removes the file path and has a child run true, round
// after round, until the process ends: a followed process that keeps the
// stream busy and forks all the time (decision #53's end-to-end test). A
// failure ends the rounds and is named on stderr.
func busy(path string) {
	for {
		if err := errors.Join(writeFile(path, []byte("busy\n")), os.Remove(path),
			exec.Command("true").Run()); err != nil {
			fmt.Fprintln(os.Stderr, "edgepeer: busy:", err)
			return
		}
	}
}

// setUser drops to user and group id arg, in every thread.
func setUser(arg string) error {
	var id int
	if _, err := fmt.Sscan(arg, &id); err != nil {
		return err
	}
	return errors.Join(syscall.Setgroups(nil), syscall.Setgid(id), syscall.Setuid(id))
}
