package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/hostlayout"
)

// The default home's paths, spelled out: sudo argv, registries and JVMs'
// options on real hosts name them.
const (
	installedBinary  = "/opt/iormesh/bin/iormesh"
	installedAgent   = "/opt/iormesh/lib/iormesh-agent.jar"
	defaultTraceDir  = "/opt/iormesh/traces"
	defaultSpoolRoot = "/opt/iormesh/spool"
)

// withHome runs the rest of the test in h.
func withHome(t *testing.T, h tracerHome) {
	t.Helper()
	old := home
	home = h
	t.Cleanup(func() { home = old })
}

// fakeInstall makes a home with a binary and a pinned key and returns it.
func fakeInstall(t *testing.T) hostlayout.Home {
	t.Helper()
	h := hostlayout.Home(filepath.Join(t.TempDir(), "mesh"))
	for _, f := range []string{h.Binary(), h.Key()} {
		mustMkdir(t, filepath.Dir(f))
		mustWrite(t, f, []byte("x"), 0o644)
	}
	return h
}

// TestResolveHome (decision #79): the variable wins, else the home the
// binary is installed in, else /opt/iormesh; through sudo an installed
// binary never works on another home.
func TestResolveHome(t *testing.T) {
	h, other := fakeInstall(t), string(fakeInstall(t))
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(string(h), alias); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		self string
		env  map[string]string
		want string // "" is refused
		user int
	}{
		"default":                  {installedBinary, nil, "/opt/iormesh", -1},
		"unknown binary":           {"", nil, "/opt/iormesh", -1},
		"a build":                  {"/home/u/src/bin/iormesh", nil, "/opt/iormesh", -1},
		"own home, variable gone":  {h.Binary(), map[string]string{"SUDO_UID": "1000"}, string(h), 1000},
		"variable":                 {h.Binary(), map[string]string{"SUDO_UID": "1000", "IORMESH_HOME": string(h)}, string(h), 1000},
		"build with the variable":  {"/home/u/iormesh", map[string]string{"SUDO_UID": "1000", "IORMESH_HOME": other}, other, 1000},
		"the unit's run":           {h.Binary(), map[string]string{homeUserEnv: "1000", "IORMESH_HOME": string(h)}, string(h), 1000},
		"default has no user":      {installedBinary, map[string]string{"SUDO_UID": "1000"}, "/opt/iormesh", -1},
		"root's own sudo":          {h.Binary(), map[string]string{"SUDO_UID": "0"}, string(h), -1},
		"another home, sudo":       {h.Binary(), map[string]string{"SUDO_UID": "1000", "IORMESH_HOME": other}, "", 0},
		"default binary elsewhere": {installedBinary, map[string]string{"SUDO_UID": "1000", "IORMESH_HOME": other}, "", 0},
		"another home, root":       {h.Binary(), map[string]string{"IORMESH_HOME": other}, other, -1},
		"its home's alias":         {h.Binary(), map[string]string{"SUDO_UID": "1000", "IORMESH_HOME": alias}, string(h), 1000},
		"its home's alias, root":   {h.Binary(), map[string]string{"IORMESH_HOME": alias}, string(h), -1},
		"not a home":               {h.Binary(), map[string]string{"IORMESH_HOME": "/usr"}, "", 0},
		"relative":                 {h.Binary(), map[string]string{"IORMESH_HOME": "x"}, "", 0},
	} {
		got, err := resolveHome(tc.self, envOf(tc.env))
		if tc.want == "" {
			if !errors.Is(err, errUsage) {
				t.Errorf("%s: %+v, %v; want it refused", name, got, err)
			}
			continue
		}
		if err != nil || string(got.Home) != tc.want || got.user != tc.user {
			t.Errorf("%s: %+v, %v; want %s user %d", name, got, err, tc.want, tc.user)
		}
	}
}

// TestGateFollowsTheHome: an installed binary of another home is gated like
// /opt/iormesh's, and its pinned paths are that home's.
func TestGateFollowsTheHome(t *testing.T) {
	h := fakeInstall(t)
	sudo := envOf(map[string]string{"SUDO_UID": "1000", "SUDO_GID": "1000"})
	if !sudoGated(h.Binary(), sudo, os.Lstat) {
		t.Error("the installed binary of a home of its own is not gated")
	}
	withHome(t, tracerHome{Home: h, user: 1000})
	k, ok := runConfinement(h.Binary(), sudo)
	if !ok || k.traceRoot != h.TraceDir() || k.spool("p") != h.Spool("p") || k.agent != h.Agent() {
		t.Errorf("confinement %+v, %v; want the home's paths", k, ok)
	}
	for _, cfg := range []runConfig{
		{project: "p", traceDir: defaultTraceDir},
		{project: "p", traceDir: h.TraceDir(), spool: "/run/iormesh/spool/p"},
		{project: "p", traceDir: h.TraceDir(), spool: h.Spool("p"), agent: installedAgent},
	} {
		if err := k.check(cfg); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v, want refused", cfg, err)
		}
	}
}

