package site

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// scaleModel is a large run's model: n services in families of eight and
// n/2 unnamed addresses, five edges a service with circles among them,
// a process and two threads a service, 500 conversations (the older 400
// a sample) of up to 200 steps.
func scaleModel(n int) viewmodel.Model {
	r := rand.New(rand.NewPCG(1, 2)) // the same model every time
	t0 := time.Date(2025, 11, 20, 0, 0, 0, 0, time.UTC)
	kinds := []string{"api", "db", "worker", "cache", "gateway", "queue", "search", "mail"}
	name := func(i int) string { return fmt.Sprintf("team%c%c-%s", 'a'+i/8%26, 'a'+i/8/26, kinds[i%8]) }
	host := func(i int) string { return fmt.Sprintf("node%03d", i%40) }
	m := viewmodel.Model{Run: viewmodel.Run{Projects: []string{"scale"}, Sessions: 40, Events: 412_000_000,
		First: t0, Last: t0.Add(6 * time.Hour)}, MoreConversations: 1_250_000}
	for i := range 40 {
		m.Run.Hosts = append(m.Run.Hosts, host(i))
		m.Health.Sessions = append(m.Health.Sessions, viewmodel.Session{Project: "scale", Host: host(i),
			FQDN: host(i) + ".example.org", HostID: fmt.Sprint("id", i), ID: fmt.Sprint("s", i), First: t0, Last: t0})
	}
	for i := range n {
		reqs := int64(r.ExpFloat64() * 20000)
		m.Services = append(m.Services, viewmodel.Service{Name: name(i), Named: true, Requests: reqs, Conns: reqs / 20,
			Endpoints: []string{fmt.Sprintf("%s.example.org:%d", host(i), 8000+i)},
			TopPaths:  []viewmodel.PathStat{{Method: "GET", Path: "/items/{id}", Count: reqs}}})
		for range 4 {
			m.Edges = append(m.Edges, viewmodel.Edge{From: name(i), To: name(r.IntN(n)), State: viewmodel.StateFused,
				Conns: int64(r.ExpFloat64() * 500), First: t0, Last: t0})
		}
		m.Edges = append(m.Edges, viewmodel.Edge{From: name(i), To: fmt.Sprintf("10.%d.%d.%d:443", i%4, i%9, i%(n/2)%250+1),
			State: viewmodel.StateUnresolved, Conns: int64(r.IntN(40) + 1), Unresolved: 1, First: t0, Last: t0})
		p := viewmodel.Process{Project: "scale", Host: host(i), FQDN: host(i) + ".example.org", PID: uint32(1000 + i),
			Incarnations: 1, Comm: "java", App: name(i) + ".jar", Service: name(i), Events: uint64(reqs) * 30}
		for k := range 32 {
			p.Threads = append(p.Threads, viewmodel.ProcThread{Name: fmt.Sprint("http-nio-", k), TID: uint32(k)})
			p.Files = append(p.Files, viewmodel.ProcFile{Path: fmt.Sprintf("/srv/%s/data-%d.log", name(i), k), Ops: []string{"open", "write"}})
			p.Sockets = append(p.Sockets, viewmodel.ProcSocket{ID: fmt.Sprintf("c%d-%d", i, k), FD: int32(k), Role: "server", Service: name(i)})
		}
		m.Processes = append(m.Processes, p)
	}
	scaleCode(&m)
	// Like a database's: many processes of one service on one host, and
	// a service on two hosts.
	for i := range 200 {
		m.Processes = append(m.Processes, viewmodel.Process{Project: "scale", Host: host(0), FQDN: host(0) + ".example.org",
			PID: uint32(5000 + i), Incarnations: 1, Comm: "postgres", Service: name(0)})
	}
	m.Processes = append(m.Processes, viewmodel.Process{Project: "scale", Host: host(2), FQDN: host(2) + ".example.org",
		PID: 6000, Incarnations: 1, Comm: "java", Service: name(1)})
	at := t0.Add(6 * time.Hour)
	for i := range 500 {
		c := viewmodel.Conversation{ID: fmt.Sprintf("%04d", i+1), Entry: name(i % 24)}
		if at = at.Add(-10 * time.Millisecond); i >= 100 {
			at = at.Add(-time.Duration(r.IntN(100)) * time.Second)
			c.Sampled = []string{"failed", "slow", "spread", "spread"}[i%4]
		}
		c.Start, c.Label = at, fmt.Sprintf("GET /%s/%d", []string{"orders", "stock", "users"}[i%3], i)
		m.Conversations = append(m.Conversations, scaleConversation(c, r, n, name, host))
	}
	for i := range 2 * n {
		s := viewmodel.ThreadStory{Lifeline: viewmodel.Lifeline{Service: name(i % n), Host: host(i%n) + ".example.org",
			PID: uint32(1000 + i%n), TID: uint32(i), Thread: fmt.Sprint("http-nio-", i)}}
		for k := range 100 {
			s.Entries = append(s.Entries, viewmodel.ThreadEntry{Conversation: "0001", Step: 1, Act: viewmodel.ActFile,
				Label: fmt.Sprint("read /srv/data-", k), Ordering: "causal", Ref: "scale/" + host(i%n) + "/x/1"})
		}
		m.Threads = append(m.Threads, s)
	}
	return m
}

