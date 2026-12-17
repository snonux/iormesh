// Package hostlayout is the one source of iormesh's paths under its home
// (docs/decisions.md #1, #79). Everything the tracer installs and writes on
// a traced host lies under that one directory: the tracer's sudo gate and
// uninstall (internal/cli) and the controller's bootstrap, deploy, collect
// and rm (internal/ctl) read the paths from here, so what bootstrap
// installs is exactly what the gate expects and uninstall recognises. No
// sudoers file is among them: iormesh assumes the SSH user has sudo without
// a password and never writes or removes one (decision #78). It is cgo-free
// and imports nothing of the project, so the controller can use it.
package hostlayout

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Env names the variable that overrides the home: the tracer's on iormesh
// commands, the controller's (internal/ctlhome) on iormeshctl commands.
const Env = "IORMESH_HOME"

// Home is the directory that holds everything of the tracer on a traced
// host. A Home comes from Default or Parse, which checks it.
type Home string

// Default is the home of a host that names no other.
const Default Home = "/opt/iormesh"

// What releases up to 0.5.0 kept outside the home, for refusing and
// cleaning up after them; nothing writes there any more.
const (
	// OldTmpfilesFile is where bootstrap installed the systemd-tmpfiles
	// lines of the claims' lock file (decision #55).
	OldTmpfilesFile = "/etc/tmpfiles.d/iormesh.conf"
	// TmpfilesMarker is that file's first line. uninstall removes the file
	// only when it starts with this line: one laid down by configuration
	// management (without it) is left alone.
	TmpfilesMarker = "# iormesh: installed by iormeshctl bootstrap; iormesh uninstall removes it"
	// OldSpoolRoot held the confined sessions' spools; a registry entry or
	// a JVM's -javaagent option may still name it.
	OldSpoolRoot = "/run/iormesh/spool"
)

// homeRe is the home's alphabet: the path reaches a remote shell, rsync,
// sudo and systemd argv, so nothing any of them would interpret may appear.
var homeRe = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)

// systemDirs are directories a home may not be: the top level of the file
// system's (/Users on a controller's macOS), and /usr/local, whose bin/, etc/
// and lib/ are the system's own.
var systemDirs = []string{"/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib64", "/media", "/mnt", "/opt",
	"/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/tmp", "/Users", "/usr", "/usr/local", "/var"}

// Parse checks s as a home: absolute, of [A-Za-z0-9._/-], clean (a trailing
// slash aside, which a shell's completion adds), and no system directory.
func Parse(s string) (Home, error) {
	p := strings.TrimSuffix(s, "/")
	switch {
	case !homeRe.MatchString(p):
		return "", fmt.Errorf("home %q: want an absolute path of [A-Za-z0-9._/-]", s)
	case path.Clean(p) != p || strings.Contains(p, ".."):
		return "", fmt.Errorf("home %q: want a clean path without .. or //", s)
	case slices.Contains(systemDirs, p):
		return "", fmt.Errorf("home %q: is a system directory; name one of its own, like %s/iormesh", s, p)
	}
	return Home(p), nil
}

// Binary is the installed tracer, what iormeshctl runs under sudo.
func (h Home) Binary() string { return h.join("bin/iormesh") }

// Key is the root-owned copy of the pinned release key that
// `iormesh upgrade` verifies against (decision #28).
func (h Home) Key() string { return h.join("etc/minisign.pub") }

// ConfinedFollow is the root-only setting that lets confined sessions
// (start, run through sudo, the unit's run) follow local peers when it says
// "on" (decision #59). Root writes it by hand; uninstall removes it with
// the rest of the home.
func (h Home) ConfinedFollow() string { return h.join("etc/confined-follow-local") }

// Agent is the Java agent jar (release.AgentFile) `iormesh upgrade`
// installs, the only one a confined session may load.
func (h Home) Agent() string { return h.join("lib/iormesh-agent.jar") }

// TraceDir is the default trace directory, the only one of a confined
// session.
func (h Home) TraceDir() string { return h.join("traces") }

// SpoolRoot holds the confined sessions' agent spools, one per project: a
// tmpfs the first session with a spool mounts (internal/cli rundir.go).
func (h Home) SpoolRoot() string { return h.join("spool") }

// Spool is the confined spool of project.
func (h Home) Spool(project string) string { return h.SpoolRoot() + "/" + project }

// RunDir is root's own directory (0700) for locks users must not be able
// to take.
func (h Home) RunDir() string { return h.join("run") }

// FollowLock is the lock file of the sessions that follow local peers
// (decision #55).
func (h Home) FollowLock() string { return h.RunDir() + "/follow.lock" }

// Staging is where bootstrap and deploy push files for the tracer to
// verify: the SSH user's own, 0700.
func (h Home) Staging() string { return h.join("staging") }

func (h Home) join(rel string) string { return string(h) + "/" + rel }
