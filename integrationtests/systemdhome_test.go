package integrationtests

// A traced host's home of its own (decision #79) on the real systemd: the
// tracer installed in another directory than /opt/iormesh keeps everything
// there, with nothing but its own path to tell it, and uninstall takes away
// what it made and nothing else. The home is a directory the test makes
// beside the default one, which is never touched; the project is unique to
// the run and the unit is stopped in t.Cleanup whatever happens. uninstall
// stops every iormesh unit of the host, so the test skips where one runs, and
// is not parallel: the others wait until it is done.

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestSystemdOtherHome: start from HOME/bin/iormesh without IORMESH_HOME
// writes its trace and its spool, a tmpfs, in that home; status and stop
// find the session there; uninstall unmounts the spool and leaves only the
// foreign file.
func TestSystemdOtherHome(t *testing.T) {
	requireTracepoints(t, m1Tracepoints...)
	requireNoUnits(t)
	before := hasEntry(t, "/opt/iormesh")
	home := installedHome(t)
	bin := filepath.Join(home, "bin", "iormesh")
	project, unit := otherHomeUnit(t)
	sleeper := exec.Command("sleep", "600")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() })
	spool := filepath.Join(home, "spool", project)
	out := iormesh(t, bin, "start", "-pid", strconv.Itoa(sleeper.Process.Pid), "-project", project,
		"-duration", "10m", "-wait", "90s", "-disk-limit", "0", "-spool", spool)
	if !strings.Contains(out, "started "+unit) {
		t.Fatalf("start: %s", out)
	}
	if st := unitStatusOf(t, bin, project, filepath.Join(home, "traces")); st.State != "running" {
		t.Fatalf("status while running: %+v", st)
	}
	if !hasEntry(t, spool) || !strings.Contains(mounts(t), " "+home+"/spool ") {
		t.Errorf("no spool %s on a mount of its own", spool)
	}
	iormesh(t, bin, "stop", "-project", project)
	if ready, _ := filepath.Glob(filepath.Join(home, "traces", project, "ready", "*")); len(ready) == 0 {
		t.Errorf("no segment published in %s/traces", home)
	}
	requireNoUnits(t) // uninstall stops every unit of the host
	iormesh(t, bin, "uninstall")
	if strings.Contains(mounts(t), home) {
		t.Errorf("uninstall left a mount in %s", home)
	}
	left, err := os.ReadDir(home)
	if err != nil || len(left) != 1 || left[0].Name() != "servers.yaml" {
		t.Errorf("after uninstall: %v, %v; want only the foreign servers.yaml", left, err)
	}
	if hasEntry(t, "/opt/iormesh") != before {
		t.Error("the session made or removed /opt/iormesh")
	}
}

// installedHome makes a home with the built tracer in it, as bootstrap lays
// it down (the key's content does not matter: nothing is upgraded), and a
// file that is not the tracer's.
func installedHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("/opt", "iormesh-itest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command("umount", "-l", filepath.Join(home, "spool")).Run()
		if err := os.RemoveAll(home); err != nil {
			t.Errorf("remove the test's home: %v", err)
		}
	})
	data, err := os.ReadFile(absPath(t, tracerBinaryDefault))
	if err != nil {
		t.Fatal(err)
	}
	mustDo(t, os.Chmod(home, 0o755), os.Mkdir(filepath.Join(home, "bin"), 0o755), os.Mkdir(filepath.Join(home, "etc"), 0o755),
		os.WriteFile(filepath.Join(home, "bin", "iormesh"), data, 0o755),
		os.WriteFile(filepath.Join(home, "etc", "minisign.pub"), []byte("test\n"), 0o644),
		os.WriteFile(filepath.Join(home, "servers.yaml"), []byte("servers: []\n"), 0o600))
	return home
}

// requireNoUnits skips the test while a session of someone else's runs.
func requireNoUnits(t *testing.T) {
	t.Helper()
	out, err := exec.Command("systemctl", "list-units", "--no-legend", "--plain", "--state=active,activating",
		"iormesh-*.service").Output()
	if err != nil || len(out) > 0 {
		t.Skipf("an iormesh unit is active, which uninstall would stop (%v): %s", err, out)
	}
}

// mustDo fails the test on the first error of calls run in argument order.
func mustDo(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

// hasEntry reports whether path is there.
func hasEntry(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// mounts is the mount table.
func mounts(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("/proc/thread-self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
