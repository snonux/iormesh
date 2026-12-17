package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestUninstallLeavesForeignFiles (decision #79): a home shared with other
// files, the SSH user's own home directory in the worst case, loses only
// what iormesh installed and wrote.
func TestUninstallLeavesForeignFiles(t *testing.T) {
	home := filepath.Join(t.TempDir(), "ops")
	foreign := []string{"notes.txt", "bin/backup.sh", "lib/x.so", "etc/app.conf", "traces/holiday/photo.jpg",
		"staging/site.tar", "servers.yaml", "minisign.pub", "store/shop/app1/a.parquet", "services.db"}
	ours := []string{"bin/iormesh", "etc/minisign.pub", "etc/confined-follow-local", "lib/iormesh-agent.jar",
		"run/follow.lock", "staging/iormesh-linux-amd64", "traces/shop/ready/a.parquet", "traces/shop/state.json"}
	for _, f := range append(foreign, ours...) {
		mustMkdir(t, filepath.Dir(filepath.Join(home, f)))
		mustWrite(t, filepath.Join(home, f), []byte("x"), 0o600)
	}
	c, out := testControl(newFakeSystemd(), nil)
	if err := c.uninstallFrom(context.Background(), home, filepath.Join(t.TempDir(), "none")); err != nil {
		t.Fatal(err)
	}
	for _, f := range foreign {
		if _, err := os.Stat(filepath.Join(home, f)); err != nil {
			t.Errorf("foreign file gone: %v", err)
		}
	}
	for _, f := range ours {
		if _, err := os.Lstat(filepath.Join(home, f)); !os.IsNotExist(err) {
			t.Errorf("%s left (%v); output %q", f, err, out)
		}
	}
	for _, d := range []string{"run", "traces/shop"} {
		if _, err := os.Lstat(filepath.Join(home, d)); !os.IsNotExist(err) {
			t.Errorf("%s/ left (%v)", d, err)
		}
	}
}
