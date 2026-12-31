package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/iormesh/internal/termsafe"
)

// The output screen: every command the control center ran, newest first,
// with its command line and what it printed. One command runs at a time
// and the others wait their turn, since most of them write the same
// files; the screens stay usable meanwhile.

// Bounds of what is kept.
const (
	// maxJobs is how many finished commands stay listed.
	maxJobs = 30
	// maxOutput bounds one command's output on the screen and for w, in
	// bytes; query's own default is 1 MiB.
	maxOutput = 16 << 20
	// outputEvery is how often a running command's output reaches the
	// screen, so one that prints fast does not redraw it for every line.
	outputEvery = 100 * time.Millisecond
)

// jobState is where a command is.
type jobState int

const (
	jobWaiting jobState = iota
	jobRunning
	jobOK
	jobFailed
	jobStopped
)

var jobStateNames = [...]string{"waiting", "running", "done", "failed", "stopped"}

// job is one run of a command.
type job struct {
	id     int
	cmd    *Command
	values Values
	args   []string
	state  jobState
	code   int
	took   time.Duration
	cancel context.CancelFunc
	// stopping is set by x, until the command has cleaned up and ended.
	stopping bool
	// out collects what the command prints; done is closed when it ended.
	out  *jobOutput
	done chan struct{}
	// lines is the output so far, printable; tail its unfinished line.
	lines []string
	tail  string
	// wrapped is lines at width, kept because an output may be long.
	wrapped []string
	width   int
	nLines  int
}

// title is the command's line in lists and notes: its name and arguments,
// without the paths a form filled in.
func (j *job) title() string {
	out := slices.Clone(j.cmd.Name)
	for _, f := range j.cmd.Fields {
		if f.Flag == "" && j.values[f.key()] != "" && f.Kind != Secret {
			out = append(out, j.values[f.key()])
		}
	}
	if j.cmd.Apply != "" && j.values[j.cmd.Apply] != "" {
		out = append(out, "-"+j.cmd.Apply)
	}
	return strings.Join(out, " ")
}

// ended reports whether the command is over.
func (j *job) ended() bool { return j.state >= jobOK }

// jobOutput is written by the command and emptied by the screen.
type jobOutput struct {
	mu sync.Mutex
	// text is what was not shown yet; stdout all of the command's
	// standard output, for w: its messages do not belong in a file.
	text, stdout bytes.Buffer
	size         int
	full         bool
}

type outputWriter struct {
	o      *jobOutput
	stdout bool
}

// Write never fails: past the bound the rest is dropped, and said so.
func (w outputWriter) Write(p []byte) (int, error) {
	w.o.mu.Lock()
	defer w.o.mu.Unlock()
	if w.o.full || w.o.size+len(p) > maxOutput {
		w.o.full = true
		return len(p), nil
	}
	w.o.size += len(p)
	w.o.text.Write(p)
	if w.stdout {
		w.o.stdout.Write(p)
	}
	return len(p), nil
}

// take empties the text not shown yet.
func (o *jobOutput) take() (string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := o.text.String()
	o.text.Reset()
	return s, o.full
}

// jobMsg is news of a running command: more output, or its end.
type jobMsg struct {
	j     *job
	ended bool
	took  time.Duration
}

// start queues c with v and shows it on the output screen. The Opens
// command is not run but answered here: it loads a build.
func (m *Model) start(c *Command, v Values) tea.Cmd {
	args, err := c.Args(v)
	if err != nil {
		m.note = errLine(err)
		return nil
	}
	if c.Opens {
		return m.loadBuild(args[len(c.Name):], true)
	}
	if m.backend == nil {
		return nil
	}
	m.lastJob++
	j := &job{id: m.lastJob, cmd: c, values: maps.Clone(v), args: args, out: &jobOutput{}, done: make(chan struct{})}
	m.jobs = append([]*job{j}, m.jobs...)
	for len(m.jobs) > maxJobs && m.jobs[len(m.jobs)-1].ended() {
		m.jobs = m.jobs[:len(m.jobs)-1]
	}
	if m.cur != scrOutput {
		m.push(scrOutput)
	}
	m.panes[scrOutput] = pane{}
	m.detailFocus, m.follow = true, true
	return m.next()
}

// next starts the longest waiting command when none runs.
func (m *Model) next() tea.Cmd {
	if m.running() != nil {
		return nil
	}
	for _, j := range slices.Backward(m.jobs) {
		if j.state == jobWaiting {
			return m.run(j)
		}
	}
	return nil
}

