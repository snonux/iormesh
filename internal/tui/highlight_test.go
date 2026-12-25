package tui

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// tagged paints lines with <c>, <s> and <k> in place of colours.
func tagged(lang string, lines ...string) string {
	tag := func(n string) lipgloss.Style {
		return lipgloss.NewStyle().Transform(func(s string) string { return "<" + n + ">" + s + "</" + n + ">" })
	}
	paint := styles{comment: tag("c"), str: tag("s"), keyword: tag("k")}.painter(lang)
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, paint(l))
	}
	return strings.Join(out, "\n")
}

func TestHighlight(t *testing.T) {
	for _, c := range []struct {
		name, lang string
		lines      []string
		want       string
	}{
		{"go", "go", []string{`return f("a // b", x) // done`}, `<k>return</k> f(<s>"a // b"</s>, x) <c>// done</c>`},
		{"go raw string", "go", []string{"x := `a \"b`"}, "x := <s>`a \"b`</s>"},
		{"escaped quote", "java", []string{`s = "a\"b" + c;`}, `s = <s>"a\"b"</s> + c;`},
		{"part of a word", "java", []string{"format = iffy;"}, "format = iffy;"},
		{"comment over lines", "c", []string{"a /* one", "if two", "x */ if (b) /* c */ d"},
			"a <c>/* one</c>\n<c>if two</c>\n<c>x */</c> <k>if</k> (b) <c>/* c */</c> d"},
		{"comment opened by /*/", "c", []string{"/*/", "if */ if"}, "<c>/*/</c>\n<c>if */</c> <k>if</k>"},
		{"rust lifetime", "rust", []string{"fn a<'a>(x: &'a str, c: char) { '\\n' }"}, "<k>fn</k> a<'a>(x: &'a str, c: char) { <s>'\\n'</s> }"},
		{"python", "python", []string{"def f(): # if", "  return 'a#b'"}, "<k>def</k> f():<c> # if</c>\n  <k>return</k> <s>'a#b'</s>"},
		{"bash", "bash", []string{"# all", `if [ $# -gt 0 ]; then echo "$x"; fi`}, "<c># all</c>\n<k>if</k> [ $# -gt 0 ]; <k>then</k> echo <s>\"$x\"</s>; <k>fi</k>"},
		{"no // in python", "python", []string{"a = b // c /* d", "e"}, "a = b // c /* d\ne"},
		{"empty", "go", []string{"", "/*", "", "*/"}, "\n<c>/*</c>\n<c></c>\n<c>*/</c>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tagged(c.lang, c.lines...); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// TestHighlightWords: the terminal and the web UI know the same words.
func TestHighlightWords(t *testing.T) {
	js, err := os.ReadFile("../site/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	set := regexp.MustCompile(`(?s)const WORDS = new Set\(\((.*?)\)\.split`).FindSubmatch(js)
	if set == nil {
		t.Fatal("app.js has no WORDS")
	}
	var web []string
	for _, s := range regexp.MustCompile(`'([^']*)'`).FindAllSubmatch(set[1], -1) {
		web = append(web, strings.Fields(string(s[1]))...)
	}
	if !slices.Equal(web, sourceWords) {
		t.Errorf("the web UI's words are %q, the terminal's %q", web, sourceWords)
	}
}

// TestCodeColoursWrap: a coloured text that is wrapped opens and closes
// its colour on every line, so nothing beside it is coloured, and the
// text is the one an uncoloured pane would show.
func TestCodeColoursWrap(t *testing.T) {
	for _, w := range []int{20, 33, 60} {
		vm := codeFixture()
		for i := range vm.Sources {
			for j := range vm.Sources[i].Lines {
				vm.Sources[i].Lines[j] += ` return "one two three four five six seven eight nine ten" // and a long remark on it, too`
			}
		}
		m := newCenter(t, testHosts(), &vm, 120, 40)
		do(t, m, "6", "enter", "j")
		lines, coloured := m.detailText(scrCode, w), 0
		if got, want := ansi.Strip(strings.Join(lines, "\n")), strings.Join(wrapped(ansi.Strip(m.detail(scrCode)), w), "\n"); got != want {
			t.Fatalf("width %d: the text is\n%s\nwant\n%s", w, got, want)
		}
		for _, l := range lines {
			if at := strings.LastIndex(l, "\x1b["); at >= 0 {
				coloured++
				if end := l[at:]; !strings.HasPrefix(end, "\x1b[m") && !strings.HasPrefix(end, "\x1b[0m") {
					t.Fatalf("width %d: the colour goes on after %q", w, l)
				}
			}
		}
		if coloured < 5 {
			t.Fatalf("width %d: only %d coloured lines", w, coloured)
		}
	}
}
