package dist

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testChangelog is a CHANGELOG.md with an Unreleased section, the test
// version's and an older one: the notes must take the middle one only.
const testChangelog = `# Changelog

Intro.

## [Unreleased]

- Not released yet.

## [0.3.0] - 2026-12-24

The third one.

### Added

- Controller-only downloads.

## [0.2.0] - 2026-12-09

- The first release.
`

// packWithChangelog packs a fake dist/ with changelog as CHANGELOG.md and
// returns the output directory and Pack's error.
func packWithChangelog(t *testing.T, changelog string) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(path, []byte(changelog), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "release")
	_, err := Pack(Options{
		DistDir: fakeDist(t, testVersion), OutDir: out, Version: testVersion,
		Arches: []string{"amd64", "arm64"}, ModTime: testDate,
		Extra: []string{path}, Changelog: path,
	})
	return out, err
}

// TestPackControllerBinaries wants the four controller-only downloads
// next to the archives: named with the version, executable, and the very
// bytes the archive of their arch packs (so also dist/'s, stamp-checked).
func TestPackControllerBinaries(t *testing.T) {
	distDir := fakeDist(t, testVersion)
	out, paths := packTo(t, distDir)
	archives := archivesOf(paths)
	for i, arch := range []string{"amd64", "arm64"} {
		packed := map[string][]byte{}
		for _, e := range readArchive(t, archives[i]) {
			packed[filepath.Base(e.hdr.Name)] = e.data
		}
		for _, goos := range []string{"linux", "darwin"} {
			name := "iormeshctl-" + testVersion + "-" + goos + "-" + arch
			path := filepath.Join(out, name)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if want := packed["iormeshctl-"+goos+"-"+arch]; len(want) == 0 || !bytes.Equal(got, want) {
				t.Errorf("%s differs from the one in %s", name, filepath.Base(archives[i]))
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o755 {
				t.Errorf("%s: mode %v (%v), want 0755", name, fi.Mode(), err)
			}
		}
	}
}

// TestPackOutputIsExactlyTheDownloads lists the output directory: a
// tracer or jar copied there by mistake would look like a download that
// can deploy by itself.
func TestPackOutputIsExactlyTheDownloads(t *testing.T) {
	out, paths := packTo(t, fakeDist(t, testVersion))
	files, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(paths) {
		t.Errorf("%s holds %d files, Pack named %d", out, len(files), len(paths))
	}
	for _, f := range files {
		n := f.Name()
		if n != SumsFile && n != NotesFile && !strings.HasSuffix(n, ".tar.gz") &&
			!strings.HasPrefix(n, "iormeshctl-"+testVersion+"-") {
			t.Errorf("unexpected %s in the output", n)
		}
	}
}

// TestNotesGolden pins RELEASE_NOTES.md: the Downloads table for the
// files written, the fixed sentences, then the version's CHANGELOG
// section and no other. UPDATE_GOLDEN=1 rewrites the golden.
func TestNotesGolden(t *testing.T) {
	out, err := packWithChangelog(t, testChangelog)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, NotesFile))
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "release_notes.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant %s:\n%s", NotesFile, got, golden, want)
	}
	for _, alien := range []string{"Not released yet", "The first release", "## [0.3.0]"} {
		if strings.Contains(string(got), alien) {
			t.Errorf("notes hold %q", alien)
		}
	}
}

// TestNotesWithoutChangelog: a repository without CHANGELOG.md still
// gets the Downloads table, as the archives are packed without one.
func TestNotesWithoutChangelog(t *testing.T) {
	out, _ := packTo(t, fakeDist(t, testVersion))
	got, err := os.ReadFile(filepath.Join(out, NotesFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "| `iormeshctl-0.3.0-darwin-arm64` | Controller only | macOS, Apple silicon |") {
		t.Errorf("no darwin/arm64 row in:\n%s", got)
	}
	if strings.Contains(string(got), "## Changes") {
		t.Errorf("a Changes section without a changelog:\n%s", got)
	}
}

// TestPackRefusesChangelogWithoutSection: a CHANGELOG.md that has no
// section for the version, or an empty one, means the release steps were
// skipped; nothing is written.
func TestPackRefusesChangelogWithoutSection(t *testing.T) {
	for name, changelog := range map[string]string{
		"no section":    "# Changelog\n\n## [Unreleased]\n\n- x\n\n## [0.2.0] - 2026-12-09\n\n- y\n",
		"empty section": "# Changelog\n\n## [0.3.0] - 2026-12-24\n\n## [0.2.0] - 2026-12-09\n\n- y\n",
		"prefix only":   "# Changelog\n\n## [0.3.01] - 2026-12-24\n\n- z\n",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := packWithChangelog(t, changelog)
			if err == nil || !strings.Contains(err.Error(), "0.3.0") {
				t.Fatalf("Pack err = %v, want it to name 0.3.0", err)
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused Pack wrote %s (%v)", out, err)
			}
		})
	}
}

// TestPackRefusesMissingChangelog: a Changelog path that cannot be read
// is an error, not notes silently without their Changes section.
func TestPackRefusesMissingChangelog(t *testing.T) {
	out := filepath.Join(t.TempDir(), "release")
	_, err := Pack(Options{
		DistDir: fakeDist(t, testVersion), OutDir: out, Version: testVersion,
		Arches: []string{"amd64"}, ModTime: testDate,
		Changelog: filepath.Join(t.TempDir(), "CHANGELOG.md"),
	})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Pack err = %v, want not-exist", err)
	}
}
