package report

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

func processOf(t *testing.T, r Report, pid uint32) Process {
	t.Helper()
	i := slices.IndexFunc(r.Processes, func(p Process) bool { return p.PID == pid })
	if i < 0 {
		t.Fatalf("no process %d", pid)
	}
	return r.Processes[i]
}

func stackText(s Stack) string {
	var b strings.Builder
	for _, f := range s.Frames {
		b.WriteString(f.Function + " < ")
	}
	return fmt.Sprintf("%s%d events, %d B, %s %v", b.String(), s.Events, s.Bytes, strings.Join(s.Did, ", "), s.MoreDid)
}

// TestJavaStacks: every distinct stack of a process with its events, its
// bytes and what was done from it, a close by its file, the busiest
// first. report.json has none of it.
func TestJavaStacks(t *testing.T) {
	r := Build(collect(meshTrace(), 0), meshInput())
	var got []string
	for _, s := range processOf(t, r, 20).Stacks {
		got = append(got, stackText(s))
	}
	want := []string{
		"java.io.FileOutputStream#write < shop.DataStore#save < 6 events, 135 B, openat /o/order-42.json.tmp, " +
			"write /o/order-42.json.tmp, close /o/order-42.json.tmp, write true",
		"shop.HttpServe#handle < 5 events, 69 B, accept4, read, connect 127.0.0.1:8002, write true",
		"shop.ServiceConfig#load < 4 events, 39 B, openat /o/orders.conf, read /o/orders.conf, close /o/orders.conf, openat /o/missing false",
		"shop.HttpFetch#call < 1 events, 0 B, POST /inventory/reserve false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("stacks:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if js, err := json.Marshal(r); err != nil || strings.Contains(string(js), "tack\"") || strings.Contains(string(js), "Stacks") {
		t.Errorf("the stacks are in report.json (%v)", err)
	}
}

// TestStackCaps: the busiest stacks are kept and the others counted, and a
// Java stack ends where a method is not in the table.
func TestStackCaps(t *testing.T) {
	tr, table := &trace{host: "h1"}, map[uint64]schema.Method{}
	for i := range uint64(MaxStacks + 5) {
		table[i+1] = schema.Method{MethodID: i + 1, Class: "shop.A", Method: fmt.Sprintf("m%03d", i)}
		for range 1 + i%2 {
			tr.add(10, 10, schema.KindWrite, 1, 1, "", schema.Args{}, &schema.Java{Thread: "main", Stack: []uint64{i + 1, 999, 1}})
		}
	}
	c := NewCollector(map[string]map[uint64]schema.Method{"s1": table})
	for i := range tr.events {
		c.Add(Source{Project: "shop", Host: "app1", Session: "s1"}, &tr.events[i])
	}
	p := processOf(t, Build(c, Input{}), 10)
	if len(p.Stacks) != MaxStacks || p.MoreStacks != 5 {
		t.Fatalf("%d stacks and %d more", len(p.Stacks), p.MoreStacks)
	}
	if s := p.Stacks[0]; len(s.Frames) != 1 || s.Frames[0].Function != "shop.A#m001" || s.Events != 2 {
		t.Errorf("the first is %s", stackText(s))
	}
}

// TestCodeLanguage: a script's process is of the script's language, also
// after calls of its interpreter's own C code, until another program runs.
func TestCodeLanguage(t *testing.T) {
	line := uint32(3)
	code := map[uint32]Code{}
	for id, lang := range map[uint32]string{1: "c", 2: "python", 3: "go"} {
		f := CodeFrame(schema.CodeFrame{Function: "f", File: "/src/f." + lang, Line: &line}, lang)
		code[id] = Code{Lang: lang, Frames: []*Frame{&f}}
	}
	for _, tc := range []struct {
		ids  []uint32 // 0 an exec
		want string
	}{{[]uint32{1, 2, 1}, "python"}, {[]uint32{2, 0, 1}, "c"}, {[]uint32{1, 3}, "go"}} {
		tr := &trace{host: "h1"}
		for _, id := range tc.ids {
			if id == 0 {
				tr.add(10, 10, schema.KindExec, schema.NoFD, 0, "", schema.Args{Argv: []string{"x"}}, nil)
				continue
			}
			tr.add(10, 10, schema.KindWrite, 1, 1, "", schema.Args{}, nil).StackID = &id
		}
		c := NewCollector(nil).WithCode(map[string]map[uint32]Code{"s1": code})
		for i := range tr.events {
			c.Add(Source{Project: "shop", Host: "app1", Session: "s1"}, &tr.events[i])
		}
		p := processOf(t, Build(c, Input{}), 10)
		if p.Language != tc.want {
			t.Errorf("%v: %q, want %q", tc.ids, p.Language, tc.want)
		}
		if f := p.Stacks[0].Frames[0]; f.Line != line || f.File != "/src/f."+f.Lang || f.Text != "f(f."+f.Lang+":3)" {
			t.Errorf("frame %+v", *f)
		}
	}
}
