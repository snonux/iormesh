package ctl

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/shellcomp"
)

// Help comes in three sizes (decision #83), so a mistyped flag is not
// answered with two screens of text that scroll its message away:
//
//   - a command-line error prints the message and that subcommand's
//     synopsis (usageHint);
//   - no arguments, -h and help print the overview, every subcommand in a
//     line, by what one wants to do (usageOverview);
//   - SUBCMD -h and help SUBCMD print its synopsis and flags (parseFlags),
//     help all everything there is (usage.go).

// helpAll is the topic of the full text.
const helpAll = "all"

// usageOverview is every subcommand by task. It is held to the command
// table by TestOverviewNamesEverySubcommand.
const usageOverview = `iormeshctl traces processes on many hosts and shows how they talk.

Set up a host
  add          register a host and the processes to trace on it
  bootstrap    install the tracer on registered hosts, the first time
  deploy       upgrade the tracer and start the sessions
  list         print the registered hosts and projects
  source       say where a project's source code is on this machine
  rm           stop, collect once more, uninstall and unregister

Trace
  status       what each session is doing
  refresh      collect and build: the one to run again and again
  collect      only move the finished segments here
  build        only merge what is here into the mesh
  ensure       restart sessions that ended, and collect (for a timer)

Look at the mesh
  show         as text: services, edges, sequences, threads, code, health
  tui          explore in the terminal, add -web to share the live UI
  open         explore the saved site in the browser
  live         check hosts, collect and rebuild every minute in the browser
  query        cut single events out of the trace, as NDJSON

Grow and tidy it
  expand       find (-apply: enroll) the hosts traced ones talk to
  services     list the services and name them
  routes       read a cluster's Ingress and Service routes
  prune        delete old segments from the store

Your shell
  completion   print the TAB completion of bash, zsh, fish or powershell

Release files
  keygen, sign, verify   make a key, sign the builds, check them
  version                print this iormeshctl's version

A first run, with the signed builds in ./dist:
  iormeshctl add -project shop -pattern '*orders*' app1
  iormeshctl bootstrap -apply app1
  iormeshctl deploy app1
  iormeshctl refresh && iormeshctl show

iormeshctl help SUBCMD prints its flags, iormeshctl help all everything.
`

// help answers -h and help [SUBCMD|all] on stdout.
func help(args []string, e env) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(e.stdout, usageOverview)
		return exitOK
	}
	if args[0] == helpAll {
		usage(e.stdout)
		return exitOK
	}
	// Asked for, so it is output, not a complaint.
	e.stderr = e.stdout
	return run(append(slices.Clone(args), "-h"), e)
}

// parseFlags parses args into fs, the flag set newFlagSet made with the
// command's stderr. For -h it prints the subcommand's synopsis and flags
// there and returns flag.ErrHelp in errUsage; for a mistake it prints
// nothing, since the flag package would add every flag to its message:
// exitCodeOf says what was wrong, with the synopsis.
//
// A command that is only asked for its flags (flagSetOf in complete.go)
// ends here too, having handed them over.
func parseFlags(fs *flag.FlagSet, args []string) error {
	if shellcomp.Probed(fs) {
		return fmt.Errorf("%w: %w", errUsage, flag.ErrHelp)
	}
	stderr := fs.Output()
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	fs.SetOutput(stderr)
	if err == nil {
		return nil
	}
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintf(stderr, "Usage of %s:\n", safe(fs.Name()))
		printSynopsis(stderr, strings.Fields(fs.Name()))
		_, _ = fmt.Fprintln(stderr)
		fs.PrintDefaults()
	}
	return fmt.Errorf("%w: %w", errUsage, err)
}

// usageHint prints what a command line in error should have looked like:
// the synopsis of the subcommand args name, or where to find them all.
func usageHint(w io.Writer, args []string) {
	if len(args) == 0 || !printSynopsis(w, args) {
		_, _ = fmt.Fprintln(w, "iormeshctl -h lists the subcommands")
		return
	}
	_, _ = fmt.Fprintf(w, "iormeshctl help %s explains the flags\n", safe(args[0]))
}

// printSynopsis prints the synopsis of the subcommand args[0], or of its
// verb args[1] alone when it has one, and reports whether there is any.
func printSynopsis(w io.Writer, args []string) bool {
	verb := ""
	if len(args) > 1 {
		verb = args[1]
	}
	lines := synopsis(args[0], verb)
	if lines == nil {
		lines = synopsis(args[0], "") // not a verb, a mistyped one or a flag
	}
	for _, l := range lines {
		_, _ = fmt.Fprintln(w, safe(l))
	}
	return lines != nil
}

// synopsis is the lines usageSynopsis has for `iormeshctl name verb`:
// each entry's first line and the continuations under it. An empty verb
// is all of the subcommand's. show's views are one entry, whatever the
// verb; the default verb of services stands in brackets there.
func synopsis(name, verb string) []string {
	var out []string
	in := false
	for line := range strings.Lines(usageSynopsis) {
		line = strings.TrimSuffix(line, "\n")
		if rest, ok := strings.CutPrefix(line, "  iormeshctl "); ok {
			f := strings.Fields(rest)
			in = f[0] == name && (verb == "" || name == "show" ||
				len(f) > 1 && (f[1] == verb || f[1] == "["+verb+"]"))
		} else if !strings.HasPrefix(line, "    ") {
			in = false
		}
		if in {
			out = append(out, line)
		}
	}
	return out
}
