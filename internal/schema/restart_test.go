package schema

import "testing"

// TestRestartName: exactly the kernel's four restart codes have a name
// (decision #76); their neighbours, ENOIOCTLCMD (515) among them, and
// the errnos a program sees have none here.
func TestRestartName(t *testing.T) {
	want := map[int64]string{512: "ERESTARTSYS", 513: "ERESTARTNOINTR", 514: "ERESTARTNOHAND",
		516: "ERESTART_RESTARTBLOCK"}
	for n := int64(-600); n <= 600; n++ {
		if got := RestartName(n); got != want[n] {
			t.Errorf("RestartName(%d) = %q, want %q", n, got, want[n])
		}
		if got := Restarted(-n); got != (want[n] != "") {
			t.Errorf("Restarted(%d) = %v", -n, got)
		}
	}
	if len(RestartNames) != len(want) {
		t.Errorf("RestartNames %v, want the %d names", RestartNames, len(want))
	}
}
