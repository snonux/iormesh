package sampling

// The governor's constants. It cuts fast and grows slowly: being over the
// budget costs records, being under it costs only detail.
const (
	// overFor and underFor are how many steps in a row the rate must be
	// over the budget, or well under it, before the share moves. One busy
	// second is no overload, and connections come and go with the kernel's
	// time slots.
	overFor, underFor = 3, 5
	// flood is how many times the budget is an overload in the first
	// second: waiting two more would cost more than a wrong cut.
	flood = 3
	// aim is the part of the budget a cut aims at.
	aim = 0.9
	// room is the part of the budget the rate must stay under before the
	// share doubles: twice the traffic still fits then.
	room = 0.45
	// floor is the least that is left, 1 in 1000: two million calls a
	// second still fit the default budget, and the share can grow back
	// within a minute.
	floor = 0.001
)

// Governor turns a measured event rate into the share of the traffic to
// send: one factor on both of the policy's shares, so their ratio, the
// user's choice, stays.
type Governor struct {
	policy      Policy
	factor      float64
	over, under int
}

// NewGovernor starts at the policy's own shares.
func NewGovernor(p Policy) *Governor {
	return &Governor{policy: p, factor: 1}
}

// Shares are the shares in force.
func (g *Governor) Shares() (net, file float64) {
	return g.policy.Net * g.factor, g.policy.File * g.factor
}

// Limiting says whether the governor holds the shares below the policy's.
func (g *Governor) Limiting() bool {
	return g.factor < 1
}

// Step takes one second's event rate and whether the kernel's brake held
// calls in it, and reports whether the shares changed. A braked second is an
// overload whatever the rate says: the tracer could not keep up.
func (g *Governor) Step(rate float64, braked bool) bool {
	if g.policy.Budget <= 0 {
		return false
	}
	switch {
	case braked:
		g.over, g.under = 0, 0
		return g.set(g.factor * min(g.cut(rate), 0.5))
	case rate > g.policy.Budget:
		g.over, g.under = g.over+1, 0
		if g.over < overFor && rate <= flood*g.policy.Budget {
			return false
		}
		g.over = 0
		return g.set(g.factor * g.cut(rate))
	case rate < room*g.policy.Budget:
		g.over, g.under = 0, g.under+1
		if g.under < underFor {
			return false
		}
		g.under = 0
		return g.set(g.factor * 2)
	}
	g.over, g.under = 0, 0
	return false
}

// cut is the factor that would bring rate to the aim, if all of it were
// traffic the shares govern.
func (g *Governor) cut(rate float64) float64 {
	if rate <= 0 {
		return 1
	}
	return min(aim*g.policy.Budget/rate, 1)
}

// set bounds the factor and reports whether it moved.
func (g *Governor) set(factor float64) bool {
	factor = min(max(factor, floor), 1)
	changed := factor != g.factor
	g.factor = factor
	return changed
}
