package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/viewmodel"
)

type liveRecorder struct {
	op    string
	draft Values
}

func (l *liveRecorder) TakeDraft(id uint64) ([]string, Values) {
	if id != 1 || l.draft == nil {
		return nil, nil
	}
	v := l.draft
	l.draft = nil
	return []string{"rm"}, v
}
func (l *liveRecorder) Watch() (LiveState, <-chan struct{})              { return LiveState{}, nil }
func (l *liveRecorder) Control(_ context.Context, op, _, _ string) error { l.op = op; return nil }

func TestLiveReloadScope(t *testing.T) {
	b := testHosts()
	m := NewControl(Options{Model: &viewmodel.Model{}, Backend: b, Live: &liveRecorder{}})
	m.tookLive(liveMsg{state: LiveState{Hosts: b.hosts[:1], Interval: 60}})
	do(t, m, "U", "8")
	if len(m.hosts) != 1 || b.asked != 0 {
		t.Fatalf("opened %d hosts, made %d extra checks", len(m.hosts), b.asked)
	}
}

func TestLiveHostsStatusKey(t *testing.T) {
	m := newCenter(t, testHosts(), &viewmodel.Model{}, 100, 24)
	log := &liveRecorder{}
	m.live = log
	do(t, m, "8", "r")
	if log.op != "check" {
		t.Errorf("r on hosts requested %q", log.op)
	}
	do(t, m, "R")
	if log.op != "refresh" {
		t.Errorf("R requested %q", log.op)
	}
	do(t, m, "1", "r")
	if log.op != "refresh" {
		t.Errorf("r on services requested %q", log.op)
	}
}

func TestLivePendingRevision(t *testing.T) {
	m := newCenter(t, testHosts(), &viewmodel.Model{}, 100, 24)
	m.live = &liveRecorder{}
	m.liveState = LiveState{Interval: 60, Revision: 2}
	m.pendingMesh = true
	cmd := m.liveKey("U")
	m.took(modelMsg{err: errors.New("store busy"), opened: true, revision: 2})
	if !m.pendingMesh {
		t.Error("failed reload lost pending update")
	}
	m.pendingMesh = true
	m.liveState.Revision = 3
	m.switchTo(scrEdges)
	m.took(cmd())
	if !m.pendingMesh || m.cur != scrEdges {
		t.Error("older build replaced current selection")
	}
	do(t, m, "U")
	if m.pendingMesh {
		t.Error("successful reload still pending")
	}
	m.pendingMesh = true
	m.took(m.loadBuild(m.showing, false)())
	if m.pendingMesh {
		t.Error("automatic reload still pending")
	}
}

func TestViFormMode(t *testing.T) {
	m := NewControl(Options{})
	c := Command{Name: []string{"test"}, Fields: []Field{{Label: "One", Required: true}}}
	m.openForm(&c, Values{})
	m.formKey("ctrl+n", "")
	m.paste("stray")
	if m.form.values["One"] != "" {
		t.Error("paste changed a field in normal mode")
	}
	m.formKey("i", "i")
	m.paste("orders")
	m.formKey("esc", "")
	if m.page != pageForm || !m.form.normal || m.form.values["One"] != "orders" {
		t.Fatal("escape lost the form")
	}
}

func TestLiveReview(t *testing.T) {
	m := newCenter(t, testHosts(), &viewmodel.Model{}, 120, 30)
	l := &liveRecorder{draft: Values{"Host": "orders"}}
	m.live = l
	s := LiveState{Draft: "rm", DraftID: 1, Interval: 60, Origin: "Web", Focus: "app2", Project: "shop", Selection: 1, Hosts: testHosts().hosts,
		Log: []LiveJob{{Title: "query", State: "done", Output: "line one\nline two"}, {Title: "build", State: "failed"}}}
	m.tookLive(liveMsg{state: s})
	if m.cur != scrHosts || m.selected(scrHosts) != 1 {
		t.Fatal("host selection did not follow browser")
	}
	do(t, m, "W", "G", "g", "l", "ctrl+u")
	if out := m.Render(); !strings.Contains(out, "v review") || !strings.Contains(out, "line one") {
		t.Fatal(out)
	}
	do(t, m, "v")
	if m.page != pageForm || m.form.values["Host"] != "orders" || !m.form.normal || l.draft != nil {
		t.Fatal("draft not handed off")
	}
	do(t, m, "h", "W", "P")
	if l.op != "pause" {
		t.Fatal(l.op)
	}
	do(t, m, "S")
	if l.op != "sync" {
		t.Fatal(l.op)
	}
	do(t, m, "h", "O")
	if l.op != "send" {
		t.Fatal(l.op)
	}
}
