package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// A confined session (confine.go) follows local peers only where the
// server's root allows it in one root-owned file (decision #59, which
// answers #45's open question). Nothing the deploying user controls — a
// flag, the environment, the registry — names another file or overrides
// the verdict: a production session always reads the home's setting file
// (hostlayout.Home.ConfinedFollow).
// The file allows following when it and every directory above it pass
// the checks below and its content, white space trimmed, is "on"; any
// other state is off, and the start line names why.

// testConfinedFollowEnv names another setting file for the root tests,
// which must never write into an installed home (decision #59, "The test
// variable"). It is safe because: the file it names must pass the same
// checks, so only a root-owned file in root-owned directories turns
// following on; any run through sudo refuses it (refuseTestEnvUnderSudo),
// so a sudoer cannot point a root session at some other root-owned file
// that happens to say "on"; start refuses it and forwards no environment to
// its unit but unitConfinedEnv and the home's (home.go), so a unit's run
// sees it only if root put it into systemd's own environment; and a run
// that uses it says so on stderr with a TEST ONLY line
// (sayConfinedFollowTest).
const testConfinedFollowEnv = "IORMESH_TEST_CONFINED_FOLLOW"

// maxSettingBytes bounds the setting file: "on" and white space need no
// more, and a larger file is not the setting.
const maxSettingBytes = 64

// followSetting is the verdict on the setting: on, read from path, or
// off and why. The zero value is off, with no reason to name.
type followSetting struct {
	on   bool
	path string
	why  string
	// test says path came from testConfinedFollowEnv.
	test bool
}

// settingFS is what readFollowSetting needs of the file system, so unit
// tests never touch the real file: lstat, which never follows a link,
// and open, which opens path without following a link at its last
// component (O_NOFOLLOW, O_NONBLOCK) and returns the opened file's info
// and at most n bytes of it.
type settingFS struct {
	lstat func(string) (os.FileInfo, error)
	open  func(path string, n int) ([]byte, os.FileInfo, error)
}

// hostSettingFS is the real file system.
var hostSettingFS = settingFS{lstat: os.Lstat, open: openNoFollow}

// confinedFollowFS is what defaultConfinement reads the setting through:
// hostSettingFS in production, a fake in the package's tests (TestMain).
var confinedFollowFS = hostSettingFS

// openNoFollow is hostSettingFS's open. A FIFO cannot block it
// (O_NONBLOCK), and anything but a regular file is not read: the checks
// refuse it from the returned info.
func openNoFollow(path string, n int) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, fi, err
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(n)))
	return data, fi, err
}

// readFollowSetting reads the setting at path through fsys: on if
// settingSaysOn finds nothing wrong, off and why otherwise.
func readFollowSetting(path string, fsys settingFS) followSetting {
	s := followSetting{path: path}
	if err := settingSaysOn(path, fsys); err != nil {
		s.why = err.Error()
	} else {
		s.on = true
	}
	return s
}

// settingSaysOn returns nil if the setting at path allows following, and
// otherwise what is wrong. The path is checked first (checkSettingPath);
// the file opened must then be the one checked (same device and inode)
// and pass the file's checks again, so nothing swapped in between counts.
func settingSaysOn(path string, fsys settingFS) error {
	checked, err := checkSettingPath(path, fsys.lstat)
	if err != nil {
		return err
	}
	data, opened, err := fsys.open(path, maxSettingBytes+1)
	switch {
	case err != nil:
		return fmt.Errorf("the file is unreadable: %w", err)
	case !sameFile(checked, opened):
		return errors.New("the file changed while it was read")
	}
	if err := checkSettingFile(opened); err != nil {
		return err
	}
	if len(data) > maxSettingBytes {
		return fmt.Errorf("the file is longer than %d bytes", maxSettingBytes)
	}
	if strings.TrimSpace(string(data)) != "on" {
		return errors.New(`the file does not say "on"`)
	}
	return nil
}

