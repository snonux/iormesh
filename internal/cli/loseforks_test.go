package cli

import (
	"errors"
	"strings"
	"testing"
)

// TestLoseForksEnv: the test-only forced loss is off unless set to 1,
// refused for any other value, refused through the sudoers rule, and
// refused by start, whose unit would never see it (decision #57's
// end-to-end test).
func TestLoseForksEnv(t *testing.T) {
	env := func(v string) func(string) string {
		return func(name string) string {
			if name == testLoseForksEnv {
				return v
			}
			return ""
		}
	}
	if on, err := testLoseForks(env(""), true); on || err != nil {
		t.Fatalf("unset: %v, %v; want off", on, err)
	}
	if on, err := testLoseForks(env("1"), false); !on || err != nil {
		t.Fatalf("1: %v, %v; want on", on, err)
	}
	for _, c := range []struct {
		v     string
		gated bool
	}{{"1", true}, {"yes", false}} {
		if _, err := testLoseForks(env(c.v), c.gated); !errors.Is(err, errUsage) ||
			!strings.Contains(err.Error(), testLoseForksEnv) {
			t.Errorf("%q gated %v: %v; want a usage error naming %s", c.v, c.gated, err, testLoseForksEnv)
		}
	}
	if err := refuseStartLoseForks(env("1")); !errors.Is(err, errUsage) {
		t.Errorf("start with the forced loss: %v; want a usage error", err)
	}
	if err := refuseStartLoseForks(env("")); err != nil {
		t.Errorf("start without it: %v", err)
	}
}
