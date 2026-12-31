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

// A change to a local path, the project set or an advanced host option
// always goes to local review. Never pass user-supplied flags as arguments.
func (l *liveController) routeForm(r formRequest, f webForm, args []string) string {
	v := r.Values
	if r.Name == "live" || r.Name == "tui" {
		return "shell"
	}
	if v["project"] != f.Defaults["project"] {
		if !(strings.HasPrefix(r.Name, "services ") || r.Name == "deploy" || r.Name == "collect") || v["project"] == "" || len(l.cfg.projects) > 0 && !slices.Contains(l.cfg.projects, v["project"]) {
			return "draft"
		}
	}
	for k, p := range l.formPaths(r.Name) {
		if v[k] != "" && v[k] != p {
			return "draft"
		}
	}
	switch r.Name {
	case "version", "completion", "query":
		return "read"
	case "help":
		if len(args) == 1 || len(args) == 2 && args[1] == "all" {
			return "read"
		}
		for _, c := range tuiCommands() {
			if slices.Equal(c.Name, args[1:]) && c.Name[0] != "help" {
				return "read"
			}
		}
		return "shell"
	case "show":
		if !strings.HasPrefix(strings.TrimSpace(v["Which one"]), "-") && v["namespace"] == "" && v["windowed"] == "" {
			return "read"
		}
	case "list", "services rules":
		if len(l.cfg.projects) == 0 {
			return "read"
		}
	case "services list", "services edges":
		if len(l.cfg.projects) == 0 || slices.Contains(l.cfg.projects, v["project"]) {
			return "read"
		}
	case "prune":
		if v["apply"] == "" {
			return "read"
		}
	case "status", "refresh", "build":
		for _, k := range []string{"Hosts", "context", "namespace", "last", "from", "to"} {
			if v[k] != "" {
				return "draft"
			}
		}
		if v["resolve-dns"] != f.Defaults["resolve-dns"] {
			return "draft"
		}
		if r.Name == "status" {
			return "check"
		}
		return r.Name
	case "deploy", "collect":
		for _, k := range []string{"all", "restart", "context", "namespace", "image", "at-once", "attach-timeout", "selinux-type", "selinux-level"} {
			if v[k] != "" {
				return "draft"
			}
		}
		s, _, _ := l.snapshot()
		for _, h := range s.Hosts {
			if !h.Pod && h.Target == v["Hosts"] && h.Project == v["project"] && viewmodel.ShellWord(h.Target) == h.Target {
				return r.Name
			}
		}
	}
	return "draft"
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
		http.Error(w, "invalid form", 400)
		return
	}
	f, args, err := l.prepareForm(req)
	if err != nil {
		http.Error(w, errText(err), 400)
		return
	}
	mode := l.routeForm(req, f, args)
	if req.Mode == "preview" {
		_ = json.NewEncoder(w).Encode(struct{ Mode, Line string }{mode, tui.Preview(args)})
		return
	}
	if req.Mode != mode || mode == "shell" {
		http.Error(w, "review this command again", 409)
		return
	}
	switch mode {
	case "draft":
		err = l.offerDraft(f.Name, req.Values)
	case "read":
		err = l.enqueue(liveTask{ctx: ctx, source: "Web", title: req.Name, readArgs: args, action: liveAction{Action: "read", Target: req.Name}})
	default:
		err = l.start(ctx, liveAction{Action: mode, Checked: req.Checked, Target: req.Values["Hosts"], Project: req.Values["project"]}, false)
	}
	if err != nil {
		http.Error(w, errText(err), 409)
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
