package main

// The sampling's workload (decision #85): many small calls whose number and
// bytes are fixed (integrationtests/sampling_test.go has the same numbers),
// and each of the cases in which a held call or its sum could go wrong.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	sampleConns     = 16
	sampleExchanges = 100
	// sampleSlow is longer than -sample-always' default slow=100ms.
	sampleSlow = 150 * time.Millisecond
)

// sampleLoad runs the parts in order. The last file stays open, so its sums
// are still in the kernel when the process ends.
func sampleLoad(dir string) error {
	for _, part := range []func() error{
		sampleSockets,
		func() error { return sampleFiles(dir) },
		sampleSlowRead,
	} {
		if err := part(); err != nil {
			return err
		}
	}
	return nil
}

// sampleSockets makes sampleConns connections and runs their exchanges side
// by side, both ends in this process. The first one then peeks a message
// before it takes it.
func sampleSockets() error {
	var pairs [][2]int
	for range sampleConns {
		client, server, err := connectedPair()
		if err != nil {
			return err
		}
		pairs = append(pairs, [2]int{client, server})
	}
	for range sampleExchanges {
		for _, p := range pairs {
			if err := errors.Join(move(p[0], p[1], 40), move(p[1], p[0], 300)); err != nil {
				return err
			}
		}
	}
	if err := peekThenTake(pairs[0][0], pairs[0][1]); err != nil {
		return err
	}
	for _, p := range pairs {
		if err := errors.Join(syscall.Close(p[0]), syscall.Close(p[1])); err != nil {
			return err
		}
	}
	return nil
}

// connectedPair is a TCP connection over loopback, both ends here.
func connectedPair() (client, server int, err error) {
	listener, port, err := boundSocket()
	if err != nil {
		return -1, -1, err
	}
	defer closeQuietly(listener)
	if err := syscall.Listen(listener, 1); err != nil {
		return -1, -1, fmt.Errorf("listen: %w", err)
	}
	if client, err = tcpSocket(); err != nil {
		return -1, -1, err
	}
	if err := syscall.Connect(client, loopback(port)); err != nil {
		return -1, -1, fmt.Errorf("connect: %w", err)
	}
	if server, _, err = syscall.Accept4(listener, syscall.SOCK_CLOEXEC); err != nil {
		return -1, -1, fmt.Errorf("accept: %w", err)
	}
	return client, server, nil
}

// move sends n bytes from one end with one sendto and takes them at the
// other with one recvfrom.
func move(from, to, n int) error {
	buf := make([]byte, n)
	if err := unix.Send(from, buf, 0); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	return take(to, n, unix.MSG_WAITALL)
}

func take(fd, n, flags int) error {
	got, _, err := unix.Recvfrom(fd, make([]byte, n), flags)
	if err != nil || got != n {
		return fmt.Errorf("receive: %d of %d bytes, %w", got, n, err)
	}
	return nil
}

func peekThenTake(from, to int) error {
	if err := unix.Send(from, make([]byte, 5), 0); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	return errors.Join(take(to, 5, unix.MSG_PEEK|unix.MSG_WAITALL), take(to, 5, unix.MSG_WAITALL))
}

// sampleFiles writes three files under one descriptor number: the first is
// closed before the second is opened, the third comes by dup2 over the
// second. Three writes between them fail.
func sampleFiles(dir string) error {
	fd, err := sampleFile(dir, "a", 300, 10)
	if err != nil {
		return err
	}
	for i := range 300 {
		if _, err := syscall.Pread(fd, make([]byte, 10), int64(10*i)); err != nil {
			return fmt.Errorf("read a: %w", err)
		}
	}
	if err := syscall.Close(fd); err != nil {
		return err
	}
	again, err := sampleFile(dir, "b", 200, 20)
	if err != nil || again != fd {
		return fmt.Errorf("second file on fd %d, want %d: %w", again, fd, err)
	}
	if err := failingWrites(dir); err != nil {
		return err
	}
	third, err := sampleFile(dir, "c", 0, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(syscall.Dup2(third, fd), writes(fd, 50, 30)); err != nil {
		return fmt.Errorf("third file: %w", err)
	}
	return fact("files", "fd", fd)
}

func sampleFile(dir, name string, n, size int) (int, error) {
	fd, err := syscall.Open(filepath.Join(dir, "sample-"+name+".dat"),
		syscall.O_RDWR|syscall.O_CREAT|syscall.O_TRUNC|syscall.O_CLOEXEC, 0o644)
	if err != nil {
		return -1, fmt.Errorf("open %s: %w", name, err)
	}
	return fd, writes(fd, n, size)
}

func writes(fd, n, size int) error {
	for i := range n {
		if _, err := syscall.Pwrite(fd, make([]byte, size), int64(i*size)); err != nil {
			return fmt.Errorf("write %d: %w", i, err)
		}
	}
	return nil
}

func failingWrites(dir string) error {
	fd, err := syscall.Open(filepath.Join(dir, "sample-a.dat"), syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	for range 3 {
		if _, err := syscall.Pwrite(fd, []byte("x"), 0); !errors.Is(err, syscall.EBADF) {
			return fmt.Errorf("write to a read-only descriptor: %v, want EBADF", err)
		}
	}
	return syscall.Close(fd)
}

// sampleSlowRead reads from a pipe whose writer comes late.
func sampleSlowRead() error {
	var ends [2]int
	if err := syscall.Pipe2(ends[:], syscall.O_CLOEXEC); err != nil {
		return err
	}
	go func() {
		time.Sleep(sampleSlow)
		if _, err := syscall.Write(ends[1], []byte("late")); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	if _, err := syscall.Read(ends[0], make([]byte, 4)); err != nil {
		return fmt.Errorf("slow read: %w", err)
	}
	return fact("slow", "fd", ends[0])
}
