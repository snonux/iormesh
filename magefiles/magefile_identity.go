//go:build mage

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

// IdentityTest exercises two versions of the same synthetic library.
func IdentityTest() error { return exerciseIdentity(false) }

// IdentityBench measures the same calls with both stack settings.
func IdentityBench() error { return exerciseIdentity(true) }

func exerciseIdentity(bench bool) error {
	mg.Deps(AgentBuild)
	root, err := filepath.Abs(filepath.Join(agentBuildDir, "identity"))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	dir := filepath.Join(root, "classes")
	if err := javacAgent("agent/test/src/demo", dir, ""); err != nil {
		return err
	}
	jar, err := filepath.Abs(agentJar)
	if err != nil {
		return err
	}
	v1 := filepath.Join(root, "demo.jar")
	// Launchers in a different jar from the instrumented classes.
	app := filepath.Join(root, "app.jar")
	if err := sh.RunV("jar", "cf", app, "-C", dir, "demo/Calls.class", "-C", dir, "demo/Launch.class", "-C", dir, "demo/Bench.class"); err != nil {
		return err
	}
	for _, name := range []string{"Calls", "Launch", "Bench"} {
		if err := os.Remove(filepath.Join(dir, "demo", name+".class")); err != nil {
			return err
		}
	}
	if err := sh.RunV("jar", "cf", v1, "-C", dir, "."); err != nil {
		return err
	}
	v1 += string(filepath.ListSeparator) + app
	fat, err := versionTwo(root)
	if err != nil {
		return err
	}
	sample := filepath.Join(root, "sample.json")
	for _, java := range agentTestJavas() {
		env := map[string]string{"IORMESH_AGENT_TEST_CP": v1, "IORMESH_AGENT_JAR": jar, "IORMESH_IDENTITY_JAVA": java}
		test := "^TestJavaIdentity$"
		if bench {
			test = "^TestJavaIdentityCost$"
			env["IORMESH_IDENTITY_BENCH"] = "1"
		} else {
			env["IORMESH_IDENTITY_FAT"] = fat
			env["IORMESH_IDENTITY_SAMPLE"] = sample
		}
		fmt.Println("identity", java)
		if err := sh.RunWithV(env, "go", "test", "-count=1", "-v", "-run", test, "./internal/agentspool"); err != nil {
			return err
		}
	}
	if !bench {
		env := map[string]string{"IORMESH_IDENTITY_SAMPLE": sample}
		return sh.RunWithV(env, "go", "test", "-count=1", "-v", "-run", "^TestIdentity(Artifacts|Build)$", "./internal/ctl")
	}
	return nil
}

// Keep one fixture source. The second release adds a display helper
// and changes one overload, as in a rolling library upgrade.
func versionTwo(root string) (string, error) {
	dir := filepath.Join(root, "v2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	for _, name := range []string{"Calls.java", "Library.java"} {
		b, err := os.ReadFile(filepath.Join("agent/test/src/demo", name))
		if err != nil {
			return "", err
		}
		s := strings.NewReplacer(
			"new Library.Alternate().alternate(new Library.Addresses(\n                    socket.getLocalSocketAddress(), socket.getRemoteSocketAddress()));", "",
			"verify(Signed s, Account a)", "verify(Signed s, Account a, int version)",
			"verify(s, new Account(r.user));", "verify(s, new Account(r.user), 2);",
			"public void permit(", `public static class Display { public Account display(Result r) { return new Account("token-user"); } }
    public void permit(`,
			"Result result = verify(s);", "Result result = verify(s); new Display().display(result);").Replace(string(b))
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0600); err != nil {
			return "", err
		}
	}
	base := filepath.Join(root, "archive")
	if err := javacAgent(dir, filepath.Join(base, "BOOT-INF", "classes"), ""); err != nil {
		return "", err
	}
	// This deployment omits the alternate front end's dependency.
	if err := os.Remove(filepath.Join(base, "BOOT-INF", "classes", "demo", "Library$Addresses.class")); err != nil {
		return "", err
	}
	fat := filepath.Join(root, "fat.jar")
	return fat, sh.RunV("jar", "cf", fat, "-C", base, ".")
}
