package tui

import (
	"regexp"
	"slices"
	"strings"
)

// Colouring source code: comments, strings and keywords, by eye and not
// by grammar. It is the web UI's painter (site/assets/app.js) in Go, so
// both show a function alike; TestHighlightWords holds the two word
// lists together.

// sourceWords are the keywords of all traced languages.
var sourceWords = strings.Fields(`
and as assert async await begin break case catch chan class const continue def default
defer do done elif else elsif end ensure enum esac except extends extern false fi final
finally fn for from func function go goto if impl implements import in interface let local
loop match mod module mut namespace new nil None not null of or package pass pub public
private protected raise range rescue return self select self static struct super switch
template then this throw throws trait true True False try type typedef union unless until
use using var virtual void when where while with yield`)

// Comment, string and word, in this order: the first group that matched
// says which. In hash languages # starts a comment and single quotes hold
// a string; elsewhere they hold a character, or a Rust lifetime starts.
var (
	hashSource = regexp.MustCompile(`(^#.*|\s#.*)|("(?:[^"\\]|\\.)*"|` + "`[^`]*`" + `|'(?:[^'\\]|\\.)*')|([A-Za-z_]\w*)`)
	cSource    = regexp.MustCompile(`(//.*|/\*.*?(?:\*/|$))|("(?:[^"\\]|\\.)*"|` + "`[^`]*`" + `|'(?:[^'\\]|\\.[^']*)')|([A-Za-z_]\w*)`)
)

// painter colours the lines of a function, given in their order: a
// comment may go on over several. The text must be terminal-safe.
func (st styles) painter(lang string) func(string) string {
	hash := slices.Contains([]string{"python", "ruby", "bash"}, lang)
	re := cSource
	if hash {
		re = hashSource
	}
	inside := false // a comment over several lines
	return func(line string) string {
		var b strings.Builder
		if inside {
			end := strings.Index(line, "*/")
			if end < 0 {
				return st.comment.Render(line)
			}
			inside = false
			b.WriteString(st.comment.Render(line[:end+2]))
			line = line[end+2:]
		}
		at := 0
		for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
			text, style := line[m[0]:m[1]], st.keyword
			switch {
			case m[2] >= 0:
				style = st.comment
				inside = !hash && strings.HasPrefix(text, "/*") && (len(text) < 4 || !strings.HasSuffix(text, "*/"))
			case m[4] >= 0:
				style = st.str
			case !slices.Contains(sourceWords, text):
				continue
			}
			b.WriteString(line[at:m[0]] + style.Render(text))
			at = m[1]
		}
		return b.String() + line[at:]
	}
}
