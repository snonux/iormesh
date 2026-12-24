package ctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"aead.dev/minisign"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/release"
)

// fakeTransport records every call as one argv-like []string,
// {HOST, "run", ARGV...}, {HOST, "push", DIR, FILE...} or
// {HOST, "fetch", REMOTE, LOCAL}, into a log shared by all hosts, and
// answers Run through respond and Fetch through fetch (nil: success). No
// test here reaches a host.
type fakeTransport struct {
	host    string
	log     *[][]string
	respond func(host string, argv []string) ([]byte, error)
	fetch   func(host, remote, local string) error
}

var _ federate.Transport = fakeTransport{}

func (f fakeTransport) Run(_ context.Context, argv ...string) ([]byte, error) {
	*f.log = append(*f.log, slices.Concat([]string{f.host, "run"}, argv))
	return f.respond(f.host, argv)
}

func (f fakeTransport) Fetch(_ context.Context, remote, local string) error {
	*f.log = append(*f.log, []string{f.host, "fetch", remote, local})
	if f.fetch == nil {
		return nil
	}
	return f.fetch(f.host, remote, local)
}

func (f fakeTransport) Push(_ context.Context, dir string, files ...string) error {
	call := []string{f.host, "push", dir}
	for _, p := range files {
		call = append(call, filepath.Base(p))
	}
	*f.log = append(*f.log, call)
	return nil
}

// deployFixture is a temp registry, pinned key, signed dist/ and deploy
// record, plus the fake transport's log and responses.
type deployFixture struct {
	e                      env
	stdout, stderr         *bytes.Buffer
	dist, registry, record string
	// store is the local trace store collect and rm fill.
	store string
	priv  minisign.PrivateKey
	log   [][]string
	// answers overrides a Run's reply by "HOST ARGV..." prefix.
	answers map[string]reply
	// fetchErrs fails a Fetch by "HOST REMOTE".
	fetchErrs map[string]error
}

type reply struct {
	out string
	err error
}

// staging is the SSH user's directory in the default tracer home, and
// testUID that user's uid on every fake host.
const (
	staging = "/opt/iormesh/staging"
	testUID = "1000"
)

// sudoTr is the sudo prefix of every privileged call.
var sudoTr = []string{"sudo", "-n", "/opt/iormesh/bin/iormesh"}

func newDeployFixture(t *testing.T) *deployFixture {
	t.Helper()
	pub, priv := genKey(t)
	cfg := t.TempDir()
	f := &deployFixture{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, dist: t.TempDir(), priv: priv,
		registry: filepath.Join(cfg, "servers.yaml"), answers: map[string]reply{},
		record: filepath.Join(t.TempDir(), "share", deployedFileName),
		store:  filepath.Join(t.TempDir(), "traces"), fetchErrs: map[string]error{}}
	keyPath := filepath.Join(cfg, keyFileName)
	text, _ := pub.MarshalText()
	writeFile(t, keyPath, text, 0o600)
	signed(t, priv, filepath.Join(f.dist, "iormesh-linux-amd64"))
	signed(t, priv, filepath.Join(f.dist, "iormesh-linux-arm64"))
	signed(t, priv, filepath.Join(f.dist, release.AgentFile))
	f.e = env{stdout: f.stdout, stderr: f.stderr, statfs: roomyDisk,
		registry:   func() (string, error) { return f.registry, nil },
		releaseKey: func() (string, error) { return keyPath, nil },
		deployed:   func() (string, error) { return f.record, nil },
		traces:     func() (string, error) { return f.store, nil },
		transport: func(host string) (federate.Transport, error) {
			return f.transport(host), nil
		}}
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app1", "-duration", "1h")
	f.mustRun(t, "add", "-project", "billing", "-listen-port", "8443", "app1")
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app2")
	return f
}

// transport is the fake for host, sharing the fixture's log and replies.
func (f *deployFixture) transport(host string) fakeTransport {
	return fakeTransport{host: host, log: &f.log, respond: f.respond,
		fetch: func(host, remote, _ string) error { return f.fetchErrs[host+" "+remote] }}
}

