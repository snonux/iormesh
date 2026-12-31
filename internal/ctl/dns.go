package ctl

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/k8sname"
	"git.buetow.org/iormesh/internal/servicedb"
	"git.buetow.org/iormesh/internal/viewmodel"
)

func addDNSFlag(fs *flag.FlagSet, f *buildFlags) {
	fs.BoolVar(&f.resolveDNS, "resolve-dns", true,
		"send peer IPs to the local resolver for display names (cached beside -db, -resolve-dns=false skips both)")
}

// Reverse DNS is a display hint only (#97). Query each distinct remote
// address once, busiest first. A local address belongs to the traced host,
// which may have a completely different resolver.
func dnsPeers(endpoints []servicedb.Endpoint, destinations []servicedb.Destination, processes []viewmodel.Process) []string {
	counts := make(map[string]int64)
	for _, e := range endpoints {
		ip, err := netip.ParseAddr(e.IP)
		if err == nil && e.Host == "" && ip.Zone() == "" && ip.Unmap().IsGlobalUnicast() {
			counts[ip.Unmap().String()] += e.Conns
		}
	}
	for _, d := range destinations {
		if d.CallerIP == "" {
			continue
		}
		ip, err := netip.ParseAddr(d.CallerIP)
		if err == nil && ip.Zone() == "" && ip.Unmap().IsGlobalUnicast() {
			counts[ip.Unmap().String()] += d.Conns
		}
	}
	// Incoming sockets also expose clients absent from the service
	// database. Process samples should not inflate the service counts.
	for _, p := range processes {
		for _, s := range p.Sockets {
			ap, err := netip.ParseAddrPort(s.Remote)
			if err == nil && ap.Addr().Zone() == "" && ap.Addr().Unmap().IsGlobalUnicast() {
				ip := ap.Addr().Unmap().String()
				counts[ip] = max(counts[ip], 1)
			}
		}
	}
	peers := make([]string, 0, len(counts))
	for ip := range counts {
		peers = append(peers, ip)
	}
	slices.SortFunc(peers, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a, b))
	})
	return peers
}

type dnsAnswer struct {
	Name  string    `json:"name"`
	Until time.Time `json:"until"`
}

const (
	dnsLimit = 8192
	dnsTTL   = time.Hour
	dnsMiss  = 5 * time.Minute
	dnsRetry = 30 * time.Second
)

// Validate cached names as well as replies. Choose the same name if
// several PTR records come back in a different order.
func dnsName(names []string) string {
	best := ""
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSuffix(raw, "."))
		if name == "" || len(name) > 253 || (best != "" && name >= best) {
			continue
		}
		valid := true
		for label := range strings.SplitSeq(name, ".") {
			if !k8sname.Label(label) {
				valid = false
				break
			}
		}
		if valid {
			best = name
		}
	}
	return best
}

type reverseDNS struct {
	lookup            func(context.Context, string) ([]string, error)
	interval, backoff time.Duration
}

// One initial attempt and one delayed retry for transient failures.
// Never turn an exhausted build budget into a cached negative answer.
func (r reverseDNS) query(ctx context.Context, ip string) dnsAnswer {
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return dnsAnswer{}
			case <-time.After(r.backoff):
			}
		}
		call, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
		names, err := r.lookup(call, ip)
		cancel()
		if ctx.Err() != nil {
			return dnsAnswer{}
		}
		if name := dnsName(names); name != "" {
			return dnsAnswer{name, time.Now().Add(dnsTTL)}
		}
		var de *net.DNSError
		if errors.As(err, &de) && de.IsNotFound {
			return dnsAnswer{"", time.Now().Add(dnsMiss)}
		}
	}
	return dnsAnswer{"", time.Now().Add(dnsRetry)}
}

func readDNSCache(path string) (map[string]dnsAnswer, error) {
	out := make(map[string]dnsAnswer)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer func() { _ = f.Close() }()
	var stored map[string]dnsAnswer
	if err := json.NewDecoder(io.LimitReader(f, 4<<20)).Decode(&stored); err != nil {
		return out, err
	}
	now := time.Now()
	for ip, a := range stored {
		if a.Until.After(now) && !a.Until.After(now.Add(dnsTTL)) &&
			dnsName([]string{a.Name}) == a.Name && len(out) < dnsLimit {
			out[ip] = a
		}
	}
	return out, nil
}

// Share the rate limit between concurrent builds of the same database.
// A second builder can use the last atomic snapshot without waiting.
func (r reverseDNS) resolve(ctx context.Context, db string, peers []string) (map[string]string, error) {
	return r.lookupPeers(ctx, db, peers, false)
}

func (r reverseDNS) lookupPeers(ctx context.Context, db string, peers []string, retry bool) (map[string]string, error) {
	names := make(map[string]string)
	if len(peers) == 0 {
		return names, nil
	}
	path := db + ".rdns.json"
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return names, err
	}
	defer func() { _ = lock.Close() }()
	lockErr := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	cache, readErr := readDNSCache(path)
	var pending []string
	for _, ip := range peers {
		if a, ok := cache[ip]; !ok || retry && a.Name == "" {
			delete(cache, ip)
			pending = append(pending, ip)
		} else if a.Name != "" {
			names[ip] = a.Name
		}
	}
	if lockErr != nil || len(pending) == 0 {
		return names, errors.Join(lockErr, readErr)
	}
	changed := false
	for i, ip := range pending {
		if len(cache) >= dnsLimit || ctx.Err() != nil {
			break
		}
		if i > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(r.interval):
			}
			if ctx.Err() != nil {
				break
			}
		}
		a := r.query(ctx, ip)
		if a.Until.IsZero() {
			break
		}
		cache[ip], changed = a, true
		if a.Name != "" {
			names[ip] = a.Name
		}
	}
	if !changed {
		return names, readErr
	}
	data, err := json.Marshal(cache)
	if err == nil {
		err = writeFileAtomic(path, data)
	}
	return names, errors.Join(readErr, err)
}

func resolvePeers(ctx context.Context, e env, db string, endpoints []servicedb.Endpoint, destinations []servicedb.Destination, processes []viewmodel.Process) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r := reverseDNS{e.lookupAddr, 100 * time.Millisecond, 250 * time.Millisecond}
	peers := dnsPeers(endpoints, destinations, processes)
	names, err := r.resolve(ctx, db, peers)
	if err != nil {
		_, _ = fmt.Fprintf(e.stderr, "iormeshctl: reverse DNS cache: %s\n", errText(err))
	}
	_, _ = fmt.Fprintf(e.stderr, "reverse DNS: names for %d of %d peer addresses\n", len(names), len(peers))
	return names
}