// scaleCode gives every process a call tree over 2000 functions, the
// first one a full one, and the functions a file of 20,000 lines.
func scaleCode(m *viewmodel.Model) {
	const functions, lines = 2000, 20_000
	src := viewmodel.SourceFile{Project: "scale", Path: "shop/Big.java"}
	for i := range lines {
		src.Lines = append(src.Lines, fmt.Sprintf("  a += b%d;", i))
	}
	m.Sources = []viewmodel.SourceFile{src}
	for i := range functions {
		at := i*(lines/functions) + 1
		m.Functions = append(m.Functions, viewmodel.Function{Text: fmt.Sprintf("shop.Big#f%d(Big.java:%d)", i, at+3), Project: "scale",
			Name: fmt.Sprintf("shop.Big#f%d", i), File: "shop/Big.java", Line: uint32(at + 3), Lang: "java", Source: 1, From: at, To: at + 8})
	}
	for i := range m.Processes {
		n := 40
		if i == 0 {
			n = viewmodel.MaxCalls
		}
		for k := range n {
			m.Processes[i].Calls = append(m.Processes[i].Calls, viewmodel.Call{Function: (i*37 + k) % functions, Depth: k % 25,
				Events: uint64(n - k), Bytes: 4096, Did: []string{fmt.Sprintf("read /srv/data-%d.log", k)}})
		}
	}
}

// scaleConversation gives c calls into other services, each with file
// work inside and an answer.
func scaleConversation(c viewmodel.Conversation, r *rand.Rand, n int, name, host func(int) string) viewmodel.Conversation {
	for k := range 7 {
		i := r.IntN(n)
		if k == 0 {
			i = 0
		}
		c.Services = append(c.Services, name(i))
		c.Lifelines = append(c.Lifelines, viewmodel.Lifeline{Service: name(i), Host: host(i) + ".example.org", TID: uint32(i), Thread: "http-1"})
	}
	step := func(kind, label string, from, to int) {
		s := viewmodel.Step{Kind: kind, Service: c.Lifelines[from].Service, Host: c.Lifelines[from].Host, Thread: "http-1", Label: label,
			Latency: 1500, Bytes: 4096, Ordering: viewmodel.OrderCausal, Lane: from, ToLane: to, Ref: "scale/node001/node001.example.org-s1/77"}
		if to >= 0 {
			s.To = c.Lifelines[to].Service
		}
		for f := range viewmodel.MaxFrames {
			s.Stack = append(s.Stack, fmt.Sprintf("org.example.shop.service.Handler%d#handle(Handler%d.java:%d)", f, f, 10*f))
		}
		c.Steps = append(c.Steps, s)
	}
	for to := 1; to < 7; to++ {
		c.Hops++
		step(viewmodel.StepRequest, "GET "+c.Label[4:], 0, to)
		for f := range r.IntN(30) {
			step(viewmodel.StepFile, fmt.Sprint("read /srv/data-", f, ".log"), to, -1)
		}
		step(viewmodel.StepResponse, "200", to, 0)
	}
	return c
}

// TestParts: a large model's page has the insides of its conversations,
// threads and processes in parts of about partSize, in order and whole,
// a head without them, and the script before the parts, so the page
// works before all of it is read.
func TestParts(t *testing.T) {
	m := scaleModel(200)
	page, err := Page(m)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Model(page)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(back)
	want, _ := json.Marshal(m)
	if !bytes.Equal(got, want) {
		t.Fatal("the model read back from the page differs")
	}
	model := inline(t, page, `id="model">`, "</script>")
	if bytes.Contains(model, []byte("Handler1#")) || len(model) > len(page)/10 {
		t.Errorf("the head has %d of the page's %d bytes", len(model), len(page))
	}
	for _, p := range bytes.Split(page, []byte(`class="part"`))[1:] {
		if len(p) > partSize*3/2 {
			t.Errorf("a part of %d bytes", len(p))
		}
	}
	if bytes.Index(page, []byte("<script>")) > bytes.Index(page, []byte(`class="part"`)) {
		t.Error("the script comes after the parts")
	}
}
