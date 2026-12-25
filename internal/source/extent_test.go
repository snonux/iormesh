package source

import (
	"os"
	"strings"
	"testing"
)

// extents are functions in the languages iormesh traces. In each source
// "<" ends the first line of the function wanted, ">" its last and "@"
// the line it was at.
var extents = []struct{ name, lang, function, text string }{
	{"go method with a comment", "go", "example.org/shop/ledger.(*Book).Append", `
package ledger
func Append() {
}

// Append adds a line. <
func (b *Book) Append(item string) error {
	if item == "" {
		return nil
	}
	return b.write(item) @
} >
func next() {}`},
	{"go closure", "go", "main.main.func1.2", `
func main() { <
	go func() {
		run() @
	}()
} >`},
	{"go generic", "go", "main.Map[...]", `
func Map[T any](xs []T) { <
	each(xs) @
} >`},
	{"go one line", "go", "main.id", `
func id() int { return 1 } <>@
func other() {}`},
	{"python nested in a class", "python", "Store.save", `
class Store:
    @retry <
    def save(self,
             path):
        with open(path) as f: @

            f.write("x") >

    def load(self):
        pass`},
	{"python local function", "python", "outer.<locals>.inner", `
def outer():
    def inner(): <
        read() @ >
    inner()`},
	{"python module", "python", "<module>", `import os <
print(1) @
os.exit() >`},
	{"ruby", "ruby", "Report#save", `
class Report
  def self.save_all
  end

  # Saves it. <
  def save
    File.write(1) @
  end >
end`},
	{"ruby block", "ruby", "block in Report#each_line?", `
  def each_line? <
    xs.each { |l| l.read } @
  end >`},
	{"bash", "bash", "copy", `
#!/bin/bash
function copy { <
    cp a b @
} >
copy`},
	{"bash without function", "bash", "main", `#!/bin/bash <
cp a b @
cp b c >`},
	{"c with an attribute", "c", "save_order.isra.0", `
int save_order(const char *path);
static __attribute__((noinline)) int save_order(const char *path) { <
#ifdef X
    int n = 1;
#endif
    return open(path); @
} >
int main(void) {
    return save_order("x");
}`},
	{"c brace on its own line", "c", "handle", `
#include <stdio.h>
static int
handle(int fd) <
{
    return read(fd); @
} >`},
	{"c++ method", "c++", "shop::Store::save", `
void Store::save(const std::string &path) <
{
    std::ofstream out(path); @
} >`},
	{"rust trait method", "rust", "<save::Store as save::Keep>::save", `
impl Keep for Store {
    #[inline(never)] <
    pub fn save(&self, path: &str) -> std::io::Result<()> {
        File::create(path)?; @
        Ok(())
    } >
}`},
	{"rust closure", "rust", "save::handle::{{closure}}", `
fn handle() { <
    xs.map(|x| {
        x.read() @
    });
} >`},
	{"java overload", "java", "com.shop.Store#save", `
class Store {
    void save() {
        save("x");
    }

    /** Saves to path. <
     * @param path where */
    @SuppressWarnings("unchecked")
    public Map<String, List<Integer>> save(String path) throws IOException {
        out.write(path); @
    } >
}`},
	{"java lambda", "java", "com.shop.Store#lambda$all$3", `
    void all() { <
        xs.forEach(x -> x.save()); @
    } >`},
	{"java constructor", "java", "com.shop.Store$Inner#<init>", `
    Inner(Path p) { <
        this.in = open(p); @
    } >`},
}

func TestExtent(t *testing.T) {
	for _, c := range extents {
		var lines []string
		from, to, at := 0, 0, 0
		for i, l := range strings.Split(strings.TrimPrefix(c.text, "\n"), "\n") {
			code := strings.TrimRight(l, "<>@ ")
			for _, m := range l[len(code):] {
				switch m {
				case '<':
					from = i + 1
				case '>':
					to = i + 1
				case '@':
					at = i + 1
				}
			}
			lines = append(lines, code)
		}
		if at == 0 || from == 0 || to == 0 {
			t.Fatalf("%s: a mark is missing", c.name)
		}
		if f, l := Extent(lines, Query{Function: c.function, Lang: c.lang, Line: at}); f != from || l != to {
			t.Errorf("%s: lines %d to %d, want %d to %d of\n%s", c.name, f, l, from, to, strings.Join(lines, "\n"))
		}
	}
}

// TestExtentRefuses: a copy of another version, where the line is in no
// such function, shows no function rather than a wrong one.
func TestExtentRefuses(t *testing.T) {
	lines := strings.Split("def load():\n    read()\n\ndef save():\n    write()\n\nprint(1)", "\n")
	for _, q := range []Query{
		{Function: "load", Lang: "python", Line: 5}, {Function: "save", Lang: "python", Line: 7},
		{Function: "gone", Lang: "python", Line: 2}, {Function: "load", Lang: "python", Line: 99},
		{Function: "app+0x4f", Lang: "c", Line: 2}, {Function: "Store#<clinit>", Lang: "java", Line: 2}, {Lang: "go", Line: 1},
	} {
		if from, to := Extent(lines, q); from != 0 || to != 0 {
			t.Errorf("%+v: %d to %d", q, from, to)
		}
	}
	if from, to := Extent(lines, Query{Function: "save", Lang: "python"}); from != 4 || to != 5 {
		t.Errorf("without a line: %d to %d", from, to)
	}
	if from, to := Extent(lines, Query{Function: "main", Lang: "bash", Line: len(lines) + 1}); from != 1 || to != len(lines) {
		t.Errorf("bash past the end: %d to %d", from, to)
	}
}

// FuzzExtent: no name and no text makes Extent fail or leave the file.
func FuzzExtent(f *testing.F) {
	for _, c := range extents {
		f.Add(c.text, c.function, c.lang, 3)
	}
	f.Add("\n", "\xea", "0", 3) // was no pattern once
	f.Add("\n", strings.Repeat("x(", 9000), "c", 1)
	if b, err := os.ReadFile("extent.go"); err == nil {
		f.Add(string(b), "source.Extent", "go", 16)
	}
	f.Fuzz(func(t *testing.T, text, function, lang string, line int) {
		lines := strings.Split(text, "\n")
		from, to := Extent(lines, Query{Function: function, Lang: lang, Line: line})
		if from < 0 || to > len(lines) || from > to || (from == 0) != (to == 0) || from > 0 && line > to+1 {
			t.Fatalf("%d to %d of %d lines, at %d", from, to, len(lines), line)
		}
	})
}
