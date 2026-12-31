package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/tui"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// The TUI owns the form language. The browser submits field values, never
// an argv or a shell line. Execution is a separate, smaller allowlist.
type webForm struct {
	tui.Command
	Defaults tui.Values
}

type formRequest struct {
	Mode, Name string
	Values     tui.Values
	Checked    int64
}

func (l *liveController) forms() []webForm {
	var forms []webForm
	for _, c := range tuiCommands() {
		v := tui.Values{}
		for _, f := range c.Fields {
			switch {
			case f.Flag == "project" && f.Kind == tui.Words:
				for _, project := range l.cfg.projects {
					v["project"] = strings.TrimSpace(v["project"] + " " + viewmodel.ShellWord(project))
				}
			case f.Flag == "project" && len(l.cfg.projects) == 1:
				v["project"] = l.cfg.projects[0]
			case f.Flag == "resolve-dns" && !l.cfg.resolveDNS:
				v[f.Flag] = "false"
			case f.Kind == tui.Choice && f.Required:
				v[f.Label] = f.Choices[0]
			}
		}
		forms = append(forms, webForm{c, v})
	}
	return forms
}

func (l *liveController) formPaths(name string) map[string]string {
	paths := map[string]string{"store": l.cfg.store, "db": l.cfg.db, "builds": l.cfg.builds,
		"registry": l.cfg.registry, "routes": l.cfg.routes, "dist": l.cfg.dist, "key": l.cfg.key}
	if name == "sign" || name == "keygen" {
		delete(paths, "key")
	}
	return paths
}

func (l *liveController) prepareForm(r formRequest) (webForm, []string, error) {
	for _, f := range l.forms() {
		if strings.Join(f.Name, " ") != r.Name {
			continue
		}
		paths := l.formPaths(r.Name)
		known := 0
		for _, field := range f.Fields {
			k := field.Flag
			if k == "" {
				k = field.Label
			}
			value, set := r.Values[k]
			if !set {
				continue
			}
			known++
			if field.Kind == tui.Secret || safe(value) != value || len(value) > 4096 ||
				field.Kind == tui.Bool && value != "true" && value != "false" ||
				field.Kind == tui.Choice && !slices.Contains(field.Choices, value) {
				return f, nil, errors.New("invalid or private field")
			}
		}
		if known != len(r.Values) {
			return f, nil, errors.New("unknown field")
		}
		for _, field := range f.Fields {
			if p := paths[field.Flag]; p != "" && r.Values[field.Flag] == "" {
				r.Values[field.Flag] = p
			}
		}
		args, err := f.Args(r.Values)
		return f, args, err
	}
	return webForm{}, nil, errors.New("unknown command")
}

// Direct operations with fixed arguments must account for every supplied
// field. New options default to review until their behavior is implemented.
func (l *liveController) routeForm(r formRequest, f webForm, args []string) string {
	if r.Name == "live" || r.Name == "tui" {
		return "shell"
	}
	if !l.formScope(r, f) {
		return "draft"
	}
	switch r.Name {
	case "status", "refresh", "build":
		if l.fixedOptions(r, f) {
			if r.Name == "status" {
				return "check"
			}
			return r.Name
		}
	case "deploy", "collect":
		if l.fixedOptions(r, f, "Hosts", "project") && l.formHost(r.Values) {
			return r.Name
		}
	case "help":
		if !helpTopic(args[1:]) {
			return "shell"
		}
		return "read"
	default:
		if l.readForm(r) {
			return "read"
		}
	}
	return "draft"
}

func (l *liveController) formScope(r formRequest, f webForm) bool {
	for k, path := range l.formPaths(r.Name) {
		if v := r.Values[k]; v != "" && v != path {
			return false
		}
	}
	project := r.Values["project"]
	if project == f.Defaults["project"] {
		return true
	}
	switch r.Name {
	case "services list", "services edges", "deploy", "collect":
		return project != "" && (len(l.cfg.projects) == 0 || slices.Contains(l.cfg.projects, project))
	}
	return false
}

func (l *liveController) fixedOptions(r formRequest, f webForm, allowed ...string) bool {
	paths := l.formPaths(r.Name)
	for k, v := range r.Values {
		if _, path := paths[k]; !path && !slices.Contains(allowed, k) && v != f.Defaults[k] {
			return false
		}
	}
	for k, v := range f.Defaults {
		if !slices.Contains(allowed, k) && r.Values[k] != v {
			return false
		}
	}
	return true
}

func (l *liveController) formHost(v tui.Values) bool {
	s, _, _ := l.snapshot()
	return slices.ContainsFunc(s.Hosts, func(h tui.Host) bool {
		return !h.Pod && h.Target == v["Hosts"] && h.Project == v["project"] && viewmodel.ShellWord(h.Target) == h.Target
	})
}

func helpTopic(words []string) bool {
	if len(words) == 0 || slices.Equal(words, []string{"all"}) {
		return true
	}
	for _, c := range tuiCommands() {
		if c.Name[0] != "help" && slices.Equal(c.Name, words) {
			return true
		}
	}
	return false
}

func (l *liveController) readForm(r formRequest) bool {
	v := r.Values
	switch r.Name {
	case "version", "completion", "query":
		return true
	case "show":
		return !strings.HasPrefix(strings.TrimSpace(v["Which one"]), "-") && v["namespace"] == "" && v["windowed"] == ""
	case "list", "services rules":
		return len(l.cfg.projects) == 0
	case "services list", "services edges":
		return len(l.cfg.projects) == 0 || slices.Contains(l.cfg.projects, v["project"])
	case "prune":
		return v["apply"] == ""
	}
	return false
}

func (l *liveController) formHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(l.forms())
		return
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	req := formRequest{}
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Values == nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	f, args, err := l.prepareForm(req)
	if err != nil {
		http.Error(w, errText(err), http.StatusBadRequest)
		return
	}
	mode := l.routeForm(req, f, args)
	if req.Mode == "preview" {
		_ = json.NewEncoder(w).Encode(struct{ Mode, Line string }{mode, tui.Preview(args)})
		return
	}
	if req.Mode != mode || mode == "shell" {
		http.Error(w, "review this command again", http.StatusConflict)
		return
	}
	switch mode {
	case "draft":
		err = l.offerDraft(f.Name, req.Values)
	case "read":
		err = l.enqueue(liveTask{ctx: ctx, source: "Web", title: req.Name, readArgs: args, action: liveAction{Action: "read", Target: req.Name}})
	default:
		err = l.start(ctx, liveAction{Action: mode, Checked: req.Checked, Target: req.Values["Hosts"], Project: req.Values["project"]}, "Web")
	}
	if err != nil {
		http.Error(w, errText(err), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (l *liveController) offerDraft(name []string, v tui.Values) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.state.Terminal {
		return errors.New("use tui -web for terminal review")
	}
	if l.state.Draft != "" {
		return errors.New("review or dismiss the pending form in the terminal first")
	}
	l.state.DraftID++
	l.state.Draft = strings.Join(name, " ")
	l.draft = v
	l.signal()
	return nil
}

// TakeDraft is called only from the terminal. Opening the form consumes
// the draft. The local operator can edit, discard or run it as usual.
func (l *liveController) TakeDraft(id uint64) ([]string, tui.Values) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id != l.state.DraftID || l.state.Draft == "" {
		return nil, nil
	}
	name, v := strings.Fields(l.state.Draft), l.draft
	l.state.Draft, l.draft = "", nil
	l.signal()
	return name, v
}
