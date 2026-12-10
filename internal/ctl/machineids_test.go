package ctl

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// idRead is the unprivileged read deploy and ensure compare hosts by.
func idRead(host string) []string {
	return call(host, "run", "cat", "/etc/machine-id")
}

// shareID makes every host in hosts answer the id read with id.
func (f *deployFixture) shareID(id string, hosts ...string) {
	for _, h := range hosts {
		f.answers[h+" cat /etc/machine-id"] = reply{out: id + "\n"}
	}
}

// sharedIDFix is in every refusal: the two causes the build cannot tell
// apart, each with its fix, and that nothing was done.
var sharedIDFix = []string{"one machine under two names, or machines cloned with one /etc/machine-id",
	"iormeshctl build would reject their segments",
	"sudo rm /etc/machine-id && sudo systemd-machine-id-setup, then reboot",
	"iormeshctl rm the second name", "nothing started, registry unchanged", "docs/troubleshooting.md"}

// TestDeployRefusesSharedMachineID (task kv4): two registered hosts
// answering one machine-id — clones of one image, or one machine under
// two names; the id alone cannot tell which, so the wording names both —
// are refused before anything else is run on any host, whether deploy
// names one of them or both: only the id reads are in the transport
// log, the registry and the deploy record are untouched, exit 1.
func TestDeployRefusesSharedMachineID(t *testing.T) {
	const id = "4c0ffee04c0ffee04c0ffee04c0ffee0"
	for _, args := range [][]string{{"app1"}, {"app2", "app1"}, {"-project", "shop", "app2"}} {
		f := newDeployFixture(t)
		f.shareID(id, "app1", "app2")
		before, err := os.ReadFile(f.registry)
		if err != nil {
			t.Fatal(err)
		}
		if code := f.run(slices.Concat([]string{"deploy", "-dist", f.dist}, args)...); code != exitError {
			t.Fatalf("%v: exit %d, want %d: %s", args, code, exitError, f.stderr)
		}
		if want := [][]string{idRead("app1"), idRead("app2")}; !slices.EqualFunc(f.log, want, slices.Equal) {
			t.Errorf("%v: calls %q, want only %q", args, f.log, want)
		}
		for _, want := range append([]string{"iormeshctl: app1 and app2 share machine-id " + id + ": "},
			sharedIDFix...) {
			if !strings.Contains(f.stderr.String(), want) {
				t.Errorf("%v: stderr lacks %q:\n%s", args, want, f.stderr)
			}
		}
		// The whole output, as guide chapter 5 shows it.
		whole := "iormeshctl: app1 and app2 share machine-id " + id + ": one machine under two names, " +
			"or machines cloned with one /etc/machine-id\n" +
			"iormeshctl: registered hosts share a machine-id (1 listed above) and iormeshctl build would " +
			"reject their segments: give each machine its own (on el9: sudo rm /etc/machine-id && sudo " +
			"systemd-machine-id-setup, then reboot), or iormeshctl rm the second name of one machine; " +
			"nothing started, registry unchanged (docs/troubleshooting.md, \"Damaged segments\")\n"
		if f.stderr.String() != whole {
			t.Errorf("%v: stderr\n got %s\nwant %s", args, f.stderr, whole)
		}
		if after, err := os.ReadFile(f.registry); err != nil || !bytes.Equal(before, after) {
			t.Errorf("%v: registry changed (%v):\n%s", args, err, after)
		}
		if _, err := os.Stat(f.record); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%v: deploy record written: %v", args, err)
		}
	}
}

