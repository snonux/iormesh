package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/shellcomp"
	"git.buetow.org/iormesh/internal/tracepoints"
)

// Shell completion (decision #88): `iormesh completion SHELL` prints the
// script, and completions says what the script's requests are answered
// with. Neither is in sudoAllowed: a shell completing `sudo iormesh …`
// asks as its own user.

func completionCommand(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet(shellcomp.CommandName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	noDesc := shellcomp.ScriptFlags(fs)
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%w: completion needs one shell: %s", errUsage, strings.Join(shellcomp.Shells, ", "))
	}
	if err := shellcomp.Script(stdout, "iormesh", fs.Arg(0), !*noDesc); err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	return nil
}

// completions describes the command line to internal/shellcomp. It is held
// to the usage text and the flag sets by TestCompletionsCover….
func completions() shellcomp.Command {
	sub := func(name, short string, args shellcomp.Values) shellcomp.Command {
		return shellcomp.Command{Name: name, Short: short, Args: args, Values: flagValues,
			Flags: func() *flag.FlagSet { return flagSetOf(name) }}
	}
	return shellcomp.Command{Name: "iormesh", Subs: []shellcomp.Command{
		sub("run", "trace in the foreground", shellcomp.Free),
		sub("start", "trace as a systemd unit", shellcomp.Free),
		sub("stop", "stop a project's unit", shellcomp.Free),
		sub("status", "what each session is doing", shellcomp.Free),
		sub("identity-check", "check identity rules against application jars", shellcomp.Free),
		sub("attach", "load the Java agent into a running JVM", shellcomp.Free),
		sub("normalize", "check a trace against a golden, or write it normalized", shellcomp.Dirs),
		sub("ready", "stream or remove a project's published segments", shellcomp.Free),
		sub("upgrade", "install a signed build", shellcomp.Files),
		sub("uninstall", "stop every unit and remove the tracer", shellcomp.Free),
		shellcomp.ScriptCommand(),
		{Name: "version", Short: "print this iormesh's version"},
		{Name: "help", Short: "print the usage"},
	}}
}

// flagSetOf is the flag set the subcommand parses with. The -h is a second
// lock: one that did not end at parseArgs would print its help, not run.
func flagSetOf(name string) *flag.FlagSet {
	var p shellcomp.Probe
	_, _ = dispatch([]string{name, "-h"}, io.Discard, &p)
	return p.Flags()
}

// flagValues says what the value of each flag may be, by its name, which
// means the same to every subcommand.
var flagValues = map[string]shellcomp.Values{
	"project":        shellcomp.Words(tracedProjects),
	"trace-dir":      shellcomp.Dirs,
	"out":            shellcomp.Dirs,
	"spool":          shellcomp.Dirs,
	"tmp":            shellcomp.Dirs,
	"agent":          shellcomp.Files,
	"identity-rules": shellcomp.Files, "rules": shellcomp.Files, "classpath": shellcomp.Files,
	"check": shellcomp.Files,
	"ready": shellcomp.Files,

	"cpuprofile":        shellcomp.Files,
	"trace-families":    shellcomp.ListOf(optInFamilies()...),
	"no-trace-families": shellcomp.OneOf(string(tracepoints.FamilyFile)),
	"sample":            shellcomp.OneOf("auto", "off"),
	"sample-always":     shellcomp.ListOf("errors", "slow=", "port=", "none"),
	"sample-never":      shellcomp.ListOf("port="),

	"bracket":           shellcomp.Free,
	"cpu-quota":         shellcomp.Free,
	"disk-limit":        shellcomp.Free,
	"disk-max-bytes":    shellcomp.Free,
	"disk-min-free":     shellcomp.Free,
	"duration":          shellcomp.Free,
	"follow-local-hops": shellcomp.Free,
	"follow-local-max":  shellcomp.Free,
	"host-id":           shellcomp.Free,
	"listen-grace":      shellcomp.Free,
	"listen-port":       shellcomp.Free,
	"memory-max":        shellcomp.Free,
	"pattern":           shellcomp.Free,
	"pid":               shellcomp.Free,
	"ready-owner":       shellcomp.Free,
	"sample-budget":     shellcomp.Free,
	"timeout":           shellcomp.Free,
	"wait":              shellcomp.Free,
}

// optInFamilies is what -trace-families takes: the families a run does
// not trace by default, and all.
func optInFamilies() []string {
	defaults := map[tracepoints.TraceFamily]bool{}
	for _, f := range tracepoints.DefaultFamilies() {
		defaults[f] = true
	}
	var out []string
	for _, f := range tracepoints.AllFamilies() {
		if !defaults[f] {
			out = append(out, string(f))
		}
	}
	return append(out, "all")
}

// tracedProjects are the projects with a directory in the trace dir, none
// when this user may not read it.
func tracedProjects(l shellcomp.Line) []string {
	dir := l.Flag("trace-dir")
	if dir == "" {
		dir = home.TraceDir()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, en := range entries {
		if en.IsDir() && project.Valid(en.Name()) {
			out = append(out, en.Name())
		}
	}
	return out
}
