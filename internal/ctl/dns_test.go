package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/servicedb"
	"git.buetow.org/iormesh/internal/viewmodel"
)

func TestDNSPeers(t *testing.T) {
	got := dnsPeers([]servicedb.Endpoint{
		{IP: "192.0.2.1", Conns: 1}, {IP: "::ffff:192.0.2.1", Conns: 3},
		{IP: "2001:db8::1", Conns: 5}, {IP: "10.1.1.1", Conns: 3},
		{IP: "127.0.0.1"}, {IP: "::1"}, {IP: "0.0.0.0"}, {IP: "fe80::1"},
		{IP: "169.254.1.1"}, {IP: "224.1.1.1"}, {IP: "bad"}, {IP: "192.0.2.2", Host: "a"},
	}, []servicedb.Destination{
		{CallerIP: "192.0.2.4", Interaction: servicedb.Interaction{Conns: 7}},
		{CallerIP: "127.0.0.1"}, {CallerIP: "fe80::1"}, {CallerIP: ""},
	}, []viewmodel.Process{{Sockets: []viewmodel.ProcSocket{
		{Remote: "192.0.2.3:4321"}, {Remote: "10.1.1.1:8080"}, {Remote: "[::1]:80"},
	}}})
	if !slices.Equal(got, []string{"192.0.2.4", "2001:db8::1", "192.0.2.1", "10.1.1.1", "192.0.2.3"}) {
		t.Fatal(got)
	}
}

func TestDNSCache(t *testing.T) {
	db := filepath.Join(t.TempDir(), "services.db")
	calls := map[string]int{}
	r := reverseDNS{lookup: func(ctx context.Context, ip string) ([]string, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded DNS lookup")
		}
		calls[ip]++
		switch ip {
		case "192.0.2.1":
			if calls[ip] == 1 {
				return nil, context.DeadlineExceeded
			}
			return []string{"z.example.", "foo\x1bbar", "A.example.", "<x>"}, nil
		case "192.0.2.2":
			return nil, &net.DNSError{IsNotFound: true}
		default:
			return nil, errors.New("temporary failure")
		}
	}}
	peers := []string{"192.0.2.1", "192.0.2.2", "2001:db8::1"}
	for range 2 {
		got, err := r.resolve(t.Context(), db, peers)
		if err != nil || !maps.Equal(got, map[string]string{peers[0]: "a.example"}) {
			t.Fatalf("%v %v", got, err)
		}
	}
	if !maps.Equal(calls, map[string]int{peers[0]: 2, peers[1]: 1, peers[2]: 2}) {
		t.Fatalf("unexpected retries or uncached responses: %v", calls)
	}
	path := db + ".rdns.json"
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("cache permissions: %v, %v", info, err)
	}
	cache, err := readDNSCache(path)
	if err != nil || len(cache) != 3 || !cache[peers[2]].Until.Before(cache[peers[1]].Until) {
		t.Fatalf("cache %v, %v", cache, err)
	}
	cache[peers[1]] = dnsAnswer{Until: time.Now().Add(-time.Hour)}
	cache[peers[2]] = dnsAnswer{Name: "unsafe\nname", Until: time.Now().Add(time.Minute)}
	writeAnswers(t, db, cache)
	got, err := r.resolve(t.Context(), db, peers[1:])
	if err != nil || len(got) != 0 || calls[peers[1]] != 2 || calls[peers[2]] != 4 {
		t.Fatalf("expiry and invalidation: %v %v %v", calls, got, err)
	}
}

func TestDNSCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	r := reverseDNS{lookup: func(context.Context, string) ([]string, error) {
		calls++
		cancel()
		return nil, context.Canceled
	}}
	db := filepath.Join(t.TempDir(), "services.db")
	got, err := r.resolve(ctx, db, []string{"192.0.2.1", "192.0.2.2"})
	if err != nil || len(got) > 0 || calls != 1 {
		t.Fatalf("canceled: %v, %v, calls %d", got, err, calls)
	}
	if _, err := os.Stat(db + ".rdns.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cached a cancellation: %v", err)
	}
}

func writeAnswers(t *testing.T, db string, cache map[string]dnsAnswer) {
	t.Helper()
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(db+".rdns.json", data); err != nil {
		t.Fatal(err)
	}
}

func TestBuildDNS(t *testing.T) {
	f := newBuildFixture(t)
	calls := 0
	f.e.lookupAddr = func(_ context.Context, ip string) ([]string, error) {
		calls++
		if ip == "203.0.113.9" {
			return []string{"db.example."}, nil
		}
		return nil, &net.DNSError{IsNotFound: true}
	}
	f.mustRun(t, "build", "-resolve-dns=false")
	model := f.output(t, modelFileName)
	if calls != 0 {
		t.Fatal("offline build made DNS lookups")
	}
	f.mustRun(t, "build")
	if calls == 0 {
		t.Fatal("default build skipped DNS")
	}
	got := f.output(t, modelFileName)
	if !strings.Contains(got, "db.example") || !strings.Contains(got, `"to": "203.0.113.9:5432"`) ||
		!strings.Contains(f.output(t, "sites/latest/index.html"), "db.example:5432") {
		t.Fatalf("missing hint or changed edge: %s", f.stderr)
	}
	calls = 0
	f.mustRun(t, "build", "-resolve-dns")
	if calls != 0 || f.output(t, modelFileName) != got {
		t.Fatal("explicit DNS did not reuse the default build's cache")
	}
	f.mustRun(t, "build", "-resolve-dns=false")
	if calls != 0 || f.output(t, modelFileName) != model {
		t.Fatal("offline build changed with a warm DNS cache")
	}
}

func TestDNSConcurrentBuild(t *testing.T) {
	db := filepath.Join(t.TempDir(), "services.db")
	writeAnswers(t, db, map[string]dnsAnswer{"192.0.2.1": {"first.example", time.Now().Add(time.Minute)}})
	peers := []string{"192.0.2.1", "192.0.2.2"}
	var r reverseDNS
	calls := 0
	r.lookup = func(ctx context.Context, ip string) ([]string, error) {
		calls++
		if calls > 1 {
			t.Fatal("second build duplicated an in-flight lookup")
		}
		got, _ := r.resolve(ctx, db, peers)
		if got[peers[0]] != "first.example" || len(got) != 1 {
			t.Fatalf("concurrent build lost cached answers: %v", got)
		}
		return []string{"second.example."}, nil
	}
	got, err := r.resolve(t.Context(), db, peers)
	if err != nil || len(got) != 2 || calls != 1 {
		t.Fatalf("got %v, %v, %d calls", got, err, calls)
	}
}
