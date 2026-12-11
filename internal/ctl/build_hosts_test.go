package ctl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/hostid"
	"git.buetow.org/iormesh/internal/schema"
)

// Several hosts' sessions in one project (task hv4): one session per
// host, the first host traced alone and the others only after its
// session ended, so no two sessions overlap and no connection crosses
// hosts. The hosts either have a machine-id each, or all carry the same
// one (machines cloned from one image), which the host vetting refuses
// (federate.vetHosts), or are clones started with host_ids of their own
// (decision #77), which it accepts.

// soloProject is the project the tests' hosts share.
const soloProject = "svc"

// soloStart is how long after the previous host's session each host's
// begins: past the 5 minutes the first one runs.
const soloStart = 307 * time.Second

// soloTrace is host number i's session: a header, three file reads and a
// stop, all of it soloStart after host i-1's. hostID is the machine-id
// its events carry.
func soloTrace(i int, hostID string) *hostTrace {
	h := &hostTrace{host: hostID, project: soloProject, session: fmt.Sprintf("5e55000%d", i),
		fqdn: fmt.Sprintf("node-%d.example.org", i)}
	h.header()
	for n := range uint64(3) {
		h.add(100, schema.KindRead, 3, 1, 10+n, "", schema.Args{}).Bytes = 1
	}
	h.end(1000, schema.EndStop)
	shift := uint64(i) * uint64(soloStart)
	for k := range h.events {
		h.events[k].BootNS += shift
		h.events[k].WallNS += shift
	}
	return h
}

// soloFixture is an empty store with the sessions of hosts 1..n written
// into it, two events a segment; machineID names every host's id, "" for
// one of its own each.
func soloFixture(t *testing.T, n int, machineID string) *buildFixture {
	t.Helper()
	f := newBuildFixture(t)
	if err := os.RemoveAll(f.store); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.store, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		f.addSolo(t, i, machineID)
	}
	return f
}

// addSolo writes host i's session into the store, under node-<i>.
func (f *buildFixture) addSolo(t *testing.T, i int, machineID string) []string {
	t.Helper()
	id := machineID
	if id == "" {
		id = fmt.Sprintf("machine-%d", i)
	}
	t0 := time.Unix(0, int64(buildWall0)).UTC().Add(time.Duration(i) * soloStart)
	return writeStoreSegmentsAt(t, f.store, fmt.Sprintf("node-%d", i), soloTrace(i, id), 2, t0)
}

// copyStore copies the store's project, host directories and files to a
// new place, as `cp -r` would, and returns it.
func copyStore(t *testing.T, store string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dst, os.DirFS(store)); err != nil {
		t.Fatal(err)
	}
	return dst
}

// scratch is a new database and builds directory, as `build -db -builds`
// names them: no host is pinned beside that database.
func scratch(t *testing.T) (db, builds string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "db", "services.db"), filepath.Join(dir, "builds")
}

// TestBuildSeveralHostsDisjointSessions: three hosts' sessions of one
// project that neither overlap in time nor share a connection — no clock
// relation between the hosts is proven — are all in the build: from the
// store, from the store with a new database, and from a copy of the
// store at another path.
func TestBuildSeveralHostsDisjointSessions(t *testing.T) {
	f := soloFixture(t, 3, "")
	const want = "built      svc: 3 hosts, 3 sessions, 9 segments, 15 events"
	db, builds := scratch(t)
	db2, builds2 := scratch(t)
	for _, args := range [][]string{
		{"build", "-project", soloProject},
		{"build", "-project", soloProject, "-db", db, "-builds", builds},
		{"build", "-project", soloProject, "-store", copyStore(t, f.store), "-db", db2, "-builds", builds2},
	} {
		out := f.mustRun(t, args...)
		if !strings.Contains(out, want) || strings.Contains(out, "\nbad ") {
			t.Errorf("%v printed\n%s\nwant %q and no bad segment", args, out, want)
		}
	}
}

// TestBuildClonedMachinesUnpinned: three hosts that carry one machine-id
// and are not pinned yet (a new database) are all in doubt, so nothing
// is built — and the failure names every segment with the reason, not
// only their number; a copy of the store fails the same way.
func TestBuildClonedMachinesUnpinned(t *testing.T) {
	f := soloFixture(t, 3, "cloned")
	db, builds := scratch(t)
	for _, store := range []string{f.store, copyStore(t, f.store)} {
		code := f.run("build", "-project", soloProject, "-store", store, "-db", db, "-builds", builds)
		errs := f.stderr.String()
		if code != exitError || !strings.Contains(errs, "build: no readable segment for svc in "+store+" (9 bad") {
			t.Fatalf("exit %d, stderr:\n%s", code, errs)
		}
		const why = "host_id cloned appears under node-1 and node-2 and node-3"
		if n := strings.Count(errs, why); n != 9 {
			t.Errorf("%d of 9 bad segments explained with %q:\n%s", n, why, errs)
		}
		for i := 1; i <= 3; i++ {
			if name := fmt.Sprintf("left out svc/node-%d/node-%d.example.org-5e55000%d-", i, i, i); !strings.Contains(errs, name) {
				t.Errorf("stderr does not name %s…:\n%s", name, errs)
			}
		}
		if !strings.Contains(errs, "/etc/machine-id") {
			t.Errorf("stderr gives no hint at the shared machine-id:\n%s", errs)
		}
	}
}

