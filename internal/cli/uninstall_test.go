package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/hostlayout"
)

// fillHome writes files (paths below home) with their directories.
func fillHome(t *testing.T, home string, files []string) {
	t.Helper()
	for _, f := range files {
		mustMkdir(t, filepath.Dir(filepath.Join(home, f)))
		mustWrite(t, filepath.Join(home, f), []byte("x"), 0o600)
	}
}

// checkFiles fails for each of files (paths below home) that is not there
// or, with want false, that still is.
func checkFiles(t *testing.T, home string, files []string, want bool) {
	t.Helper()
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(home, f)); (err == nil) != want {
			t.Errorf("%s: %v; want it there: %v", f, err, want)
		}
	}
}

// TestUninstallLeavesForeignFiles (decision #79): a home shared with other
// files, the SSH user's own home directory in the worst case, loses only
// what iormesh installed and wrote, also inside a project's directory and
// next to the staged files.
func TestUninstallLeavesForeignFiles(t *testing.T) {
	home := filepath.Join(t.TempDir(), "ops")
	foreign := []string{"notes.txt", "bin/backup.sh", "lib/x.so", "etc/app.conf", "servers.yaml", "minisign.pub",
		"store/shop/app1/a.parquet", "services.db",
		"traces/holiday/photo.jpg", "traces/shop/notes.txt", "traces/shop/ready/report.csv", "traces/shop/old/a.parquet",
		"traces/shop/ready/copy/a.parquet", "spool/shop/notes.txt",
		"staging/site.tar", "staging/iormesh-notes.txt", "staging/iormesh-linux-amd64.old", "staging/minisign.pub.bak",
		"staging/.iormesh-linux-amd64.swp", "staging/iormesh-linux-amd64-dir/a"}
	ours := []string{"bin/iormesh", "etc/minisign.pub", "etc/confined-follow-local", "lib/iormesh-agent.jar",
		"run/follow.lock", "spool/shop/12.ring", "spool/shop/12.0af3.ring", "spool/billing/7.ring",
		"staging/iormesh-linux-amd64", "staging/iormesh-linux-arm64.minisig", "staging/iormesh-agent.jar",
		"staging/minisign.pub", "staging/.iormesh-linux-amd64.Ab12Cd", "staging/.iormesh-agent.jar.minisig.Ab12Cd"}
	for _, p := range []string{"shop", "billing"} {
		for _, f := range []string{".lock", ".active-s1-events.parquet", "ready/a.parquet", ".state.json.42.tmp", StateFile} {
			ours = append(ours, "traces/"+p+"/"+f)
		}
	}
	fillHome(t, home, append(foreign, ours...))
	for _, p := range []string{"shop", "billing"} {
		if err := os.Chmod(filepath.Join(home, "spool", p), agentspool.SpoolMode); err != nil {
			t.Fatal(err)
		}
	}
	c, out := testControl(newFakeSystemd(), nil)
	if err := c.uninstallFrom(context.Background(), home, ""); err != nil {
		t.Fatal(err)
	}
	checkFiles(t, home, foreign, true)
	checkFiles(t, home, append(ours, "run", "traces/billing", "spool/billing"), false)
	if want := "left " + home + "/traces/shop/ready:"; !strings.Contains(out.String(), want) {
		t.Errorf("output %q does not say %q", out, want)
	}
}

// TestUninstallGoesOnAfterAnError: what one directory refuses does not keep
// the rest, nor the old tmpfiles lines, from going. The tracer and its key
// stay together until everything else is gone, so that the uninstall can be
// run again and still knows its home (installOf).
func TestUninstallGoesOnAfterAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes files from any directory")
	}
	h := fakeInstall(t)
	ours := []string{"traces/billing/state.json", "staging/minisign.pub", "lib/iormesh-agent.jar", "run/follow.lock"}
	fillHome(t, string(h), append(ours, "traces/shop/state.json"))
	shut := filepath.Join(h.TraceDir(), "shop")
	if err := os.Chmod(shut, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o700) })
	tmpfiles := filepath.Join(t.TempDir(), "iormesh.conf")
	mustWrite(t, tmpfiles, []byte(hostlayout.TmpfilesMarker+"\n"), 0o644)
	c, _ := testControl(newFakeSystemd(), nil)
	if err := c.uninstallFrom(context.Background(), string(h), tmpfiles); err == nil ||
		!strings.Contains(err.Error(), "traces/shop/state.json") {
		t.Errorf("uninstall: %v, want the file it could not remove", err)
	}
	checkFiles(t, string(h), ours, false)
	if _, err := os.Lstat(tmpfiles); !os.IsNotExist(err) {
		t.Errorf("tmpfiles lines left: %v", err)
	}
	if got, ok := installOf(h.Binary()); !ok || got != h {
		t.Errorf("the home is not recognised any more: %s, %v", got, ok)
	}
	if err := os.Chmod(shut, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := c.uninstallFrom(context.Background(), string(h), tmpfiles); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(string(h)); !os.IsNotExist(err) {
		t.Errorf("the second uninstall left the home: %v", err)
	}
}
