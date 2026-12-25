package ctl

import (
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/shellcomp"
)

// TestCompletionsCoverEveryCommandAndFlag keeps the completion from
// drifting: it names every subcommand, verb and view the tables hold, with
// a description, gets each one's flag set, and knows of every flag that
// takes a value what to offer (shellcomp.Free: nothing) and of no other.
func TestCompletionsCoverEveryCommandAndFlag(t *testing.T) {
	e, _, _, _ := testEnv(t)
	used := map[string]bool{}
	names := map[string][]string{}
	var walk func(c shellcomp.Command, path string)
	walk = func(c shellcomp.Command, path string) {
		for _, s := range c.Subs {
			names[path] = append(names[path], s.Name)
			if s.Short == "" {
				t.Errorf("%s %s has no description", path, s.Name)
			}
			walk(s, strings.TrimSpace(path+" "+s.Name))
		}
		if c.Flags == nil {
			return
		}
		fs := c.Flags()
		if fs == nil {
			if path != "routes" { // it has flags only with its verb
				t.Errorf("%s handed over no flag set", path)
			}
			return
		}
		fs.VisitAll(func(f *flag.Flag) {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				return
			}
			used[f.Name] = true
			if _, ok := c.Values[f.Name]; !ok {
				t.Errorf("%s: flagValues does not say what -%s takes", path, f.Name)
			}
		})
	}
	walk(completions(e), "")

	want := append(slices.Collect(maps.Keys(commands)), "help", "version")
	want = slices.DeleteFunc(want, func(n string) bool { return n == checkCommand })
	sameNames(t, "subcommands", names[""], want)
	sameNames(t, "help's topics", names["help"], append(slices.DeleteFunc(slices.Clone(want),
		func(n string) bool { return n == "help" }), helpAll))
	sameNames(t, "services' verbs", names["services"], slices.Collect(maps.Keys(servicesVerbs)))
	sameNames(t, "show's views", names["show"], showViews)
	sameNames(t, "flags with a value", slices.Collect(maps.Keys(flagValues(e))), slices.Collect(maps.Keys(used)))
	for name := range argValues(e) {
		if commands[name] == nil {
			t.Errorf("argValues names %s, which is no subcommand", name)
		}
	}
}

func sameNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if g, w := slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want)); !slices.Equal(g, w) {
		t.Errorf("%s: completed %q, want %q", what, g, w)
	}
}

// TestCompletionRequests asks as a completion script does, over a registry
// with hosts and a pod entry and a store with a project the registry has
// forgotten.
func TestCompletionRequests(t *testing.T) {
	e, stdout, stderr, path := testEnv(t)
	digest := strings.Repeat("0", 64)
	registry := `servers:
  - host: app1
    projects: [{name: shop, target: {pattern: "*orders*"}}]
  - host: app2
    projects: [{name: bill, target: {listen_port: 8080}}]
k8s:
  image: registry.example/iormesh@sha256:` + digest + `
  clusters: [{name: kind, context: kind-dev, namespace: web}]
pods:
  - {cluster: kind, pod: cart-0, container: app, projects: [{name: cart, target: {pattern: "*cart*"}}]}
`
	writeAt(t, path, registry)
	other := filepath.Join(t.TempDir(), "other", "servers.yaml")
	writeAt(t, other, "servers:\n  - host: db1\n    projects: [{name: db, target: {pattern: x}}]\n")
	store, err := e.traces()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(store, "old"), 0o700); err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]string{
		"dep":                             "deploy",
		"deploy ":                         "app1 app2 kind/web/cart-0",
		"deploy app1 ":                    "app2 kind/web/cart-0",
		"bootstrap ":                      "app1 app2",
		"rm app1 ":                        "",
		"build -project ":                 "bill cart old shop",
		"deploy -registry " + other + " ": "db1",
		"deploy -context ":                "kind-dev",
		"routes discover -cluster ":       "kind",
		"query -event tcp":                "tcp_state",
		"query -errno ENOE":               "ENOENT ENOEXEC",
		"show sequence 3 -js":             "-json",
		"help services un":                "unname",
		"completion ":                     "bash zsh fish powershell",
		"_":                               "", // the hidden ones stay hidden
	} {
		stdout.Reset()
		if code := run(append([]string{"__complete"}, strings.Split(line, " ")...), e); code != exitOK {
			t.Errorf("%q: exit %d: %s", line, code, stderr)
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

// writeAt writes a private file into a private directory, as the registry
// must be.
func writeAt(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCompletionScript(t *testing.T) {
	for args, code := range map[string]int{"fish": exitOK, "-no-descriptions bash": exitOK, "": exitUsage,
		"tcsh": exitUsage, "bash zsh": exitUsage} {
		e, stdout, stderr, _ := testEnv(t)
		got := run(append([]string{"completion"}, strings.Fields(args)...), e)
		if got != code || strings.Contains(stdout.String(), "for iormeshctl") != (code == exitOK) {
			t.Errorf("completion %s: exit %d, want %d; stdout %.60q, stderr %q", args, got, code, stdout, stderr)
		}
	}
}
