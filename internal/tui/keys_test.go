package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// longModel is the explorer over n services, svc-00 up, at 80x24: the
// stacked layout, ten rows of the list in view.
func longModel(n int) *Model {
	vm := viewmodel.Model{}
	for i := range n {
		vm.Services = append(vm.Services, viewmodel.Service{Name: fmt.Sprintf("svc-%02d", i)})
	}
	m := New(vm)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

// ctrl presses ctrl+r.
func ctrl(m *Model, r rune) { m.Update(tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl}) }

// TestViMotions (decision #84): the row each motion reaches in a list of
// 40, from row 20 (0-based), the last one in view.
func TestViMotions(t *testing.T) {
	m := longModel(40)
	seen := m.visible()
	at := func() int { return m.panes[scrServices].cursor }
	start := func() { press(m, "g", "g", ":", "2", "1", "enter") }
	start()
	if at() != 20 || m.panes[scrServices].offset != 20-seen+1 {
		t.Fatalf(":21 -> row %d, offset %d", at(), m.panes[scrServices].offset)
	}
	first := 20 - seen + 1
	for _, c := range []struct {
		name string
		do   func()
		want int
	}{
		{"j", func() { press(m, "j") }, 21},
		{"k", func() { press(m, "k") }, 19},
		{"gg", func() { press(m, "g", "g") }, 0},
		{"G", func() { press(m, "G") }, 39},
		{"H", func() { press(m, "H") }, first},
		{"M", func() { press(m, "M") }, (first + 20) / 2},
		{"HL", func() { press(m, "H", "L") }, 20},
		{"ctrl+d", func() { ctrl(m, 'd') }, 20 + seen/2},
		{"ctrl+u", func() { ctrl(m, 'u') }, 20 - seen/2},
		{"ctrl+f", func() { ctrl(m, 'f') }, 20 + seen - 2},
		{"ctrl+b", func() { ctrl(m, 'b') }, 20 - seen + 2},
		{":$", func() { press(m, ":", "$", "enter") }, 39},
		{":0", func() { press(m, ":", "0", "enter") }, 0},
		{":99", func() { press(m, ":", "9", "9", "enter") }, 39},
	} {
		start()
		if c.do(); at() != c.want {
			t.Errorf("%s: row %d, want %d", c.name, at(), c.want)
		}
	}
}

// TestViWalk: l and h walk down and back as ⏎ and esc do, and h leaves
// the detail before it leaves the screen.
func TestViWalk(t *testing.T) {
	m := newSized(160, 48)
	press(m, "j", "j", "l", "l", "j", "l")
	if m.cur != scrThreads || len(m.back) != 3 {
		t.Fatalf("l: screen %d, %d places back", m.cur, len(m.back))
	}
	press(m, "tab", "h")
	if m.cur != scrThreads || m.detailFocus {
		t.Fatalf("h in the detail: screen %d focus %v", m.cur, m.detailFocus)
	}
	press(m, "h", "h", "h", "h")
	if m.cur != scrServices || m.selected(scrServices) != 2 || m.scope != (scope{}) {
		t.Fatalf("h did not retrace: screen %d row %d", m.cur, m.selected(scrServices))
	}
}

// TestViWindow: ctrl+w and a direction focus the list or the detail,
// ctrl+w w the other; the second key does nothing else.
func TestViWindow(t *testing.T) {
	m := newSized(160, 48)
	for _, c := range []struct {
		key  string
		want bool
	}{{"l", true}, {"h", false}, {"j", true}, {"k", false}, {"w", true}, {"w", false}, {"q", false}} {
		ctrl(m, 'w')
		press(m, c.key)
		if m.detailFocus != c.want || m.window || m.cur != scrServices || m.panes[m.cur] != (pane{}) {
			t.Fatalf("ctrl+w %s: detail focus %v, screen %d, pane %+v", c.key, m.detailFocus, m.cur, m.panes[m.cur])
		}
	}
}

// TestViMatches: n and N walk the rows the filter kept, around the ends;
// without a filter they say so.
func TestViMatches(t *testing.T) {
	m := longModel(40)
	press(m, "n")
	if !strings.Contains(plain(m), "no filter to walk") {
		t.Fatalf("n without a filter:\n%s", plain(m))
	}
	press(m, "/", "-", "3", "enter") // svc-30 to svc-39
	var got []int
	for _, k := range []string{"n", "n", "N", "N", "N", "n"} {
		press(m, k)
		got = append(got, m.selected(scrServices))
	}
	if want := []int{31, 32, 31, 30, 39, 30}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("n n N N N n: %v, want %v", got, want)
	}
	press(m, "/", "x", "enter", "n", "N") // no row left: no move, no panic
	if m.selected(scrServices) != -1 {
		t.Errorf("a row is selected without a match")
	}
}

