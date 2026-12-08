// Package boottime reads the boot clock as the kernel's BPF programs see
// it, whatever time namespace the reader is in (decision #68, tasks xt4
// and su4).
//
// bpf_ktime_get_boot_ns and the start times the programs keep are raw:
// CLOCK_BOOTTIME of the init time namespace. A reader in a time namespace
// with a boottime offset (unshare -T --boottime=N) gets that offset added
// by clock_gettime(CLOCK_BOOTTIME) and by field 22 of /proc/<pid>/stat
// (the kernel's timens_add_boottime_ns, with the offsets of
// current->nsproxy->time_ns: the reader's namespace, whatever process
// the file is of). Both are converted back here, so a /proc start time
// and a word's bound the kernel wrote compare in one clock. In the init
// namespace the offset is 0 and nothing changes.
//
// Which offset is the reader's. A task has two time namespaces: the one
// its clocks are in (/proc/<pid>/ns/time) and the one its children will
// be in (/proc/<pid>/ns/time_for_children), and
// /proc/<pid>/timens_offsets shows the second (Linux v5.14
// kernel/time/namespace.c, proc_timens_show_offsets). unshare(2) changes
// only the second; a fork moves the child into it (timens_on_fork), and
// an exec moves the task itself from Linux 6.2 on (exec_task_namespaces)
// but not before by the upstream v5.14 source: there a tracer exec'd
// without a fork by the process that unshared (unshare -T --boottime=N
// iormesh … without --fork) would keep the init clock while its own
// timens_offsets file shows N. Rocky 9.9's 5.14 moves the process on
// exec all the same (probed, task 4v4: docs/testing/el9/review-fixes.md),
// as 7.3 does. learn does not trust that file by itself: it compares the
// two ns links, on every kernel, and so needs to know nothing about what
// exec does.
//
// Where the conversion is applied. target.ProcFS.Stat returns StartNS raw
// and Now is raw; every other reader of a boot-clock value converts at
// its own read: agentspool.FindMapped (field 22 and the ring's creation
// time), correlate.MonoOffset (clock_gettime), and the stack symbolizer,
// which parses a stat line itself with target.ParseStat (a parser of
// bytes, which cannot know whose namespace they were read in) and so
// applies Raw to the result, where a caller of ProcFS.Stat must not
// apply it a second time. internal/claims leaves field 22 unconverted: a
// scanner compares it only with its own earlier read, and no reader's
// value goes to another (decision #68: not a limit, task uu4).
//
// What stays unhandled (decision #68, "Limits kept"): a boottime offset
// that is no multiple of a tick (Raw's result is then never a tick
// multiple: correlate's tick comparisons by equality miss always,
// claims.Targeted's for some processes), and any monotonic offset, the
// tracer's or a JVM's (the Java join). Note names both for the tracer's own namespace at a session's
// start; a JVM's namespace is not looked at.
package boottime

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

// initTimeNSInode is the inode of the init time namespace's ns link,
// PROC_TIME_INIT_INO in include/linux/proc_ns.h since time namespaces
// exist (5.6). It is a shortcut and a help where no other process is
// visible, never the only proof: a kernel with another number falls
// through to the comparison of the two links.
const initTimeNSInode = 0xEFFFFFFA

// tick is /proc's resolution of field 22 (USER_HZ 100).
const tick = 10_000_000

// source is where the offset is learnt from: a /proc tree and the inode
// of a namespace link. Variables of the package only through def, so
// tests learn from a fake tree.
type source struct {
	proc  string
	inode func(path string) (uint64, error)
}

var def = source{proc: "/proc", inode: linkInode}

func linkInode(path string) (uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, err
	}
	return st.Ino, nil
}

// learnt is the offset and, where it is not known to be right or cannot
// be applied exactly, one line that says so.
type learnt struct {
	off  int64
	note string
}

var (
	mu    sync.Mutex
	known bool
	cur   learnt
)

// state learns the offset once: the offsets of a time namespace are
// frozen when its first task enters it (frozen_offsets), and a task
// leaves its namespace only by setns or, from 6.2, an exec after an
// unshare, neither of which the tracer does.
func state() learnt {
	mu.Lock()
	defer mu.Unlock()
	if !known {
		cur, known = def.learn(), true
	}
	return cur
}

// Offset is the boottime offset in ns of the time namespace this
// process's clocks are in: 0 in the init namespace, without time
// namespaces, and where it could not be learnt (Note says so).
func Offset() int64 { return state().off }

// Note is empty, or one line for the session's start: the offset could
// not be learnt (0 is used, and start times may compare wrongly), it is
// no multiple of /proc's tick, or the namespace has a monotonic offset,
// which nothing converts.
func Note() string { return state().note }

// SetForTest makes the offset off until the returned function is called.
// Only for tests: of this package's users, with a fake /proc.
func SetForTest(off int64) (restore func()) {
	mu.Lock()
	defer mu.Unlock()
	oldCur, oldKnown := cur, known
	cur, known = learnt{off: off}, true
	return func() {
		mu.Lock()
		defer mu.Unlock()
		cur, known = oldCur, oldKnown
	}
}