// run starts j and returns the wait for its first news.
func (m *Model) run(j *job) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	j.state, j.cancel = jobRunning, cancel
	password := ""
	for _, f := range j.cmd.Fields {
		if f.Kind == Secret {
			password = j.values[f.key()]
			delete(j.values, f.key()) // not kept longer than needed
		}
	}
	b, args, begun := m.backend, j.args, time.Now()
	go func() {
		defer close(j.done)
		defer cancel()
		j.code = b.Run(ctx, args, password, outputWriter{o: j.out, stdout: true}, outputWriter{o: j.out})
	}()
	return waitJob(j, begun)
}

// waitJob answers with j's next news: every outputEvery, and at its end.
func waitJob(j *job, begun time.Time) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-j.done:
			return jobMsg{j: j, ended: true, took: time.Since(begun)}
		case <-time.After(outputEvery):
			return jobMsg{j: j, took: time.Since(begun)}
		}
	}
}

// running is the command that runs, nil for none.
func (m *Model) running() *job {
	i := slices.IndexFunc(m.jobs, func(j *job) bool { return j.state == jobRunning })
	if i < 0 {
		return nil
	}
	return m.jobs[i]
}

// tookJob shows a command's news. At its end the screens follow what it
// changed: a build is opened in place, the registry read again, the
// tracers asked again once their screen is open.
func (m *Model) tookJob(msg jobMsg) tea.Cmd {
	j := msg.j
	text, full := j.out.take()
	j.took = msg.took
	j.print(text)
	if !msg.ended {
		return waitJob(j, time.Now().Add(-msg.took))
	}
	j.finish(full)
	switch {
	case j.code == 0:
		j.state = jobOK
	case j.stopping:
		j.state = jobStopped
	default:
		j.state = jobFailed
	}
	if m.job() == j && j.state == jobOK && !j.cmd.Build && !j.cmd.Hosts { // a text to read, from its top
		m.panes[scrOutput].scroll, m.follow = 0, false
	}
	if m.cur != scrOutput {
		m.note = fmt.Sprintf("%s %s · 9 shows its output", j.title(), jobStateNames[j.state])
	}
	cmds := []tea.Cmd{m.next()}
	if m.live != nil {
		return tea.Batch(cmds...)
	}
	if j.cmd.Build { // a build that skipped a damaged segment exits 1 and is still written
		cmds = append(cmds, m.loadBuild(m.built(j.cmd, j.values), false))
	}
	if j.cmd.Hosts {
		cmds = append(cmds, m.readHosts())
	}
	return tea.Batch(cmds...)
}

// print adds text to the lines, each printable: a command prints servers'
// text escaped already (internal/ctl), and this holds it to that.
func (j *job) print(text string) {
	parts := strings.Split(j.tail+text, "\n")
	j.tail = parts[len(parts)-1]
	for _, l := range parts[:len(parts)-1] {
		j.lines = append(j.lines, printableLine(l))
	}
}

// finish adds the unfinished line and what was dropped.
func (j *job) finish(full bool) {
	if j.tail != "" {
		j.lines, j.tail = append(j.lines, printableLine(j.tail)), ""
	}
	if full {
		j.lines = append(j.lines, fmt.Sprintf("… output past %d MiB dropped", maxOutput>>20))
	}
}

func printableLine(l string) string {
	return termsafe.String(strings.ReplaceAll(strings.TrimSuffix(l, "\r"), "\t", "    "))
}

// view is the output wrapped to w; only lines new since the last frame
// are wrapped.
func (j *job) view(w int) []string {
	if j.width != w {
		j.wrapped, j.width, j.nLines = nil, w, 0
	}
	for _, l := range j.lines[j.nLines:] {
		j.wrapped = append(j.wrapped, strings.Split(ansi.Wrap(l, w, ""), "\n")...)
	}
	j.nLines = len(j.lines)
	return j.wrapped
}

// stopJob is x: the selected command, running or waiting, else the
// running one.
func (m *Model) stopJob() {
	j := m.job()
	if m.cur != scrOutput || j == nil || j.ended() {
		j = m.running()
	}
	switch {
	case j == nil:
		m.note = "nothing is running"
	case j.state == jobWaiting:
		j.state = jobStopped
		close(j.done)
	default:
		m.prompt = &prompt{label: "Stop " + j.title() + "?", yes: func() tea.Cmd {
			if j.state == jobRunning {
				j.stopping = true
				j.cancel()
			}
			return nil
		}}
	}
}

// job is the output screen's selected run, nil without one.
func (m *Model) job() *job {
	i := m.selected(scrOutput)
	if i < 0 {
		return nil
	}
	return m.jobs[i]
}

