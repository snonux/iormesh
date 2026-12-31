package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/segment"
)

// iormeshctl runs the installed binary as root through the SSH user's sudo
// (docs/milestones.md M4, decision #1). iormesh assumes that sudo needs no
// password and installs no sudoers rule (decision #78), so the gate below is
// not what keeps that user from being root: it keeps a wrong or hostile
// registry entry or flag from turning a tracing session into a root write,
// and it still bounds a user whose administrator allows them this binary
// only. A run's path flags would then be root writes wherever the caller points
// them — -out and -cpuprofile truncate a file, -ready removes and creates
// one, -trace-dir chowns and fills a directory, -spool makes one
// world-writable. So through sudo only the lifecycle subcommands run
// at all (sudoAllowed; normalize -out, say, would overwrite any file),
// and every session started that way is confined: start always (whoever
// calls it, its unit runs as root), run when it came through sudo
// (sudoGated), and the unit's run of a start again (unitConfinedEnv),
// which gets exactly the values start checked. A confined session's -agent is pinned too: root
// live-loads it into JVMs of every user, so through sudo it may name
// only the jar `iormesh upgrade` verified and installed (task kf4). All
// the pinned paths are those of the process's home (home.go).

// confinement is what a confined session may use: segments only under
// traceRoot, a spool only at spoolRoot/<project>, the agent jar only at
// agent, ready/ only for the sudo caller, and following local peers only
// where root's setting allows it.
type confinement struct {
	traceRoot, spoolRoot, agent string
	// sudoOwner is the sudo caller as UID:GID, "" without sudo (or under
	// root's own sudo).
	sudoOwner string
	// follow is root's setting for confined sessions (decision #59),
	// read once when the confinement is made; the zero value is off.
	follow followSetting
	// makeSpoolRoot makes spoolRoot ready for a project's spool: the
	// home's tmpfs (tracerHome.mountSpool); tests, which may not mount,
	// replace it.
	makeSpoolRoot func() error
}

// defaultConfinement is the production one, for env's sudo caller, with
// the real setting file (start never reads the test variable's).
func defaultConfinement(env func(string) string) confinement {
	return newConfinement(env, readConfinedFollow(env, false))
}

// newConfinement is the production confinement with the setting follow.
func newConfinement(env func(string) string, follow followSetting) confinement {
	k := confinement{traceRoot: home.TraceDir(), spoolRoot: home.SpoolRoot(), agent: home.Agent(), follow: follow,
		makeSpoolRoot: home.mountSpool}
	if uid := env("SUDO_UID"); uid != "" && uid != "0" {
		k.sudoOwner = uid + ":" + env("SUDO_GID")
	}
	return k
}

// sudoAllowed are the only subcommands that run through sudo (run
// confined): the server lifecycle. Everything else — normalize, attach,
// and any subcommand added later — is refused through sudo, so a new
// one is closed until it is deliberately added here. upgrade is here
// because its only input is a staged file, which it installs only once the
// signature verifies against the root-owned pinned key, names this arch's
// tracer and is not older than the running binary (upgrade.go);
// everything else it touches is fixed.
var sudoAllowed = map[string]bool{"run": true, "start": true, "stop": true, "status": true,
	"upgrade": true, "uninstall": true, "help": true, "-h": true, "--help": true}

