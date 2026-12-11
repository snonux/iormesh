package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/hostid"
	"git.buetow.org/iormesh/internal/k8s"
)

// envOf is a getenv over env.
func envOf(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

// fakeMachineID points machineIDPath at a file holding id, or at a path
// that does not exist when id is "".
func fakeMachineID(t *testing.T, id string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "machine-id")
	if id != "" {
		if err := os.WriteFile(p, []byte(id+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	orig := machineIDPath
	machineIDPath = p
	t.Cleanup(func() { machineIDPath = orig })
}

// TestDescribeHostOutsidePod: no pod variable set, the host id is the
// machine-id and every field of the session header comes back non-empty,
// as Validate demands. The resolver may be asked (the build host's name).
func TestDescribeHostOutsidePod(t *testing.T) {
	fakeMachineID(t, "0123456789abcdef0123456789abcdef")
	id, s, err := describeHost(context.Background(), envOf(nil), "")
	if err != nil {
		t.Fatal(err)
	}
	if id != "0123456789abcdef0123456789abcdef" {
		t.Errorf("host id %q, want the machine-id", id)
	}
	if s.BootID == "" || s.FQDN == "" || s.Kernel == "" || s.Arch == "" {
		t.Fatalf("incomplete session %+v", s)
	}
	fakeMachineID(t, "")
	if _, _, err := describeHost(context.Background(), envOf(nil), ""); err == nil {
		t.Error("no machine-id outside a pod: described anyway")
	}
}

// TestDescribeHostInPod: in a pod the host is the pod — host id
// "pod-<uid>", FQDN <name>.<namespace>.<uid[:8]> — with no machine-id
// in the image (the scratch tracer image has none), and a machine-id the
// image does carry is ignored.
func TestDescribeHostInPod(t *testing.T) {
	for _, mid := range []string{"", "feedfacefeedfacefeedfacefeedface"} {
		fakeMachineID(t, mid)
		id, s, err := describeHost(context.Background(), envOf(inPod), "")
		if err != nil {
			t.Fatalf("machine-id %q: %v", mid, err)
		}
		if id != "pod-3b1c9a52-7e0d-4c1f-9a8e-2f6d5b4c3a21" {
			t.Errorf("machine-id %q: host id %q", mid, id)
		}
		if s.FQDN != "checkout-7d9f.prod.3b1c9a52" {
			t.Errorf("machine-id %q: FQDN %q", mid, s.FQDN)
		}
		if s.BootID == "" || s.Kernel == "" || s.Arch == "" {
			t.Errorf("incomplete session %+v", s)
		}
	}
}

// TestDescribeHostRefusesPodEnv: a partial or malformed pod environment
// stops the run, even with a machine-id to fall back to.
func TestDescribeHostRefusesPodEnv(t *testing.T) {
	fakeMachineID(t, "0123456789abcdef0123456789abcdef")
	for name, env := range map[string]map[string]string{
		"uid only":      {"POD_UID": inPod["POD_UID"]},
		"no namespace":  {"POD_NAME": "a", "POD_UID": inPod["POD_UID"]},
		"forged uid":    {"POD_NAME": "a", "POD_NAMESPACE": "prod", "POD_UID": "../../etc"},
		"bad namespace": {"POD_NAME": "a", "POD_NAMESPACE": "Prod", "POD_UID": inPod["POD_UID"]},
		"bad name":      {"POD_NAME": "a/b", "POD_NAMESPACE": "prod", "POD_UID": inPod["POD_UID"]},
	} {
		if id, _, err := describeHost(context.Background(), envOf(env), ""); !errors.Is(err, k8s.ErrPodEnv) {
			t.Errorf("%s: host id %q, err %v; want ErrPodEnv", name, id, err)
		}
	}
}

// cloneMID is a machine-id clones share (decision #77).
const cloneMID = "4c0ffee04c0ffee04c0ffee04c0ffee0"

// fakeHostname makes hostname answer name.
func fakeHostname(t *testing.T, name string) {
	t.Helper()
	orig := hostname
	hostname = func() (string, error) { return name, nil }
	t.Cleanup(func() { hostname = orig })
}

// TestDescribeHostAssignedID (decision #77): a -host-id this host's own
// machine-id and hostname derive replaces the machine-id as host_id; one
// another clone's facts derive, a renamed host's, or one of another form
// is refused as a usage error, before anything is described.
func TestDescribeHostAssignedID(t *testing.T) {
	fakeMachineID(t, cloneMID)
	fakeHostname(t, "node-a.example.org")
	own, err := hostid.Derive(cloneMID, "node-a.example.org")
	if err != nil {
		t.Fatal(err)
	}
	id, s, err := describeHost(context.Background(), envOf(nil), own)
	if err != nil || id != own || s.FQDN != "node-a.example.org" {
		t.Fatalf("own id: host id %q, FQDN %q, err %v", id, s.FQDN, err)
	}
	other, _ := hostid.Derive(cloneMID, "node-b.example.org")
	for _, bad := range []string{other, cloneMID, "pod-3b1c9a52-7e0d-4c1f-9a8e-2f6d5b4c3a21", "x"} {
		if id, _, err := describeHost(context.Background(), envOf(nil), bad); !errors.Is(err, errUsage) {
			t.Errorf("-host-id %q: host id %q, err %v; want a usage error", bad, id, err)
		}
	}
	fakeHostname(t, "renamed")
	if _, _, err := describeHost(context.Background(), envOf(nil), own); err == nil ||
		!strings.Contains(err.Error(), "is not this host's") {
		t.Errorf("renamed host: %v", err)
	}
}

// TestDescribeHostAssignedIDInPod: a pod's host_id is pod-<uid>, so a
// -host-id there is refused, never stamped and never ignored.
func TestDescribeHostAssignedIDInPod(t *testing.T) {
	fakeMachineID(t, cloneMID)
	fakeHostname(t, "node-a")
	own, _ := hostid.Derive(cloneMID, "node-a")
	if id, _, err := describeHost(context.Background(), envOf(inPod), own); !errors.Is(err, errHostIDInPod) {
		t.Errorf("in a pod: host id %q, err %v", id, err)
	}
}

// TestRunFlagsHostID: run takes -host-id of the derived form only, and
// refuses it in a pod at the flags.
func TestRunFlagsHostID(t *testing.T) {
	own, _ := hostid.Derive(cloneMID, "node-a")
	base := []string{"-project", "shop", "-pattern", "*x*", "-out", t.TempDir()}
	cfg, err := parseRunFlags(append(base, "-host-id", own), io.Discard)
	if err != nil || cfg.hostID != own {
		t.Fatalf("-host-id %s: cfg %q, err %v", own, cfg.hostID, err)
	}
	for _, bad := range []string{cloneMID, own + "0", "pod-3b1c9a52-7e0d-4c1f-9a8e-2f6d5b4c3a21", "a/b"} {
		if _, err := parseRunFlags(append(base, "-host-id", bad), io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("-host-id %q: %v, want a usage error", bad, err)
		}
	}
	orig := podEnv
	podEnv = envOf(inPod)
	t.Cleanup(func() { podEnv = orig })
	if _, err := parseRunFlags(append(base, "-host-id", own), io.Discard); !errors.Is(err, errHostIDInPod) {
		t.Errorf("in a pod: %v", err)
	}
}

// TestStartHostID (decision #77): a confined start through the sudoers
// rule forwards the host's own -host-id to the unit's run, and refuses
// another clone's before launching anything.
func TestStartHostID(t *testing.T) {
	fakeMachineID(t, cloneMID)
	fakeHostname(t, "node-a")
	own, _ := hostid.Derive(cloneMID, "node-a")
	other, _ := hostid.Derive(cloneMID, "node-b")
	c, _ := testControl(newFakeSystemd(), map[string]string{"SUDO_UID": "1000", "SUDO_GID": "1000"})
	cfg, err := c.parseStart([]string{"-pattern", "x", "-project", "p", "-host-id", own})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.runArgs, "-host-id="+own) {
		t.Errorf("run argv %q lacks -host-id=%s", cfg.runArgs, own)
	}
	if _, err := c.parseStart([]string{"-pattern", "x", "-project", "p", "-host-id", other}); !errors.Is(err,
		errUsage) || !strings.Contains(err.Error(), "is not this host's") {
		t.Errorf("another clone's id: %v", err)
	}
}

// TestCanonicalName: a dotted hostname is already the FQDN, and a short
// one the resolver cannot expand falls back to itself. The cancelled
// context keeps the test off the network: any lookup fails at once.
func TestCanonicalName(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, host := range []string{"db1.example.org", "nodot"} {
		if got := canonicalName(ctx, host); got != host {
			t.Errorf("canonicalName(%q) = %q, want it unchanged", host, got)
		}
	}
}
