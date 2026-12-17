package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"git.buetow.org/iormesh/internal/hostlayout"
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
// running with no way to reach it by name. After that one failure does not
// keep the rest from going. tmpfiles is the old systemd-tmpfiles file to
// clean up, "" for none.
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
	err = c.removeHome(root)
	if tmpfiles != "" {
		err = errors.Join(err, c.removeTmpfiles(tmpfiles))
	}
	if err != nil {
		return fmt.Errorf("uninstall: %w", err)
	}
	return nil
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
		return err
	}
	_, _ = fmt.Fprintf(c.stdout, "iormesh: removed %s\n", path)
	return nil
}
