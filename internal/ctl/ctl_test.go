package ctl

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/k8s"
)

// testEnv points the default registry at a temp file; the operator's
// ~/.config is never touched. Its hosts answer but have no tracer
// installed, so rm only edits the registry.
func testEnv(t *testing.T) (env, *bytes.Buffer, *bytes.Buffer, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	path := filepath.Join(t.TempDir(), "iormesh", "servers.yaml")
	deployed := filepath.Join(t.TempDir(), "share", deployedFileName)
	notThere := exitStatus(t, 1)
	store := filepath.Join(t.TempDir(), "traces")
	e := env{stdout: &stdout, stderr: &stderr, statfs: roomyDisk,
		registry: func() (string, error) { return path, nil },
		deployed: func() (string, error) { return deployed, nil },
		traces:   func() (string, error) { return store, nil },
		transport: func(host string) (federate.Transport, error) {
			return fakeTransport{host: host, log: &[][]string{}, respond: func(_ string, argv []string) ([]byte, error) {
				if argv[0] == "test" {
					return nil, notThere
				}
				return nil, nil
			}}, nil
		}}
	return e, &stdout, &stderr, path
}

// TestAddRm walks add → add → rm -project → rm through the CLI and checks
// the file after each step.
func TestAddRm(t *testing.T) {
	e, stdout, stderr, path := testEnv(t)
	steps := []struct {
		args []string
		want []federate.Server
	}{
		{[]string{"add", "-project", "shop", "-pattern", "*orders*", "app1", "--", "-duration", "1h"},
			[]federate.Server{{Host: "app1", Projects: []federate.Project{
				{Name: "shop", Target: federate.Target{Pattern: "*orders*"}, Flags: []string{"-duration", "1h"}}}}}},
		{[]string{"add", "-project", "billing", "-listen-port", "8443", "app1"},
			[]federate.Server{{Host: "app1", Projects: []federate.Project{
				{Name: "shop", Target: federate.Target{Pattern: "*orders*"}, Flags: []string{"-duration", "1h"}},
				{Name: "billing", Target: federate.Target{ListenPort: 8443}}}}}},
		{[]string{"rm", "-project", "shop", "app1"},
			[]federate.Server{{Host: "app1", Projects: []federate.Project{
				{Name: "billing", Target: federate.Target{ListenPort: 8443}}}}}},
		{[]string{"rm", "app1"}, []federate.Server{}},
	}
	for _, s := range steps {
		if code := run(s.args, e); code != exitOK {
			t.Fatalf("%v: exit %d, stderr %s", s.args, code, stderr)
		}
		r, err := federate.LoadRegistry(path)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(r.Servers, s.want) {
			t.Errorf("after %v:\n got %+v\nwant %+v", s.args, r.Servers, s.want)
		}
	}
	if !strings.Contains(stdout.String(), "added app1 project shop") {
		t.Errorf("stdout: %q", stdout)
	}
}

