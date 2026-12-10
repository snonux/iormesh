package internal_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// The child side of fdfilter_root_test.go (decision #72, task gv4): two
// seq child scenarios (streamseq_child_test.go) that run the calls any
// descriptor can make on a regular file, on a pipe and on the TCP socket
// the parent accepted, each call one syscall, and report every descriptor
// number, so the parent can hold the trace to them one by one.

// Scenarios.
const (
	// fdFilterScenario is one call of each kind per descriptor class.
	fdFilterScenario = "fdfilter"
	// fdFilterFoldScenario is a hot loop of writes that alternates
	// between the socket and the file.
	fdFilterFoldScenario = "fdfilter-fold"
)

// What the fdfilter scenario moves over the socket: its sends in order
// (write, writev, a write through the socket's copy), its receives (read,
// readv), and the bytes it writes through the copy's number once a file
// took it over - which belong to no connection.
var (
	fdFilterSends = []int{5, 11, 2}
	fdFilterRecvs = []int{7, 6}
)

const fdFilterFileBytes = 9

// The fold scenario: fdFilterFoldWrites rounds of one socket write and one
// file write of fdFilterFoldSize bytes each.
const (
	fdFilterFoldWrites = 200
	fdFilterFoldSize   = 10
)

// Descriptor numbers the child copies to, far above what it opens, so
// that no number is a file at one time and a socket at another except
// SockCopy, where the scenario means it.
const (
	fdFilterDup2To  = 210
	fdFilterDup3To  = 211
	fdFilterFcntlTo = 220
	fdFilterSockTo  = 230
	fdFilterBad     = 987
)

// fdFilterFds are the child's descriptors: the regular file and its four
// copies (dup, dup2, dup3, fcntl F_DUPFD), the pipe's ends, the socket's
// copy - which a dup2 of the file replaces half way - and a number that
// was never open.
type fdFilterFds struct {
	File, FileDup, FileDup2, FileDup3, FileFcntl int32
	PipeR, PipeW                                 int32
	SockCopy, Bad                                int32
}

// fdFilterFile opens a new regular file, already unlinked.
func fdFilterFile() (int, error) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("iormesh-fdfilter-%d", os.Getpid()))
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return -1, fmt.Errorf("open %s: %w", path, err)
	}
	return fd, unix.Unlink(path)
}

// childFdFilter runs the scenario on the connected socket sock.
func childFdFilter(sock int) (*fdFilterFds, error) {
	file, err := fdFilterFile()
	if err != nil {
		return nil, err
	}
	r := &fdFilterFds{File: int32(file), FileDup2: fdFilterDup2To, FileDup3: fdFilterDup3To,
		SockCopy: fdFilterSockTo, Bad: fdFilterBad}
	if err := fdFilterFileCalls(file, r); err != nil {
		return nil, fmt.Errorf("file calls: %w", err)
	}
	if err := fdFilterPipeCalls(r); err != nil {
		return nil, fmt.Errorf("pipe calls: %w", err)
	}
	if err := fdFilterSockCalls(sock, file); err != nil {
		return nil, fmt.Errorf("socket calls: %w", err)
	}
	for _, fd := range []int32{r.SockCopy, r.FileDup, r.FileDup2, r.FileDup3, r.FileFcntl, r.PipeR, r.PipeW, r.File} {
		if err := unix.Close(int(fd)); err != nil {
			return nil, fmt.Errorf("close %d: %w", fd, err)
		}
	}
	return r, nil
}

