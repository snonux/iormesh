package ctlhome

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// userHome points HOME at a fresh directory, with no variable that moves
// anything.
func userHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	for k, v := range map[string]string{"HOME": h, "XDG_CONFIG_HOME": "", "IORMESH_HOME": ""} {
		t.Setenv(k, v)
	}
	return h
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
}

// TestDir: ~/.iormesh, or $IORMESH_HOME if it is a valid home.
func TestDir(t *testing.T) {
	h := userHome(t)
	if got, err := File(Registry); err != nil || got != filepath.Join(h, ".iormesh", "servers.yaml") {
		t.Errorf("default %q, %v", got, err)
	}
	t.Setenv("IORMESH_HOME", "/srv/mesh/")
	if got, err := File(Store); err != nil || got != "/srv/mesh/store" {
		t.Errorf("overridden %q, %v", got, err)
	}
	for _, bad := range []string{"mesh", "/", "/usr", "/a/../b", "/a b"} {
		t.Setenv("IORMESH_HOME", bad)
		if got, err := Dir(); err == nil || !strings.Contains(err.Error(), "IORMESH_HOME") {
			t.Errorf("IORMESH_HOME=%q gave %q, %v; want it refused by name", bad, got, err)
		}
	}
}

// TestOldFiles: a file missing in the home and present at its old place
// stops the command, with every command that moves the files; nothing is
// moved, and a file already in the home is neither listed nor asked for.
func TestOldFiles(t *testing.T) {
	h := userHome(t)
	for _, f := range []string{".config/iormesh/servers.yaml", ".config/iormesh/minisign.pub",
		".local/share/iormesh/services.db", ".local/share/iormesh/hosts.json", ".local/share/iormesh/traces/p/h/a.parquet",
		".iormesh/minisign.pub"} {
		touch(t, filepath.Join(h, f))
	}
	_, err := File(Registry)
	if !errors.Is(err, ErrOldFiles) {
		t.Fatalf("got %v, want ErrOldFiles", err)
	}
	for _, want := range []string{
		"mkdir -p -m 0700 " + h + "/.iormesh",
		"mv " + h + "/.config/iormesh/servers.yaml " + h + "/.iormesh/servers.yaml",
		"mv " + h + "/.local/share/iormesh/services.db " + h + "/.iormesh/services.db",
		"mv " + h + "/.local/share/iormesh/traces " + h + "/.iormesh/store",
	} {
		if !strings.Contains(err.Error(), want+"\n") && !strings.HasSuffix(err.Error(), want) {
			t.Errorf("no line %q in:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "minisign.pub") {
		t.Errorf("the key is in the home already:\n%v", err)
	}
	if _, err := os.Stat(filepath.Join(h, ".config/iormesh/servers.yaml")); err != nil {
		t.Errorf("the old registry moved: %v", err)
	}
	for _, free := range []string{Key, Builds, Deployed} {
		if _, err := File(free); err != nil {
			t.Errorf("%s: %v, but no old copy is missing in the home", free, err)
		}
	}
	// The host pins are found beside the database: a home with the database
	// alone would lose them without a word.
	touch(t, filepath.Join(h, ".iormesh/services.db"))
	if _, err := File(Database); !errors.Is(err, ErrOldFiles) {
		t.Errorf("host pins left behind: %v, want ErrOldFiles", err)
	}
}

// TestOldFilesXDG: the old configuration followed $XDG_CONFIG_HOME, and a
// path the shell would split is quoted.
func TestOldFilesXDG(t *testing.T) {
	h := userHome(t)
	xdg := filepath.Join(h, "my config")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	touch(t, filepath.Join(xdg, "iormesh", "servers.yaml"))
	if _, err := File(Registry); err == nil || !strings.Contains(err.Error(), "mv '"+xdg+"/iormesh/servers.yaml' ") {
		t.Errorf("got %v", err)
	}
}
