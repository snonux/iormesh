package ctl

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/iormesh/internal/tui"
)

// formNames are the forms by subcommand.
func formNames(t *testing.T) map[string]tui.Command {
	t.Helper()
	out := map[string]tui.Command{}
	for _, c := range tuiCommands() {
		n := strings.Join(c.Name, " ")
		if _, twice := out[n]; twice {
			t.Errorf("two forms for %s", n)
		}
		if c.Title == "" || c.Help == "" || c.Group == "" {
			t.Errorf("%s: a form needs a group, a title and a help", n)
		}
		out[n] = c
	}
	return out
}

// TestFormsCoverEveryFlag (decision #89): every subcommand and services
// verb has a form in the TUI, and the form has every flag of it and none
// it lacks, a switch being a switch. So nothing can be added to the
// command line and forgotten in the TUI.
func TestFormsCoverEveryFlag(t *testing.T) {
	forms := formNames(t)
	delete(forms, "version") // no flags, and not in the command table
	delete(forms, "help")
	for name := range commands {
		verbs := []string{name}
		switch name {
		case checkCommand:
			continue
		case "services":
			verbs = nil
			for v := range servicesVerbs {
				verbs = append(verbs, "services "+v)
			}
		case "routes":
			verbs = []string{"routes discover"}
		}
		for _, v := range verbs {
			c, ok := forms[v]
			if !ok {
				t.Errorf("the TUI has no form for %s", v)
				continue
			}
			delete(forms, v)
			var have []string
			for _, f := range c.Fields {
				if f.Label == "" || f.Help == "" {
					t.Errorf("%s: field %q needs a label and a help", v, f.Flag+f.Label)
				}
				if !f.Required && f.Default == "" && f.Kind != tui.Bool {
					t.Errorf("%s: field %s does not say what leaving it empty means", v, f.Label)
				}
				if f.Flag != "" {
					have = append(have, f.Flag)
				}
			}
			want := flagsOf(t, strings.Fields(v))
			slices.Sort(have)
			slices.Sort(want)
			if !slices.Equal(have, want) {
				t.Errorf("%s: the form's flags\n %v\nthe command's\n %v", v, have, want)
			}
			checkSwitches(t, c)
		}
	}
	for v := range forms {
		t.Errorf("a form for %s, which is no subcommand", v)
	}
}

// checkSwitches holds the Bool fields to the flags that take no value: a
// flag set's help names the value of every other.
func checkSwitches(t *testing.T, c tui.Command) {
	t.Helper()
	e, _, stderr, _ := testEnv(t)
	run(append(slices.Clone(c.Name), "-h"), e)
	for _, f := range c.Fields {
		if f.Flag == "" {
			continue
		}
		for _, l := range strings.Split(stderr.String(), "\n") {
			head, _, _ := strings.Cut(l, "\t")
			if head == "  -"+f.Flag && f.Kind != tui.Bool || strings.HasPrefix(head, "  -"+f.Flag+" ") && f.Kind == tui.Bool {
				t.Errorf("%v -%s: switch or value? %q, kind %v", c.Name, f.Flag, l, f.Kind)
			}
		}
	}
}

// center is a control center over e's real backend, its Bubble Tea
// commands run to their end by settle.
type center struct {
	t *testing.T
	m *tui.Model
}

func newCenter(t *testing.T, e env, w, h int) center {
	t.Helper()
	e.run = run
	c := center{t: t, m: tui.NewControl(tui.Options{Commands: tuiCommands(), Missing: "no build",
		Backend: &tuiBackend{e: e}, Context: context.Background()})}
	c.settle(c.m.Init())
	c.send(tea.WindowSizeMsg{Width: w, Height: h})
	return c
}

func (c center) send(msg tea.Msg) {
	_, cmd := c.m.Update(msg)
	c.settle(cmd)
}