// TestCommandLine: :q quits, ⌫ on an empty line and esc drop it, an
// unknown command is named, terminal-safe, and changes nothing.
func TestCommandLine(t *testing.T) {
	for _, c := range []string{"q", "q!", "qa", "quit"} {
		m := newSized(80, 24)
		press(m, ":")
		for _, r := range c {
			press(m, string(r))
		}
		if _, cmd := m.Update(keyMsg("enter")); cmd == nil {
			t.Errorf(":%s does not quit", c)
		} else if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf(":%s: another command", c)
		}
	}
	for _, drop := range []string{"esc", "backspace"} {
		m := newSized(80, 24)
		press(m, ":", drop)
		if m.commanding || m.cur != scrServices {
			t.Errorf("%s does not drop the empty line", drop)
		}
	}
	m := newSized(80, 24)
	press(m, ":", "w", "\u009b", "enter")
	if f := plain(m); m.commanding || !strings.Contains(f, "not a command: ") || strings.Contains(f, "\u009b") {
		t.Errorf("unknown command:\n%q", f)
	}
}

// TestDetailMotions: with the focus the detail scrolls by the same keys,
// the list's row staying; on health they scroll without a focus.
func TestDetailMotions(t *testing.T) {
	m := newSized(80, 12)
	press(m, "4", "j", "tab", ":", "3", "enter")
	if p := m.panes[scrSequence]; p.scroll != 2 || p.cursor != 1 {
		t.Fatalf(":3 in the detail: %+v", p)
	}
	press(m, "L")
	ctrl(m, 'u')
	if p := m.panes[scrSequence]; p.scroll != 0 || p.cursor != 1 {
		t.Fatalf("ctrl+u in the detail: %+v", p)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 6}) // shorter than the health text
	press(m, "7", "j")
	if m.panes[scrHealth].scroll != 1 {
		t.Fatalf("j on health: %+v", m.panes[scrHealth])
	}
}

// TestEditLine: the keys that edit a filter or a command.
func TestEditLine(t *testing.T) {
	for _, c := range []struct{ line, key, text, want string }{
		{"ab", "c", "c", "abc"}, {"aé", "backspace", "", "a"}, {"", "backspace", "", ""},
		{"ab", "ctrl+h", "", "a"}, {"get /a b ", "ctrl+w", "", "get /a "}, {"get", "ctrl+w", "", ""},
		{"get /a", "ctrl+u", "", ""}, {"ab", "left", "", "ab"},
	} {
		if got := editLine(c.line, c.key, c.text); got != c.want {
			t.Errorf("%s on %q: %q, want %q", c.key, c.line, got, c.want)
		}
	}
}

func TestDNSLabels(t *testing.T) {
	const ip = "[2001:db8::1]:443"
	m := New(viewmodel.Model{
		DNSNames:  map[string]string{"2001:db8::1": "web.example", "192.0.2.1": "web.example"},
		Services:  []viewmodel.Service{{Name: ip, Endpoints: []string{ip}}, {Name: "named", Named: true, Endpoints: []string{"192.0.2.1:443"}}},
		Edges:     []viewmodel.Edge{{From: "named", To: ip, Conns: 2}},
		Processes: []viewmodel.Process{{Sockets: []viewmodel.ProcSocket{{Remote: "192.0.2.1:12345"}}}},
	})
	for _, screen := range []screen{scrServices, scrEdges} {
		if !strings.Contains(m.listing(screen).rows[0], "web.example:443") || !strings.Contains(m.detail(screen), ip) {
			t.Fatal(m.listing(screen), m.detail(screen))
		}
	}
	if !strings.Contains(m.detail(scrProcesses), "web.example:12345 (192.0.2.1:12345)") ||
		m.vm.Processes[0].Sockets[0].Remote != "192.0.2.1:12345" {
		t.Fatal("socket display changed the recorded address or missed the hint")
	}
	if !strings.Contains(m.listing(scrServices).rows[1], "named") {
		t.Fatal("overrode a service name")
	}
	press(m, "D")
	if !strings.Contains(m.listing(scrEdges).rows[0], ip) {
		t.Fatal("D did not restore the address")
	}
	press(m, "D")
	if m.peer(ip) != "web.example:443" || m.vm.Edges[0].To != ip {
		t.Fatal("lost the original edge")
	}
}
