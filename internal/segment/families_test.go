package segment

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	parquetgo "github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/lz4"

	"git.buetow.org/iormesh/internal/schema"
)

// familyEvents is a session header naming families, an event, and a second
// header without them (a default session's): the list column's set and
// null cases inside a set session, and its null outside one.
func familyEvents(families []string) []schema.Event {
	named := hostEvent(1, schema.KindSession)
	named.Session.Families = families
	return []schema.Event{named, hostEvent(2, schema.KindEnd), hostEvent(3, schema.KindSession)}
}

// TestSessionFamiliesRoundTrip: session.families (task gv4) written by
// the segment writer reads back as written, for a session that names its
// families and for one that does not, and the reader tells the two apart
// (Session.TracesFiles).
func TestSessionFamiliesRoundTrip(t *testing.T) {
	for _, families := range [][]string{{"socket"}, {"socket", "ipc"}, {"file", "socket", "poll"}, nil} {
		w, dir := newTestWriter(t, nil)
		want := familyEvents(families)
		writeAll(t, w, want)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		got, _, err := readAll(t, filepath.Join(dir, ReadyDir, Name("app-1.example.org", "a1b2c3d4", t0, 0)))
		if err != nil {
			t.Fatalf("families %v: %v", families, err)
		}
		sameNDJSON(t, got, want)
		if len(got) != 3 || !slices.Equal(got[0].Session.Families, families) || got[2].Session.Families != nil {
			t.Fatalf("families %v: read %+v and %+v", families, got[0].Session, got[2].Session)
		}
		if traced, want := got[0].Session.TracesFiles(), families == nil || slices.Contains(families, "file"); traced != want {
			t.Errorf("families %v: TracesFiles %v, want %v", families, traced, want)
		}
	}
}

// TestReadsSegmentWithoutFamiliesColumn: a segment written before task
// gv4 has no session.families column; it still reads, and its session
// says nothing of families, which reads as the default set (files
// traced).
func TestReadsSegmentWithoutFamiliesColumn(t *testing.T) {
	group := eventSchemaBeforeFamilies(t)
	path := filepath.Join(t.TempDir(), "old.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	opts := []parquetgo.WriterOption{parquetgo.NewSchema("event", group)}
	for k, v := range map[string]string{"iormesh.schema_version": "1", "iormesh.project": "shop",
		"iormesh.fqdn": "app-1.example.org", "iormesh.session": "a1b2c3d4", "iormesh.seq": "1",
		"iormesh.start": "2026-11-22T10:00:00Z", "iormesh.content": ContentEvents} {
		opts = append(opts, parquetgo.KeyValueMetadata(k, v))
	}
	w := parquetgo.NewGenericWriter[schema.Event](f, opts...)
	want := richEvents()
	if _, err := w.Write(want); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, _, err := readAll(t, path)
	if err != nil {
		t.Fatal(err)
	}
	sameNDJSON(t, got, want)
	if s := got[0].Session; s == nil || s.Families != nil || !s.TracesFiles() {
		t.Fatalf("session of a file without the column: %+v", s)
	}
}

// eventSchemaBeforeFamilies is the event schema without the session's
// families field, as a writer older than task gv4 had it.
func eventSchemaBeforeFamilies(t *testing.T) parquetgo.Group {
	t.Helper()
	group := parquetgo.Group{}
	for _, f := range parquetgo.SchemaOf(schema.Event{}).Fields() {
		if f.Name() != "session" {
			group[f.Name()] = f
			continue
		}
		session := parquetgo.Group{}
		for _, sf := range f.Fields() {
			if sf.Name() != "families" {
				session[sf.Name()] = sf
			}
		}
		if len(session) != len(f.Fields())-1 {
			t.Fatalf("schema.Session has no families field to leave out: %d fields", len(session))
		}
		group[f.Name()] = parquetgo.Optional(session)
	}
	return group
}

// TestReadRefusesForeignCodec: a file whose footer names a codec no
// segment has is refused when it is opened, before a page is decoded
// (checkCodecs): here a file really written in LZ4.
func TestReadRefusesForeignCodec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lz4.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := parquetgo.NewGenericWriter[schema.Event](f, parquetgo.Compression(&lz4.Codec{}),
		parquetgo.KeyValueMetadata("iormesh.content", ContentEvents))
	if _, err := w.Write(richEvents()); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMeta(path); err == nil || !strings.Contains(err.Error(), "codec") {
		t.Fatalf("an LZ4 file: %v, want a codec error", err)
	}
}

// TestReadRefusesCodecFlip: every one-byte change of a real segment's
// footer that turns a zstd chunk's codec into LZ4_RAW is refused - the
// change that made parquet-go's LZ4 decoder double its buffer without end
// on zstd bytes. The sweep must find such bytes, or it proves nothing. It
// skips under -race as TestReadHostileFile does: the other bytes it
// changes are a hostile footer.
func TestReadRefusesCodecFlip(t *testing.T) {
	if raceEnabled {
		t.Skip("parquet-go's unsafe.Slice(nil, n) on a hostile footer is a fatal throw under -race; the test runs without -race")
	}
	// Thrift's compact protocol writes the codec as a zigzag varint: 12 is
	// zstd (6), 14 LZ4_RAW (7). Not every 12 in the footer is a codec, so
	// the others read as whatever they are; none may take long or much.
	good := goodSegment(t)
	refused := 0
	for pos := len(good) - 8 - 1; pos >= 0 && pos >= len(good)-8-footerLen(good); pos-- {
		if good[pos] != 12 {
			continue
		}
		bad := slices.Clone(good)
		bad[pos] = 14
		p := filepath.Join(t.TempDir(), "x.parquet")
		if err := os.WriteFile(p, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckEvents(context.Background(), p, nil); err != nil && strings.Contains(err.Error(), "codec") {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("no footer byte turned a chunk's codec into LZ4_RAW: the sweep tested nothing")
	}
}

// footerLen is the footer length a parquet file's last bytes declare.
func footerLen(data []byte) int {
	n := len(data)
	return int(data[n-8]) | int(data[n-7])<<8 | int(data[n-6])<<16 | int(data[n-5])<<24
}
