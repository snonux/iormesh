package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/release"
)

// homeUserEnv tells the unit's run of a start who, besides root, may own
// the directories above a home of its own: the sudo caller start ran for,
// whom the unit cannot see itself. Only a run that did not come through
// sudo reads it, so whoever sets it is root already.
const homeUserEnv = "IORMESH_HOME_USER"

// tracerHome is the home (hostlayout.Home, decision #79) a process works
// in, and user, the uid that besides root may own that directory and those
// above it: the sudo caller for a home that is not the default one, which
// may lie in their home directory. -1 is nobody, as for /opt/iormesh, whose
// every directory must be root's.
//
// What the ownership checks give with such a user is protection from every
// other user. They cannot protect root from that user, who could replace
// the home as a whole: iormesh requires that user to have all of sudo
// anyway (decision #78).
type tracerHome struct {
	hostlayout.Home
	user int
}

// home is this process's home. Main sets it once, before any subcommand
// runs; tests that run none see the default.
var home = tracerHome{Home: hostlayout.Default, user: -1}

// resolveHome is the home of the process whose binary is self ("" if
// unknown): $IORMESH_HOME if set, else the home self is installed in, else
// the default. sudo drops the variable (env_reset), so the installed
// binary of any home works on its own home with a bare
// `sudo HOME/bin/iormesh`; iormeshctl still passes it (sudo env). Through
// sudo an installed binary never works on another home: the gate
// (sudoGated) and the pinned paths are its own home's.
func resolveHome(self string, env func(string) string) (tracerHome, error) {
	own, installed := installOf(self)
	h := own
	if v := env(hostlayout.Env); v != "" {
		named, err := hostlayout.Parse(v)
		if err != nil {
			return tracerHome{}, fmt.Errorf("%w: %s: %w", errUsage, hostlayout.Env, err)
		}
		// Asked once: a link turned between two looks must not make the
		// caller's name count as the own home and then be used.
		isOwn := installed && sameDir(string(named), string(own))
		if installed && !isOwn && env("SUDO_UID") != "" {
			return tracerHome{}, fmt.Errorf("%w: %s is %s, but %s is the tracer installed in %s; run %s",
				errUsage, hostlayout.Env, named, self, own, named.Binary())
		}
		// Its own home stays the path the binary lies in: the caller's
		// name for it may be a link, which they could turn elsewhere.
		if !isOwn {
			h = named
		}
	}
	return tracerHome{Home: h, user: homeUser(h, env)}, nil
}

// installOf is the home self is the installed binary of, and whether it is
// one: HOME/bin/iormesh beside the pinned key bootstrap lays down, which no
// build tree has. Anything else is a build, and works in the default home.
// A real path of the default home (an /opt that is a symlink, as on
// image-based systems) is the default home.
func installOf(self string) (hostlayout.Home, bool) {
	h, err := hostlayout.Parse(filepath.Dir(filepath.Dir(filepath.Clean(self))))
	if self == "" || err != nil || h.Binary() != filepath.Clean(self) {
		return hostlayout.Default, false
	}
	if h == hostlayout.Default || sameDir(string(h), string(hostlayout.Default)) {
		return hostlayout.Default, true
	}
	if _, err := os.Lstat(h.Key()); err != nil {
		return hostlayout.Default, false
	}
	return h, true
}

// homeUser is tracerHome.user for h: nobody for the default home.
func homeUser(h hostlayout.Home, env func(string) string) int {
	v := env("SUDO_UID")
	if v == "" {
		v = env(homeUserEnv)
	}
	uid, err := strconv.ParseUint(v, 10, 31)
	if h == hostlayout.Default || err != nil || uid == 0 {
		return -1
	}
	return int(uid)
}

// sameDir reports whether a and b are one existing directory.
func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// real is the home with the symlinks above it resolved (/opt or /home on
// image-based systems), for the checks that take no symlink in a path. A
// home that is itself a symlink stays one, and fails them.
func (h tracerHome) real() hostlayout.Home {
	parent, err := filepath.EvalSymlinks(filepath.Dir(string(h.Home)))
	if err != nil {
		return h.Home
	}
	return hostlayout.Home(filepath.Join(parent, filepath.Base(string(h.Home))))
}

// userMayOwn reports whether dir may belong to uid as h.user: the home
// itself and the directories above it, nothing below.
func (h tracerHome) userMayOwn(dir string, uid uint32) bool {
	if h.user < 0 || uid != uint32(h.user) {
		return false
	}
	for _, home := range []hostlayout.Home{h.Home, h.real()} {
		if dir == "/" || strings.HasPrefix(string(home)+"/", dir+"/") {
			return true
		}
	}
	return false
}

// checkHomeDirs checks the home at root and every directory above it: real
// directories of root's, owner's or user's that nobody else may write (one
// above the home may be sticky instead, where nobody can replace another's
// entry). The parent's symlinks are resolved first; the home may be none.
func checkHomeDirs(root string, owner, user int) error {
	root = string(tracerHome{Home: hostlayout.Home(root)}.real())
	for d := root; ; d = filepath.Dir(d) {
		fi, err := os.Lstat(d)
		if err != nil {
			return err
		}
		uid, ok := release.Owner(fi)
		switch {
		case !fi.IsDir():
			return fmt.Errorf("%w: %s is not a directory (mode %v)", release.ErrUnsafeFile, d, fi.Mode())
		case !ok || (uid != 0 && uid != owner && uid != user):
			return fmt.Errorf("%w: %s is owned by uid %d, want root or uid %d", release.ErrUnsafeFile, d, uid, user)
		case fi.Mode().Perm()&0o022 != 0 && (d == root || fi.Mode()&os.ModeSticky == 0):
			return fmt.Errorf("%w: %s has mode %v (group or other may write)", release.ErrUnsafeFile, d, fi.Mode().Perm())
		}
		if d == "/" {
			return nil
		}
	}
}

// ownBinary is this process's executable, "" if unknown: the gates then
// fail closed.
func ownBinary() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	return self
}
