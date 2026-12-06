package internal_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal"
	"git.buetow.org/iormesh/internal/corereloc"
)

// el9BTFs are the Rocky 9.9 kernel's BTF per arch, trimmed by `bpftool gen
// min_core_btf` to the types iormesh.bpf.o's CO-RE relocations name. The
// object is relocated against the file of the arch it was built for: its
// pt_regs accesses follow __TARGET_ARCH, and x86's pt_regs has no field of
// arm64's (task jl4). The x86_64 one came from the kernel-core RPM's vmlinuz
// (scripts/extract-vmlinux, then the .BTF section); the same trim of iom1's
// /sys/kernel/btf/vmlinux is byte-identical. The aarch64 one is the trim of
// the emulated el9 aarch64 guest's /sys/kernel/btf/vmlinux (task 8k4's
// image). Regenerate them when the programs below gain relocations against
// types the files lack (docs/testing.md, "el9 record layout").
var el9BTFs = map[string]string{
	"amd64": filepath.Join("testdata", "btf", "rocky9.9-5.14.0-741.22.1.el9_9.x86_64.min.btf"),
	"arm64": filepath.Join("testdata", "btf", "rocky9.9-5.14.0-741.22.1.el9_9.aarch64.min.btf"),
}

// el9BTF returns the trimmed el9 BTF of the running arch, skipping the test
// on an arch iormesh has none for (el9 ships no other). A listed file that
// is missing - not staged next to the test binary, say - is no skip: it
// fails the test naming the file (task jl4 review: a missing file used to
// surface only as offset mismatches, the relocation falling back to the
// kernel's own BTF).
func el9BTF(t *testing.T) string {
	t.Helper()
	path, ok := el9BTFs[runtime.GOARCH]
	if !ok {
		t.Skipf("no trimmed el9 BTF for %s (internal/btf_root_test.go, el9BTFs)", runtime.GOARCH)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("trimmed el9 BTF %s: %v (stage internal/testdata/btf next to the test binary)", path, err)
	}
	return path
}

// rawSyscallPrograms are the programs whose raw_syscalls record loads
// TestEl9RecordLayout checks, each with the record field it reads: the two
// dispatchers read id, close's enter handler args[0] and its exit handler
// ret.
var rawSyscallPrograms = map[string]string{
	"handle_raw_sys_enter":   "id",
	"handle_raw_sys_exit":    "id",
	"handle_sys_enter_close": "args",
	"handle_sys_exit_close":  "ret",
}

// TestEl9RecordLayout is the el9 regression test of task lb4 that runs on
// any kernel (task of4). RHEL 9's trace_entry is 12 bytes, which moves the
// raw_syscalls record's id to offset 16 and args and ret to 24; upstream's
// is 8 (id 8, args/ret 16). dispatch.c's record structs are CO-RE flavors,
// so libbpf relocates each field to the running kernel's offset. Relocating
// the object against the committed el9 BTF of its arch (el9BTFs) in place
// of the host's (libbpf's btf_custom_path) must therefore yield record
// loads at 16 and 24 (RHEL's trace_entry is the same on aarch64), and
// relocating it against the host BTF the offsets of the host's own tracefs
// format file - which on a 7.x host are the other layout, so a
// fixed-offset struct cannot pass both.
//
// Each program must read its field at the wanted offset and nothing of the
// record below it (readsFieldAt): a load at upstream's lower offset is the
// fixed-layout bug, while a later load (a compiler reading args[1] too, say)
// is no regression, so an exact list match is not required (task bg4).
func TestEl9RecordLayout(t *testing.T) {
	requireRoot(t)
	btf := el9BTF(t)
	el9 := ctxLoadOffsets(t, btf)
	want := map[string]int16{"id": 16, "args": 24, "ret": 24}
	for prog, field := range rawSyscallPrograms {
		if !readsFieldAt(el9[prog], want[field]) {
			t.Errorf("el9 BTF: %s reads the record at %v, want %s at %d and nothing below",
				prog, el9[prog], field, want[field])
		}
	}
	host := ctxLoadOffsets(t, "")
	hostWant := map[string]int16{
		"id":   rawSyscallsOffset(t, "sys_enter", "id"),
		"args": rawSyscallsOffset(t, "sys_enter", "args"),
		"ret":  rawSyscallsOffset(t, "sys_exit", "ret"),
	}
	for prog, field := range rawSyscallPrograms {
		if !readsFieldAt(host[prog], hostWant[field]) {
			t.Errorf("host BTF: %s reads the record at %v, want %s at %d and nothing below (tracefs format)",
				prog, host[prog], field, hostWant[field])
		}
	}
	t.Logf("record loads with el9 BTF %v, with host BTF %v", el9, host)
	checkRelocatesClean(t, btf, seqDataPrograms)
	// The session-start seeding's task-file iterators (internal/c/sock.c;
	// decision #35, task cm4), which nothing attaches at load and which read
	// struct sock, socket, file, inode and tcp_sock fields and, in pod mode,
	// the PID-namespace walk through CO-RE relocations. Their context is a
	// struct of sock.c's own, not vmlinux.h's, so it carries no relocation
	// the trimmed BTF would have to hold.
	checkRelocatesClean(t, btf, []string{"iormesh_seed_listen"})
	checkSeedSockPoison(t, btf)
}

