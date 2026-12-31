package correlate

import "git.buetow.org/iormesh/internal/schema"

// Keep auth separate from HTTP accounting. Only use the held-thread
// fallback when the scope supplied neither endpoint.
func (j *JavaJoin) authEvent(h pendingHTTP, ev schema.Event) (schema.Event, error) {
	v, r := h.v, h.rec
	ev.Event, ev.Auth = schema.KindAuth, h.auth
	ev.Auth.Path = j.policy.URL(ev.Auth.Path)
	j.span(&ev, r)
	if r.Local != "" || r.Remote != "" {
		ev.ConnID = j.conns.lookup(v.pid, r.Local, r.Remote)
	} else if ev.LatencyNS > 0 && platform(v, r) {
		ev.ConnID = j.conns.authSocket(v.pid, ev.TID, ev.BootNS, h.boot)
	}
	j.stats.Auth++
	if ev.ConnID == "" {
		j.stats.AuthNoConn++
	}
	stack, err := j.stack(v, r.StackID)
	if err == nil && stack != nil {
		ev.Attribution, ev.Java = schema.AttributionJava, j.httpJava(v, r, ev.TID, stack)
	}
	return ev, err
}

// An addressless identity scope has no ends for HTTP's byThread
// to validate. Require exactly one observed TCP data socket across
// the whole interval. A truncated history cannot prove uniqueness.
func (x *connIndex) authSocket(pid, tid uint32, from, to uint64) string {
	calls := x.io[threadKey{pid, tid}]
	if len(calls) >= threadIOKeep && calls[0].end >= from {
		return ""
	}
	found := ""
	for _, c := range calls {
		if !c.data || c.end < from || c.end > to {
			continue
		}
		if found != "" && c.conn != found {
			return ""
		}
		found = c.conn
	}
	return found
}
