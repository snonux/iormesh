package ctl

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"git.buetow.org/iormesh/internal/federate"
)

// deploy and ensure identify the registered hosts before they start a
// tracer (decisions #73 and #77, tasks kv4 and 7y4). A tracer stamps
// /etc/machine-id as its host_id, and the build ties each host_id to one
// store directory (federate.vetHosts): two registered hosts answering one
// id used to get their segments rejected, which an operator learned only
// after tracing and collecting (task hv4). So every registered host's
// machine-id and kernel hostname are read, and per host the command
// works on:
//
//   - a machine-id of its own: nothing changes, host_id stays the
//     machine-id, no flag, nothing recorded;
//   - a machine-id shared under a hostname of its own (machines cloned
//     from one image): the host_id internal/hostid derives from the two,
//     recorded in the host's registry entry (federate.Server.HostID) and
//     passed to its starts as -host-id, which the tracer checks against
//     the machine itself; a recorded id is passed whenever the host is
//     started, its clone still registered or not;
//   - one machine-id and one hostname under two registry names (one
//     machine under two names), a recorded id the host's facts no longer
//     give (renamed, reinstalled, its id regenerated), or clones whose
//     shared id derives nothing: refused — deploy the whole command,
//     ensure only these hosts' restarts (ensurer.all).
//
// Scope, the build's: every SSH host of the registry, whatever its
// projects, because a build takes the store's projects together and its
// pins (hosts.json) hold an id to one directory across them. Only a host
// the command works on is identified: the segments of a host with an id
// of its own build whatever two other hosts share. Pod entries are not
// compared and not read: an in-pod tracer's host_id is "pod-<uid>" from
// the API, never a machine-id (k8s.PodHostID). A shared FQDN, which the
// build rejects too, is not looked for: the tracer resolves its own
// name, and asking for it would be a remote command of its own.

// identityRead is the one unprivileged command a host is identified by:
// its machine-id, what the tracer reads its host_id from outside a pod,
// and its kernel hostname (the tracer's os.Hostname), one line each.
var identityRead = []string{"cat", "/etc/machine-id", "/proc/sys/kernel/hostname"}

// machineIDTimeout bounds one host's identity read: a `cat` of two small
// local files answers in the time a connection takes, and ssh's own
// ConnectTimeout already ends an unreachable host sooner.
const machineIDTimeout = 30 * time.Second

// hostFacts is what one registered host answered.
type hostFacts struct{ machineID, hostname string }

// identities is how the hosts a command works on are to be started.
type identities struct {
	// ids maps a host to the -host-id its sessions start with; a host
	// absent stamps its machine-id.
	ids map[string]string
	// assigned are the hosts whose id is new, to record, in registry
	// order.
	assigned []string
	// refused are the hosts without an identity of their own: deploy
	// refuses, ensure only collects them.
	refused []string
	// problems counts the lines printed about them.
	problems int
}

// hostIdentities reads the identity of every registered host and works
// out, for each host in targets, how it is started (identities), after
// one stderr line per problem and per assigned id. What follows is the
// caller's: deploy refuses on any refused host, ensure only skips their
// restarts; both record the assigned ids (recordHostIDs). A cancelled
// ctx ends the reads.
func (e env) hostIdentities(ctx context.Context, r federate.Registry, targets []string) (identities, error) {
	out := identities{ids: map[string]string{}}
	if len(targets) == 0 {
		return out, nil
	}
	facts, order, err := e.readFacts(ctx, r, targets)
	if err != nil {
		return out, err
	}
	reported := map[string]bool{}
	for _, srv := range r.Servers {
		if slices.Contains(targets, srv.Host) {
			e.identify(&out, srv, facts, order, reported)
		}
	}
	return out, nil
}

// readFacts reads the facts of every registered host, in registry order.
// With a single registered host there is nothing to compare, and nothing
// is read unless a target has a recorded id to check. A host whose facts
// cannot be read (unreachable, a file missing or empty) is left out of
// the comparison: it is no reason to refuse the others, and when the
// command works on it, it fails there on its own path.
func (e env) readFacts(ctx context.Context, r federate.Registry, targets []string) (map[string]hostFacts,
	[]string, error) {
	recorded := slices.ContainsFunc(r.Servers, func(s federate.Server) bool {
		return s.HostID != "" && slices.Contains(targets, s.Host)
	})
	if len(r.Servers) < 2 && !recorded {
		return nil, nil, nil
	}
	read, errs := make([]hostFacts, len(r.Servers)), make([]error, len(r.Servers))
	e.eachHost(len(r.Servers), func(i int, e env) { read[i], errs[i] = e.hostFacts(ctx, r.Servers[i].Host) })
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	facts := map[string]hostFacts{}
	var order []string
	for i, srv := range r.Servers {
		if err := errs[i]; err != nil {
			// A target reports its own failure in a moment; saying it
			// twice would only bury that.
			if !slices.Contains(targets, srv.Host) {
				_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s: machine-id and hostname not read, not compared: %s\n",
					safe(srv.Host), errText(err))
			}
			continue
		}
		facts[srv.Host] = read[i]
		order = append(order, srv.Host)
	}
	return facts, order, nil
}

// hostFacts reads host's machine-id and hostname, each trimmed as the
// tracer trims them: one unprivileged read, no sudo and nothing changed
// on the host. It runs under machineIDTimeout, not only the host's
// hour-long deadline (onHost): every read ends before
// any target is handled, and they go to hosts the command does not name
// too, so a host that hangs on a live connection must not hold up the
// healthy ones' deploy or a timer's ensure. Such a host is then left out
// of the comparison like an unreachable one. An empty machine-id file
// prints no line, so anything but two non-empty lines is an error.
func (e env) hostFacts(ctx context.Context, host string) (hostFacts, error) {
	var f hostFacts
	err := e.onHost(ctx, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, machineIDTimeout)
		defer cancel()
		t, err := e.transport(host)
		if err != nil {
			return err
		}
		out, err := t.Run(ctx, identityRead...)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) != 2 || strings.TrimSpace(lines[0]) == "" || strings.TrimSpace(lines[1]) == "" {
			return fmt.Errorf("want /etc/machine-id and the hostname, one line each, got %d lines", len(lines))
		}
		f = hostFacts{machineID: strings.TrimSpace(lines[0]), hostname: strings.TrimSpace(lines[1])}
		return nil
	})
	return f, err
}

// errIdentity is the error closing a run that found hosts without an
// identity of their own: why it matters and done — what the command did
// about it, deploy's refusal or ensure's skipped restarts. The lines
// above carry each host's fix.
func errIdentity(problems int, done string) error {
	return fmt.Errorf("registered hosts have no host identity of their own (%d listed above) and iormeshctl "+
		"build would reject their segments; %s (docs/troubleshooting.md, \"Deploy and sudo\")",
		problems, done)
}

// recordHostIDs records the ids hostIdentities assigned in the registry
// at path, before anything is started: the identity then stays the
// host's, whatever later becomes of its clone. Nothing assigned leaves
// the file as it is.
func (e env) recordHostIDs(path string, ids identities) error {
	if len(ids.assigned) == 0 {
		return nil
	}
	return editRegistry(path, e, func(r *federate.Registry) error {
		for _, h := range ids.assigned {
			if err := r.SetHostID(h, ids.ids[h]); err != nil {
				return err
			}
		}
		return nil
	}, fmt.Sprintf("recorded the host_id of %s (decision #77)", strings.Join(ids.assigned, " ")))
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