// learn finds the offset of the process's own time namespace. In order:
// no ns/time link means no time namespaces (before 5.6, or without
// CONFIG_TIME_NS); the init namespace has none; if the namespace for
// children is the process's own, its timens_offsets file is of that
// namespace; else (the process unshared, or was exec'd after an unshare
// before 6.2, inside a namespace that is not the init one) the file
// describes another namespace and the offsets are read from any process
// that shows the right one.
func (s source) learn() learnt {
	self := filepath.Join(s.proc, "self")
	own, err := s.inode(filepath.Join(self, "ns", "time"))
	if os.IsNotExist(err) || (err == nil && own == initTimeNSInode) {
		return learnt{}
	}
	if err != nil {
		return learnt{note: fmt.Sprintf("time namespace unknown (%v): boot clock taken as the host's", err)}
	}
	child, err := s.inode(filepath.Join(self, "ns", "time_for_children"))
	if err == nil && child == own {
		return s.fromFile(self, own)
	}
	if l, ok := s.fromOthers(own); ok {
		return l
	}
	return learnt{note: fmt.Sprintf("in time namespace time:[%d], whose offsets no process shows "+
		"(the tracer was started after an unshare without a fork): boot clock taken as the host's", own)}
}

// fromFile reads the offset from dir's timens_offsets, which describes
// the namespace ns.
func (s source) fromFile(dir string, ns uint64) learnt {
	b, err := os.ReadFile(filepath.Join(dir, "timens_offsets"))
	l, ok := ofOffsets(b)
	if err != nil || !ok {
		return learnt{note: fmt.Sprintf("in time namespace time:[%d], offsets unreadable: "+
			"boot clock taken as the host's", ns)}
	}
	return l
}

// ofOffsets is what a timens_offsets file says, false without a
// well-formed boottime line, with a note on what is not handled exactly.
// A boottime offset that is no multiple of a tick: the kernel rounds
// (raw start + offset) down to a tick, so Raw of a /proc start is up to
// a tick off the tick of the raw start. A monotonic offset: the tracer's
// CLOCK_MONOTONIC is then not the kernel's (bpf_ktime_get_ns), which the
// Java join takes it for (decision #68).
func ofOffsets(b []byte) (learnt, bool) {
	off, ok := parseOffset(b, "boottime")
	if !ok {
		return learnt{}, false
	}
	l := learnt{off: off}
	if off%tick != 0 {
		l.note = fmt.Sprintf("time namespace boottime offset %d ns is no multiple of 10 ms: "+
			"a process's start from /proc may be a tick off the kernel's", off)
	}
	if mono, _ := parseOffset(b, "monotonic"); mono != 0 {
		if l.note != "" {
			l.note += "; "
		}
		l.note += fmt.Sprintf("time namespace monotonic offset %d ns is not converted: "+
			"Java agent records may be joined wrongly or not at all", mono)
	}
	return l, true
}

// fromOthers looks for a process whose namespace for children is own and
// reads that process's timens_offsets. The link is read again after the
// file: a process that unshared in between would have shown another
// namespace's offsets.
func (s source) fromOthers(own uint64) (learnt, bool) {
	dirs, err := os.ReadDir(s.proc)
	if err != nil {
		return learnt{}, false
	}
	for _, d := range dirs {
		if _, err := strconv.ParseUint(d.Name(), 10, 32); err != nil {
			continue
		}
		dir := filepath.Join(s.proc, d.Name())
		link := filepath.Join(dir, "ns", "time_for_children")
		if ino, err := s.inode(link); err != nil || ino != own {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, "timens_offsets"))
		l, ok := ofOffsets(b)
		if ino, err2 := s.inode(link); err != nil || !ok || err2 != nil || ino != own {
			continue
		}
		return l, true
	}
	return learnt{}, false
}

// parseOffset returns clock's offset in ns of a timens_offsets file
// ("boottime <secs> <nsecs>", one clock per line), false without a
// well-formed line of that clock.
func parseOffset(b []byte, clock string) (int64, bool) {
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		f := bytes.Fields(line)
		if len(f) != 3 || string(f[0]) != clock {
			continue
		}
		secs, err1 := strconv.ParseInt(string(f[1]), 10, 64)
		nsecs, err2 := strconv.ParseInt(string(f[2]), 10, 64)
		if err1 != nil || err2 != nil {
			return 0, false
		}
		return secs*1_000_000_000 + nsecs, true
	}
	return 0, false
}

// Raw converts a reading of the reader's boot clock (a clock_gettime or
// /proc value) to the init namespace's, the kernel's. It does not go
// below 0.
func Raw(readerNS uint64) uint64 {
	return sub(readerNS, Offset())
}

func sub(v uint64, off int64) uint64 {
	if off >= 0 && uint64(off) > v {
		return 0
	}
	return uint64(int64(v) - off)
}
