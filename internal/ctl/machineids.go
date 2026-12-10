package ctl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"git.buetow.org/iormesh/internal/federate"
)

// deploy and ensure compare the registered hosts' machine-ids before
// they start a tracer; deploy then refuses the whole command, ensure
// only the restarts on the hosts concerned (decision #73, task kv4). A
// tracer stamps /etc/machine-id as its host_id, and the build ties each host_id to one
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
// command works on counts, since the segments of a host with an id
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

// distinctMachineIDs is deploy's use of the comparison: it fails, with
// nothing started, when a host in targets shares its machine-id with
// another registered host (sharedMachineIDs printed the groups).
func (e env) distinctMachineIDs(ctx context.Context, r federate.Registry, targets []string) error {
	_, groups, err := e.sharedMachineIDs(ctx, r, targets)
	if err != nil || groups == 0 {
		return err
	}
	return sharedIDError(groups, "nothing started, registry unchanged")
}

// sharedMachineIDs reads the machine-id of every registered host and
// returns the hosts in targets that share theirs with another one, and
// in how many groups, after one stderr line per group. What follows is
// the caller's: deploy refuses the whole command, ensure only these
// hosts' restarts (ensurer.all). With a single registered host there is
// nothing to compare and nothing is read. A host whose id cannot be read
// (unreachable, no file, an empty one) is left out of the comparison: it
// is no reason to refuse the others, and when the command works on it,
// it fails there on its own path. A cancelled ctx ends the reads.
// machineIDTimeout bounds one host's machine-id read: a `cat` of a small
// local file answers in the time a connection takes, and ssh's own
// ConnectTimeout already ends an unreachable host sooner.
const machineIDTimeout = 30 * time.Second

func (e env) sharedMachineIDs(ctx context.Context, r federate.Registry, targets []string) ([]string, int, error) {
	if len(targets) == 0 || len(r.Servers) < 2 {
		return nil, 0, nil
	}
	hostsOf := map[string][]string{}
	var ids []string // in registry order, so the lines are stable
	for _, srv := range r.Servers {
		id, err := e.machineID(ctx, srv.Host)
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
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
	shared, groups := e.listShared(ids, hostsOf, targets)
	return shared, groups, nil
}

// machineID is host's /etc/machine-id, trimmed as the tracer trims it:
// the one unprivileged read expand -apply makes too (applier.check), no
// sudo and nothing changed on the host. It runs under machineIDTimeout,
// not only the host's hour-long deadline (onHost): the reads come one
// after another before any target is handled, and they go to hosts the
// command does not name too, so a host that hangs on a live connection
// must not hold up the healthy ones' deploy or a timer's ensure. Such a
// host is then left out of the comparison like an unreachable one.
func (e env) machineID(ctx context.Context, host string) (string, error) {
	var id string
	err := e.onHost(ctx, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, machineIDTimeout)
		defer cancel()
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

// listShared prints one line per id that several hosts answered, one of
// targets among them, and returns the targets in such a group and the
// number of groups. The id is whatever a host answered, so it is printed
// through safe like every remote text.
func (e env) listShared(ids []string, hostsOf map[string][]string, targets []string) ([]string, int) {
	var shared []string
	groups := 0
	for _, id := range ids {
		hosts := hostsOf[id]
		among := slices.DeleteFunc(slices.Clone(hosts), func(h string) bool { return !slices.Contains(targets, h) })
		if len(hosts) < 2 || len(among) == 0 {
			continue
		}
		groups++
		shared = append(shared, among...)
		_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s share machine-id %s: %s\n",
			safe(strings.Join(hosts, " and ")), safe(id), safe(sharedIDCauses))
	}
	return shared, groups
}

// sharedIDError is the error closing a run that found groups of hosts
// sharing a machine-id: why it matters, both fixes, and done — what the
// command did about it, deploy's refusal or ensure's skipped restarts.
func sharedIDError(groups int, done string) error {
	return fmt.Errorf("registered hosts share a machine-id (%d listed above) and iormeshctl build would "+
		"reject their segments: give each machine its own (on el9: sudo rm %s && sudo "+
		"systemd-machine-id-setup, then reboot), or iormeshctl rm the second name of one machine; "+
		"%s (docs/troubleshooting.md, \"Damaged segments\")", groups, machineIDFile, done)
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
