//go:build mage

// The Java agent's tests (M3 steps 1–2): unit tests as a plain Java main,
// then smoke runs with -javaagent that show the hooks fire and the JVM
// still runs. The build is in magefile_agent.go.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"

	"git.buetow.org/iormesh/internal/dist"
)

// agentTestDir holds the compiled tests and the smoke target.
var agentTestDir = filepath.Join(agentBuildDir, "test")

// smokeKinds are the hook kinds AgentSmoke's I/O must close at least one
// bracket of: every kind the hook tables use (HookTable.KINDS), http, the
// HTTP hooks' requests recorded (task 3b4), and dns, the name lookups'
// mappings (task wd4).
var smokeKinds = []string{"open", "read", "write", "seek", "close", "socket",
	"bind", "connect", "listen", "accept", "shutdown", "unlink", "rename", "stat", "http", "dns"}

// smokeHooks are single hooks, owner.method+descriptor as the debug dump
// names them, that AgentSmoke must close a bracket of beyond their kind,
// stat, which Files.readAttributes already covers: FileInputStream.length,
// readAllBytes's fstat (decision #61), and FileInputStream.available
// (decision #69). Every variant lists them.
var smokeHooks = []string{
	"java/io/FileInputStream.length()J",
	"java/io/FileInputStream.available()I",
}

// smokeHooksWhereListed are #69's size queries that not every variant
// lists: RandomAccessFile.length is a native method in 17, and the file
// dispatcher is FileDispatcherImpl in 17, UnixFileDispatcherImpl from 21.
// AgentSmoke must close a bracket of each one the JVM's table has; that
// the right variants list them is HookTableTest's part.
var smokeHooksWhereListed = []string{
	"java/io/RandomAccessFile.length()J",
	"sun/nio/ch/FileDispatcherImpl.size(Ljava/io/FileDescriptor;)J",
	"sun/nio/ch/UnixFileDispatcherImpl.size(Ljava/io/FileDescriptor;)J",
}

// AgentTest builds the agent and runs its unit tests and smoke runs with
// the java on PATH, then again with each JDK in IORMESH_AGENT_JDKS (a
// colon-separated list of JAVA_HOMEs, e.g. a JDK 17 to check the jdk17
// hook table), and finally runs the workload's file-basic scenario under
// the agent. Last, internal/agentspool's Java-driven tests read rings
// the real agent wrote (decision #27): a concurrent RingStress writer and
// the workload under the agent with a spool directory. agentTestDir is
// cleared first: AgentBuild may keep agent/build (agentJarFresh), and
// classes of deleted test sources must not survive into the run. It
// starts with AgentReproTest, whose second build AgentBuild then keeps.
func AgentTest() error {
	mg.SerialDeps(AgentReproTest, AgentBuild, WorkloadBuild)
	cp := strings.Join(agentBuildOutputs, ":")
	if err := os.RemoveAll(agentTestDir); err != nil {
		return err
	}
	if err := javacAgent("agent/test/src", agentTestDir, cp); err != nil {
		return err
	}
	for _, java := range agentTestJavas() {
		if err := sh.RunV(java, "-cp", agentTestDir+":"+cp, "iormesh.agent.AgentTests"); err != nil {
			return fmt.Errorf("%s: unit tests: %w", java, err)
		}
		if err := smokeAgent(java); err != nil {
			return err
		}
	}
	if err := smokeWorkloadFileBasic(); err != nil {
		return err
	}
	return agentSpoolJavaTests()
}

