package schema

import "testing"

func TestAuthRejectMalformedEvidence(t *testing.T) {
	a := Auth{Direction: "in", Rule: "demo", Outcome: "verified", Type: "example"}
	for _, user := range []string{"Bearer synthetic", "basic synthetic", "one.two.three", "a\nb"} {
		a.User = user
		if a.Valid() {
			t.Error("accepted unsafe identity")
		}
	}
	a.User = "billing@example.org"
	if !a.Valid() {
		t.Error("refused account name")
	}
	a = Auth{Direction: "in", Rule: "demo", Outcome: "none", Missing: "caller"}
	if a.Valid() {
		t.Error("missing hook counted as anonymous")
	}
}