// respond answers like a healthy amd64 host with nothing running, unless
// answers has a reply for the call.
func (f *deployFixture) respond(host string, argv []string) ([]byte, error) {
	call := host + " " + strings.Join(argv, " ")
	for prefix, r := range f.answers {
		if strings.HasPrefix(call, prefix) {
			return []byte(r.out), r.err
		}
	}
	switch argv[0] {
	case "uname":
		return []byte("x86_64\n"), nil
	case "id":
		return []byte(testUID + "\n"), nil
	case "systemctl":
		return []byte("inactive\n"), nil
	case "cat":
		// The cats are the identity read (machineids.go: the machine-id
		// and the hostname) and expand -apply's machine-id read: every
		// host its own id and its own name, as real machines have.
		if len(argv) == 3 {
			return []byte("id-of-" + host + "\n" + host + "\n"), nil
		}
		return []byte("id-of-" + host + "\n"), nil
	}
	return nil, nil
}

func (f *deployFixture) run(args ...string) int {
	f.log = nil
	f.stdout.Reset()
	f.stderr.Reset()
	return run(args, f.e)
}

func (f *deployFixture) mustRun(t *testing.T, args ...string) {
	t.Helper()
	if code := f.run(args...); code != exitOK {
		t.Fatalf("%v: exit %d: %s", args, code, f.stderr)
	}
}

// call builds one expected log entry.
func call(host, kind string, args ...string) []string {
	return slices.Concat([]string{host, kind}, args)
}

// sudoCall is an expected run of the installed tracer under sudo.
func sudoCall(host string, args ...string) []string {
	return call(host, "run", slices.Concat(sudoTr, args)...)
}

// stagingCall is the expected run making the SSH user's staging directory
// dir, which root does, in the tracer's home.
func stagingCall(host, dir string) []string {
	return call(host, "run", "sudo", "-n", "install", "-d", "-o", testUID, "-g", "root", "-m", "0700", dir)
}

// preflightLog is the calls up to and including the upgrade on host.
func preflightLog(host, arch string) [][]string {
	name := "iormesh-linux-" + arch
	return [][]string{
		call(host, "run", "uname", "-m"),
		call(host, "run", "command", "-v", "rsync"),
		call(host, "run", "command", "-v", "systemd-run"),
		call(host, "run", "test", "-x", "/opt/iormesh/bin/iormesh"),
		call(host, "run", "id", "-u"),
		stagingCall(host, staging),
		call(host, "push", staging, name, name+".minisig"),
		sudoCall(host, "upgrade", staging+"/"+name),
	}
}

// showCall is the unprivileged liveness query for project's unit.
func showCall(host, project string) []string {
	return call(host, "run", "systemctl", "show", "--property=ActiveState", "--value", "--",
		"iormesh-"+project+".service")
}

// startLog is a project's calls when its unit is not live.
func startLog(host, project string, start ...string) [][]string {
	return [][]string{showCall(host, project), sudoCall(host, start...),
		sudoCall(host, "status", "-project", project)}
}

// isIDRead reports an identity read: deploy and ensure open with one per
// registered host (machineids.go, the machine-id and the hostname),
// expand -apply reads the machine-id alone. checkLog leaves them out
// unless the test expects one, so each test states the calls of its own
// subject, and machineids_test.go asserts the reads, their order and
// their place before everything else.
func isIDRead(c []string) bool {
	return slices.Equal(c[1:], []string{"run", "cat", "/etc/machine-id"}) ||
		slices.Equal(c[1:], []string{"run", "cat", "/etc/machine-id", "/proc/sys/kernel/hostname"})
}

func checkLog(t *testing.T, got [][]string, want ...[][]string) {
	t.Helper()
	w := slices.Concat(want...)
	if !slices.ContainsFunc(w, isIDRead) {
		got = slices.DeleteFunc(slices.Clone(got), isIDRead)
	}
	if !slices.EqualFunc(got, w, slices.Equal) {
		t.Errorf("calls\n got %q\nwant %q", got, w)
	}
}

