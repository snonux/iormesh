package hostlayout

import (
	"path"
	"testing"

	"git.buetow.org/iormesh/internal/release"
)

// TestParse: a home is a clean absolute path of its own, never a system
// directory, and holds nothing a shell or rsync would read.
func TestParse(t *testing.T) {
	for in, want := range map[string]Home{
		"/opt/iormesh": Default, "/opt/iormesh/": Default, "/home/ops/.iormesh": "/home/ops/.iormesh",
		"/iormesh": "/iormesh", "/usr/local/iormesh": "/usr/local/iormesh", "/home/ops": "/home/ops",
	} {
		if got, err := Parse(in); err != nil || got != want {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "/", "//", "iormesh", "~/.iormesh", "/opt", "/usr/", "/usr/local", "/etc", "/home",
		"/root", "/tmp", "/opt/../etc", "/opt/./x", "/opt//x", "/opt/a b", "/opt/$HOME", "/opt/x;id", "/opt/x\n", "/a..b",
		"-x", "/opt/é"} {
		if got, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %q, want it refused", in, got)
		}
	}
}

// TestPaths pins the layout: scripts, runbooks and JVMs' options name
// these paths.
func TestPaths(t *testing.T) {
	const h = Home("/h/x")
	for got, want := range map[string]string{
		h.Binary(): "/h/x/bin/iormesh", h.Key(): "/h/x/etc/minisign.pub",
		h.ConfinedFollow(): "/h/x/etc/confined-follow-local", h.Agent(): "/h/x/lib/iormesh-agent.jar",
		h.TraceDir(): "/h/x/traces", h.SpoolRoot(): "/h/x/spool", h.Spool("shop"): "/h/x/spool/shop",
		h.RunDir(): "/h/x/run", h.FollowLock(): "/h/x/run/follow.lock", h.Staging(): "/h/x/staging",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if got := path.Base(h.Agent()); got != release.AgentFile {
		t.Errorf("jar %s, want the release name %s", got, release.AgentFile)
	}
}
