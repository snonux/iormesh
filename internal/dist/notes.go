package dist

import (
	"fmt"
	"os"
	"strings"
)

// NotesFile is the text of the GitHub release (task cv4): a Downloads
// table saying what each file holds and which machine it is for, then
// the version's CHANGELOG section. The owner found the bare file list
// of 0.2.0 unclear, so the table is made from the files Pack actually
// writes instead of by hand. It is the release's body, not a download:
// SumsFile does not list it.
const NotesFile = "RELEASE_NOTES.md"

// The Downloads table's "What it is" cells.
const (
	archiveWhat = "Full release: Linux tracer (`iormesh`), Java agent jar, " +
		"and the controller (`iormeshctl`) for Linux and macOS"
	controllerWhat = "Controller only"
)

// notesAfterTable follows the table: what a reader picking a file must
// know before choosing a controller-only one (it cannot deploy), and
// that the checksums are no signature (decision #32).
const notesAfterTable = `
The tracer runs on Linux only. The controller-only binaries are the
same bytes as the ones inside the archives. To deploy to hosts you
need a full archive (the tracer and agent jar are in it). Check a
download with ` + "`sha256sum -c --ignore-missing " + SumsFile + "`" + `.
Nothing is signed: sign an unpacked archive with your own key
(` + "`iormeshctl sign -key KEY DIR`" + `).
`

// cpuName is how the notes call a Go arch: x86_64 is what `uname -m`
// prints on the amd64 hosts readers compare against.
func cpuName(arch string) string {
	if arch == "amd64" {
		return "x86_64"
	}
	return arch
}

// macName is how Apple's users know a Go arch; another arch keeps its
// Go name.
func macName(arch string) string {
	switch arch {
	case "amd64":
		return "Intel"
	case "arm64":
		return "Apple silicon"
	}
	return arch
}

// archiveFor is the "For" cell of arch's archive: the hosts its tracer
// runs on, and the laptops its two controllers serve.
func archiveFor(arch string) string {
	return fmt.Sprintf("%s Linux hosts; %s Linux or %s Mac as controller",
		cpuName(arch), cpuName(arch), macName(arch))
}

// controllerFor is the "For" cell of a controller-only binary.
func controllerFor(goos, arch string) string {
	switch goos {
	case "linux":
		return "Linux " + cpuName(arch)
	case "darwin":
		return "macOS, " + macName(arch)
	}
	return goos + " " + cpuName(arch)
}

// notes is NotesFile's text for downloads (in the order given, Pack's
// name order): the table, the fixed sentences and, with a Changelog,
// the version's section under "Changes". The same inputs give the same
// bytes; nothing of the build's time or host is in it.
func (o Options) notes(downloads []download) ([]byte, error) {
	var b strings.Builder
	b.WriteString("## Downloads\n\n| File | What it is | For |\n|---|---|---|\n")
	for _, d := range downloads {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", d.name, d.what, d.whom)
	}
	fmt.Fprintf(&b, "| `%s` | Checksums of every file above | |\n", SumsFile)
	b.WriteString(notesAfterTable)
	if o.Changelog == "" {
		return []byte(b.String()), nil
	}
	data, err := os.ReadFile(o.Changelog)
	if err != nil {
		return nil, fmt.Errorf("dist: %w", err)
	}
	section, err := ChangelogSection(string(data), o.Version)
	if err != nil {
		return nil, fmt.Errorf("dist: %s: %w", o.Changelog, err)
	}
	b.WriteString("\n## Changes\n\n" + section + "\n")
	return []byte(b.String()), nil
}

// ChangelogSection is the body of changelog's `## [ver]` section (Keep
// a Changelog headings, as CHANGELOG.md uses), without the heading and
// surrounding blank lines, up to the next `## ` heading. A missing or
// empty section is an error: the release steps move the Unreleased
// entries under the version before the tag (AGENTS.md "Releasing"), so
// notes without changes mean that step was skipped.
func ChangelogSection(changelog, ver string) (string, error) {
	var body []string
	found := false
	for line := range strings.SplitSeq(changelog, "\n") {
		switch {
		case strings.HasPrefix(line, "## ["+ver+"]"):
			found = true
		case strings.HasPrefix(line, "## "):
			if found {
				return trimSection(body, ver)
			}
		case found:
			body = append(body, line)
		}
	}
	if !found {
		return "", fmt.Errorf("no \"## [%s]\" section", ver)
	}
	return trimSection(body, ver)
}

// trimSection joins a section's lines without the blank ones around
// them and refuses an empty result.
func trimSection(lines []string, ver string) (string, error) {
	s := strings.TrimSpace(strings.Join(lines, "\n"))
	if s == "" {
		return "", fmt.Errorf("the \"## [%s]\" section is empty", ver)
	}
	return s, nil
}
