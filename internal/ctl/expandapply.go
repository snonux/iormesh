package ctl

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"git.buetow.org/iormesh/internal/expand"
	"git.buetow.org/iormesh/internal/federate"
)

// `iormeshctl expand -apply` (docs/milestones.md M6 "Apply", "Rounds"): one
// expansion round. The plan expand prints is acted on, in this order:
//
//  1. expand.Enroll adds the candidates to the registry in memory — one
//     host per address, written as that address, one project tracing
//     whatever listens on the peer's port, its hop recorded, with the
//     family flags of the project that revealed it and no other flag
//     (decision #74: a network-only mesh stays network only) — after
//     checking each against the allowlist and limits once more. Peers the
//     plan skipped (outside the allowlist, past -hops or max_nodes,
//     enrolled already, the controller's own traffic) are never touched.
//  2. The pinned key and the deploy record are read, so a controller
//     that cannot deploy fails before the registry changes.
//  3. The registry is saved: deploy reaches only registered hosts
//     (principle #3), and expansion is no exception — the file is the
//     record of what the operator's key was pointed at.
//  4. Per new host, over the same Transport: its /etc/machine-id (the
//     host_id its tracer would stamp) is read unprivileged; a machine the
//     store already holds traces of, reached at another address, is
//     unregistered again and nothing is deployed (the id is known from
//     then on, so one new machine at two addresses gets one tracer). An
//     unknown ssh host key fails here with a known_hosts hint: no trust
//     on first use, expansion included. Otherwise deploy's own
//     steps run unchanged (deploy.go): preflight, verify, stage, upgrade
//     and start through sudo — no new sudo path.
//
// A round is one invocation. The next comes after traffic flowed and a
// refresh: the new hosts' traces then reveal the next ring, the hops
// recorded in the registry keep counting from the hosts enrolled by hand,
// and the visited set (registered literals, addresses traced hosts own)
// is what makes a cycle end — a round that finds nothing new enrolls
// nothing, which is how expansion terminates.

// applyExpansion enrolls and deploys x's candidates.
func applyExpansion(ctx context.Context, e env, f expandFlags, x expansion) error {
	enrolled, skipped, err := expand.Enroll(&x.reg, x.proposal, x.allow)
	if err != nil {
		return err
	}
	// Every field printed below goes through safe. Evidence is
	// trace-derived text; the address (a netip.Addr), the reason (a
	// constant), the enrolled host (that address) and the project (a
	// validated registry name) cannot carry a control byte today, and are
	// quoted all the same so no later change lets one reach the terminal.
	for _, s := range skipped {
		_, _ = fmt.Fprintf(e.stdout, "not enrolled %s:%d: %s: %s\n", safe(s.Addr.String()), s.Port,
			safe(s.Reason), safe(s.Evidence))
	}
	if len(enrolled) == 0 {
		_, err := fmt.Fprintln(e.stdout, safe(nothingToEnroll(x.proposal)))
		return err
	}
	d, recPath, err := newDeployer(e, f.dist, f.key, false)
	if err != nil {
		return fmt.Errorf("%w; nothing enrolled", err)
	}
	if err := x.reg.Save(x.regPath); err != nil {
		return err
	}
	servers := make([]federate.Server, len(enrolled))
	for i, n := range enrolled {
		servers[i] = n.Server
		p := n.Server.Projects[0]
		_, _ = fmt.Fprintf(e.stdout, "enrolled %s hop %d project %s listen-port %d%s (%s)\n", safe(n.Server.Host),
			n.Server.Hop, safe(p.Name), p.Target.ListenPort, safe(inheritedText(p.Flags)), safe(x.regPath))
	}
	a := &applier{known: maps.Clone(x.hostIDs)}
	deployErr := d.all(ctx, servers, recPath, a.host)
	if err := a.unregisterDuplicates(&x.reg, x.regPath); err != nil {
		return errors.Join(deployErr, err)
	}
	if len(a.failed) > 0 {
		// Only hosts still registered: a duplicate was removed again.
		return fmt.Errorf("%w (%s stay registered: iormeshctl deploy HOST retries, "+
			"iormeshctl rm HOST removes)", deployErr, strings.Join(a.failed, " "))
	}
	return deployErr
}

// inheritedText names, on an enrolled line, the family flags the new entry
// inherited from its revealing project (decision #74); "" for none, so
// the line reads as it always did. The caller quotes it (safe).
func inheritedText(flags []string) string {
	if len(flags) == 0 {
		return ""
	}
	return " flags " + strings.Join(flags, " ")
}

