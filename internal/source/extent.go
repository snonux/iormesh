package source

import (
	"regexp"
	"strings"
)

// maxName is the longest function name looked for.
const maxName = 4096

// Extent is the first and last line of function q in lines, with the
// comment and the decorators above it; 0, 0 when it is not there, which
// also means that the copy may be of another version than what ran. It
// goes by how the languages are written, not by a parser: the last
// definition of the name before the line the function was at, and from
// there to the next line that is indented no deeper.
func Extent(lines []string, q Query) (from, to int) {
	from, to, _ = extent(lines, q)
	return from, to
}

// extent is Extent; whole says that the code is a file's top level, which
// every file has at every line.
func extent(lines []string, q Query) (from, to int, whole bool) {
	if q.Line == len(lines)+1 { // bash at the end of a script
		q.Line--
	}
	if q.Line > len(lines) || len(lines) == 0 {
		return 0, 0, false
	}
	// The name is a traced program's and becomes part of a pattern.
	if len(q.Function) > maxName {
		return 0, 0, false
	}
	name, whole := bareName(strings.ToValidUTF8(q.Function, "\uFFFD"), q.Lang)
	if name != "" {
		if from, to = named(lines, q, name); from > 0 {
			return from, to, false
		}
	}
	if whole { // a script's top level
		return 1, len(lines), true
	}
	return 0, 0, false
}

// named is Extent for the function defined as name.
func named(lines []string, q Query, name string) (from, to int) {
	is := definition(name, q.Lang)
	def := -1
	if q.Line <= 0 { // no line known: its first definition
		for i := range lines {
			if is(lines[i]) {
				def = i
				break
			}
		}
	}
	for i := q.Line - 1; i >= 0; i-- {
		if is(lines[i]) && (i == q.Line-1 || indent(lines[i]) <= indent(lines[q.Line-1])) {
			def = i
			break
		}
	}
	if def < 0 {
		return 0, 0
	}
	end := last(lines, def)
	if end < q.Line { // the function ended before the line: another's code
		return 0, 0
	}
	for def > 0 && leads(lines[def-1]) {
		def--
	}
	return def + 1, end
}

// last is the number of the last line of the function defined at
// lines[def].
func last(lines []string, def int) int {
	in, end := indent(lines[def]), def+1
	for i := def + 1; i < len(lines); i++ {
		s := strings.TrimSpace(lines[i])
		if s == "" || strings.HasPrefix(s, "#if") || strings.HasPrefix(s, "#e") {
			continue
		}
		if d := indent(lines[i]); d <= in {
			switch {
			case d == in && (s[0] == '}' || s == "end" || strings.HasPrefix(s, "end ")):
				return i + 1
			case d == in && strings.IndexByte("{)]", s[0]) >= 0:
			default:
				return end
			}
		}
		end = i + 1
	}
	return end
}

// indent is the width of l's leading blanks, a tab as eight.
func indent(l string) int {
	n := 0
	for _, r := range l {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 8
		default:
			return n
		}
	}
	return n
}

// leads reports whether l is a comment, an annotation or an attribute of
// what follows it.
func leads(l string) bool {
	s := strings.TrimSpace(l)
	for _, p := range []string{"//", "/*", "*", "@", "#["} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return strings.HasPrefix(s, "#") && !strings.HasPrefix(s, "#!") && !directive.MatchString(s)
}

// directive is a C preprocessor line, which looks like a script's comment.
var directive = regexp.MustCompile(`^#\s*(include|define|undef|if|else|elif|endif|pragma|error|line)`)

// closure is a compiler's name for a function without one.
var closure = regexp.MustCompile(`^(func\d+|gowrap\d+|deferwrap\d+|\d+|<locals>|<lambda>|<\w+comp>|<genexpr>|\{.*|operator\(\))$`)

// typeArgs are a Go function's type arguments, "[...]" or "[go.shape.int]".
var typeArgs = regexp.MustCompile(`\[[^\[\]]*\]`)

// bareName is the name a function is defined under in its source, without
// packages, classes and what compilers add; a closure's is that of the
// function around it. whole says that fn is the code of the file itself,
// unless the file defines a function called name.
func bareName(fn, lang string) (name string, whole bool) {
	var parts []string
	switch lang {
	case "java":
		class, m, _ := strings.Cut(fn, "#")
		if m == "<init>" {
			m = class[strings.LastIndexAny(class, ".$")+1:]
		}
		if l := strings.Split(m, "$"); l[0] == "lambda" && len(l) > 1 {
			m = l[1]
		}
		if strings.HasPrefix(m, "<") {
			return "", false
		}
		return m, false
	case "ruby":
		for _, p := range []string{"<main>", "<top", "<class:", "<module:"} {
			if strings.Contains(fn, p) {
				return "", true
			}
		}
		return fn[strings.LastIndexAny(fn, "#. ")+1:], false
	case "bash":
		return fn, fn == "main"
	case "python":
		if fn == "<module>" {
			return "", true
		}
		parts = strings.Split(fn, ".")
	case "go":
		for typeArgs.MatchString(fn) {
			fn = typeArgs.ReplaceAllString(fn, "")
		}
		parts = strings.Split(strings.TrimSuffix(fn[strings.LastIndex(fn, "/")+1:], "-fm"), ".")
		if len(parts) > 0 {
			parts = parts[1:] // the package
		}
	default:
		if i := strings.IndexByte(fn, '+'); i > 0 { // MODULE+0xOFFSET
			return "", false
		}
		for _, p := range strings.Split(fn, "::") {
			if !strings.HasPrefix(p, "{") { // foo.cold, foo.part.0
				p, _, _ = strings.Cut(p, ".")
			}
			parts = append(parts, p)
		}
	}
	for len(parts) > 0 && closure.MatchString(parts[len(parts)-1]) {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 {
		return "", false
	}
	return parts[len(parts)-1], false
}

// statement starts a line that uses a function rather than defines it.
var statement = regexp.MustCompile(`^\s*(return|if|else|while|for|switch|case|throw|new|assert|do|goto|delete|\}|//|\*|/\*|#)`)

// attribute is what C compilers and Java take about a function in
// parentheses before its name.
var attribute = regexp.MustCompile(`(__attribute__|__declspec|alignas|@\w+)\s*\((\([^()]*(\([^()]*\))?[^()]*\)|[^()])*\)`)

// definition says whether a line defines the function called name.
func definition(name, lang string) func(string) bool {
	n := regexp.QuoteMeta(name)
	var re string
	switch lang {
	case "go":
		re = `^\s*func\b(\s*\([^)]*\))?\s*` + n + `\s*[\[(]`
	case "python":
		re = `^\s*(async\s+)?def\s+` + n + `\s*[\[(]`
	case "ruby":
		re = `(^|\s)(def\s+(\w+\.)?|define_method[\s(]+:)` + n + `([^\w?!]|$)`
	case "bash":
		re = `^\s*(function\s+` + n + `([\s({]|$)|` + n + `\s*\(\s*\))`
	case "rust":
		re = `(^|\s)fn\s+` + n + `\s*[<(]`
	default: // C, C++, Java and their like: a name and a parenthesis
		m := regexp.MustCompile(`^([^=("]*[\s*&:~])?` + n + `\s*\(`)
		return func(l string) bool {
			l = attribute.ReplaceAllString(l, "")
			return m.MatchString(l) && !statement.MatchString(l) && !strings.HasSuffix(strings.TrimSpace(l), ";")
		}
	}
	return regexp.MustCompile(re).MatchString
}
