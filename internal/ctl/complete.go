package ctl

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/query"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/shellcomp"
)

// Shell completion (decision #88): `iormeshctl completion SHELL` prints the
// script, and completions says what the script's requests are answered
// with. A request reads files of the controller's home and contacts no
// host, so TAB is quick and safe; what it cannot read it leaves out.

func completionCommand(args []string, e env) error {
	fs := newFlagSet(shellcomp.CommandName, e.stderr)
	noDesc := shellcomp.ScriptFlags(fs)
	if err := parse(fs, args, 1, "one shell: "+strings.Join(shellcomp.Shells, ", ")); err != nil {
		return err
	}
	if !slices.Contains(shellcomp.Shells, fs.Arg(0)) {
		return fmt.Errorf("%w: completion: unknown shell %q: want %s", errUsage, fs.Arg(0),
			strings.Join(shellcomp.Shells, ", "))
	}
	return shellcomp.Script(e.stdout, "iormeshctl", fs.Arg(0), !*noDesc)
}

// verbNames describes the second words: services' verbs, show's views and
// routes' one.
var verbNames = map[string][][2]string{
	"services": {
		{"list", "the observed services, unnamed first"},
		{"edges", "who talks to whom"},
		{"name", "add a naming rule"},
		{"rules", "the naming rules with their ids"},
		{"unname", "remove a naming rule"},
	},
	"show": {
		{"summary", "the mesh in a few lines (default)"},
		{"services", "the services and where they run"},
		{"edges", "who talks to whom"},
		{"health", "lost and unmatched records"},
		{"conversations", "the conversations, to pick one"},
		{"sequence", "one conversation, step by step"},
		{"thread", "what one thread did"},
		{"processes", "the traced processes"},
		{"code", "the calls behind the I/O, and a function's source"},
		{"report", "the summary and the run's rollup"},
	},
	"routes": {{"discover", "read a cluster's routes with kubectl"}},
}

// completions describes the command line to internal/shellcomp. It is held
// to the command table and the flag sets by TestCompletionsCover….
func completions(e env) shellcomp.Command {
	values, args := flagValues(e), argValues(e)
	root := shellcomp.Command{Name: "iormeshctl"}
	help := shellcomp.Command{Name: "help", Short: "explain a subcommand"}
	for _, s := range overviewNames() {
		c := shellcomp.Command{Name: s[0], Short: s[1]}
		topic := c
		if commands[c.Name] != nil {
			c.Values, c.Args = values, args[c.Name]
			c.Flags = func() *flag.FlagSet { return flagSetOf(e, c.Name) }
		}
		for _, v := range verbNames[c.Name] {
			sub := shellcomp.Command{Name: v[0], Short: v[1], Values: values,
				Flags: func() *flag.FlagSet { return flagSetOf(e, c.Name, v[0]) }}
			if c.Name == "show" && (v[0] == "sequence" || v[0] == "thread" || v[0] == "code") {
				sub.Lead = 1 // the conversation's or the thread's id, or a function
			}
			c.Subs = append(c.Subs, sub)
			topic.Subs = append(topic.Subs, shellcomp.Command{Name: v[0], Short: v[1]})
		}
		root.Subs = append(root.Subs, c)
		help.Subs = append(help.Subs, topic)
	}
	help.Subs = append(help.Subs, shellcomp.Command{Name: helpAll, Short: "everything there is"})
	root.Subs = append(root.Subs, help)
	return root
}

// overviewNames is each subcommand the overview names, with its line.
func overviewNames() [][2]string {
	var out [][2]string
	for line := range strings.Lines(usageOverview) {
		rest, ok := strings.CutPrefix(line, "  ")
		names, what, two := strings.Cut(rest, "  ")
		if !ok || !two {
			continue
		}
		for _, n := range strings.Split(names, ", ") {
			out = append(out, [2]string{n, strings.TrimSpace(what)})
		}
	}
	return out
}

// flagSetOf is the flag set the subcommand (and its verb) parses with. The
// -h is a second lock: one that did not end at parseFlags would print its
// help, not run.
func flagSetOf(e env, words ...string) *flag.FlagSet {
	var p shellcomp.Probe
	e.stdout, e.stderr = io.Discard, &p
	_ = commands[words[0]](append(slices.Clone(words[1:]), "-h"), e)
	return p.Flags()
}

