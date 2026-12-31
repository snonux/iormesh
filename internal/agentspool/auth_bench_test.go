package agentspool

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestJavaIdentityCost(t *testing.T) {
	if os.Getenv("IORMESH_IDENTITY_BENCH") == "" {
		t.Skip("mage identityBench")
	}
	for _, stack := range []string{"nostack", ""} {
		base := identityCost(t, stack, false)
		hooks := identityCost(t, stack, true)
		t.Logf("stack=%t baseline=%d ns hooks=%d ns added=%d ns", stack == "", base, hooks, hooks-base)
	}
}

func identityCost(t *testing.T, stack string, enabled bool) int64 {
	t.Helper()
	dir := t.TempDir()
	options := "spool=" + dir + ",ringsize=67108864"
	if stack != "" {
		options += "," + stack
	}
	if enabled {
		b, err := os.ReadFile("../../docs/skills/iormesh-identity/assets/demo.identity")
		if err != nil {
			t.Fatal(err)
		}
		rules := filepath.Join(dir, "rules")
		if err := os.WriteFile(rules, b, 0600); err != nil {
			t.Fatal(err)
		}
		options += ",identity=" + rules
	}
	cmd := exec.CommandContext(t.Context(), os.Getenv("IORMESH_IDENTITY_JAVA"), "-javaagent:"+os.Getenv("IORMESH_AGENT_JAR")+"="+options, "-cp", os.Getenv("IORMESH_AGENT_TEST_CP"), "demo.Bench")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	var ns, elapsed int64
	if _, err := fmt.Fscan(bufio.NewReader(stdout), &ns, &elapsed); err != nil {
		t.Fatal(err)
	}
	if elapsed > 1050000000 {
		t.Errorf("paced run took %d ns", elapsed)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.ring"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("ring %v %v", paths, err)
	}
	r, err := Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	n := 0
	_, err = r.Drain(func(record Record) {
		if _, ok := record.(Auth); ok {
			n++
		}
	})
	if err != nil || r.Losses().Total() != 0 || enabled && n != 42100 || !enabled && n != 0 {
		t.Fatalf("events %d, losses %+v, error %v", n, r.Losses(), err)
	}
	return ns
}
