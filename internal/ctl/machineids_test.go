package ctl

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostid"
)

// cloneID is a machine-id of machine-id(5)'s form, which clones share.
const cloneID = "4c0ffee04c0ffee04c0ffee04c0ffee0"

// idRead is the unprivileged read deploy and ensure identify hosts by:
// the machine-id and the kernel's hostname, in one command (decision
// #77).
func idRead(host string) []string {
	return call(host, "run", "cat", "/etc/machine-id", "/proc/sys/kernel/hostname")
}

// answerFacts makes host answer the identity read with machine-id id and
// hostname name, as cat prints them: an empty id file prints nothing.
func (f *deployFixture) answerFacts(host, id, name string) {
	out := name + "\n"
	if id != "" {
		out = id + "\n" + out
	}
	f.answers[host+" cat /etc/machine-id /proc/sys/kernel/hostname"] = reply{out: out}
}

// oneMachine makes every host in hosts answer one machine-id and one
// hostname: one machine registered under several names.
func (f *deployFixture) oneMachine(id string, hosts ...string) {
	for _, h := range hosts {
		f.answerFacts(h, id, "node")
	}
}

// clones makes every host in hosts answer one machine-id under a
// hostname of its own, node-<host>: machines cloned from one image.
func (f *deployFixture) clones(id string, hosts ...string) {
	for _, h := range hosts {
		f.answerFacts(h, id, "node-"+h)
	}
}

// derived is the host_id decision #77 gives the clone host of clones.
func derived(t *testing.T, host string) string {
	t.Helper()
	id, err := hostid.Derive(cloneID, "node-"+host)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// readFile reads path or fails the test.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// identityFix closes every refusal: why it matters, and what was done.
const identityFix = "registered hosts have no host identity of their own (1 listed above) and iormeshctl " +
	"build would reject their segments; "

// TestDeployRefusesOneMachineTwoNames (tasks kv4, 7y4): two registered
// hosts answering one machine-id and one hostname are one machine under
// two names — which the hostname now tells apart from clones — and are
// refused before anything else is run on any host, whether deploy names
// one of them or both: only the reads are in the transport log, the
// registry and the deploy record are untouched, exit 1.
func TestDeployRefusesOneMachineTwoNames(t *testing.T) {
	for _, args := range [][]string{{"app1"}, {"app2", "app1"}, {"-project", "shop", "app2"}} {
		f := newDeployFixture(t)
		f.oneMachine(cloneID, "app1", "app2")
		before := readFile(t, f.registry)
		if code := f.run(slices.Concat([]string{"deploy", "-dist", f.dist}, args)...); code != exitError {
			t.Fatalf("%v: exit %d, want %d: %s", args, code, exitError, f.stderr)
		}
		if want := [][]string{idRead("app1"), idRead("app2")}; !slices.EqualFunc(f.log, want, slices.Equal) {
			t.Errorf("%v: calls %q, want only %q", args, f.log, want)
		}
		// The whole output, as guide chapter 5 shows it.
		whole := "iormeshctl: app1 and app2 are one machine under two names (machine-id " + cloneID +
			", hostname node): iormeshctl rm the second name\n" +
			"iormeshctl: " + identityFix + "nothing started, registry unchanged " +
			"(docs/troubleshooting.md, \"Deploy and the sudoers rule\")\n"
		if f.stderr.String() != whole {
			t.Errorf("%v: stderr\n got %s\nwant %s", args, f.stderr, whole)
		}
		if after := readFile(t, f.registry); !bytes.Equal(before, after) {
			t.Errorf("%v: registry changed:\n%s", args, after)
		}
		if _, err := os.Stat(f.record); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%v: deploy record written: %v", args, err)
		}
	}
}

