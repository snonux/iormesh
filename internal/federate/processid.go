package federate

import "git.buetow.org/iormesh/internal/schema"

// processIDs names processes as schema.ProcessNodeID does and remembers
// the names: a merge asks for one per event in each of its passes, and a
// trace has a few processes and millions of events. The zero value is
// ready to use, by one goroutine.
type processIDs struct {
	ids      map[processKey]string
	last     processKey
	lastName string
}

type processKey struct {
	host string
	inc  uint64
	pid  uint32
}

func (p *processIDs) of(host string, pid uint32, inc uint64) string {
	k := processKey{host: host, pid: pid, inc: inc}
	if k == p.last && p.lastName != "" {
		return p.lastName
	}
	id, ok := p.ids[k]
	if !ok {
		if p.ids == nil {
			p.ids = map[processKey]string{}
		}
		id = schema.ProcessNodeID(host, pid, inc)
		p.ids[k] = id
	}
	p.last, p.lastName = k, id
	return id
}
