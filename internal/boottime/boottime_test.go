package boottime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOffset(t *testing.T) {
	in := "monotonic 5 0\nboottime 100 500\n"
	if got, ok := parseOffset([]byte(in), "boottime"); got != 100_000_000_500 || !ok {
		t.Fatalf("offset = %d, %v", got, ok)
	}
	if got, ok := parseOffset([]byte("boottime -3 0\n"), "boottime"); got != -3_000_000_000 || !ok {
		t.Fatalf("negative offset = %d, %v", got, ok)
	}
	if got, ok := parseOffset([]byte(in), "monotonic"); got != 5_000_000_000 || !ok {
		t.Fatalf("monotonic offset = %d, %v", got, ok)
	}
	for _, bad := range []string{"garbage", "", "boottime x 0\n", "monotonic 1 0\n"} {
		if got, ok := parseOffset([]byte(bad), "boottime"); got != 0 || ok {
			t.Fatalf("%q = %d, %v", bad, got, ok)
		}
	}
}

func TestSub(t *testing.T) {
	if sub(10, 4) != 6 || sub(10, -4) != 14 || sub(3, 4) != 0 {
		t.Fatal("sub")
	}
}

// fakeTree is a /proc with timens_offsets files (boottime seconds per
// directory) and the inodes its ns links have; a link without an inode
// does not exist.
type fakeTree struct {
	offsets map[string]string // "self", "17", …: the file's content
	inodes  map[string]uint64 // "self/ns/time", "17/ns/time_for_children"
}

func (f fakeTree) source(t *testing.T) source {
	t.Helper()
	root := t.TempDir()
	for dir, content := range f.offsets {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "timens_offsets"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return source{proc: root, inode: func(path string) (uint64, error) {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return 0, err
		}
		ino, ok := f.inodes[rel]
		if !ok {
			return 0, os.ErrNotExist
		}
		return ino, nil
	}}
}

const hour = "monotonic 0 0\nboottime 3600 0\n"

// TestLearn: the offset is the one of the namespace the process's clocks
// are in (ns/time), which its own timens_offsets file describes only if
// the namespace for children is the same (task su4). The el9 (5.14) case
// is "exec'd after unshare": the process stayed in the init namespace
// and its file shows the children's hour.
func TestLearn(t *testing.T) {
	const a, b = 4026532001, 4026532002
	cases := []struct {
		name string
		tree fakeTree
		want int64
		note string // a part of the note; "": none
	}{
		{"no time namespaces", fakeTree{offsets: map[string]string{"self": hour}}, 0, ""},
		{"init namespace", fakeTree{offsets: map[string]string{"self": "boottime 0 0\n"},
			inodes: map[string]uint64{"self/ns/time": initTimeNSInode, "self/ns/time_for_children": initTimeNSInode}}, 0, ""},
		{"forked into the namespace", fakeTree{offsets: map[string]string{"self": hour},
			inodes: map[string]uint64{"self/ns/time": a, "self/ns/time_for_children": a}}, 3600e9, ""},
		{"exec'd after unshare, init clock", fakeTree{offsets: map[string]string{"self": hour},
			inodes: map[string]uint64{"self/ns/time": initTimeNSInode, "self/ns/time_for_children": a}}, 0, ""},
		{"exec'd after unshare in a namespace, a process shows it",
			fakeTree{offsets: map[string]string{"self": "boottime 7200 0\n", "17": hour, "18": "boottime 9 0\n"},
				inodes: map[string]uint64{"self/ns/time": a, "self/ns/time_for_children": b,
					"17/ns/time_for_children": a, "18/ns/time_for_children": b}}, 3600e9, ""},
		{"exec'd after unshare in a namespace, nobody shows it",
			fakeTree{offsets: map[string]string{"self": "boottime 7200 0\n", "18": "boottime 9 0\n"},
				inodes: map[string]uint64{"self/ns/time": a, "self/ns/time_for_children": b,
					"18/ns/time_for_children": b}}, 0, "no process shows"},
		{"garbled file", fakeTree{offsets: map[string]string{"self": "boottime x y\n"},
			inodes: map[string]uint64{"self/ns/time": a, "self/ns/time_for_children": a}}, 0, "unreadable"},
		{"monotonic offset", fakeTree{offsets: map[string]string{"self": "monotonic 5 0\nboottime 3600 0\n"},
			inodes: map[string]uint64{"self/ns/time": a, "self/ns/time_for_children": a}}, 3600e9, "monotonic offset 5000000000 ns"},
		{"no tick multiple", fakeTree{offsets: map[string]string{"self": "boottime 1 5000000\n"},
			inodes: map[string]uint64{"self/ns/time": a, "self/ns/time_for_children": a}}, 1_005_000_000, "no multiple"},
	}
	for _, c := range cases {
		got := c.tree.source(t).learn()
		if got.off != c.want {
			t.Errorf("%s: offset %d, want %d", c.name, got.off, c.want)
		}
		if (c.note == "") != (got.note == "") || !strings.Contains(got.note, c.note) {
			t.Errorf("%s: note %q, want one with %q", c.name, got.note, c.note)
		}
	}
}

// TestSetForTest: the offset a test sets is the one Raw uses, and the
// one before is back afterwards.
func TestSetForTest(t *testing.T) {
	before := Offset()
	restore := SetForTest(40)
	if Raw(100) != 60 || Note() != "" {
		t.Fatalf("Raw(100) = %d, note %q", Raw(100), Note())
	}
	restore()
	if Offset() != before {
		t.Fatalf("offset %d after restore, want %d", Offset(), before)
	}
}
