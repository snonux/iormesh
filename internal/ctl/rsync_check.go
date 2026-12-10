package ctl

import "context"

// fetchReady checks the controller's rsync (env.rsync:
// federate.CheckFetchRsync) once, before a command's first fetch from
// targets, so an rsync too old for federate.FetchFlags' --fsync fails
// the command in one line before a host is contacted, a tracer started
// or a session stopped — not once per host with rsync's own
// "unrecognized option" (task jv4).
//
// Only a host is fetched with rsync; a pod entry goes through `kubectl
// exec … iormesh ready` (pods_collect.go). Targets that are all pod
// entries therefore need no rsync, and one without it still collects
// them. With hosts and pod entries mixed, a failed check fails the
// command before either is handled: the operator fixes the rsync and
// runs it again, rather than getting half a collect.
func (e env) fetchReady(ctx context.Context, targets []collectTarget) error {
	if e.rsync == nil {
		return nil
	}
	for _, tg := range targets {
		if tg.pod == nil {
			return e.rsync(ctx)
		}
	}
	return nil
}
