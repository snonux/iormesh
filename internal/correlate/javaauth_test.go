package correlate

import (
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

func TestJavaJoinAuth(t *testing.T) {
	jt := newJoinTest(t)
	jt.j.cfg.IdentityDigest[0] = 1
	at := jt.now + 1000
	a := agentspool.Auth{Span: jt.request(at+1000, "", "127.0.0.1:40000", "127.0.0.1:8080"),
		Evidence: schema.Auth{Direction: "out", Type: "example", Outcome: "sent", User: "tester", Rule: "client", Path: "/demo?token=leaked"}}
	a.Span.StartMono = jt.mono(at + 500)
	other := a
	other.Span.Local = ""
	other.Span.ExitMono = jt.mono(at + 2000)
	r := jt.ring(a, other, jt.request(at+3000, "/demo", a.Span.Local, a.Span.Remote), jt.watermark(at+20_000_000))
	r.hdr.IdentityDigest = jt.j.cfg.IdentityDigest
	jt.sock(at, "c1", "127.0.0.1", 40000, "127.0.0.1", 8080, "ESTABLISHED")
	jt.sock(at+100, "c2", "127.0.0.1", 40001, "127.0.0.1", 8080, "ESTABLISHED")
	jt.event(999, 1000, "write", at+10_000_000)
	jt.close()
	events := jt.sink.events
	if len(events) != 6 || events[2].Auth == nil || events[2].Auth.Path != "/demo?token=***" || events[2].ConnID != "c1" || events[2].LatencyNS != 500 || events[3].ConnID != "" || events[4].HTTP.ReqSeq != 1 {
		t.Fatalf("join %v: %+v", kinds(events), events)
	}
}

func TestJavaJoinAuthRestart(t *testing.T) {
	jt := newJoinTest(t)
	jt.j.cfg.IdentityDigest[0] = 1
	var warnings []string
	jt.j.cfg.Warn = func(err error) { warnings = append(warnings, err.Error()) }
	jt.ring(jt.watermark(jt.now + 20_000_000))
	jt.event(jvmPID, mainTID, "write", jt.now+10_000_000)
	jt.close()
	if !strings.Contains(strings.Join(warnings, "\n"), "restart this JVM to apply the identity rules") {
		t.Fatal(warnings)
	}
}

func TestJavaJoinAuthWithoutEndpoints(t *testing.T) {
	for name, conns := range map[string][]string{"single": {"c1", "c1"}, "ambiguous": {"c1", "c2"}, "idle": nil} {
		t.Run(name, func(t *testing.T) {
			jt := newJoinTest(t)
			jt.j.cfg.IdentityDigest[0] = 1
			at := jt.now + 1000
			a := agentspool.Auth{Span: jt.request(at+5000, "", "", ""), Evidence: schema.Auth{Type: "example", Direction: "out", Outcome: "sent", Rule: "wrapped"}}
			a.Span.StartMono = jt.mono(at + 1000)
			jt.ring(a, jt.watermark(at+20_000_000)).hdr.IdentityDigest = jt.j.cfg.IdentityDigest
			jt.sock(at, "c1", "127.0.0.1", 40001, "10.0.0.9", 443, "ESTABLISHED")
			jt.sock(at, "c2", "127.0.0.1", 40002, "10.0.0.9", 443, "ESTABLISHED")
			jt.sockIO(mainTID, "write", "c2", at+200)
			for i, c := range conns {
				jt.sockIO(mainTID, "write", c, at+2000+uint64(i)*1000)
			}
			jt.event(999, 1000, "write", at+10_000_000)
			jt.close()
			want := ""
			if name == "single" {
				want = "c1"
			}
			for _, e := range jt.sink.events {
				if e.Auth != nil {
					if e.ConnID != want {
						t.Errorf("want %q got %q", want, e.ConnID)
					}
					return
				}
			}
			t.Fatal("missing auth")
		})
	}
}
