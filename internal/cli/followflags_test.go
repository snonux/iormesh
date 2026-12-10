package cli

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/tracepoints"
)

// TestFollowFlags: -follow-local's default, its values and its limits,
// which need it on.
func TestFollowFlags(t *testing.T) {
	fakeProcs(t, 10)
	cases := []struct {
		args      []string
		on, set   bool
		hops, max int
		bad       bool
	}{
		{nil, followLocalDefault, false, 0, 0, false},
		{[]string{"-follow-local"}, true, true, 0, 0, false},
		{[]string{"-follow-local=true", "-follow-local-hops", "2", "-follow-local-max=8"}, true, true, 2, 8, false},
		{[]string{"-follow-local=false"}, false, true, 0, 0, false},
		{[]string{"-follow-local=false", "-follow-local-hops=1"}, false, true, 0, 0, true},
		{[]string{"-follow-local=false", "-follow-local-max=1"}, false, true, 0, 0, true},
		{[]string{"-follow-local", "-follow-local-hops=-1"}, false, true, 0, 0, true},
		{[]string{"-follow-local", "-follow-local-max=-1"}, false, true, 0, 0, true},
		{[]string{"-follow-local=maybe"}, false, true, 0, 0, true},
	}
	for _, target := range [][]string{{"-pid", "10"}, {"-pattern", "*app*"}, {"-listen-port", "80"}} {
		for _, c := range cases {
			args := slices.Concat(target, []string{"-project", "p", "-out", "o"}, c.args)
			cfg, err := parseRunFlags(args, &bytes.Buffer{})
			if c.bad {
				if !errors.Is(err, errUsage) {
					t.Errorf("%q: %v, want a usage error", args, err)
				}
				continue
			}
			if err != nil || cfg.followLocal != c.on || cfg.followLocalSet != c.set ||
				cfg.followHops != c.hops || cfg.followMax != c.max {
				t.Errorf("%q: on %v set %v hops %d max %d, %v", args, cfg.followLocal, cfg.followLocalSet,
					cfg.followHops, cfg.followMax, err)
			}
		}
	}
}

// TestFollowPodDefault: in a pod, and with any value of
// k8s.EnvFollowLocal but a true one, following is off where it would be
// on by default, and the start line says why. That includes a sidecar
// from before the variable, which only has the pod's own ones. No value
// turns following on, in a pod or not, and an explicit flag wins.
func TestFollowPodDefault(t *testing.T) {
	byDefault, off := optionalBool{value: true}, optionalBool{}
	asked, refused := optionalBool{value: true, set: true}, optionalBool{set: true}
	pods := map[string]map[string]string{"host": {}, "pod": inPod, "pod name only": {k8s.EnvPodName: "x"}}
	for where, pod := range pods {
		for _, value := range []string{"", "true", "1", "false", "0", "off", "yes", "garbage", " "} {
			env := maps.Clone(pod)
			if value != "" {
				env[k8s.EnvFollowLocal] = value
			}
			why := ""
			switch {
			case value != "" && value != "true" && value != "1":
				why = followOffEnv
			case where != "host":
				why = followOffPod
			}
			for _, c := range []struct {
				flag optionalBool
				on   bool
				why  string
			}{{byDefault, why == "", why}, {off, false, ""}, {asked, true, ""}, {refused, false, ""}} {
				f := c.flag
				f.defaultFromEnv(func(k string) string { return env[k] }, noFiles)
				if f.value != c.on || f.why != c.why || f.set != c.flag.set {
					t.Errorf("%s, %q, flag %+v: %+v, want on %v (%q)", where, value, c.flag, f, c.on, c.why)
				}
			}
		}
	}
}

// TestFollowPodRun: a run in a pod does not fail on the variable, whatever
// it is, so a typo cannot crash-loop a sidecar. It follows only if the
// flag says so.
func TestFollowPodRun(t *testing.T) {
	fakeProcs(t, 10)
	for _, value := range []string{"", "true", "garbage"} {
		env := maps.Clone(inPod)
		env[k8s.EnvFollowLocal] = value
		fakePodEnv(t, env)
		for _, flag := range []string{"", "-follow-local"} {
			args := append([]string{"-pid", "10", "-out", "o"}, strings.Fields(flag)...)
			cfg, err := parseRunFlags(args, &bytes.Buffer{})
			if err != nil || cfg.followLocal != (flag != "") {
				t.Errorf("%q with %q: following %v, %v", value, flag, cfg.followLocal, err)
			}
		}
	}
}

