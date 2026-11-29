package cli

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"iormesh/internal/k8s"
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

// TestFollowPodDefault: the variable iormeshctl's containers carry turns
// following off where it would be on by default, and says so. It never
// turns it on, an explicit flag wins over it, and any other value is
// refused. Without it, the default stands.
func TestFollowPodDefault(t *testing.T) {
	for _, c := range []struct {
		env    string
		flag   optionalBool
		on, ok bool
		why    string
	}{
		{"", optionalBool{value: true}, true, true, ""},
		{"false", optionalBool{value: true}, false, true, followOffEnv},
		{"0", optionalBool{value: true}, false, true, followOffEnv},
		{"false", optionalBool{value: true, set: true}, true, true, ""},
		{"false", optionalBool{set: true}, false, true, ""},
		{"true", optionalBool{}, false, true, ""},
		{"true", optionalBool{value: true}, true, true, ""},
		{"off", optionalBool{value: true}, true, false, ""},
	} {
		f := c.flag
		err := f.defaultFromEnv(func(k string) string {
			if k != k8s.EnvFollowLocal {
				t.Errorf("read %s", k)
			}
			return c.env
		})
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, errUsage)) || f.value != c.on || f.why != c.why {
			t.Errorf("%q with %+v: %+v, %v; want on %v (%q), ok %v", c.env, c.flag, f, err, c.on, c.why, c.ok)
		}
	}
	fakeProcs(t, 10)
	fakePodEnv(t, map[string]string{k8s.EnvFollowLocal: "off"})
	if _, err := parseRunFlags([]string{"-pid", "10", "-project", "p", "-out", "o"}, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Errorf("run with a wrong %s: %v, want a usage error", k8s.EnvFollowLocal, err)
	}
}

// TestFollowConfined: a confined session never follows, whatever the
// default is. Its user cannot turn following on, also not through its
// limits, and may turn it off.
func TestFollowConfined(t *testing.T) {
	k := confinement{traceRoot: defaultTraceDir, spoolRoot: defaultSpoolRoot, agent: installedAgent}
	base := runConfig{project: "p", traceDir: defaultTraceDir}

	def := base
	def.followLocal = true // the default once it is on
	if got, err := k.apply(def); err != nil || got.followLocal || got.followOff != followOffConfined {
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
		{runConfig{followOff: followOffConfined}, []string{"not following local peers", followOffConfined}},
	} {
		got := followText(c.cfg)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%q does not say %q", got, w)
			}
		}
	}
}
