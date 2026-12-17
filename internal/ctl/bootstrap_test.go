package ctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
)

// The bootstrap tests run on deploy's fixture: a registered app1, a
// signed dist/ and a pinned key, and the fake transport. No test reaches
// a host.

// newBootstrapFixture is deploy's fixture answering like a healthy amd64
// host whose SSH user has sudo without a password, not bootstrapped yet.
func newBootstrapFixture(t *testing.T) *deployFixture {
	t.Helper()
	f := newDeployFixture(t)
	f.answers["app1 test -e "+installedTracer] = reply{err: exitStatus(t, 1)}
	return f
}

// sha256Hex is the hex SHA-256 of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// pinnedKeyText is the fixture's pinned key as bootstrap stages it.
func pinnedKeyText(t *testing.T, f *deployFixture) []byte {
	t.Helper()
	path, _ := f.e.releaseKey()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

// sudoRun is an expected run of argv under the SSH user's sudo -n.
func sudoRun(host string, argv ...string) []string {
	return call(host, "run", slices.Concat([]string{"sudo", "-n"}, argv)...)
}

// placeLog is the calls installing one staged file at dest, checked.
func placeLog(host, staged, dest, mode, sum string) [][]string {
	tmp := filepath.Dir(dest) + "/." + filepath.Base(dest) + ".new"
	return [][]string{
		sudoRun(host, "install", "-o", "root", "-g", "root", "-m", mode, staged, tmp),
		sudoRun(host, "sh", "-c", hashCheck, "sh", tmp, sum),
		sudoRun(host, "mv", "-f", "-T", tmp, dest),
	}
}

// TestBootstrapApplyArgv pins task qh4's -apply: the exact call sequence,
// the home made before anything is pushed into it, every privileged step
// under the SSH user's sudo -n, each installed file checked against the
// SHA-256 of the bytes the controller verified before it is renamed into
// place, the tracer's own upgrade check, and the installed tracer run
// last. No step names a sudoers file (decision #78).
func TestBootstrapApplyArgv(t *testing.T) {
	f := newBootstrapFixture(t)
	f.mustRun(t, "bootstrap", "-apply", "-dist", f.dist, "app1")
	checkLog(t, f.log, bootstrapLog(t, f, hostlayout.Default, sudoTr))
}

// TestBootstrapOtherHome (decision #79): a host added with -home gets
// every file in that directory, and its tracer is told the home through
// sudo, which drops the caller's variables.
func TestBootstrapOtherHome(t *testing.T) {
	f := newBootstrapFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "x", "-home", "/home/ops/mesh", "app3")
	f.answers["app3 test -e /home/ops/mesh/bin/iormesh"] = reply{err: exitStatus(t, 1)}
	f.mustRun(t, "bootstrap", "-apply", "-dist", f.dist, "app3")
	want := bootstrapLog(t, f, "/home/ops/mesh",
		[]string{"sudo", "-n", "env", "IORMESH_HOME=/home/ops/mesh", "/home/ops/mesh/bin/iormesh"})
	for i := range want {
		want[i][0] = "app3"
	}
	checkLog(t, f.log, want)
	if strings.Contains(fmt.Sprint(f.log), "/opt/iormesh") {
		t.Errorf("a step names the default home: %q", f.log)
	}
}

// bootstrapLog is the call sequence of a bootstrap -apply of app1 into home,
// whose installed tracer is run with the prefix tracer.
func bootstrapLog(t *testing.T, f *deployFixture, home hostlayout.Home, tracer []string) [][]string {
	t.Helper()
	dir := string(home)
	staged := dir + "/staging"
	bin := staged + "/iormesh-linux-amd64"
	return slices.Concat([][]string{
		call("app1", "run", "uname", "-m"),
		call("app1", "run", "command", "-v", "rsync"),
		call("app1", "run", "command", "-v", "systemd-run"),
		sudoRun("app1", "true"),
		call("app1", "run", "test", "-e", dir+"/bin/iormesh"),
		sudoRun("app1", "mkdir", "-p", "-m", "0755", dir, dir+"/bin", dir+"/etc"),
		call("app1", "run", "id", "-u"),
		stagingCall("app1", staged),
		call("app1", "push", staged, "iormesh-linux-amd64", "iormesh-linux-amd64.minisig", "minisign.pub"),
		sudoRun("app1", "sh", "-c", rootsAlone, "sh", dir+"/bin", dir+"/etc"),
	},
		placeLog("app1", staged+"/minisign.pub", dir+"/etc/minisign.pub", "0644", sha256Hex(pinnedKeyText(t, f))),
		placeLog("app1", bin, dir+"/bin/iormesh", "0755", sha256Hex([]byte("iormesh-linux-amd64"))),
		[][]string{call("app1", "run", slices.Concat(tracer, []string{"upgrade", bin})...),
			call("app1", "run", slices.Concat(tracer, []string{"status"})...)},
	)
}

