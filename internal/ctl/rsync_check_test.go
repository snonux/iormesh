package ctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
)

// fakeRsync puts an rsync whose --version prints version (its lines)
// first in PATH, and switches the fixture to the production check
// (federate.CheckFetchRsync), which the other tests leave out.
func (f *deployFixture) fakeRsync(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '" + strings.ReplaceAll(version, "\n", "' '") + "'\n"
	writeFile(t, filepath.Join(dir, "rsync"), []byte(script), 0o700)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	f.e.rsync = federate.CheckFetchRsync
}

// assertOldRsyncLine checks stderr holds the line a too old controller
// rsync gets, once, naming the version found.
func assertOldRsyncLine(t *testing.T, stderr, found string) {
	t.Helper()
	for _, want := range []string{"controller rsync " + found, "3.2.4", "--fsync", "guide ch. 2"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q lacks %q", stderr, want)
		}
	}
	if n := strings.Count(stderr, "controller rsync"); n != 1 {
		t.Errorf("stderr names the rsync %d times, want once: %q", n, stderr)
	}
}

// TestCollectRefusesOldRsync: an rsync without --fsync fails the collect
// once, in one line, before any host is contacted — not once per host
// with rsync's own "unrecognized option" (task jv4). macOS's 2.6.9 and
// openrsync's version line are refused the same way.
func TestCollectRefusesOldRsync(t *testing.T) {
	for version, found := range map[string]string{
		"rsync  version 3.1.3  protocol version 31":                      "3.1.3",
		"rsync  version 2.6.9  protocol version 29":                      "2.6.9",
		"openrsync: protocol version 29\nrsync version 2.6.9 compatible": "2.6.9",
	} {
		f := newDeployFixture(t)
		f.fakeRsync(t, version)
		if code := f.run("collect"); code != exitError {
			t.Fatalf("%s: exit %d: %s", version, code, f.stderr)
		}
		assertOldRsyncLine(t, f.stderr.String(), found)
		if strings.Count(f.stderr.String(), "\n") != 1 {
			t.Errorf("stderr is not one line: %q", f.stderr)
		}
		checkLog(t, f.log)
	}
}

// TestCollectAcceptsRsync: the floor itself and a newer rsync pass, and
// the collect then runs as without the check.
func TestCollectAcceptsRsync(t *testing.T) {
	for _, version := range []string{"rsync  version 3.2.4  protocol version 31",
		"rsync  version 3.4.1  protocol version 32"} {
		f := newDeployFixture(t)
		f.fakeRsync(t, version)
		f.mustRun(t, "collect", "app2")
		checkLog(t, f.log, [][]string{probeCall("app2")}, f.collectLog("app2", "shop"))
	}
}

