// Package sampling decides how much of a busy host's plain traffic a
// session sends call by call (decision #86, docs/sampling.md): it parses the
// user's wishes (Policy) and moves the share down and up so that the event
// rate stays under a budget (Governor). It is plain arithmetic: the kernel
// side is internal/c/sample.c, the wiring internal/cli/sampling.go.
package sampling

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The flags' defaults.
const (
	DefaultMode = "auto"
	// DefaultBudget is events per second. It bounds the tracer's cost and,
	// more so, what the controller has to merge: at the budget all day a
	// host writes 173 million events, which a build reads in minutes
	// (decision #86).
	DefaultBudget = 2000
	DefaultAlways = "errors,slow=100ms"
)

// maxPorts bounds the ports a policy names (sample_port_map's entries).
const maxPorts = 256

// Policy is a session's sampling as the user asked for it. The zero value is
// off: every call is sent.
type Policy struct {
	// On is false for -sample off: the kernel's hooks are not even loaded.
	On bool
	// Net and File are the shares, 0 to 1, of the stream connections and
	// of the other descriptors' calls to send call by call. The governor
	// goes below them, never above.
	Net, File float64
	// Budget is how many events per second the governor allows; 0 leaves
	// the shares alone, and only the kernel's brake protects the ring.
	Budget float64
	// Errors and Slow are the held calls sent anyway: failed ones, and
	// those that took at least this long (0: none).
	Errors bool
	Slow   time.Duration
	// AlwaysPorts are sent whole at any share, NeverPorts summed always.
	AlwaysPorts, NeverPorts []uint16
}

// Parse reads the values of -sample, -sample-budget, -sample-always and
// -sample-never.
func Parse(mode string, budget int, always, never string) (Policy, error) {
	p := Policy{On: true, Net: 1, File: 1, Budget: float64(budget)}
	if budget < 0 {
		return Policy{}, fmt.Errorf("-sample-budget %d: want events per second, or 0 for no budget", budget)
	}
	if err := p.parseMode(mode); err != nil {
		return Policy{}, fmt.Errorf("-sample %q: %w", mode, err)
	}
	if err := p.parseAlways(always); err != nil {
		return Policy{}, fmt.Errorf("-sample-always %q: %w", always, err)
	}
	for _, item := range split(never) {
		port, ok := strings.CutPrefix(item, "port=")
		if !ok {
			return Policy{}, fmt.Errorf("-sample-never %q: %q: want port=N", never, item)
		}
		n, err := parsePort(port)
		if err != nil {
			return Policy{}, fmt.Errorf("-sample-never %q: %w", never, err)
		}
		p.NeverPorts = append(p.NeverPorts, n)
	}
	if n := len(p.AlwaysPorts) + len(p.NeverPorts); n > maxPorts {
		return Policy{}, fmt.Errorf("-sample-always and -sample-never name %d ports, at most %d", n, maxPorts)
	}
	if !p.On {
		return Policy{}, nil
	}
	return p, nil
}

// parseMode reads auto, off, a share for both classes, or one per class; a
// class not named stays whole.
func (p *Policy) parseMode(mode string) error {
	switch mode {
	case "off":
		p.On = false
		return nil
	case DefaultMode:
		return nil
	}
	items := split(mode)
	if len(items) == 0 {
		return errors.New("want auto, off, a share such as 10%, or net=10%,file=1%")
	}
	if len(items) == 1 && !strings.Contains(mode, "=") {
		share, err := parseShare(items[0])
		p.Net, p.File = share, share
		return err
	}
	for _, item := range items {
		class, value, _ := strings.Cut(item, "=")
		share, err := parseShare(value)
		if err != nil {
			return err
		}
		switch class {
		case "net":
			p.Net = share
		case "file":
			p.File = share
		default:
			return fmt.Errorf("%q: want net=SHARE or file=SHARE", item)
		}
	}
	return nil
}

func (p *Policy) parseAlways(always string) error {
	for _, item := range split(always) {
		key, value, _ := strings.Cut(item, "=")
		switch {
		case item == "none":
		case item == "errors":
			p.Errors = true
		case key == "slow":
			d, err := time.ParseDuration(value)
			if err != nil || d <= 0 {
				return fmt.Errorf("%q: want a duration such as slow=100ms", item)
			}
			p.Slow = d
		case key == "port":
			n, err := parsePort(value)
			if err != nil {
				return err
			}
			p.AlwaysPorts = append(p.AlwaysPorts, n)
		default:
			return fmt.Errorf("%q: want errors, slow=DURATION, port=N or none", item)
		}
	}
	return nil
}

// split cuts a comma-separated list, leaving out empty items.
func split(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}

// parseShare reads a percentage. The sign is required: 1 could mean one
// percent or everything.
func parseShare(s string) (float64, error) {
	digits, ok := strings.CutSuffix(s, "%")
	v, err := strconv.ParseFloat(digits, 64)
	if !ok || err != nil || math.IsNaN(v) || v < 0 || v > 100 {
		return 0, fmt.Errorf("%q: want a share from 0%% to 100%%", s)
	}
	return v / 100, nil
}

func parsePort(s string) (uint16, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("port %q: want 1 to 65535", s)
	}
	return uint16(n), nil
}

// Threshold is share as the kernel compares it: a part of 2^32, and all
// bits set for everything (IORMESH_SAMPLE_ALL, internal/c/maps.h).
func Threshold(share float64) uint32 {
	if share >= 1 {
		return math.MaxUint32
	}
	return uint32(max(share, 0) * (1 << 32))
}
