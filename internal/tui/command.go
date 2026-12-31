package tui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// The control center's commands (decision #89): each one is an iormeshctl
// subcommand described as a form, so a person fills in fields where the
// shell takes flags. The table itself is internal/ctl's (forms.go), which
// owns the subcommands and holds the table to every flag they have; this
// file turns a form's values into a command line and back.

// Kind is how a field is filled in.
type Kind int

// The kinds of field.
const (
	// Text is one value.
	Text Kind = iota
	// Bool is a switch.
	Bool
	// Choice is one of Field.Choices.
	Choice
	// Words is several values, separated by spaces (quoted as a shell
	// would): a repeated flag, or several arguments.
	Words
	// Secret is text that is never shown and never part of a command
	// line: it reaches the command through Backend.Run's password.
	Secret
)

// Source is what the control center can list for a field to pick from.
type Source int

// The sources.
const (
	SourceNone Source = iota
	// SourceTargets is the registered hosts and pod entries.
	SourceTargets
	// SourceProjects is the registered projects.
	SourceProjects
)

// Field is one input of a command's form.
type Field struct {
	// Flag is the flag's name; "" is an argument, in the fields' order.
	Flag string
	// Label and Help say what to fill in, for a person who does not know
	// the flag; Default what leaving it empty means.
	Label, Help, Default string
	Kind                 Kind
	Choices              []string
	Source               Source
	Required             bool
	// DefaultOn marks a Bool whose flag needs an explicit false to disable.
	DefaultOn bool
	// Advanced fields are folded under "more options".
	Advanced bool
	// First puts an argument before the flags (show's view).
	First bool
}

// key names the field in Values: its flag, or its label for an argument.
func (f Field) key() string {
	if f.Flag != "" {
		return f.Flag
	}
	return f.Label
}

// Command is one subcommand.
type Command struct {
	// Name is the subcommand, with its verb ("services", "name").
	Name []string
	// Group is the menu's heading, Title its line, Help what it does.
	Group, Title, Help string
	Fields             []Field
	// Confirm is the question asked before it runs, "" for none; with an
	// Apply flag it is asked only when that is set.
	Confirm string
	// Apply is the flag that makes a command do what it otherwise only
	// lists: the output screen offers it once the list is there.
	Apply string
	// Build marks a command that writes a build, which is opened after.
	Build bool
	// Hosts marks a command that changes what the hosts screen shows.
	Hosts bool
	// Opens marks the subcommand that chooses the build the explorer
	// shows: it is loaded in place, not run.
	Opens bool
}

// Values are a form's inputs by field key. A Bool is empty at its
// default, "true" or "false" for an override. Words are kept as typed.
type Values map[string]string

func (v Values) enabled(f Field) bool {
	s := v[f.key()]
	return s == "true" || s == "" && f.DefaultOn
}

func (v Values) setBool(f Field, on bool) {
	if on == f.DefaultOn {
		delete(v, f.key())
	} else {
		v[f.key()] = strconv.FormatBool(on)
	}
}

// field returns the field with key k.
func (c *Command) field(k string) (Field, bool) {
	i := slices.IndexFunc(c.Fields, func(f Field) bool { return f.key() == k })
	if i < 0 {
		return Field{}, false
	}
	return c.Fields[i], true
}

// Args is the command line v stands for, without the program's name.
// Flags come before the arguments, as Go's flag package wants them.
func (c *Command) Args(v Values) ([]string, error) {
	args := slices.Clone(c.Name)
	var last []string
	for _, f := range c.Fields {
		words, err := f.words(v[f.key()])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Label, err)
		}
		if f.Required && len(words) == 0 {
			return nil, fmt.Errorf("%s is needed", f.Label)
		}
		switch {
		case f.Kind == Secret:
		case f.Flag == "" && f.First:
			args = slices.Insert(args, len(c.Name)+firstArgs(args[len(c.Name):]), words...)
		case f.Flag == "":
			last = append(last, words...)
		case f.Kind == Bool:
			if v.enabled(f) != f.DefaultOn {
				arg := "-" + f.Flag
				if f.DefaultOn {
					arg += "=false"
				}
				args = append(args, arg)
			}
		default:
			for _, w := range words {
				if strings.HasPrefix(w, "-") {
					args = append(args, "-"+f.Flag+"="+w)
					continue
				}
				args = append(args, "-"+f.Flag, w)
			}
		}
	}
	return append(args, last...), nil
}