// TestBootstrapApplyStagesVerifiedBytes: what -apply pushes is exactly
// the verified build, its signature and the pinned key — read back from
// the files the fake transport was handed.
func TestBootstrapApplyStagesVerifiedBytes(t *testing.T) {
	f := newBootstrapFixture(t)
	got := map[string][]byte{}
	f.e.transport = func(host string) (federate.Transport, error) {
		return pushCapture{fakeTransport: f.transport(host), got: got}, nil
	}
	f.mustRun(t, "bootstrap", "-apply", "-dist", f.dist, "app1")
	sig, err := os.ReadFile(filepath.Join(f.dist, "iormesh-linux-amd64.minisig"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{
		"iormesh-linux-amd64":         []byte("iormesh-linux-amd64"),
		"iormesh-linux-amd64.minisig": sig,
		"minisign.pub":                pinnedKeyText(t, f),
	} {
		if string(got[name]) != string(want) {
			t.Errorf("staged %s = %q, want %q", name, got[name], want)
		}
		delete(got, name)
	}
	if len(got) != 0 {
		t.Errorf("staged more than the install needs: %q", got)
	}
}

// pushCapture reads every pushed file as it is pushed (bootstrap removes
// its temporary copies afterwards).
type pushCapture struct {
	fakeTransport
	got map[string][]byte
}

func (p pushCapture) Push(ctx context.Context, dir string, files ...string) error {
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		p.got[filepath.Base(f)] = data
	}
	return p.fakeTransport.Push(ctx, dir, files...)
}

// TestBootstrapPrintsSteps: without -apply nothing is contacted, and the
// printed steps are -apply's own privileged steps, the staged files' exact
// content and the verified hashes, and none touches a sudoers file
// (decision #78) or anything outside the home (decision #79).
func TestBootstrapPrintsSteps(t *testing.T) {
	f := newBootstrapFixture(t)
	f.e.transport = func(string) (federate.Transport, error) {
		t.Fatal("bootstrap without -apply contacted the host")
		return nil, nil
	}
	f.mustRun(t, "bootstrap", "-dist", f.dist, "-arch", "arm64", "app1")
	out := f.stdout.String()
	for _, want := range []string{
		"scp " + filepath.Join(f.dist, "iormesh-linux-arm64") + " " +
			filepath.Join(f.dist, "iormesh-linux-arm64.minisig") + " app1:/opt/iormesh/staging/\n",
		"ssh app1 'sudo mkdir -p -m 0755 /opt/iormesh /opt/iormesh/bin /opt/iormesh/etc && " +
			"sudo install -d -o \"$(id -u)\" -g root -m 0700 /opt/iormesh/staging'\n",
		"sudo install -o root -g root -m 0755 /opt/iormesh/staging/iormesh-linux-arm64 " +
			"/opt/iormesh/bin/.iormesh.new\n",
		sha256Hex([]byte("iormesh-linux-arm64")),
		" > /opt/iormesh/staging/minisign.pub\n",
		"sudo -n /opt/iormesh/bin/iormesh upgrade /opt/iormesh/staging/iormesh-linux-arm64\n",
		"sudo -n /opt/iormesh/bin/iormesh status\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("printed steps lack %q:\n%s", want, out)
		}
	}
	for _, never := range []string{"sudoers", "visudo", "NOPASSWD", "tmpfiles", "/run/", "~"} {
		if strings.Contains(out, never) {
			t.Errorf("printed steps name %q:\n%s", never, out)
		}
	}
}

