package tracepoints

import (
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// TestFamilySyscallsAreAttachableKinds: every syscall a family can attach
// has a generated enter/exit pair and a schema kind, so no -trace-families
// selection attaches nothing for a name or writes events the sink rejects.
func TestFamilySyscallsAreAttachableKinds(t *testing.T) {
	for _, name := range SyscallsFor(AllFamilies()) {
		for _, tp := range []string{"sys_enter_" + name, "sys_exit_" + name} {
			if !slices.Contains(List, tp) {
				t.Errorf("family syscall %q: no generated tracepoint %s", name, tp)
			}
		}
		if !schema.KnownKind(name) {
			t.Errorf("family syscall %q is not a schema kind", name)
		}
	}
}

func TestParseTraceFamilies(t *testing.T) {
	tests := []struct {
		raw     string
		want    []TraceFamily
		wantErr bool
	}{
		{raw: "", want: []TraceFamily{FamilyFile, FamilySocket}},
		{raw: " , ", want: []TraceFamily{FamilyFile, FamilySocket}},
		{raw: "signal,ipc", want: []TraceFamily{FamilyFile, FamilySocket, FamilyIPC, FamilySignal}},
		{raw: "IPC, ipc", want: []TraceFamily{FamilyFile, FamilySocket, FamilyIPC}},
		{raw: "file", want: []TraceFamily{FamilyFile, FamilySocket}},
		{raw: "poll,all", want: AllFamilies()},
		{raw: "signals", wantErr: true},
		{raw: "all,bogus", wantErr: true},
		{raw: "bogus,all", wantErr: true},
		{raw: "FS", wantErr: true}, // ior's family names are not iormesh's
	}
	for _, tt := range tests {
		got, err := ParseTraceFamilies(tt.raw)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseTraceFamilies(%q) error %v, want error %v", tt.raw, err, tt.wantErr)
			continue
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("ParseTraceFamilies(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}

// TestDefaultSetIsFileAndSocket: the defaults are decision #7's, and the
// opt-in families' syscalls stay out of them.
func TestDefaultSetIsFileAndSocket(t *testing.T) {
	def := DefaultSyscalls()
	for _, sc := range []string{"openat", "statx", "fcntl", "connect", "bind", "sendto", "recvfrom"} {
		if !slices.Contains(def, sc) {
			t.Errorf("default set lacks %s", sc)
		}
	}
	for _, f := range []TraceFamily{FamilyIPC, FamilySignal, FamilyPoll, FamilyZeroCopy} {
		for _, sc := range familySyscalls[f] {
			if slices.Contains(def, sc) {
				t.Errorf("opt-in %s syscall %s is in the default set", f, sc)
			}
		}
	}
}

// TestFchrootAttachesNowhere: fchroot, the syscall Linux 7.3 added, has
// generated handlers (the pinned set is that kernel's, decision #75) and is
// in no family, like chroot and fchdir: taking the 7.3 set changed no
// attach set. A family that takes it needs a schema kind and a correlator
// shape first (TestFamilySyscallsAreAttachableKinds).
func TestFchrootAttachesNowhere(t *testing.T) {
	for _, tp := range []string{"sys_enter_fchroot", "sys_exit_fchroot"} {
		if !slices.Contains(List, tp) {
			t.Errorf("no generated tracepoint %s: the pinned set is not Linux 7.3's", tp)
		}
	}
	for _, sc := range []string{"fchroot", "chroot", "fchdir"} {
		if slices.Contains(SyscallsFor(AllFamilies()), sc) {
			t.Errorf("%s is in a trace family", sc)
		}
	}
}

// TestSyscallsForDeduplicates: read/write/close are in two families and
// appear once.
func TestSyscallsForDeduplicates(t *testing.T) {
	got := SyscallsFor([]TraceFamily{FamilyFile, FamilySocket})
	seen := map[string]bool{}
	for _, sc := range got {
		if seen[sc] {
			t.Errorf("%s listed twice", sc)
		}
		seen[sc] = true
	}
}

// TestSelectFamilies: -no-trace-families leaves the file family out of
// what -trace-families selected (decision #72), and nothing else: socket
// cannot be left out, an unknown name is an error, and naming file on both
// flags contradicts itself. Without it the selection is
// ParseTraceFamilies', so every older command line keeps its meaning.
func TestSelectFamilies(t *testing.T) {
	tests := []struct {
		add, leaveOut string
		want          []TraceFamily
		wantErr       string
	}{
		{want: []TraceFamily{FamilyFile, FamilySocket}},
		{add: "ipc", want: []TraceFamily{FamilyFile, FamilySocket, FamilyIPC}},
		{leaveOut: "file", want: []TraceFamily{FamilySocket}},
		{leaveOut: " File , file ", want: []TraceFamily{FamilySocket}},
		{add: "ipc", leaveOut: "file", want: []TraceFamily{FamilySocket, FamilyIPC}},
		{add: "all", leaveOut: "file", want: AllFamilies()[1:]},
		{leaveOut: "socket", wantErr: "only file can be left out"},
		{leaveOut: "file,ipc", wantErr: "only file can be left out"},
		{leaveOut: "bogus", wantErr: "only file can be left out"},
		{leaveOut: "all", wantErr: "only file can be left out"},
		{add: "file", leaveOut: "file", wantErr: "names file"},
		{add: "ipc,FILE", leaveOut: "file", wantErr: "names file"},
		{add: "bogus", leaveOut: "file", wantErr: "unknown trace family"},
	}
	for _, tt := range tests {
		got, err := SelectFamilies(tt.add, tt.leaveOut)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("SelectFamilies(%q, %q) error %v, want one with %q", tt.add, tt.leaveOut, err, tt.wantErr)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("SelectFamilies(%q, %q) = %v, %v; want %v", tt.add, tt.leaveOut, got, err, tt.want)
		}
	}
}

// TestSocketFamilyAloneKeepsItsDescriptors: without the file family the
// socket family still attaches the calls a socket's descriptor goes
// through - its data (readv and writev besides read and write) and its
// copies and close-on-exec flag (dup, dup2, dup3, fcntl), which the
// correlator's fd table follows - and none of the file surface: no open
// (so no scenario marker either), no stat, no positional I/O.
func TestSocketFamilyAloneKeepsItsDescriptors(t *testing.T) {
	got := SyscallsFor([]TraceFamily{FamilySocket})
	for _, sc := range []string{"read", "write", "close", "readv", "writev", "dup", "dup2", "dup3", "fcntl",
		"connect", "accept4", "sendmsg"} {
		if !slices.Contains(got, sc) {
			t.Errorf("the socket family alone lacks %s", sc)
		}
	}
	for _, sc := range []string{"open", "openat", "openat2", "newfstat", "statx", "pread64", "pwrite64",
		"preadv", "unlink", "rename"} {
		if slices.Contains(got, sc) {
			t.Errorf("the socket family alone attaches %s", sc)
		}
	}
	if def, with := DefaultSyscalls(), SyscallsFor(DefaultFamilies()); !slices.Equal(def, with) {
		t.Errorf("default set changed: %v", def)
	}
}

// TestFdFilteredSyscallsAreSocketFamily: the calls the kernel judges by
// descriptor in a run without the file family are exactly the socket
// family's calls that any descriptor can make; the rest of the family
// fails on a file (ENOTSOCK) and needs no judging.
func TestFdFilteredSyscallsAreSocketFamily(t *testing.T) {
	sock := SyscallsFor([]TraceFamily{FamilySocket})
	for _, sc := range FdFilteredSyscalls() {
		if !slices.Contains(sock, sc) {
			t.Errorf("%s is judged by descriptor but not in the socket family", sc)
		}
	}
	want := []string{"read", "write", "close", "readv", "writev", "dup", "dup2", "dup3", "fcntl"}
	if got := FdFilteredSyscalls(); !slices.Equal(got, want) {
		t.Errorf("FdFilteredSyscalls() = %v, want %v", got, want)
	}
}
