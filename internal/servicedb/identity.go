package servicedb

import (
	"cmp"
	"slices"
	"strconv"

	"git.buetow.org/iormesh/internal/schema"
)

// Identity is an observed account on one side of a connection. Process
// identifies the source of evidence with no connection. Keep names in
// the selected build only, outside the long-lived service database.
type Identity struct {
	Type      string `json:"type,omitempty"`
	Outcome   string `json:"outcome"`
	User      string `json:"user,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Direction string `json:"direction"`
	Missing   string `json:"missing,omitempty"`
	Process   string `json:"process,omitempty"`
	Calls     int64  `json:"calls"`
}
type identities map[Identity]int64

func (a *identities) add(ev *schema.Event, unlinked bool) {
	if *a == nil {
		*a = identities{}
	}
	e := ev.Auth
	key := Identity{Type: e.Type, Outcome: e.Outcome, User: e.User, Subject: e.Subject, Direction: e.Direction, Missing: e.Missing}
	if unlinked {
		key.Process = ev.HostID + "/" + ev.Comm + "[" + strconv.FormatUint(uint64(ev.PID), 10) + "]"
	}
	(*a)[key]++
}

func (a identities) sorted() []Identity {
	var out []Identity
	for k, n := range a {
		k.Calls = n
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b Identity) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Outcome, b.Outcome), cmp.Compare(a.User, b.User), cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Direction, b.Direction), cmp.Compare(a.Missing, b.Missing), cmp.Compare(a.Process, b.Process))
	})
	return out
}

// CombineIdentity sums matching rows without joining unrelated subjects.
func CombineIdentity(rows []Identity) []Identity {
	a := identities{}
	for _, r := range rows {
		n := r.Calls
		r.Calls = 0
		a[r] += n
	}
	return a.sorted()
}

func preferred(accs []*connAcc) []Identity {
	var in, out identities
	for _, a := range accs {
		if a == nil {
			continue
		}
		for k, n := range a.auth {
			dst := &in
			if k.Direction == "out" {
				dst = &out
			}
			if *dst == nil {
				*dst = identities{}
			}
			(*dst)[k] += n
		}
	}
	if len(in) > 0 {
		return in.sorted()
	}
	return out.sorted()
}

type identityKey struct {
	client   client
	endpoint epKey
	server   End
	caller   string
}

type coverage struct {
	rows []Identity
	seen int64
}

// ApplyIdentities uses the same dimensions as clientRows. A changed
// historical name cannot shift an identity onto a different endpoint.
func ApplyIdentities(ds []Destination, observed []Observation) {
	var groups map[identityKey]*coverage
	for _, o := range observed {
		if len(o.Identities) == 0 || !o.Endpoint.IsValid() {
			continue
		}
		if groups == nil {
			groups = map[identityKey]*coverage{}
		}
		ip := o.Endpoint.Addr().String()
		k := identityKey{client: client{o.Client.Host, o.Client.Project, o.Client.App, o.Client.Comm}, endpoint: epKey{o.Hostname, ip, o.Endpoint.Port(), EndpointHost(ip, o.Host)}, server: o.Server}
		k.server.ConnID = ""
		if o.Role == RoleServer && o.CallerIP.IsValid() && !o.CallerIP.IsUnspecified() {
			k.caller = o.CallerIP.Unmap().String()
		}
		if groups[k] == nil {
			groups[k] = &coverage{}
		}
		g := groups[k]
		g.rows = append(g.rows, o.Identities...)
		if slices.ContainsFunc(o.Identities, func(i Identity) bool { return i.User != "" || i.Subject != "" }) {
			g.seen++
		}
	}
	for i := range ds {
		d := &ds[i]
		if g := groups[d.key]; g != nil {
			d.Identities = CombineIdentity(g.rows)
			d.Identified = g.seen
		}
		d.key = identityKey{}
	}
}