// TestDeployReadsMachineIDsFirst: hosts with ids of their own deploy as
// before, after one id read per registered host — the host deploy does
// not name too, since the build compares every host of the store.
func TestDeployReadsMachineIDsFirst(t *testing.T) {
	f := newDeployFixture(t)
	if code := f.run("deploy", "-dist", f.dist, "-project", "billing", "app1"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	want := slices.Concat([][]string{idRead("app1"), idRead("app2")}, preflightLog("app1", "amd64"),
		startLog("app1", "billing", "start", "-project", "billing", "-listen-port=8443"))
	if !slices.EqualFunc(f.log, want, slices.Equal) {
		t.Errorf("calls\n got %q\nwant %q", f.log, want)
	}
	if f.stderr.Len() != 0 {
		t.Errorf("stderr: %s", f.stderr)
	}
}

// TestDeployMachineIDUnread: a host whose id cannot be read, or is empty,
// is left out of the comparison and never a reason to refuse the others.
// One deploy does not name gets a note; one it names fails on its own
// path, the other host is still deployed.
func TestDeployMachineIDUnread(t *testing.T) {
	down := errors.New("ssh: connect to host app2 port 22: No route to host")
	f := newDeployFixture(t)
	f.answers["app2 "] = reply{err: down}
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitOK {
		t.Fatalf("app2 down, deploy app1: exit %d: %s", code, f.stderr)
	}
	if want := "iormeshctl: app2: machine-id not read, not compared: " + down.Error(); !strings.Contains(
		f.stderr.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.stderr)
	}
	code := f.run("deploy", "-dist", f.dist, "app1", "app2")
	if code != exitError || !strings.Contains(f.stderr.String(), "deploy failed on 1 of 2 hosts: app2") {
		t.Errorf("app2 down, deploy both: exit %d: %s", code, f.stderr)
	}
	if !slices.ContainsFunc(f.log, func(c []string) bool { return c[0] == "app1" && slices.Contains(c, "start") }) {
		t.Errorf("app1 not started beside an unreachable app2: %q", f.log)
	}
	if strings.Contains(f.stderr.String(), "share machine-id") {
		t.Errorf("an unreachable host refused as a shared id:\n%s", f.stderr)
	}

	f = newDeployFixture(t)
	f.shareID("", "app1", "app2")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitOK {
		t.Errorf("two empty ids: exit %d: %s", code, f.stderr)
	}
	if want := "iormeshctl: app2: machine-id not read, not compared: /etc/machine-id is empty"; !strings.Contains(
		f.stderr.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.stderr)
	}
}

// TestDeploySingleHostReadsNoMachineID: with one registered host there
// is nothing to compare, so nothing is read.
func TestDeploySingleHostReadsNoMachineID(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "rm", "app2")
	f.mustRun(t, "deploy", "-dist", f.dist, "app1")
	if slices.ContainsFunc(f.log, func(c []string) bool { return slices.Contains(c, "/etc/machine-id") }) {
		t.Errorf("a lone host's machine-id read: %q", f.log)
	}
}

// TestDeploySharedMachineIDElsewhere: the refusal is for the hosts the
// command works on. Two other registered hosts sharing an id do not keep
// a host with its own from being deployed — the build would use its
// segments — and deploying one of the two is refused, naming every host
// of the group, in registry order.
func TestDeploySharedMachineIDElsewhere(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app3")
	f.shareID("clone", "app2", "app3")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitOK {
		t.Fatalf("deploy app1: exit %d: %s", code, f.stderr)
	}
	code := f.run("deploy", "-dist", f.dist, "app1", "app3")
	if code != exitError || !strings.Contains(f.stderr.String(), "iormeshctl: app2 and app3 share machine-id clone: ") {
		t.Errorf("deploy app1 app3: exit %d: %s", code, f.stderr)
	}
	if len(f.log) != 3 {
		t.Errorf("calls beyond the three id reads: %q", f.log)
	}
}

// TestSharedMachineIDTerminalSafe: the id is what a host answers, and a
// compromised one must not reach the terminal as control sequences.
func TestSharedMachineIDTerminalSafe(t *testing.T) {
	f := newDeployFixture(t)
	f.shareID("\x1b[2Jid", "app1", "app2")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	if strings.ContainsRune(f.stderr.String(), '\x1b') {
		t.Errorf("raw escape on stderr: %q", f.stderr)
	}
}