// fdFilterFileCalls makes every filtered call on the regular file: its
// data calls, its four copies, a flag query, and a close of a number that
// is not open.
func fdFilterFileCalls(file int, r *fdFilterFds) error {
	buf := make([]byte, 3)
	if _, err := unix.Write(file, buf); err != nil {
		return err
	}
	if _, err := unix.Read(file, buf); err != nil {
		return err
	}
	if _, err := unix.Writev(file, [][]byte{buf, buf}); err != nil {
		return err
	}
	if _, err := unix.Readv(file, [][]byte{buf}); err != nil {
		return err
	}
	d, err := unix.Dup(file)
	if err != nil {
		return err
	}
	r.FileDup = int32(d)
	if err := childDup2(file, fdFilterDup2To); err != nil {
		return err
	}
	if err := unix.Dup3(file, fdFilterDup3To, unix.O_CLOEXEC); err != nil {
		return err
	}
	if _, err := unix.FcntlInt(uintptr(file), unix.F_GETFD, 0); err != nil {
		return err
	}
	f, err := unix.FcntlInt(uintptr(file), unix.F_DUPFD, fdFilterFcntlTo)
	if err != nil {
		return err
	}
	r.FileFcntl = int32(f)
	if err := unix.Close(fdFilterBad); !errors.Is(err, unix.EBADF) {
		return fmt.Errorf("close of %d, never open: %v, want EBADF", fdFilterBad, err)
	}
	return nil
}

// fdFilterPipeCalls moves four bytes through a pipe.
func fdFilterPipeCalls(r *fdFilterFds) error {
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		return err
	}
	r.PipeR, r.PipeW = int32(p[0]), int32(p[1])
	buf := make([]byte, 4)
	if _, err := unix.Write(p[1], buf); err != nil {
		return err
	}
	_, err := unix.Read(p[0], buf)
	return err
}

// fdFilterSockCalls moves fdFilterSends and fdFilterRecvs over the socket
// - the last send through a copy of it - then puts the file onto the
// copy's number with dup2 and writes fdFilterFileBytes through it: a file
// write on a number that was a connection a call before.
func fdFilterSockCalls(sock, file int) error {
	if n, err := unix.Write(sock, make([]byte, fdFilterSends[0])); err != nil || n != fdFilterSends[0] {
		return fmt.Errorf("write: %d, %v", n, err)
	}
	if n, err := unix.Writev(sock, [][]byte{make([]byte, 4), make([]byte, 7)}); err != nil || n != fdFilterSends[1] {
		return fmt.Errorf("writev: %d, %v", n, err)
	}
	cp, err := unix.FcntlInt(uintptr(sock), unix.F_DUPFD, fdFilterSockTo)
	if err != nil || cp != fdFilterSockTo {
		return fmt.Errorf("fcntl F_DUPFD: %d, %v", cp, err)
	}
	if n, err := unix.Write(cp, make([]byte, fdFilterSends[2])); err != nil || n != fdFilterSends[2] {
		return fmt.Errorf("write through the copy: %d, %v", n, err)
	}
	if _, err := unix.FcntlInt(uintptr(sock), unix.F_GETFD, 0); err != nil {
		return err
	}
	if n, err := unix.Read(sock, make([]byte, fdFilterRecvs[0])); err != nil || n != fdFilterRecvs[0] {
		return fmt.Errorf("read: %d, %v", n, err)
	}
	if n, err := unix.Readv(sock, [][]byte{make([]byte, fdFilterRecvs[1])}); err != nil || n != fdFilterRecvs[1] {
		return fmt.Errorf("readv: %d, %v", n, err)
	}
	if err := childDup2(file, cp); err != nil {
		return fmt.Errorf("dup2 of the file onto the socket's copy: %w", err)
	}
	if n, err := unix.Write(cp, make([]byte, fdFilterFileBytes)); err != nil || n != fdFilterFileBytes {
		return fmt.Errorf("file write through the copy's number: %d, %v", n, err)
	}
	return nil
}

// childFdFilterFold writes to the socket and to a file in turn, as fast
// as it can: the socket's writes are a hot loop the kernel folds, with a
// file write between any two of them.
func childFdFilterFold(sock int) (*fdFilterFds, error) {
	file, err := fdFilterFile()
	if err != nil {
		return nil, err
	}
	buf := make([]byte, fdFilterFoldSize)
	for i := range fdFilterFoldWrites {
		if n, err := unix.Write(sock, buf); err != nil || n != fdFilterFoldSize {
			return nil, fmt.Errorf("socket write %d: %d bytes, %v", i, n, err)
		}
		if n, err := unix.Write(file, buf); err != nil || n != fdFilterFoldSize {
			return nil, fmt.Errorf("file write %d: %d bytes, %v", i, n, err)
		}
	}
	return &fdFilterFds{File: int32(file)}, unix.Close(file)
}
