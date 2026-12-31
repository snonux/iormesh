package ctl

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// Round-trip both sides through real segments, merging and the build.
func TestIdentityBuild(t *testing.T) {
	client, server := shopMesh()
	for _, h := range []*hostTrace{client, server} {
		for i := range h.events {
			e := &h.events[i]
			if e.HTTP == nil {
				continue
			}
			a := &schema.Auth{Rule: "request", Type: "example", Direction: "in", Outcome: "verified", User: "service-account"}
			if h == client {
				a.Direction, a.Outcome, a.User = "out", "sent", "client-account"
			}
			e.Event, e.Auth, e.HTTP = schema.KindAuth, a, nil
		}
	}
	client.end(10_000, schema.EndStop)
	f := shopTraces(t, client, server)
	summary := f.mustRun(t, "build")
	if !strings.Contains(summary, "3 × in example verified service-account") || strings.Contains(summary, "client-account") {
		t.Errorf("wrong build counts: %s", summary)
	}
	model := f.output(t, modelFileName)
	if !strings.Contains(model, "service-account") || strings.Contains(model, "client-account") {
		t.Error("wrong accounts in model")
	}
	q := func(args ...string) string {
		return f.mustRun(t, slices.Concat([]string{"query"}, queryProjects, args)...)
	}
	totals := q("-identity-summary")
	if strings.Contains(totals, "client-account") || !strings.Contains(totals, "\"calls\":3") {
		t.Error(totals)
	}
	events, _ := queryLines(t, q("-auth-type", "example", "-auth-outcome", "sent"))
	if len(events) != 3 || events[0].Auth.User != "client-account" {
		t.Errorf("wrong raw events: %+v", events)
	}
}

// Feed the actual agent's decoded payloads through the controller on
// the fixture's TCP stream. Correlation is tested separately.
func TestIdentityArtifacts(t *testing.T) {
	sample := os.Getenv("IORMESH_IDENTITY_SAMPLE")
	if sample == "" {
		t.Skip("mage identityTest")
	}
	file, err := os.Open(sample)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	dec := json.NewDecoder(file)
	client, server := shopMesh()
	server.events = server.events[:len(server.events)-1]
	server.seq--
	at := uint64(4000)
	for {
		var row schema.Event
		if err := dec.Decode(&row); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if row.Auth == nil {
			t.Fatal("missing auth payload")
		}
		if row.Auth.Direction != "in" || strings.HasPrefix(row.Auth.Path, "/load") {
			continue
		}
		ev := server.add(200, schema.KindAuth, schema.NoFD, 0, at, "s1", schema.Args{})
		ev.Auth = row.Auth
		at++
	}
	server.end(10_000, schema.EndStop)
	client.end(10_000, schema.EndStop)
	f := shopTraces(t, client, server)
	summary := f.mustRun(t, "build")
	if !strings.Contains(summary, "billing") || !strings.Contains(summary, "id-17") {
		t.Fatal(summary)
	}
	err = filepath.WalkDir(f.builds, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, marker := range []string{"private-data", "synthetic-password", "synthetic-signature", "synthetic.header.payload"} {
			if bytes.Contains(b, []byte(marker)) {
				t.Errorf("sensitive value in %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
