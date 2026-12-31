package ctl

import (
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"git.buetow.org/iormesh/internal/site"
)

// `iormeshctl open [-project P]... [-namespace NS] [-windowed]`
// (docs/milestones.md M5 "Interactive explorer", decision #11): open the
// newest local site of the projects' build — or of their -namespace or
// windowed build, task hk4 — in the desktop's browser. It prints the page's
// path first, always — over SSH, or on a host without a desktop opener, that
// path is the whole answer (copy the folder, open it locally). open reads only
// the build output and starts no server.

// errNoOpener says no desktop opener is installed: the path printed is
// the result, not a failure.
var errNoOpener = errors.New("no opener")

// openCommand resolves the site and hands it to the opener.
func openCommand(args []string, e env) error {
	fs := newFlagSet("open", e.stderr)
	var f buildFlags
	addReadBuildFlags(fs, &f)
	if err := parseReadBuildFlags(fs, &f, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%w: open takes no arguments", errUsage)
	}
	index, err := latestSite(e, f)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(e.stdout, "site       %s\n", safe(index)); err != nil {
		return err
	}
	opener := e.opener
	if opener == nil {
		opener = func(string) error { return errNoOpener }
	}
	err = opener(index)
	if errors.Is(err, errNoOpener) {
		_, err = fmt.Fprintln(e.stdout, "no desktop opener (xdg-open, open) found: open the path above in a browser")
	}
	return err
}

// latestSite is the index.html the sites/latest link of f's projects'
// build points at: the full build's, or the -namespace or -windowed
// build's (buildFlags.key, the directory show and tui read too).
func latestSite(e env, f buildFlags) (string, error) {
	p, err := resolveShowPaths(e, f)
	if err != nil {
		return "", err
	}
	projects, err := buildProjects(p.store, f.projects)
	if err != nil {
		return "", err
	}
	root := filepath.Join(p.builds, f.key(projects), sitesDirName)
	index, err := site.Latest(root)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("open: no site of %s yet (iormeshctl build%s)", f.name(projects), f.rebuildArgs())
	}
	if err != nil {
		return "", fmt.Errorf("open: %w", err)
	}
	return index, nil
}

// systemOpener starts the desktop's opener on a saved site or a live URL
// without waiting for the browser. Use absolute paths to avoid options.
func systemOpener(path string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return errNoOpener
	}
	if !strings.HasPrefix(path, "http://127.0.0.1:") {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		path = abs
	}
	cmd := exec.Command(bin, path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open: %s: %w", name, err)
	}
	// Long-running controllers must reap each short-lived desktop launcher.
	go func() { _ = cmd.Wait() }()
	return nil
}