// TestBootstrapRefusals: each refusal names its cause and installs
// nothing — no push, no privileged install.
func TestBootstrapRefusals(t *testing.T) {
	for _, c := range []struct {
		name    string
		args    []string
		answers map[string]reply
		prep    func(*deployFixture)
		want    string
		code    int
	}{
		{name: "unregistered", args: []string{"-apply", "nope"}, want: "host not registered"},
		{name: "unregistered print", args: []string{"nope"}, want: "host not registered"},
		{name: "password sudo", args: []string{"-apply", "app1"},
			answers: map[string]reply{"app1 sudo -n true": {err: errors.New("sudo: a password is required")}},
			want:    "sudo without a password"},
		{name: "already bootstrapped", args: []string{"-apply", "app1"},
			answers: map[string]reply{"app1 test -e " + installedTracer: {}},
			want:    "already exists"},
		{name: "arch differs", args: []string{"-apply", "-arch", "arm64", "app1"}, want: "-arch arm64"},
		{name: "-user is gone", args: []string{"-user", "ops", "app1"}, want: "-user", code: exitUsage},
		{name: "bad -arch", args: []string{"-arch", "mips", "app1"}, want: "-arch", code: exitUsage},
		{name: "two hosts", args: []string{"app1", "app2"}, want: "exactly one HOST", code: exitUsage},
		{name: "unsigned build", args: []string{"-apply", "app1"},
			prep: func(f *deployFixture) { rm(t, filepath.Join(f.dist, "iormesh-linux-amd64.minisig")) },
			want: "nothing pushed"},
		{name: "unsigned build print", args: []string{"app1"},
			prep: func(f *deployFixture) { rm(t, filepath.Join(f.dist, "iormesh-linux-amd64.minisig")) },
			want: "minisig"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBootstrapFixture(t)
			for k, v := range c.answers {
				f.answers[k] = v
			}
			if c.prep != nil {
				c.prep(f)
			}
			code := f.run(append([]string{"bootstrap", "-dist", f.dist}, c.args...)...)
			want := c.code
			if want == 0 {
				want = exitError
			}
			if code != want || !strings.Contains(f.stderr.String(), c.want) {
				t.Errorf("exit %d, stderr %q; want exit %d and %q", code, f.stderr, want, c.want)
			}
			for _, l := range f.log {
				if l[1] == "push" || slices.Contains(l, "install") {
					t.Errorf("refused bootstrap still ran %q", l)
				}
			}
		})
	}
}

// TestHashCheckScript runs hashCheck with the local sh and sha256sum: it
// passes for the file's SHA-256 and fails for any other, including a name
// that would confuse sha256sum's own output.
func TestHashCheckScript(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("no sha256sum on this controller")
	}
	p := filepath.Join(t.TempDir(), "a b\\n")
	writeFile(t, p, []byte("tracer"), 0o644)
	if err := exec.Command("sh", "-c", hashCheck, "sh", p, sha256Hex([]byte("tracer"))).Run(); err != nil {
		t.Errorf("matching hash refused: %v", err)
	}
	if err := exec.Command("sh", "-c", hashCheck, "sh", p, sha256Hex([]byte("other"))).Run(); err == nil {
		t.Error("other hash accepted")
	}
}

// TestRootsAloneScript runs rootsAlone with the local sh and find: only
// real directories of root's that nobody else may write pass.
func TestRootsAloneScript(t *testing.T) {
	mine := t.TempDir()
	link := filepath.Join(mine, "usr")
	if err := os.Symlink("/usr", link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dirs []string
		ok   bool
	}{
		{[]string{"/usr", "/etc"}, true}, {[]string{"/usr", mine}, os.Geteuid() == 0}, {[]string{"/usr", "/tmp"}, false},
		{[]string{"/usr", link}, false}, {[]string{"/usr", mine + "/none"}, false},
	} {
		err := exec.Command("sh", append([]string{"-c", rootsAlone, "sh"}, c.dirs...)...).Run()
		if (err == nil) != c.ok {
			t.Errorf("%q: %v, want ok %v", c.dirs, err, c.ok)
		}
	}
}

// TestBootstrapApplyStopsAtFailedCheck: an installed copy whose hash does
// not match is never renamed into place, and nothing after it runs.
func TestBootstrapApplyStopsAtFailedCheck(t *testing.T) {
	f := newBootstrapFixture(t)
	f.answers["app1 sudo -n sh -c "+hashCheck+" sh /opt/iormesh/bin/.iormesh.new"] = reply{err: exitStatus(t, 1)}
	if code := f.run("bootstrap", "-apply", "-dist", f.dist, "app1"); code != exitError ||
		!strings.Contains(f.stderr.String(), "SHA-256") {
		t.Fatalf("exit %d, stderr %q", code, f.stderr)
	}
	for _, l := range f.log {
		if slices.Contains(l, installedTracer) && slices.Contains(l, "mv") || slices.Contains(l, "upgrade") {
			t.Errorf("ran %q after a failed check", l)
		}
	}
}
