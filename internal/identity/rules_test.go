package identity

import (
	"os"
	"strings"
	"testing"
)

func TestIdentityRules(t *testing.T) {
	b, err := os.ReadFile("../../docs/skills/iormesh-identity/assets/demo.identity")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := Parse(b)
	if err != nil || len(rules) != 11 {
		t.Fatalf("%v %v", rules, err)
	}
	invalid, err := os.ReadFile("testdata/invalid-paths.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range strings.Fields(string(invalid)) {
		if _, err := Parse([]byte(strings.Replace(string(b), "arg0.getMethod()", bad, 1))); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := Parse(append(b, []byte("\nobserve duplicate\n direction out\n method demo.Library sign (Ldemo/Library$Account;)V\n outcome sent\n type \"other\"\n")...)); err == nil {
		t.Fatal("duplicate method accepted")
	}
}
