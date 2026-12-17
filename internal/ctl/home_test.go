package ctl

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestControllerHome (decision #79): the controller's default files live
// in ~/.iormesh, or in $IORMESH_HOME, made 0700 on the first write.
func TestControllerHome(t *testing.T) {
	for _, override := range []bool{false, true} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", "")
		dir := filepath.Join(home, ".iormesh")
		t.Setenv("IORMESH_HOME", "")
		if override {
			dir = filepath.Join(home, "elsewhere")
			t.Setenv("IORMESH_HOME", dir)
		}
		var out, errOut bytes.Buffer
		if code := run([]string{"add", "-project", "shop", "-pattern", "x", "app1"}, defaultEnv(&out, &errOut)); code != exitOK {
			t.Fatalf("exit %d: %s", code, &errOut)
		}
		if _, err := os.Stat(filepath.Join(dir, "servers.yaml")); err != nil {
			t.Errorf("override %v: %v", override, err)
		}
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("override %v: home %v, %v; want 0700", override, fi, err)
		}
	}
}

// The default tracer home's paths, spelled out: they are what existing
// hosts, sudoers rules and registries hold.
const (
	installedTracer   = "/opt/iormesh/bin/iormesh"
	installedAgent    = "/opt/iormesh/lib/iormesh-agent.jar"
	confinedTraceDir  = "/opt/iormesh/traces"
	confinedSpoolRoot = "/opt/iormesh/spool"
)

// otherHome registers app3 with a home of its own.
const otherHome = "/home/ops/mesh"

// otherTracer is how that host's tracer is run.
var otherTracer = []string{"app3", "run", "sudo", "-n", "env", "IORMESH_HOME=" + otherHome, otherHome + "/bin/iormesh"}

// TestCommandsUseTheHostsHome (decision #79): deploy, status, collect and rm
// find everything of a host in the registry entry's home, and no call names
// the default one.
func TestCommandsUseTheHostsHome(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "x", "-home", otherHome+"/", "app3",
		"-spool", otherHome+"/spool/shop", "-agent", otherHome+"/lib/iormesh-agent.jar")
	for name, c := range map[string]struct {
		args []string
		want [][]string
	}{
		"deploy": {[]string{"deploy", "-dist", f.dist, "app3"}, [][]string{
			call("app3", "run", "test", "-x", otherHome+"/bin/iormesh"), stagingCall("app3", otherHome+"/staging"),
			slices.Concat(otherTracer, []string{"upgrade", otherHome + "/staging/iormesh-linux-amd64"}),
			slices.Concat(otherTracer, []string{"status", "-project", "shop"})}},
		"status": {[]string{"status", "app3"}, [][]string{slices.Concat(otherTracer, []string{"status", "-json"})}},
		"collect": {[]string{"collect", "app3"}, [][]string{
			call("app3", "run", "test", "-d", otherHome+"/traces/shop/ready")}},
	} {
		checkHomeCalls(t, f, name, c.args, c.want)
	}
	// Last: rm unregisters the host.
	checkHomeCalls(t, f, "rm", []string{"rm", "app3"}, [][]string{
		call("app3", "run", "test", "-x", otherHome+"/bin/iormesh"),
		call("app3", "run", "test", "-d", otherHome+"/traces"), slices.Concat(otherTracer, []string{"uninstall"})})
}

// checkHomeCalls runs args and wants each of want among the calls, and none
// that names the default home.
func checkHomeCalls(t *testing.T, f *deployFixture, name string, args []string, want [][]string) {
	t.Helper()
	code := f.run(args...)
	if code != exitOK && name != "status" { // the fake tracer answers status with nothing
		t.Errorf("%s: exit %d: %s", name, code, f.stderr)
	}
	for _, w := range want {
		if !slices.ContainsFunc(f.log, func(l []string) bool { return slices.Equal(l, w) }) {
			t.Errorf("%s: no call %q in:\n%q", name, w, f.log)
		}
	}
	for _, l := range f.log {
		if strings.Contains(strings.Join(l, " "), "/opt/iormesh") {
			t.Errorf("%s: %q names the default home", name, l)
		}
	}
}

// TestAddHome: a bad home, another home for a registered host and the paths
// of another home are refused, the registry unchanged; a later project of
// the host inherits the home, and list shows it.
func TestAddHome(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "x", "-home", otherHome, "app3")
	before, err := os.ReadFile(f.registry)
	if err != nil {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"system directory":                {"-home", "/usr", "app4"},
		"clean path":                      {"-home", "/opt/../etc/x", "app4"},
		"has its home in " + otherHome:    {"-home", "/opt/iormesh", "app3"},
		"may only use " + otherHome:       {"app3", "-spool", "/opt/iormesh/spool/pay"},
		"use -spool /opt/iormesh/spool/p": {"app4", "-spool", "/run/iormesh/spool/pay"},
	} {
		if code := f.run(append([]string{"add", "-project", "pay", "-pattern", "x"}, args...)...); code == exitOK ||
			!strings.Contains(f.stderr.String(), want) {
			t.Errorf("add %q: exit %d, %q; want %q", args, code, f.stderr, want)
		}
	}
	if after, err := os.ReadFile(f.registry); err != nil || !bytes.Equal(before, after) {
		t.Errorf("a refused add changed the registry: %v\n%s", err, after)
	}
	f.mustRun(t, "add", "-project", "pay", "-pattern", "x", "app3", "-spool", otherHome+"/spool/pay")
	f.mustRun(t, "list")
	if !strings.Contains(f.stdout.String(), "home "+otherHome) {
		t.Errorf("list does not show the home:\n%s", f.stdout)
	}
}

// TestOldSpoolEntryRefused: an entry stored by a release up to 0.5.0 still
// loads, and deploy refuses it with the value to use, contacting nothing.
func TestOldSpoolEntryRefused(t *testing.T) {
	f := newDeployFixture(t)
	old := "servers:\n  - host: app1\n    projects:\n      - name: shop\n        target:\n          pattern: x\n" +
		"        flags: [-spool, /run/iormesh/spool/shop, -agent, /opt/iormesh/lib/iormesh-agent.jar]\n"
	writeFile(t, f.registry, []byte(old), 0o600)
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError ||
		!strings.Contains(f.stderr.String(), "use -spool /opt/iormesh/spool/shop") || len(f.log) != 0 {
		t.Errorf("exit %d, %q, calls %q", code, f.stderr, f.log)
	}
}

// TestOldFilesPrintable: the commands that move the files of a release up
// to 0.5.0 come out one per line, ready to paste, and nothing is moved.
func TestOldFilesPrintable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("IORMESH_HOME", "")
	old := filepath.Join(home, ".config", "iormesh")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(old, "servers.yaml"), []byte("servers: []\n"), 0o600)
	var out, errOut bytes.Buffer
	if code := run([]string{"list"}, defaultEnv(&out, &errOut)); code != exitError {
		t.Errorf("exit %d, want %d: an empty registry was listed: %s", code, exitError, &out)
	}
	want := "\n  mkdir -p -m 0700 " + home + "/.iormesh\n  mv " + old + "/servers.yaml " + home + "/.iormesh/servers.yaml\n"
	if !strings.Contains(errOut.String(), want) {
		t.Errorf("stderr %q\nlacks %q", &errOut, want)
	}
	if _, err := os.Stat(filepath.Join(home, ".iormesh")); err == nil {
		t.Error("the new home was made")
	}
}
