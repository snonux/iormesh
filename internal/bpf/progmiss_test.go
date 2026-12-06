package bpf

import (
	"errors"
	"slices"
	"testing"
)

// TestLossesKeepSkippedProgramsApart: a program run the kernel skipped is
// possible loss, counted host-wide before the target filter, so it is not
// in Total - the lost records drop events and the summary report (task
// vd4) - while failed reservations and undecodable records are.
func TestLossesKeepSkippedProgramsApart(t *testing.T) {
	tests := []struct {
		name string
		l    Losses
		want uint64
	}{
		{"skips only", Losses{Missed: 691}, 0},
		{"ring drops", Losses{Kernel: 2, Missed: 5}, 2},
		{"every kind", Losses{Kernel: 2, Missed: 5, Unknown: 1, Malformed: 3, Short: 1}, 7},
	}
	for _, tt := range tests {
		if got := tt.l.Total(); got != tt.want {
			t.Errorf("%s: Total() = %d, want %d", tt.name, got, tt.want)
		}
	}
}

// TestReadProgSkips sums the attached programs' misses, names the ones
// that were skipped (task hs4), and fails on an unreadable one: a loss
// counter that cannot be read must not read as 0.
func TestReadProgSkips(t *testing.T) {
	misses := map[int]uint64{3: 710, 4: 1503, 5: 0, 6: 2}
	read := func(fd int) (uint64, error) {
		n, ok := misses[fd]
		if !ok {
			return 0, errors.New("no such program")
		}
		return n, nil
	}
	progs := []attachedProg{{"handle_raw_sys_exit", 3}, {"handle_inet_sock_set_state", 6},
		{"handle_raw_sys_enter", 4}, {"handle_sched_process_exit", 5}}
	total, skips, err := readProgSkips(progs, read)
	want := []ProgramSkips{{"handle_inet_sock_set_state", 2}, {"handle_raw_sys_enter", 1503},
		{"handle_raw_sys_exit", 710}}
	if err != nil || total != 2215 || !slices.Equal(skips, want) {
		t.Fatalf("readProgSkips = %d, %v, %v; want 2215, %v", total, skips, err, want)
	}
	if _, _, err := readProgSkips([]attachedProg{{"a", 3}, {"b", 9}}, read); err == nil {
		t.Fatal("an unreadable program read as no misses")
	}
}

// TestNoteProgOnce: a program attached to several events has one
// counter, which is read once.
func TestNoteProgOnce(t *testing.T) {
	var tr Tracer
	tr.noteProg("p", 3)
	tr.noteProg("p", 4)
	tr.noteProg("q", 5)
	if len(tr.progs) != 2 || tr.progs[0].fd != 3 {
		t.Fatalf("progs %+v, want p (fd 3) and q once each", tr.progs)
	}
}

// BenchmarkReadProgSkips is the CPU cost, beyond the BPF_OBJ_GET_INFO_BY_FD
// syscalls themselves (one per program, the same as before task hs4), that
// naming the skipped programs adds to every 200 ms loss poll: twelve
// programs, half of them skipped, with a reader that costs nothing.
func BenchmarkReadProgSkips(b *testing.B) {
	progs := make([]attachedProg, 12)
	for i := range progs {
		progs[i] = attachedProg{name: string(rune('a'+11-i)) + "_prog", fd: i}
	}
	read := func(fd int) (uint64, error) { return uint64(fd % 2 * 100), nil }
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := readProgSkips(progs, read); err != nil {
			b.Fatal(err)
		}
	}
}
