package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/hostid"
	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/schema"
)

// fqdnTimeout bounds the canonical-name lookup: a host with a broken
// resolver must not delay the trace start by the resolver's own timeout.
const fqdnTimeout = time.Second

// machineIDPath is where a host's id is read; a variable so a test can
// point it elsewhere.
var machineIDPath = "/etc/machine-id"

// hostname is the kernel's hostname (os.Hostname reads
// /proc/sys/kernel/hostname, which the controller reads too, decision
// #77); a variable so a test can name another.
var hostname = os.Hostname

// describeHost is the host identity every event carries (host_id) and
// the session header's host description. It runs before the trace
// directory is touched, so a host it cannot describe leaves an old trace
// intact, like a tracer that cannot attach.
//
// In a pod (the downward-API variables set, k8s.PodFromEnv) the host is
// the pod (docs/milestones.md M7, task 7f4): host_id is "pod-<uid>" and the
// FQDN <name>.<namespace>.<uid[:8]>, and neither /etc/machine-id nor the
// resolver is consulted — even when the image carries a machine-id,
// which would be the image's, not the node's or the pod's. A partial or
// malformed pod environment is an error, never a fallback to the
// machine-id, and so is a -host-id (assigned), which is a cloned host's.
// Outside a pod: /etc/machine-id, or assigned when set and the host's own
// (hostIdentity), and the canonical hostname.
func describeHost(ctx context.Context, getenv func(string) string, assigned string) (string, schema.Session,
	error) {
	pod, inPod, err := k8s.PodFromEnv(getenv)
	if err != nil {
		return "", schema.Session{}, err
	}
	if inPod && assigned != "" {
		return "", schema.Session{}, errHostIDInPod
	}
	s, err := kernelSession()
	if err != nil {
		return "", schema.Session{}, err
	}
	var hostID string
	if inPod {
		hostID, s.FQDN = pod.HostID(), pod.FQDN()
	} else {
		var host string
		if hostID, host, err = hostIdentity(assigned); err != nil {
			return "", schema.Session{}, err
		}
		s.FQDN = canonicalName(ctx, host)
	}
	if s.FQDN == "" {
		return "", schema.Session{}, fmt.Errorf("host description incomplete: %+v", s)
	}
	return hostID, s, nil
}

// errHostIDInPod refuses -host-id in a pod: its host_id is "pod-<uid>",
// which no controller compares or assigns (decision #77).
var errHostIDInPod = fmt.Errorf("%w: -host-id is a cloned host's identity (decision #77); "+
	"in a pod the host_id is pod-<uid>", errUsage)

// hostIdentity is the host_id a run outside a pod stamps, and the kernel
// hostname: the machine-id, or assigned when set. assigned is the
// controller's choice for a cloned host (decision #77), and is accepted
// only when it is what this host's own machine-id and hostname derive
// (hostid.Check): through the sudoers rule nobody can stamp another
// machine's identity, and a host renamed since its id was recorded
// fails here instead of changing identity behind the build's pins.
func hostIdentity(assigned string) (id, host string, err error) {
	if id, err = machineID(); err != nil {
		return "", "", err
	}
	if host, err = hostname(); err != nil {
		return "", "", fmt.Errorf("hostname: %w", err)
	}
	if assigned == "" {
		return id, host, nil
	}
	if err := hostid.Check(assigned, id, host); err != nil {
		return "", "", fmt.Errorf("%w: %w", errUsage, err)
	}
	return assigned, host, nil
}

// machineID is a host's id outside a pod (/etc/machine-id).
func machineID() (string, error) {
	b, err := os.ReadFile(machineIDPath)
	if err != nil {
		return "", fmt.Errorf("host id: %w", err)
	}
	id := strings.TrimSpace(string(b))
	if id == "" {
		return "", fmt.Errorf("host id: %s is empty", machineIDPath)
	}
	return id, nil
}

// kernelSession is the part of the session header the kernel answers, in
// a pod as on a host: the boot id (shared by every pod of a node, so it
// groups pods by node), the kernel release and the architecture.
func kernelSession() (schema.Session, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return schema.Session{}, fmt.Errorf("boot id: %w", err)
	}
	var uts unix.Utsname
	if err := unix.Uname(&uts); err != nil {
		return schema.Session{}, fmt.Errorf("uname: %w", err)
	}
	s := schema.Session{
		BootID: strings.TrimSpace(string(b)),
		Kernel: unix.ByteSliceToString(uts.Release[:]),
		Arch:   unix.ByteSliceToString(uts.Machine[:]),
	}
	if s.BootID == "" || s.Kernel == "" || s.Arch == "" {
		return schema.Session{}, errors.New("host description incomplete: no boot id, kernel or arch")
	}
	return s, nil
}

// canonicalName is host's canonical name (what `hostname -f` prints), or
// host itself when the resolver knows no dotted name for it: the header
// must name the host either way, and a short name is still a name.
func canonicalName(ctx context.Context, host string) string {
	if strings.Contains(host, ".") {
		return host
	}
	ctx, cancel := context.WithTimeout(ctx, fqdnTimeout)
	defer cancel()
	cname, err := net.DefaultResolver.LookupCNAME(ctx, host)
	cname = strings.TrimSuffix(cname, ".")
	if err != nil || !strings.Contains(cname, ".") {
		return host
	}
	return cname
}
