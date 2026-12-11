package hostid

import (
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/k8sname"
)

const mid = "4c0ffee04c0ffee04c0ffee04c0ffee0"

// TestDeriveStable pins the format (decision #77): the same machine-id
// and hostname always give the same id, a different hostname another,
// and the id is the machine-id, a dash and 16 hex digits.
func TestDeriveStable(t *testing.T) {
	a, err := Derive(mid, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Derive(mid, "node-a")
	b, _ := Derive(mid, "node-b")
	if a != again || a == b {
		t.Errorf("node-a %s, again %s, node-b %s", a, again, b)
	}
	// SHA-256("4c0f…ffee0\nnode-a"), first 8 bytes: a change of the
	// format changes every recorded identity, so it fails here first.
	// (printf '%s\nnode-a' "$mid" | sha256sum)
	if want := mid + "-09bf4b3177e5c965"; a != want {
		t.Errorf("derived %s, want %s: the format is decision #77's", a, want)
	}
	if !Valid(a) || !strings.HasPrefix(a, mid+"-") || len(a) != 49 {
		t.Errorf("derived %q: not <machine-id>-<16 hex>", a)
	}
}

// TestDerivedIsNoPodOrNodeSeparator: the id never looks like a pod's and
// holds nothing a node id splits on.
func TestDerivedIsNoPodOrNodeSeparator(t *testing.T) {
	id, err := Derive(mid, "x.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(id, ":/@") || strings.HasPrefix(id, k8sname.PodHostPrefix) {
		t.Errorf("id %q", id)
	}
	if _, ok := k8sname.PodNamespace(id, "x.example.org"); ok {
		t.Errorf("id %q taken for a pod", id)
	}
}

// TestDeriveRefuses: no id from a machine-id of another form or a
// hostname no kernel holds.
func TestDeriveRefuses(t *testing.T) {
	for _, c := range []struct{ mid, host string }{
		{"id-of-app1", "a"}, {strings.ToUpper(mid), "a"}, {mid + "0", "a"}, {"", "a"},
		{mid, ""}, {mid, "a\nb"}, {mid, strings.Repeat("h", 65)},
	} {
		if id, err := Derive(c.mid, c.host); err == nil {
			t.Errorf("Derive(%q, %q) = %s, want an error", c.mid, c.host, id)
		}
	}
}

// TestCheck: the tracer accepts only the id its own machine-id and
// hostname give.
func TestCheck(t *testing.T) {
	id, _ := Derive(mid, "node-a")
	if err := Check(id, mid, "node-a"); err != nil {
		t.Errorf("own id refused: %v", err)
	}
	other, _ := Derive(mid, "node-b")
	for _, c := range []struct{ id, want string }{
		{other, "is not this host's"},
		{mid, "want <machine-id>-<16 hex digits>"},
		{"pod-0b1d1a2e-1c3f-4a5b-8c9d-0e1f2a3b4c5d", "want <machine-id>"},
		{id + "\n", "want <machine-id>"},
		{strings.ToUpper(id), "want <machine-id>"},
	} {
		if err := Check(c.id, mid, "node-a"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Check(%q): %v, want %q", c.id, err, c.want)
		}
	}
	if err := Check(id, "not-hex", "node-a"); err == nil {
		t.Error("a host whose machine-id derives nothing accepted an id")
	}
}
