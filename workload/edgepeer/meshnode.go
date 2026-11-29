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
//	listen A  listen on A and echo what every client sends
//	open A    connect to A, echo a byte and keep the connection
//	short A   connect to A, echo a byte and close the connection
//	echo      echo a byte on every connection open keeps
//	close     close the connections open keeps
//	write P   create the file P
//	setuid N  become user and group N
func meshNode() error {
	if _, err := fmt.Println(os.Getpid()); err != nil {
		return err
	}
	var n node
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		cmd, arg, _ := strings.Cut(sc.Text(), " ")
		answer, err := n.do(cmd, arg)
		if err != nil {
			return fmt.Errorf("%s %s: %w", cmd, arg, err)
		}
		if _, err := fmt.Println(strings.TrimSpace("ok " + answer)); err != nil {
			return err
		}
	}
	return sc.Err()
}

// node holds the connections open made.
type node struct{ conns []net.Conn }

func (n *node) do(cmd, arg string) (string, error) {
	switch cmd {
	case "listen":
		return "", listenEcho(arg)
	case "open":
		c, err := dialEcho(arg)
		if err != nil {
			return "", err
		}
		n.conns = append(n.conns, c)
		return c.LocalAddr().String(), nil
	case "short":
		c, err := dialEcho(arg)
		if err != nil {
			return "", err
		}
		return c.LocalAddr().String(), c.Close()
	case "echo":
		for _, c := range n.conns {
			if err := echoByte(c); err != nil {
				return "", err
			}
		}
		return fmt.Sprint(len(n.conns)), nil
	case "close":
		for _, c := range n.conns {
			if err := c.Close(); err != nil {
				return "", err
			}
		}
		n.conns = nil
		return "", nil
	case "write":
		return "", writeFile(arg, []byte("node\n"))
	case "setuid":
		return "", setUser(arg)
	}
	return "", errors.New("unknown command")
}

// listenEcho listens on addr and echoes each client's bytes to it.
func listenEcho(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}()
		}
	}()
	return nil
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

// setUser drops to user and group id arg, in every thread.
func setUser(arg string) error {
	var id int
	if _, err := fmt.Sscan(arg, &id); err != nil {
		return err
	}
	return errors.Join(syscall.Setgroups(nil), syscall.Setgid(id), syscall.Setuid(id))
}