// argValues says what the positional arguments of a subcommand may be;
// one not here takes none, or text only the operator knows.
func argValues(e env) map[string]shellcomp.Values {
	targets := shellcomp.Words(func(l shellcomp.Line) []string { return registered(e, l, true) })
	one := func(pods bool) shellcomp.Values {
		return shellcomp.Words(func(l shellcomp.Line) []string {
			if len(l.Args) > 0 {
				return nil
			}
			return registered(e, l, pods)
		})
	}
	return map[string]shellcomp.Values{
		"add":       one(false), // a registered host takes another project
		"rm":        one(true),
		"bootstrap": shellcomp.Words(func(l shellcomp.Line) []string { return registered(e, l, false) }),
		"collect":   targets,
		"deploy":    targets,
		"ensure":    targets,
		"refresh":   targets,
		"status":    targets,
		"verify":    shellcomp.Files,
		"source":    shellcomp.Dirs,
		"sign":      shellcomp.Dirs,

		shellcomp.CommandName: shellcomp.ScriptCommand().Args,
	}
}

// flagValues says what the value of each flag may be, by its name, which
// means the same to every subcommand.
func flagValues(e env) map[string]shellcomp.Values {
	return map[string]shellcomp.Values{
		"project":        shellcomp.Words(func(l shellcomp.Line) []string { return projectNames(e, l) }),
		"context":        shellcomp.Words(func(l shellcomp.Line) []string { return lineRegistry(e, l).Contexts() }),
		"cluster":        shellcomp.Words(func(l shellcomp.Line) []string { return clusterNames(lineRegistry(e, l)) }),
		"arch":           shellcomp.OneOf("amd64", "arm64"),
		"identity-rules": shellcomp.Files,
		"auth-type":      shellcomp.Free,
		"auth-outcome":   shellcomp.OneOf("claimed", "verified", "rejected", "failed", "none", "unknown", "sent"),
		"event":          shellcomp.OneOf(schema.Kinds()...),
		"errno":          shellcomp.OneOf(query.ErrnoNames()...),
		"builds":         shellcomp.Dirs,
		"dist":           shellcomp.Dirs,
		"store":          shellcomp.Dirs,
		"db":             shellcomp.Files,
		"key":            shellcomp.Files,
		"pub":            shellcomp.Files,
		"registry":       shellcomp.Files,
		"routes":         shellcomp.Files,

		"app":             shellcomp.Free,
		"at-once":         shellcomp.Free,
		"attach-timeout":  shellcomp.Free,
		"conn":            shellcomp.Free,
		"file":            shellcomp.Free, // a path on the traced host
		"from":            shellcomp.Free,
		"home":            shellcomp.Free, // a path on the traced host
		"hops":            shellcomp.Free,
		"host":            shellcomp.Free,
		"image":           shellcomp.Free,
		"ingress-service": shellcomp.Free,
		"last":            shellcomp.Free,
		"listen-port":     shellcomp.Free,
		"max-bytes":       shellcomp.Free,
		"method":          shellcomp.Free,
		"namespace":       shellcomp.Free,
		"older-than":      shellcomp.Free,
		"otel-trace":      shellcomp.Free,
		"pattern":         shellcomp.Free,
		"pid":             shellcomp.Free,
		"port":            shellcomp.Free,
		"ref":             shellcomp.Free,
		"selinux-level":   shellcomp.Free,
		"selinux-type":    shellcomp.Free,
		"thread":          shellcomp.Free,
		"to":              shellcomp.Free,
		"version":         shellcomp.Free,
	}
}

// lineRegistry is the registry the line names, or the default one; empty
// when it cannot be read, which the command itself will report.
func lineRegistry(e env, l shellcomp.Line) *federate.Registry {
	r, err := loadRegistry(l.Flag("registry"), e)
	if err != nil {
		return &federate.Registry{}
	}
	return &r
}

// registered are the hosts, and with pods the pod entries, of the line's
// registry that the line does not name yet.
func registered(e env, l shellcomp.Line, pods bool) []string {
	r := lineRegistry(e, l)
	var out []string
	for _, s := range r.Servers {
		out = append(out, s.Host)
	}
	if pods {
		for _, p := range r.Pods {
			out = append(out, r.PodRef(p))
		}
	}
	return slices.DeleteFunc(out, func(t string) bool { return slices.Contains(l.Args, t) })
}

// projectNames are the projects of the line's registry and those with
// traces in its store: a project outlives its registration there.
func projectNames(e env, l shellcomp.Line) []string {
	r := lineRegistry(e, l)
	var out []string
	for _, s := range r.Servers {
		for _, p := range s.Projects {
			out = append(out, p.Name)
		}
	}
	for _, pod := range r.Pods {
		for _, p := range r.PodProjects(pod) {
			out = append(out, p.Name)
		}
	}
	store := l.Flag("store")
	if store == "" {
		store, _ = e.traces() // "" reads nothing below
	}
	stored, _ := realSubdirs(store, project.Valid)
	out = append(out, stored...)
	slices.Sort(out)
	return slices.Compact(out)
}

func clusterNames(r *federate.Registry) []string {
	if r.K8s == nil {
		return nil
	}
	var out []string
	for _, c := range r.K8s.Clusters {
		out = append(out, c.Name)
	}
	return out
}