// TestCollectUnreadableRsync: version output the check cannot read is
// quoted, not guessed at, and nothing is contacted.
func TestCollectUnreadableRsync(t *testing.T) {
	f := newDeployFixture(t)
	f.fakeRsync(t, "somersync 7")
	if code := f.run("collect"); code != exitError ||
		!strings.Contains(f.stderr.String(), `cannot read a version from "somersync 7"`) {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	checkLog(t, f.log)
}

// TestEnsureChecksRsync: ensure collects from each host, so a too old
// rsync fails it before a status is read or a tracer started.
func TestEnsureChecksRsync(t *testing.T) {
	f := newDeployFixture(t)
	f.fakeRsync(t, "rsync  version 3.2.3  protocol version 31")
	if code := f.run("ensure"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	assertOldRsyncLine(t, f.stderr.String(), "3.2.3")
	checkLog(t, f.log)
}

// TestRefreshChecksRsync: refresh's collect fails on a too old rsync
// with no host contacted; as after any failed collect it still builds
// what the store has (here nothing) and repeats the cause in its error.
func TestRefreshChecksRsync(t *testing.T) {
	f := newDeployFixture(t)
	root := t.TempDir()
	f.e.servicedb = func() (string, error) { return filepath.Join(root, "services.db"), nil }
	f.e.builds = func() (string, error) { return filepath.Join(root, "builds"), nil }
	f.fakeRsync(t, "rsync  version 3.2.3  protocol version 31")
	if code := f.run("refresh"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	stderr := f.stderr.String()
	if !strings.Contains(stderr, "controller rsync 3.2.3") || !strings.Contains(stderr, "building what the store has") ||
		strings.Contains(stderr, "collect failed on") {
		t.Errorf("stderr: %s", stderr)
	}
	checkLog(t, f.log)
}

// TestRmChecksRsync: rm checks the controller's rsync only once a fetch
// is certain — a published ready/ to sync, or a live session whose stop
// publishes one — and then before anything is stopped or fetched, with
// the registry as it was, -force or not (-force does not excuse a failed
// sync). A host that is gone is still forgotten: that path needs no
// rsync.
func TestRmChecksRsync(t *testing.T) {
	for _, live := range []bool{false, true} {
		for _, args := range [][]string{{"rm", "app2"}, {"rm", "-force", "app2"}} {
			f := newDeployFixture(t)
			f.fakeRsync(t, "rsync  version 3.2.3  protocol version 31")
			if live {
				f.answers["app2 systemctl show"] = reply{out: "active\n"}
			}
			if code := f.run(args...); code != exitError {
				t.Fatalf("%v live=%v: exit %d: %s", args, live, code, f.stderr)
			}
			assertOldRsyncLine(t, f.stderr.String(), "3.2.3")
			if !strings.Contains(f.stderr.String(), "registry unchanged") {
				t.Errorf("stderr: %s", f.stderr)
			}
			for _, c := range f.log {
				if line := strings.Join(c, " "); c[1] == "fetch" || strings.Contains(line, " stop ") ||
					strings.Contains(line, "uninstall") {
					t.Errorf("%v live=%v: ran %q after the rsync check failed", args, live, line)
				}
			}
		}
	}
	f := newDeployFixture(t)
	f.fakeRsync(t, "rsync  version 3.2.3  protocol version 31")
	f.answers["app2 true"] = reply{err: errors.New("ssh: connect: no route to host")}
	f.mustRun(t, "rm", "app2")
	if !strings.Contains(f.stderr.String(), "dropping it from the registry only") {
		t.Errorf("stderr: %s", f.stderr)
	}
}

// TestRmWithoutFetchNeedsNoRsync: a host with the tracer but no live
// session and no ready/ has nothing to fetch, so rm uninstalls and
// unregisters it whatever the controller's rsync is (task jv4 review:
// the check must not refuse an rm that never runs rsync).
func TestRmWithoutFetchNeedsNoRsync(t *testing.T) {
	f := newDeployFixture(t)
	f.fakeRsync(t, "rsync  version 3.1.3  protocol version 31")
	f.answers["app2 test -d "] = reply{err: exitStatus(t, 1)}
	if code := f.run("rm", "app2"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	if !strings.Contains(f.stdout.String(), "removed app2") || strings.Contains(f.stderr.String(), "controller rsync") {
		t.Errorf("stdout: %s\nstderr: %s", f.stdout, f.stderr)
	}
}

// TestFetchReadyOnlyForHosts: the check runs once when a target is
// fetched with rsync, and not at all for pod entries (kubectl exec) or
// where the environment has none (tests with a fake transport).
func TestFetchReadyOnlyForHosts(t *testing.T) {
	calls := 0
	bad := errors.New("old")
	e := env{rsync: func(context.Context) error { calls++; return bad }}
	pod := collectTarget{host: "kind/shop/web", pod: &podEntry{}}
	if err := e.fetchReady(context.Background(), []collectTarget{pod, pod}); err != nil || calls != 0 {
		t.Errorf("pods only: err %v, %d calls", err, calls)
	}
	if err := e.fetchReady(context.Background(), nil); err != nil || calls != 0 {
		t.Errorf("no targets: err %v, %d calls", err, calls)
	}
	err := e.fetchReady(context.Background(), []collectTarget{pod, {host: "app1"}, {host: "app2"}})
	if !errors.Is(err, bad) || calls != 1 {
		t.Errorf("hosts: err %v, %d calls", err, calls)
	}
	if err := (env{}).fetchReady(context.Background(), []collectTarget{{host: "app1"}}); err != nil {
		t.Errorf("no check configured: %v", err)
	}
}
