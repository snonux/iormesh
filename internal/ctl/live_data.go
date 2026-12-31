package ctl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/iormesh/internal/site"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// Only exact remote IP:port pairs seen in the current model can be
// named. Scoped addresses must never create a global rule.
func observedEndpoints(m viewmodel.Model) map[string]bool {
	out := map[string]bool{}
	for _, edge := range m.Applications() {
		for _, t := range edge.Targets {
			ap, err := netip.ParseAddrPort(t.Address)
			if err == nil && ap.Port() != 0 && ap.Addr().Zone() == "" && ap.Addr().Unmap().IsGlobalUnicast() {
				out[t.Address] = true
			}
		}
	}
	return out
}

func (l *liveController) validateEndpoint(a liveAction) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.Revision != l.state.Revision || !l.endpoints[a.Target] {
		return errors.New("select an observed remote endpoint in the latest mesh")
	}
	if a.Action == "dns" && !l.cfg.resolveDNS {
		return errors.New("DNS is disabled")
	}
	if a.Action == "name" && (len(a.Label) > 120 || strings.TrimSpace(a.Label) == "" || safe(a.Label) != a.Label) {
		return errors.New("enter a printable service name of up to 120 bytes")
	}
	return nil
}

func (l *liveController) editEndpoint(ctx context.Context, a liveAction, out io.Writer) error {
	if err := l.validateEndpoint(a); err != nil {
		return err
	}
	ap, err := netip.ParseAddrPort(a.Target)
	if err != nil {
		return err
	}
	db := l.cfg.db
	e := l.backend.e
	if db == "" {
		if db, err = e.servicedb(); err != nil {
			return err
		}
	}
	if a.Action == "name" {
		args := []string{"services", "name", "-db", db, "-port", strconv.Itoa(int(ap.Port())), "--", ap.Addr().String(), a.Label}
		if l.backend.Run(ctx, args, "", out, out) != 0 {
			return errors.New("could not save the naming rule")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ip := ap.Addr().Unmap().String()
	r := reverseDNS{e.lookupAddr, 100 * time.Millisecond, 250 * time.Millisecond}
	names, err := r.lookupPeers(ctx, db, []string{ip}, true)
	if err != nil {
		return err
	}
	if names[ip] == "" {
		return errors.New("no DNS name returned, keeping the address")
	}
	_, _ = fmt.Fprintf(out, "%s → %s\n", safe(ip), safe(names[ip]))
	return nil
}

var savedRun = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{12}$`)

// A history request can read only a generated sibling of this project's
// current site. Never serve a saved page's executable script or CSS.
func (l *liveController) history(w http.ResponseWriter, path, dir string, s liveSnapshot, page []byte) {
	w.Header().Set("Content-Type", "application/json")
	if path == "data" {
		w.Header().Set("X-Revision", strconv.FormatUint(s.Revision, 10))
		site.WriteLiveData(w, page)
		return
	}
	if s.Revision == 0 {
		_, _ = io.WriteString(w, "[]")
		return
	}
	root := filepath.Dir(dir)
	if path == "history" {
		entries, err := os.ReadDir(root)
		if err != nil {
			http.Error(w, "history unavailable", 404)
			return
		}
		ids := []string{}
		for i := len(entries) - 1; i >= 0 && len(ids) < 100; i-- {
			if entries[i].IsDir() && savedRun.MatchString(entries[i].Name()) {
				ids = append(ids, entries[i].Name())
			}
		}
		slices.Reverse(ids)
		_ = json.NewEncoder(w).Encode(ids)
		return
	}
	id := strings.TrimPrefix(path, "history/")
	if !savedRun.MatchString(id) {
		http.Error(w, "unknown build", 404)
		return
	}
	info, err := os.Lstat(filepath.Join(root, id))
	if err != nil || !info.IsDir() {
		http.Error(w, "unknown build", 404)
		return
	}
	f, err := os.OpenInRoot(filepath.Join(root, id), site.IndexName)
	if err != nil {
		http.Error(w, "build unavailable", 404)
		return
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "cannot read build", 500)
		return
	}
	site.WriteLiveData(w, data)
}

// A named workspace holds presentation only. Its file is private, scoped
// by the controller's registry and projects and independent of browser port.
type workspace struct {
	Name     string
	Settings json.RawMessage
}

func (l *liveController) workspaces(w http.ResponseWriter, r *http.Request) {
	l.files.Lock()
	defer l.files.Unlock()
	dir := l.cfg.builds
	var err error
	if dir == "" {
		dir, err = l.backend.e.builds()
	}
	if err != nil || dir == "" {
		http.Error(w, "no workspace directory", 500)
		return
	}
	key := sha256.Sum256([]byte(l.cfg.registry + "\x00" + l.cfg.store + "\x00" + l.cfg.projects.String()))
	path := filepath.Join(dir, fmt.Sprintf(".workspaces-%x.json", key[:12]))
	all := []workspace{}
	data, err := os.ReadFile(path)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || json.Unmarshal(data, &all) != nil) {
		http.Error(w, "cannot read saved workspaces", 500)
		return
	}
	if r.Method == http.MethodPost {
		var item workspace
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&item) != nil || dec.Decode(new(any)) != io.EOF || len(item.Name) > 80 || strings.TrimSpace(item.Name) == "" || safe(item.Name) != item.Name || len(item.Settings) > 0 && item.Settings[0] != '{' {
			http.Error(w, "invalid workspace", 400)
			return
		}
		all = slices.DeleteFunc(all, func(x workspace) bool { return x.Name == item.Name })
		if len(item.Settings) > 0 {
			all = append(all, item)
		}
		if len(all) > 20 {
			http.Error(w, "remove a workspace before saving another", 400)
			return
		}
		data, err = json.Marshal(all)
		if err != nil || os.MkdirAll(dir, 0700) != nil || writeFileAtomic(path, data) != nil {
			http.Error(w, "could not save workspace", 500)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(all)
}
