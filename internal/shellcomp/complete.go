package shellcomp

import (
	"flag"
	"strings"

	"github.com/spf13/cobra"
)

// nothing is the directive that keeps a shell from offering file names
// where none belong.
const nothing = cobra.ShellCompDirectiveNoFileComp

// complete returns what word, the one under the cursor, may become after
// args, reading args as the flag package will.
func (c Command) complete(args []string, word string) ([]string, cobra.ShellCompDirective) {
	for len(args) > 0 {
		sub, ok := c.sub(args[0])
		if !ok {
			break
		}
		c, args = sub, args[1:]
	}
	isFlag := strings.HasPrefix(word, "-")
	if len(c.Subs) > 0 && !isFlag {
		if len(args) == 0 {
			return matching(c.subNames(), word), nothing
		}
		if !strings.HasPrefix(args[0], "-") {
			return nil, nothing // a subcommand there is none of
		}
	}
	fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
	if c.Flags != nil {
		if own := c.Flags(); own != nil {
			fs = own
		}
	}
	line, open, pending := c.read(fs, args)
	switch {
	case pending != nil:
		return c.value(pending, line, word)
	case open && isFlag:
		if name, value, ok := strings.Cut(strings.TrimLeft(word, "-"), "="); ok {
			if f := fs.Lookup(name); f != nil {
				return c.value(f, line, value)
			}
			return nil, nothing
		}
		return flagNames(fs, line, word), nothing
	}
	return c.Args.complete(line, word)
}

// read walks the arguments as flag.FlagSet.Parse does. open reports that
// the next word may still be a flag; pending is the flag whose value the
// next word is.
func (c Command) read(fs *flag.FlagSet, args []string) (line Line, open bool, pending *flag.Flag) {
	line.flags = map[string]string{}
	for range c.Lead {
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			line.Args, args = append(line.Args, args[0]), args[1:]
		}
	}
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			line.Args = append(line.Args, args[1:]...)
			return line, false, nil
		}
		if len(arg) < 2 || arg[0] != '-' {
			line.Args = append(line.Args, args...)
			return line, false, nil
		}
		args = args[1:]
		name, value, given := strings.Cut(strings.TrimPrefix(arg[1:], "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			continue // -h, or a mistake the command will name
		}
		if !given && !isBool(f) {
			if len(args) == 0 {
				return line, true, f
			}
			value, args = args[0], args[1:]
		}
		line.flags[name] = value
	}
	return line, true, nil
}

func (c Command) sub(name string) (Command, bool) {
	for _, s := range c.Subs {
		if s.Name == name {
			return s, true
		}
	}
	return Command{}, false
}

func (c Command) subNames() []string {
	out := make([]string, len(c.Subs))
	for i, s := range c.Subs {
		out[i] = described(s.Name, s.Short)
	}
	return out
}

// value completes the value of the flag f.
func (c Command) value(f *flag.Flag, line Line, word string) ([]string, cobra.ShellCompDirective) {
	if isBool(f) {
		return matching([]string{"true", "false"}, word), nothing
	}
	return c.Values[f.Name].complete(line, word)
}

func (v Values) complete(line Line, word string) ([]string, cobra.ShellCompDirective) {
	switch {
	case v.files:
		return nil, cobra.ShellCompDirectiveDefault
	case v.dirs:
		return nil, cobra.ShellCompDirectiveFilterDirs
	case v.words == nil:
		return nil, nothing
	case !v.list:
		return matching(v.words(line), word), nothing
	}
	// A list: complete its last element, without the ones it has.
	before := word[:strings.LastIndex(word, ",")+1]
	var rest []string
	for _, w := range v.words(line) {
		if !strings.Contains(","+before, ","+w+",") {
			rest = append(rest, before+w)
		}
	}
	return matching(rest, word), nothing | cobra.ShellCompDirectiveNoSpace
}

// flagNames are the flags of fs that word may become, with the dashes it
// was typed with, one unless it has two. A flag given already is left out
// unless it repeats, which only a flag.Value of our own can.
func flagNames(fs *flag.FlagSet, line Line, word string) []string {
	dash := "-"
	if strings.HasPrefix(word, "--") {
		dash = "--"
	}
	var out []string
	fs.VisitAll(func(f *flag.Flag) {
		_, given := line.flags[f.Name]
		if _, single := f.Value.(flag.Getter); given && single {
			return
		}
		_, usage := flag.UnquoteUsage(f)
		out = append(out, described(dash+f.Name, usage))
	})
	return matching(append(out, described(dash+"h", "print this command's help")), word)
}

// isBool reports whether f takes no value of its own, as flag does.
func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// described is a word as cobra takes it, its description after a tab.
func described(word, desc string) string {
	if desc == "" {
		return word
	}
	return word + "\t" + desc
}

// matching is the words that start with prefix.
func matching(words []string, prefix string) []string {
	var out []string
	for _, w := range words {
		if strings.HasPrefix(w, prefix) {
			out = append(out, w)
		}
	}
	return out
}