// checkSeedSockPoison is checkRelocatesClean for iormesh_seed_sock, which
// since decision #47 also reads the fields of a process's start. The trimmed
// el9 BTF may lack them, as they came later, and libbpf then poisons those
// reads. So poison is allowed at those instructions only, and only out of
// reach. They are the ones poisoned against the host's BTF without exactly
// these fields, but not against the whole one: a relocation changes no
// instruction's place. Any other missing type or field still fails, as it
// does for the other programs.
func checkSeedSockPoison(t *testing.T, btfPath string) {
	t.Helper()
	const prog = "iormesh_seed_sock"
	whole := poisonSites(relocated(t, "", prog).Insns[prog])
	allowed := slices.DeleteFunc(poisonSites(relocated(t, btfWithout(t, startFields...), prog).Insns[prog]),
		func(at int) bool { return slices.Contains(whole, at) })
	if len(allowed) < len(startFields) {
		t.Errorf("%s: %d poisoned reads without %v, want at least %d", prog, len(allowed), startFields, len(startFields))
	}
	insns := relocated(t, btfPath, prog).Insns[prog]
	for _, at := range poisonSites(insns) {
		if !slices.Contains(allowed, at) {
			t.Errorf("BTF %q: %s instruction %d is libbpf's poison call, and no read of %v. Regenerate the "+
				"trimmed el9 BTF (docs/testing.md, \"el9 record layout\")", btfPath, prog, at, startFields)
		}
	}
	if at, ok := reachablePoison(insns); ok {
		t.Errorf("BTF %q: %s can reach libbpf's poison call at instruction %d", btfPath, prog, at)
	}
}

// startFields are the fields that the reads of a process's start need
// (procstart.c; the last one only iormesh_seed_start, which the iterators
// read, the seeding's and the activation pass's).
var startFields = []string{"group_leader", "start_boottime", "sighand"}

// startPrograms read a process's start, and startFieldPrograms says which
// of them read each field. They are always attached, or run at the start of
// every session (the seeding). handle_sys_enter_close stands for every
// syscall handler: since decision #51 each one's target-set test
// (filter.c's iormesh_gate) reads the start on its activation path.
var (
	startPrograms = []string{"handle_sched_process_exec", "handle_sched_process_exit", "handle_task_newtask",
		"handle_task_newtask_ns", "handle_sys_enter_connect", "handle_sys_exit_accept",
		"handle_sys_exit_accept4", "iormesh_seed_sock", "handle_sys_enter_close"}
	startFieldPrograms = map[string][]string{"group_leader": startPrograms, "start_boottime": startPrograms,
		"sighand": {"iormesh_seed_sock"}}
)

// TestStartFallback (decision #47): each field that the start needs has its
// own check, so that a kernel without it still loads every program, and
// records start 0. Against the host's BTF without just that field, the
// programs that read it must have libbpf's poison at more instructions than
// against the whole one, or this would test nothing, and the others must
// not. They must not be able to reach any (reachablePoison). And this
// kernel's verifier must load all of them, as every other offset is its
// own. Against the host's whole BTF, only the exit handler has poison, on
// its read of signal_struct's group_exit_task, the older name of
// group_exec_task (exec.c), behind that read's own check. The trimmed el9
// BTF is checked for reach only: it may lack other fields, and the host's
// kernel may refuse its offsets. Task vq4 loaded and ran them on el9.
func TestStartFallback(t *testing.T) {
	requireRoot(t)
	host := relocated(t, "", startPrograms...)
	if host.LoadErr != nil {
		t.Errorf("the kernel refuses the programs: %v", host.LoadErr)
	}
	checkPoisonOutOfReach(t, host)
	for _, field := range startFields {
		t.Run("without "+field, func(t *testing.T) {
			res := relocated(t, btfWithout(t, field), startPrograms...)
			if res.LoadErr != nil {
				t.Errorf("the kernel refuses the programs: %v", res.LoadErr)
			}
			for _, prog := range startPrograms {
				more := len(poisonSites(res.Insns[prog])) - len(poisonSites(host.Insns[prog]))
				if reads := slices.Contains(startFieldPrograms[field], prog); (more > 0) != reads {
					t.Errorf("%s has %d more poisoned instructions, reads the field: %v", prog, more, reads)
				}
			}
			checkPoisonOutOfReach(t, res)
		})
	}
	t.Run("el9", func(t *testing.T) { checkPoisonOutOfReach(t, relocated(t, el9BTF(t), startPrograms...)) })
}

