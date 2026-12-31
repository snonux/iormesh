package ctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/federate"
)

// lockedTransport makes a fixture's fake safe for several hosts at once.
type lockedTransport struct {
	mu *sync.Mutex
	fakeTransport
}

func (l lockedTransport) Run(ctx context.Context, argv ...string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fakeTransport.Run(ctx, argv...)
}

func (l lockedTransport) Push(ctx context.Context, dir string, files ...string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fakeTransport.Push(ctx, dir, files...)
}

func (l lockedTransport) Fetch(ctx context.Context, remote, local string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fakeTransport.Fetch(ctx, remote, local)
}

// atOnce turns the fixture's commands to several hosts at a time.
func (f *deployFixture) atOnce() {
	var mu sync.Mutex
	f.e.hosts = hostsAtOnce
	f.e.transport = func(host string) (federate.Transport, error) {
		return lockedTransport{mu: &mu, fakeTransport: f.transport(host)}, nil
	}
}

// TestEachHost: the hosts are worked on at once, never more than e.hosts,
// and the output is each host's in host order, whichever ends first,
// stdout and stderr of a host in the order it wrote them.
func TestEachHost(t *testing.T) {
	const n, limit = 6, 3
	var out bytes.Buffer
	e := env{stdout: &out, stderr: &out, hosts: limit}
	var mu sync.Mutex
	running, most := 0, 0
	full := make(chan struct{})
	e.eachHost(n, func(i int, e env) {
		mu.Lock()
		if running++; running > most {
			if most = running; most == limit {
				close(full)
			}
		}
		mu.Unlock()
		_, _ = fmt.Fprintf(e.stdout, "%d out\n", i)
		select {
		case <-full: // the first ones wait until limit of them run
		case <-time.After(10 * time.Second):
			t.Error("the hosts do not run at once")
		}
		time.Sleep(time.Duration(n-i) * time.Millisecond) // the later, the sooner done
		_, _ = fmt.Fprintf(e.stderr, "%d err\n", i)
		mu.Lock()
		running--
		mu.Unlock()
	})
	var want strings.Builder
	for i := range n {
		fmt.Fprintf(&want, "%d out\n%d err\n", i, i)
	}
	if out.String() != want.String() || most != limit {
		t.Errorf("at most %d at once (want %d), output:\n%s", most, limit, &out)
	}
}

// TestDeployAtOnce: deploy -all on every host at a time prints and
// records what one host after the other would, a failed host included,
// and closes with what now traces only when nothing failed.
func TestDeployAtOnce(t *testing.T) {
	var outs, records []string
	for _, atOnce := range []bool{false, true} {
		f := newDeployFixture(t)
		for i := range 12 {
			f.mustRun(t, "add", "-project", "shop", "-listen-port", "80", fmt.Sprintf("web%d", i))
		}
		if atOnce {
			f.atOnce()
		}
		f.mustRun(t, "deploy", "-dist", f.dist, "-all")
		if want := "deployed 15 sessions on 14 hosts; after some traffic: iormeshctl refresh\n"; !strings.HasSuffix(
			f.stdout.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.stdout)
		}
		f.answers["web3 uname"] = reply{err: errors.New("exit status 255: no route")}
		if code := f.run("deploy", "-dist", f.dist, "-restart", "-all"); code != exitError ||
			!strings.Contains(f.stderr.String(), "deploy failed on 1 of 14 hosts: web3") ||
			strings.Contains(f.stdout.String(), "\ndeployed ") {
			t.Errorf("exit %d, stderr %s", code, f.stderr)
		}
		outs = append(outs, strings.ReplaceAll(f.stdout.String(), f.dist, "DIST")+f.stderr.String())
		rec, err := loadDeployed(f.record)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, fmt.Sprint(rec))
	}
	if outs[0] != outs[1] {
		t.Errorf("one by one:\n%s\nat once:\n%s", outs[0], outs[1])
	}
	if records[0] != records[1] || strings.Count(records[0], "shop:") != 14 {
		t.Errorf("one by one: %s\nat once:    %s", records[0], records[1])
	}
}

