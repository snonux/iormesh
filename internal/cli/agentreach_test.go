package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/javaattach"
)

// shutOut makes the JVMs pids unable to reach the agent's files.
func shutOut(t *testing.T, pids ...uint32) {
	t.Helper()
	oldReach, oldNS := agentReachable, sameMountNS
	sameMountNS = func(uint32) bool { return true }
	agentReachable = func(pid uint32, _, _ string) error {
		for _, p := range pids {
			if p == pid {
				return fmt.Errorf("%w: uid 1000 is shut out by /home/ops (mode 0700)", javaattach.ErrUnreachable)
			}
		}
		return nil
	}
	t.Cleanup(func() { agentReachable, sameMountNS = oldReach, oldNS })
}

// TestAgentSessionRefusesUnreachable (decision #79): a session whose agent a
// JVM running at its start cannot reach is refused, naming the directory
// and the way out, before anything is loaded.
func TestAgentSessionRefusesUnreachable(t *testing.T) {
	shutOut(t, 42)
	withHome(t, tracerHome{Home: "/home/ops/mesh", user: 1000})
	s := &session{live: map[uint32]uint64{41: 0, 42: 0}}
	err := s.attachAgents(context.Background(), "/home/ops/mesh/lib/iormesh-agent.jar", "/home/ops/mesh/spool/p", nil)
	if !errors.Is(err, javaattach.ErrUnreachable) {
		t.Fatalf("got %v, want the session refused", err)
	}
	for _, want := range []string{"pid 42", "/home/ops (mode 0700)", "set this host's home to /opt/iormesh"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "pid 41") {
		t.Errorf("%q names a JVM that can reach them", err)
	}
}

// TestLateJVMUnreachable: a JVM that appears later is not loaded, and its
// line says why.
func TestLateJVMUnreachable(t *testing.T) {
	shutOut(t, 42)
	_, err := newAgentStages("/h/lib/a.jar").target(42, "/h/spool/p")
	if line := loadRefusal(42, err); !strings.Contains(line, "no Java attribution for pid 42") ||
		!strings.Contains(line, "/home/ops (mode 0700)") {
		t.Errorf("line %q", line)
	}
	if target, err := newAgentStages("/h/lib/a.jar").target(41, "/h/spool/p"); err != nil || target.jar != "/h/lib/a.jar" {
		t.Errorf("a JVM that can reach them: %+v, %v", target, err)
	}
}

// TestReachHintDefaultHome: the default home has no better one to offer.
func TestReachHintDefaultHome(t *testing.T) {
	withHome(t, tracerHome{Home: hostlayout.Default, user: -1})
	if got := reachHint(javaattach.ErrUnreachable).Error(); !strings.Contains(got, "-agent and a -spool") {
		t.Errorf("hint %q", got)
	}
}
