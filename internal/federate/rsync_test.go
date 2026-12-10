package federate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseRsyncVersion: the version is read from the "rsync version"
// line wherever it stands (openrsync prints its own name first), with
// whatever follows the patch number; anything else is not a version.
func TestParseRsyncVersion(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want RsyncVersion
		ok   bool
	}{
		{"rsync  version 3.2.7  protocol version 31\nCopyright (C) 1996-2022", RsyncVersion{3, 2, 7}, true},
		{"rsync  version 3.2.4  protocol version 31", RsyncVersion{3, 2, 4}, true},
		{"rsync  version 3.1.3  protocol version 31", RsyncVersion{3, 1, 3}, true},
		{"rsync  version 3.4.1  protocol version 32", RsyncVersion{3, 4, 1}, true},
		{"rsync  version v3.2.3  protocol version 31", RsyncVersion{3, 2, 3}, true},
		{"rsync  version 3.5.2-ga8306e06  protocol version 33", RsyncVersion{3, 5, 2}, true},
		{"rsync  version 3.3.0pre1  protocol version 31", RsyncVersion{3, 3, 0}, true},
		{"rsync  version 2.6.9  protocol version 29", RsyncVersion{2, 6, 9}, true},
		{"openrsync: protocol version 29\nrsync version 2.6.9 compatible\n", RsyncVersion{2, 6, 9}, true},
		{"rsync version 10.0.12", RsyncVersion{10, 0, 12}, true},
		{"rsync  version 3.10.0  protocol version 33", RsyncVersion{3, 10, 0}, true},
		{"", RsyncVersion{}, false},
		{"openrsync: protocol version 29", RsyncVersion{}, false},
		{"rsync version 3.2", RsyncVersion{}, false},
		{"rsync version three", RsyncVersion{}, false},
		{"my rsync version 3.4.1", RsyncVersion{}, false},
		{"rsync version 99999999999999999999.1.1", RsyncVersion{}, false},
	} {
		got, ok := ParseRsyncVersion(tc.out)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseRsyncVersion(%q) = %v, %v; want %v, %v", tc.out, got, ok, tc.want, tc.ok)
		}
	}
}

// TestRsyncVersionLess orders by major, then minor, then patch.
func TestRsyncVersionLess(t *testing.T) {
	floor := RsyncVersion{3, 2, 4}
	for v, want := range map[RsyncVersion]bool{
		{3, 2, 3}: true, {3, 1, 9}: true, {2, 6, 9}: true, {2, 9, 9}: true,
		{3, 2, 4}: false, {3, 2, 5}: false, {3, 10, 0}: false, {3, 3, 0}: false, {4, 0, 0}: false,
	} {
		if got := v.Less(floor); got != want {
			t.Errorf("%v.Less(%v) = %v, want %v", v, floor, got, want)
		}
	}
}

// fakeRsync makes an rsync that prints out and exits with status the
// only one in PATH, and returns its path. The script uses shell
// builtins only, since PATH holds nothing else.
func fakeRsync(t *testing.T, out string, status string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "rsync")
	script := "#!/bin/sh\nprintf '%s\\n' '" + strings.ReplaceAll(out, "\n", "' '") + "'\nexit " + status + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return path
}

// TestCheckFetchRsync runs the check against a fake rsync first in
// PATH: at the floor and above it passes; below it, the error is one
// line naming the version found, the floor and guide ch. 2.
func TestCheckFetchRsync(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		found     string // "" when the version passes
	}{
		{"floor", "rsync  version 3.2.4  protocol version 31", ""},
		{"newer", "rsync  version 3.4.1  protocol version 32\nCopyright (C) 1996-2025", ""},
		{"el9 patched", "rsync  version 3.2.7  protocol version 31", ""},
		{"two digits", "rsync  version 3.10.0  protocol version 33", ""},
		{"too old", "rsync  version 3.1.3  protocol version 31", "3.1.3"},
		{"one below", "rsync  version 3.2.3  protocol version 31", "3.2.3"},
		{"macOS 2.6.9", "rsync  version 2.6.9  protocol version 29", "2.6.9"},
		{"openrsync", "openrsync: protocol version 29\nrsync version 2.6.9 compatible", "2.6.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := fakeRsync(t, tc.out, "0")
			err := CheckFetchRsync(context.Background())
			if tc.found == "" {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			if !errors.Is(err, ErrRsync) {
				t.Fatalf("err = %v, want ErrRsync", err)
			}
			for _, want := range []string{"rsync " + tc.found, path, "3.2.4", "--fsync",
				"docs/guide/02-prerequisites.md", "ch. 2"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "\n") {
				t.Errorf("error is more than one line: %q", err)
			}
		})
	}
}

// TestCheckFetchRsyncUnreadable: output without a version is not
// guessed at — the error quotes what was printed, bounded, on one line;
// an rsync that fails, or none in PATH, says that instead.
func TestCheckFetchRsyncUnreadable(t *testing.T) {
	t.Run("no version", func(t *testing.T) {
		fakeRsync(t, "\nsomersync build 7 (fast)\nsecond line", "0")
		err := CheckFetchRsync(context.Background())
		if !errors.Is(err, ErrRsync) || !strings.Contains(err.Error(), `cannot read a version from "somersync build 7 (fast)"`) ||
			!strings.Contains(err.Error(), "3.2.4") || !strings.Contains(err.Error(), "ch. 2") ||
			strings.Contains(err.Error(), "second line") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("long output is cut", func(t *testing.T) {
		fakeRsync(t, strings.Repeat("x", 500), "0")
		err := CheckFetchRsync(context.Background())
		// Not the whole error's length: it quotes the fake rsync's path,
		// which is as long as the test's temp directory (task ov4).
		if !errors.Is(err, ErrRsync) || strings.Contains(err.Error(), strings.Repeat("x", 300)) ||
			!strings.Contains(err.Error(), "x…") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("silent", func(t *testing.T) {
		fakeRsync(t, "", "0")
		err := CheckFetchRsync(context.Background())
		if !errors.Is(err, ErrRsync) || !strings.Contains(err.Error(), `cannot read a version from ""`) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("fails", func(t *testing.T) {
		fakeRsync(t, "rsync  version 3.4.1  protocol version 32", "3")
		err := CheckFetchRsync(context.Background())
		if !errors.Is(err, ErrRsync) || !strings.Contains(err.Error(), "--version failed") ||
			!strings.Contains(err.Error(), "exit status 3") {
			t.Errorf("err = %v", err)
		}
	})
	// openrsync is said to print its version to stderr and exit 0: both
	// streams are read, so it is refused by its version, not as silent.
	t.Run("version on stderr", func(t *testing.T) {
		path := fakeRsync(t, "", "0")
		script := "#!/bin/sh\necho 'openrsync: protocol version 29' >&2\necho 'rsync version 2.6.9 compatible' >&2\n"
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		err := CheckFetchRsync(context.Background())
		if !errors.Is(err, ErrRsync) || !strings.Contains(err.Error(), "rsync 2.6.9 ("+path+") is too old") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		err := CheckFetchRsync(context.Background())
		if !errors.Is(err, ErrRsync) || !strings.Contains(err.Error(), "no rsync in PATH") ||
			!strings.Contains(err.Error(), "3.2.4") || !strings.Contains(err.Error(), "ch. 2") {
			t.Errorf("err = %v", err)
		}
	})
}