// TestDeployArgv: the exact call sequence of a first deploy to two hosts,
// one per arch, every project of the host.
func TestDeployArgv(t *testing.T) {
	f := newDeployFixture(t)
	f.answers["app2 uname"] = reply{out: "aarch64\n"}
	f.answers["app1 sudo -n /opt/iormesh/bin/iormesh upgrade"] = reply{
		out: "iormesh: upgraded /opt/iormesh/bin/iormesh from 0.3.0 to 0.4.0\n"}
	if code := f.run("deploy", "-dist", f.dist, "app1", "app2", "app1"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	checkLog(t, f.log,
		preflightLog("app1", "amd64"),
		startLog("app1", "shop", "start", "-project", "shop", "-pattern=*orders*", "-duration", "1h"),
		startLog("app1", "billing", "start", "-project", "billing", "-listen-port=8443"),
		preflightLog("app2", "arm64"),
		startLog("app2", "shop", "start", "-project", "shop", "-pattern=*orders*"))
	for _, want := range []string{"iormesh-linux-amd64 0.4.0", "iormesh-linux-arm64 0.4.0",
		"app1: iormesh: upgraded /opt/iormesh/bin/iormesh from 0.3.0 to 0.4.0\n"} {
		if !strings.Contains(f.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.stdout)
		}
	}
	for _, c := range f.log {
		if slices.Contains(c, "-allow-downgrade") || c[1] == "push" && c[2] != staging {
			t.Errorf("forbidden call %q", c)
		}
		if slices.Contains(c, "sudo") && !slices.Equal(c[2:5], sudoTr) && !slices.Equal(c, stagingCall(c[0], staging)) {
			t.Errorf("sudo of something else than the installed tracer or its staging directory: %q", c)
		}
	}
}

// TestDeployRelayTerminalSafe: a compromised host's status output carrying
// escape sequences (set title, clear screen) reaches deploy's stdout
// Go-quoted, never raw; a clean line is relayed unchanged.
func TestDeployRelayTerminalSafe(t *testing.T) {
	f := newDeployFixture(t)
	f.answers["app2 sudo -n /opt/iormesh/bin/iormesh status"] = reply{
		out: "state \x1b]0;pwned\x07\x1b[2Jrunning\nclean line\n"}
	if code := f.run("deploy", "-dist", f.dist, "app2"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	out := f.stdout.String()
	if strings.ContainsAny(out, "\x1b\a") {
		t.Errorf("stdout carries a raw escape sequence: %q", out)
	}
	for _, want := range []string{`app2: "state \x1b]0;pwned\a\x1b[2Jrunning"` + "\n", "app2: clean line\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%q", want, out)
		}
	}
}

// TestDeployIdempotent: a re-deploy of the same build and entry to a live
// session upgrades (a no-op on the server) and leaves the session alone;
// -restart, a changed entry or a new build stops and starts it.
func TestDeployIdempotent(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "deploy", "-dist", f.dist, "-project", "shop", "app2")
	f.answers["app2 systemctl"] = reply{out: "active\n"}
	f.mustRun(t, "deploy", "-dist", f.dist, "-project", "shop", "app2")
	status := sudoCall("app2", "status", "-project", "shop")
	checkLog(t, f.log, preflightLog("app2", "amd64"), [][]string{showCall("app2", "shop"), status})
	if !strings.Contains(f.stdout.String(), "left alone") {
		t.Errorf("stdout: %s", f.stdout)
	}

	restart := [][]string{showCall("app2", "shop"), sudoCall("app2", "stop", "-project", "shop"),
		sudoCall("app2", "start", "-project", "shop", "-pattern=*orders*"), status}
	f.mustRun(t, "deploy", "-dist", f.dist, "-restart", "app2")
	checkLog(t, f.log, preflightLog("app2", "amd64"), restart)

	// A new build (a fix, say) restarts a session the entry left alone.
	signedAs(t, f.priv, filepath.Join(f.dist, "iormesh-linux-amd64"), "0.4.1")
	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	checkLog(t, f.log, preflightLog("app2", "amd64"), restart)
	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	checkLog(t, f.log, preflightLog("app2", "amd64"), [][]string{showCall("app2", "shop"), status})

	f.mustRun(t, "rm", "app2")
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app2", "-duration", "2h")
	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	restart[2] = append(restart[2], "-duration", "2h")
	checkLog(t, f.log, preflightLog("app2", "amd64"), restart)
}

