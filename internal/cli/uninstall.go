package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/release"
)

// uninstall stops every iormesh unit, then removes what iormesh installed
// and wrote in its home. It takes no path: the home is the environment's
// or the binary's own, and only the names below are removed there, so no
// call turns into "delete any tree as root". It never touches a sudoers
// file (decision #78), not even the rule a bootstrap up to 0.5.0
// installed.
func (c control) uninstall(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	tmpfiles := ""
	if home.Home == hostlayout.Default { // the only home releases up to 0.5.0 had
		tmpfiles = hostlayout.OldTmpfilesFile
	}
	return c.uninstallFrom(ctx, string(home.Home), tmpfiles)
}

// uninstallFrom is uninstall over the home root (a temporary directory in
// tests). Every unit is stopped first, so each running tracer publishes its
// last segment before the traces go. A unit that will not stop stops the
// uninstall: removing the binary under a live tracer would leave it
// running with no way to reach it by name. tmpfiles is the old
// systemd-tmpfiles file to clean up, "" for none.
func (c control) uninstallFrom(ctx context.Context, root, tmpfiles string) error {
	projects, err := listUnits(ctx, c.sys)
	if err != nil {
		return err
	}
	for _, p := range projects {
		unit := unitPrefix + p + unitSuffix
		if err := stopUnit(ctx, c.sys, unit); err != nil {
			return fmt.Errorf("uninstall: %w", err)
		}
		_, _ = fmt.Fprintf(c.stdout, "iormesh: stopped %s\n", unit)
	}
	if err := c.removeHome(root); err != nil {
		return fmt.Errorf("uninstall: %w", err)
	}
	if tmpfiles == "" {
		return nil
	}
	return c.removeTmpfiles(tmpfiles)
}

// homeEntry is one directory iormesh makes in its home, and which of its
// entries are iormesh's.
type homeEntry struct {
	name string
	ours func(d *os.Root, e fs.DirEntry) bool
}

// homeEntries are all of them, in the order uninstall empties them: bin/
// last, so an uninstall that failed half-way can be run again.
var homeEntries = []homeEntry{
	{"spool", ourSpool},
	{"traces", ourTraces},
	{"staging", ourStaged},
	{"lib", ourFile(release.AgentFile, upgradeTemp)},
	{"run", ourFile("follow.lock")},
	{"etc", ourFile("minisign.pub", ".minisign.pub.new", "confined-follow-local")},
	{"bin", ourFile("iormesh", ".iormesh.new", upgradeTemp)},
}

// ourFile is a homeEntry.ours for regular files of these names; a name
// ending in * stands for every name with that prefix.
func ourFile(names ...string) func(*os.Root, fs.DirEntry) bool {
	return func(_ *os.Root, e fs.DirEntry) bool {
		return e.Type().IsRegular() && slices.ContainsFunc(names, func(n string) bool {
			prefix, glob := strings.CutSuffix(n, "*")
			return e.Name() == n || glob && strings.HasPrefix(e.Name(), prefix)
		})
	}
}

// ourStaged admits what bootstrap and deploy push (release names, each
// with its signature) and rsync's temporary names for them.
func ourStaged(_ *os.Root, e fs.DirEntry) bool {
	name := strings.TrimPrefix(e.Name(), ".")
	return e.Type().IsRegular() && (strings.HasPrefix(name, "iormesh-") || strings.HasPrefix(name, "minisign.pub"))
}

// ourTraces admits a session's project directory: this user's (root's),
// named by a project label, with the writer's lock or a state in it.
func ourTraces(d *os.Root, e fs.DirEntry) bool {
	if !ownDirEntry(d, e) {
		return false
	}
	for _, f := range []string{".lock", StateFile} {
		if _, err := d.Lstat(e.Name() + "/" + f); err == nil {
			return true
		}
	}
	return false
}