// TestBuildClonedMachinesPinned: the first host was built alone, which
// pinned the machine-id to its directory; the two hosts collected later
// carry the same id. The build is the first host's only (1 hosts, 1
// sessions), and it says so: a bad line per segment left out, exit 1,
// and the sessions left out whole named in the error.
func TestBuildClonedMachinesPinned(t *testing.T) {
	f := soloFixture(t, 1, "cloned")
	f.mustRun(t, "build", "-project", soloProject)
	f.addSolo(t, 2, "cloned")
	f.addSolo(t, 3, "cloned")
	code := f.run("build", "-project", soloProject)
	out, errs := f.stdout.String(), f.stderr.String()
	if code != exitError || !strings.Contains(out, "built      svc: 1 hosts, 1 sessions, 3 segments, 5 events") {
		t.Fatalf("exit %d, stdout:\n%s\nstderr:\n%s", code, out, errs)
	}
	for i := 2; i <= 3; i++ {
		why := fmt.Sprintf("host_id cloned is pinned to node-1, not node-%d", i)
		if n := strings.Count(out, why); n != 3 {
			t.Errorf("%d of 3 bad lines say %q:\n%s", n, why, out)
		}
		if sess := fmt.Sprintf("svc/node-%d/node-%d.example.org-5e55000%d", i, i, i); !strings.Contains(errs, sess) {
			t.Errorf("stderr does not name the session left out whole, %s:\n%s", sess, errs)
		}
	}
	if !strings.Contains(errs, "6 bad segments left out of the build") ||
		!strings.Contains(errs, "2 sessions left out whole") {
		t.Errorf("stderr:\n%s", errs)
	}
}

// TestBuildClonedMachinesAssignedIDs (task 7y4, decision #77): the
// passing counterpart of the two tests above. The same three clones,
// each started by deploy with the host_id its machine-id and hostname
// derive, build together — twice, so the pins the first build wrote hold
// them too — with no bad segment.
func TestBuildClonedMachinesAssignedIDs(t *testing.T) {
	f := newBuildFixture(t)
	if err := os.RemoveAll(f.store); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.store, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		id, err := hostid.Derive(cloneID, fmt.Sprintf("node-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		f.addSolo(t, i, id)
	}
	const want = "built      svc: 3 hosts, 3 sessions, 9 segments, 15 events"
	for range 2 {
		if out := f.mustRun(t, "build", "-project", soloProject); !strings.Contains(out, want) ||
			strings.Contains(out, "\nbad ") {
			t.Errorf("printed\n%s\nwant %q and no bad segment", out, want)
		}
	}
}

// TestBuildBadSegmentKeepsSession: a session that lost one segment of
// several is still in the build, so it is not reported as left out
// whole.
func TestBuildBadSegmentKeepsSession(t *testing.T) {
	f := soloFixture(t, 2, "")
	files := f.addSolo(t, 3, "")
	if err := os.WriteFile(files[1], []byte("not parquet"), 0o600); err != nil {
		t.Fatal(err)
	}
	code := f.run("build", "-project", soloProject)
	if errs := f.stderr.String(); code != exitError || !strings.Contains(errs, "1 bad segments left out of the build") ||
		strings.Contains(errs, "left out whole") {
		t.Errorf("exit %d, stderr:\n%s", code, errs)
	}
}

// removeAll deletes the given segment files, as an operator moving a
// host's old segments out of the store does.
func removeAll(t *testing.T, files []string) {
	t.Helper()
	for _, name := range files {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
}

// TestBuildClonedMachinesRecovered pins the troubleshooting advice for
// cloned machines (docs/troubleshooting.md, "Damaged segments"): once the
// clones have their own machine-ids, their old segments must leave the
// store; with them still there the new sessions do not build either
// (one directory, two identities), and with them gone the three hosts
// build. node-1 keeps its id and its pin, so no hosts.json entry has to
// go in this case.
func TestBuildClonedMachinesRecovered(t *testing.T) {
	f := soloFixture(t, 1, "cloned")
	f.mustRun(t, "build", "-project", soloProject)
	old := append(f.addSolo(t, 2, "cloned"), f.addSolo(t, 3, "cloned")...)
	if code := f.run("build", "-project", soloProject); code != exitError {
		t.Fatalf("cloned hosts: exit %d, want %d", code, exitError)
	}
	removeAll(t, old)
	f.addSolo(t, 2, "")
	f.addSolo(t, 3, "")
	f.stdout.Reset()
	f.stderr.Reset()
	code := f.run("build", "-project", soloProject)
	if out := f.stdout.String(); code != 0 || !strings.Contains(out, "svc: 3 hosts, 3 sessions") {
		t.Errorf("after the old segments left: exit %d, stdout:\n%s\nstderr:\n%s", code, out, f.stderr.String())
	}
}
