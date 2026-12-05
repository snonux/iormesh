package cli

import (
	"bytes"
	"strings"
	"testing"
)

// noFiles is a filesystem without any container's marker file.
func noFiles(string) bool { return false }

// TestFollowContainerDefault: inside Kubernetes or a plain container,
// following is off where it would be on by default, and the start line
// names the sign that was seen (decision #45, task xq4). The signs come
// only from the injected environment and files, never from the machine
// the test runs on. An explicit flag wins either way, a run with no sign
// counts as a host, and an empty variable is no sign.
func TestFollowContainerDefault(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		files []string
		sign  string // "" is a host
	}{
		{"host", nil, nil, ""},
		{"empty variables", map[string]string{"KUBERNETES_SERVICE_HOST": "", "container": ""}, nil, ""},
		{"other files", nil, []string{"/run/.toolboxenv", "/.dockerinit"}, ""},
		{"kubernetes", map[string]string{"KUBERNETES_SERVICE_HOST": "10.96.0.1"}, nil, "KUBERNETES_SERVICE_HOST"},
		{"podman variable", map[string]string{"container": "podman"}, nil, "container"},
		{"nspawn variable", map[string]string{"container": "systemd-nspawn"}, nil, "container"},
		{"docker", nil, []string{"/.dockerenv"}, "/.dockerenv"},
		{"podman file", nil, []string{"/run/.containerenv"}, "/run/.containerenv"},
	}
	for _, c := range cases {
		getenv := func(k string) string { return c.env[k] }
		exists := func(p string) bool { return strings.Contains(strings.Join(c.files, "\n")+"\n", p+"\n") }
		byDefault := optionalBool{value: true}
		byDefault.defaultFromEnv(getenv, exists)
		switch {
		case c.sign == "" && (!byDefault.value || byDefault.why != ""):
			t.Errorf("%s: %+v, want following on by default", c.name, byDefault)
		case c.sign != "" && (byDefault.value || !strings.Contains(byDefault.why, c.sign) ||
			!strings.Contains(byDefault.why, "container") || !strings.Contains(byDefault.why, "-follow-local")):
			t.Errorf("%s: %+v, want it off, naming %q and -follow-local", c.name, byDefault, c.sign)
		}
		for _, flag := range []optionalBool{{value: true, set: true}, {set: true}, {}} {
			f := flag
			f.defaultFromEnv(getenv, exists)
			if f != flag {
				t.Errorf("%s, flag %+v: changed to %+v", c.name, flag, f)
			}
		}
	}
}

// TestFollowContainerRun: parseRunFlags looks for the container's signs
// through containerFile and podEnv, which the tests fake; in a container
// only the explicit -follow-local follows, and the start line says why
// it is off otherwise.
func TestFollowContainerRun(t *testing.T) {
	fakeProcs(t, 10)
	orig := containerFile
	containerFile = func(p string) bool { return p == "/.dockerenv" }
	t.Cleanup(func() { containerFile = orig })
	for flag, want := range map[string]bool{"": false, "-follow-local": true, "-follow-local=false": false} {
		args := []string{"-pid", "10", "-project", "p", "-out", "o"}
		if flag != "" {
			args = append(args, flag)
		}
		cfg, err := parseRunFlags(args, &bytes.Buffer{})
		if err != nil || cfg.followLocal != want {
			t.Errorf("%q: following %v, %v; want %v", flag, cfg.followLocal, err, want)
		}
		// Only a default that is on has a reason to be off.
		if flag == "" && followLocalDefault && !strings.Contains(followText(cfg), "/.dockerenv") {
			t.Errorf("start line %q does not say why", followText(cfg))
		}
	}
}
