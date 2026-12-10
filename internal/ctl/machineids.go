package ctl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
)

// deploy and ensure compare the registered hosts' machine-ids before
// they start a tracer (decision #73, task kv4). A tracer stamps
// /etc/machine-id as its host_id, and the build ties each host_id to one
// store directory (federate.vetHosts): two registered hosts answering
// one id — machines cloned from one image, or one machine under two
// names — get their segments rejected, which an operator used to learn
// only after tracing and collecting (task hv4). The rule stays as it is;
// this only says so while nothing has been started.
//
// Scope, the build's: every SSH host of the registry, whatever its
// projects, because a build takes the store's projects together and its
// pins (hosts.json) hold an id to one directory across them. The
// refusal is narrower than the read: only a group holding a host the
// command works on refuses it, since the segments of a host with an id
// of its own build whatever two other hosts share. Pod entries are not
// compared and not read: an in-pod tracer's host_id is "pod-<uid>" from
// the API, never a machine-id (k8s.PodHostID). A shared FQDN, which the
// build rejects too, is not looked for: the tracer resolves its own
// name, and asking for it would be a remote command of its own.

// machineIDFile is what the tracer reads its host_id from outside a pod
// (internal/cli hostinfo.go).
const machineIDFile = "/etc/machine-id"

// sharedIDCauses are the two cases one id under two registry names can
// be; the id cannot tell them apart, so both are named, as the build's
// reason does (federate.sharedIDHint).
const sharedIDCauses = "one machine under two names, or machines cloned with one " + machineIDFile

// distinctMachineIDs reads the machine-id of every registered host and
// fails when a host in targets shares its id with another one, after one
// stderr line per such group. With a single registered host there is
// nothing to compare and nothing is read. A host whose id cannot be read
// (unreachable, no file, an empty one) is left out of the comparison: it
// is no reason to refuse the others, and when the command works on it,
// it fails there on its own path. A cancelled ctx ends the reads.
func (e env) distinctMachineIDs(ctx context.Context, r federate.Registry, targets []string) error {
	if len(targets) == 0 || len(r.Servers) < 2 {
		return nil
	}
	hostsOf := map[string][]string{}
	var ids []string // in registry order, so the lines are stable
	for _, srv := range r.Servers {
		id, err := e.machineID(ctx, srv.Host)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			// A target reports its own failure in a moment; saying it
			// twice would only bury that.
			if !slices.Contains(targets, srv.Host) {
				_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s: machine-id not read, not compared: %s\n",
					safe(srv.Host), errText(err))
			}
			continue
		}
		if hostsOf[id] == nil {
			ids = append(ids, id)
		}
		hostsOf[id] = append(hostsOf[id], srv.Host)
	}
	return e.refuseShared(ids, hostsOf, targets)
}

// machineID is host's /etc/machine-id, trimmed as the tracer trims it:
// the one unprivileged read expand -apply makes too (applier.check), no
// sudo and nothing changed on the host. It runs under the host's
// deadline (onHost), so a stalled host is skipped, not waited for.
func (e env) machineID(ctx context.Context, host string) (string, error) {
	var id string
	err := e.onHost(ctx, func(ctx context.Context) error {
		t, err := e.transport(host)
		if err != nil {
			return err
		}
		out, err := t.Run(ctx, "cat", machineIDFile)
		if err != nil {
			return err
		}
		if id = strings.TrimSpace(string(out)); id == "" {
			return errors.New(machineIDFile + " is empty")
		}
		return nil
	})
	return id, err
}

// refuseShared prints one line per id that several hosts answered, one
// of targets among them, and returns the refusal with both fixes; nil
// when there is no such id. The id is whatever a host answered, so it is
// printed through safe like every remote text.
func (e env) refuseShared(ids []string, hostsOf map[string][]string, targets []string) error {
	groups := 0
	for _, id := range ids {
		hosts := hostsOf[id]
		if len(hosts) < 2 || !slices.ContainsFunc(hosts, func(h string) bool { return slices.Contains(targets, h) }) {
			continue
		}
		groups++
		_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s share machine-id %s: %s\n",
			safe(strings.Join(hosts, " and ")), safe(id), safe(sharedIDCauses))
	}
	if groups == 0 {
		return nil
	}
	return fmt.Errorf("registered hosts share a machine-id (%d listed above) and iormeshctl build would "+
		"reject their segments: give each machine its own (on el9: sudo rm %s && sudo "+
		"systemd-machine-id-setup, then reboot), or iormeshctl rm the second name of one machine; "+
		"nothing started, registry unchanged (docs/troubleshooting.md, \"Damaged segments\")",
		groups, machineIDFile)
}

// hostTargets are the SSH hosts among targets: pod entries have no
// machine-id of their own to compare.
func hostTargets(targets []collectTarget) []string {
	var hosts []string
	for _, tg := range targets {
		if tg.pod == nil {
			hosts = append(hosts, tg.host)
		}
	}
	return hosts
}