// sudoGated reports whether this process is an installed tracer that came
// through sudo: SUDO_UID is set and the binary (self, os.Executable's
// resolved path) is one of a home (installOf), lies in this process's
// home's bin/ or anywhere under the default home. It fails closed: an
// installed path that is a symlink — whose resolved target lies elsewhere
// and so would not match — gates too, as does a binary whose path is
// unknown ("").
func sudoGated(self string, env func(string) string, lstat func(string) (os.FileInfo, error)) bool {
	if env("SUDO_UID") == "" {
		return false
	}
	if self == "" {
		return true
	}
	if _, installed := installOf(self); installed {
		return true
	}
	for _, dir := range []string{string(hostlayout.Default), filepath.Dir(home.Binary())} {
		if rel, err := filepath.Rel(dir, filepath.Clean(self)); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	for _, h := range []hostlayout.Home{hostlayout.Default, home.Home} {
		if fi, err := lstat(h.Binary()); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// checkSudoCommand refuses cmd when the process came through sudo
// and cmd is not a lifecycle subcommand: normalize, say, would
// create and overwrite files as root wherever -out points.
func checkSudoCommand(cmd, self string, env func(string) string, lstat func(string) (os.FileInfo, error)) error {
	if !sudoGated(self, env, lstat) || sudoAllowed[cmd] {
		return nil
	}
	return fmt.Errorf("%s is not allowed through sudo (only run, start, stop, status, "+
		"upgrade and uninstall are); run it without sudo or as root directly", cmd)
}

// sudoCommandGate is checkSudoCommand for this process.
func sudoCommandGate(cmd string) error {
	return checkSudoCommand(cmd, ownBinary(), os.Getenv, os.Lstat)
}

// unitConfinedEnv marks the run of a unit `start` launched (start sets it
// with systemd-run --setenv): start checked the session's flags already,
// and the unit's run checks them again — defence in depth, so a path
// start checked but something changed before the unit ran (task kf4's
// review: a re-pointed -agent symlink) is refused there too. The variable
// only ever adds confinement, so setting it by hand gains nothing: with it
// a run not through sudo also reads testConfinedFollowEnv's setting
// file, but that is a run as its caller, and the file must still be
// root's (decision #59).
const unitConfinedEnv = "IORMESH_CONFINED_UNIT"

// runConfinement decides whether a run is confined: it came through
// sudo (sudoGated), or it is the unit's run of a start
// (unitConfinedEnv). A build run with `sudo bin/iormesh run -out DIR` —
// standalone use, the operator's own full sudo — is not. Only a confined
// run that did not come through sudo may read the test variable's
// setting file (testConfinedFollowEnv); through sudo the run refuses
// that variable (refuseTestEnvUnderSudo).
func runConfinement(self string, env func(string) string) (confinement, bool) {
	gated := sudoGated(self, env, os.Lstat)
	if !gated && env(unitConfinedEnv) != "1" {
		return confinement{}, false
	}
	return newConfinement(env, readConfinedFollow(env, !gated)), true
}

// check refuses what a confined session may not do. Every error wraps
// errUsage.
func (k confinement) check(cfg runConfig) error {
	refuse := func(flag, why string) error {
		return fmt.Errorf("%w: %s is not allowed under start or sudo: %s", errUsage, flag, why)
	}
	switch {
	case cfg.out != "":
		return refuse("-out", "it writes files wherever it points, as root")
	case cfg.cpuProfile != "":
		return refuse("-cpuprofile", "it truncates whatever file it names, as root")
	case cfg.ready != "":
		return refuse("-ready", "it removes and creates whatever file it names, as root")
	case filepath.Clean(cfg.traceDir) != k.traceRoot:
		return refuse("-trace-dir "+cfg.traceDir, "segments go to "+k.traceRoot+" only")
	case cfg.spool != "" && filepath.Clean(cfg.spool) != k.spool(cfg.project):
		return refuse("-spool "+cfg.spool, "the project's spool is "+k.spool(cfg.project))
	case !k.follow.on && cfg.followLocal && (cfg.followLocalSet || cfg.followHops > 0 || cfg.followMax > 0):
		return refuse("-follow-local", "it traces processes beyond the named targets; "+
			k.follow.followOffConfined())
	case cfg.identity != "" && cfg.identity != filepath.Join(filepath.Dir(k.agent), cfg.project+".identity"):
		return refuse("-identity-rules", "only the installed project rules")
	case cfg.agent != "" && !k.isAgent(cfg.agent):
		return refuse("-agent "+cfg.agent, "only the installed, signature-checked "+k.agent+" (iormesh upgrade)")
	case k.sudoOwner != "" && cfg.readyOwner != nil && owner(cfg.readyOwner) != k.sudoOwner:
		return refuse("-ready-owner "+owner(cfg.readyOwner), "ready/ goes to the sudo caller, "+k.sudoOwner)
	}
	return nil
}

// apply checks cfg and returns it as a confined session runs it. Without
// root's setting it does not follow local peers, whatever the default
// (decision #45): a site may allow its user this binary for one target
// only, which following would reach past, and the tracer cannot tell what
// let it run. With the setting on (decision #59) root allowed
// that, and the session follows as a plain run does: by the default
// parseRunFlags worked out (off in a pod or a container), or as its flags
// ask, -follow-local=false included; the start line names the setting.
func (k confinement) apply(cfg runConfig) (runConfig, error) {
	cfg.traceDir = ownPath(cfg.traceDir, k.traceRoot)
	if cfg.spool != "" {
		cfg.spool = ownPath(cfg.spool, k.spool(cfg.project))
	}
	if err := k.check(cfg); err != nil {
		return cfg, err
	}
	switch {
	case !k.follow.on && !cfg.followLocalSet:
		cfg.followLocal, cfg.followOff = false, k.follow.followOffConfined()
	case k.follow.on && cfg.followLocal:
		cfg.followOn = k.follow.followOnConfined()
	}
	return cfg, nil
}

// ownPath returns pinned, a path in this process's home, if path is the
// same one in the home under another name: the registry may name the home
// through a symlink (/home on image-based systems), and -spool in it. Any
// other path is returned as it is, for check to refuse. The session goes
// on with pinned, so it does not matter where the link points later.
func ownPath(path, pinned string) string {
	inHome := strings.TrimPrefix(pinned, string(home.Home))
	if alias, ok := strings.CutSuffix(filepath.Clean(path), inHome); ok && sameDir(alias, string(home.Home)) {
		return pinned
	}
	return path
}

// isAgent reports whether path, the run's -agent as trustedAgent resolved
// it, is the installed jar: its path, or its real path where /opt is a
// symlink (image-based systems), which is what trustedAgent hands on.
func (k confinement) isAgent(path string) bool {
	path = filepath.Clean(path)
	if path == k.agent {
		return true
	}
	real, err := filepath.EvalSymlinks(k.agent)
	return err == nil && path == real
}

// spool is a confined project's spool directory.
func (k confinement) spool(project string) string {
	return filepath.Join(k.spoolRoot, project)
}

// prepare makes the spool root a confined spool lives in ready (MakeSpool
// creates only the spool itself): start does it and the unit's run again.
func (k confinement) prepare(cfg runConfig) error {
	if cfg.spool == "" {
		return nil
	}
	if err := k.makeSpoolRoot(); err != nil {
		return fmt.Errorf("spool root: %w", err)
	}
	return nil
}

func owner(o *segment.Owner) string {
	return strconv.Itoa(o.UID) + ":" + strconv.Itoa(o.GID)
}

// confineRun applies runConfinement to a parsed run and returns the run as
// it may go on (apply). It says on stderr when the setting came from the
// test variable (sayConfinedFollowTest).
func confineRun(cfg runConfig, stderr io.Writer) (runConfig, error) {
	self, err := os.Executable()
	if err != nil {
		return cfg, fmt.Errorf("own binary: %w", err)
	}
	k, ok := runConfinement(self, os.Getenv)
	if !ok {
		return cfg, nil
	}
	sayConfinedFollowTest(stderr, k.follow)
	if cfg, err = k.apply(cfg); err != nil {
		return cfg, err
	}
	return cfg, k.prepare(cfg)
}
