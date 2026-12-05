package integrationtests

// Following's default end to end (decision #45, task xq4): a run that
// names no -follow-local follows on a host and not inside a container.
// Every process but the tracer lives in the mesh rig's namespaces, as in
// all following tests (localfollow_test.go), so a session that follows by
// default can never reach a process of the machine.

import (
	"os"
	"strings"
	"testing"
)

// containerSigns are the environment variables by which a run knows it
// is inside a container; the marker files (/.dockerenv,
// /run/.containerenv) are left to the unit tests, as creating them would
// change the machine.
var containerSigns = map[string]string{"kubernetes": "KUBERNETES_SERVICE_HOST", "container": "container"}

// defaultFollowRig is newFollowRig for a run with following's default:
// the harness adds no -follow-local=false, and the tracer's environment
// clears every variable that turns the default off, then adds env.
func defaultFollowRig(t *testing.T, args []string, env ...string) *followRig {
	t.Helper()
	f := newFollowRig(t, args...)
	f.h.FollowDefault = true
	f.h.TracerEnv = append([]string{"KUBERNETES_SERVICE_HOST=", "container=", "IORMESH_FOLLOW_LOCAL=",
		"POD_NAME=", "POD_NAMESPACE=", "POD_UID="}, env...)
	return f
}

// TestFollowLocalDefault: with no -follow-local a run on the host
// follows, in both directions, and its start line says how to turn that
// off. Inside a container it follows nothing and names the sign it saw,
// and only -follow-local makes it follow there.
func TestFollowLocalDefault(t *testing.T) {
	t.Run("host", followsOnHost)
	for name, sign := range containerSigns {
		t.Run(name, func(t *testing.T) { notFollowedInContainer(t, sign) })
		t.Run(name+" with -follow-local", func(t *testing.T) { followedInContainer(t, sign) })
	}
}

// followsOnHost is TestFollowLocalDefault's host case. A gate run inside a
// toolbox or distrobox has a marker file the tracer sees, so it would not
// follow there: that machine is no host, and the case is skipped (the gate
// then fails on the skip, naming why).
func followsOnHost(t *testing.T) {
	for _, m := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Lstat(m); err == nil {
			t.Skipf("this machine has %s: it is a container, not a host", m)
		}
	}
	f := defaultFollowRig(t, nil)
	a, b, c := f.local(), f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	a.do("listen 127.0.0.1:7002")
	f.trace(a)
	out := a.do("open 127.0.0.1:" + followPort)
	in := c.do("open 127.0.0.1:7002")
	f.followed(b, c)
	a.do("echo")
	c.do("echo")
	a.exit()
	run := f.end(a, b, c)
	assertFused(t, run, out, true, a, b)
	assertFused(t, run, in, true, a, c)
	if !strings.Contains(run.Logged, "following local peers (-follow-local=false turns it off)") {
		t.Errorf("the start line does not say it follows, and how to turn it off:\n%s", run.Logged)
	}
}

// notFollowedInContainer: with sign set the run follows nothing and its
// start line names the sign.
func notFollowedInContainer(t *testing.T, sign string) {
	f := defaultFollowRig(t, nil, sign+"=x")
	a, b := f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	f.trace(a)
	addr := a.do("open 127.0.0.1:" + followPort)
	f.notFollowed(b)
	a.do("echo")
	a.exit()
	run := f.end(a)
	assertFused(t, run, addr, false, a, b)
	want := "not following local peers: inside a container (" + sign + " is set)"
	if !strings.Contains(run.Logged, want) {
		t.Errorf("the start line does not say %q:\n%s", want, run.Logged)
	}
}

// followedInContainer: with sign set, an explicit -follow-local follows.
func followedInContainer(t *testing.T, sign string) {
	f := defaultFollowRig(t, []string{"-follow-local"}, sign+"=x")
	a, b := f.local(), f.local()
	b.do("listen 127.0.0.1:" + followPort)
	f.trace(a)
	addr := a.do("open 127.0.0.1:" + followPort)
	f.followed(b)
	a.do("echo")
	a.exit()
	run := f.end(a, b)
	assertFused(t, run, addr, true, a, b)
}