// TestDeployClonesGetHostIDs (task 7y4, decision #77): two registered
// hosts sharing a machine-id under hostnames of their own are clones.
// Each gets the host_id its machine-id and hostname derive, recorded in
// its registry entry and passed to every start as -host-id; a second
// deploy and an ensure keep the same ids and leave the registry as it
// is, and once the other clone is removed the recorded id is still
// passed.
func TestDeployClonesGetHostIDs(t *testing.T) {
	f := newDeployFixture(t)
	f.clones(cloneID, "app1", "app2")
	a, b := derived(t, "app1"), derived(t, "app2")
	f.mustRun(t, "deploy", "-dist", f.dist, "app1", "app2")
	want := slices.Concat([][]string{idRead("app1"), idRead("app2")}, preflightLog("app1", "amd64"),
		startLog("app1", "shop", "start", "-project", "shop", "-pattern=*orders*", "-host-id="+a, "-duration", "1h"),
		startLog("app1", "billing", "start", "-project", "billing", "-listen-port=8443", "-host-id="+a),
		preflightLog("app2", "amd64"),
		startLog("app2", "shop", "start", "-project", "shop", "-pattern=*orders*", "-host-id="+b))
	if !slices.EqualFunc(f.log, want, slices.Equal) {
		t.Errorf("calls\n got %q\nwant %q", f.log, want)
	}
	for _, line := range []string{
		"app1: host_id " + a + " assigned: machine-id shared with app2, hostname node-app1 (decision #77)\n",
		"app2: host_id " + b + " assigned: machine-id shared with app1, hostname node-app2 (decision #77)\n",
		"recorded the host_id of app1 app2 (decision #77) (" + f.registry + ")\n"} {
		if !strings.Contains(f.stdout.String(), line) {
			t.Errorf("stdout lacks %q:\n%s", line, f.stdout)
		}
	}
	assertRecorded(t, f.registry, map[string]string{"app1": a, "app2": b})
	recorded := readFile(t, f.registry)

	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	if !slices.ContainsFunc(f.log, func(c []string) bool {
		return slices.Equal(c, sudoCall("app2", "start",
			"-project", "shop", "-pattern=*orders*", "-host-id="+b))
	}) {
		t.Errorf("second deploy: app2 not started with its id: %q", f.log)
	}
	f.answers["app1 "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: statusJSON(
		ended("shop", "duration", "false", 0))}
	f.mustRun(t, "ensure", "-project", "shop", "app1")
	if !slices.ContainsFunc(f.log, func(c []string) bool {
		return slices.Equal(c, sudoCall("app1", "start",
			"-project", "shop", "-pattern=*orders*", "-host-id="+a, "-duration", "1h"))
	}) {
		t.Errorf("ensure: app1 not restarted with its id: %q", f.log)
	}
	if after := readFile(t, f.registry); !bytes.Equal(recorded, after) {
		t.Errorf("registry changed by a deploy and an ensure that assigned nothing:\n%s", after)
	}

	f.mustRun(t, "rm", "app2")
	f.mustRun(t, "deploy", "-dist", f.dist, "-project", "billing", "app1")
	if !slices.ContainsFunc(f.log, func(c []string) bool {
		return slices.Equal(c, sudoCall("app1", "start",
			"-project", "billing", "-listen-port=8443", "-host-id="+a))
	}) {
		t.Errorf("app1 alone lost its id: %q", f.log)
	}
}

// assertRecorded checks the host_id of every registry entry: want's for
// the hosts it names, none for the others.
func assertRecorded(t *testing.T, path string, want map[string]string) {
	t.Helper()
	r, err := federate.LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range r.Servers {
		if s.HostID != want[s.Host] {
			t.Errorf("%s: host_id %q, want %q", s.Host, s.HostID, want[s.Host])
		}
	}
}

// TestHostIDNoLongerMatches (decision #77): a clone renamed after its
// id was recorded keeps nothing it cannot prove. deploy refuses the
// whole command with the fix; ensure only collects that host, restarts
// the other clone with its id, and exits 1. The registry is left as it
// was: the identity never changes behind the operator's back.
func TestHostIDNoLongerMatches(t *testing.T) {
	f := newDeployFixture(t)
	f.clones(cloneID, "app1", "app2")
	a, b := derived(t, "app1"), derived(t, "app2")
	f.mustRun(t, "deploy", "-dist", f.dist, "app1", "app2")
	recorded := readFile(t, f.registry)
	f.answerFacts("app1", cloneID, "renamed")
	now, err := hostid.Derive(cloneID, "renamed")
	if err != nil {
		t.Fatal(err)
	}
	// app2's identity is intact: deploying it alone is not held back.
	f.mustRun(t, "deploy", "-dist", f.dist, "app2")
	if code := f.run("deploy", "-dist", f.dist, "app2", "app1"); code != exitError {
		t.Fatalf("deploy: exit %d: %s", code, f.stderr)
	}
	line := "iormeshctl: app1: its recorded host_id " + a + " is not what its machine-id " + cloneID +
		" and hostname renamed give (" + now + "): renamed, reinstalled or its machine-id regenerated; " +
		"restore the hostname, or delete host_id from its registry entry (its old segments: " +
		"docs/troubleshooting.md)\n"
	if !strings.HasPrefix(f.stderr.String(), line) || !strings.Contains(f.stderr.String(),
		"nothing started, registry unchanged") || len(f.log) != 2 {
		t.Errorf("deploy app2 app1: calls %q, stderr:\n%s", f.log, f.stderr)
	}
	for _, h := range []string{"app1", "app2"} {
		f.answers[h+" "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: statusJSON(
			ended("shop", "duration", "false", 0))}
	}
	if code := f.run("ensure", "-project", "shop"); code != exitError {
		t.Fatalf("ensure: exit %d: %s", code, f.stderr)
	}
	want := slices.Concat([][]string{idRead("app1"), idRead("app2")}, collectLog(f, "app1", "shop"),
		[][]string{sudoCall("app2", "status", "-json"),
			sudoCall("app2", "start", "-project", "shop", "-pattern=*orders*", "-host-id="+b)},
		collectLog(f, "app2", "shop"))
	if !slices.EqualFunc(f.log, want, slices.Equal) {
		t.Errorf("ensure calls\n got %q\nwant %q", f.log, want)
	}
	if !strings.Contains(f.stdout.String(), "app1: project shop: no host identity of its own (above), "+
		"not restarted, only collected") {
		t.Errorf("stdout:\n%s", f.stdout)
	}
	if after := readFile(t, f.registry); !bytes.Equal(recorded, after) {
		t.Errorf("registry changed:\n%s", after)
	}
}

