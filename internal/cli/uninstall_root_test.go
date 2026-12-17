package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// mustMount mounts source on the new directory dir for the rest of the
// test: a tmpfs, or with MS_BIND the directory source.
func mustMount(t *testing.T, source, dir string, flags uintptr) {
	t.Helper()
	mustMkdir(t, dir)
	if err := unix.Mount(source, dir, "tmpfs", flags, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Unmount(dir, unix.MNT_DETACH) })
}

// TestUninstallMountsRoot (decision #79): the home and its traces/ may be
// volumes: uninstall empties them of iormesh's files, keeps the directories
// and finishes. What is mounted further below is not iormesh's, also a bind
// mount from the same file system in a place iormesh uses itself.
func TestUninstallMountsRoot(t *testing.T) {
	inMountNS(t)
	base := t.TempDir()
	home, other := filepath.Join(base, "mesh"), filepath.Join(base, "other")
	foreign := []string{"state.json", "a.parquet", "ready/a.parquet"}
	fillHome(t, other, foreign)
	mustMount(t, "volume", home, 0)
	mustMount(t, "volume", filepath.Join(home, "traces"), 0)
	ours := []string{"bin/iormesh", "etc/minisign.pub", "lib/iormesh-agent.jar", "run/follow.lock",
		"traces/billing/state.json", "traces/billing/ready/a.parquet", "traces/shop/state.json", "traces/shop/ready/a.parquet"}
	fillHome(t, home, ours)
	for _, dir := range []string{"traces/shop/x", "traces/site", "traces/pay/ready"} {
		mustMount(t, other, filepath.Join(home, dir), unix.MS_BIND)
	}
	fillHome(t, home, []string{"traces/pay/state.json"})
	c, out := testControl(newFakeSystemd(), nil)
	if err := c.uninstallFrom(context.Background(), home, ""); err != nil {
		t.Errorf("uninstall: %v", err)
	}
	checkFiles(t, other, foreign, true)
	checkFiles(t, home, append(ours, "bin", "etc", "lib", "run", "traces/billing", "traces/pay/state.json"), false)
	for _, want := range []string{"left " + home + "/traces/site: ", "left " + home + "/traces/pay/ready: ",
		"left " + home + "/traces: ", "kept the directory: "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q does not say %q", out, want)
		}
	}
}