// settle runs cmd and what follows from it.
func (c center) settle(cmd tea.Cmd) {
	c.t.Helper()
	todo := []tea.Cmd{cmd}
	for begun := time.Now(); len(todo) > 0; {
		if time.Since(begun) > time.Minute {
			c.t.Fatal("the control center does not come to rest")
		}
		next := todo[0]
		todo = todo[1:]
		if next == nil {
			continue
		}
		msg := next()
		if batch, ok := msg.(tea.BatchMsg); ok {
			todo = append(todo, batch...)
			continue
		}
		_, more := c.m.Update(msg)
		todo = append(todo, more)
	}
}

// line types a : command.
func (c center) line(s string) {
	c.send(tea.KeyPressMsg{Code: ':', Text: ":"})
	for _, r := range s {
		c.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	c.key(tea.KeyEnter)
}

func (c center) key(r rune) { c.send(tea.KeyPressMsg{Code: r}) }

func (c center) want(texts ...string) {
	c.t.Helper()
	fr := ansi.Strip(c.m.Render())
	for _, w := range texts {
		if !strings.Contains(fr, w) {
			c.t.Fatalf("the frame lacks %q:\n%s", w, fr)
		}
	}
}

// TestControlCenterRunsCommands walks the control center over the real
// subcommands: from an empty registry a host is added through the form,
// shown with its state, and removed after a yes.
func TestControlCenterRunsCommands(t *testing.T) {
	e, _, _, path := testEnv(t)
	c := newCenter(t, e, 110, 34)
	c.want("No hosts are registered yet", "Start tracing")
	c.key(tea.KeyEnter) // the menu, its first line: Add a host
	c.key(tea.KeyEnter)
	c.want("Host *", "Project *")
	for _, s := range []string{"app1", "shop", "*orders*"} {
		for _, r := range s {
			c.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		c.key(tea.KeyDown)
	}
	c.want("$ iormeshctl add -project shop -pattern '*orders*' app1")
	c.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	c.want("added app1 project shop", path, "done in")
	c.send(tea.KeyPressMsg{Code: '8', Text: "8"})
	c.want("app1", "pattern *orders*", "state")

	c.line("rm app1")
	c.want("Stop and remove it?")
	c.key(tea.KeyEnter) // no answer
	c.want("Stop and remove it?")
	c.send(tea.KeyPressMsg{Code: 'y', Text: "y"})
	c.want("removed app1")
	c.send(tea.KeyPressMsg{Code: '8', Text: "8"})
	c.want("No hosts are registered yet")
}

// TestControlCenterPassword: keygen takes the password from its form, and
// it shows nowhere.
func TestControlCenterPassword(t *testing.T) {
	t.Setenv(signPasswordEnv, "")
	e, _, _, _ := testEnv(t)
	dir := t.TempDir()
	c := newCenter(t, e, 200, 34)
	c.line("keygen -key " + dir + "/s.key -pub " + dir + "/s.pub")
	c.want("Password", "Make a signing key")
	for _, r := range "hunter2" {
		c.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if fr := ansi.Strip(c.m.Render()); strings.Contains(fr, "hunter2") || !strings.Contains(fr, "•••••••") {
		t.Fatalf("the password field:\n%s", fr)
	}
	c.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	c.want("key id: ", "$ iormeshctl keygen -key ")
	if fr := ansi.Strip(c.m.Render()); strings.Contains(fr, "hunter2") {
		t.Fatalf("the password shows:\n%s", fr)
	}
}

// TestControlCenterOpensItsBuild: a refresh or build run from the TUI
// ends with the mesh it made on the screens, and a windowed one with the
// window's.
func TestControlCenterOpensItsBuild(t *testing.T) {
	f := newMicroFixture(t, false)
	if err := os.RemoveAll(f.builds); err != nil {
		t.Fatal(err)
	}
	c := newCenter(t, f.e, 160, 40)
	c.send(tea.KeyPressMsg{Code: '1', Text: "1"})
	c.want("There is no mesh to show yet", "no mesh yet")
	c.line("build")
	c.want("done in", "1 shows the mesh")
	c.send(tea.KeyPressMsg{Code: '1', Text: "1"})
	c.want("orders", "services ·")
	c.line("show edges")
	c.want("$ iormeshctl show edges", "FROM")
	c.line("build -from 2020-01-01T00:00:00")
	c.want("window 2020-01-01T00:00:00Z")
}
