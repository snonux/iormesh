package site

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// The model of a busy mesh is tens of megabytes, nearly all of it the
// insides of its conversations, threads, processes and source files, of which a screen
// shows one. So the page has the model in pieces (decision #90): the
// head, which is the model without those insides, and the parts, blocks
// of about partSize each that hold them. The script reads the head at
// once and a part when something of it is shown or searched
// (assets/store.js). Every part is in the page itself, as a page opened
// from file:// can load nothing.

// partSize is about how many bytes of JSON a part holds: read in a few
// milliseconds.
const partSize = 256 << 10

// part is one block: the insides of consecutive items of one list. The
// steps' Java frames, most of a trace's text and mostly the same ones,
// are in it once, in Frames.
type part struct {
	id     string
	Frames []string `json:"frames,omitempty"`
	Items  []any    `json:"items"`
	frames map[string]int
}

// head is the model as the page's first block has it. The lists shadow
// the model's own, their items without the insides.
type head struct {
	viewmodel.Model
	DNSLabels     map[string]string   `json:"dns_labels,omitempty"`
	Applications  []viewmodel.AppEdge `json:"applications,omitempty"`
	Conversations []headConversation  `json:"conversations"`
	Threads       []headThread        `json:"threads"`
	Processes     []headProcess       `json:"processes"`
	Sources       []headSource        `json:"sources,omitempty"`
	// Parts are, per list, the index of each part's first item.
	Parts map[string][]int `json:"parts"`
}

// omitted shadows a field that is in a part.
type omitted *struct{}

type headConversation struct {
	viewmodel.Conversation
	Lifelines omitted `json:"lifelines,omitempty"`
	Steps     omitted `json:"steps,omitempty"`
	StepCount int     `json:"n_steps"`
}

type headThread struct {
	viewmodel.ThreadStory
	Entries    omitted `json:"entries,omitempty"`
	EntryCount int     `json:"n_entries"`
}

type headProcess struct {
	viewmodel.Process
	Threads     omitted `json:"threads,omitempty"`
	Files       omitted `json:"files,omitempty"`
	Sockets     omitted `json:"sockets,omitempty"`
	ThreadCount int     `json:"n_threads"`
	FileCount   int     `json:"n_files"`
	SocketCount int     `json:"n_sockets"`
	Calls       omitted `json:"calls,omitempty"`
	CallCount   int     `json:"n_calls,omitempty"`
	// SourceCount is how many of the calls have their source here.
	SourceCount int `json:"n_sourced,omitempty"`
}

// sourced counts p's calls whose source is in m.
func sourced(m viewmodel.Model, p viewmodel.Process) int {
	n := 0
	for _, c := range p.Calls {
		if m.Functions[c.Function].Source > 0 {
			n++
		}
	}
	return n
}

type headSource struct {
	viewmodel.SourceFile
	Lines omitted `json:"lines,omitempty"`
}

type conversationInside struct {
	Lifelines []viewmodel.Lifeline `json:"lifelines"`
	Steps     []partStep           `json:"steps"`
}

// partStep is a step with its stack as indices into the part's Frames.
type partStep struct {
	viewmodel.Step
	Stack []int `json:"stack"`
}

type threadInside struct {
	Entries []viewmodel.ThreadEntry `json:"entries"`
}

type processInside struct {
	Threads []viewmodel.ProcThread `json:"threads"`
	Files   []viewmodel.ProcFile   `json:"files"`
	Sockets []viewmodel.ProcSocket `json:"sockets"`
	Calls   []viewmodel.Call       `json:"calls,omitempty"`
}

type sourceInside struct {
	Lines []string `json:"lines,omitempty"`
}

// split is m as the head and the parts.
func split(m viewmodel.Model) (head, []*part) {
	h := head{Model: m, DNSLabels: m.DNSLabels(), Conversations: []headConversation{}, Threads: []headThread{},
		Processes: []headProcess{}, Parts: map[string][]int{}}
	if len(m.AppEdges) == 0 {
		h.Applications = m.Applications()
	}
	var p partition
	for _, c := range m.Conversations {
		h.Conversations = append(h.Conversations, headConversation{Conversation: c, StepCount: len(c.Steps)})
		size := 0
		for _, s := range c.Steps {
			size += stepSize(s)
		}
		in := p.room("conversations", size)
		in.Items = append(in.Items, conversationInside{c.Lifelines, in.steps(c.Steps)})
	}
	for _, t := range m.Threads {
		h.Threads = append(h.Threads, headThread{ThreadStory: t, EntryCount: len(t.Entries)})
		in := p.room("threads", 200*len(t.Entries))
		in.Items = append(in.Items, threadInside{t.Entries})
	}
	for _, x := range m.Processes {
		h.Processes = append(h.Processes, headProcess{Process: x, ThreadCount: len(x.Threads),
			FileCount: len(x.Files), SocketCount: len(x.Sockets), CallCount: len(x.Calls),
			SourceCount: sourced(m, x)})
		in := p.room("processes", 100*len(x.Threads)+150*len(x.Files)+300*len(x.Sockets)+90*len(x.Calls))
		in.Items = append(in.Items, processInside{x.Threads, x.Files, x.Sockets, x.Calls})
	}
	for _, x := range m.Sources {
		h.Sources = append(h.Sources, headSource{SourceFile: x})
		size := 0
		for _, l := range x.Lines {
			size += len(l) + 4
		}
		in := p.room("sources", size)
		in.Items = append(in.Items, sourceInside{x.Lines})
	}
	for list, starts := range p.starts {
		h.Parts[list] = starts // a map marshals with its keys sorted
	}
	return h, p.parts
}

