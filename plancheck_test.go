package council

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func proposal(tasks ...Task) Plan {
	return Plan{World: "w", ID: "run", Version: 1, Tasks: tasks, Timeout: time.Second, MaxTasks: 10}
}

func TestPlanPolicy(t *testing.T) {
	t.Parallel()
	policy := PlanPolicy{Types: map[string]int{"name": 5, "pair": 10}, MaxCost: 40}
	two := proposal(task("a"), task("b", "a")) // attempts 2 each
	est := func(a, b Estimate) map[string]Estimate { return map[string]Estimate{"a": a, "b": b} }
	for _, tc := range []struct {
		name   string
		policy PlanPolicy
		plan   Plan
		est    map[string]Estimate
		want   error
	}{
		{"within limits", policy, two, est(Estimate{"name", 5}, Estimate{"pair", 10}), nil},
		{"unknown type", policy, two, est(Estimate{"name", 1}, Estimate{"shell", 1}), ErrPlanType},
		{"empty type", policy, two, est(Estimate{"", 1}, Estimate{"name", 1}), ErrPlanType},
		{"task cost cap", policy, two, est(Estimate{"name", 6}, Estimate{"name", 1}), ErrPlanCost},
		{"zero cost", policy, two, est(Estimate{"name", 0}, Estimate{"name", 1}), ErrPlanCost},
		{"negative cost", policy, two, est(Estimate{"name", -1}, Estimate{"name", 1}), ErrPlanCost},
		{"worst case includes retries", PlanPolicy{Types: policy.Types, MaxCost: 29}, two, est(Estimate{"name", 5}, Estimate{"pair", 10}), ErrPlanCost},
		{"worst case at limit", PlanPolicy{Types: policy.Types, MaxCost: 30}, two, est(Estimate{"name", 5}, Estimate{"pair", 10}), nil},
		{"missing estimate", policy, two, map[string]Estimate{"a": {"name", 1}}, ErrPlanShape},
		{"estimate for unknown task", policy, two, map[string]Estimate{"a": {"name", 1}, "b": {"name", 1}, "c": {"name", 1}}, ErrPlanShape},
		{"cycle", policy, proposal(task("a", "b"), task("b", "a")), est(Estimate{"name", 1}, Estimate{"name", 1}), ErrPlanShape},
		{"shared scope", policy, proposal(Task{ID: "a", Scope: "s", Attempts: 1}, Task{ID: "b", Scope: "s", Attempts: 1}), est(Estimate{"name", 1}, Estimate{"name", 1}), ErrPlanShape},
		{"too many tasks", policy, Plan{World: "w", ID: "run", Version: 1, Tasks: two.Tasks, Timeout: time.Second, MaxTasks: 1}, est(Estimate{"name", 1}, Estimate{"name", 1}), ErrPlanShape},
		{"no types allowed", PlanPolicy{MaxCost: 40}, two, est(Estimate{"name", 1}, Estimate{"name", 1}), ErrPlanType},
		{"no budget", PlanPolicy{Types: policy.Types}, two, est(Estimate{"name", 1}, Estimate{"name", 1}), ErrPlanCost},
		{"overflow", PlanPolicy{Types: map[string]int{"name": math.MaxInt}, MaxCost: math.MaxInt}, two, est(Estimate{"name", math.MaxInt}, Estimate{"name", math.MaxInt}), ErrPlanCost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.policy.Check(tc.plan, tc.est)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// The error names a bounded reason and nothing from the untrusted proposal.
func TestPlanPolicyErrorHidesProposal(t *testing.T) {
	t.Parallel()
	secret := "task-with-secret-id"
	p := proposal(task(secret))
	err := PlanPolicy{Types: map[string]int{"name": 1}, MaxCost: 9}.Check(p, map[string]Estimate{secret: {"leaky-type", 1}})
	if !errors.Is(err, ErrPlanType) {
		t.Fatal(err)
	}
	for _, s := range []string{secret, "leaky-type"} {
		if strings.Contains(err.Error(), s) {
			t.Fatal("error leaks proposal text:", err)
		}
	}
}

// A rejected proposal must not be mutated or retained by the check.
func TestPlanPolicyDoesNotMutate(t *testing.T) {
	t.Parallel()
	p := proposal(task("a"), task("b", "a"))
	e := map[string]Estimate{"a": {"name", 1}, "b": {"name", 1}}
	if err := (PlanPolicy{Types: map[string]int{"name": 1}, MaxCost: 4}).Check(p, e); err != nil {
		t.Fatal(err)
	}
	if len(p.Tasks) != 2 || len(e) != 2 || p.Tasks[1].Depends[0] != "a" {
		t.Fatal("input changed")
	}
}