// TestDeployAll: -all is every registered host, with -project the ones
// that have it, and is refused beside a HOST or with nothing registered.
func TestDeployAll(t *testing.T) {
	f := newDeployFixture(t)
	for _, tc := range []struct{ project, want string }{{"shop", "app1 app2"}, {"billing", "app1"}} {
		f.mustRun(t, "deploy", "-dist", f.dist, "-all", "-project", tc.project)
		var pushed []string
		for _, c := range f.log {
			if c[1] == "push" {
				pushed = append(pushed, c[0])
			}
		}
		if got := strings.Join(pushed, " "); got != tc.want {
			t.Errorf("-project %s went to %q, want %q", tc.project, got, tc.want)
		}
	}
	for _, tc := range []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"-all", "app1"}, exitUsage, "or -all"},
		{[]string{"-all", "-project", "nope"}, exitError, "nope"},
		{[]string{"-all", "-registry", f.registry + ".none"}, exitError, "no hosts or pods registered"},
	} {
		if code := f.run(slices.Concat([]string{"deploy", "-dist", f.dist}, tc.args)...); code != tc.code ||
			!strings.Contains(f.stderr.String(), tc.msg) || len(f.log) > 0 {
			t.Errorf("deploy %v: exit %d, stderr %s, calls %q", tc.args, code, f.stderr, f.log)
		}
	}
}

// TestCollectStatusAtOnce: collect, status and ensure reach every host,
// name the failed one and keep the registry's order.
func TestCollectStatusAtOnce(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "shop", "-listen-port", "80", "web1")
	f.atOnce()
	f.answers["app2 "] = reply{err: errors.New("exit status 255: no route")}
	for _, h := range []string{"app1", "web1"} {
		f.answers[h+" sudo -n /opt/iormesh/bin/iormesh status -json"] = reply{out: "[]"}
	}
	for _, tc := range []struct{ cmd, failed string }{
		{"collect", "collect failed on 1 of 3 hosts: app2"},
		{"status", "status failed on 1 of 3 targets"},
		{"ensure", "ensure failed on 1 of 3 targets: app2"},
	} {
		if code := f.run(tc.cmd); code != exitError || !strings.Contains(f.stderr.String(), tc.failed) {
			t.Errorf("%s: exit %d, stderr %s", tc.cmd, code, f.stderr)
		}
		out := f.stdout.String()
		if a, w := strings.Index(out, "app1"), strings.LastIndex(out, "web1"); a < 0 || w < a {
			t.Errorf("%s: stdout:\n%s", tc.cmd, out)
		}
	}
}

// TestEnsureAtOnceOutdatesEveryRecord: hosts whose sessions ensure restarts
// at once, each with flags edited since the deploy, all have their entry in
// the one deploy record cleared; none brings another's back.
func TestEnsureAtOnceOutdatesEveryRecord(t *testing.T) {
	f := newDeployFixture(t)
	for i := range 12 {
		f.mustRun(t, "add", "-project", "shop", "-pattern", "*orders*", fmt.Sprintf("web%d", i))
	}
	f.mustRun(t, "deploy", "-dist", f.dist, "-all")
	r, err := federate.LoadRegistry(f.registry)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Servers {
		r.Servers[i].Projects[0].Flags = []string{"-duration", "2h"}
		f.answers[r.Servers[i].Host+" "+strings.Join(sudoTr, " ")+" status -json"] = reply{
			out: statusJSON(ended(r.Servers[i].Projects[0].Name, "duration", "false", 0))}
	}
	if err := r.Save(f.registry); err != nil {
		t.Fatal(err)
	}
	f.atOnce()
	f.mustRun(t, "ensure")
	rec, err := loadDeployed(f.record)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range r.Servers {
		last, ok := rec[s.Host][s.Projects[0].Name]
		if !ok || len(last.Start) > 0 {
			t.Errorf("%s: record %+v (there: %v), want a cleared entry", s.Host, last, ok)
		}
	}
}

// TestBootstrapHosts: several hosts in one command; the one that fails is
// named and the others are bootstrapped.
func TestBootstrapHosts(t *testing.T) {
	f := newBootstrapFixture(t) // app2 answers that it has a tracer
	f.atOnce()
	if code := f.run("bootstrap", "-apply", "-dist", f.dist, "app2", "app1", "app2"); code != exitError ||
		!strings.Contains(f.stderr.String(), "iormeshctl: app2: /opt/iormesh/bin/iormesh already exists") ||
		!strings.Contains(f.stderr.String(), "bootstrap failed on 1 of 2 hosts: app2") {
		t.Errorf("exit %d, stderr %s", code, f.stderr)
	}
	if !strings.Contains(f.stdout.String(), "app1: bootstrapped; ") {
		t.Errorf("stdout: %s", f.stdout)
	}
	f.mustRun(t, "bootstrap", "-dist", f.dist, "app1", "app2")
	for _, h := range []string{"app1", "app2"} {
		if !strings.Contains(f.stdout.String(), "# iormeshctl bootstrap "+h+":") {
			t.Errorf("no steps for %s:\n%s", h, f.stdout)
		}
	}
	if code := f.run("bootstrap", "-apply", "-dist", f.dist, "app1", "nope"); code != exitError || len(f.log) > 0 {
		t.Errorf("an unregistered host: exit %d, calls %q", code, f.log)
	}
}

