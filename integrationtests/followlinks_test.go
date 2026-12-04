package integrationtests

// The link types of the following tests (task vq4). The owner asked to
// check following "over its own IP address which may not be loopback ...
// eth0, bond0 and other common network interfaces" (task cq4): an address
// counts as the host's own by its network namespace, never by the
// interface's name or type (decision #45). So beside the rig's eth0 (a
// veth), a VIP and IPv6, the TCP and UDP tests of both directions also
// run on a bond, a VLAN and a bridge, each built inside the rig's client
// namespace with an address of its own.
//
// Creating such a link loads its kernel module if it is not loaded, and
// loading bonding also creates a bond0 in the machine's own namespace. A
// test must never change the machine's network, so a link is built only
// where its module is loaded already, and its cases are otherwise left
// out with a log line naming the module. A host that runs these cases
// loads the modules first (the el9 guests of task vq4 did; on the laptop
// only bridge was loaded).

import (
	"os"
	"path/filepath"
	"testing"
)

// followLink is one link type: its case name, the module that provides
// it, its IPv4 address and, if set, an IPv6 one (the case "NAME ipv6"),
// and how it is built in a namespace, given that address.
type followLink struct {
	name, module, addr, addr6 string
	build                     func(t *testing.T, ns string) string
}

// followLinks are the link types beyond the rig's veth. Their subnets
// are the rig's 10.231.0.0/16 and fd00:231::/32, apart from its own.
var followLinks = []followLink{
	{name: "bond0", module: "bonding", addr: "10.231.40.1", addr6: "fd00:231:40::1", build: buildBond},
	{name: "vlan", module: "8021q", addr: "10.231.41.1", build: buildVLAN},
	{name: "bridge", module: "bridge", addr: "10.231.42.1", build: buildBridge},
}

// moduleDir lists the loaded modules (and those built in that have
// parameters).
const moduleDir = "/sys/module"

// loaded reports whether l's module is loaded: then building l loads
// nothing and changes nothing outside the rig.
func (l followLink) loaded() bool {
	_, err := os.Stat(filepath.Join(moduleDir, l.module))
	return err == nil
}

// withLinks returns hosts plus the addresses of each link whose module is
// loaded; the cases of the others are logged as not run.
func withLinks(t *testing.T, hosts map[string]string) map[string]string {
	t.Helper()
	all := map[string]string{}
	for name, host := range hosts {
		all[name] = host
	}
	for _, l := range followLinks {
		if !l.loaded() {
			t.Logf("link case %s not run: module %s is not loaded, and the test loads none", l.name, l.module)
			continue
		}
		all[l.name] = l.addr
		if l.addr6 != "" {
			all[l.name+" ipv6"] = l.addr6
		}
	}
	return all
}

// buildLinkOf builds in rig's client namespace the link the case name is
// on, if it is a link case, with its addresses.
func buildLinkOf(t *testing.T, rig meshRig, name string) {
	t.Helper()
	for _, l := range followLinks {
		if name != l.name && name != l.name+" ipv6" {
			continue
		}
		dev := l.build(t, rig.client)
		rigCmd(t, "ip", "-n", rig.client, "addr", "add", l.addr+"/24", "dev", dev)
		if l.addr6 != "" {
			rigCmd(t, "ip", "-n", rig.client, "-6", "addr", "add", l.addr6+"/64", "dev", dev, "nodad")
		}
		rigCmd(t, "ip", "-n", rig.client, "link", "set", dev, "up")
	}
}

// buildBond makes bond0, active-backup, with one veth end as its slave
// and the other end up, so the bond has a carrier. Every link is created
// inside ns (ip -n), so no name of the machine's namespace can clash, as
// it did on el9 for links created from outside (task ir4).
func buildBond(t *testing.T, ns string) string {
	t.Helper()
	rigCmd(t, "ip", "-n", ns, "link", "add", "bond0", "type", "bond", "mode", "active-backup")
	slave(t, ns, "bond0", "bslave0", "bpeer0")
	return "bond0"
}

// buildVLAN makes VLAN 40 on the rig's eth0.
func buildVLAN(t *testing.T, ns string) string {
	t.Helper()
	rigCmd(t, "ip", "-n", ns, "link", "add", "link", "eth0", "name", "eth0.40", "type", "vlan", "id", "40")
	return "eth0.40"
}

// buildBridge makes br0 with one veth end as its port.
func buildBridge(t *testing.T, ns string) string {
	t.Helper()
	rigCmd(t, "ip", "-n", ns, "link", "add", "br0", "type", "bridge")
	slave(t, ns, "br0", "bport0", "bpeer1")
	return "br0"
}

// slave makes a veth pair in ns, puts end under master and brings both
// ends up.
func slave(t *testing.T, ns, master, end, peer string) {
	t.Helper()
	rigCmd(t, "ip", "-n", ns, "link", "add", end, "type", "veth", "peer", "name", peer)
	rigCmd(t, "ip", "-n", ns, "link", "set", end, "master", master)
	for _, dev := range []string{end, peer} {
		rigCmd(t, "ip", "-n", ns, "link", "set", dev, "up")
	}
}