// TestDeployRestartFailures: a failed stop leaves the session running and
// starts nothing; a start failing after the stop says the session is gone.
func TestDeployRestartFailures(t *testing.T) {
	boom := reply{err: errors.New("exit status 1: boom")}
	stop := "app2 sudo -n /opt/iormesh/bin/iormesh stop"
	start := "app2 sudo -n /opt/iormesh/bin/iormesh start"
	show := showCall("app2", "shop")
	stopCall := sudoCall("app2", "stop", "-project", "shop")
	for _, c := range []struct {
		fail, stderr string
		calls        [][]string
	}{
		{stop, "stop for restart failed, nothing started", [][]string{show, stopCall}},
		{start, "the old session is stopped, the new one's start failed: exit status 1: boom", [][]string{show, stopCall,
			sudoCall("app2", "start", "-project", "shop", "-pattern=*orders*")}},
	} {
		f := newDeployFixture(t)
		f.answers["app2 systemctl"] = reply{out: "active\n"}
		f.answers[c.fail] = boom
		if code := f.run("deploy", "-dist", f.dist, "app2"); code != exitError ||
			!strings.Contains(f.stderr.String(), c.stderr) {
			t.Errorf("%s: exit %d, stderr %s", c.fail, code, f.stderr)
		}
		checkLog(t, f.log, preflightLog("app2", "amd64"), c.calls)
	}
}

// editShop replaces app2's shop entry with one of the given flags, by hand
// as an operator's editor does: rm would drop the record too.
func (f *deployFixture) editShop(t *testing.T, flags ...string) {
	t.Helper()
	r, err := federate.LoadRegistry(f.registry)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Servers {
		if r.Servers[i].Host == "app2" {
			r.Servers[i].Projects[0].Flags = flags
		}
	}
	if err := r.Save(f.registry); err != nil {
		t.Fatal(err)
	}
}

