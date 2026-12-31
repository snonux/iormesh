package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"git.buetow.org/iormesh/internal/termsafe"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// Live is optional. The ordinary explorer remains offline until explicitly
// asked to contact hosts. Watch returns an immutable snapshot and a wakeup.
type Live interface {
	TakeDraft(uint64) ([]string, Values)
	Watch() (LiveState, <-chan struct{})
	Control(context.Context, string, string, string) error
}
type LiveState struct {
	Draft                                               string
	DraftID                                             uint64
	URL, Job, Error, BuildError, Focus, Project, Origin string
	Hosts                                               []Host
	States                                              []HostState
	Checked                                             int64
	Revision, Selection                                 uint64
	Sync, Paused                                        bool
	Interval                                            int
	Log                                                 []LiveJob
}
type LiveJob struct{ Title, State, Source, Output string }
type liveMsg struct {
	state LiveState
	next  <-chan struct{}
}
type liveError struct{ err error }

func (m *Model) watchLive(next <-chan struct{}) tea.Cmd {
	l, ctx := m.live, m.ctx
	return func() tea.Msg {
		if next != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-next:
			}
		}
		s, ch := l.Watch()
		return liveMsg{s, ch}
	}
}

func (m *Model) tookLive(msg liveMsg) tea.Cmd {
	prev, s := m.liveState, msg.state
	m.liveState = s
	m.hosts, m.states = safeHosts(s.Hosts), safeStates(s.States)
	m.hostsErr, m.statesErr, m.hostsRead = termsafe.String(s.Error), termsafe.String(s.Error), true
	if s.Selection != prev.Selection && s.Origin == "Web" && m.page == pageNone && !m.filtering && !m.commanding && m.prompt == nil {
		for i, r := range m.hostList() {
			if r.h.Target == s.Focus && r.h.Project == s.Project {
				m.livePanel = false
				m.switchTo(scrHosts)
				m.panes[scrHosts] = pane{cursor: i}
				break
			}
		}
	}
	var load tea.Cmd
	if s.Revision != prev.Revision && (prev.Interval != 0 || m.missing != "") {
		if m.cur == scrServices || m.cur == scrHosts || m.cur == scrOutput {
			load = m.loadBuild(m.showing, false)
		} else {
			m.pendingMesh = true
		}
	}
	return tea.Batch(m.watchLive(msg.next), load)
}

func (m *Model) liveAction(op string) tea.Cmd {
	var host, project string
	if op == "send" || op == "focus" {
		if m.cur != scrHosts {
			m.note = "Select a host on 8 first"
			return nil
		}
		r, ok := m.row()
		if !ok || !r.listed {
			return nil
		}
		host, project = r.h.Target, r.h.Project
	}
	ctx, l := m.ctx, m.live
	return func() tea.Msg { return liveError{l.Control(ctx, op, host, project)} }
}

func (m *Model) liveKey(key string) tea.Cmd {
	switch key {
	case "v", "x":
		if m.liveState.Draft != "" {
			name, values := m.live.TakeDraft(m.liveState.DraftID)
			if c := m.find(name...); c != nil && key == "v" {
				m.livePanel = false
				m.openForm(c, values)
				m.form.more, m.form.normal, m.form.web = true, true, true
				m.form.at = 0
				m.form.toEnd()
			}
		}
	case "g", "home":
		m.logAt, m.logScroll = 0, 0
	case "G", "end":
		m.logAt, m.logScroll = max(0, len(m.liveState.Log)-1), 0
	case "W", "h", "left", "esc":
		m.livePanel = false
	case "B":
		return m.liveAction("browser")
	case "P":
		if m.liveState.Paused {
			return m.liveAction("resume")
		}
		return m.liveAction("pause")
	case "R":
		return m.liveAction("refresh")
	case "S":
		if m.liveState.Sync {
			return m.liveAction("independent")
		}
		return m.liveAction("sync")
	case "U":
		m.pendingMesh = false
		m.livePanel = false
		return m.loadBuild(m.showing, true)
	case "j", "down":
		m.logAt = min(m.logAt+1, max(0, len(m.liveState.Log)-1))
		m.logScroll = 0
	case "k", "up":
		m.logAt = max(0, m.logAt-1)
		m.logScroll = 0
	case "l", "right", "ctrl+d", "ctrl+f", "pgdown":
		m.logScroll += 5
	case "ctrl+u", "ctrl+b", "pgup":
		m.logScroll = max(0, m.logScroll-5)
	case "q":
		return m.quit()
	}
	return nil
}

func (m *Model) liveTitle() string {
	s := m.liveState
	label := "Live"
	if s.Job != "" {
		label = termsafe.String(s.Job)
	} else if s.Paused {
		label = "Paused"
	}
	if s.Draft != "" {
		label += " · web form waiting"
	}
	if m.pendingMesh {
		label += " · U new mesh"
	}
	return "W " + label + " · "
}

func (m *Model) liveLines() []string {
	s := m.liveState
	lines := wrapped("Private URL (allows deployment)  "+s.URL, m.width)
	checked := "waiting"
	if s.Checked != 0 {
		checked = time.UnixMilli(s.Checked).Format("15:04:05")
	}
	lines = append(lines, fmt.Sprintf("Checked %s · every %ds · linked selection %t", checked, s.Interval, s.Sync),
		"B browser · P pause/resume · R refresh · S sync · U new mesh")
	if s.Draft != "" {
		lines = append(lines, "Web form · "+termsafe.String(s.Draft)+" · v review · x dismiss")
	}
	for _, err := range []string{s.Error, s.BuildError} {
		if err != "" {
			lines = append(lines, termsafe.String(err))
		}
	}
	at := min(m.logAt, max(0, len(s.Log)-1))
	for i, j := range s.Log {
		if i < max(0, at-2) || i > at+2 {
			continue
		}
		marker := "  "
		if i == at {
			marker = "> "
		}
		lines = append(lines, marker+termsafe.String(j.State+" · "+j.Source+" · "+j.Title))
	}
	if len(s.Log) > 0 {
		out := strings.Split(s.Log[at].Output, "\n")
		for i, str := range out {
			out[i] = termsafe.String(str)
		}
		out = wrapped(strings.Join(out, "\n"), m.width)
		scroll := min(m.logScroll, max(0, len(out)-1))
		lines = append(lines, out[scroll:]...)
	}
	result := make([]string, m.bodyHeight())
	for i := range result {
		if i < len(lines) {
			result[i] = lines[i]
		}
		result[i] = fit(result[i], m.width)
	}
	return result
}

func (m *Model) linkedRow() int {
	if m.live == nil || !m.liveState.Sync || m.cur != scrHosts || m.page != pageNone || m.livePanel {
		return -1
	}
	return m.selected(scrHosts)
}

// Keep the same service selected when a newer build reorders the rows.
func (m *Model) restoreService(name string) {
	if name == "" {
		return
	}
	i := slices.IndexFunc(m.vm.Services, func(s viewmodel.Service) bool { return s.Name == name })
	if i >= 0 {
		if at := slices.Index(m.listing(scrServices).idx, i); at >= 0 {
			m.panes[scrServices].cursor = at
		}
	}
}