// TestDeployReadsMachineIDsFirst: hosts with ids of their own deploy as
// before, after one read per registered host — the host deploy does not
// name too, since the build compares every host of the store — with no
// -host-id and no change to the registry.
func TestDeployReadsMachineIDsFirst(t *testing.T) {
	f := newDeployFixture(t)
	before := readFile(t, f.registry)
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
	if after := readFile(t, f.registry); !bytes.Equal(before, after) {
		t.Errorf("registry changed for hosts with ids of their own:\n%s", after)
	}
}

// TestDeployMachineIDUnread: a host whose machine-id or hostname cannot
// be read, or whose id is empty, is left out of the comparison and never
// a reason to refuse the others. One deploy does not name gets a note;
// one it names fails on its own path, the other host is still deployed.
func TestDeployMachineIDUnread(t *testing.T) {
	down := errors.New("ssh: connect to host app2 port 22: No route to host")
	f := newDeployFixture(t)
	f.answers["app2 "] = reply{err: down}
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitOK {
		t.Fatalf("app2 down, deploy app1: exit %d: %s", code, f.stderr)
	}
	if want := "iormeshctl: app2: machine-id and hostname not read, not compared: " + down.Error(); !strings.Contains(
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
	if strings.Contains(f.stderr.String(), "no host identity") {
		t.Errorf("an unreachable host refused:\n%s", f.stderr)
	}

	f = newDeployFixture(t)
	f.answerFacts("app1", "", "node")
	f.answerFacts("app2", "", "node")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitOK {
		t.Errorf("two empty ids: exit %d: %s", code, f.stderr)
	}
	if want := "iormeshctl: app2: machine-id and hostname not read, not compared: want /etc/machine-id " +
		"and the hostname, one line each, got 1 lines"; !strings.Contains(f.stderr.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.stderr)
	}
}

// TestDeployHostnameUnread (decision #77): a hostname that cannot be
// read is an unread identity, as an unread machine-id is: a clone whose
// twin's name is unknown is compared with nobody and deployed with no
// -host-id, the twin noted.
func TestDeployHostnameUnread(t *testing.T) {
	f := newDeployFixture(t)
	f.clones(cloneID, "app1")
	f.answers["app2 cat /etc/machine-id /proc/sys/kernel/hostname"] = reply{out: cloneID + "\n",
		err: errors.New("cat: /proc/sys/kernel/hostname: No such file or directory")}
	f.mustRun(t, "deploy", "-dist", f.dist, "-project", "billing", "app1")
	if want := "iormeshctl: app2: machine-id and hostname not read, not compared: cat: " +
		"/proc/sys/kernel/hostname: No such file or directory"; !strings.Contains(f.stderr.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.stderr)
	}
	if slices.ContainsFunc(f.log, func(c []string) bool {
		return slices.ContainsFunc(c, func(a string) bool { return strings.HasPrefix(a, "-host-id") })
	}) {
		t.Errorf("a host compared with nobody got a -host-id: %q", f.log)
	}
	assertRecorded(t, f.registry, nil)
}

// TestDeployClonesBadMachineID: clones whose shared id is not of
// machine-id(5)'s form derive no host_id; they are refused, with the
// fix of #73.
func TestDeployClonesBadMachineID(t *testing.T) {
	f := newDeployFixture(t)
	f.clones("clone", "app1", "app2")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	for _, want := range []string{"iormeshctl: app1 and app2 share machine-id clone under hostnames of " +
		"their own, but it is not machine-id(5)'s 32 lowercase hex digits, so no host_id is derived: give " +
		"each machine its own (on el9: sudo rm /etc/machine-id && sudo systemd-machine-id-setup, then reboot)\n",
		"nothing started, registry unchanged"} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.stderr)
		}
	}
}

