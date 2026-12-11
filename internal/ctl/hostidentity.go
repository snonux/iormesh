package ctl

import (
	"fmt"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostid"
)

// identify works out how srv, a host the command works on, is started
// (decision #77; machineids.go has the rules), into out. facts and order
// are every read host's answers, in registry order; reported holds the
// groups already printed, so a group of two targets is one line.
func (e env) identify(out *identities, srv federate.Server, facts map[string]hostFacts, order []string,
	reported map[string]bool) {
	f, ok := facts[srv.Host]
	if !ok {
		// Not read: compared with nobody. A recorded id is still passed —
		// the tracer checks it against the machine itself.
		if srv.HostID != "" {
			out.ids[srv.Host] = srv.HostID
		}
		return
	}
	shares := hostsWhere(order, facts, func(o hostFacts) bool { return o.machineID == f.machineID })
	same := hostsWhere(order, facts, func(o hostFacts) bool { return o == f })
	switch {
	case len(same) > 1:
		e.refuse(out, srv.Host, reported, "name "+f.machineID+"\n"+f.hostname, fmt.Sprintf(
			"%s are one machine under two names (machine-id %s, hostname %s): iormeshctl rm the second name",
			strings.Join(same, " and "), f.machineID, f.hostname))
	case len(shares) == 1 && srv.HostID == "":
		// A machine-id of its own: host_id stays the machine-id.
	default:
		e.derive(out, srv, f, shares, reported)
	}
}

// derive is identify for a clone, or a host whose id was recorded when it
// was one: the id its facts derive, checked against the recorded one,
// assigned when none is.
func (e env) derive(out *identities, srv federate.Server, f hostFacts, shares []string,
	reported map[string]bool) {
	want, err := hostid.Derive(f.machineID, f.hostname)
	switch {
	case srv.HostID != "" && srv.HostID != want:
		give := want
		if err != nil {
			give = "none: " + err.Error()
		}
		e.refuse(out, srv.Host, reported, "", fmt.Sprintf("%s: its recorded host_id %s is not what its "+
			"machine-id %s and hostname %s give (%s): renamed, reinstalled or its machine-id regenerated; "+
			"restore the hostname, or delete host_id from its registry entry (its old segments: "+
			"docs/troubleshooting.md)", srv.Host, srv.HostID, f.machineID, f.hostname, give))
	case err != nil:
		e.refuse(out, srv.Host, reported, "id "+f.machineID, fmt.Sprintf("%s share machine-id %s under "+
			"hostnames of their own, but it is not machine-id(5)'s 32 lowercase hex digits, so no host_id "+
			"is derived: give each machine its own (on el9: sudo rm /etc/machine-id && sudo "+
			"systemd-machine-id-setup, then reboot)", strings.Join(shares, " and "), f.machineID))
	case srv.HostID == "":
		out.ids[srv.Host] = want
		out.assigned = append(out.assigned, srv.Host)
		others := slices.DeleteFunc(slices.Clone(shares), func(h string) bool { return h == srv.Host })
		_, _ = fmt.Fprintf(e.stdout, "%s: host_id %s assigned: machine-id shared with %s, hostname %s "+
			"(decision #77)\n", safe(srv.Host), safe(want), safe(strings.Join(others, " ")), safe(f.hostname))
	default:
		out.ids[srv.Host] = want
	}
}

// refuse marks host refused and prints line once per group: key names the
// group ("" for a host alone). The line holds what a host answered, so it
// goes through safe like every remote text.
func (e env) refuse(out *identities, host string, reported map[string]bool, key, line string) {
	out.refused = append(out.refused, host)
	if key != "" && reported[key] {
		return
	}
	if key != "" {
		reported[key] = true
	}
	out.problems++
	_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s\n", safe(line))
}

// hostsWhere are the hosts in order whose facts match.
func hostsWhere(order []string, facts map[string]hostFacts, match func(hostFacts) bool) []string {
	var hosts []string
	for _, h := range order {
		if match(facts[h]) {
			hosts = append(hosts, h)
		}
	}
	return hosts
}
