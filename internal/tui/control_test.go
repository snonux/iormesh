package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// fakeBackend answers from memory and logs the command lines it runs.
type fakeBackend struct {
	hosts  []Host
	states []HostState
	ran    [][]string
	asked  int
	loaded [][]string
	model  viewmodel.Model
	edited []string
	// run is what a command does; nil prints one line.
	run func(ctx context.Context, args []string, stdout, stderr io.Writer) int
}

func (b *fakeBackend) Load(args []string) (viewmodel.Model, error) {
	b.loaded = append(b.loaded, args)
	return b.model, nil
}
func (b *fakeBackend) Hosts() ([]Host, error) { return b.hosts, nil }
func (b *fakeBackend) States(context.Context) ([]HostState, error) {
	b.asked++
	return b.states, nil
}
func (b *fakeBackend) Edit(project, path string, line int) (*exec.Cmd, error) {
	b.edited = append(b.edited, fmt.Sprintf("%s %s:%d", project, path, line))
	return exec.Command("true"), nil
}
func (b *fakeBackend) Run(ctx context.Context, args []string, _ string, stdout, stderr io.Writer) int {
	b.ran = append(b.ran, args)
	if b.run != nil {
		return b.run(ctx, args, stdout, stderr)
	}
	_, _ = fmt.Fprintln(stdout, "ran", strings.Join(args, " "))
	return 0
}

// testCommands is a small table with a field of every kind.
func testCommands() []Command {
	project := Field{Flag: "project", Label: "Projects", Kind: Words, Source: SourceProjects, Help: "Which.", Default: "all"}
	store := Field{Flag: "store", Label: "Store", Help: "Where.", Default: "~", Advanced: true}
	return []Command{
		{Name: []string{"deploy"}, Group: "Set up", Title: "Start tracing", Help: "Starts it.", Hosts: true, Fields: []Field{
			{Label: "Hosts", Kind: Words, Source: SourceTargets, Help: "Which hosts."},
			{Flag: "all", Label: "Every host", Kind: Bool, Help: "All."}, project, store}},
		{Name: []string{"rm"}, Group: "Set up", Title: "Remove a host", Help: "Removes it.", Confirm: "Remove it?", Hosts: true,
			Fields: []Field{{Label: "Host", Source: SourceTargets, Required: true, Help: "Which host."}}},
		{Name: []string{"refresh"}, Group: "Trace", Title: "Refresh", Help: "Collects and builds.", Build: true, Hosts: true,
			Fields: []Field{{Label: "Hosts", Kind: Words, Source: SourceTargets, Help: "Which."}, project, store}},
		{Name: []string{"tui"}, Group: "Look", Title: "Show another build", Help: "Loads it.", Opens: true,
			Fields: []Field{project, store}},
		{Name: []string{"show"}, Group: "Look", Title: "Print a view", Help: "As text.", Fields: []Field{
			{Label: "View", Kind: Choice, Choices: []string{"summary", "edges"}, Required: true, First: true, Help: "What."},
			{Label: "Which one", First: true, Default: "the newest", Help: "An ID."}, project, store}},
		{Name: []string{"query"}, Group: "Look", Title: "Raw events", Help: "Searches.", Fields: []Field{
			{Flag: "ref", Label: "Ref", Help: "One."}, {Flag: "frames", Label: "Frames", Kind: Bool, Help: "Stacks."}}},
		{Name: []string{"prune"}, Group: "Tidy", Title: "Delete old traces", Help: "Lists, then deletes.",
			Apply: "apply", Confirm: "Delete them?", Fields: []Field{
				{Flag: "older-than", Label: "Older than", Required: true, Help: "How old."},
				{Flag: "apply", Label: "At once", Kind: Bool, Help: "No list."}}},
		{Name: []string{"sign"}, Group: "Release", Title: "Sign", Help: "Signs.", Fields: []Field{
			{Label: "Password", Kind: Secret, Help: "Hidden."}, {Label: "Directory", Required: true, Help: "Which."}}},
	}
}

