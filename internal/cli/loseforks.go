package cli

import (
	"fmt"
	"os"
)

// The end-to-end test of decision #57 needs a fork record lost at will: a
// full ring loses one only by chance. The test-only IORMESH_TEST_LOSE_FORKS=1
// has the reader drop every fork record of a new process and count it as
// lost (bpf.Config.TestLoseForks), which is what the session sees when the
// ring had no room for it: the kernel gave the child its entry all the same.
// Like the test clock skew (clockskew.go) it is an environment variable,
// read by a foreground run only, refused through the sudoers rule (a sudoer
// must not make a root session lose records) and by start (the unit would
// never see it), and announced loudly.
const testLoseForksEnv = "IORMESH_TEST_LOSE_FORKS"

// testLoseForks parses the test-only forced loss from env: "" is off, "1"
// on. gated says the process came through the sudoers rule, which refuses
// it. Every error wraps errUsage.
func testLoseForks(env func(string) string, gated bool) (bool, error) {
	switch v := env(testLoseForksEnv); {
	case v == "":
		return false, nil
	case gated:
		return false, fmt.Errorf("%w: %s is test-only and not allowed under sudo", errUsage, testLoseForksEnv)
	case v != "1":
		return false, fmt.Errorf("%w: %s=%q: only 1 turns it on", errUsage, testLoseForksEnv, v)
	}
	return true, nil
}

// runLoseForks is testLoseForks for this process's run, gated as the clock
// skew is (runGated).
func runLoseForks() (bool, error) {
	return testLoseForks(os.Getenv, runGated())
}

// refuseStartLoseForks fails a start with the forced loss set: the unit
// would trace without it.
func refuseStartLoseForks(env func(string) string) error {
	if env(testLoseForksEnv) == "" {
		return nil
	}
	return fmt.Errorf("%w: %s is test-only and applies to a foreground run only; "+
		"start's unit never inherits it", errUsage, testLoseForksEnv)
}
