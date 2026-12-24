package sampling

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	on := Policy{On: true, Net: 1, File: 1, Budget: DefaultBudget, Errors: true, Slow: 100 * time.Millisecond}
	with := func(change func(*Policy)) Policy {
		p := on
		change(&p)
		return p
	}
	for _, tc := range []struct {
		name, mode, always, never string
		budget                    int
		want                      Policy
	}{
		{"defaults", DefaultMode, DefaultAlways, "", DefaultBudget, on},
		{"off", "off", DefaultAlways, "port=1", DefaultBudget, Policy{}},
		{"one share", "10%", DefaultAlways, "", DefaultBudget,
			with(func(p *Policy) { p.Net, p.File = 0.1, 0.1 })},
		{"a share per class", "net=50%,file=0%", DefaultAlways, "", DefaultBudget,
			with(func(p *Policy) { p.Net, p.File = 0.5, 0 })},
		{"an unnamed class stays whole", "file=1%", DefaultAlways, "", DefaultBudget,
			with(func(p *Policy) { p.File = 0.01 })},
		{"brake only", DefaultMode, DefaultAlways, "", 0, with(func(p *Policy) { p.Budget = 0 })},
		{"nothing kept", DefaultMode, "none", "", DefaultBudget,
			with(func(p *Policy) { p.Errors, p.Slow = false, 0 })},
		{"ports", DefaultMode, "errors, slow=2s, port=5432", "port=9100,port=9090", DefaultBudget,
			with(func(p *Policy) {
				p.Slow, p.AlwaysPorts, p.NeverPorts = 2*time.Second, []uint16{5432}, []uint16{9100, 9090}
			})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.mode, tc.budget, tc.always, tc.never)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, %v\nwant %+v", got, err, tc.want)
			}
		})
	}
}

func TestParseRefuses(t *testing.T) {
	for _, tc := range []struct {
		mode, always, never string
		budget              int
		names               string
	}{
		{"", "", "", 1, "-sample "},
		{"10", "", "", 1, "0% to 100%"},
		{"101%", "", "", 1, "0% to 100%"},
		{"-1%", "", "", 1, "0% to 100%"},
		{"NaN%", "", "", 1, "0% to 100%"},
		{"disk=1%", "", "", 1, "net=SHARE"},
		{"net=1%,file", "", "", 1, "0% to 100%"},
		{"auto", "", "", -1, "-sample-budget"},
		{"auto", "slow", "", 1, "slow=100ms"},
		{"auto", "slow=-1s", "", 1, "slow=100ms"},
		{"auto", "port=0", "", 1, "1 to 65535"},
		{"auto", "latency", "", 1, "-sample-always"},
		{"auto", "", "errors", 1, "-sample-never"},
		{"auto", "", "port=70000", 1, "1 to 65535"},
		{"auto", "", strings.Repeat("port=1,", maxPorts+1), 1, "at most 256"},
	} {
		_, err := Parse(tc.mode, tc.budget, tc.always, tc.never)
		if err == nil || !strings.Contains(err.Error(), tc.names) {
			t.Errorf("%+v: error %v, want one naming %q", tc, err, tc.names)
		}
	}
}

func TestThreshold(t *testing.T) {
	for share, want := range map[float64]uint32{0: 0, 0.5: 1 << 31, 1: math.MaxUint32, 0.01: 42949672} {
		if got := Threshold(share); got != want {
			t.Errorf("Threshold(%v) = %d, want %d", share, got, want)
		}
	}
}

// load plays a host whose traffic the shares govern, but for fixed events
// per second they do not, and returns the last rate after n steps.
func load(g *Governor, traffic, fixed float64, n int) (rate float64) {
	for range n {
		net, _ := g.Shares()
		rate = fixed + traffic*net
		g.Step(rate, false)
	}
	return rate
}

// TestGovernorHoldsTheBudget: a flood is brought under the budget within
// seconds and stays there without swinging, and when it ends everything is
// sent again.
func TestGovernorHoldsTheBudget(t *testing.T) {
	g := NewGovernor(Policy{Net: 1, File: 1, Budget: 10000})
	if load(g, 5000, 0, 20); g.Limiting() {
		t.Fatal("limits a host that is under the budget")
	}
	load(g, 200000, 500, 10)
	for range 60 {
		if rate := load(g, 200000, 500, 1); rate > 10000 || rate < 4500 {
			t.Fatalf("rate %v settles outside the budget of 10000", rate)
		}
	}
	if !g.Limiting() {
		t.Error("does not say it limits")
	}
	load(g, 1000, 0, 60)
	if net, file := g.Shares(); net != 1 || file != 1 {
		t.Errorf("shares %v, %v after the flood, want all", net, file)
	}
}

// TestGovernorKeepsTheRatio: the user's shares are its ceiling and keep
// their ratio.
func TestGovernorKeepsTheRatio(t *testing.T) {
	g := NewGovernor(Policy{Net: 0.5, File: 0.05, Budget: 1000})
	load(g, 100000, 0, 10)
	net, file := g.Shares()
	if math.Abs(net/file-10) > 1e-9 || net >= 0.5 {
		t.Errorf("shares %v and %v, want them cut at 10 to 1", net, file)
	}
	load(g, 0, 0, 60)
	if net, file := g.Shares(); net != 0.5 || file != 0.05 {
		t.Errorf("shares %v and %v, want the policy's 0.5 and 0.05", net, file)
	}
}

// TestGovernorOneBusySecond: a burst shorter than overFor changes nothing.
func TestGovernorOneBusySecond(t *testing.T) {
	g := NewGovernor(Policy{Net: 1, File: 1, Budget: 1000})
	for range 10 {
		// Two seconds over, one under: never overFor in a row.
		if moved := []bool{g.Step(2500, false), g.Step(2500, false), g.Step(900, false)}; slices.Contains(moved, true) {
			t.Fatal("moved on a burst")
		}
	}
}

// TestGovernorFloodCutsAtOnce: a rate far over the budget is cut in its
// first second, to under the budget.
func TestGovernorFloodCutsAtOnce(t *testing.T) {
	g := NewGovernor(Policy{Net: 1, File: 1, Budget: 10000})
	if !g.Step(300000, false) {
		t.Fatal("no cut in the first second")
	}
	if net, _ := g.Shares(); 300000*net > 10000 {
		t.Errorf("share %v leaves %v events/s", net, 300000*net)
	}
}

// TestGovernorBrakeCutsAtOnce: a second in which the ring filled cuts at
// least by half, though the rate, held down by the slow tracer, looks fine.
func TestGovernorBrakeCutsAtOnce(t *testing.T) {
	g := NewGovernor(Policy{Net: 1, File: 1, Budget: 10000})
	if !g.Step(3000, true) {
		t.Fatal("no cut")
	}
	if net, _ := g.Shares(); net != 0.5 {
		t.Errorf("share %v, want 0.5", net)
	}
}

// TestGovernorFloor: what the shares do not govern can exceed the budget by
// itself; the share then stops at the floor and is not driven to nothing.
func TestGovernorFloor(t *testing.T) {
	g := NewGovernor(Policy{Net: 1, File: 1, Budget: 1000})
	load(g, 1000, 50000, 60)
	if net, _ := g.Shares(); net != floor {
		t.Errorf("share %v, want the floor %v", net, floor)
	}
}

// TestGovernorWithoutBudget: 0 leaves the shares to the user.
func TestGovernorWithoutBudget(t *testing.T) {
	g := NewGovernor(Policy{Net: 0.3, File: 1})
	if g.Step(1e9, true) || g.Limiting() {
		t.Error("moved without a budget")
	}
}
