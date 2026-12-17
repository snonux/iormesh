package buildgate

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoSudoersFileHandling enforces decision #78: iormesh assumes sudo
// without a password and creates, changes or removes no sudoers file on
// any host. No program, script or manifest may name the files, the syntax
// checker or a rule's tag; tests may, to prove their absence.
func TestNoSudoersFileHandling(t *testing.T) {
	root := repoRoot(t)
	needle := regexp.MustCompile(`etc/sudoers|sudoers\.d|visudo|NOPASSWD`)
	checked := map[string]bool{".go": true, ".sh": true, ".py": true, ".yaml": true, ".yml": true}
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == "vendor" || name == "bin" || name == "dist" && filepath.Dir(path) == root ||
				strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !checked[filepath.Ext(path)] || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		seen++
		for i, line := range strings.Split(string(src), "\n") {
			if needle.MatchString(line) {
				t.Errorf("%s:%d handles a sudoers file (decision #78): %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Fatal("no source file checked")
	}
}