// AgentReproTest builds the agent jar from scratch twice (agent/build
// removed, as on a clean checkout) and fails unless both have the same
// SHA-256 and carry sourceDate (task bm4): an operator's own `mage
// release` of a tag must match the published archive byte for byte. The
// two builds take about 40 s on the laptop, a bounded price; the second
// is left as the current jar, which AgentBuild then finds fresh. CI runs
// it as its own step, as it runs no AgentTest.
func AgentReproTest() error {
	if err := verifyASM(); err != nil {
		return err
	}
	date, err := sourceDate()
	if err != nil {
		return err
	}
	var sums [2]string
	for i := range sums {
		if err := buildAgentJar(date); err != nil {
			return err
		}
		if sums[i], err = fileSHA256(agentJar); err != nil {
			return err
		}
	}
	if sums[0] != sums[1] {
		return fmt.Errorf("%s is not reproducible: two clean builds gave sha256 %s and %s",
			agentJar, sums[0], sums[1])
	}
	if ok, err := dist.JarDated(agentJar, date); err != nil || !ok {
		return fmt.Errorf("%s: entries not dated %s (%v)", agentJar, dist.JarDate(date), err)
	}
	fmt.Printf("%s: two clean builds, sha256 %s, entries dated %s\n", agentJar, sums[0], dist.JarDate(date))
	return nil
}

// fileSHA256 is the hex SHA-256 of the file at path.
func fileSHA256(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// agentSpoolJavaTests runs internal/agentspool's TestJava* tests, which
// skip unless these variables name the classes and jars (absolute, since
// go test runs in the package directory).
func agentSpoolJavaTests() error {
	abs := func(p string) string {
		a, err := filepath.Abs(p)
		if err != nil {
			return p
		}
		return a
	}
	env := map[string]string{
		"CGO_ENABLED":           "0",
		"IORMESH_AGENT_TEST_CP": abs(agentTestDir) + ":" + abs(agentBridgeDir),
		"IORMESH_AGENT_JAR":     abs(agentJar),
		"IORMESH_WORKLOAD_JAR":  abs(workloadJar),
	}
	return sh.RunWithV(env, "go", "test", "-count=1", "-v", "-run", "^TestJava",
		"./internal/agentspool/")
}

// agentTestJavas is the java on PATH plus bin/java of each JDK listed
// in IORMESH_AGENT_JDKS.
func agentTestJavas() []string {
	javas := []string{"java"}
	for _, home := range strings.Split(os.Getenv("IORMESH_AGENT_JDKS"), ":") {
		if home != "" {
			javas = append(javas, filepath.Join(home, "bin", "java"))
		}
	}
	return javas
}

// smokeAgent runs AgentSmoke under the agent, with boot-class bytecode
// verification on: it must print "ok", every
// table row of a loaded class must have been applied, and each kind in
// smokeKinds must have closed a bracket. A spool directory beside the
// dump gives the agent a ring (nobody reads it): the HTTP hooks record
// only into one, and "http" is among smokeKinds.
func smokeAgent(java string) error {
	debug, cleanup, err := agentDebugPath("smoke")
	if err != nil {
		return err
	}
	defer cleanup()
	spool := filepath.Join(filepath.Dir(debug), "spool")
	if err := os.Mkdir(spool, 0o700); err != nil {
		return err
	}
	// Boot classes are not verified by default; turning it on makes a
	// bad rewrite (e.g. a wrong stack map frame) fail here, not in the
	// field.
	out, err := exec.Command(java, "-XX:+UnlockDiagnosticVMOptions",
		"-XX:+BytecodeVerificationLocal", "-javaagent:"+agentJar+"=spool="+spool+",debug="+debug,
		"-cp", agentTestDir, "iormesh.agent.AgentSmoke").Output()
	if err != nil {
		return fmt.Errorf("%s: AgentSmoke under the agent: %w", java, err)
	}
	if strings.TrimSpace(string(out)) != "ok" {
		return fmt.Errorf("%s: AgentSmoke printed %q, want ok", java, out)
	}
	return checkAgentDebug(java+" AgentSmoke", debug, smokeKinds, smokeHooks, smokeHooksWhereListed)
}

// smokeWorkloadFileBasic runs the file-basic scenario under the agent:
// the workload's output contract must be intact — stdout is the PID
// alone, the markers are on stderr (next to the JVM's CDS note about
// the appended bootstrap path) — and its opens, write and read must
// have closed brackets.
func smokeWorkloadFileBasic() error {
	debug, cleanup, err := agentDebugPath("file-basic")
	if err != nil {
		return err
	}
	defer cleanup()
	cmd := exec.Command("java", "-javaagent:"+agentJar+"=debug="+debug,
		"-jar", workloadJar, "file-basic")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("file-basic under the agent: %w: %s", err, stderr.String())
	}
	if got := strings.TrimSpace(string(out)); got != strconv.Itoa(cmd.Process.Pid) {
		return fmt.Errorf("file-basic under the agent: stdout %q, want the PID %d",
			got, cmd.Process.Pid)
	}
	for _, m := range []string{"marker file-basic/begin", "marker file-basic/end"} {
		if !strings.Contains(stderr.String(), m+"\n") {
			return fmt.Errorf("file-basic under the agent: no %q on stderr: %s", m, stderr.String())
		}
	}
	return checkAgentDebug("file-basic", debug, []string{"open", "write", "read"}, nil, nil)
}