// TestEnsureSkipsSharedMachineID: ensure runs from a timer over days, so
// two hosts sharing an id must not stop it for the others. The healthy
// host beside the pair is ensured as ever (status, restart, collect);
// the pair gets no status read and no start, is still collected, and
// the run exits 1 with the group line and both fixes. Ensuring only the
// healthy host passes; with ids of their own all are ensured again.
func TestEnsureSkipsSharedMachineID(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app3")
	for _, h := range []string{"app1", "app2", "app3"} {
		f.answers[h+" "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: statusJSON(
			ended("shop", "duration", "false", 0))}
	}
	f.shareID("clone", "app2", "app3")
	if code := f.run("ensure"); code != exitError {
		t.Fatalf("exit %d, want %d: %s", code, exitError, f.stderr)
	}
	want := slices.Concat([][]string{idRead("app1"), idRead("app2"), idRead("app3"),
		sudoCall("app1", "status", "-json"),
		sudoCall("app1", "start", "-project", "shop", "-pattern=*orders*", "-duration", "1h")},
		collectLog(f, "app1", "shop", "billing"), collectLog(f, "app2", "shop"), collectLog(f, "app3", "shop"))
	if !slices.EqualFunc(f.log, want, slices.Equal) {
		t.Errorf("calls\n got %q\nwant %q", f.log, want)
	}
	whole := "iormeshctl: app2 and app3 share machine-id clone: " + sharedIDFix[0] + "\n" +
		"iormeshctl: registered hosts share a machine-id (1 listed above) and iormeshctl build would " +
		"reject their segments: give each machine its own (on el9: sudo rm /etc/machine-id && sudo " +
		"systemd-machine-id-setup, then reboot), or iormeshctl rm the second name of one machine; " +
		"no session restarted on app2 app3, their segments still collected, registry unchanged " +
		"(docs/troubleshooting.md, \"Damaged segments\")\n"
	if f.stderr.String() != whole {
		t.Errorf("stderr\n got %s\nwant %s", f.stderr, whole)
	}
	for _, want := range []string{"app1: project shop: ended (duration), restarted",
		"app2: project shop: the host shares its machine-id, not restarted, only collected",
		"app3: project shop: the host shares its machine-id, not restarted, only collected"} {
		if !strings.Contains(f.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.stdout)
		}
	}
	if code := f.run("ensure", "app1"); code != exitOK || f.stderr.Len() != 0 {
		t.Errorf("ensure of the healthy host alone: exit %d: %s", code, f.stderr)
	}
	f.shareID("other", "app3")
	if code := f.run("ensure", "app3"); code != exitOK {
		t.Fatalf("own ids: exit %d: %s", code, f.stderr)
	}
	want = slices.Concat([][]string{idRead("app1"), idRead("app2"), idRead("app3"),
		sudoCall("app3", "status", "-json"),
		sudoCall("app3", "start", "-project", "shop", "-pattern=*orders*")}, collectLog(f, "app3", "shop"))
	if !slices.EqualFunc(f.log, want, slices.Equal) {
		t.Errorf("calls\n got %q\nwant %q", f.log, want)
	}
}

// TestEnsureSharedMachineIDAndFailure: a failed collect on a skipped host
// and the shared id are one error line, the host named in both.
func TestEnsureSharedMachineIDAndFailure(t *testing.T) {
	f := newDeployFixture(t)
	f.shareID("clone", "app1", "app2")
	f.fetchErrs["app2 /opt/iormesh/traces/shop/ready"] = errors.New("rsync: connection lost")
	if code := f.run("ensure", "app2"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	for _, want := range []string{"no session restarted on app2, their segments still collected",
		"; ensure failed on 1 of 1 targets: app2\n", "rsync: connection lost"} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.stderr)
		}
	}
	if slices.ContainsFunc(f.log, func(c []string) bool { return slices.Contains(c, "start") }) {
		t.Errorf("a host sharing its id was started: %q", f.log)
	}
}
