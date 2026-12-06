// Package boottime reads the boot clock as the kernel's BPF programs see
// it, whatever time namespace the reader is in (task xt4).
//
// bpf_ktime_get_boot_ns and the start times the programs keep are raw:
// CLOCK_BOOTTIME of the init time namespace. A reader in a time namespace
// with a boottime offset (unshare -T --boottime=N) gets that offset added
// by clock_gettime(CLOCK_BOOTTIME) and by field 22 of /proc/<pid>/stat
// (the kernel's timens_add_boottime_ns, in the reader's namespace). Both
// are converted back here, so a /proc start time and a word's bound the
// kernel wrote compare in one clock. Outside a time namespace the offset
// is 0 and nothing changes.
package boottime

import (
	"bytes"
	"os"
	"strconv"
	"sync"
)

// offsetsFile lists the reader's time namespace offsets, one clock per
// line: "boottime <secs> <nsecs>". It exists from Linux 5.6 on, with
// CONFIG_TIME_NS; without it there is no time namespace, so offset 0.
const offsetsFile = "/proc/self/timens_offsets"

var (
	once   sync.Once
	offset int64
)

// Offset is the boottime offset of this process's time namespace in ns,
// 0 in the init namespace or when it cannot be read. A namespace's
// offsets are fixed once a process is in it, so it is read once.
func Offset() int64 {
	once.Do(func() {
		b, err := os.ReadFile(offsetsFile)
		if err == nil {
			offset = parseOffset(b)
		}
	})
	return offset
}

// parseOffset returns the boottime offset in ns of a timens_offsets file.
func parseOffset(b []byte) int64 {
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		f := bytes.Fields(line)
		if len(f) != 3 || string(f[0]) != "boottime" {
			continue
		}
		secs, err1 := strconv.ParseInt(string(f[1]), 10, 64)
		nsecs, err2 := strconv.ParseInt(string(f[2]), 10, 64)
		if err1 != nil || err2 != nil {
			return 0
		}
		return secs*1_000_000_000 + nsecs
	}
	return 0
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