// agentDebugPath returns a fresh path for the agent's debug dump and a
// cleanup that removes its temporary directory.
func agentDebugPath(name string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "iormesh-agent-test-")
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(dir, name+".hooks.tsv"), func() { _ = os.RemoveAll(dir) }, nil
}

// checkAgentDebug reads the agent's debug dump (readAgentDebug) and fails
// on a kind in kinds that closed no bracket, on a hook in hooks
// (owner.method plus descriptor) that closed none or is not in the dump,
// or on a hook in whereListed that is in the dump and closed none. Every
// such failure is reported, not only the first. The three rules are
// functions of their own so that each stays simple (task ju4's review:
// one function with all three loops had a complexity of 9 and, as a mage
// helper, no unit coverage).
func checkAgentDebug(run, path string, kinds, hooks, whereListed []string) error {
	closed, byHook, err := readAgentDebug(run, path)
	if err != nil {
		return err
	}
	err = errors.Join(kindsClosed(run, closed, kinds),
		hooksClosed(run, byHook, hooks), listedClosed(run, byHook, whereListed))
	if err != nil {
		return err
	}
	fmt.Printf("%s: hooks fired %v\n", run, closed)
	return nil
}

// kindsClosed fails on the first kind in kinds that closed no bracket.
func kindsClosed(run string, closed map[string]int64, kinds []string) error {
	for _, k := range kinds {
		if closed[k] == 0 {
			return fmt.Errorf("%s: no %s bracket closed (%v)", run, k, closed)
		}
	}
	return nil
}

// hooksClosed fails on the first hook in hooks that closed no bracket or
// is not in the dump at all.
func hooksClosed(run string, byHook map[string]int64, hooks []string) error {
	for _, h := range hooks {
		if byHook[h] == 0 {
			return fmt.Errorf("%s: hook %s closed no bracket (or is not in the table)", run, h)
		}
	}
	return nil
}

// listedClosed fails on the first hook in hooks that is in the dump and
// closed no bracket; a hook this JVM's table does not list passes.
func listedClosed(run string, byHook map[string]int64, hooks []string) error {
	for _, h := range hooks {
		if n, listed := byHook[h]; listed && n == 0 {
			return fmt.Errorf("%s: hook %s is in the table but closed no bracket", run, h)
		}
	}
	return nil
}

// readAgentDebug sums the closed brackets of the agent's debug dump (one
// row per hook: id, kind, class, method, descriptor, status, closed
// brackets) per kind and per hook (owner.method plus descriptor), and
// fails on a "missing" row — a listed method this JDK lacks — or a
// malformed one.
func readAgentDebug(run, path string) (closed, byHook map[string]int64, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: no agent debug dump: %w", run, err)
	}
	closed, byHook = map[string]int64{}, map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 7 {
			return nil, nil, fmt.Errorf("%s: bad debug row %q", run, line)
		}
		if f[5] == "missing" {
			return nil, nil, fmt.Errorf("%s: hook %s %s.%s%s missing from this JDK", run, f[0], f[2], f[3], f[4])
		}
		n, err := strconv.ParseInt(f[6], 10, 64)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: bad count in %q: %w", run, line, err)
		}
		closed[f[1]] += n
		byHook[f[2]+"."+f[3]+f[4]] += n
	}
	return closed, byHook, nil
}