// TestFollowConfined: without root's setting (decision #59) a confined
// session never follows, whatever the default is. Its user cannot turn
// following on, also not through its limits, and may turn it off.
func TestFollowConfined(t *testing.T) {
	k := confinement{traceRoot: defaultTraceDir, spoolRoot: defaultSpoolRoot, agent: installedAgent}
	base := runConfig{project: "p", traceDir: defaultTraceDir}

	def := base
	def.followLocal = true // the default once it is on
	if got, err := k.apply(def); err != nil || got.followLocal || got.followOff != (followSetting{}).followOffConfined() {
		t.Errorf("by default: following %v (%q), %v; want it off, saying why", got.followLocal, got.followOff, err)
	}
	off := base
	off.followLocalSet = true
	if got, err := k.apply(off); err != nil || got.followLocal {
		t.Errorf("-follow-local=false: following %v, %v; want it accepted", got.followLocal, err)
	}
	on := def
	on.followLocalSet = true
	limited := def
	limited.followHops = 1
	for name, cfg := range map[string]runConfig{"-follow-local": on, "a limit": limited} {
		if _, err := k.apply(cfg); !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "-follow-local") {
			t.Errorf("%s: %v, want a refusal naming -follow-local", name, err)
		}
	}
}

// TestStartForwardsFollowOff: start passes the opt-out on to the unit's
// run, whose flags are its own.
func TestStartForwardsFollowOff(t *testing.T) {
	c, _ := testControl(nil, map[string]string{})
	cfg, err := c.parseStart([]string{"-project", "shop", "-pattern", "*app*", "-follow-local=false"})
	if err != nil || !slices.Contains(cfg.runArgs, "-follow-local=false") {
		t.Fatalf("unit's run %q, %v; want -follow-local=false", cfg.runArgs, err)
	}
	if _, err := c.parseStart([]string{"-project", "shop", "-pattern", "*app*", "-follow-local"}); !errors.Is(err, errUsage) {
		t.Fatalf("start -follow-local: %v, want a refusal", err)
	}
}

// TestStartForwardsNoFiles (decision #72, task gv4): start passes
// -no-trace-families on to the unit's run with the opt-in families, a
// confined session may use it (it names no file and widens nothing), and
// both commands say that file I/O is not traced; a default run says
// nothing of it.
func TestStartForwardsNoFiles(t *testing.T) {
	c, _ := testControl(nil, map[string]string{})
	cfg, err := c.parseStart([]string{"-project", "shop", "-pattern", "*app*", "-no-trace-families", "file",
		"-trace-families=ipc"})
	if err != nil || !slices.Contains(cfg.runArgs, "-no-trace-families=file") ||
		!slices.Contains(cfg.runArgs, "-trace-families=ipc") {
		t.Fatalf("unit's run %q, %v; want both family flags", cfg.runArgs, err)
	}
	want := []tracepoints.TraceFamily{tracepoints.FamilySocket, tracepoints.FamilyIPC}
	if !slices.Equal(cfg.run.families, want) {
		t.Fatalf("start's own view of the families: %v", cfg.run.families)
	}
	if got := noFilesText(cfg.run.families); !strings.Contains(got, "not tracing file I/O") ||
		!strings.Contains(got, "families socket,ipc") || !strings.Contains(got, "or a pipe") {
		t.Errorf("start line %q", got)
	}
	if got := noFilesText([]tracepoints.TraceFamily{tracepoints.FamilySocket}); strings.Contains(got, "pipe") {
		t.Errorf("without ipc: %q", got)
	}
	if got := noFilesText(tracepoints.DefaultFamilies()); got != "" {
		t.Errorf("a default run says %q", got)
	}
	if _, err := c.parseStart([]string{"-project", "shop", "-pattern", "*app*", "-no-trace-families", "socket"}); !errors.Is(err, errUsage) {
		t.Fatalf("start -no-trace-families socket: %v, want a usage error", err)
	}
	if got := sessionFamilies(cfg.run.families); !slices.Equal(got, []string{"socket", "ipc"}) {
		t.Errorf("session header families %v", got)
	}
	if got := sessionFamilies(tracepoints.DefaultFamilies()); got != nil {
		t.Errorf("a default session's header names families %v", got)
	}
}

// TestFollowText: the start line says whether the session follows, and
// how to turn it off or why it is off.
func TestFollowText(t *testing.T) {
	for _, c := range []struct {
		cfg  runConfig
		want []string
	}{
		{runConfig{followLocal: true}, []string{"following local peers", "-follow-local=false"}},
		{runConfig{followLocal: true, followHops: 2, followMax: 8}, []string{"2 hops", "8 processes", "-follow-local=false"}},
		{runConfig{}, []string{"not following local peers"}},
		{runConfig{followOff: "x"}, []string{"not following local peers: x"}},
		{runConfig{followLocal: true, followOn: "root allows it"}, []string{"following local peers (root allows it; -follow-local=false"}},
	} {
		got := followText(c.cfg)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%q does not say %q", got, w)
			}
		}
	}
}
