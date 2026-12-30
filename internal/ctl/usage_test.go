package ctl

import (
	"regexp"
	"strings"
	"testing"
)

// helpInvocations are the command lines `SUBCMD -h` is tried on: every
// operator subcommand, each services verb and show view, routes'
// discover.
func helpInvocations() [][]string {
	var out [][]string
	for _, name := range []string{"add", "rm", "collect", "deploy", "bootstrap", "build", "refresh", "open", "live", "tui",
		"expand", "query", "verify", "sign", "keygen", "status", "list", "ensure", "prune"} {
		out = append(out, []string{name})
	}
	for _, v := range showViews {
		out = append(out, []string{"show", v})
	}
	for _, v := range []string{"list", "edges", "name", "rules", "unname"} {
		out = append(out, []string{"services", v})
	}
	return append(out, []string{"routes", "discover"}, []string{"routes"}, []string{"show"},
		[]string{"services"})
}

// TestSubcommandHelpExitsZero pins task vh4: `SUBCMD -h` (and --help)
// is a request, not an error. It exits 0 and prints only that
// subcommand's flags — no "flag: help requested" line and no full
// usage after them.
func TestSubcommandHelpExitsZero(t *testing.T) {
	for _, inv := range helpInvocations() {
		for _, h := range []string{"-h", "--help"} {
			e, stdout, stderr, _ := testEnv(t)
			args := append(append([]string{}, inv...), h)
			code := run(args, e)
			out := stdout.String() + stderr.String()
			if code != exitOK {
				t.Errorf("%v: exit %d, want 0; output %q", args, code, out)
			}
			if strings.Contains(out, "help requested") || strings.Contains(out, "usage:\n") {
				t.Errorf("%v: printed more than the subcommand's help: %q", args, out)
			}
			if !strings.Contains(stderr.String(), "Usage of "+strings.Join(inv, " ")) {
				t.Errorf("%v: no subcommand help on stderr: %q", args, stderr)
			}
		}
	}
}

// TestUsageErrorsAreShort: a usage error is exit 2, its message first,
// then the synopsis of the subcommand it was about — the verb's alone
// when it has one — and never the whole usage text, which would scroll
// the message away (decision #83).
func TestUsageErrorsAreShort(t *testing.T) {
	for _, tc := range []struct{ args, first, then string }{
		{"show -nope", "iormeshctl: usage: flag provided but not defined: -nope", "  iormeshctl show [VIEW]"},
		{"deploy", "iormeshctl: usage: deploy needs one or more HOSTs or pod entries, or -all", "  iormeshctl deploy ["},
		{"services name x", "iormeshctl: usage:", "  iormeshctl services name ["},
		{"depoly app1", `iormeshctl: usage: unknown subcommand "depoly"`, "iormeshctl -h lists the subcommands"},
	} {
		e, _, stderr, _ := testEnv(t)
		code := run(strings.Fields(tc.args), e)
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		if code != exitUsage || !strings.HasPrefix(lines[0], tc.first) || len(lines) < 2 ||
			!strings.HasPrefix(lines[1], tc.then) || len(lines) > 9 {
			t.Errorf("%s: exit %d, stderr:\n%s", tc.args, code, stderr)
		}
	}
}

// TestHelpTopics: help alone is the overview, help SUBCMD that
// subcommand's flags on stdout, help all the full text; a topic there is
// none of is a usage error.
func TestHelpTopics(t *testing.T) {
	for _, tc := range []struct {
		args, want string
		code       int
	}{
		{"-h", "Set up a host\n", exitOK},
		{"help", "Look at the mesh\n", exitOK},
		{"help deploy", "Usage of deploy:\n  iormeshctl deploy [", exitOK},
		{"help services name", "Usage of services name:\n  iormeshctl services name [", exitOK},
		{"help all", "usage:\n  iormeshctl add ", exitOK},
		{"help nope", `unknown subcommand "nope"`, exitUsage},
	} {
		e, stdout, _, _ := testEnv(t)
		if code := run(strings.Fields(tc.args), e); code != tc.code || !strings.Contains(stdout.String(), tc.want) {
			t.Errorf("%s: exit %d, stdout:\n%s", tc.args, code, stdout)
		}
	}
}

