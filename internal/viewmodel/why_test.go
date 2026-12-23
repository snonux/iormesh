package viewmodel

import (
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/servicedb"
)

// TestWhy: each reason an edge can have for its unresolved connections,
// decided by the newest of them against the sessions' times.
func TestWhy(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 12, 23, 10, 0, s, 0, time.UTC) }
	sessions := []Session{
		{Project: "edge", Host: "web1", First: at(0), Last: at(59)},
		{Project: "orders", Host: "app1", First: at(30), Last: at(44)},
		{Project: "orders", Host: "app1", First: at(50), Last: at(57)}, // restarted
		{Project: "load", Host: "load1", First: at(20), Last: at(59)},
	}
	w := newWhys(sessions, []servicedb.Endpoint{
		{IP: "10.0.0.2", Port: 80, Default: "orders", Servers: []servicedb.Program{{Project: "orders"}}},
		{IP: "10.0.0.9", Port: 53}})
	for _, c := range []struct {
		from, to   string
		unresolved int64
		newest     int
		want       string
	}{
		{"edge", "orders", 0, 0, ""},
		{"edge", "orders", 3, 29, "all before orders/app1 was traced (since 10:00:30)"},
		{"edge", "orders", 3, 40, "newest 10:00:40, while the server was traced"},
		{"edge", "orders", 3, 46, "newest 10:00:46, while orders/app1 was not traced (10:00:44 to 10:00:50)"},
		{"edge", "orders", 3, 55, "newest 10:00:55, while the server was traced"},
		{"edge", "orders", 3, 58, "newest 10:00:58, after the last session of orders was over (10:00:57)"},
		{"edge", "10.0.0.9:53", 3, 1, "no session traces the server"},
		{servicedb.Untraced, "orders", 3, 29, "all before orders/app1 was traced (since 10:00:30)"},
		{servicedb.Untraced, "orders", 3, 55, "no session traces the client"},
		{servicedb.Untraced, "orders", 3, 46, "newest 10:00:46, while orders/app1 was not traced"},
	} {
		in := servicedb.Interaction{From: c.from, To: c.to, Conns: 9, Unresolved: c.unresolved,
			LastUnresolved: uint64(at(c.newest).UnixNano())}
		got := w.of(in)
		if got != c.want {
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