// checkPoisonOutOfReach checks that no program of startPrograms in res can
// reach an instruction that libbpf poisoned.
func checkPoisonOutOfReach(t *testing.T, res corereloc.Result) {
	t.Helper()
	for _, prog := range startPrograms {
		if len(res.Insns[prog]) == 0 {
			t.Errorf("no instructions for %s", prog)
		}
		if at, ok := reachablePoison(res.Insns[prog]); ok {
			t.Errorf("%s can reach libbpf's poison call at instruction %d", prog, at)
		}
	}
}

// relocated relocates progs in the embedded object against btfPath ("" = the
// host's BTF).
func relocated(t *testing.T, btfPath string, progs ...string) corereloc.Result {
	t.Helper()
	res, err := corereloc.Relocate(internal.EmbeddedBPFObject(), "iormesh.bpf.o", btfPath, progs)
	if err != nil {
		t.Fatalf("relocate against BTF %q: %v", btfPath, err)
	}
	return res
}

// btfWithout writes a copy of the host's BTF without fields of these names,
// and returns its path. In its string table, which has each name once, it
// changes their first letter. libbpf then finds no such field, while all
// other offsets stay those of the running kernel.
func btfWithout(t *testing.T, names ...string) string {
	t.Helper()
	raw, err := os.ReadFile("/sys/kernel/btf/vmlinux")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		entry := []byte("\x00" + name + "\x00")
		if n := bytes.Count(raw, entry); n != 1 {
			t.Fatalf("the host's BTF has the name %s %d times, want once", name, n)
		}
		raw[bytes.Index(raw, entry)+1] = 'X'
	}
	path := filepath.Join(t.TempDir(), "without.btf")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// poisonSites are the indexes of all instructions libbpf poisoned.
func poisonSites(insns []byte) []int {
	var sites []int
	for from := 0; ; {
		at, ok := poisonedInsn(insns[from*8:])
		if !ok {
			return sites
		}
		from += at
		sites = append(sites, from)
		from++
	}
}

// netnsPrograms read the socket's network namespace (sock.c,
// iormesh_sock_netns), from fields a kernel may lack. They are always
// attached.
var netnsPrograms = []string{"handle_inet_sock_set_state", "handle_sys_exit_accept", "handle_sys_exit_accept4"}

// TestNetnsFallback (phase 2 review of #45): relocated against a BTF
// without one of the fields of the socket's network namespace, the
// programs that read it cannot reach an instruction libbpf poisoned
// (reachablePoison). The verifier then never sees it, as it does not
// check code behind a branch it knows is not taken, and the programs
// report namespace 0. libbpf leaves the poison in the guarded read, which
// is dead code, so looking for poison alone (checkRelocatesClean) would
// not tell; the test also wants it there, or it would not test the
// fallback. The BTF without the field is the host's with skc_net renamed
// (btfWithout), since task kq4 regenerated the trimmed el9 BTF, which has
// the fields, as el9's full BTF does. The same for ns.inum, which pidns.c
// reads for the PID namespace (task js4): without it the programs still
// load, and a pod tracer's walk numbers nothing (tasks named by pointer
// and tasks nested below the namespace read as 0; a current task exactly
// in the namespace is still numbered by the kernel's helper). In that
// case the wanted poison can also be sock.c's guarded net->ns.inum read
// (the same ns_common name), so "poison present" alone does not show the
// pidns read is in these programs: the proof for pidns is that no poison
// is reachable, with the red-first run before the guard. The upid.ns half
// of the guard has no case: "ns" is not a unique name in the BTF. Against
// the host's and el9's BTF there is no poison. That a real el9 kernel
// loads the programs is not tested here.
func TestNetnsFallback(t *testing.T) {
	requireRoot(t)
	for _, c := range []struct {
		name, btf string
		poison    bool
	}{{"el9", el9BTF(t), false}, {"host", "", false}, {"without skc_net", btfWithout(t, "skc_net"), true},
		{"without inum", btfWithout(t, "inum"), true}} {
		res, err := corereloc.Relocate(internal.EmbeddedBPFObject(), "iormesh.bpf.o", c.btf, netnsPrograms)
		if err != nil {
			t.Fatalf("relocate against the %s BTF: %v", c.name, err)
		}
		for _, prog := range netnsPrograms {
			insns := res.Insns[prog]
			at, found := poisonedInsn(insns)
			if len(insns) == 0 || found != c.poison {
				t.Errorf("%s BTF: %s (%d bytes) has poison: %v, want %v", c.name, prog, len(insns), found, c.poison)
			}
			if reached, ok := reachablePoison(insns); ok {
				t.Errorf("%s BTF: %s can reach libbpf's poison call at instruction %d (the first is at %d)",
					c.name, prog, reached, at)
			}
		}
	}
}

