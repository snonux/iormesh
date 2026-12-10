package expand

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
)

// Decision #74: a host expansion enrolls inherits the family flags of the
// project that revealed it.

const noFile = "-no-trace-families=file"

// withFlags sets the pass-through flags of host's project name in reg.
func withFlags(reg federate.Registry, host, name string, flags ...string) federate.Registry {
	for i, s := range reg.Servers {
		if s.Host != host {
			continue
		}
		reg.Servers[i].Projects = slices.Clone(s.Projects)
		for j, p := range reg.Servers[i].Projects {
			if p.Name == name {
				reg.Servers[i].Projects[j].Flags = flags
			}
		}
	}
	return reg
}

// TestFamilyFlags: only the two family flags are taken, in one spelling
// whatever the entry's (one or two dashes, "=" or a separate value, any
// order and case of the names); the last of a repeated flag wins as it
// does for the tracer, and an empty value is the default, so no flag.
func TestFamilyFlags(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{"-duration", "8h", "-spool=/var/spool/iormesh/shop"}, nil},
		{[]string{"-duration", "8h", noFile}, []string{noFile}},
		{[]string{"--no-trace-families", "File", "-max-disk=1G"}, []string{noFile}},
		{[]string{"-trace-families", "poll, ipc,poll", "-duration=1h"}, []string{"-trace-families=ipc,poll"}},
		{[]string{noFile, "-trace-families=all"}, []string{"-trace-families=all", noFile}},
		{[]string{"-trace-families=ipc", "-trace-families=signal"}, []string{"-trace-families=signal"}},
		{[]string{"-no-trace-families="}, nil},
		{[]string{"-no-trace-families"}, nil},
		{[]string{"no-trace-families=file"}, nil},
	}
	for _, tc := range cases {
		if got := FamilyFlags(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("FamilyFlags(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestPlanInheritsFamilies: the candidate carries the family flags of the
// revealing project's entry and nothing else of it, Enroll writes them
// into the new entry, and the revealing entry is left as it was.
func TestPlanInheritsFamilies(t *testing.T) {
	allow, lim := allowlist(t, nil, "10.0.0.0/8"), Limits{MaxHops: 1, MaxNodes: 16}
	reg := withFlags(registry("hostA", "hostB"), "hostA", "shop", "-duration", "8h", "--no-trace-families", "file")
	before := slices.Clone(reg.Servers[0].Projects[0].Flags)
	p := Plan(input(reg, nil, out("id-A", "10.0.1.1:40001", "10.0.4.4:5432")), allow, lim)
	if len(p.Deploy) != 1 || !slices.Equal(p.Deploy[0].Flags, []string{noFile}) {
		t.Fatalf("plan = %+v, want one candidate with flags [%s]", p, noFile)
	}
	got, _, err := Enroll(&reg, p, allow)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0].Server.Projects[0].Flags, []string{noFile}) {
		t.Errorf("enrolled %+v, want flags [%s]", got, noFile)
	}
	if !slices.Equal(reg.Servers[0].Projects[0].Flags, before) {
		t.Errorf("the revealing entry changed: %q", reg.Servers[0].Projects[0].Flags)
	}
	if err := reg.Validate(); err != nil {
		t.Error(err)
	}
}

// TestPlanFamiliesAgree: two hosts that register the revealing project
// with the same families, spelled differently, enroll the peer with them;
// a host whose entry no longer holds the project says nothing.
func TestPlanFamiliesAgree(t *testing.T) {
	allow, lim := allowlist(t, nil, "10.0.0.0/8"), Limits{MaxHops: 1, MaxNodes: 16}
	reg := withFlags(registry("hostA", "hostB"), "hostA", "shop", noFile)
	reg = withFlags(reg, "hostB", "shop", "-no-trace-families", "FILE", "-duration", "1h")
	us := []federate.Unresolved{out("id-A", "10.0.1.1:40001", "10.0.4.4:5432"),
		out("id-B", "10.0.2.2:40001", "10.0.4.4:5432")}
	p := Plan(input(reg, nil, us...), allow, lim)
	if len(p.Deploy) != 1 || !slices.Equal(p.Deploy[0].Flags, []string{noFile}) {
		t.Fatalf("plan = %+v, want one candidate with flags [%s]", p, noFile)
	}
	reg.Servers[1].Projects[0].Name = "other" // hostB's traces are of a project it no longer registers
	p = Plan(input(reg, nil, us...), allow, lim)
	if len(p.Deploy) != 1 || !slices.Equal(p.Deploy[0].Flags, []string{noFile}) {
		t.Errorf("plan = %+v, want one candidate with flags [%s]", p, noFile)
	}
}

// TestPlanFamilyConflict: two hosts that register the revealing project
// with different families propose nothing — the peer is listed once, as
// family_conflict, naming both — and it costs the mesh no node.
func TestPlanFamilyConflict(t *testing.T) {
	allow, lim := allowlist(t, nil, "10.0.0.0/8"), Limits{MaxHops: 2, MaxNodes: 3}
	reg := withFlags(registry("hostA", "hostB"), "hostA", "shop", noFile)
	in := input(reg, nil, out("id-A", "10.0.1.1:40001", "10.0.4.4:5432"),
		out("id-B", "10.0.2.2:40001", "10.0.4.4:5432"),
		out("id-A", "10.0.1.1:40002", "10.0.4.4:5432", federate.ReasonNoKey),
		out("id-B", "10.0.2.2:40003", "10.0.5.5:80"))
	p := Plan(in, allow, lim)
	want := []string{"deploy 10.0.5.5:80 hop 2", "skip 10.0.4.4:5432 family_conflict"}
	if got := summary(p); !slices.Equal(got, want) {
		t.Fatalf("Plan:\n got %q\nwant %q", got, want)
	}
	s := p.Skipped[0]
	for _, part := range []string{"project shop", "hostA: " + noFile, "hostB: none", "iormeshctl add"} {
		if !strings.Contains(s.Evidence, part) {
			t.Errorf("evidence %q lacks %q", s.Evidence, part)
		}
	}
	if s.Conns != 2 || s.Other != 1 || len(s.Via) != 2 {
		t.Errorf("skip = %+v, want 2 conns, 1 set aside, 2 via", s)
	}
	if len(p.Deploy[0].Flags) != 0 {
		t.Errorf("10.0.5.5 revealed by hostB alone has flags %q", p.Deploy[0].Flags)
	}
}

// TestPlanFamiliesOfTheEnrollingProject: a peer two projects revealed is
// enrolled under the first by name (Enroll), so that project's families
// are the ones inherited; the other project's do not count, and do not
// conflict.
func TestPlanFamiliesOfTheEnrollingProject(t *testing.T) {
	allow, lim := allowlist(t, nil, "10.0.0.0/8"), Limits{MaxHops: 1, MaxNodes: 16}
	a := out("id-A", "10.0.1.1:40001", "10.0.4.4:5432")
	b := out("id-B", "10.0.2.2:40001", "10.0.4.4:5432")
	b.Half.Project = "billing"
	for name, tc := range map[string]struct {
		shop, billing, want []string
	}{
		"the first project is network only": {nil, []string{noFile}, []string{noFile}},
		"the second project is":             {[]string{noFile}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			reg := withFlags(registry("hostA", "hostB"), "hostA", "shop", tc.shop...)
			reg.Servers[1].Projects = []federate.Project{{Name: "billing", Flags: tc.billing,
				Target: federate.Target{Pattern: "*java*"}}}
			p := Plan(input(reg, nil, a, b), allow, lim)
			if len(p.Deploy) != 1 || p.Deploy[0].Projects[0] != "billing" ||
				!slices.Equal(p.Deploy[0].Flags, tc.want) {
				t.Errorf("plan = %+v, want billing's flags %q", p, tc.want)
			}
		})
	}
}