// checkSettingPath checks every directory from / down to path's own, then
// the file (checkSettingFile), and returns the file's info. Each
// directory must be a directory, no symlink, root's (uid 0), and
// writable by its owner alone; a directory above the file's own may be
// group- or other-writable only if it is sticky, where nobody can rename
// or replace root's entries (the rule of the claims' lock file, #55). A
// home of its own may lie in the sudo caller's directory: that user may
// own it and the directories above it (tracerHome.userMayOwn), never etc/.
func checkSettingPath(path string, lstat func(string) (os.FileInfo, error)) (os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("%s is not a clean absolute path", path)
	}
	dirs := settingDirs(path)
	for i, d := range dirs {
		fi, err := lstat(d)
		if err != nil {
			return nil, fmt.Errorf("%s is unreadable: %w", d, err)
		}
		if err := checkSettingDir(d, fi, i == len(dirs)-1); err != nil {
			return nil, err
		}
	}
	fi, err := lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errors.New("the file is missing")
	case err != nil:
		return nil, fmt.Errorf("the file is unreadable: %w", err)
	}
	return fi, checkSettingFile(fi)
}

// settingDirs lists the directories above path, / first.
func settingDirs(path string) []string {
	var dirs []string
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == "/" {
			break
		}
	}
	slices.Reverse(dirs)
	return dirs
}

// checkSettingDir checks one directory of the path; parent says it is
// the file's own, which no sticky bit excuses.
func checkSettingDir(d string, fi os.FileInfo, parent bool) error {
	m := fi.Mode()
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case m&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a symlink", d)
	case !m.IsDir():
		return fmt.Errorf("%s is not a directory", d)
	case !ok:
		return fmt.Errorf("%s has no owner to check", d)
	case st.Uid != 0 && !home.userMayOwn(d, st.Uid):
		return fmt.Errorf("%s is not root's (uid %d)", d, st.Uid)
	case m.Perm()&0o022 != 0 && (parent || m&os.ModeSticky == 0):
		return fmt.Errorf("%s is writable by group or others", d)
	}
	return nil
}

// checkSettingFile checks the setting file's own info: a regular file, no
// symlink, root:root, writable by its owner alone.
func checkSettingFile(fi os.FileInfo) error {
	m := fi.Mode()
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case m&os.ModeSymlink != 0:
		return errors.New("the file is a symlink")
	case !m.IsRegular():
		return errors.New("the file is not a regular file")
	case !ok:
		return errors.New("the file has no owner to check")
	case st.Uid != 0 || st.Gid != 0:
		return fmt.Errorf("the file is not root:root (%d:%d)", st.Uid, st.Gid)
	case m.Perm()&0o022 != 0:
		return errors.New("the file is writable by group or others")
	}
	return nil
}

// sameFile reports whether a and b name one file by device and inode.
// os.SameFile would do for the real file system, but not for the
// tests' infos.
func sameFile(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	sa, ok := a.Sys().(*syscall.Stat_t)
	sb, okb := b.Sys().(*syscall.Stat_t)
	return ok && okb && sa.Dev == sb.Dev && sa.Ino == sb.Ino
}

// readConfinedFollow is the setting a confined session follows by: the
// real file, or, where testOK (a confined run that did not come through
// sudo; never start), the test variable's
// (testConfinedFollowEnv).
func readConfinedFollow(env func(string) string, testOK bool) followSetting {
	if p := env(testConfinedFollowEnv); p != "" && testOK {
		s := readFollowSetting(p, confinedFollowFS)
		s.test = true
		return s
	}
	return readFollowSetting(home.real().ConfinedFollow(), confinedFollowFS)
}

// followOnConfined is the start line's reason for following in a confined
// session.
func (s followSetting) followOnConfined() string {
	return "root allows it under start or sudo: " + s.path
}

// followOffConfined is why a confined session does not follow by default.
func (s followSetting) followOffConfined() string {
	path := s.path
	if path == "" {
		path = home.ConfinedFollow()
	}
	why := "under start or sudo only if root allows it in " + path
	if s.why != "" {
		why += " (" + s.why + ")"
	}
	return why
}

// sayConfinedFollowTest says on w, loudly as for the claims' test lock
// file (sayClaimsTestEnv), that a confined run read the test variable's
// setting file: such a session must never pass for a real one.
func sayConfinedFollowTest(w io.Writer, s followSetting) {
	if s.test {
		_, _ = fmt.Fprintf(w, "iormesh: TEST ONLY: the confined sessions' following setting is %s (%s)\n",
			s.path, testConfinedFollowEnv)
	}
}

// refuseStartConfinedFollowTest fails a start with the test variable set:
// start reads only the real setting, and its unit never inherits it.
func refuseStartConfinedFollowTest(env func(string) string) error {
	if env(testConfinedFollowEnv) == "" {
		return nil
	}
	return fmt.Errorf("%w: %s is test-only and applies to a foreground confined run only; "+
		"start's unit never inherits it", errUsage, testConfinedFollowEnv)
}
