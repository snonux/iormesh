package shellcomp

import (
	"bytes"
	"flag"
	"io"
	"slices"
	"strings"
	"testing"
)

// repeatable is a flag.Value of our own, as -project is.
type repeatable []string

func (r *repeatable) String() string     { return strings.Join(*r, ",") }
func (r *repeatable) Set(v string) error { *r = append(*r, v); return nil }

func testRoot() Command {
	flags := func() *flag.FlagSet {
		fs := flag.NewFlagSet("go", flag.ContinueOnError)
		fs.String("name", "", "the `label` of it")
		fs.Bool("fast", false, "")
		fs.Var(&repeatable{}, "project", "one project")
		fs.String("families", "", "")
		fs.String("file", "", "")
		fs.String("dir", "", "")
		return fs
	}
	values := map[string]Values{"project": Words(func(l Line) []string { return []string{"shop", "bill" + l.Flag("name")} }),
		"families": ListOf("ipc", "poll", "signal"), "file": Files, "dir": Dirs}
	return Command{Name: "prog", Subs: []Command{
		{Name: "go", Short: "run it", Flags: flags, Values: values, Args: Words(func(l Line) []string {
			return []string{"host" + strings.Join(l.Args, "+")}
		})},
		{Name: "show", Flags: flags, Values: values, Subs: []Command{{Name: "one", Flags: flags, Lead: 1}}},
		{Name: "bare"},
	}}
}

// request asks as a script does and returns the words without their
// descriptions, and the directive line.
func request(t *testing.T, line string) (words []string, directive string) {
	t.Helper()
	var out bytes.Buffer
	if err := Respond(testRoot(), append([]string{"__complete"}, strings.Split(line, " ")...), &out); err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	for _, l := range lines[:len(lines)-1] {
		w, _, _ := strings.Cut(l, "\t")
		words = append(words, w)
	}
	return words, lines[len(lines)-1]
}

// TestRespond holds the answers to how the flag package reads the line:
// one dash or two, -flag value and -flag=value, no value for a bool, and
// no flag after the first positional argument.
func TestRespond(t *testing.T) {
	const words, files, dirs, list = ":4", ":0", ":16", ":6"
	for _, tc := range []struct{ line, want, directive string }{
		{"", "go show bare", words},
		{"g", "go", words},
		{"nope ", "", words},
		{"bare ", "", words},
		{"bare -", "-h", words},
		{"go ", "host", words},
		{"go a b ", "hosta+b", words},
		{"go -f", "-families -fast -file", words},
		{"go --f", "--families --fast --file", words},
		{"go -name x -na", "", words},
		{"go -project x -pro", "-project", words},
		{"go -project ", "shop bill", words},
		{"go -name x -project b", "billx", words},
		{"go --name=x -project=b", "billx", words},
		{"go -name ", "", words},
		{"go -fast ", "host", words},
		{"go -fast=", "true false", words},
		{"go -nope=", "", words},
		{"go a -f", "", words},
		{"go -- -f", "", words},
		{"go -file x", "", files},
		{"go -file=x", "", files},
		{"go -dir ", "", dirs},
		{"go -families ", "ipc poll signal", list},
		{"go -families ipc,", "ipc,poll ipc,signal", list},
		{"show ", "one", words},
		{"show x ", "", words},
		{"show -fa", "-families -fast", words},
		{"show one 7 -fa", "-families -fast", words},
		{"show one 7 8 -fa", "", words},
	} {
		got, directive := request(t, tc.line)
		if !slices.Equal(got, strings.Fields(tc.want)) || directive != tc.directive {
			t.Errorf("%q: %q %s, want %q %s", tc.line, got, directive, tc.want, tc.directive)
		}
	}
}

func TestDescriptions(t *testing.T) {
	for arg, want := range map[string]string{
		"__complete":       "-name\tthe label of it\n:4\n",
		"__completeNoDesc": "-name\n:4\n",
	} {
		var out bytes.Buffer
		if err := Respond(testRoot(), []string{arg, "go", "-n"}, &out); err != nil || out.String() != want {
			t.Errorf("%s: %v, %q, want %q", arg, err, &out, want)
		}
	}
}

// TestScript: each shell's script names the program and the request it
// sends, the one without descriptions when asked for.
func TestScript(t *testing.T) {
	for _, shell := range Shells {
		for desc, req := range map[bool]string{true: "__complete ", false: "__completeNoDesc "} {
			var out bytes.Buffer
			if err := Script(&out, "prog", shell, desc); err != nil {
				t.Fatalf("%s: %v", shell, err)
			}
			if !strings.Contains(out.String(), "prog") || !strings.Contains(out.String(), req) {
				t.Errorf("%s, descriptions %v: no request %q in the script", shell, desc, req)
			}
		}
	}
	if err := Script(io.Discard, "prog", "tcsh", true); err == nil || !strings.Contains(err.Error(), `"tcsh"`) {
		t.Errorf("tcsh: %v", err)
	}
}

// TestTool: a binary without subcommands gains completion, and keeps every
// other command line.
func TestTool(t *testing.T) {
	root := Command{Name: "tool", Flags: testRoot().Subs[0].Flags}
	for _, tc := range []struct {
		line, stdout, stderr string
		code                 int
		handled              bool
	}{
		{"", "", "", 0, false},
		{"-name x", "", "", 0, false},
		{"__complete -na", "-name\tthe label of it\n:4\n", "", 0, true},
		{"__complete comp", "completion\tprint the completion script of a shell\n:4\n", "", 0, true},
		{"__complete completion f", "fish\n:4\n", "", 0, true},
		{"completion", "", "needs one shell", 1, true},
		{"completion tcsh", "", `"tcsh"`, 1, true},
		{"completion -nope fish", "", "-nope", 2, true},
		{"completion fish", "# fish completion for tool", "", 0, true},
	} {
		var stdout, stderr bytes.Buffer
		code, handled := Tool(root, strings.Fields(tc.line), &stdout, &stderr)
		if code != tc.code || handled != tc.handled || !strings.HasPrefix(stdout.String(), tc.stdout) ||
			!strings.Contains(stderr.String(), tc.stderr) {
			t.Errorf("%q: %d %v, stdout %.80q, stderr %q", tc.line, code, handled, &stdout, &stderr)
		}
	}
}
