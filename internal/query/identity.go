package query

import (
	"encoding/json"
	"strconv"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/servicedb"
	"git.buetow.org/iormesh/internal/termsafe"
)

// Keep only counts per principal and merged connection. Prefer the
// server's view before applying scheme or outcome filters.
type authCounts map[string]map[servicedb.Identity]int64

func (a authCounts) add(ev *schema.Event) {
	e := ev.Auth
	if e == nil {
		return
	}
	key := servicedb.Identity{Type: e.Type, Outcome: e.Outcome, User: e.User, Subject: e.Subject, Direction: e.Direction, Missing: e.Missing}
	if ev.ConnID == "" {
		key.Process = ev.HostID + "/" + ev.Comm + "[" + strconv.FormatUint(uint64(ev.PID), 10) + "]"
	}
	if a[ev.ConnID] == nil {
		a[ev.ConnID] = map[servicedb.Identity]int64{}
	}
	a[ev.ConnID][key]++
}

func (a authCounts) write(out *cappedWriter, f Filter) error {
	var rows []servicedb.Identity
	for conn, group := range a {
		incoming := false
		for r := range group {
			if r.Direction == "in" && conn != "" {
				incoming = true
				break
			}
		}
		for r, n := range group {
			if incoming && r.Direction == "out" || f.AuthType != "" && r.Type != f.AuthType || f.AuthOutcome != "" && r.Outcome != f.AuthOutcome {
				continue
			}
			r.Calls = n
			rows = append(rows, r)
		}
	}
	for _, row := range servicedb.CombineIdentity(rows) {
		line, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if err := out.line(termsafe.JSON(append(line, '\n'))); err != nil {
			return err
		}
	}
	return nil
}
