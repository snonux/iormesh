package boottime

import "testing"

func TestParseOffset(t *testing.T) {
	in := "monotonic 5 0\nboottime 100 500\n"
	if got := parseOffset([]byte(in)); got != 100_000_000_500 {
		t.Fatalf("offset = %d", got)
	}
	if got := parseOffset([]byte("boottime -3 0\n")); got != -3_000_000_000 {
		t.Fatalf("negative offset = %d", got)
	}
	if got := parseOffset([]byte("garbage")); got != 0 {
		t.Fatalf("garbage = %d", got)
	}
}

func TestSub(t *testing.T) {
	if sub(10, 4) != 6 || sub(10, -4) != 14 || sub(3, 4) != 0 {
		t.Fatal("sub")
	}
}