// TestAddJava: -java stores the agent's flags with the paths of the
// project's host, before the operator's own, as if typed.
func TestAddJava(t *testing.T) {
	f := newDeployFixture(t)
	f.mustRun(t, "add", "-project", "web", "-pattern", "x", "-home", "/srv/mesh", "app3")
	for _, tc := range []struct{ project, host, home string }{
		{"pay", "app1", "/opt/iormesh"}, {"pay", "app3", "/srv/mesh"}, {"pay", "app4", "/opt/iormesh"},
	} {
		f.mustRun(t, "add", "-project", tc.project, "-pattern", "y", "-java", tc.host, "-duration", "1h")
		r, err := federate.LoadRegistry(f.registry)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := r.Lookup(tc.host)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"-spool", tc.home + "/spool/pay", "-agent", tc.home + "/lib/iormesh-agent.jar", "-duration", "1h"}
		if got := srv.Projects[len(srv.Projects)-1].Flags; !slices.Equal(got, want) {
			t.Errorf("%s: flags %q, want %q", tc.host, got, want)
		}
	}
	f.mustRun(t, "add", "-project", "pay", "-pattern", "y", "-java", "-home", "/srv/x", "app5")
	if data := readFile(t, f.registry); !bytes.Contains(data, []byte("/srv/x/spool/pay")) {
		t.Errorf("registry:\n%s", data)
	}
}

// errSlowStart is start's error for a unit still loading its probes when its
// two minutes were over, as the tracer words it.
var errSlowStart = errors.New("exit status 1: iormesh: iormesh-shop.service has not attached after 2m0s; " +
	"it keeps running (iormesh status, journalctl -u iormesh-shop.service)")

// TestDeploySlowAttach: a session start gave up waiting for is a success
// once its status says running, the last session's end not being taken for
// this one's; one that ends instead, or whose tracer reports an error, is
// start's failure, and so is any other start error, without a look.
func TestDeploySlowAttach(t *testing.T) {
	report := func(unit, state string) string {
		return fmt.Sprintf(`[{"project":"shop","unit_state":%q,"state":%q}]`, unit, state)
	}
	for i, tc := range []struct {
		start   error
		answers []string
		code    int
	}{
		{errSlowStart, []string{report("active/running", ""), report("active/running", "ended"),
			report("active/running", "running")}, exitOK},
		{errSlowStart, []string{report("active/running", ""), report("failed/failed", "ended")}, exitError},
		{errSlowStart, []string{`[]`}, exitError},
		{errors.New("exit status 1: boom"), nil, exitError},
	} {
		f := newDeployFixture(t)
		f.e.slowPoll = time.Millisecond
		f.answers["app2 sudo -n /opt/iormesh/bin/iormesh start"] = reply{err: tc.start}
		asked := 0
		f.e.transport = func(host string) (federate.Transport, error) {
			ft := f.transport(host)
			ft.respond = func(host string, argv []string) ([]byte, error) {
				if argv[len(argv)-1] != "-json" {
					return f.respond(host, argv)
				}
				asked++
				return []byte(tc.answers[min(asked, len(tc.answers))-1]), nil
			}
			return ft, nil
		}
		code := f.run("deploy", "-dist", f.dist, "app2")
		if code != tc.code || asked != len(tc.answers) {
			t.Errorf("case %d: exit %d after %d looks, want %d after %d; stderr %s", i, code, asked, tc.code,
				len(tc.answers), f.stderr)
		}
		if rec, err := loadDeployed(f.record); err != nil || (len(rec["app2"]) == 1) != (tc.code == exitOK) {
			t.Errorf("case %d: record %v (%v)", i, rec, err)
		}
	}
}

// TestStatusStarting: a live unit without a state of its own yet, also
// one whose state is still the last session's end, reads "starting".
func TestStatusStarting(t *testing.T) {
	f := newDeployFixture(t)
	f.answers["app1 sudo -n /opt/iormesh/bin/iormesh status -json"] = reply{out: `[
	 {"project":"shop","unit_state":"active/running","state":""},
	 {"project":"billing","unit_state":"active/running","state":"ended",
	  "session":{"end_reason":"stop","operator_stop":true}}]`}
	f.mustRun(t, "status", "app1")
	for _, p := range []string{"shop", "billing"} {
		row := strings.Join(statusLine(f.stdout.String(), "app1", p), " ")
		if !strings.Contains(row, " starting - ") || !strings.Contains(row, "attaching its probes") ||
			strings.Contains(row, "operator") {
			t.Errorf("%s: %q", p, row)
		}
	}
}
