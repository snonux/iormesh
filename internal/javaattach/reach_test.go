package javaattach

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// reachRig is a home with a jar and a spool below a directory of mode top,
// and a fake /proc whose JVM runs as euid with the groups gids.
func reachRig(t *testing.T, top os.FileMode, euid int, gids string) (a Attacher, dir, jar, spool string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "ops")
	jar, spool = filepath.Join(dir, "lib", "a.jar"), filepath.Join(dir, "spool", "p")
	for _, d := range []string{filepath.Dir(jar), spool} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	proc := filepath.Join(t.TempDir(), "7")
	if err := errors.Join(os.WriteFile(jar, nil, 0o644), os.Chmod(jar, 0o644), os.Chmod(spool, 0o733|os.ModeSticky),
		os.Mkdir(proc, 0o755), os.Chmod(dir, top)); err != nil {
		t.Fatal(err)
	}
	status := strings.Replace(statusOf(7, euid), "SigIgn:", "Groups:\t"+gids+"\nSigIgn:", 1)
	if err := errors.Join(os.WriteFile(filepath.Join(proc, "status"), []byte(status), 0o644),
		os.WriteFile(filepath.Join(proc, "maps"), []byte(jvmMaps), 0o644)); err != nil {
		t.Fatal(err)
	}
	return Attacher{ProcRoot: filepath.Dir(proc)}, dir, jar, spool
}

// TestReachable (decision #79): a JVM of another user is refused when a
// directory above the home shuts it out, and the error names the directory;
// its own user, a group that may enter and root pass.
func TestReachable(t *testing.T) {
	me, group := os.Geteuid(), strconv.Itoa(os.Getegid())
	other := me + 4242
	for name, tc := range map[string]struct {
		top  os.FileMode
		euid int
		gids string
		ok   bool
	}{
		"home directory 0700, another user": {0o700, other, "4242", false},
		"home directory 0750, its group":    {0o750, other, "4242 " + group, true},
		"home directory 0750, no group":     {0o750, other, "4242", false},
		"open to all":                       {0o755, other, "4242", true},
		"the owner":                         {0o700, me, "4242", true},
		"root":                              {0o700, 0, "0", true},
	} {
		a, dir, jar, spool := reachRig(t, tc.top, tc.euid, tc.gids)
		openParents(t, dir)
		err := a.Reachable(7, jar, spool)
		if tc.ok != (err == nil) {
			t.Errorf("%s: %v, want ok %v", name, err, tc.ok)
		}
		if err != nil && (!errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), dir+" (mode 0")) {
			t.Errorf("%s: %q does not name %s", name, err, dir)
		}
	}
}

// openParents skips a test whose temporary directory is itself closed to
// other users, above what the test controls.
func openParents(t *testing.T, dir string) {
	t.Helper()
	if err := ReachableByAll(filepath.Dir(dir)); err != nil {
		t.Skipf("the temporary directory cannot be entered by others: %v", err)
	}
}

// TestReachableNotAJVM: what is no JVM, or gone, is the load's to name.
func TestReachableNotAJVM(t *testing.T) {
	a, _, jar, spool := reachRig(t, 0o700, os.Geteuid()+1, "1")
	if err := errors.Join(a.Reachable(8, jar, spool),
		os.WriteFile(filepath.Join(a.ProcRoot, "7", "maps"), nil, 0o644), a.Reachable(7, jar, spool)); err != nil {
		t.Error(err)
	}
}