// TestConfinedPathsThroughAnAlias: the registry may name the home through a
// symlink (/home on image-based systems), and so its -spool. The session
// then works on the home's own path, not on one the caller could turn
// elsewhere after the check. No other path passes.
func TestConfinedPathsThroughAnAlias(t *testing.T) {
	h := fakeInstall(t)
	alias := hostlayout.Home(filepath.Join(t.TempDir(), "alias"))
	if err := os.Symlink(string(h), string(alias)); err != nil {
		t.Fatal(err)
	}
	withHome(t, tracerHome{Home: h, user: 1000})
	k := newConfinement(envOf(nil), followSetting{})
	cfg, err := k.apply(runConfig{project: "p", traceDir: alias.TraceDir(), spool: alias.Spool("p")})
	if err != nil || cfg.traceDir != h.TraceDir() || cfg.spool != h.Spool("p") {
		t.Errorf("trace dir %s, spool %s, %v; want the home's own", cfg.traceDir, cfg.spool, err)
	}
	for _, cfg := range []runConfig{
		{project: "p", traceDir: fakeInstall(t).TraceDir()},
		{project: "p", traceDir: h.TraceDir(), spool: alias.Spool("other")},
		{project: "p", traceDir: h.TraceDir(), spool: "/spool/p"},
	} {
		if _, err := k.apply(cfg); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v, want refused", cfg, err)
		}
	}
}

// TestUnitGetsTheHome: systemd's environment has no IORMESH_HOME, so start
// hands its own on, and the user who may own the directories above it.
func TestUnitGetsTheHome(t *testing.T) {
	args := strings.Join(startConfig{}.unitArgs("/h/bin/iormesh", tracerHome{Home: "/h", user: 1000}), " ")
	for _, want := range []string{"--setenv=IORMESH_HOME=/h ", "--setenv=IORMESH_HOME_USER=1000 "} {
		if !strings.Contains(args, want) {
			t.Errorf("unit args %q lack %s", args, want)
		}
	}
	args = strings.Join(startConfig{}.unitArgs(installedBinary, tracerHome{Home: hostlayout.Default, user: -1}), " ")
	if strings.Contains(args, homeUserEnv) {
		t.Errorf("unit args %q name a user for the default home", args)
	}
}

// TestCheckHomeDirs: the directories down to a home of its own may be
// root's or the sudo caller's, and writable by nobody else.
func TestCheckHomeDirs(t *testing.T) {
	me := os.Geteuid()
	top := t.TempDir()
	h := filepath.Join(top, "ops", "mesh")
	mustMkdir(t, h)
	if err := checkHomeDirs(h, 0, me); err != nil {
		t.Errorf("the user's own home: %v", err)
	}
	if me != 0 {
		if err := checkHomeDirs(h, 0, me+1); err == nil {
			t.Error("another user's directories passed")
		}
	}
	if err := os.Chmod(filepath.Dir(h), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := checkHomeDirs(h, 0, me); err == nil {
		t.Error("a group-writable parent passed")
	}
	if err := os.Chmod(filepath.Dir(h), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "link")
	if err := os.Symlink(h, link); err != nil {
		t.Fatal(err)
	}
	if err := checkHomeDirs(link, 0, me); err == nil {
		t.Error("a symlinked home passed")
	}
}

// TestUserMayOwn: only the home and the directories above it, only for the
// sudo caller, and never with the default home.
func TestUserMayOwn(t *testing.T) {
	h := tracerHome{Home: "/home/ops/mesh", user: 1000}
	for dir, want := range map[string]bool{"/": true, "/home": true, "/home/ops": true, "/home/ops/mesh": true,
		"/home/ops/mesh/lib": false, "/home/op": false, "/etc": false} {
		if h.userMayOwn(dir, 1000) != want {
			t.Errorf("%s: want %v", dir, want)
		}
	}
	if h.userMayOwn("/home/ops", 1001) {
		t.Error("another uid may own it")
	}
	if (tracerHome{Home: hostlayout.Default, user: -1}).userMayOwn("/opt", 1000) {
		t.Error("the default home admits a user")
	}
}

// TestWithLabelType: only the type changes, as chcon -t does.
func TestWithLabelType(t *testing.T) {
	got, ok := withLabelType("unconfined_u:object_r:user_home_t:s0:c1", "bin_t")
	if !ok || got != "unconfined_u:object_r:bin_t:s0:c1" {
		t.Errorf("got %q, %v", got, ok)
	}
	if _, ok := withLabelType("", "bin_t"); ok {
		t.Error("an unlabelled file got a label")
	}
}