// seqDataPrograms are tail-call targets that read tcp_sock fields through
// CO-RE relocations (internal/c/tcpseq.c, tasks xe4 and wi4), so
// rawSyscallPrograms does not cover them: the data calls' enter and exit
// handlers, the msghdr calls' included (task oh4; the mmsg exits reach
// tcpseq.c's check through mmsg.c).
var seqDataPrograms = []string{
	"handle_sys_enter_read", "handle_sys_exit_read",
	"handle_sys_enter_readv", "handle_sys_exit_readv",
	"handle_sys_enter_recvfrom", "handle_sys_exit_recvfrom",
	"handle_sys_enter_recvmsg", "handle_sys_exit_recvmsg",
	"handle_sys_enter_recvmmsg", "handle_sys_exit_recvmmsg",
	"handle_sys_enter_write", "handle_sys_exit_write",
	"handle_sys_enter_writev", "handle_sys_exit_writev",
	"handle_sys_enter_sendto", "handle_sys_exit_sendto",
	"handle_sys_enter_sendfile64", "handle_sys_exit_sendfile64",
	"handle_sys_enter_sendmsg", "handle_sys_exit_sendmsg",
	"handle_sys_enter_sendmmsg", "handle_sys_exit_sendmmsg",
}

// checkRelocatesClean relocates progs against btfPath and requires that no
// instruction is libbpf's poison call: every CO-RE relocation they carry
// found its type and field in that BTF. Only the relocation is checked;
// the host kernel may refuse the el9-relocated programs.
func checkRelocatesClean(t *testing.T, btfPath string, progs []string) {
	t.Helper()
	res, err := corereloc.Relocate(internal.EmbeddedBPFObject(), "iormesh.bpf.o", btfPath, progs)
	if err != nil {
		t.Fatalf("relocate against BTF %q: %v", btfPath, err)
	}
	for _, name := range progs {
		insns, ok := res.Insns[name]
		if !ok {
			t.Errorf("BTF %q: no relocated instructions for %s", btfPath, name)
			continue
		}
		if at, ok := poisonedInsn(insns); ok {
			t.Errorf("BTF %q: %s instruction %d is libbpf's poison call: a CO-RE relocation found "+
				"no matching type or field in that BTF. Regenerate the trimmed el9 BTF "+
				"(docs/testing.md, \"el9 record layout\")", btfPath, name, at)
		}
	}
}

// readsFieldAt reports whether the sorted record load offsets offs
// (recordLoads) contain want and none below it.
func readsFieldAt(offs []int16, want int16) bool {
	return len(offs) > 0 && offs[0] == want
}

// ctxLoadOffsets relocates rawSyscallPrograms in the embedded object
// against btfPath ("" = the host's BTF) and returns each one's record load
// offsets. With a foreign BTF the host's kernel may refuse the programs
// (internal/corereloc says why); the relocation is what is checked.
func ctxLoadOffsets(t *testing.T, btfPath string) map[string][]int16 {
	t.Helper()
	progs := make([]string, 0, len(rawSyscallPrograms))
	for name := range rawSyscallPrograms {
		progs = append(progs, name)
	}
	res, err := corereloc.Relocate(internal.EmbeddedBPFObject(), "iormesh.bpf.o", btfPath, progs)
	if err != nil {
		t.Fatalf("relocate against BTF %q: %v", btfPath, err)
	}
	if res.LoadErr != nil {
		t.Logf("BTF %q: %v (the relocation is what is checked)", btfPath, res.LoadErr)
	}
	got := map[string][]int16{}
	for name, insns := range res.Insns {
		if at, ok := poisonedInsn(insns); ok {
			t.Fatalf("BTF %q: %s instruction %d is libbpf's poison call: a CO-RE relocation found no "+
				"matching type or field in that BTF. Regenerate the trimmed el9 BTF for the "+
				"object's current relocations (docs/testing.md, \"el9 record layout\")", btfPath, name, at)
		}
		got[name] = recordLoads(insns)
	}
	return got
}

