// Package hostid derives the host identity a cloned host's tracer stamps
// (decision #77, task 7y4). A host's host_id is its /etc/machine-id,
// unless another registered host shares that id with a hostname of its
// own: machines cloned from one image. Each such clone then gets the id
// Derive gives, which the controller records in the host's registry entry
// and passes to the tracer as -host-id, and which the tracer accepts only
// when it derives the very same id from its own machine-id and hostname
// (Check). One package, so the controller (internal/ctl) and the tracer
// (internal/cli) spell the format once.
package hostid

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// hashHex is how many hex digits of the SHA-256 the id carries: 64 bits,
// far past what two clones of one image could collide on.
const hashHex = 16

var (
	// machineIDForm is machine-id(5)'s format: 32 lowercase hex digits.
	// Only such an id is derived from: it then holds nothing a node id
	// splits on, whatever a host answered.
	machineIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)
	// derivedForm is Derive's output: the machine-id, a dash and the hash
	// digits — no ':', '/' or '@' (schema.ProcessNodeID, FileNodeID) and
	// never the "pod-" of an in-pod tracer's id (k8sname.PodHostPrefix).
	derivedForm = regexp.MustCompile(`^[0-9a-f]{32}-[0-9a-f]{16}$`)
)

// maxHostname is the kernel's HOST_NAME_MAX: a longer name is no
// hostname /proc/sys/kernel/hostname can hold.
const maxHostname = 64

// Derive is the host_id of a clone whose machine-id is machineID and
// whose kernel hostname is hostname: the machine-id, a dash, and the
// first hashHex hex digits of SHA-256 over the machine-id, a newline and
// the hostname. Deterministic, so a lost registry record derives the
// same id again. A machine-id not of machine-id(5)'s form, or an empty,
// over-long or control-character hostname, derives nothing.
func Derive(machineID, hostname string) (string, error) {
	if !machineIDForm.MatchString(machineID) {
		return "", fmt.Errorf("machine-id %q is not 32 lowercase hex digits (machine-id(5)), "+
			"no host_id is derived from it", machineID)
	}
	if hostname == "" || len(hostname) > maxHostname || strings.IndexFunc(hostname, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("hostname %q: want 1 to %d characters, no control character", hostname,
			maxHostname)
	}
	sum := sha256.Sum256([]byte(machineID + "\n" + hostname))
	return machineID + "-" + hex.EncodeToString(sum[:])[:hashHex], nil
}

// Valid reports whether id has Derive's form. It says nothing about
// whose id it is: Check does.
func Valid(id string) bool { return derivedForm.MatchString(id) }

// Check is the tracer's acceptance of -host-id id on a host whose
// machine-id and hostname are given: id must have Derive's form and be
// what Derive gives for them. So the flag only chooses between the two
// identities the machine itself determines (its machine-id, or this),
// never another machine's.
func Check(id, machineID, hostname string) error {
	if !Valid(id) {
		return fmt.Errorf("-host-id %q: want <machine-id>-<%d hex digits> (decision #77)", id, hashHex)
	}
	want, err := Derive(machineID, hostname)
	if err != nil {
		return fmt.Errorf("-host-id %s: %w", id, err)
	}
	if id != want {
		return fmt.Errorf("-host-id %s is not this host's: its machine-id %s and hostname %q give %s "+
			"(renamed, reinstalled or its machine-id regenerated? docs/troubleshooting.md)",
			id, machineID, hostname, want)
	}
	return nil
}
