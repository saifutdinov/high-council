package council

import "math"

const (
	ErrPlanShape stop = "plan rejected: shape"
	ErrPlanType  stop = "plan rejected: task type"
	ErrPlanCost  stop = "plan rejected: cost"
)

// Estimate is the Council's untrusted claim about one task.
type Estimate struct {
	Type string
	Cost int // provider calls per attempt, in host units
}

// PlanPolicy is trusted host configuration. Types maps each allowed task type
// to its per-attempt cost cap. A type that is not listed is denied.
type PlanPolicy struct {
	Types   map[string]int
	MaxCost int // worst case over the whole plan: sum of cost times attempts
}

// Check validates a plan proposed by the Council before Database.Create and
// before any provider call. It only reads its input. Errors carry a fixed reason
// and nothing from the proposal, so a host can log them.
func (pol PlanPolicy) Check(p Plan, est map[string]Estimate) error {
	if _, err := newRun(p); err != nil || len(est) != len(p.Tasks) {
		return ErrPlanShape
	}
	total := 0
	for _, t := range p.Tasks {
		e, ok := est[t.ID]
		if !ok {
			return ErrPlanShape
		}
		limit, allowed := pol.Types[e.Type]
		if e.Type == "" || !allowed {
			return ErrPlanType
		}
		if e.Cost <= 0 || e.Cost > limit || e.Cost > math.MaxInt/t.Attempts {
			return ErrPlanCost
		}
		worst := e.Cost * t.Attempts
		if worst > math.MaxInt-total {
			return ErrPlanCost
		}
		total += worst
	}
	if total > pol.MaxCost {
		return ErrPlanCost
	}
	return nil
}
