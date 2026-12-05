package bpf

import (
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/types"
)

// rawWord is the first 8 bytes of a map value holding word w, padded as a
// target_map value is.
func rawWord(w uint64) []byte {
	return binary.NativeEndian.AppendUint64(nil, w)[:8:8]
}

// TestWordsOf: only UNANN and TRACED words are live; a value that cannot be
// read or is shorter than a word is skipped (decision #57's map check, and
// the sweep's walk).
func TestWordsOf(t *testing.T) {
	values := map[uint32][]byte{
		1: rawWord(word(stateUnann, 100)),
		2: rawWord(word(stateTraced, 200)),
		3: rawWord(word(stateNone, 300)),
		4: rawWord(word(statePending, 400)),
		5: {1, 2, 3},
	}
	get := func(pid uint32) ([]byte, error) {
		if v, ok := values[pid]; ok {
			return v, nil
		}
		return nil, errors.New("gone")
	}
	got := wordsOf([]uint32{1, 2, 3, 4, 5, 6}, types.ClassFollowed, get)
	want := []Word{{Pid: 1, Class: types.ClassFollowed, State: stateUnann, Time: 100},
		{Pid: 2, Class: types.ClassFollowed, State: stateTraced, Time: 200}}
	if !slices.Equal(got, want) {
		t.Fatalf("words %+v, want %+v", got, want)
	}
}

// TestStranded: the sweep withdraws an UNANN word older than its limit
// whose pid has no process, or one that started after the bound; not a
// TRACED word, a young one, or one a process can still activate.
func TestStranded(t *testing.T) {
	procs := map[uint32]uint64{3: 50, 4: 150}
	proc := func(pid uint32) (uint64, bool) {
		start, ok := procs[pid]
		return start, ok
	}
	words := []Word{
		{Pid: 1, State: stateUnann, Time: 100},  // no process: withdrawn
		{Pid: 2, State: stateTraced, Time: 100}, // traced: kept
		{Pid: 3, State: stateUnann, Time: 100},  // started before the bound: kept
		{Pid: 4, State: stateUnann, Time: 100},  // a stranger: withdrawn
		{Pid: 5, State: stateUnann, Time: 900},  // younger than the limit: kept
	}
	var pids []uint32
	for _, w := range stranded(words, 500, proc) {
		pids = append(pids, w.Pid)
	}
	if !slices.Equal(pids, []uint32{1, 4}) {
		t.Fatalf("withdrawn %v, want [1 4]", pids)
	}
}

// TestSweepLimit: a word must be age old on the boot clock before the
// sweep may withdraw it, also on a host that booted less than age ago:
// there no word is that old, and the limit must not wrap below zero to
// make every word old (task vq4: TestAdoptSweep's Sweep(time.Hour)
// withdrew two young words in an el9 guest up for minutes).
func TestSweepLimit(t *testing.T) {
	const s = uint64(time.Second)
	for _, c := range []struct {
		now   uint64
		age   time.Duration
		limit uint64
		ok    bool
	}{
		{now: 3600 * s, age: 10 * time.Second, limit: 3590 * s, ok: true},
		{now: 10 * s, age: 10 * time.Second, limit: 0, ok: true},
		{now: 5 * s, age: 10 * time.Second, ok: false},
		{now: 600 * s, age: time.Hour, ok: false},
	} {
		limit, ok := sweepLimit(c.now, c.age)
		if ok != c.ok || (ok && limit != c.limit) {
			t.Errorf("sweepLimit(%d, %v) = %d, %v; want %d, %v", c.now, c.age, limit, ok, c.limit, c.ok)
		}
	}
}

// TestNewProcessFork: the forced loss of the end-to-end test drops only a
// new process's fork record, never a new thread's or another record.
func TestNewProcessFork(t *testing.T) {
	cases := []struct {
		rec  any
		want bool
	}{
		{&types.TaskNewtaskEvent{Pid: 20, Tid: 20, CreatorPid: 10}, true},
		{&types.TaskNewtaskEvent{Pid: 10, Tid: 21, CreatorPid: 10}, false},
		{&types.TaskNewtaskEvent{Pid: 10, Tid: 10, CreatorPid: 10}, false},
		{&types.ProcessExitEvent{Pid: 20, Tid: 20}, false},
	}
	for i, c := range cases {
		if got := newProcessFork(c.rec); got != c.want {
			t.Errorf("case %d (%T): %v, want %v", i, c.rec, got, c.want)
		}
	}
}
