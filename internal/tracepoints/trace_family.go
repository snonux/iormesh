package tracepoints

import (
	"fmt"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/csvlist"
)

// TraceFamily is one of iormesh's event families (docs/decisions.md
// #7): the unit `iormesh run -trace-families` turns on. It follows ior's
// trace-family concept (-trace-families), but over iormesh's own grouping:
// ior's families (types.SyscallFamily) put sendfile and splice under
// Network and pipes under IPC, while a family here is what the correlator
// models together — and every syscall in one has a schema kind and a
// correlator shape, so no selection can attach a syscall the trace could
// not write.
type TraceFamily string

// The families. file and socket are on by default, like lifecycle — the
// fork, exec and exit probes, which are not selectable at all because they
// decide what is traced (bpf.ControlProbes). The rest are opt-in: S3 found
// the consumer's per-event cost, not the probes, limits throughput
// (decision #25), so every family that can fire at syscall frequency waits
// to be asked for (decision #7).
const (
	// FamilyFile is M1's open/read/write/close and M2's file surface and
	// fd lifecycle (steps 4–6).
	FamilyFile TraceFamily = "file"
	// FamilySocket is the TCP connect/accept of M1 plus bind and the
	// datagram calls sendto/recvfrom (M2 step 7): unix sockets and UDP
	// are sockets, and their addresses ride on these calls. The msghdr
	// data calls sendmsg/recvmsg/sendmmsg/recvmmsg joined in task oh4.
	FamilySocket TraceFamily = "socket"
	// FamilyIPC is pipes and socketpairs: both ends at once, one
	// connection node.
	FamilyIPC TraceFamily = "ipc"
	// FamilySignal is kill/tgkill/tkill and signal:signal_generate, the
	// delivery with its sender.
	FamilySignal TraceFamily = "signal"
	// FamilyPoll is epoll and poll: registrations and the waits, whose
	// latency is the time a thread blocked.
	FamilyPoll TraceFamily = "poll"
	// FamilyZeroCopy is sendfile, splice, tee and copy_file_range: data
	// that moves without a read or write.
	FamilyZeroCopy TraceFamily = "zerocopy"
)

// allFamilies is every family in documentation order; "all" selects them.
var allFamilies = []TraceFamily{
	FamilyFile, FamilySocket, FamilyIPC, FamilySignal, FamilyPoll, FamilyZeroCopy,
}

// familySyscalls lists each family's syscalls (bare tracepoint names).
// read, write and close sit in file and in socket: they are the I/O of
// every fd, so either family alone still sees a connection's data. So do
// readv, writev and the descriptor calls (socketDescriptorSyscalls): a
// run without the file family (decision #72) needs them for its sockets.
var familySyscalls = map[TraceFamily][]string{
	FamilyFile:   append(m1FileSyscalls(), fileSurfaceSyscalls()...),
	FamilySocket: socketSyscalls(),
	FamilyIPC:    {"pipe", "pipe2", "socketpair"},
	FamilySignal: {"kill", "tgkill", "tkill"},
	FamilyPoll: {"epoll_create", "epoll_create1", "epoll_ctl", "epoll_wait",
		"epoll_pwait", "epoll_pwait2", "poll", "ppoll"},
	FamilyZeroCopy: {"sendfile64", "splice", "tee", "copy_file_range"},
}

// DefaultFamilies returns the families attached without -trace-families.
func DefaultFamilies() []TraceFamily {
	return []TraceFamily{FamilyFile, FamilySocket}
}

// AllFamilies returns every family, defaults first.
func AllFamilies() []TraceFamily {
	return slices.Clone(allFamilies)
}

// ParseTraceFamilies parses -trace-families: a comma-separated list of
// family names, or "all". The result always holds the default families
// first — the flag adds opt-in families, it cannot drop file or socket,
// since the loopback join needs the socket calls and leaving file out is
// -no-trace-families' to say (SelectFamilies) — then the named ones in
// documentation order, each once. An empty value is the default set.
func ParseTraceFamilies(raw string) ([]TraceFamily, error) {
	want, all, err := namedFamilies(raw)
	if err != nil {
		return nil, err
	}
	return familiesOf(want, all), nil
}

