package servicedb

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A v4 database knows the called endpoint, never the caller address.
// Rebuilding the same segments can fill that gap without adding calls.
func TestCallerUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), FileName)
	writeFile(t, path, nil, 0600)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range migrations[:4] {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec(`PRAGMA user_version=4;
 INSERT INTO conn (host,conn_id,role,state,project,server_host,ip,port,first_seen,last_seen)
 VALUES ('hB','b2','server','unresolved','inv','hB','10.0.0.2',8443,1,1)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	check := func(want string) {
		t.Helper()
		eps, err := d.Endpoints(ctx, Filter{})
		if err != nil {
			t.Fatal(err)
		}
		_, destinations, err := d.Mesh(ctx, Filter{}, eps, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, dest := range destinations {
			if dest.From != Untraced {
				continue
			}
			if dest.CallerIP != want || dest.Conns != 1 || dest.Unresolved != 1 || eps[dest.Endpoint].Port != 8443 {
				t.Fatalf("got %+v, want caller %q", dest, want)
			}
			return
		}
		t.Fatal("missing server-only connection")
	}
	check("")
	snap := observeMesh(t)
	importSnap(t, d, snap)
	importSnap(t, d, snap)
	check("10.9.9.9")
}