// firstArgs counts the arguments before the first flag.
func firstArgs(args []string) int {
	if i := slices.IndexFunc(args, func(a string) bool { return strings.HasPrefix(a, "-") }); i >= 0 {
		return i
	}
	return len(args)
}

// words are the values s holds: none for an empty one, several for Words.
func (f Field) words(s string) ([]string, error) {
	if f.Kind == Words {
		return splitWords(s)
	}
	if f.Kind != Secret {
		s = strings.TrimSpace(s)
	}
	if s == "" {
		return nil, nil
	}
	return []string{s}, nil
}

// Parse is Args' inverse, for a command line that was typed: the values a
// form would show for args, which follow the command's name. It fails for
// what the form has no field for.
func (c *Command) Parse(args []string) (Values, error) {
	v := Values{}
	var rest []string
	first := firstArgs(args)
	rest, args = append(rest, args[:first]...), args[first:]
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		if a == "--" || !strings.HasPrefix(a, "-") || a == "-" {
			if a != "--" {
				rest = append(rest, a)
			}
			rest = append(rest, args...) // flags end at the first argument
			break
		}
		name, val, has := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		f, ok := c.field(name)
		if !ok || f.Flag == "" {
			return nil, fmt.Errorf("%s has no flag -%s", strings.Join(c.Name, " "), name)
		}
		if f.Kind == Bool {
			if !has {
				val = "true"
			}
			on, err := strconv.ParseBool(val)
			if err != nil {
				return nil, fmt.Errorf("-%s needs a boolean value", name)
			}
			v.setBool(f, on)
			continue
		}
		if !has {
			if len(args) == 0 {
				return nil, fmt.Errorf("-%s needs a value", name)
			}
			val, args = args[0], args[1:]
		}
		v.add(f, val)
	}
	return v, c.parseArguments(v, rest)
}

// parseArguments spreads the arguments over the fields without a flag.
func (c *Command) parseArguments(v Values, rest []string) error {
	for _, f := range c.Fields {
		if f.Flag != "" || f.Kind == Secret || len(rest) == 0 {
			continue
		}
		if f.Kind != Words {
			v.add(f, rest[0])
			rest = rest[1:]
			continue
		}
		for _, w := range rest {
			v.add(f, w)
		}
		rest = nil
	}
	if len(rest) > 0 {
		return fmt.Errorf("%s takes no argument %s", strings.Join(c.Name, " "), rest[0])
	}
	return nil
}

// add sets f's value, or adds one to a Words field.
func (v Values) add(f Field, val string) {
	if f.Kind != Words {
		v[f.key()] = val
		return
	}
	v[f.key()] = strings.TrimSpace(v[f.key()] + " " + viewmodel.ShellWord(val))
}

// confirms is the question to ask before c runs with v, "" for none.
func (c *Command) confirms(v Values) string {
	if c.Apply != "" && v[c.Apply] == "" {
		return ""
	}
	return c.Confirm
}

// Preview quotes a controller invocation for display or copying.
func Preview(args []string) string { return commandLine(args) }

// commandLine is args as one would type them in a shell.
func commandLine(args []string) string {
	out := []string{"iormeshctl"}
	for _, a := range args {
		out = append(out, viewmodel.ShellWord(a))
	}
	return strings.Join(out, " ")
}

// errQuote is a quote that never ends.
var errQuote = errors.New("a quote is not closed")

// splitWords splits s as a shell does, without expanding anything:
// blanks separate, '…' and "…" keep them, a backslash the next character.
func splitWords(s string) ([]string, error) {
	var out []string
	var w strings.Builder
	in, quote, esc := false, rune(0), false
	for _, r := range s {
		switch {
		case esc:
			w.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			in, esc = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				w.WriteRune(r)
			}
		case r == '\'' || r == '"':
			in, quote = true, r
		case unicode.IsSpace(r):
			if in {
				out = append(out, w.String())
				w.Reset()
			}
			in = false
		default:
			in = true
			w.WriteRune(r)
		}
	}
	if quote != 0 || esc {
		return nil, errQuote
	}
	if in {
		out = append(out, w.String())
	}
	return out, nil
}
