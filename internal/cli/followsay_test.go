package cli

import (
	"fmt"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/target"
)

// TestFollowLinesSummarised: stderr names the first maxFollowedNamed
// followed processes one by one, then says once that it names no more,
// and the summary counts every followed process (decision #45: "one line
// per adoption, then summaries past a fixed number"; task uq4). Without
// the bound, a local user who opens connections from ever new processes
// to a traced service writes one line each into the session's journal.
func TestFollowLinesSummarised(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	n := maxFollowedNamed + 3
	for i := range uint32(n) {
		ft.up(1000 + i)
		ft.reveal(10, 1000+i)
	}
	ft.wantLog(maxFollowedNamed, "iormesh: following pid ")
	ft.wantLog(1, "further followed processes are not named")
	for _, pid := range []uint32{1000, 1000 + maxFollowedNamed - 1} {
		ft.wantLog(1, fmt.Sprintf("following pid %d (hop 1)", pid))
	}
	ft.wantLog(0, fmt.Sprintf("following pid %d ", 1000+maxFollowedNamed))
	want := fmt.Sprintf(", local peers followed %d", n)
	if got := ft.s.activationText(); !strings.Contains(got, want) {
		t.Errorf("summary %q, want %q in it", got, want)
	}
}

// TestFollowSummaryCountsUnseeded: the summary also counts the followed
// processes whose open connections may be missing, as their lines past
// the bound are not printed.
func TestFollowSummaryCountsUnseeded(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.up(20)
	ft.s.sayFollowing(takenPeer{p: incarnation{pid: 20, start: 1}, hop: 1}, false)
	want := ", local peers followed 1 (1 with connections maybe missing)"
	if got := ft.s.activationText(); !strings.Contains(got, want) {
		t.Errorf("summary %q, want %q in it", got, want)
	}
}

// TestFollowSummaryMovedOwnerOnce: a followed peer that becomes the port's
// owner (moveHolder, task 7t4) has two lines, its peer line and its owner
// line, but is one local peer followed, counted once.
func TestFollowSummaryMovedOwnerOnce(t *testing.T) {
	ft, _ := movedOwner(t)
	endedNoFlush(ft, "the followed process owns the port")
	ft.s.flushSeeding()
	ft.wantLog(1, ownerLine(20))
	want := ", local peers followed 1"
	if got := ft.s.activationText(); !strings.HasSuffix(got, want) {
		t.Errorf("summary %q, want it to end in %q", got, want)
	}
}

// TestFollowSummaryNoPortOwners: a -listen-port session's new owners are
// targets, not local peers, so they raise no "local peers followed".
func TestFollowSummaryNoPortOwners(t *testing.T) {
	ft := newOwners(t)
	mustEnded(t, ft.s, false, "new owners")
	ft.wantLog(1, ownerLine(20))
	if got := ft.s.activationText(); !strings.HasSuffix(got, ", local peers followed 0") {
		t.Errorf("summary %q, want no port owner among the local peers followed", got)
	}
}

// TestNoFollowSummaryWithoutFollowing: a session that does not follow
// says nothing about followed processes in its summary.
func TestNoFollowSummaryWithoutFollowing(t *testing.T) {
	ot := newFollowTest(t, runConfig{})
	ot.s.local = nil
	if got := ot.s.activationText(); strings.Contains(got, "local peers") {
		t.Errorf("summary %q names local peers without following", got)
	}
}

// TestFollowSummaryCountsLostLookups: a peer lookup lost because every
// process that could read the connection exited is named once on stderr
// and counted in the summary (task 2u4, decision #45); a peer that is
// merely gone stays silent, and a clean run's summary is unchanged.
func TestFollowSummaryCountsLostLookups(t *testing.T) {
	ft := newFollowTest(t, runConfig{})
	ft.result(target.PeerResult{Query: connTo(40000, 8080, false), Err: target.ErrPeerGone})
	ft.wantLog(0, "lost the peer")
	if got := ft.s.activationText(); strings.Contains(got, "peer lookups lost") {
		t.Errorf("summary %q, want no lost lookups", got)
	}
	for _, port := range []uint16{40000, 40001, 40002} {
		ft.result(target.PeerResult{Query: connTo(port, 8080, false), Err: target.ErrPeerViewLost})
	}
	ft.wantLog(1, "lost the peer of ")
	want := ", peer lookups lost 3 (every process that could read the connection exited)"
	if got := ft.s.activationText(); !strings.HasSuffix(got, want) {
		t.Errorf("summary %q, want it to end in %q", got, want)
	}
}