// TestDeployAfterUncertainStart: a start that fails may leave the unit
// running with the new flags ("has not attached after …; it keeps
// running"). Deploying the old entry again must restart that session: the
// record may not still say the old flags are what runs.
func TestDeployAfterUncertainStart(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	f.answers["app2 systemctl"] = reply{out: "active\n"}

	f.editShop(t, "-duration", "2h")
	start := "app2 sudo -n /opt/iormesh/bin/iormesh start"
	f.answers[start] = reply{err: errors.New("exit status 1: has not attached; it keeps running")}
	if code := f.run("deploy", "-dist", f.dist, "app2"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	delete(f.answers, start)

	f.editShop(t)
	f.log = nil
	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	checkLog(t, f.log, preflightLog("app2", "amd64"), [][]string{showCall("app2", "shop"),
		sudoCall("app2", "stop", "-project", "shop"),
		sudoCall("app2", "start", "-project", "shop", "-pattern=*orders*"),
		sudoCall("app2", "status", "-project", "shop")})
}

// startDiagnosis is a remote start's error as runLocal returns it: the
// exit status, then cli.Main's stderr with the unit's journal tail
// (internal/cli startdiag.go, task zk4), one line of it holding a
// control byte the tracer already quoted.
const startDiagnosis = "exit status 1: iormesh: iormesh-shop.service exited before the tracer " +
	"attached; see journalctl -u iormesh-shop.service\niormesh-shop.service logged:\n" +
	"  \"2026-11-23T21:00:00+00:00 app1 iormesh[42]: \\x1b[31m\"\n" +
	"  2026-11-23T21:00:00+00:00 app1 iormesh[42]: iormesh: target spec: nothing listens on TCP port 9"

// TestDeployRefusals: what stops a deploy, and how far it got. Every case
// deploys app1 then app2 (unless the command is refused as a whole): a
// failing host never keeps the next one from deploying.
func TestDeployRefusals(t *testing.T) {
	app2 := slices.Concat(preflightLog("app2", "amd64"),
		startLog("app2", "shop", "start", "-project", "shop", "-pattern=*orders*"))
	for _, c := range refusalCases() {
		t.Run(c.name, func(t *testing.T) { c.check(t, app2) })
	}
}

// TestDeployPrintsJournalLines (task dm4): a failed start's journal tail
// prints as indented lines under the error's first line, one per journal
// line, each escaped on its own: a raw ESC a hostile host slipped into
// the tail prints Go-quoted on its line and never reaches the terminal.
func TestDeployPrintsJournalLines(t *testing.T) {
	f := newDeployFixture(t)
	diag := "exit status 1: iormesh: iormesh-shop.service exited before the tracer attached\n" +
		"iormesh-shop.service logged:\n" +
		"  app1 systemd[1]: Starting iormesh-shop.service\n" +
		"  app1 iormesh[42]: \x1b[31mred\n" +
		"  app1 iormesh[42]: iormesh: target spec: nothing listens on TCP port 9"
	f.answers["app1 sudo -n /opt/iormesh/bin/iormesh start -project shop"] = reply{err: errors.New(diag)}
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError {
		t.Fatalf("exit %d, stderr %s", code, f.stderr)
	}
	want := "iormeshctl: app1: project shop: start: exit status 1: iormesh: " +
		"iormesh-shop.service exited before the tracer attached\n" +
		"  iormesh-shop.service logged:\n" +
		"    app1 systemd[1]: Starting iormesh-shop.service\n" +
		"    \"app1 iormesh[42]: \\x1b[31mred\"\n" +
		"    app1 iormesh[42]: iormesh: target spec: nothing listens on TCP port 9\n"
	if got := f.stderr.String(); !strings.Contains(got, want) || strings.Contains(got, "\x1b") {
		t.Errorf("stderr:\n%s\nwant it to hold:\n%s", got, want)
	}
}

// refusal is one TestDeployRefusals case.
type refusal struct {
	name    string
	args    []string
	answers map[string]reply
	app1    [][]string // app1's calls; nil with whole=true
	whole   bool       // refused before any host
	stderr  string
}

func refusalCases() []refusal {
	boom := errors.New("exit status 1: boom")
	sudo := "app1 sudo -n /opt/iormesh/bin/iormesh "
	return []refusal{
		{name: "unregistered host", args: []string{"app1", "app3"}, whole: true, stderr: "host not registered"},
		{name: "unknown project", args: []string{"-project", "nope", "app1"}, whole: true,
			stderr: "project not registered"},
		{name: "unknown arch", answers: map[string]reply{"app1 uname": {out: "riscv64\n"}},
			app1: preflightLog("app1", "amd64")[:1], stderr: `unsupported architecture "riscv64"`},
		{name: "rsync missing", answers: map[string]reply{"app1 command -v rsync": {err: boom}},
			app1: preflightLog("app1", "amd64")[:2], stderr: "rsync not found"},
		{name: "not installed", answers: map[string]reply{"app1 test -x": {err: boom}},
			app1: preflightLog("app1", "amd64")[:4], stderr: "decision #1"},
		{name: "odd uid", answers: map[string]reply{"app1 id": {out: "1000; reboot\n"}},
			app1: preflightLog("app1", "amd64")[:5], stderr: `id -u printed "1000; reboot"`},
		{name: "upgrade refused", answers: map[string]reply{sudo + "upgrade": {err: boom}},
			app1:   preflightLog("app1", "amd64"),
			stderr: "upgrade of iormesh-linux-amd64 refused, nothing started: exit status 1: boom"},
		{name: "start fails", answers: map[string]reply{sudo + "start -project shop": {err: boom}},
			app1: slices.Concat(preflightLog("app1", "amd64"), startLog("app1", "shop",
				"start", "-project", "shop", "-pattern=*orders*", "-duration", "1h")[:2],
				startLog("app1", "billing", "start", "-project", "billing", "-listen-port=8443")),
			stderr: "project shop: start: exit status 1: boom"},
		// Task zk4: the unit's journal tail in start's error is printed.
		{name: "start fails, diagnosed",
			answers: map[string]reply{sudo + "start -project shop": {err: errors.New(startDiagnosis)}},
			app1: slices.Concat(preflightLog("app1", "amd64"), startLog("app1", "shop",
				"start", "-project", "shop", "-pattern=*orders*", "-duration", "1h")[:2],
				startLog("app1", "billing", "start", "-project", "billing", "-listen-port=8443")),
			stderr: "nothing listens on TCP port 9"},
	}
}

// check runs the case against a fresh fixture: app1 fails as the case
// says, app2 deploys in full unless the whole command was refused.
func (c refusal) check(t *testing.T, app2 [][]string) {
	f := newDeployFixture(t)
	if c.answers != nil {
		f.answers = c.answers
	}
	args := append([]string{"deploy", "-dist", f.dist}, c.args...)
	if c.args == nil {
		args = append(args, "app1", "app2")
	}
	if code := f.run(args...); code == exitOK || !strings.Contains(f.stderr.String(), c.stderr) {
		t.Fatalf("exit %d, stderr %s, want %q", code, f.stderr, c.stderr)
	}
	if c.whole {
		checkLog(t, f.log)
		return
	}
	checkLog(t, f.log, c.app1, app2)
}

// TestDeployRefusedFlags: registry flags the server's start would refuse
// fail the deploy before any host is contacted; the pinned paths pass.
func TestDeployRefusedFlags(t *testing.T) {
	for flags, want := range map[string]string{
		"-trace-dir /tmp/x":           "may only use /opt/iormesh/traces",
		"-trace-dir=/opt/iormesh/x":   "may only use /opt/iormesh/traces",
		"-spool /opt/iormesh/spool/x": "may only use /opt/iormesh/spool/shop",
		"-cpuprofile /tmp/p":          "not allowed through sudo",
		"--ready=/tmp/r":              "not allowed through sudo",
		"-pid 1":                      "the entry sets it itself",
		// Task kf4: -agent is the jar deploy installs, nothing else.
		"-spool /opt/iormesh/spool/shop -agent /tmp/a.jar":                         "may only use /opt/iormesh/lib/iormesh-agent.jar",
		"-agent=/opt/iormesh/lib/../bin/iormesh":                                   "may only use /opt/iormesh/lib/iormesh-agent.jar",
		"-spool /opt/iormesh/spool/shop -agent /opt/iormesh/lib/iormesh-agent.jar": "",
		"-trace-dir /opt/iormesh/traces -spool=/opt/iormesh/spool/shop/":           "",
		// Decision #45: a confined session never follows; only the
		// opt-out may be passed on.
		"-follow-local=false":  "",
		"--follow-local=0":     "",
		"-follow-local":        "only -follow-local=false",
		"-follow-local=true":   "only -follow-local=false",
		"-follow-local=maybe":  "only -follow-local=false",
		"-follow-local-hops 1": "only -follow-local=false",
		"--follow-local-max=8": "only -follow-local=false",
	} {
		f := newDeployFixture(t)
		// Written by hand: add refuses the entry-owned flags itself.
		yaml := "servers:\n  - host: app1\n    projects:\n      - name: shop\n" +
			"        target: {pattern: x}\n        flags: [" + strings.Join(strings.Fields(flags), ", ") + "]\n"
		writeFile(t, f.registry, []byte(yaml), 0o600)
		code := f.run("deploy", "-dist", f.dist, "app1")
		if want == "" {
			if code != exitOK {
				t.Errorf("%s: exit %d, %s", flags, code, f.stderr)
			}
			continue
		}
		if code != exitError || !strings.Contains(f.stderr.String(), want) || len(f.log) != 0 {
			t.Errorf("%s: exit %d, %d calls, stderr %s; want %q", flags, code, len(f.log), f.stderr, want)
		}
	}
}

// TestDeployBadBuild: a missing, unsigned or tampered build for the host's
// arch fails after the preflight — nothing is pushed, nothing sudo'd.
func TestDeployBadBuild(t *testing.T) {
	_, other := genKey(t)
	cases := map[string]func(t *testing.T, bin string){
		"missing binary":    func(t *testing.T, bin string) { rm(t, bin) },
		"missing signature": func(t *testing.T, bin string) { rm(t, bin+release.SigSuffix) },
		"tampered":          func(t *testing.T, bin string) { writeFile(t, bin, []byte("changed"), 0o755) },
		"foreign key":       func(t *testing.T, bin string) { signed(t, other, bin) },
		"other arch renamed": func(t *testing.T, bin string) {
			arm := filepath.Join(filepath.Dir(bin), "iormesh-linux-arm64")
			for _, suffix := range []string{"", release.SigSuffix} {
				data, err := os.ReadFile(arm + suffix)
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, bin+suffix, data, 0o644)
			}
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			f := newDeployFixture(t)
			spoil(t, filepath.Join(f.dist, "iormesh-linux-amd64"))
			if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError ||
				!strings.Contains(f.stderr.String(), "nothing pushed") {
				t.Fatalf("exit %d, stderr %s", code, f.stderr)
			}
			checkLog(t, f.log, preflightLog("app1", "amd64")[:4])
		})
	}
}

