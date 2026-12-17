// Package hostlayout is the one source of the server install's fixed
// paths (docs/decisions.md #1): the tracer's sudo gate (internal/cli
// confine.go) and uninstall, and the controller's deploy, rm and bootstrap
// (internal/ctl) all read them from here, so what bootstrap installs is
// exactly what the gate expects and uninstall recognises. No sudoers file
// is among them: iormesh assumes the SSH user has sudo without a password
// and never writes or removes one (decision #78). It is cgo-free and
// imports nothing of the project, so the controller can use it.
package hostlayout

const (
	// Root is the install: the binary, the pinned key, the agent jar and
	// the default trace dir. uninstall removes it.
	Root = "/opt/iormesh"
	// Binary is the installed tracer, what iormeshctl runs under sudo.
	Binary = Root + "/bin/iormesh"
	// Key is the root-owned copy of the pinned release key that
	// `iormesh upgrade` verifies against (decision #28).
	Key = Root + "/etc/minisign.pub"
	// FollowLock is the lock file of the sessions that follow local peers
	// (decision #55), in /run, which boot empties.
	FollowLock = "/run/iormesh/follow.lock"
	// TmpfilesFile is where bootstrap installs the systemd-tmpfiles lines
	// that make FollowLock at boot, before any user can fill /run
	// (decision #55). It is the last file bootstrap installs, so it also
	// tells a bootstrapped host from one a failed bootstrap left.
	TmpfilesFile = "/etc/tmpfiles.d/iormesh.conf"
	// TmpfilesMarker is TmpfilesFile's first line. uninstall removes the
	// file only when it starts with this line: one laid down by
	// configuration management (without it) is left alone.
	TmpfilesMarker = "# iormesh: installed by iormeshctl bootstrap; iormesh uninstall removes it"
	// ConfinedFollow is the root-only setting that lets confined sessions
	// (start, run through sudo, the unit's run) follow local peers
	// when it says "on" (decision #59). Root writes it by hand; nothing
	// iormesh installs or removes touches it, so it lives outside Root,
	// which upgrade writes into and uninstall removes.
	ConfinedFollow = "/etc/iormesh/confined-follow-local"
)

// TmpfilesContent is TmpfilesFile's whole content: the marker, then
// /run/iormesh as confined starts make it (0755, root's) and the lock file,
// root's alone.
func TmpfilesContent() string {
	return TmpfilesMarker + "\nd /run/iormesh 0755 root root -\nf " + FollowLock + " 0600 root root -\n"
}