// TestEnrollRefusesOtherFlags: Enroll writes family flags only, in
// FamilyFlags' form — a proposal carrying anything else was not Plan's.
func TestEnrollRefusesOtherFlags(t *testing.T) {
	allow := allowlist(t, nil, "10.0.0.0/8")
	for _, flags := range [][]string{{"-follow-local"}, {noFile, "-duration=99h"},
		{"-no-trace-families", "file"}, {"-trace-dir=/tmp/x"}} {
		reg := registry("hostA")
		c := candidate("10.0.4.4", 5432, 1, 1)
		c.Flags = flags
		got, _, err := Enroll(&reg, Proposal{Limits: Limits{MaxHops: 1, MaxNodes: 16}, Deploy: []Candidate{c}}, allow)
		if !errors.Is(err, ErrNotPlanned) || got != nil || len(reg.Servers) != 1 {
			t.Errorf("flags %q: err %v, enrolled %+v, registry %+v", flags, err, got, reg.Servers)
		}
	}
}

// TestWriteTextFlags: a candidate that inherits flags says so on a line
// of its own; one that inherits none prints as it always did (allow_test.go).
func TestWriteTextFlags(t *testing.T) {
	reg := withFlags(registry("hostA", "hostB"), "hostA", "shop", noFile)
	p := Plan(input(reg, nil, out("id-A", "10.0.1.1:40001", "10.0.4.4:5432")),
		allowlist(t, nil, "10.0.0.0/8"), Limits{MaxHops: 1, MaxNodes: 16})
	var b bytes.Buffer
	if err := WriteText(&b, p); err != nil {
		t.Fatal(err)
	}
	want := `expand: 1 to deploy, 0 skipped (hop limit 1, 2 of 16 nodes registered)

deploy
  10.0.4.4:5432         hop 1  1 conn  cidr 10.0.0.0/8
      flags -no-trace-families=file (project shop)
      via hostA app:shop/gateway (1 conn)
`
	if b.String() != want {
		t.Errorf("WriteText:\n%s\nwant:\n%s", b.String(), want)
	}
}
