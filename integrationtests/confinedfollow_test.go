package integrationtests

// Root's setting for confined sessions end to end (decision #59, task
// yq4): the real tracer, run as the unit's run of a start
// (IORMESH_CONFINED_UNIT=1), follows local peers only where the setting
// file says "on" and it and its directories are root's alone. The test
// never writes /etc: IORMESH_TEST_CONFINED_FOLLOW points the run at a
// setting file in a directory the test makes, which a run not through the
// sudoers rule accepts and announces as TEST ONLY. The target is a sleep
// the test starts, which has no connection, so the session follows
// nothing of the machine; the claims' lock is a test file too. The trace
// goes to the pinned /opt/iormesh/traces/<project>, which a confined run
// requires, and is removed again (pinnedTraceDir).

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/claims"
)

const (
	confinedUnitEnv   = "IORMESH_CONFINED_UNIT"
	confinedFollowEnv = "IORMESH_TEST_CONFINED_FOLLOW"
)

// TestConfinedFollowSetting: with the test's root-owned setting saying
// "on" the confined run follows and names the setting; made
// group-writable, owned by another uid, reached through a symlink, saying
// something else or missing, it does not, and says why.
func TestConfinedFollowSetting(t *testing.T) {
	requireTracepoints(t, m1Tracepoints...) // root, too: the setting must be root's
	bin := absPath(t, tracerBinaryDefault)
	dir, err := os.MkdirTemp("/tmp", "iormesh-confined-follow-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	file := filepath.Join(dir, "setting")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range confinedFollowCases(t, file) {
		t.Run(c.name, func(t *testing.T) {
			c.prepare()
			path := file
			if c.symlink {
				path = link
			}
			out := confinedRun(t, bin, dir, path)
			if !strings.Contains(out, "iormesh: TEST ONLY: the confined sessions' following setting is "+path) {
				t.Errorf("no TEST ONLY line for %s:\n%s", path, out)
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("the start line does not say %q:\n%s", c.want, out)
			}
		})
	}
}

// confinedFollowCase is one state of the setting file and the start line
// the confined run must print for it.
type confinedFollowCase struct {
	name    string
	prepare func()
	symlink bool
	want    string
}

// confinedFollowCases are TestConfinedFollowSetting's states of file, each
// prepared from scratch by its own prepare.
func confinedFollowCases(t *testing.T, file string) []confinedFollowCase {
	write := func(content string, mode os.FileMode, uid int) func() {
		return func() {
			_ = os.Remove(file)
			if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(file, mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(file, uid, uid); err != nil {
				t.Fatal(err)
			}
		}
	}
	off := "not following local peers: under start or sudo only if root allows it in "
	return []confinedFollowCase{
		{"on", write("on\n", 0o644, 0), false,
			"following local peers (root allows it under start or sudo: " + file + "; -follow-local=false turns it off)"},
		{"group-writable", write("on\n", 0o664, 0), false, off + file + " (the file is writable by group or others)"},
		{"another uid", write("on\n", 0o644, 65534), false, off + file + " (the file is not root:root (65534:65534))"},
		{"symlink", write("on\n", 0o644, 0), true, off + filepath.Join(filepath.Dir(file), "link") + " (the file is a symlink)"},
		{"says off", write("off\n", 0o644, 0), false, off + file + ` (the file does not say "on")`},
		{"missing", func() { _ = os.Remove(file) }, false, off + file + " (the file is missing)"},
	}
}

// confinedRun runs the tracer as the unit's run of a start would, for a
// few seconds, tracing a sleep, with the setting at path, and returns its
// output. dir holds the claims' test lock file.
func confinedRun(t *testing.T, bin, dir, path string) string {
	t.Helper()
	sleeper := exec.Command("sleep", "600")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() })
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	project := "itest-" + hex.EncodeToString(b[:])
	pinnedTraceDir(t, project)
	// The percentage disk limit is off, as in TestSystemdUnit: the pinned
	// dir's partition may be over 90% on a developer's host.
	cmd := exec.Command(bin, "run", "-pid", strconv.Itoa(sleeper.Process.Pid), "-project", project,
		"-duration", "3s", "-disk-limit", "0")
	cmd.Env = append(withoutSudo(os.Environ()), confinedUnitEnv+"=1", confinedFollowEnv+"="+path,
		claims.TestLockEnv+"="+filepath.Join(dir, "follow.lock"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("confined run: %v:\n%s", err, out)
	}
	return string(out)
}

// withoutSudo drops sudo's variables, so the run is the unit's run of a
// start, as systemd starts it, and not a run through the sudoers rule.
func withoutSudo(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "SUDO_") {
			out = append(out, kv)
		}
	}
	return out
}
