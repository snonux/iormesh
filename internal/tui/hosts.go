package tui

import (
	"fmt"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/termsafe"
)

// The hosts screen: the registry's targets, one row per project, beside
// what their tracers answer. The registry is a local file, read at the
// start; the tracers are asked over SSH or kubectl, so only when the
// screen is opened or r pressed.

// hostRow is one row: a registered project, what its tracer answered, or
// both. listed is false for a session the registry does not have.
type hostRow struct {
	h      Host
	st     HostState
	listed bool
	known  bool
}

// hostList joins the registry and the answers: one row per project, more
// for a pod selector's pods, then the sessions the registry lacks.
func (m *Model) hostList() []hostRow {
	var out []hostRow
	used := make([]bool, len(m.states))
	for _, h := range m.hosts {
		n := len(out)
		for i, s := range m.states {
			if s.Entry == h.Target && s.Project == h.Project {
				used[i] = true
				out = append(out, hostRow{h: h, st: s, listed: true, known: true})
			}
		}
		if len(out) == n {
			out = append(out, hostRow{h: h, listed: true})
		}
	}
	for i, s := range m.states {
		if !used[i] {
			out = append(out, hostRow{h: Host{Target: s.Entry, Project: s.Project}, st: s, known: true})
		}
	}
	return out
}

// hostRows lists them.
func (m *Model) hostRows() ([]string, [][]string, []int) {
	var cells [][]string
	var idx []int
	for i, r := range m.hostList() {
		cells = append(cells, []string{r.target(), r.h.Project, m.stateWord(r), dash(r.st.Uncollected)})
		idx = append(idx, i)
	}
	return []string{"HOST", "PROJECT", "STATE", "TO COLLECT"}, cells, idx
}

// target is the name that answered, else the registry's.
func (r hostRow) target() string {
	if r.known && r.st.Target != "" {
		return r.st.Target
	}
	return r.h.Target
}

// stateWord is the row's state in one word or two.
func (m *Model) stateWord(r hostRow) string {
	switch {
	case m.checking:
		return "checking"
	case !r.known:
		return "not checked"
	case r.st.State == "none":
		return "not started"
	case r.stuck():
		return "ERROR: " + r.st.State
	}
	return r.st.State
}

// row is the selected row.
func (m *Model) row() (hostRow, bool) {
	i := m.selected(scrHosts)
	if i < 0 {
		return hostRow{}, false
	}
	return m.hostList()[i], true
}

// hostDetail is one row in full, with the step that makes sense next.
func (m *Model) hostDetail(b *strings.Builder) {
	r, ok := m.row()
	if !ok {
		return
	}
	fmt.Fprintf(b, "host       %s\n", r.target())
	fmt.Fprintf(b, "project    %s\n", r.h.Project)
	if r.listed {
		fmt.Fprintf(b, "traces     %s\n", r.h.Traces)
		if r.h.Flags != "-" && r.h.Flags != "" {
			fmt.Fprintf(b, "flags      %s\n", r.h.Flags)
		}
		if r.h.Note != "-" && r.h.Note != "" {
			fmt.Fprintf(b, "note       %s\n", r.h.Note)
		}
	}
	b.WriteString("\n")
	fmt.Fprintf(b, "state      %s\n", m.stateWord(r))
	for _, l := range [][2]string{{"ended by", r.st.EndReason}, {"ends", r.st.EndsBy},
		{"version", r.st.Version}, {"to collect", segments(r.st.Uncollected)}, {"remark", r.st.Remark}} {
		if l[1] != "" && l[1] != "-" {
			fmt.Fprintf(b, "%-10s %s\n", l[0], l[1])
		}
	}
	if s := m.nextStep(r); s != "" {
		fmt.Fprintf(b, "\nnext       %s\n", s)
	}
	b.WriteString("\n⏎ lists what can be done with it · r asks the hosts again\n")
}

func segments(n string) string {
	switch n {
	case "", "-", "0":
		return ""
	}
	return n + " segments"
}

// nextCommand is the subcommand that takes the row one step on.
func (m *Model) nextCommand(r hostRow) string {
	switch {
	case !r.listed:
		return "add"
	case !r.known || m.checking:
		return ""
	case r.stuck():
		return "collect"
	case notInstalled(r):
		return "bootstrap"
	case r.st.State == "none":
		return "deploy"
	case r.st.State == "running":
		return "refresh"
	case r.st.State == "ended" || r.st.State == "dead" || r.st.State == "stopped":
		return "deploy"
	}
	return ""
}

// stuck reports a tracer that a full drive keeps from writing (decision
// #85); status starts its remark with ERROR then.
func (r hostRow) stuck() bool { return strings.HasPrefix(r.st.Remark, "ERROR") }

// notInstalled reports an answer that says the tracer is not on the host:
// sudo's, for a command that is not there.
func notInstalled(r hostRow) bool {
	return r.st.Failed && !r.h.Pod && strings.Contains(r.st.Remark, "command not found")
}

// nextStep says it in words.
func (m *Model) nextStep(r hostRow) string {
	switch m.nextCommand(r) {
	case "add":
		return "a session runs here that is not registered: add the host and project"
	case "bootstrap":
		return "the tracer is not installed yet: install it"
	case "deploy":
		if r.st.State == "none" {
			return "nothing traces here yet: start tracing"
		}
		return "tracing ended: start it again"
	case "collect":
		return "its drive is full: collect its traces, which frees them there, or make room"
	case "refresh":
		return "it is tracing: collect and rebuild the mesh to see it"
	}
	if r.st.Failed && !m.checking {
		return "it could not be asked; the remark says why"
	}
	return ""
}

// hostsEmpty is the screen without a row: the way to the first one.
func (m *Model) hostsEmpty() string {
	switch {
	case m.hostsErr != "":
		return "the registry cannot be read: " + m.hostsErr
	case !m.hostsRead:
		return "reading the registry …"
	}
	return `No hosts are registered yet. To a first mesh:

  1  Add a host (one you reach with ssh)
  2  Make a signing key and sign the tracer
     builds with it, once (see Release files)
  3  Install the tracer on the host, once
  4  Start tracing
  5  Collect and rebuild the mesh, again and again

⏎ starts with step 1 · a lists everything there is`
}

// safeHosts and safeStates are viewmodel.Safe for the registry and the
// tracers' answers: a server's text never reaches the terminal raw.
func safeHosts(hs []Host) []Host {
	out := slices.Clone(hs)
	for i := range out {
		h := &out[i]
		for _, s := range []*string{&h.Target, &h.Project, &h.Traces, &h.Flags, &h.Note} {
			*s = termsafe.String(*s)
		}
	}
	return out
}

func safeStates(sts []HostState) []HostState {
	out := slices.Clone(sts)
	for i := range out {
		h := &out[i]
		for _, s := range []*string{&h.Entry, &h.Target, &h.Project, &h.State, &h.EndReason, &h.EndsBy,
			&h.Version, &h.Uncollected, &h.Remark} {
			*s = termsafe.String(*s)
		}
	}
	return out
}
