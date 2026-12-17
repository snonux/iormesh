package cli

import (
	"errors"
	"fmt"

	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/javaattach"
)

// A JVM loads the agent jar and writes its ring as its own user, so that
// user must be able to reach both. Below /opt/iormesh everyone can; a home
// in a home directory (0700 on el9) shuts the others out (decision #79).
// iormesh never opens such a directory up: it says what is in the way.

// agentReachable says whether pid's user can reach the jar and the spool
// (javaattach.Attacher.Reachable). A variable like newAgentLoader.
var agentReachable = javaattach.New().Reachable

// reachHint is the way out of err, a javaattach.ErrUnreachable.
func reachHint(err error) error {
	if home.Home != hostlayout.Default {
		return fmt.Errorf("%w; set this host's home to %s (iormeshctl add without -home), which every user can "+
			"enter, or trace without the agent", err, hostlayout.Default)
	}
	return fmt.Errorf("%w; name an -agent and a -spool it can reach", err)
}

// checkReach refuses a session whose agent one of the JVMs running at its
// start could not load or use: their Java stacks would be missing, and
// only a line in the journal would say so. JVMs that appear later are
// checked as they are loaded (agentStages.target) and named one by one.
func checkReach(pids []uint32, agent, spool string) error {
	var errs []error
	for _, pid := range pids {
		if !sameMountNS(pid) {
			continue // gets a stage of its own inside its root
		}
		if err := agentReachable(pid, agent, spool); err != nil {
			errs = append(errs, fmt.Errorf("-agent: pid %d: %w", pid, reachHint(err)))
		}
	}
	return errors.Join(errs...)
}

// warnSpool says at a start with a spool that JVMs of other users will not
// reach it, before any is known: those with -javaagent on their command
// line never pass checkReach.
func (c control) warnSpool(spool string) {
	if spool == "" {
		return
	}
	if err := javaattach.ReachableByAll(c.confine.spoolRoot); err != nil {
		_, _ = fmt.Fprintf(c.stdout, "iormesh: warning: a JVM of another user gets no Java stacks: %v\n", reachHint(err))
	}
}
