package viewmodel

import (
	"net"
	"net/netip"
	"strconv"
)

// DNSLabels projects the model's IP hints onto literal endpoint labels
// once per viewer. A scoped address, a recorded hostname and a service
// chosen by a naming rule or a project always keep their own spelling.
func (m Model) DNSLabels() map[string]string {
	if len(m.DNSNames) == 0 {
		return nil
	}
	labels := make(map[string]string)
	add := func(addr string) {
		ap, err := netip.ParseAddrPort(addr)
		if err == nil && ap.Addr().Zone() == "" {
			if name := m.DNSNames[ap.Addr().Unmap().String()]; name != "" {
				labels[addr] = net.JoinHostPort(name, strconv.Itoa(int(ap.Port())))
			}
		}
	}
	for _, s := range m.Services {
		for _, addr := range s.Endpoints {
			add(addr)
		}
	}
	for _, p := range m.Processes {
		for _, s := range p.Sockets {
			add(s.Remote)
		}
	}
	for _, e := range m.AppEdges {
		for _, t := range e.Targets {
			add(t.Address)
		}
	}
	for _, s := range m.Services {
		if s.Named || s.ByProject {
			delete(labels, s.Name)
		}
	}
	return labels
}
