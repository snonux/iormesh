package schema

import "testing"

// TestValidateFamilies pins what session.families may hold (task gv4):
// every name set and none twice. An empty list is the default session.
func TestValidateFamilies(t *testing.T) {
	for _, ok := range [][]string{nil, {}, {"socket"}, {"socket", "ipc"}} {
		if err := validateFamilies(ok); err != nil {
			t.Errorf("validateFamilies(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range [][]string{{""}, {"socket", ""}, {"socket", "socket"}} {
		if err := validateFamilies(bad); err == nil {
			t.Errorf("validateFamilies(%q) = nil, want an error", bad)
		}
	}
}

// TestTracesFiles: only a header that names its families without file
// says the file family was off; no header and no list read as traced.
func TestTracesFiles(t *testing.T) {
	var none *Session
	cases := []struct {
		s    *Session
		want bool
	}{
		{none, true},
		{&Session{}, true},
		{&Session{Families: []string{"file", "socket", "ipc"}}, true},
		{&Session{Families: []string{"socket"}}, false},
	}
	for _, c := range cases {
		if got := c.s.TracesFiles(); got != c.want {
			t.Errorf("%+v.TracesFiles() = %v, want %v", c.s, got, c.want)
		}
	}
}