// TestDeploySingleHostReadsNoMachineID: with one registered host and no
// recorded host_id there is nothing to compare, so nothing is read.
func TestDeploySingleHostReadsNoMachineID(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "rm", "app2")
	f.mustRun(t, "deploy", "-dist", f.dist, "app1")
	if slices.ContainsFunc(f.log, func(c []string) bool { return slices.Contains(c, "/etc/machine-id") }) {
		t.Errorf("a lone host's machine-id read: %q", f.log)
	}
}

// TestDeploySharedMachineIDElsewhere: the refusal is for the hosts the
// command works on. Two other registered hosts that are one machine do
// not keep a host with its own id from being deployed — the build would
// use its segments — and deploying one of the two is refused, naming
// every host of the group, in registry order.
func TestDeploySharedMachineIDElsewhere(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app3")
	f.oneMachine("clone", "app2", "app3")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitOK {
		t.Fatalf("deploy app1: exit %d: %s", code, f.stderr)
	}
	code := f.run("deploy", "-dist", f.dist, "app1", "app3")
	if code != exitError || !strings.Contains(f.stderr.String(),
		"iormeshctl: app2 and app3 are one machine under two names (machine-id clone, hostname node): ") {
		t.Errorf("deploy app1 app3: exit %d: %s", code, f.stderr)
	}
	if len(f.log) != 3 {
		t.Errorf("calls beyond the three id reads: %q", f.log)
	}
}

// TestSharedMachineIDTerminalSafe: the id and the hostname are what a
// host answers, and a compromised one must not reach the terminal as
// control sequences.
func TestSharedMachineIDTerminalSafe(t *testing.T) {
	f := newDeployFixture(t)
	f.oneMachine("\x1b[2Jid", "app1", "app2")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	f.answerFacts("app1", cloneID, "\x1b]0;title\x07")
	f.answerFacts("app2", cloneID, "\x1b]0;title\x07")
	if code := f.run("deploy", "-dist", f.dist, "app1"); code != exitError {
		t.Fatalf("exit %d: %s", code, f.stderr)
	}
	if strings.ContainsRune(f.stderr.String(), '\x1b') {
		t.Errorf("raw escape on stderr: %q", f.stderr)
	}
}

// TestEnsureSkipsOneMachineTwoNames: ensure runs from a timer over days,
// so two names of one machine must not stop it for the others. The
// healthy host beside the pair is ensured as ever (status, restart,
// collect); the pair gets no status read and no start, is still
// collected, and the run exits 1 with the group line and the fix.
// Ensuring only the healthy host passes; with ids of their own all are
// ensured again.
func TestEnsureSkipsOneMachineTwoNames(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", "app3")
	for _, h := range []string{"app1", "app2", "app3"} {
		f.answers[h+" "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: statusJSON(
			ended("shop", "duration", "false", 0))}
	}
	f.oneMachine("clone", "app2", "app3")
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
	whole := "iormeshctl: app2 and app3 are one machine under two names (machine-id clone, hostname node): " +
		"iormeshctl rm the second name\n" +
		"iormeshctl: " + identityFix + "no session restarted on app2 app3, their segments still collected " +
		"(docs/troubleshooting.md, \"Deploy and the sudoers rule\")\n"
	if f.stderr.String() != whole {
		t.Errorf("stderr\n got %s\nwant %s", f.stderr, whole)
	}
	for _, want := range []string{"app1: project shop: ended (duration), restarted",
		"app2: project shop: no host identity of its own (above), not restarted, only collected",
		"app3: project shop: no host identity of its own (above), not restarted, only collected"} {
		if !strings.Contains(f.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.stdout)
		}
	}
	if code := f.run("ensure", "app1"); code != exitOK || f.stderr.Len() != 0 {
		t.Errorf("ensure of the healthy host alone: exit %d: %s", code, f.stderr)
	}
	f.answerFacts("app3", "other", "app3")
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
// and the refusal are one error line, the host named in both.
func TestEnsureSharedMachineIDAndFailure(t *testing.T) {
	f := newDeployFixture(t)
	f.oneMachine("clone", "app1", "app2")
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

// TestEnsureAssignsCloneIDs: ensure identifies clones as deploy does — a
// clone it restarts gets its derived id, recorded — so a timer's ensure
// before the first deploy does not start them under one id.
func TestEnsureAssignsCloneIDs(t *testing.T) {
	f := newDeployFixture(t)
	f.clones(cloneID, "app1", "app2")
	f.answers["app2 "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: statusJSON(
		ended("shop", "duration", "false", 0))}
	f.mustRun(t, "ensure", "app2")
	b := derived(t, "app2")
	if !slices.ContainsFunc(f.log, func(c []string) bool {
		return slices.Equal(c, sudoCall("app2", "start",
			"-project", "shop", "-pattern=*orders*", "-host-id="+b))
	}) {
		t.Errorf("app2 not restarted with its id: %q", f.log)
	}
	assertRecorded(t, f.registry, map[string]string{"app2": b})
}