// namedFamilies is the set of families raw names, and whether it says
// "all". all is told apart from the set because SelectFamilies needs to
// know whether file was asked for by name.
func namedFamilies(raw string) (want map[TraceFamily]bool, all bool, err error) {
	want = map[TraceFamily]bool{}
	for _, name := range csvlist.Split(raw) {
		name = strings.ToLower(name)
		if name == "all" {
			all = true // the loop goes on: "all,bogus" still names a bogus one
			continue
		}
		f := TraceFamily(name)
		if _, ok := familySyscalls[f]; !ok {
			return nil, false, fmt.Errorf("unknown trace family %q (want %s or all)", name, familyNames())
		}
		want[f] = true
	}
	return want, all, nil
}

// familiesOf is the selection of the named families: every family for
// "all", else the defaults and the named ones, in documentation order.
func familiesOf(want map[TraceFamily]bool, all bool) []TraceFamily {
	if all {
		return AllFamilies()
	}
	for _, f := range DefaultFamilies() {
		want[f] = true
	}
	var out []TraceFamily
	for _, f := range allFamilies {
		if want[f] {
			out = append(out, f)
		}
	}
	return out
}

// SelectFamilies is the selection of a run: -trace-families (add) with the
// families of -no-trace-families (leaveOut) taken out (decision #72). Only
// file can be left out: it is the family a run that looks at the network
// can do without, while a run without socket could not join anything.
// Naming file on both flags is refused rather than resolved, since either
// answer would surprise; "all" with file left out is every other family.
// An empty leaveOut is ParseTraceFamilies(add), so a command line older
// than the flag selects what it always did.
func SelectFamilies(add, leaveOut string) ([]TraceFamily, error) {
	want, all, err := namedFamilies(add)
	if err != nil {
		return nil, err
	}
	noFile := false
	for _, name := range csvlist.Split(leaveOut) {
		if TraceFamily(strings.ToLower(name)) != FamilyFile {
			return nil, fmt.Errorf("cannot leave out trace family %q: only file can be left out", name)
		}
		noFile = true
	}
	if noFile && want[FamilyFile] {
		return nil, fmt.Errorf("-trace-families names file and -no-trace-families leaves it out")
	}
	out := familiesOf(want, all)
	if !noFile {
		return out, nil
	}
	return slices.DeleteFunc(out, func(f TraceFamily) bool { return f == FamilyFile }), nil
}

// TracesFiles reports whether families holds the file family: whether
// the run's trace can hold a file's I/O at all.
func TracesFiles(families []TraceFamily) bool {
	return slices.Contains(families, FamilyFile)
}

// Names returns the families' names, as the session header records them
// (schema.Session.Families).
func Names(families []TraceFamily) []string {
	names := make([]string, len(families))
	for i, f := range families {
		names[i] = string(f)
	}
	return names
}

// FdFilteredSyscalls are the socket family's calls that any descriptor
// can make: the stream calls and close (sharedFdSyscalls) and the
// descriptor calls (socketDescriptorSyscalls). In a run without the file
// family the kernel judges each of them by its descriptor and sends
// nothing for one that is not a socket (internal/c/fdfilter.c; the
// generator's fdFilterArgs names the same calls, which
// internal/generate's TestFdFilterCoversTheSharedCalls holds). The rest
// of the family takes a socket or fails with ENOTSOCK.
func FdFilteredSyscalls() []string {
	return append(sharedFdSyscalls(), socketDescriptorSyscalls()...)
}

// SyscallsFor returns the syscalls of the given families, each once, in
// family order. The slice is fresh.
func SyscallsFor(families []TraceFamily) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range families {
		for _, sc := range familySyscalls[f] {
			if !seen[sc] {
				seen[sc] = true
				out = append(out, sc)
			}
		}
	}
	return out
}

// familyNames lists the family names for an error message.
func familyNames() string {
	return strings.Join(Names(allFamilies), ", ")
}