// hosts are two registered hosts, one tracing and one without a tracer,
// and a hostile answer.
func testHosts() *fakeBackend {
	return &fakeBackend{model: fixture(),
		hosts: []Host{{Target: "app1", Project: "shop", Traces: "pattern *orders*", Flags: "-", Note: "-"},
			{Target: "app2", Project: "shop", Traces: "listen-port 80", Flags: "-", Note: "-"}},
		states: []HostState{{Entry: "app1", Target: "app1", Project: "shop", State: "running", Version: "v1" + esc, Uncollected: "3"},
			{Entry: "app2", Target: "app2", Project: "shop", State: "error", Failed: true, Remark: "sudo: iormesh: command not found"}}}
}

// newCenter is a control center over b that has read the registry.
func newCenter(t *testing.T, b *fakeBackend, vm *viewmodel.Model, w, h int) *Model {
	t.Helper()
	m := NewControl(Options{Model: vm, Missing: "no build yet" + esc, Commands: testCommands(), Backend: b,
		Args: []string{"-store", "/tr"}})
	settle(t, m, m.Init())
	send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func send(t *testing.T, m *Model, msg tea.Msg) {
	t.Helper()
	_, cmd := m.Update(msg)
	settle(t, m, cmd)
}

// settle runs cmd and what follows from it until nothing is left to do.
func settle(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	todo := []tea.Cmd{cmd}
	for begun := time.Now(); len(todo) > 0; todo = todo[1:] {
		if time.Since(begun) > 30*time.Second {
			t.Fatal("no rest")
		}
		if todo[0] == nil {
			continue
		}
		msg := todo[0]()
		if b, ok := msg.(tea.BatchMsg); ok {
			todo = append(todo, b...)
			continue
		}
		if _, ok := msg.(tea.QuitMsg); ok {
			continue
		}
		_, more := m.Update(msg)
		todo = append(todo, more)
	}
}

// do presses keys and lets the backend answer; "=text" types text.
func do(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if text, ok := strings.CutPrefix(k, "="); ok {
			for _, r := range text {
				send(t, m, tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			continue
		}
		send(t, m, keyMsg(k))
	}
}

func wants(t *testing.T, m *Model, texts ...string) {
	t.Helper()
	fr := plain(m)
	for _, w := range texts {
		if !strings.Contains(fr, w) {
			t.Fatalf("the frame lacks %q:\n%s", w, fr)
		}
	}
}

// TestControlFramesFit: the menu, the forms, their lists, the questions,
// the hosts and the output keep the frame's size at every terminal size.
func TestControlFramesFit(t *testing.T) {
	vm := fixture()
	for _, sz := range sizes {
		for _, keys := range [][]string{
			{"a"}, {"a", "down", "down", "down", "end"}, {"a", "/", "=zz"}, {"a", "/", "=trac", "enter", "enter"},
			{"=:deploy", "enter"}, {"=:rm", "enter"}, {"=:rm", "enter", "enter"}, {"=:rm app1", "enter"}, {"=:rm app1", "enter", "=y"},
			{"=:prune -older-than 1h", "enter"}, {"=:prune -older-than 1h", "enter", "=w"},
			{"=:prune", "enter", "=a value much longer than a narrow terminal is wide"}, {"=8"}, {"=8", "down", "tab"}, {"=9"},
			{"=:sign", "enter"}, {"=:sign", "enter", "=x", "up", "up"},
		} {
			m := newCenter(t, testHosts(), &vm, sz[0], sz[1])
			do(t, m, keys...)
			checkFrame(t, m, sz[0], sz[1])
			if strings.Contains(m.Render(), esc) {
				t.Fatalf("%v: a raw escape in the frame", keys)
			}
		}
	}
}

// TestHostsScreen: without a build the control center opens on the hosts,
// asks them, and offers for each the step that comes next first.
func TestHostsScreen(t *testing.T) {
	b := testHosts()
	m := newCenter(t, b, nil, 120, 30)
	wants(t, m, "no mesh yet", "app1  shop     running  3", "it is tracing", `"v1\x1b[2J"`)
	if b.asked != 1 {
		t.Fatalf("asked %d times", b.asked)
	}
	do(t, m, "enter")
	if it := m.menuItems()[m.menuAt]; it.cmd.Name[0] != "refresh" || it.values["Hosts"] != "app1" || it.values["store"] != "/tr" {
		t.Errorf("a tracing host's first action: %+v", it)
	}
	do(t, m, "esc", "down")
	wants(t, m, "the tracer is not installed yet")
	do(t, m, "=r")
	if b.asked != 2 {
		t.Errorf("r asked %d times in all", b.asked)
	}
	// Removed hosts leave with their answers; the others are asked again.
	b.hosts, b.states = b.hosts[:1], b.states[:1]
	do(t, m, "=:rm app2", "enter", "=y")
	if len(m.states) != 1 {
		t.Errorf("states after rm: %+v", m.states)
	}
	do(t, m, "=h")
	if m.cur != scrHosts || b.asked != 3 {
		t.Errorf("back from the output: screen %d, asked %d times", m.cur, b.asked)
	}
}

// TestFormRuns fills a form in by keys: the field's list, a switch, the
// folded paths taken from the shown build, and Run.
func TestFormRuns(t *testing.T) {
	b, vm := testHosts(), fixture()
	m := newCenter(t, b, &vm, 120, 30)
	do(t, m, "a", "/", "=start", "enter")
	wants(t, m, "Start tracing", "$ iormeshctl deploy -store /tr")
	press(m, "up", "up", "up", "up", "enter") // Run, more, Projects, Every host, Hosts
	wants(t, m, "[ ] app1", "[ ] app2")
	do(t, m, "=xjx", "enter") // both ticked; on to Every host
	wants(t, m, "$ iormeshctl deploy -store /tr app1 app2")
	want := []string{"deploy", "-all", "-store", "/tr", "app1", "app2"}
	do(t, m, "=x", "enter")
	send(t, m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if len(b.ran) != 1 || !slices.Equal(b.ran[0], want) {
		t.Fatalf("ran %q, want %q", b.ran, want)
	}
	wants(t, m, "ran deploy", "done in")
}

// TestApplyAfterList: a command that lists first changes nothing until ⏎
// on its output and a yes; ⏎ alone is no yes.
func TestApplyAfterList(t *testing.T) {
	b, vm := testHosts(), fixture()
	m := newCenter(t, b, &vm, 120, 30)
	do(t, m, "=:prune -older-than 1h", "enter")
	wants(t, m, "nothing is changed yet")
	do(t, m, "enter")
	wants(t, m, "Delete them? y yes · n no   prune -older-than 1h -apply")
	do(t, m, "enter", "=n")
	if len(b.ran) != 1 {
		t.Fatalf("ran %q without a yes", b.ran)
	}
	do(t, m, "enter", "=y")
	if want := []string{"prune", "-older-than", "1h", "-apply"}; len(b.ran) != 2 || !slices.Equal(b.ran[1], want) {
		t.Fatalf("ran %q, want %q last", b.ran, want)
	}
	// Typed with -apply, the question comes first.
	do(t, m, "=:prune -older-than 1h -apply", "enter")
	if len(b.ran) != 2 || m.prompt == nil {
		t.Fatalf("a typed -apply ran without a question: %q", b.ran)
	}
}

// TestRowActions: a step's raw event and an edge's are one form away,
// filled in from the row.
func TestRowActions(t *testing.T) {
	b, vm := testHosts(), fixture()
	m := newCenter(t, b, &vm, 120, 30)
	do(t, m, "=4", "=a", "enter", "enter")
	if want := []string{"query", "-ref", "shop/gw/s1/5", "-frames"}; len(b.ran) != 1 || !slices.Equal(b.ran[0], want) {
		t.Fatalf("ran %q, want %q", b.ran, want)
	}
	do(t, m, "=h")
	if m.cur != scrSequence {
		t.Fatalf("h from the output goes to screen %d", m.cur)
	}
}

// TestRefreshOpensTheBuild: a refresh shows the build it wrote in place,
// and :tui loads another one.
func TestRefreshOpensTheBuild(t *testing.T) {
	b := testHosts()
	m := newCenter(t, b, nil, 120, 30)
	do(t, m, "=1")
	wants(t, m, "There is no mesh to show yet")
	do(t, m, "=r", "enter", "=1")
	wants(t, m, "gateway")
	do(t, m, "=:tui -project shop", "enter")
	if len(b.ran) != 1 || len(b.loaded) != 2 || !slices.Equal(b.loaded[0], []string{"-store", "/tr"}) ||
		!slices.Equal(b.loaded[1], []string{"-project", "shop"}) {
		t.Fatalf("ran %q, loaded %q", b.ran, b.loaded)
	}
}

// TestStopAndQueue: one command runs at a time; x stops the running one
// after a yes, the next then starts, and q asks while one runs.
func TestStopAndQueue(t *testing.T) {
	b, vm := testHosts(), fixture()
	started := make(chan struct{}, 2)
	b.run = func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		if args[0] != "deploy" {
			return 0
		}
		started <- struct{}{}
		<-ctx.Done()
		_, _ = fmt.Fprint(stderr, "interrupted"+esc)
		return 1
	}
	m := newCenter(t, b, &vm, 120, 30)
	press(m, ":", "d", "e", "p", "l", "o", "y")
	_, wait := m.Update(keyMsg("enter"))
	<-started
	do(t, m, "=:show edges", "enter")
	if m.jobs[0].state != jobWaiting || m.jobs[1].state != jobRunning {
		t.Fatalf("states %v, %v", m.jobs[0].state, m.jobs[1].state)
	}
	do(t, m, "=q")
	wants(t, m, "deploy is still running. Stop it and quit?")
	do(t, m, "=n", "tab", "down", "=x")
	wants(t, m, "Stop deploy?")
	do(t, m, "=y")
	settle(t, m, wait)
	if m.jobs[0].state != jobOK || m.jobs[1].state != jobStopped {
		t.Fatalf("states %v, %v", m.jobs[0].state, m.jobs[1].state)
	}
	wants(t, m, `"interrupted\x1b[2J"`)
	if _, cmd := m.Update(keyMsg("q")); cmd == nil {
		t.Error("q asks with nothing running")
	}
}

// TestSaveOutput: w writes the standard output alone, into a new private
// file, and never over one.
func TestSaveOutput(t *testing.T) {
	b, vm := testHosts(), fixture()
	b.run = func(_ context.Context, _ []string, stdout, stderr io.Writer) int {
		_, _ = fmt.Fprintln(stderr, "a remark")
		_, _ = fmt.Fprintln(stdout, "data")
		return 0
	}
	m := newCenter(t, b, &vm, 120, 30)
	do(t, m, "=:show", "enter", "=w")
	path := filepath.Join(t.TempDir(), "out.txt")
	send(t, m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	send(t, m, tea.PasteMsg{Content: path + "\n"})
	do(t, m, "enter")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "data\n" {
		t.Fatalf("saved %q, %v", data, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if note := saveOutput(path, m.jobs[0]); !strings.HasPrefix(note, "not saved") {
		t.Errorf("saved over a file: %s", note)
	}
}

// TestCommandLineRoundTrip: what Args builds Parse reads back, and a typed
// line ends in the same command line.
func TestCommandLineRoundTrip(t *testing.T) {
	m := newCenter(t, testHosts(), nil, 80, 24)
	for _, line := range []string{
		"deploy -project a -project b app1 'app 2'", "deploy -all", "rm app1", "show edges", "show edges 0001 -project a",
		"query -ref='-x y' -frames", `prune -older-than 1h -apply`,
	} {
		words, err := splitWords(line)
		if err != nil {
			t.Fatal(err)
		}
		c, rest := m.typed(words)
		if c == nil {
			t.Fatalf("%s: no command", line)
		}
		v, err := c.Parse(rest)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		args, err := c.Args(v)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if got := commandLine(args); got != "iormeshctl "+strings.ReplaceAll(line, "-ref='-x y'", "'-ref=-x y'") {
			t.Errorf("%s came back as %s", line, got)
		}
	}
	for _, line := range []string{"show edges 1 2", "deploy -nope x", "query -ref"} {
		words, _ := splitWords(line)
		c, rest := m.typed(words)
		if _, err := c.Parse(rest); err == nil {
			t.Errorf("%s parsed", line)
		}
	}
	if _, err := splitWords("a 'b"); !errors.Is(err, errQuote) {
		t.Errorf("an open quote: %v", err)
	}
	if got, _ := splitWords(`a\ b "c 'd'" '' e`); !slices.Equal(got, []string{"a b", "c 'd'", "", "e"}) {
		t.Errorf("split %q", got)
	}
}

// TestEditAt: a field is edited at its caret.
func TestEditAt(t *testing.T) {
	line, pos := "añb", 3
	for _, s := range []struct{ key, text, want string }{
		{"left", "", "añb"}, {"x", "x", "añxb"}, {"backspace", "", "añb"}, {"backspace", "", "ab"},
		{"delete", "", "a"}, {"home", "", "a"}, {"z", "z", "za"}, {"end", "", "za"}, {"ctrl+u", "", ""},
	} {
		if line, pos = editAt(line, pos, s.key, s.text); line != s.want {
			t.Fatalf("%s: %q at %d, want %q", s.key, line, pos, s.want)
		}
	}
}

// TestControlProgram runs the control center in a real Bubble Tea program:
// it reads the registry, runs a command and shows its output.
func TestControlProgram(t *testing.T) {
	vm := fixture()
	m := NewControl(Options{Model: &vm, Commands: testCommands(), Backend: testHosts()})
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 30))
	for _, r := range ":show edges" {
		tm.Send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	tm.Send(keyMsg("enter"))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool { return bytes.Contains(b, []byte("ran show edges")) },
		teatest.WithDuration(5*time.Second))
	tm.Send(keyMsg("q"))
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestDefaultOnSwitch(t *testing.T) {
	fd := Field{Flag: "resolve-dns", Kind: Bool, DefaultOn: true}
	c := Command{Name: []string{"build"}, Fields: []Field{fd}}
	m := &Model{}
	m.form = &form{values: Values{}}
	for _, tc := range []struct{ mark, line string }{
		{"[x]", "build"}, {"[ ]", "build -resolve-dns=false"}, {"[x]", "build"},
	} {
		args, err := c.Args(m.form.values)
		if err != nil || strings.Join(args, " ") != tc.line || m.fieldText(fd, false) != tc.mark {
			t.Fatalf("want %s %s, got %s %v, %v", tc.mark, tc.line, m.fieldText(fd, false), args, err)
		}
		m.form.values, err = c.Parse(args[1:])
		if err != nil || m.fieldText(fd, false) != tc.mark {
			t.Fatalf("parsing %v: %v, %v", args, m.form.values, err)
		}
		m.form.change(formRow{field: fd}, 1)
	}
}

func TestViFormNavigation(t *testing.T) {
	m := NewControl(Options{})
	c := Command{Name: []string{"test"}, Fields: []Field{{Label: "One"}, {Label: "Two"}, {Label: "Flag", Kind: Bool, Flag: "flag"}}}
	m.openForm(&c, Values{})
	for _, k := range []string{"ctrl+n", "g", "j", "i", "k"} {
		m.formKey(k, k)
	}
	if m.form.values["Two"] != "k" {
		t.Fatal(m.form.values)
	}
	m.form.web = true
	for _, k := range []string{"esc", "j", "l", "G"} {
		m.formKey(k, k)
	}
	if m.form.values["flag"] != "true" || m.form.row().kind != rowRun {
		t.Fatal(m.form)
	}
	m.formKey("h", "h")
	if m.page != pageNone {
		t.Fatal("did not leave form")
	}
}