// TestDeployVerifiesPerHost: two hosts of one arch each get their own
// check, so a build spoiled after the first host is not pushed to the
// second.
func TestDeployVerifiesPerHost(t *testing.T) {
	f := newDeployFixture(t)
	bin := filepath.Join(f.dist, "iormesh-linux-amd64")
	f.e.transport = func(host string) (federate.Transport, error) {
		tr := f.transport(host)
		// Spoiled at the first call of app2's own deploy: its transport
		// is made earlier, for the machine-id read before app1's deploy.
		tr.respond = func(host string, argv []string) ([]byte, error) {
			if host == "app2" && argv[0] == "uname" {
				writeFile(t, bin, []byte("changed"), 0o755)
			}
			return f.respond(host, argv)
		}
		return tr, nil
	}
	if code := f.run("deploy", "-dist", f.dist, "app1", "app2"); code != exitError ||
		!strings.Contains(f.stderr.String(), "app2: local build, nothing pushed") {
		t.Fatalf("exit %d, stderr %s", code, f.stderr)
	}
	if n := strings.Count(f.stdout.String(), "verified "); n != 1 {
		t.Errorf("%d verified lines, want 1: %s", n, f.stdout)
	}
}

// TestDeployRecord: the record holds what was started, keyed by host and
// project, survives a reload, forgets what rm drops; a corrupt one is an
// error.
func TestDeployRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d", deployedFileName)
	r, err := loadDeployed(path)
	if err != nil || len(r) != 0 {
		t.Fatalf("missing record = %v, %v", r, err)
	}
	argv := []string{"start", "-project", "shop"}
	r.set("app1", hostlayout.Default, "shop", argv, "0.4.0")
	r.set("app1", "/srv/iormesh", "billing", argv, "0.4.0")
	if err := r.save(path); err != nil {
		t.Fatal(err)
	}
	// A record without a home, as before there was one, means the default.
	if raw, err := os.ReadFile(path); err != nil || strings.Count(string(raw), `"home"`) != 1 {
		t.Errorf("record %s, %v; want only the other home named", raw, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record mode %v, %v", info.Mode(), err)
	}
	r, err = loadDeployed(path)
	if err != nil || !r.same("app1", hostlayout.Default, "shop", argv, "0.4.0") ||
		r.same("app1", hostlayout.Default, "shop", argv, "0.4.1") || r.same("app2", hostlayout.Default, "shop", argv, "0.4.0") ||
		r.same("app1", hostlayout.Default, "shop", []string{"start"}, "0.4.0") {
		t.Errorf("reloaded record %v, %v", r, err)
	}
	// The same start in another home is another session (decision #79).
	if !r.same("app1", "/srv/iormesh", "billing", argv, "0.4.0") || r.same("app1", hostlayout.Default, "billing", argv, "0.4.0") ||
		r.same("app1", "/srv/iormesh", "shop", argv, "0.4.0") {
		t.Errorf("homes confused: %v", r)
	}
	if !r.forget("app1", "shop") || r.forget("app1", "shop") || !r.forget("app1", "") || len(r) != 0 {
		t.Errorf("forget left %v", r)
	}
	writeFile(t, path, []byte("{"), 0o600)
	if _, err := loadDeployed(path); err == nil {
		t.Error("corrupt record loaded")
	}
}

