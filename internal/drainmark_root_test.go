package internal_test

import (
	"testing"
	"time"

	ibpf "iormesh/internal/bpf"
	"iormesh/internal/types"
)

// TestDrainMarkAfterRecords (decision #45): the mark asked for after a
// target's opens comes after the records of all of them, on a ring that
// is then idle too, and only once.
func TestDrainMarkAfterRecords(t *testing.T) {
	const pokes = 50
	tg := startTarget(t)
	tr := openTracer(t, tg.pid())
	for range 2 {
		for range pokes {
			tg.poke(t)
		}
		if err := tr.MarkDrain(); err != nil {
			t.Fatal(err)
		}
		if opens := opensUntilMark(t, tr, tg.pid()); opens != pokes {
			t.Fatalf("%d of the %d opens came before the mark", opens, pokes)
		}
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	for batch := range tr.Records() {
		for _, rec := range batch {
			if _, ok := rec.(ibpf.DrainMark); ok {
				t.Fatal("a mark nobody asked for")
			}
		}
	}
	if err := tr.MarkDrain(); err == nil {
		t.Fatal("a closed tracer takes a mark")
	}
}

// opensUntilMark counts pid's opens of probePath up to the next mark.
func opensUntilMark(t *testing.T, tr *ibpf.Tracer, pid uint32) int {
	t.Helper()
	opens := 0
	deadline := time.After(5 * time.Second)
	for {
		select {
		case batch, ok := <-tr.Records():
			if !ok {
				t.Fatal("records closed before the mark")
			}
			for _, rec := range batch {
				switch r := rec.(type) {
				case ibpf.DrainMark:
					return opens
				case *types.OpenEvent:
					if r.Pid == pid && types.StringValue(r.Filename[:]) == probePath {
						opens++
					}
				}
			}
		case <-deadline:
			t.Fatalf("no mark within 5s, after %d opens", opens)
		}
	}
}
