package main

// The mesh-node's UDP commands (decision #56): sockets connected or not,
// so a test makes each of the cases the session follows, and those it
// leaves out.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// udpNode holds a mesh-node's UDP sockets.
type udpNode struct {
	socks  []net.PacketConn
	dialed []*net.UDPConn
	held   []*exec.Cmd
}

// udpCommands are the UDP commands, each with its argument:
//
//	udpserve A     an unconnected socket bound at A that echoes every
//	               datagram to its sender (recvfrom, sendto)
//	udpreuse A     the same with SO_REUSEPORT
//	udpshare A     udpserve A, also held by a child that echoes too;
//	               answers with the child's pid
//	udpdial A [L]  a socket connected to A (bound at L if given) that
//	               sends a byte and waits for its echo (write, read);
//	               answers with its local address
//	udpsend A      an unconnected socket that sends a byte to A and waits
//	               for its echo (sendto, recvfrom); answers with its
//	               local address
//	udppair L A    a socket bound at L and connected to A that sends a
//	               byte and waits for nothing
//	udpping        each socket udpdial made sends a byte again and waits
//	               for its echo
//	udpclose       closes every UDP socket, and ends udpshare's children
//
// A table, not a switch: the mesh-node's own dispatch stays as it was.
var udpCommands = map[string]func(u *udpNode, arg string) (string, error){
	"udpserve": func(u *udpNode, arg string) (string, error) { return "", u.serve(arg, false) },
	"udpreuse": func(u *udpNode, arg string) (string, error) { return "", u.serve(arg, true) },
	"udpshare": (*udpNode).share,
	"udpdial": func(u *udpNode, arg string) (string, error) {
		addr, local, _ := strings.Cut(arg, " ")
		return u.dial(addr, local, true)
	},
	"udppair": func(u *udpNode, arg string) (string, error) {
		local, addr, _ := strings.Cut(arg, " ")
		return u.dial(addr, local, false)
	},
	"udpsend":  (*udpNode).send,
	"udpping":  func(u *udpNode, _ string) (string, error) { return "", u.ping() },
	"udpclose": func(u *udpNode, _ string) (string, error) { return "", u.close() },
}

// ping has each socket udpdial made send a byte and wait for its echo.
func (u *udpNode) ping() error {
	var err error
	for _, c := range u.dialed {
		err = errors.Join(err, pingUDP(c))
	}
	return err
}

// serve binds an unconnected socket at addr and echoes on it.
func (u *udpNode) serve(addr string, reuse bool) error {
	var lc net.ListenConfig
	if reuse {
		lc.Control = func(_, _ string, c syscall.RawConn) error {
			var serr error
			err := c.Control(func(fd uintptr) {
				serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, 0xf /* SO_REUSEPORT */, 1)
			})
			return errors.Join(err, serr)
		}
	}
	pc, err := lc.ListenPacket(context.Background(), "udp", addr)
	if err != nil {
		return err
	}
	u.socks = append(u.socks, pc)
	go echoPackets(pc)
	return nil
}

// echoPackets sends every datagram back to its sender until pc closes.
func echoPackets(pc net.PacketConn) {
	buf := make([]byte, 64)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		_, _ = pc.WriteTo(buf[:n], from)
	}
}

// share serves addr and has a child (mesh-udpserve) hold and serve the
// same socket.
func (u *udpNode) share(addr string) (string, error) {
	if err := u.serve(addr, false); err != nil {
		return "", err
	}
	f, err := u.socks[len(u.socks)-1].(*net.UDPConn).File()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(os.Args[0], "mesh-udpserve")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Stderr = os.Stderr
	// It dies with the mesh-node, also one the harness kills: a child left
	// in the rig's namespace would keep its removal waiting. The node's
	// commands run on its main thread, locked to it (main.go), so the
	// thread that forks lives as long as the node.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := errors.Join(cmd.Start(), f.Close()); err != nil {
		return "", err
	}
	u.held = append(u.held, cmd)
	return fmt.Sprint(cmd.Process.Pid), nil
}

// meshUDPServe echoes on the UDP socket inherited as descriptor 3 until it
// is killed: the child udpshare starts.
func meshUDPServe() error {
	f := os.NewFile(3, "udp socket")
	pc, err := net.FilePacketConn(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	echoPackets(pc)
	return nil
}

// dial connects a socket to addr, bound at local if not "", sends a byte
// and, if echo, waits for its echo.
func (u *udpNode) dial(addr, local string, echo bool) (string, error) {
	raddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return "", err
	}
	var laddr *net.UDPAddr
	if local != "" {
		if laddr, err = net.ResolveUDPAddr("udp", local); err != nil {
			return "", err
		}
	}
	c, err := net.DialUDP("udp", laddr, raddr)
	if err != nil {
		return "", err
	}
	u.dialed = append(u.dialed, c)
	if !echo {
		_, err = c.Write([]byte("p"))
		return c.LocalAddr().String(), err
	}
	return c.LocalAddr().String(), pingUDP(c)
}

// pingUDP sends a byte on the connected c and waits for its echo.
func pingUDP(c *net.UDPConn) error {
	if err := c.SetDeadline(time.Now().Add(nodeTimeout)); err != nil {
		return err
	}
	if _, err := c.Write([]byte("x")); err != nil {
		return err
	}
	_, err := c.Read(make([]byte, 64))
	return err
}

// send sends a byte to addr from an unconnected socket and waits for its
// echo.
func (u *udpNode) send(addr string) (string, error) {
	raddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return "", err
	}
	pc, err := net.ListenUDP("udp", nil)
	if err != nil {
		return "", err
	}
	u.socks = append(u.socks, pc)
	if err := pc.SetDeadline(time.Now().Add(nodeTimeout)); err != nil {
		return "", err
	}
	if _, err := pc.WriteTo([]byte("x"), raddr); err != nil {
		return "", err
	}
	if _, _, err := pc.ReadFrom(make([]byte, 64)); err != nil {
		return "", err
	}
	return pc.LocalAddr().String(), nil
}

// close closes every UDP socket and ends udpshare's children.
func (u *udpNode) close() error {
	var errs []error
	for _, pc := range u.socks {
		errs = append(errs, pc.Close())
	}
	for _, c := range u.dialed {
		errs = append(errs, c.Close())
	}
	for _, cmd := range u.held {
		errs = append(errs, cmd.Process.Kill())
		_ = cmd.Wait() // killed
	}
	u.socks, u.dialed, u.held = nil, nil, nil
	return errors.Join(errs...)
}
