package segment

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	parquetgo "github.com/parquet-go/parquet-go"

	"git.buetow.org/iormesh/internal/schema"
)

// TestOldStacksTable: a stacks table written before decision #91 has no
// lang and code columns and still reads; its stacks have no code.
func TestOldStacksTable(t *testing.T) {
	full := parquetgo.SchemaOf(schema.Stack{})
	group := parquetgo.Group{}
	for _, f := range full.Fields() {
		if f.Name() != "lang" && f.Name() != "code" {
			group[f.Name()] = f
		}
	}
	if len(group) != len(full.Fields())-2 {
		t.Fatalf("schema.Stack has no lang and code to leave out: %d fields", len(group))
	}
	path := filepath.Join(t.TempDir(), "old.stacks.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	opts := []parquetgo.WriterOption{parquetgo.NewSchema("stack", group)}
	for k, v := range map[string]string{"iormesh.schema_version": "1", "iormesh.project": "shop",
		"iormesh.fqdn": "app-1.example.org", "iormesh.session": "a1b2c3d4", "iormesh.seq": "1",
		"iormesh.start": "2026-11-22T10:00:00Z", "iormesh.content": TableStacks} {
		opts = append(opts, parquetgo.KeyValueMetadata(k, v))
	}
	w := parquetgo.NewGenericWriter[schema.Stack](f, opts...)
	row := schema.Stack{SchemaVersion: schema.Version, StackID: 3, PID: 7, PIDInc: 1,
		Frames: []schema.StackFrame{{Addr: "0x1"}, {Addr: "0x2", Symbol: "main+0x2"}}}
	if _, err := w.Write([]schema.Stack{row}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	n := 0
	_, err = ReadStacks(context.Background(), path, nil, func(s *schema.Stack) error {
		n++
		if s.StackID != 3 || len(s.Frames) != 2 || s.Frames[1].Symbol != "main+0x2" || s.Lang != "" || len(s.Code) != 0 {
			t.Errorf("read %+v", s)
		}
		return nil
	})
	if err != nil || n != 1 {
		t.Fatalf("%d rows, %v", n, err)
	}
	if sum, err := CheckStacks(context.Background(), path, nil); err != nil || sum.Events != 1 {
		t.Errorf("check: %+v, %v", sum, err)
	}
}
