package viewmodel

import (
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/servicedb"
)

// TestWhy: each reason an edge can have for its unresolved connections,
// decided by the newest of them against the sessions' starts.
func TestWhy(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 12, 23, 10, 0, s, 0, time.UTC) }
	sessions := []Session{
		{Project: "edge", Host: "web1", First: at(0)},
		{Project: "orders", Host: "app1", First: at(30)},
		{Project: "orders", Host: "app1", First: at(50)}, // restarted: its gap is no "before"
		{Project: "load", Host: "load1", First: at(40)},
	}
	w := newWhys(sessions, []servicedb.Endpoint{
		{IP: "10.0.0.2", Port: 80, Default: "orders", Servers: []servicedb.Program{{Project: "orders"}}},
		{IP: "10.0.0.9", Port: 53}})
	for _, c := range []struct {
		from, to   string
		unresolved int64
		newest     int
		want       string
		harmless   bool
	}{
		{"edge", "orders", 0, 0, "", false},
		{"edge", "orders", 3, 29, "all before orders/app1 was traced (since 10:00:30)", true},
		{"edge", "orders", 3, 45, "newest 10:00:45, while the server was traced", false},
		{"edge", "10.0.0.9:53", 3, 1, "no session traces the server", false},
		{servicedb.Untraced, "orders", 3, 35, "all before load/load1 was traced (since 10:00:40)", true},
		{servicedb.Untraced, "orders", 3, 55, "no session traces the client", false},
	} {
		in := servicedb.Interaction{From: c.from, To: c.to, Conns: 9, Unresolved: c.unresolved,
			LastUnresolved: uint64(at(c.newest).UnixNano())}
		got := w.of(in)
		if got != c.want || (Edge{Why: got}).Harmless() != c.harmless {
			t.Errorf("%s -> %s at :%02d: %q, want %q", c.from, c.to, c.newest, got, c.want)
		}
	}
}

// TestSummarySessionsShareALine: while a mesh is traced every session is
// open, and that is one line, not one per session.
func TestSummarySessionsShareALine(t *testing.T) {
	var m Model
	m.Health.Sessions = []Session{{Project: "b", Host: "h", ID: "1"}, {Project: "a", Host: "h", ID: "2"},
		{Project: "c", Host: "h", ID: "3", End: "disk_limit"}}
	var b strings.Builder
	if err := WriteSummary(&b, m); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"session    2 without a recorded end (running, or cut short): a/h b/h\n",
		"session    c/h 3: ended disk_limit"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("summary lacks %q:\n%s", want, b.String())
		}
	}
}
