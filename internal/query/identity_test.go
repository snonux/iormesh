package query

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

func TestIdentitySummary(t *testing.T) {
	src := Source{Events: func(_ context.Context, fn func(*schema.Event) error) error {
		for _, a := range []schema.Auth{{Direction: "out", Outcome: "sent", User: "client"}, {Direction: "in", Outcome: "verified", User: "caller"}, {Direction: "in", Outcome: "verified", User: "caller"}} {
			if err := fn(&schema.Event{Event: schema.KindAuth, Auth: &a, ConnID: "joined"}); err != nil {
				return err
			}
		}
		return nil
	}}
	var b bytes.Buffer
	_, err := Run(t.Context(), &b, Input{Sources: []Source{src}}, Filter{IdentitySummary: true}, 10000)
	if err != nil || !strings.Contains(b.String(), `"calls":2`) || strings.Contains(b.String(), "client") {
		t.Fatalf("%s %v", b.String(), err)
	}
}