// TestAddPinnedPaths: add stores -trace-dir/-spool/-agent when they name
// the paths deploy pins them to; other values are refused
// (TestCommandErrors).
func TestAddPinnedPaths(t *testing.T) {
	e, _, stderr, path := testEnv(t)
	flags := []string{"-trace-dir", "/opt/iormesh/traces", "--spool=/opt/iormesh/spool/shop/",
		"-agent", "/opt/iormesh/lib/iormesh-agent.jar"}
	args := append([]string{"add", "-project", "shop", "-pattern", "java", "app1"}, flags...)
	if code := run(args, e); code != exitOK {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	r, err := federate.LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Servers[0].Projects[0].Flags; !reflect.DeepEqual(got, flags) {
		t.Errorf("flags %q, want %q", got, flags)
	}
}

// TestFollowOptOutKept (decision #45): -follow-local=false is stored with
// the entry, shown by list, and part of every start of it: deploy's and
// ensure's (startArgs) and a pod's run.
func TestFollowOptOutKept(t *testing.T) {
	e, stdout, stderr, path := testEnv(t)
	const off = "-follow-local=false"
	if code := run([]string{"add", "-project", "shop", "-pattern", "java", "app1", off}, e); code != exitOK {
		t.Fatalf("add: exit %d, stderr %s", code, stderr)
	}
	// Another edit of the registry must not lose it.
	if code := run([]string{"add", "-project", "other", "-pattern", "x", "app1"}, e); code != exitOK {
		t.Fatalf("second add: exit %d, stderr %s", code, stderr)
	}
	r, err := federate.LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	p := r.Servers[0].Projects[0]
	for name, argv := range map[string][]string{"registry": p.Flags, "start": startArgs(p, ""), "pod": podRunArgs(p)} {
		if !slices.Contains(argv, off) {
			t.Errorf("%s: %q lacks %s", name, argv, off)
		}
	}
	if err := checkPodFlags(p); err != nil {
		t.Errorf("a pod entry refuses the opt-out: %v", err)
	}
	stdout.Reset()
	if code := run([]string{"list"}, e); code != exitOK || !strings.Contains(stdout.String(), off) {
		t.Errorf("list: exit %d, stdout %q, stderr %s; want %s", code, stdout, stderr, off)
	}
}

// TestNetworkOnlyKept (decision #72, task gv4): -no-trace-families=file
// is a per-project tracer flag like any other - add stores it in either
// spelling, deploy and a pod accept it (checkDeployFlags, checkPodFlags),
// and it is part of every start of the entry (startArgs) and of a pod's
// run, next to an opt-in family; list shows it.
func TestNetworkOnlyKept(t *testing.T) {
	for _, flags := range [][]string{{"-no-trace-families=file"}, {"-no-trace-families", "file", "-trace-families=ipc"}} {
		e, stdout, stderr, path := testEnv(t)
		args := append([]string{"add", "-project", "shop", "-listen-port", "8080", "app1"}, flags...)
		if code := run(args, e); code != exitOK {
			t.Fatalf("add %q: exit %d, stderr %s", flags, code, stderr)
		}
		r, err := federate.LoadRegistry(path)
		if err != nil {
			t.Fatal(err)
		}
		p := r.Servers[0].Projects[0]
		for name, argv := range map[string][]string{"registry": p.Flags, "start": startArgs(p, ""), "pod": podRunArgs(p)} {
			for _, f := range flags {
				if !slices.Contains(argv, f) {
					t.Errorf("%s: %q lacks %s", name, argv, f)
				}
			}
		}
		if err := checkDeployFlags(p, hostlayout.Default); err != nil {
			t.Errorf("deploy refuses %q: %v", flags, err)
		}
		if err := checkPodFlags(p); err != nil {
			t.Errorf("a pod entry refuses %q: %v", flags, err)
		}
		stdout.Reset()
		if code := run([]string{"list"}, e); code != exitOK || !strings.Contains(stdout.String(), flags[0]) {
			t.Errorf("list: exit %d, stdout %q, stderr %s; want %s", code, stdout, stderr, flags[0])
		}
	}
}

// TestPodFollowRefused (review of phase 1): a pod is a deployed session
// too, so its entry may turn following off but not on, nor limit it.
// deploy and ensure refuse before they contact a pod.
func TestPodFollowRefused(t *testing.T) {
	for flags, ok := range map[string]bool{
		"-follow-local=false": true, "--follow-local=0": true, "-native-stacks -follow-local=f": true,
		"-follow-local": false, "-follow-local=true": false, "-follow-local=maybe": false,
		// A boolean flag takes no separate value: this turns it on.
		"-follow-local false":   false,
		"-follow-local-hops 1":  false,
		"--follow-local-max=8":  false,
		"-follow-local-hops=-1": false,
	} {
		p := federate.Project{Name: "shop", Target: federate.Target{Pattern: "java"}, Flags: strings.Fields(flags)}
		pod := podEntry{ref: "shop/pod", projects: []federate.Project{p}}
		pod.scope.Mode = k8s.ModeDebug
		for name, err := range map[string]error{"deploy": checkPodFlags(p),
			"ensure": checkEnsurePods([]collectTarget{{host: "shop/pod", pod: &pod}})} {
			if ok != (err == nil) || (!ok && !strings.Contains(err.Error(), "only -follow-local=false")) {
				t.Errorf("%s of %s: %v; want it allowed: %v", name, flags, err, ok)
			}
		}
	}
}

// TestCommandErrors: each failure exits non-zero, says why, and leaves
// the registry as it was.
func TestCommandErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		code int
		msg  string
	}{
		{"duplicate add", []string{"add", "-project", "shop", "-pattern", "java", "app1"}, exitError, "already registered"},
		{"rm unknown host", []string{"rm", "nope"}, exitError, "host not registered"},
		{"rm unknown project", []string{"rm", "-project", "nope", "app1"}, exitError, "project not registered"},
		{"no host", []string{"add", "-project", "x", "-pattern", "java"}, exitUsage, "needs a HOST"},
		{"no project", []string{"add", "-pattern", "java", "app2"}, exitError, "invalid entry"},
		{"option host", []string{"add", "-project", "x", "-pattern", "java", "-oProxyCommand=id"}, exitUsage, "flag provided but not defined"},
		{"option host after --", []string{"add", "-project", "x", "-pattern", "java", "--", "-oProxyCommand=id"}, exitError, "invalid entry"},
		{"flag after host", []string{"add", "-pattern", "java", "app2", "-project", "x"}, exitUsage, "go before HOST"},
		{"owned tracer flag", []string{"add", "-project", "x", "-pattern", "java", "app2", "--out=/tmp"}, exitUsage, "go before HOST"},
		{"host id is deploy's", []string{"add", "-project", "x", "-pattern", "java", "app2", "--", "-host-id=x"}, exitUsage, "go before HOST"},
		{"pinned tracer flag", []string{"add", "-project", "x", "-pattern", "j", "host", "-trace-dir", "/data"}, exitUsage, "a deployed session may only use"},
		{"pinned tracer flag joined", []string{"add", "-project", "x", "-pattern", "j", "host", "--", "--spool=/tmp/s"}, exitUsage, "a deployed session may only use"},
		{"refused tracer flag", []string{"add", "-project", "x", "-pattern", "j", "host", "-cpuprofile", "/tmp/p"}, exitUsage, "not allowed through sudo"},
		{"following turned on", []string{"add", "-project", "x", "-pattern", "j", "host", "-follow-local"}, exitUsage, "only -follow-local=false"},
		{"port range", []string{"add", "-project", "x", "-listen-port", "70000", "app2"}, exitUsage, "out of range"},
		{"rm two hosts", []string{"rm", "a", "b"}, exitUsage, "exactly one HOST"},
		{"unknown subcommand", []string{"frobnicate"}, exitUsage, "unknown subcommand"},
		{"deploy without host", []string{"deploy"}, exitUsage, "one or more HOSTs"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, _, stderr, path := testEnv(t)
			if code := run([]string{"add", "-project", "shop", "-pattern", "java", "app1"}, e); code != exitOK {
				t.Fatalf("setup add: exit %d: %s", code, stderr)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if code := run(c.args, e); code != c.code || !strings.Contains(stderr.String(), c.msg) {
				t.Errorf("exit %d, stderr %q; want %d with %q", code, stderr, c.code, c.msg)
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Errorf("registry changed:\n%s", after)
			}
		})
	}
}

func TestRegistryFlagOverridesDefault(t *testing.T) {
	e, _, stderr, defaultPath := testEnv(t)
	other := filepath.Join(t.TempDir(), "other.yaml")
	if code := run([]string{"add", "-registry", other, "-project", "p", "-pattern", "java", "h"}, e); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("-registry file not written: %v", err)
	}
	if _, err := os.Stat(defaultPath); !os.IsNotExist(err) {
		t.Errorf("default registry touched: %v", err)
	}
}

func TestUsage(t *testing.T) {
	e, stdout, stderr, _ := testEnv(t)
	if code := run(nil, e); code != exitUsage || !strings.Contains(stderr.String(), "iormeshctl add") {
		t.Errorf("no args: exit %d, stderr %q", code, stderr)
	}
	if code := run([]string{"help"}, e); code != exitOK || !strings.Contains(stdout.String(), "  rm  ") {
		t.Errorf("help: exit %d, stdout %q", code, stdout)
	}
}
