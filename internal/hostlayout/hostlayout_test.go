package hostlayout

import (
	"strings"
	"testing"
)

// TestTmpfilesContent pins the lines bootstrap installs: the marker
// uninstall recognises, which hosts bootstrapped by earlier releases
// carry too, so its text must not change, then a root-only lock file.
func TestTmpfilesContent(t *testing.T) {
	want := "# iormesh: installed by iormeshctl bootstrap; iormesh uninstall removes it\n" +
		"d /run/iormesh 0755 root root -\nf /run/iormesh/follow.lock 0600 root root -\n"
	if got := TmpfilesContent(); got != want {
		t.Errorf("TmpfilesContent = %q, want %q", got, want)
	}
	if strings.Contains(TmpfilesMarker, "\n") {
		t.Errorf("TmpfilesMarker %q holds a newline", TmpfilesMarker)
	}
}