// TestRmForgetsDeployed: rm drops the project, or the host, from the
// record, so a later add starts afresh.
func TestRmForgetsDeployed(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "deploy", "-dist", f.dist, "app1", "app2")
	f.mustRun(t, "rm", "-project", "shop", "app1")
	f.mustRun(t, "rm", "app2")
	r, err := loadDeployed(f.record)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r["app2"]; ok || len(r["app1"]) != 1 || r["app1"]["billing"].Version != "0.4.0" {
		t.Errorf("record after rm: %v", r)
	}
}

func TestRemoteArch(t *testing.T) {
	for machine, want := range map[string]string{"x86_64": "amd64", "aarch64": "arm64", "arm64": "arm64",
		"riscv64": "", "i686": ""} {
		f := fakeTransport{host: "h", log: &[][]string{}, respond: func(string, []string) ([]byte, error) {
			return []byte(machine + "\n"), nil
		}}
		got, err := preflight(context.Background(), f, hostlayout.Default)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%s: %q, %v; want %q", machine, got, err, want)
		}
	}
}

// signedAs re-signs path's current contents as version.
func signedAs(t *testing.T, key minisign.PrivateKey, path, version string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := release.Meta{File: filepath.Base(path), Version: version}
	sig, err := release.Sign(key, data, m, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path+release.SigSuffix, sig, 0o644)
}

func rm(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(fmt.Errorf("rm: %w", err))
	}
}
