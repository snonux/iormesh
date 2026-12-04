package ctl

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/project"
)

// cutFlag splits a "-key=value" or "--key" argument; key is "" for an
// argument that is not a flag.
func cutFlag(f string) (key, val string, hasVal bool) {
	if !strings.HasPrefix(f, "-") {
		return "", "", false
	}
	return strings.Cut(strings.TrimLeft(f, "-"), "=")
}

// podEntryCollect collects the entry's projects from every pod it is
// now. No running pod (a pod: entry's pod gone or pending, a selector
// matching none) is a failure, never "nothing to collect": the pod's
// emptyDir went with it. Pods are independent: one that fails does not
// keep the others from being collected.
func (c collector) podEntryCollect(ctx context.Context, pe podEntry, projects []string) error {
	pods, err := pe.pods(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, st := range pods {
		if err := c.pod(ctx, pe, st, projects); err != nil {
			errs = append(errs, fmt.Errorf("pod %s: %w", st.Name, err))
		}
	}
	return errors.Join(errs...)
}

// pod collects projects from one pod into <store>/<project>/pod-<uid>,
// after pinning that directory to the pod's host identity and recording
// the pod's container map in it (task jk4). A pod without
// a tracer container — the API server says so — has nothing to collect;
// one whose tracer container is stopped cannot be entered, which is said
// plainly rather than as kubectl's exec failure (review B1: deploy runs
// the session with -linger, and a sidecar at its byte cap waits for this
// collect to drain it rather than exiting (task ki4), so only a crash,
// an OOM kill, the app container's restart taking a debug tracer with
// it, or a session from before -linger stops it); one whose exec fails
// is an error. The exec names st.Container, the newest debug tracer
// (task ah4): the trace emptyDir is the pod's, so its `iormesh ready`
// also serves what ended predecessors published, under the same
// pod-<uid> host.
func (c collector) pod(ctx context.Context, pe podEntry, st k8s.PodState, projects []string) error {
	label := pe.label(st.Name)
	if !st.Tracer {
		_, err := fmt.Fprintf(c.e.stdout, "%s: no %q tracer container, nothing to collect\n", safe(label),
			k8s.TracerContainer)
		return err
	}
	if st.Stopped != "" {
		return stranded(pe, st)
	}
	dir := k8s.PodHostID(st.UID)
	if err := c.pin(dir, pe.podIdentity(st)); err != nil {
		return err
	}
	t, err := pe.transport(st.Name, st.Container)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range projects {
		// The map first: this status names the containers of the
		// segments about to arrive. A map that fails to write does not
		// keep them from arriving — the build then shows ids.
		if err := c.containers(p, dir, st.Containers); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p, err))
		}
		remote := path.Join(k8s.TraceRoot, p, readyDir)
		if err := c.fetch(ctx, t, label, dir, p, remote); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p, err))
		}
	}
	return errors.Join(errs...)
}

// containers merges the pod's container map (k8s.PodState.Containers,
// from the API server) into <store>/<name>/<dir>/containers.json (task
// jk4), where build reads it to name each process's container; a pod
// whose status names no container id yet adds nothing.
func (c collector) containers(name, dir string, seen map[string]string) error {
	if len(seen) == 0 {
		return nil
	}
	if !project.Valid(name) || !federate.ValidHost(dir) {
		return fmt.Errorf("unsafe path component %q/%q", name, dir)
	}
	local, err := c.localDir(name, dir)
	if err != nil {
		return err
	}
	return recordContainers(local, seen)
}

// stranded is collect's error for a pod whose tracer container stopped:
// kubectl exec cannot enter it. A sidecar's segments wait for the pod
// to go; in debug mode a deploy starts the next tracer (task ah4),
// whose `iormesh ready` serves the published segments from the shared
// emptyDir, so the message says that — only the unsealed segment is
// lost. At the cap (the stopped one is the pod's last allowed debug
// tracer, k8s.MaxDebugTracers) deploy would refuse, so the message says
// to restart the pod or move it to sidecar mode instead.
func stranded(pe podEntry, st k8s.PodState) error {
	if pe.scope.Mode == k8s.ModeDebug && st.Container == k8s.TracerName(k8s.MaxDebugTracers) {
		return fmt.Errorf("session ended: tracer container %q %s; kubectl exec cannot enter a stopped "+
			"container, and the pod has had %d debug tracers, the most deploy starts: its segments in the "+
			"emptyDir are stranded until the pod goes; restart the pod, or use sidecar mode for a pod whose app "+
			"container restarts", st.Container, st.Stopped, k8s.MaxDebugTracers)
	}
	if pe.scope.Mode == k8s.ModeDebug {
		return fmt.Errorf("session ended: tracer container %q %s; kubectl exec cannot enter a stopped "+
			"container: iormeshctl deploy %s starts a fresh tracer in the pod, and the next collect fetches the "+
			"published segments it left in the emptyDir (its unsealed one is lost)", st.Container, st.Stopped,
			pe.ref)
	}
	return fmt.Errorf("session ended: tracer container %q %s; kubectl exec cannot enter a stopped container, "+
		"so the segments in its emptyDir (how many is unknown) are stranded until the pod goes",
		st.Container, st.Stopped)
}

// pin records dir's host identity in the pins file build holds host
// directories to (hosts.json beside the service database), unless dir
// is pinned already: a pin is never overwritten (pinNewHosts). The
// identity comes from the API server, so a pod cannot pick it.
func (c collector) pin(dir string, id federate.HostIdentity) error {
	path, err := pinsPath(c.e, c.db)
	if err != nil {
		return err
	}
	return pinNewHosts(path, map[string]federate.HostIdentity{dir: id})
}

// pinsPath is the pins file beside the service database db, the default
// database when db is empty: where build reads it.
func pinsPath(e env, db string) (string, error) {
	if db == "" {
		var err error
		if db, err = e.servicedb(); err != nil {
			return "", err
		}
	}
	return filepath.Join(filepath.Dir(db), hostPinsFileName), nil
}