// stepSize is about the bytes of s as JSON, its frames apart.
func stepSize(s viewmodel.Step) int {
	return 300 + len(s.Label) + len(s.Ref) + len(s.LastRef) + len(s.RunQuery) + 4*len(s.Stack)
}

// steps are ss with their frames in p's table.
func (p *part) steps(ss []viewmodel.Step) []partStep {
	out := make([]partStep, len(ss))
	for i, s := range ss {
		out[i] = partStep{Step: s, Stack: make([]int, len(s.Stack))}
		for k, f := range s.Stack {
			at, ok := p.frames[f]
			if !ok {
				at = len(p.Frames)
				p.Frames, p.frames[f] = append(p.Frames, f), at
			}
			out[i].Stack[k] = at
		}
	}
	return out
}

// partition cuts the lists into parts.
type partition struct {
	parts  []*part
	starts map[string][]int
	list   string
	count  int // items of list so far
	size   int // of the last part
}

// room is the part for the next item of list, of about size bytes: the
// last one, or a new one when that is full or another list's.
func (p *partition) room(list string, size int) *part {
	if p.starts == nil {
		p.starts = map[string][]int{}
	}
	if list != p.list {
		p.list, p.count, p.size = list, 0, 0
	}
	if p.count == 0 || p.size+size > partSize {
		p.parts = append(p.parts, &part{id: fmt.Sprintf("part-%s-%d", list, len(p.starts[list])), frames: map[string]int{}})
		p.starts[list] = append(p.starts[list], p.count)
		p.size = 0
	}
	p.count++
	p.size += size
	return p.parts[len(p.parts)-1]
}

// Model reads the model back out of a page Page wrote, its parts put
// together again: what the page shows is what model.json has. It is
// also how a recorded page (docs/examples/site) is written anew when
// the page changes.
func Model(page []byte) (viewmodel.Model, error) {
	var h head
	if err := readBlock(page, `id="model">`, &h); err != nil {
		return viewmodel.Model{}, err
	}
	m := h.Model
	m.Conversations, m.Threads, m.Processes = []viewmodel.Conversation{}, []viewmodel.ThreadStory{}, []viewmodel.Process{}
	for _, c := range h.Conversations {
		m.Conversations = append(m.Conversations, c.Conversation)
	}
	for _, t := range h.Threads {
		m.Threads = append(m.Threads, t.ThreadStory)
	}
	for _, p := range h.Processes {
		m.Processes = append(m.Processes, p.Process)
	}
	m.Sources = nil // absent from model.json when there is none
	for _, s := range h.Sources {
		m.Sources = append(m.Sources, s.SourceFile)
	}
	err := errors.Join(
		readParts(page, "conversations", h.Parts, len(m.Conversations), func(i int, in conversationInside, frames []string) error {
			steps, err := in.whole(frames)
			m.Conversations[i].Lifelines, m.Conversations[i].Steps = in.Lifelines, steps
			return err
		}),
		readParts(page, "threads", h.Parts, len(m.Threads), func(i int, in threadInside, _ []string) error {
			m.Threads[i].Entries = in.Entries
			return nil
		}),
		readParts(page, "processes", h.Parts, len(m.Processes), func(i int, in processInside, _ []string) error {
			m.Processes[i].Threads, m.Processes[i].Files, m.Processes[i].Sockets = in.Threads, in.Files, in.Sockets
			m.Processes[i].Calls = in.Calls
			return nil
		}),
		readParts(page, "sources", h.Parts, len(m.Sources), func(i int, in sourceInside, _ []string) error {
			m.Sources[i].Lines = in.Lines
			return nil
		}))
	return m, err
}

// readParts hands every item of list's parts to set, with its index in
// the list and its part's frames; there must be n.
func readParts[T any](page []byte, list string, starts map[string][]int, n int, set func(int, T, []string) error) error {
	at := 0
	for k, start := range starts[list] {
		var p struct {
			Frames []string `json:"frames"`
			Items  []T      `json:"items"`
		}
		if err := readBlock(page, fmt.Sprintf(`id="part-%s-%d">`, list, k), &p); err != nil {
			return err
		}
		if start != at || at+len(p.Items) > n {
			return fmt.Errorf("site: part %d of %s starts at %d with %d items; %d of %d were read",
				k, list, start, len(p.Items), at, n)
		}
		for _, x := range p.Items {
			if err := set(at, x, p.Frames); err != nil {
				return err
			}
			at++
		}
	}
	if at != n {
		return fmt.Errorf("site: the parts hold %d of %d %s", at, n, list)
	}
	return nil
}

// readBlock decodes the data block whose tag ends in open.
func readBlock(page []byte, open string, v any) error {
	_, rest, ok := bytes.Cut(page, []byte(open))
	data, _, closed := bytes.Cut(rest, []byte("</script>"))
	if !ok || !closed {
		return fmt.Errorf("site: the page has no block %s", open)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("site: block %s: %w", open, err)
	}
	return nil
}

// whole are the steps with their stacks' frames.
func (in conversationInside) whole(frames []string) ([]viewmodel.Step, error) {
	out := make([]viewmodel.Step, len(in.Steps))
	for i, s := range in.Steps {
		out[i] = s.Step
		out[i].Stack = make([]string, len(s.Stack))
		for k, f := range s.Stack {
			if f < 0 || f >= len(frames) {
				return nil, fmt.Errorf("site: a step names frame %d of %d", f, len(frames))
			}
			out[i].Stack[k] = frames[f]
		}
	}
	return out, nil
}
