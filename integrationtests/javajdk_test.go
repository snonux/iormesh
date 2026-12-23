package integrationtests

// The JDKs the Java following tests run on (task tq4): JDK 25 and Amazon
// Corretto 21, each named explicitly and logged, and every JVM a test
// starts checked to run on it. The test binary runs as root through
// `sudo -n -E`, whose secure_path replaces the caller's PATH: a java put
// first on the caller's PATH is not the one root finds, so the tests take
// the binary from an environment variable (which -E keeps) and prove,
// from /proc/<pid>/exe, which binary each JVM is.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// jdk25Env names a JDK 25 java binary; unset, the java on the test
	// binary's PATH is used (root's: /usr/bin/java on the laptop), which
	// must then be a 25.
	jdk25Env = "IORMESH_JDK25_JAVA"
	// corretto21Env names Amazon Corretto 21's java binary; unset, the
	// Corretto subtests skip, which fails the gate
	// (docs/testing/integration/suite.md, "The JDKs of the Java following
	// tests").
	corretto21Env = "IORMESH_CORRETTO21_JAVA"
)

// jdkSpec is one JDK the Java following tests run on: what names its
// binary and what its -version must say.
type jdkSpec struct {
	name   string // the subtest's name
	env    string // the variable naming its java binary
	major  string // the feature release -version must report
	vendor string // a string -version must hold, "" for any
	// onPath: when env is unset, the java on PATH is used rather than
	// skipping.
	onPath bool
}

var followJDKs = []jdkSpec{
	{name: "jdk25", env: jdk25Env, major: "25", onPath: true},
	{name: "corretto21", env: corretto21Env, major: "21", vendor: "Corretto"},
}

// followJDK is a resolved JDK: exe is the java binary with every link
// resolved, what /proc/<pid>/exe of its JVMs reads.
type followJDK struct {
	name, exe string
}

// forEachJDK runs f as one subtest per JDK of followJDKs. Every such test
// needs root, so without it the test skips before a JDK is looked for: an
// unprivileged `mage test` (CI) has no reason to have a JDK 25.
func forEachJDK(t *testing.T, f func(t *testing.T, jdk followJDK)) {
	t.Helper()
	requireRootForProbe(t)
	for _, s := range followJDKs {
		t.Run(s.name, func(t *testing.T) { f(t, s.resolve(t)) })
	}
}

// resolve finds s's java binary, runs its -version and checks it, and
// logs where the binary came from, what it resolves to and what it says.
// An unset variable without a PATH fallback skips the test, loudly.
func (s jdkSpec) resolve(t *testing.T) followJDK {
	t.Helper()
	java, from := os.Getenv(s.env), s.env
	if java == "" {
		if !s.onPath {
			t.Skipf("%s is not set: no %s java to run on; set it to the absolute path of its bin/java "+
				"(docs/testing/integration/suite.md, \"The JDKs of the Java following tests\")", s.env, s.name)
		}
		p, err := exec.LookPath("java")
		if err != nil {
			t.Fatalf("%s is not set and PATH %q has no java: %v", s.env, os.Getenv("PATH"), err)
		}
		java, from = p, fmt.Sprintf("the java on PATH %q (%s unset)", os.Getenv("PATH"), s.env)
	}
	exe, err := filepath.EvalSymlinks(java)
	if err == nil {
		exe, err = filepath.Abs(exe)
	}
	if err != nil {
		t.Fatalf("%s: %s: %v", s.name, java, err)
	}
	out, err := exec.Command(exe, "-version").CombinedOutput()
	version := strings.TrimSpace(string(out))
	if err != nil {
		t.Fatalf("%s: %s -version: %v\n%s", s.name, exe, err, version)
	}
	t.Logf("%s: %s, from %s, is %s:\n%s", s.name, java, from, exe, version)
	if !strings.Contains(version, `version "`+s.major) || !strings.Contains(version, s.vendor) {
		t.Fatalf("%s: %s is not a %s %s:\n%s", s.name, exe, s.vendor, s.major, version)
	}
	return followJDK{name: s.name, exe: exe}
}

// check fails unless the process of w runs this JDK's binary, and logs
// what it runs: the proof of which JVM ran.
func (j followJDK) check(t *testing.T, role string, w *Workload) {
	t.Helper()
	got, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", w.PID))
	if err != nil {
		t.Fatalf("%s pid %d: %v", role, w.PID, err)
	}
	t.Logf("%s: %s pid %d runs %s", j.name, role, w.PID, got)
	if got != j.exe {
		t.Fatalf("%s pid %d runs %s, want %s", role, w.PID, got, j.exe)
	}
}
