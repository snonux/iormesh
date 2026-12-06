package cli

import (
	"bytes"
	"testing"
)

// TestAnnounceTimeNS (task su4): what internal/boottime could not do
// exactly is said once at the start, and the usual run, in the init time
// namespace or with a known offset of whole ticks, gets no line.
func TestAnnounceTimeNS(t *testing.T) {
	var out bytes.Buffer
	announceTimeNS("", &out)
	if out.Len() != 0 {
		t.Fatalf("a line without a note: %q", out.String())
	}
	announceTimeNS("offsets unreadable", &out)
	if got, want := out.String(), "iormesh: warning: offsets unreadable\n"; got != want {
		t.Fatalf("line %q, want %q", got, want)
	}
}
