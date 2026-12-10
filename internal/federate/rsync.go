package federate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The controller's rsync is checked once before the first Fetch (task
// jv4). FetchFlags carries --fsync, which rsync knows since 3.2.4; an
// older one (macOS's 2.6.9 or openrsync, a 3.1.x) refuses the option,
// and a collect then failed host after host with rsync's own
// "unrecognized option". One line naming the version found, the floor
// and where the fix is described says it better, and before any host
// was contacted.
//
// Only the --fsync floor is checked here, since that is what makes the
// command fail. Decision #39 asks more of the controller's rsync (3.4.0,
// or a distribution build of 3.2.4+ with the January 2025 fixes); that
// needs the package changelog and stays the operator's check of guide
// ch. 2 (and internal/acceptance's preflight).

// ErrRsync marks a controller rsync that Fetch cannot use: missing, too
// old for FetchFlags, or of a version that cannot be read. Its text
// starts every such error.
var ErrRsync = errors.New("controller rsync")

// minFetchRsync is the first rsync release with --fsync (decision #39).
var minFetchRsync = RsyncVersion{3, 2, 4}

// rsyncNeed ends every ErrRsync error: what is needed and where the
// guide says how to get it.
var rsyncNeed = "collect needs rsync " + minFetchRsync.String() +
	" or newer, first in PATH, for --fsync (guide ch. 2, docs/guide/02-prerequisites.md)"

// rsyncVersionTimeout bounds `rsync --version`: it reads nothing and
// answers at once, so only a broken rsync takes longer.
const rsyncVersionTimeout = 10 * time.Second

// rsyncQuoteLimit bounds how much of an unreadable `rsync --version`
// output an error quotes: a line of it, not a dump.
const rsyncQuoteLimit = 120

// rsyncVersionLine matches the version line of `rsync --version`:
// "rsync  version 3.2.7  protocol version 31", with a "v" before the
// number on some builds. It need not be the first line — openrsync
// prints "openrsync: protocol version 29" and then "rsync version 2.6.9
// compatible" — but it must start one, so a version in a sentence is
// not taken for rsync's.
var rsyncVersionLine = regexp.MustCompile(`(?m)^rsync\s+version\s+v?(\d+)\.(\d+)\.(\d+)`)

// RsyncVersion is an rsync release: major, minor, patch.
type RsyncVersion [3]int

// String is the version as rsync prints it: "3.2.4".
func (v RsyncVersion) String() string {
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}

// Less reports whether v is older than o.
func (v RsyncVersion) Less(o RsyncVersion) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}
	return false
}

// ParseRsyncVersion reads major.minor.patch out of `rsync --version`
// output. Whatever follows the patch number is ignored ("3.2.7
// protocol version 31", "3.5.2-ga8306e06", "3.3.0pre1"): a pre-release
// or a git build of a version has that version's options. False when
// the output has no version line or a number too large to be one; the
// caller then reports the output instead of guessing.
func ParseRsyncVersion(out string) (RsyncVersion, bool) {
	m := rsyncVersionLine.FindStringSubmatch(out)
	if m == nil {
		return RsyncVersion{}, false
	}
	var v RsyncVersion
	for i := range v {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return RsyncVersion{}, false
		}
		v[i] = n
	}
	return v, true
}

// CheckFetchRsync checks that the rsync first in PATH — the one Fetch
// runs — takes FetchFlags: it asks `rsync --version` (stdout and
// stderr, rsyncVersionOutput) and wants
// minFetchRsync or newer. Every failure is one line wrapping ErrRsync
// that names what was found (the version and the binary's path, the
// output when no version can be read from it, or that there is no
// rsync) and ends with rsyncNeed.
func CheckFetchRsync(ctx context.Context) error {
	path, err := exec.LookPath("rsync")
	if err != nil {
		return fmt.Errorf("%w: no rsync in PATH; %s", ErrRsync, rsyncNeed)
	}
	out, err := rsyncVersionOutput(ctx, path)
	if err != nil {
		return fmt.Errorf("%w: %s --version failed: %w; %s", ErrRsync, path, err, rsyncNeed)
	}
	v, ok := ParseRsyncVersion(string(out))
	if !ok {
		return fmt.Errorf("%w: cannot read a version from %q, printed by %s --version; %s",
			ErrRsync, firstLine(string(out), rsyncQuoteLimit), path, rsyncNeed)
	}
	if v.Less(minFetchRsync) {
		return fmt.Errorf("%w %s (%s) is too old: %s", ErrRsync, v, path, rsyncNeed)
	}
	return nil
}

// rsyncVersionOutput runs `path --version` under rsyncVersionTimeout
// and returns what it printed, stdout and stderr together: openrsync
// is said to print its version to stderr and exit 0, and read from
// stdout alone it would pass for an rsync that says nothing. A failure
// is the exit status, or the timeout named as such (the kill alone
// would read "signal: killed"); the output is not part of it, so the
// error stays one line.
func rsyncVersionOutput(ctx context.Context, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, rsyncVersionTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Stdout, cmd.Stderr = &out, &out
	// As in runLocal: never wait on a child that kept the pipe open.
	cmd.WaitDelay = waitDelay
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil && ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		err = fmt.Errorf("%w (%w)", ctx.Err(), err)
	}
	return out.Bytes(), err
}

// firstLine is the first non-blank line of out, cut to limit bytes at a
// rune boundary with "…" marking the cut.
func firstLine(out string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	line = strings.TrimSpace(line)
	if len(line) <= limit {
		return line
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut] + "…"
}