// TestOverviewNamesEverySubcommand holds the overview to the command
// table, both ways.
func TestOverviewNamesEverySubcommand(t *testing.T) {
	named := map[string]bool{"version": true}
	for _, line := range strings.Split(usageOverview, "\n") {
		rest, ok := strings.CutPrefix(line, "  ")
		if !ok || strings.HasPrefix(rest, "iormeshctl") {
			continue
		}
		names, _, _ := strings.Cut(rest, "  ")
		for _, n := range strings.Split(names, ", ") {
			named[n] = true
			if commands[n] == nil && n != "version" {
				t.Errorf("the overview names %q, which is no subcommand", n)
			}
		}
	}
	for name := range commands {
		if !named[name] && name != checkCommand {
			t.Errorf("the overview does not name %s", name)
		}
	}
}

// flagsOf runs `inv -h` and returns the flag names its help lists.
func flagsOf(t *testing.T, inv []string) []string {
	t.Helper()
	e, _, stderr, _ := testEnv(t)
	run(append(append([]string{}, inv...), "-h"), e)
	var names []string
	for _, line := range strings.Split(stderr.String(), "\n") {
		rest, ok := strings.CutPrefix(line, "  -")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, " ")
		name, _, _ = strings.Cut(name, "\t")
		names = append(names, name)
	}
	return names
}

// TestUsageNamesEverySubcommandAndFlag keeps the usage text from
// drifting (task vh4): every registered subcommand, services verb and
// show view has an entry, and the entry names every flag the
// subcommand's flag set registers. [K8S] stands for -context and
// -namespace, as the usage text explains.
func TestUsageNamesEverySubcommandAndFlag(t *testing.T) {
	for name := range commands {
		if name == checkCommand {
			continue // build's child, not for operators
		}
		verbs := []string{""}
		switch name {
		case "services":
			verbs = nil
			for v := range servicesVerbs {
				verbs = append(verbs, v)
			}
		case "routes":
			verbs = []string{"discover"}
		case "show":
			verbs = showViews
		}
		for _, verb := range verbs {
			checkUsageEntry(t, strings.Join(synopsis(name, verb), "\n"), name, verb)
		}
	}
}

// namesWord reports whether text holds word whole: not inside a longer
// name, so -type is not satisfied by -selinux-type, nor a view thread
// by threads.
func namesWord(text, word string) bool {
	return regexp.MustCompile(`(^|[^A-Za-z0-9-])` + regexp.QuoteMeta(word) + `($|[^A-Za-z0-9-])`).
		MatchString(text)
}

// checkUsageEntry holds one usage entry to `name verb -h`: the entry
// exists, names show's view, and names every flag the help lists —
// at least one, so a help the parser stopped producing cannot pass
// for a subcommand without flags (every iormeshctl subcommand has
// some).
func checkUsageEntry(t *testing.T, entry, name, verb string) {
	t.Helper()
	if entry == "" {
		t.Errorf("usage has no entry for %s %s", name, verb)
		return
	}
	if name == "show" && !namesWord(entry, verb) {
		t.Errorf("show's usage does not name the view %s:\n%s", verb, entry)
	}
	inv := []string{name}
	if verb != "" {
		inv = append(inv, verb)
	}
	flags := flagsOf(t, inv)
	if len(flags) == 0 {
		t.Errorf("%s %s -h listed no flags", name, verb)
	}
	for _, f := range flags {
		if (f == "context" || f == "namespace") && strings.Contains(entry, "[K8S]") {
			continue
		}
		if !namesWord(entry, "-"+f) {
			t.Errorf("usage of %s %s does not name -%s:\n%s", name, verb, f, entry)
		}
	}
}
