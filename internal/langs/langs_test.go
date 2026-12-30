package langs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// goNames are the C names of the constants whose Go name does not follow
// from it.
var goNames = map[string]string{
	"L_EXE_CODE": "wExeCode", "L_EXE_DEBUG": "wExeDebug", "L_LIB_DYN": "wLibDyn", "L_CFRAME": "wCFrame",
	"L_C_FRAME": "wCFrameCur", "L_I_THREADS": "wIThreads", "L_T_ID": "wTID", "L_INSNS_INFO": "wInsnsInfo",
	"L_STR_ASCII": "wStrASCII", "L_CO_NAME": "wCOName", "L_CFP_SIZE": "wCFPSize", "KIND_FRAMEPTR": "KindFramePtr",
}

// goName turns L_CO_TABLE into wCOTable, INSTR_UNITS into instrUnits and
// KIND_BASH into KindBash.
func goName(c string) string {
	if name, ok := goNames[c]; ok {
		return name
	}
	head, rest, _ := strings.Cut(c, "_")
	name := map[string]string{"L": "w", "INSTR": "instr", "KIND": "Kind"}[head]
	for _, part := range strings.Split(rest, "_") {
		if part == "CO" {
			name += part
			continue
		}
		name += part[:1] + strings.ToLower(part[1:])
	}
	return name
}

// TestWordsMatchC: every index, kind and instruction mode of codestack.c is
// the constant of the same meaning here, with the same value.
func TestWordsMatchC(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "words.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && len(spec.Values) == 1 {
			if lit, ok := spec.Values[0].(*ast.BasicLit); ok {
				values[spec.Names[0].Name] = lit.Value
			}
		}
		return true
	})
	src, err := os.ReadFile("../c/codestack.c")
	if err != nil {
		t.Fatal(err)
	}
	defines := regexp.MustCompile(`(?m)^#define IORMESH_((?:L|KIND|INSTR)_\w+) (\d+)$`).FindAllStringSubmatch(string(src), -1)
	if len(defines) < 30 {
		t.Fatalf("%d constants found in codestack.c", len(defines))
	}
	for _, d := range defines {
		if got, ok := values[goName(d[1])]; !ok || got != d[2] {
			t.Errorf("IORMESH_%s is %s, %s is %q", d[1], d[2], goName(d[1]), got)
		}
	}
}

// TestDescribeThisHost describes the interpreters this host has, and a Go
// program, the test itself. Which offsets are right only a trace can tell
// (integrationtests' TestCodeStacks).
func TestDescribeThisHost(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pattern, lang string
		kind          uint64
	}{
		{self, Go, KindFramePtr},
		{"/bin/bash", Bash, KindBash},
		{"/usr/bin/python3.*[0-9]", Python, KindPython},
		{"/usr/bin/ls", C, KindCopy},
	} {
		paths, _ := filepath.Glob(c.pattern)
		if len(paths) == 0 {
			t.Logf("no %s here", c.pattern)
		}
		for _, p := range paths {
			info := describe(t, p)
			want := c.kind
			if c.lang == Python {
				minor, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(p), "python3."))
				if err == nil && (minor < 9 || minor > 14) {
					want = KindCopy
					if info.Minor != minor || !strings.Contains(info.Note, "is not supported") {
						t.Errorf("%s: want an unsupported version diagnostic, got %+v", p, info)
					}
				}
			}
			if info.Lang != c.lang || info.Words[wKind] != want {
				t.Errorf("%s: %s kind %d (%s), want %s kind %d", p, info.Lang, info.Words[wKind], info.Note, c.lang, want)
			}
		}
	}
}

func describe(t *testing.T, path string) Info {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := OpenRegular(real)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	info, err := Describe(f, real, Finder("/", real))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return info
}

// TestDescribeRefusesGarbage: the files are the traced process's.
func TestDescribeRefusesGarbage(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"", "#!/bin/sh\n", string(data[:64]), string(data[:4096])} {
		if info, err := Describe(strings.NewReader(b), "x", Finder("/nonexistent", "/x")); err == nil && info.Words[wKind] != KindCopy {
			t.Errorf("%d bytes described as %+v", len(b), info)
		}
	}
	if _, err := OpenRegular("/dev/null"); err == nil {
		t.Error("OpenRegular opened a device")
	}
}
