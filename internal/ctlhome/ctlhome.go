// Package ctlhome is the one source of the controller's default paths: all
// of iormeshctl's files lie flat in one directory, ~/.iormesh or
// $IORMESH_HOME (docs/decisions.md #79). Releases up to 0.5.0 kept them in
// ~/.config/iormesh and ~/.local/share/iormesh; nothing is ever moved from
// there, but a command that would go on as if the files did not exist stops
// and prints the commands that move them.
package ctlhome

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"git.buetow.org/iormesh/internal/hostlayout"
)

// The names in the home that more than one package needs. A tracer's home
// may be the same directory: none of the names may be one of its entries
// (bin, etc, lib, traces, spool, run, staging), so the collected traces are
// store/.
const (
	Registry = "servers.yaml"
	Routes   = "routes.yaml"
	Key      = "minisign.pub"
	Database = "services.db"
	Deployed = "deployed.json"
	Pins     = "hosts.json"
	Snapshot = "routes-discovered.json"
	Store    = "store"
	Builds   = "builds"
	// Opened holds copies of the archived source files opened in an editor.
	Opened = "opened"
)

// ErrOldFiles: a file is missing in the home but there in the directories
// of releases up to 0.5.0.
var ErrOldFiles = errors.New("the controller's files are still where releases up to 0.5.0 kept them")

// oldFile is where a file of the home was; companion is the file whose
// default path the caller derives its path from, "" for none.
type oldFile struct {
	name, old string
	data      bool // under ~/.local/share/iormesh, else ~/.config/iormesh
	companion string
}

// oldFiles are all of them. SQLite's side files belong to the database: left
// behind, they would lose what it had not written back.
var oldFiles = []oldFile{
	{name: Registry, old: Registry},
	{name: Routes, old: Routes, companion: Registry},
	{name: Key, old: Key},
	{name: Database, old: Database, data: true},
	{name: Database + "-wal", old: Database + "-wal", data: true, companion: Database},
	{name: Database + "-shm", old: Database + "-shm", data: true, companion: Database},
	{name: Database + "-journal", old: Database + "-journal", data: true, companion: Database},
	{name: Pins, old: Pins, data: true, companion: Database},
	{name: Snapshot, old: Snapshot, data: true, companion: Database},
	{name: Deployed, old: Deployed, data: true},
	{name: Store, old: "traces", data: true},
	{name: Builds, old: Builds, data: true},
}

// Dir is the controller's home: $IORMESH_HOME, held to the rules of a
// tracer's (hostlayout.Parse), or ~/.iormesh on every platform. What writes
// into it makes it, 0700.
func Dir() (string, error) {
	if v := os.Getenv(hostlayout.Env); v != "" {
		h, err := hostlayout.Parse(v)
		if err != nil {
			return "", fmt.Errorf("%s: %w", hostlayout.Env, err)
		}
		return string(h), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("iormeshctl's home: %w", err)
	}
	return filepath.Join(home, ".iormesh"), nil
}

// File is the default path of name, one of the constants above, in the
// home. It fails with ErrOldFiles when name (or a file kept beside it) is
// missing there and still at its old place.
func File(name string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	var left []oldFile // every file to move, whoever asked
	stop := false
	for _, f := range oldFiles {
		if exists(filepath.Join(dir, f.name)) || !exists(f.oldPath()) {
			continue
		}
		left = append(left, f)
		stop = stop || f.name == name || f.companion == name
	}
	if stop {
		return "", fmt.Errorf("%w; move them, then run the command again:\n%s", ErrOldFiles,
			moveCommands(dir, left))
	}
	return filepath.Join(dir, name), nil
}

// oldPath is f's path in releases up to 0.5.0: $XDG_CONFIG_HOME moved the
// first directory, nothing the second.
func (f oldFile) oldPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	switch {
	case f.data:
		base = filepath.Join(home, ".local", "share")
	case base == "":
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "iormesh", f.old)
}

// moveCommands are the shell commands that move files into dir, one per
// line; iormeshctl indents the lines (errLines).
func moveCommands(dir string, files []oldFile) string {
	lines := []string{"mkdir -p -m 0700 " + quote(dir)}
	for _, f := range files {
		lines = append(lines, "mv "+quote(f.oldPath())+" "+quote(filepath.Join(dir, f.name)))
	}
	return strings.Join(lines, "\n")
}

// quote makes s one word of a POSIX shell.
func quote(s string) string {
	if strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// exists reports whether path names anything.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