// poisonedInsn reports the index of the first instruction libbpf poisoned
// because a CO-RE relocation failed (bpf_core_poison_insn: a helper call
// with imm 0xbad2310, which the verifier would reject as an unknown
// helper), and whether there is one. A trimmed BTF that lacks a type a
// newer relocation names fails this way; without the check its offsets
// would just come out wrong, the poisoned load missing from recordLoads
// (task bg4).
func poisonedInsn(insns []byte) (int, bool) {
	const (
		call   = 0x85
		poison = 0xbad2310
	)
	for i := 0; i+8 <= len(insns); i += 8 {
		if insns[i] == call && binary.LittleEndian.Uint32(insns[i+4:]) == poison {
			return i / 8, true
		}
	}
	return 0, false
}

// recordLoads returns the sorted, distinct offsets of the memory loads
// through a register holding the context (r1 at entry, every register
// copied from it, and every register reloaded from a stack slot it was
// spilled to), at offset 8 and beyond: the record's fields. The first 8
// bytes are the pt_regs pointer the stack helpers read, not a field. The
// scan is linear and forgets the context at each exit (a subprogram's r1
// is its own): the dispatchers and close's handlers save their context once
// at entry, to a register or a stack slot, which a linear scan follows.
func recordLoads(insns []byte) []int16 {
	const (
		classMask = 0x07
		classLD   = 0x00
		classLDX  = 0x01
		classALU  = 0x04
		classALU6 = 0x07
		modeMask  = 0xe0
		modeMEM   = 0x60
		mov64X    = 0xbf
		call      = 0x85
		exit      = 0x95
		ldImm64   = 0x18
		stxDW     = 0x7b
		frame     = 10
	)
	ctx := map[byte]bool{1: true}
	spilled := map[int16]bool{}
	seen := map[int16]bool{}
	for i := 0; i+8 <= len(insns); i += 8 {
		code, dst, src := insns[i], insns[i+1]&0x0f, insns[i+1]>>4
		off := int16(binary.LittleEndian.Uint16(insns[i+2:]))
		switch {
		case code == stxDW && dst == frame:
			spilled[off] = ctx[src]
		case code&classMask == classLDX && code&modeMask == modeMEM && src == frame:
			ctx[dst] = spilled[off]
		case code&classMask == classLDX && code&modeMask == modeMEM:
			if ctx[src] && off >= 8 {
				seen[off] = true
			}
			delete(ctx, dst)
		case code == mov64X:
			ctx[dst] = ctx[src]
		case code == call:
			for r := byte(0); r <= 5; r++ {
				delete(ctx, r)
			}
		case code == exit:
			ctx, spilled = map[byte]bool{}, map[int16]bool{}
		case code == ldImm64:
			delete(ctx, dst)
			i += 8
		case code&classMask == classLD || code&classMask == classALU || code&classMask == classALU6:
			delete(ctx, dst)
		}
	}
	offs := make([]int16, 0, len(seen))
	for off := range seen {
		offs = append(offs, off)
	}
	sort.Slice(offs, func(a, b int) bool { return offs[a] < offs[b] })
	return offs
}

// rawSyscallsOffset reads field's offset in the host's raw_syscalls event
// record from its tracefs format file.
func rawSyscallsOffset(t *testing.T, event, field string) int16 {
	t.Helper()
	for _, root := range []string{"/sys/kernel/tracing", "/sys/kernel/debug/tracing"} {
		off, err := formatOffset(filepath.Join(root, "events", "raw_syscalls", event, "format"), field)
		if err == nil {
			return off
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("raw_syscalls/%s: %v", event, err)
		}
	}
	t.Fatalf("raw_syscalls/%s: no tracefs format file", event)
	return 0
}

// formatOffset returns the offset of field in a tracefs event format file
// ("field:long id;\toffset:8;\tsize:8;..."; an array's name carries its
// length, "args[6]"). A missing file or field is os.ErrNotExist.
func formatOffset(path, field string) (int16, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Split(strings.TrimSpace(line), ";")
		if len(parts) < 2 || !strings.HasPrefix(parts[0], "field:") {
			continue
		}
		decl := strings.Fields(parts[0])
		name, _, _ := strings.Cut(decl[len(decl)-1], "[")
		if name != field {
			continue
		}
		off, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(parts[1]), "offset:"), 10, 16)
		if err != nil {
			return 0, fmt.Errorf("%s: field %s: %w", path, field, err)
		}
		return int16(off), nil
	}
	return 0, fmt.Errorf("%s: field %s: %w", path, field, os.ErrNotExist)
}