// ourSpool admits a project's spool: this user's, with a spool's mode.
func ourSpool(d *os.Root, e fs.DirEntry) bool {
	fi, err := e.Info()
	return err == nil && ownDirEntry(d, e) && fi.Mode()&(fs.ModePerm|fs.ModeSticky) == agentspool.SpoolMode
}

// ownDirEntry reports whether e is a directory of this user named like a
// project.
func ownDirEntry(d *os.Root, e fs.DirEntry) bool {
	fi, err := d.Lstat(e.Name())
	if err != nil || !fi.IsDir() || !project.Valid(e.Name()) {
		return false
	}
	uid, ok := release.Owner(fi)
	return ok && uid == os.Geteuid()
}

// removeHome removes iormesh's own entries of the home at root and then
// root itself, if nothing else is left in it: a home may be shared, with
// the controller's files or with everything else in a user's directory
// (decision #79). What stays is named. Everything goes through descriptors
// that never leave root (os.Root), whatever links a user who may write
// there plants meanwhile.
func (c control) removeHome(root string) error {
	fi, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(c.stdout, "iormesh: nothing to remove: no %s\n", root)
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory (mode %v)", root, fi.Mode())
	}
	if err := (tracerHome{Home: hostlayout.Home(root), user: -1}).unmountSpool(); err != nil {
		return err
	}
	d, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	for _, e := range homeEntries {
		if err := c.removeEntry(d, root, e); err != nil {
			return err
		}
	}
	switch err := os.Remove(root); {
	case err == nil:
		_, _ = fmt.Fprintf(c.stdout, "iormesh: removed %s\n", root)
	case errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, fs.ErrExist):
		_, _ = fmt.Fprintf(c.stdout, "iormesh: removed iormesh from %s; kept the directory: it holds other files\n", root)
	default:
		return err
	}
	return nil
}

// removeEntry removes what is iormesh's in one directory of the home, and
// the directory if that empties it. A name that is no directory is not
// iormesh's.
func (c control) removeEntry(home *os.Root, root string, entry homeEntry) error {
	fi, err := home.Lstat(entry.name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		_, _ = fmt.Fprintf(c.stdout, "iormesh: left %s/%s: not a directory of iormesh's\n", root, entry.name)
		return nil
	}
	d, err := home.OpenRoot(entry.name)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	entries, err := fs.ReadDir(d.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !entry.ours(d, e) {
			continue
		}
		if err := d.RemoveAll(e.Name()); err != nil {
			return err
		}
	}
	err = home.Remove(entry.name)
	if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, fs.ErrExist) {
		_, _ = fmt.Fprintf(c.stdout, "iormesh: left %s/%s: it holds files that are not iormesh's\n", root, entry.name)
		return nil
	}
	return err
}

// maxTmpfilesSize bounds what uninstall reads of the tmpfiles lines: a
// bootstrap's were three short lines.
const maxTmpfilesSize = 4 << 10

// removeTmpfiles removes the systemd-tmpfiles lines at path that a
// bootstrap up to 0.5.0 installed for the claims' lock file, which was in
// /run then (decisions #55 and #79): a regular file, not a symlink (read with
// O_NOFOLLOW by release.ReadFile), whose first line is
// hostlayout.TmpfilesMarker. The path is fixed, never the caller's:
// uninstall runs as root under sudo. Anything else there — a file
// configuration management laid down, a planted symlink — is left alone
// and reported. No file is nothing to do.
func (c control) removeTmpfiles(path string) error {
	data, err := release.ReadFile(path, maxTmpfilesSize, nil)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		_, _ = fmt.Fprintf(c.stdout, "iormesh: left %s: not the bootstrap's: %v\n", path, err)
		return nil
	}
	first, _, _ := strings.Cut(string(data), "\n")
	if first != hostlayout.TmpfilesMarker {
		_, _ = fmt.Fprintf(c.stdout, "iormesh: left %s: not installed by iormeshctl bootstrap\n", path)
		return nil
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("uninstall: %w", err)
	}
	_, _ = fmt.Fprintf(c.stdout, "iormesh: removed %s\n", path)
	return nil
}
