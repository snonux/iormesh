package bpf

import (
	"errors"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The kernel floor (decision #50) and the clocksource (decision #51) are
// checked before the object is loaded: an old kernel's verifier refuses the
// compare-and-exchange with a long log that does not say why, and a
// tick-resolution clock would let a stranger pass an activation's bound.

const clocksourcePath = "/sys/devices/system/clocksource/clocksource0/current_clocksource"

// ErrKernelTooOld is a kernel without BPF compare-and-exchange (#50).
var ErrKernelTooOld = errors.New("kernel too old")

// ErrCoarseClock is a clocksource with a tick's resolution (#51).
var ErrCoarseClock = errors.New("coarse clocksource")

// checkKernel is Open's check before any load; tests replace it.
var checkKernel = func() error {
	env := hostHintEnv()
	if err := kernelFloor(env, runtime.GOARCH, ProbeCmpxchg); err != nil {
		return err
	}
	return clocksourceCheck(env)
}

// floorError carries the floor's message and is ErrKernelTooOld.
type floorError struct{ floor, arch, release string }

func (e floorError) Error() string {
	return "iormesh needs Linux " + e.floor + " or later on " + e.arch +
		" (BPF compare-and-exchange, decision #50); this kernel is " + e.release
}

func (floorError) Is(target error) bool { return target == ErrKernelTooOld }

// kernelFloor refuses a kernel without BPF compare-and-exchange. On amd64
// the release decides (every x86_64 JIT from 5.12 has it); one that cannot be
// read or parsed is not refused, the load decides then. Elsewhere the
// release says too little - el9 aarch64 is 5.14 by its version and may
// carry the JIT's atomics backported, upstream arm64 has them from 5.18 -
// so probe, a load of one compare-and-exchange, decides.
func kernelFloor(env hintEnv, arch string, probe func() error) error {
	raw, _ := env.readFile(osReleasePath)
	release := bounded(strings.TrimSpace(string(raw)))
	if arch == "amd64" {
		major, minor, ok := kernelVersion(env)
		if ok && (major < 5 || major == 5 && minor < 12) {
			return floorError{"5.12", "x86_64", release}
		}
		return nil
	}
	if err := probe(); err != nil {
		floor := "5.12"
		if arch == "arm64" {
			floor = "5.18"
		}
		return floorError{floor, arch, release}
	}
	return nil
}

// clocksourceCheck refuses a jiffies clocksource; an unreadable file is not
// refused. A switch to one during a session is not watched: its bounds then
// fail, and each refusal is counted.
func clocksourceCheck(env hintEnv) error {
	raw, err := env.readFile(clocksourcePath)
	if err != nil {
		return nil
	}
	switch name := strings.TrimSpace(string(raw)); name {
	case "jiffies", "refined-jiffies":
		return clockError(name)
	}
	return nil
}

// clockError names the refused clocksource and is ErrCoarseClock.
type clockError string

func (e clockError) Error() string {
	return "iormesh needs a high-resolution clocksource (decision #51); this host's is " + string(e)
}

func (clockError) Is(target error) bool { return target == ErrCoarseClock }

// bpfInsn is struct bpf_insn; regs holds dst in the low nibble, src in the
// high one.
type bpfInsn struct {
	code uint8
	regs uint8
	off  int16
	imm  int32
}

// probeAttr is the head of union bpf_attr for BPF_PROG_LOAD; the kernel
// zero-fills the fields past it.
type probeAttr struct {
	progType, insnCnt  uint32
	insns, license     uint64
	logLevel, logSize  uint32
	logBuf             uint64
	kernVersion, flags uint32
}

// ProbeCmpxchg loads a socket filter that does one 64-bit
// compare-and-exchange on its stack: kernelFloor's probe off amd64,
// exported for the root test that runs it on this host
// (internal/loader_root_test.go). A verifier or JIT without it refuses the
// load (EINVAL, or ENOTSUPP with the JIT always on); a refusal for want of
// privilege says nothing about the floor, so the load decides then.
func ProbeCmpxchg() error {
	insns := []bpfInsn{
		{0xb7, 0x00, 0, 0},     // r0 = 0
		{0x7b, 0x0a, -8, 0},    // *(u64 *)(r10 - 8) = r0
		{0xb7, 0x01, 0, 1},     // r1 = 1
		{0xdb, 0x1a, -8, 0xf1}, // r0 = cmpxchg64(r10 - 8, r0, r1)
		{0xb7, 0x00, 0, 0},     // r0 = 0
		{0x95, 0x00, 0, 0},     // exit
	}
	license := []byte("GPL\x00")
	attr := probeAttr{
		progType: unix.BPF_PROG_TYPE_SOCKET_FILTER,
		insnCnt:  uint32(len(insns)),
		insns:    uint64(uintptr(unsafe.Pointer(&insns[0]))),
		license:  uint64(uintptr(unsafe.Pointer(&license[0]))),
	}
	fd, _, errno := unix.Syscall(unix.SYS_BPF, unix.BPF_PROG_LOAD, uintptr(unsafe.Pointer(&attr)),
		unsafe.Sizeof(attr))
	runtime.KeepAlive(insns)
	runtime.KeepAlive(license)
	if errno == 0 {
		_ = unix.Close(int(fd))
		return nil
	}
	if errno == syscall.EPERM || errno == syscall.EACCES {
		return nil
	}
	return errno
}
