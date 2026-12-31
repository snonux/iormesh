package ctl

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveOpenerReaped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	pidPath := filepath.Join(dir, "child")
	t.Setenv("CHILD", pidPath)
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nprintf %s $$ > \"$CHILD\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := systemOpener("http://127.0.0.1:12345/test"); err != nil {
		t.Fatal(err)
	}
	var pid []byte
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		pid, _ = os.ReadFile(pidPath)
		if len(pid) > 0 {
			if _, err := os.Stat(filepath.Join("/proc", string(pid))); os.IsNotExist(err) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("desktop opener child %s was not reaped", pid)
}
