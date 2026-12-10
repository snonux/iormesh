package generate

import (
	"strings"
	"testing"
)

const sampleSysnum = `package unix

const (
	SYS_READ    = 0
	SYS_FSTAT   = 5
	SYS_UNAME   = 63
	SYS_UMOUNT2 = 166
)
`

const sampleSysnumC = `SEC("tracepoint/syscalls/sys_enter_read")
SEC("tracepoint/syscalls/sys_exit_read")
SEC("tracepoint/syscalls/sys_enter_newfstat")
SEC("tracepoint/syscalls/sys_enter_newuname")
SEC("tracepoint/syscalls/sys_enter_umount")
SEC("tracepoint/syscalls/sys_enter_open")
`

// TestGenerateSyscallNumbersGo: a tracepoint name resolves directly or
// through its alias (newfstat -> fstat, umount -> umount2), each syscall
// once, and one without a number on the arch is reported, not guessed.
func TestGenerateSyscallNumbersGo(t *testing.T) {
	got, err := GenerateSyscallNumbersGo(strings.NewReader(sampleSysnumC),
		strings.NewReader(sampleSysnum), "amd64", "x/sys test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"read": 0,`, `"newfstat": 5,`, `"newuname": 63,`,
		`"umount": 166,`, "from x/sys test. DO NOT EDIT.", "their amd64"} {
		if !strings.Contains(got.Source, want) {
			t.Errorf("table lacks %q:\n%s", want, got.Source)
		}
	}
	if strings.Count(got.Source, `"read"`) != 1 {
		t.Errorf("read listed more than once:\n%s", got.Source)
	}
	if len(got.Unresolved) != 1 || got.Unresolved[0] != "open" {
		t.Errorf("unresolved %v, want [open]", got.Unresolved)
	}
}

// TestGenerateSyscallNumbersGoRejectsEmptySource: a file without SYS_
// constants (a wrong path, a renamed x/sys file) is an error, not an empty
// table that would leave every syscall untraced.
func TestGenerateSyscallNumbersGoRejectsEmptySource(t *testing.T) {
	_, err := GenerateSyscallNumbersGo(strings.NewReader(sampleSysnumC),
		strings.NewReader("package unix\n"), "amd64", "x/sys test")
	if err == nil {
		t.Fatal("no error for a source without SYS_ constants")
	}
}

// TestGenerateSyscallNumbersGoBeyondXSys: a syscall newer than the pinned
// x/sys takes its number from syscallNumbersBeyondXSys (fchroot, Linux
// 7.3), on every arch, so the generation host's newest syscall does not
// stop mage generate; a syscall in neither source stays unresolved.
func TestGenerateSyscallNumbersGoBeyondXSys(t *testing.T) {
	const c = `SEC("tracepoint/syscalls/sys_enter_read")
SEC("tracepoint/syscalls/sys_enter_fchroot")
SEC("tracepoint/syscalls/sys_enter_open")
`
	for _, arch := range []string{"amd64", "arm64"} {
		got, err := GenerateSyscallNumbersGo(strings.NewReader(c),
			strings.NewReader(sampleSysnum), arch, "x/sys test")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got.Source, `"fchroot": 472,`) {
			t.Errorf("%s: table lacks fchroot's 472:\n%s", arch, got.Source)
		}
		if len(got.Unresolved) != 1 || got.Unresolved[0] != "open" {
			t.Errorf("%s: unresolved %v, want [open]", arch, got.Unresolved)
		}
		if len(got.Redundant) != 0 {
			t.Errorf("%s: redundant %v, want none", arch, got.Redundant)
		}
	}
}

// TestGenerateSyscallNumbersGoXSysWins: once x/sys knows a syscall of
// syscallNumbersBeyondXSys, its number is the one used and the entry is
// reported redundant; a number that disagrees is an error, never a silent
// choice between two slots.
func TestGenerateSyscallNumbersGoXSysWins(t *testing.T) {
	const c = `SEC("tracepoint/syscalls/sys_enter_fchroot")` + "\n"
	agree := "package unix\n\nconst (\n\tSYS_FCHROOT = 472\n)\n"
	got, err := GenerateSyscallNumbersGo(strings.NewReader(c), strings.NewReader(agree), "amd64", "x/sys test")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Source, `"fchroot": 472,`) || len(got.Redundant) != 1 || got.Redundant[0] != "fchroot" {
		t.Errorf("redundant %v, want [fchroot]; table:\n%s", got.Redundant, got.Source)
	}
	differ := "package unix\n\nconst (\n\tSYS_FCHROOT = 473\n)\n"
	if _, err := GenerateSyscallNumbersGo(strings.NewReader(c), strings.NewReader(differ), "amd64", "x/sys test"); err == nil {
		t.Fatal("no error for a number that disagrees with x/sys")
	}
}

// TestSyscallNumbersReport: an unresolved syscall fails the generation
// host's arch and is only named for another; a redundant entry is named
// with the table to delete it from; a clean table prints nothing.
func TestSyscallNumbersReport(t *testing.T) {
	n := SyscallNumbers{Unresolved: []string{"open"}, Redundant: []string{"fchroot"}}
	if _, err := n.Report("amd64", "amd64", "x/sys test"); err == nil ||
		!strings.Contains(err.Error(), "without a amd64 number in x/sys test: open") {
		t.Errorf("host arch: err = %v, want the unresolved open", err)
	}
	got, err := n.Report("arm64", "amd64", "x/sys test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"arm64: 1 syscalls without a number, left out: open\n",
		"x/sys test numbers fchroot itself now; delete them from syscallNumbersBeyondXSys"} {
		if !strings.Contains(got, want) {
			t.Errorf("report %q lacks %q", got, want)
		}
	}
	if got, err := (SyscallNumbers{}).Report("amd64", "amd64", "x/sys test"); err != nil || got != "" {
		t.Errorf("clean table: %q, %v; want nothing", got, err)
	}
}

// TestSyscallNumbersBeyondXSysAreArchIndependent: the table has one number
// per syscall for every arch, which holds only from 424 on, where Linux 5.1
// unified the numbering of new syscalls across arches.
func TestSyscallNumbersBeyondXSysAreArchIndependent(t *testing.T) {
	for name, nr := range syscallNumbersBeyondXSys {
		if nr < 424 {
			t.Errorf("%s: number %d is below 424, so it differs per arch", name, nr)
		}
	}
}
