package cli

import (
	"bytes"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestCompletionsCoverEveryCommandAndFlag keeps the completion from
// drifting: it names every subcommand of the usage text, gets each one's
// flag set, and knows of every flag that takes a value what to offer
// (shellcomp.Free: nothing) and of no other.
func TestCompletionsCoverEveryCommandAndFlag(t *testing.T) {
	var text bytes.Buffer
	usage(&text)
	want := map[string]bool{"help": true}
	for _, m := range regexp.MustCompile(`(?m)^  iormesh ([a-z-]+)`).FindAllStringSubmatch(text.String(), -1) {
		want[m[1]] = true
	}
	got, used := map[string]bool{}, map[string]bool{}
	for _, c := range completions().Subs {
		got[c.Name] = true
		if c.Short == "" {
			t.Errorf("%s has no description", c.Name)
		}
		if c.Flags == nil {
			continue
		}
		fs := c.Flags()
		if fs == nil {
			t.Errorf("%s handed over no flag set", c.Name)
			continue
		}
		fs.VisitAll(func(f *flag.Flag) {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				return
			}
			used[f.Name] = true
			if _, ok := flagValues[f.Name]; !ok {
				t.Errorf("%s: flagValues does not say what -%s takes", c.Name, f.Name)
			}
		})
	}
	if !maps.Equal(got, want) {
		t.Errorf("completed %v, the usage names %v", got, want)
	}
	for name := range flagValues {
		if !used[name] {
			t.Errorf("flagValues names -%s, which no subcommand takes", name)
		}
	}
}

// TestCompletionRequests asks as a completion script does.
func TestCompletionRequests(t *testing.T) {
	traces := t.TempDir()
	for _, d := range []string{"shop", ".hidden"} {
		if err := os.Mkdir(filepath.Join(traces, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for line, want := range map[string]string{
		"st": "start stop status",
		"stop -trace-dir " + traces + " -project ": "shop",
		"stop -trace-dir /nonexistent -project ":   "",
		"run -trace-families ":                     "ipc signal poll zerocopy all",
		"start -cpu":                               "-cpu-quota -cpuprofile",
		"ready -s":                                 "-state -status",
		"completion z":                             "zsh",
	} {
		var stdout, stderr bytes.Buffer
		if code := Main(append([]string{"__complete"}, strings.Split(line, " ")...), &stdout, &stderr); code != exitOK {
			t.Errorf("%q: exit %d: %s", line, code, &stderr)
		}
		var got []string
		for _, l := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
			if w, _, _ := strings.Cut(l, "\t"); !strings.HasPrefix(w, ":") {
				got = append(got, w)
			}
		}
		if !slices.Equal(got, strings.Fields(want)) {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

func TestCompletionScript(t *testing.T) {
	for args, code := range map[string]int{"fish": exitOK, "": exitUsage, "tcsh": exitUsage} {
		var stdout, stderr bytes.Buffer
		got := Main(append([]string{"completion"}, strings.Fields(args)...), &stdout, &stderr)
		if got != code || strings.Contains(stdout.String(), "completion for iormesh") != (code == exitOK) {
			t.Errorf("completion %s: exit %d, want %d; stderr %q", args, got, code, &stderr)
		}
	}
}
