package ctl

import (
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/expand"
)

// TestNothingToEnroll: a peer held back as a family_conflict must not be
// reported as a complete mesh (task ov4 review).
func TestNothingToEnroll(t *testing.T) {
	if got := nothingToEnroll(expand.Proposal{}); !strings.Contains(got, "the mesh is complete") {
		t.Errorf("no skips: %q", got)
	}
	p := expand.Proposal{Skipped: []expand.Skip{
		{Reason: expand.ReasonFamilyConflict}, {Reason: "another_port"},
	}}
	got := nothingToEnroll(p)
	if strings.Contains(got, "complete") || !strings.Contains(got, "1 peer(s) held back as family_conflict") {
		t.Errorf("conflict: %q", got)
	}
}