// applier deploys to newly enrolled hosts, refusing a machine the store
// already traces.
type applier struct {
	// mu guards the fields below: the hosts are deployed to at once.
	mu sync.Mutex
	// known maps host_ids the store holds to their directories.
	known map[string]string
	// dups are the enrolled hosts found to be known machines.
	dups []string
	// failed are the enrolled hosts whose deploy failed otherwise: they
	// stay registered.
	failed []string
}

// host runs check, then deploy's steps on srv, and records why a host
// failed: a duplicate is unregistered again, any other failure stays
// registered for a retry.
func (a *applier) host(ctx context.Context, d deployer, srv federate.Server) error {
	err := a.check(ctx, d.e, srv)
	if err == nil {
		err = d.host(ctx, srv)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case err == nil, slices.Contains(a.dups, srv.Host):
	case isHostKeyFailure(err):
		a.failed = append(a.failed, srv.Host)
		err = fmt.Errorf("%w (an enrolled host's ssh host key must already be in known_hosts — "+
			"iormeshctl never trusts on first use: ssh-keyscan %s, verify the fingerprint out of "+
			"band, add it, then iormeshctl deploy %s)", err, srv.Host, srv.Host)
	default:
		a.failed = append(a.failed, srv.Host)
	}
	return err
}

// isHostKeyFailure reports ssh refusing the server's host key: unknown
// (StrictHostKeyChecking=yes under BatchMode) or changed.
func isHostKeyFailure(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "Host key verification failed") ||
		strings.Contains(msg, "REMOTE HOST IDENTIFICATION HAS CHANGED")
}

// check reads srv's machine identity. Reading /etc/machine-id needs no
// privilege and changes nothing on the host; it is the expand.Plan
// residual (a host registered by name whose other address a trace
// reached) caught before a second tracer lands on one machine. The id is
// known from then on, so one new machine reached at two addresses in one
// round is deployed to once. A clone of a known machine (decision #77)
// is refused the same way (knownMachine): the hostname would tell it
// apart, but expansion leaves identities to deploy.
func (a *applier) check(ctx context.Context, e env, srv federate.Server) error {
	t, err := e.transport(srv.Host)
	if err != nil {
		return err
	}
	out, err := t.Run(ctx, "cat", "/etc/machine-id")
	if err != nil {
		return fmt.Errorf("machine id: %w", err)
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return errors.New("machine id: /etc/machine-id is empty, nothing deployed")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if dir, ok := a.knownMachine(id); ok {
		a.dups = append(a.dups, srv.Host)
		return fmt.Errorf("same machine as %s, or a clone of it (machine-id %s): unregistered again, "+
			"nothing deployed; a clone with a hostname of its own is added by name and deployed "+
			"(decision #77)", dir, id)
	}
	if a.known == nil {
		a.known = map[string]string{}
	}
	a.known[id] = srv.Host
	return nil
}

// knownMachine is the directory of a traced host whose host_id is the
// machine-id id, or a clone's host_id derived from it (the id and a dash,
// decision #77). Expansion never assigns an identity: a candidate sharing
// a known machine-id is the same machine or a clone, and either way is
// not deployed by an expansion round.
func (a *applier) knownMachine(id string) (string, bool) {
	if dir, ok := a.known[id]; ok {
		return dir, true
	}
	// In id order, so the message names the same clone every time.
	for _, hostID := range slices.Sorted(maps.Keys(a.known)) {
		if strings.HasPrefix(hostID, id+"-") {
			return a.known[hostID], true
		}
	}
	return "", false
}

// unregisterDuplicates removes the hosts host found to be known machines
// from the registry and saves it.
func (a *applier) unregisterDuplicates(reg *federate.Registry, path string) error {
	if len(a.dups) == 0 {
		return nil
	}
	for _, h := range a.dups {
		if err := reg.Remove(h, ""); err != nil {
			return err
		}
	}
	return reg.Save(path)
}

// nothingToEnroll is -apply's last line when no host was enrolled. A
// peer held back because its revealing hosts trace different families
// (decision #74) is not a complete mesh: the line says so and points at
// the plan above, which names the hosts' flags and the add command.
func nothingToEnroll(p expand.Proposal) string {
	n := 0
	for _, s := range p.Skipped {
		if s.Reason == expand.ReasonFamilyConflict {
			n++
		}
	}
	if n == 0 {
		return "expand: nothing to enroll; the mesh is complete within the limits"
	}
	return fmt.Sprintf("expand: nothing to enroll; %d peer(s) held back as family_conflict, see the plan above", n)
}