// jobRows lists the runs, newest first.
func (m *Model) jobRows() ([]string, [][]string, []int) {
	cells := make([][]string, 0, len(m.jobs))
	idx := make([]int, 0, len(m.jobs))
	for i, j := range m.jobs {
		cells = append(cells, []string{j.stateText(), j.tookText(), termsafe.String(j.title())})
		idx = append(idx, i)
	}
	return []string{"STATE", "TOOK", "COMMAND"}, cells, idx
}

// stateText is the run's state, "stopping" between x and its end.
func (j *job) stateText() string {
	if j.stopping && !j.ended() {
		return "stopping"
	}
	return jobStateNames[j.state]
}

// tookText is how long it ran, or has been running, to the second.
func (j *job) tookText() string {
	if j.state == jobWaiting {
		return "-"
	}
	if j.ended() && j.took < 100*time.Millisecond {
		return "<0.1s"
	}
	if j.ended() && j.took < 10*time.Second {
		return j.took.Round(100 * time.Millisecond).String()
	}
	return j.took.Round(time.Second).String()
}

// jobLines is the output pane at width w: the command line, what it
// printed, how it ended and what can be done next.
func (m *Model) jobLines(w int) []string {
	j := m.job()
	if j == nil {
		return nil
	}
	out := append(wrapped("$ "+termsafe.String(commandLine(j.args)), w), "")
	out = append(out, j.view(w)...)
	if j.tail != "" {
		out = append(out, wrapped(printableLine(j.tail), w)...)
	}
	return append(out, wrapped("\n"+m.jobEnd(j), w)...)
}

// jobEnd is the pane's last lines: the state in words, and the way on.
func (m *Model) jobEnd(j *job) string {
	switch j.state {
	case jobWaiting:
		return "waiting for " + m.waitsFor() + " to finish · x drops it"
	case jobRunning:
		if j.stopping {
			return "stopping, cleaning up …"
		}
		return "running for " + j.tookText() + " … · x stops it"
	case jobStopped:
		return "stopped · e changes and runs it again"
	case jobFailed:
		return fmt.Sprintf("failed (exit %d) after %s · e changes and runs it again", j.code, j.tookText())
	}
	s := "done in " + j.tookText() + " · w saves the output · e runs it again"
	if j.cmd.Hosts {
		s = "done in " + j.tookText() + " · 8 shows the hosts · w saves the output"
	}
	if j.cmd.Build {
		s = "done in " + j.tookText() + " · 1 shows the mesh · w saves the output"
	}
	if j.appliable() {
		s = "nothing is changed yet · ⏎ goes ahead with it · w saves the output"
	}
	return s
}

func (m *Model) waitsFor() string {
	if j := m.running(); j != nil {
		return termsafe.String(j.title())
	}
	return "the one before"
}

// appliable reports whether j only listed what its Apply flag would do.
func (j *job) appliable() bool {
	return j.cmd.Apply != "" && j.values[j.cmd.Apply] == "" && j.state == jobOK
}

// openJob is ⏎ on the output screen: go ahead with what was listed, else
// read the output.
func (m *Model) openJob() tea.Cmd {
	j := m.job()
	if j == nil {
		return nil
	}
	if !j.appliable() {
		m.detailFocus = true
		return nil
	}
	v := maps.Clone(j.values)
	v[j.cmd.Apply] = "true"
	delete(v, "json") // a list as JSON; no command applies one
	return m.ask(j.cmd, v)
}

// editJob is e: the form j was run from, as it was filled in.
func (m *Model) editJob() {
	if j := m.job(); j != nil {
		m.openForm(j.cmd, maps.Clone(j.values))
	}
}

// saveJob is w: it asks for a file name and writes the selected run's
// standard output there, never over a file.
func (m *Model) saveJob() {
	j := m.job()
	if j == nil || !j.ended() {
		m.note = "no finished output to save"
		return
	}
	ext := ".txt"
	if j.cmd.is("query") {
		ext = ".ndjson"
	} else if j.values["json"] != "" {
		ext = ".json"
	}
	name := fmt.Sprintf("iormesh-%s-%d%s", strings.Join(j.cmd.Name, "-"), j.id, ext)
	m.prompt = &prompt{label: "Save the output as", text: name, line: func(path string) tea.Cmd {
		m.note = saveOutput(path, j)
		return nil
	}}
}

// saveOutput writes j's standard output to a new private file: traces
// hold paths and requests of servers.
func saveOutput(path string, j *job) string {
	if path == "" {
		return "nothing saved"
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "not saved: " + errLine(err)
	}
	_, err = io.Copy(f, bytes.NewReader(j.out.stdout.Bytes()))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "not saved whole: " + errLine(err)
	}
	return "saved as " + termsafe.String(path)
}
