// Package shellcomp completes the command lines of iormesh's binaries in
// bash, zsh, fish and PowerShell (decision #88).
//
// The shells' side is cobra's: its generated scripts, and the hidden
// __complete request they send the binary for each TAB. The binary's side
// is here, because cobra knows only its own flags, --name with two dashes,
// while these commands parse theirs with the flag package: -name, and no
// flag after the first positional argument. A Command describes a
// subcommand by the very flag set it parses with (Probe), so a new flag is
// completed without being listed a second time.
//
// The package is cgo-free: iormeshctl links it (internal/buildgate).
package shellcomp

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// CommandName is the subcommand that prints a shell's script.
const CommandName = "completion"

// Shells are the shells there is a script for.
var Shells = []string{"bash", "zsh", "fish", "powershell"}

// Command is what can follow a command's name.
type Command struct {
	// Name is the word typed, Short what the shell shows beside it.
	Name, Short string
	// Subs are its subcommands. A command may have flags of its own
	// beside them, as `iormeshctl services` has its default verb's.
	Subs []Command
	// Flags returns the flag set the command parses with; nil for a
	// command without flags.
	Flags func() *flag.FlagSet
	// Values says what a flag's value may be, by the flag's name.
	Values map[string]Values
	// Lead is how many positional arguments may stand before the flags
	// (show's conversation id); after any other the flags have ended.
	Lead int
	// Args is what a positional argument may be.
	Args Values
}

// Line is the part of the command line already typed.
type Line struct {
	flags map[string]string
	// Args are the positional arguments before the one being completed.
	Args []string
}

// Flag returns the value given to the flag name, "" for none.
func (l Line) Flag(name string) string { return l.flags[name] }

// Values is what a flag's value or an argument may be. The zero value,
// Free, is text only the operator knows: the shell offers nothing, not
// even file names, which would be wrong.
type Values struct {
	files, dirs, list bool
	words             func(Line) []string
}

// The values without words of their own.
var (
	Free  = Values{}
	Files = Values{files: true}
	Dirs  = Values{dirs: true}
)

// Words are the values f returns for the line typed so far, each with an
// optional description after a tab.
func Words(f func(Line) []string) Values { return Values{words: f} }

// OneOf is a fixed choice.
func OneOf(words ...string) Values {
	return Words(func(Line) []string { return words })
}

// ListOf is a comma-separated list of the words.
func ListOf(words ...string) Values {
	v := OneOf(words...)
	v.list = true
	return v
}

// Probe is a command's stderr while its flag set is asked for: a command
// that hands its flag set to Probed before parsing gives it to the probe.
type Probe struct{ flags *flag.FlagSet }

// Write discards what a probed command prints.
func (p *Probe) Write(b []byte) (int, error) { return len(b), nil }

// Flags is the flag set the command handed over, nil when it did not.
func (p *Probe) Flags() *flag.FlagSet { return p.flags }

// Probed reports whether fs belongs to a command that is only being asked
// for its flags, its output a Probe. The command must then return at once.
func Probed(fs *flag.FlagSet) bool {
	p, ok := fs.Output().(*Probe)
	if ok {
		p.flags = fs
	}
	return ok
}

// IsRequest reports whether arg is the hidden subcommand a completion
// script calls the binary with.
func IsRequest(arg string) bool {
	return arg == cobra.ShellCompRequestCmd || arg == cobra.ShellCompNoDescRequestCmd
}

// Respond answers a completion script's request, args being the binary's
// whole command line, on stdout.
func Respond(root Command, args []string, stdout io.Writer) error {
	c := shellCommand(root.Name)
	c.ValidArgsFunction = func(_ *cobra.Command, args []string, word string) ([]string, cobra.ShellCompDirective) {
		return root.complete(args, word)
	}
	c.SetArgs(args)
	c.SetOut(stdout)
	c.SetErr(io.Discard) // cobra's note on the directive, which the scripts drop
	return c.Execute()
}

// Script writes the completion script of prog for shell to w, with
// descriptions beside the words or without.
func Script(w io.Writer, prog, shell string, descriptions bool) error {
	c := shellCommand(prog)
	switch shell {
	case "bash":
		return c.GenBashCompletionV2(w, descriptions)
	case "zsh":
		if descriptions {
			return c.GenZshCompletion(w)
		}
		return c.GenZshCompletionNoDesc(w)
	case "fish":
		return c.GenFishCompletion(w, descriptions)
	case "powershell":
		if descriptions {
			return c.GenPowerShellCompletionWithDesc(w)
		}
		return c.GenPowerShellCompletion(w)
	}
	return fmt.Errorf("no completion for shell %q: want %s", shell, strings.Join(Shells, ", "))
}

// shellCommand is prog as cobra sees it: one command that leaves its whole
// command line to us.
func shellCommand(prog string) *cobra.Command {
	return &cobra.Command{Use: prog, DisableFlagParsing: true, Args: cobra.ArbitraryArgs,
		SilenceErrors: true, SilenceUsage: true, Run: func(*cobra.Command, []string) {},
		// Its own completion subcommand would answer for ours.
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true}}
}

// ScriptFlags registers the completion subcommand's flag on fs.
func ScriptFlags(fs *flag.FlagSet) (noDescriptions *bool) {
	return fs.Bool("no-descriptions", false, "complete the words alone, without a description beside each")
}

// ScriptCommand describes the completion subcommand itself.
func ScriptCommand() Command {
	return Command{Name: CommandName, Short: "print the completion script of a shell",
		Flags: func() *flag.FlagSet {
			fs := flag.NewFlagSet(CommandName, flag.ContinueOnError)
			ScriptFlags(fs)
			return fs
		},
		Args: Words(func(l Line) []string {
			if len(l.Args) > 0 {
				return nil
			}
			return Shells
		})}
}

// Tool answers the two completion subcommands for a binary that has no
// others, root being its flags, and reports whether args named one.
func Tool(root Command, args []string, stdout, stderr io.Writer) (code int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	root.Subs = append(slices.Clone(root.Subs), ScriptCommand())
	var err error
	switch {
	case IsRequest(args[0]):
		err = Respond(root, args, stdout)
	case args[0] == CommandName:
		fs := flag.NewFlagSet(root.Name+" "+CommandName, flag.ContinueOnError)
		fs.SetOutput(stderr)
		noDesc := ScriptFlags(fs)
		if fs.Parse(args[1:]) != nil {
			return 2, true // the flag package said why
		}
		if fs.NArg() != 1 {
			err = fmt.Errorf("%s needs one shell: %s", CommandName, strings.Join(Shells, ", "))
			break
		}
		err = Script(stdout, root.Name, fs.Arg(0), !*noDesc)
	default:
		return 0, false
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", root.Name, err)
		return 1, true
	}
	return 0, true
}
