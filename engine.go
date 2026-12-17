// Package council provides in-memory and durable task dispatch.
package council

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"high-council/internal/registry"
)

const (
	ErrPaused  stop = "admission paused"
	ErrBlocked stop = "incomplete plan"
)

type stop string

func (s stop) Error() string { return string(s) }

type Task struct {
	// Versions 2 through 5. At is the simulation tick for reads and publication.
	// Results are private to Actor unless Public is explicitly set.
	Actor     string
	At        int64
	Public    bool
	ID, Scope string
	Depends   []string
	Attempts  int
}

type Plan struct {
	Retry RetryPolicy
	// Version 3 and later pin the validator and optional task-to-decision references.
	Validator                      string
	DecisionIDs                    map[string]string
	Rules, Scenario, Schema, Model string
	World, ID                      string
	Version, MaxTasks              int
	Timeout                        time.Duration
	Tasks                          []Task
}

type Envelope struct {
	World, Run, Task, Input string
	Attempt                 int
}

type Provider interface {
	// Generate must return on cancellation. Calls may overlap.
	Generate(context.Context, Envelope) (string, error)
}

type Domain interface {
	// Context filters committed dependencies for the task's viewpoint.
	Context(Task, map[string]string) (string, error)
	// Validate returns a canonical, unique value for this simulation.
	Validate(Task, string) (string, error)
}

type Status struct {
	State, Reason string
	Attempts      int
}

type Run struct {
	admission       Admission
	counters        Metrics
	recovering      bool
	lastWindow      uint64
	cancelWake      chan struct{}
	reconcile       bool
	nextRetry       time.Time
	db              *Database
	storageErr      error
	cancelled       bool
	waiting         bool
	decisionPending bool
	mu              sync.Mutex
	executing       bool
	plan            Plan
	status          map[string]Status
	byID            map[string]Task
	facts           map[string]string
	owners          map[string]string
	capacity        int
	window          uint64
}

func New(p Plan) (*Run, error) {
	if p.Version >= 3 {
		return nil, errors.New("plan v3 or later requires a database")
	}
	return newRun(p)
}

func newRun(p Plan) (*Run, error) {
	invalid := errors.New("invalid or unsupported plan")
	if (p.Version < 1 || p.Version > 5) || p.World == "" || p.ID == "" || p.Timeout <= 0 || len(p.Tasks) == 0 || len(p.Tasks) > p.MaxTasks {
		return nil, invalid
	}
	p.Tasks = slices.Clone(p.Tasks)
	byID := make(map[string]Task)
	states := make(map[string]Status)
	scopes := make(map[string]bool)
	remaining := make(map[string]int)
	children := make(map[string][]string)
	var ready []string
	for i, t := range p.Tasks {
		if t.ID == "" || t.Scope == "" || t.Attempts <= 0 || scopes[t.Scope] || states[t.ID].State != "" || len(t.Depends) >= len(p.Tasks) {
			return nil, invalid
		}
		p.Tasks[i].Depends = append([]string(nil), t.Depends...)
		if p.Version == 1 && (t.Actor != "" || t.Public || t.At != 0) || p.Version >= 2 && t.Actor == "" {
			return nil, invalid
		}
		byID[t.ID] = p.Tasks[i]
		states[t.ID] = Status{State: "pending"}
		scopes[t.Scope] = true
		remaining[t.ID] = len(t.Depends)
		if len(t.Depends) == 0 {
			ready = append(ready, t.ID)
		}
		for _, dep := range t.Depends {
			children[dep] = append(children[dep], t.ID)
		}
	}
	if !validAuditPlan(p, byID) || p.Version >= 4 && !p.Retry.Valid() || p.Version < 4 && p.Retry != (RetryPolicy{}) {
		return nil, invalid
	}
	p.DecisionIDs = maps.Clone(p.DecisionIDs)
	if len(p.DecisionIDs) == 0 {
		p.DecisionIDs = nil
	}
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		delete(remaining, id)
		for _, child := range children[id] {
			remaining[child]--
			if remaining[child] == 0 {
				ready = append(ready, child)
			}
		}
	}
	if len(remaining) > 0 {
		return nil, invalid
	}
	return &Run{plan: p, byID: byID, status: states, facts: make(map[string]string), owners: make(map[string]string)}, nil
}

func (r *Run) Status() map[string]Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.status)
}

func (r *Run) set(id string, s Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status[id] = s
}

type result struct {
	keys     []UniqueKey
	reads    []registry.Read
	task     Task
	token    int
	deadline time.Time
	value    string
	err      error
}

func (r *Run) start(ctx context.Context, p Provider, d Domain, t Task, limit int, out chan<- result) bool {
	for _, id := range t.Depends {
		if _, ok := r.facts[id]; !ok {
			return false
		}
	}
	if !r.retryReady(ctx, t) {
		return false
	}
	var visible []string
	for _, id := range t.Depends {
		source := r.byID[id]
		if source.At <= t.At && (source.Public || source.Actor == t.Actor) {
			visible = append(visible, id)
		}
	}
	t.Depends = visible
	facts, reads, err := r.snapshot(ctx, t)
	if errors.Is(err, ErrDecisionMissing) {
		r.decisionPending = true
		return false
	}
	if err != nil {
		r.storageErr = err
		return false
	}
	input, err := d.Context(t, facts)
	s := r.status[t.ID]
	if err != nil || len(input) > limit {
		if r.db != nil {
			err := r.db.store.Stop(ctx, []registry.Intent{r.intent(t)}, "context", reads...)
			if errors.Is(err, registry.ErrBusy) || errors.Is(err, registry.ErrChanged) {
				r.waiting = true
				return false
			}
			if err != nil {
				r.storageErr = err
				return false
			}
		}
		s.State, s.Reason = "blocked", "context"
		r.set(t.ID, s)
		r.reject(s.Reason)
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	var leaseEnd time.Time
	if r.db != nil {
		if !r.validatorMatches(d) {
			r.storageErr = ErrValidator
			return false
		}
		if !r.lease(ctx, t, &s, reads, &leaseEnd) {
			return false
		}
	} else {
		s.Attempts++
	}
	s.State, s.Reason = "running", ""
	r.set(t.ID, s)
	env := Envelope{r.plan.World, r.plan.ID, t.ID, input, s.Attempts}
	until := time.Now().Add(r.plan.Timeout)
	if r.plan.Version >= 4 {
		until = leaseEnd
	}
	call, cancel := context.WithDeadline(ctx, until)
	deadline, _ := call.Deadline()
	go func() {
		defer cancel()
		value, err := "", call.Err()
		if err == nil || r.plan.Version < 4 {
			r.count(func(m *Metrics) {
				m.Calls++
				m.Active++
				if env.Attempt > 1 {
					m.Retries++
				}
			})
			began := time.Now()
			value, err = p.Generate(call, env)
			took := time.Since(began)
			r.count(func(m *Metrics) {
				m.Active--
				m.ProviderTime += took
			})
		}
		out <- result{reads: reads, task: t, token: s.Attempts, deadline: deadline, value: value, err: err}
	}()
	return true
}

func (r *Run) finish(ctx context.Context, d Domain, x result) {
	id := x.task.ID
	s := r.status[id]
	if s.State != "running" || s.Attempts != x.token {
		return
	}
	var value string
	var err error
	began := time.Now()
	if x.err == nil && ctx.Err() == nil && time.Now().Before(x.deadline) {
		if !r.validatorMatches(d) {
			r.storageErr = ErrValidator
			return
		}
		value, err = d.Validate(x.task, x.value)
		if r.plan.Version == 5 && err == nil && value != "" {
			x.keys, err = d.(KeyedDomain).UniqueKeys(x.task, value)
			if err == nil && !registry.ValidKeys(x.keys) {
				err = registry.ErrInvalid
			}
		}
		if !r.validatorMatches(d) {
			r.storageErr = ErrValidator
			return
		}
	}
	switch {
	case ctx.Err() != nil:
		s.State, s.Reason = "cancelled", "cancelled"
		r.set(id, s)
		return
	case !time.Now().Before(x.deadline):
		s.Reason = "expired"
	case x.err != nil:
		s.Reason = "provider"
	case err != nil || value == "":
		s.Reason = "invalid"
	case r.plan.Version < 5 && r.owners[value] != "":
		s.Reason = "duplicate"
	default:
		if r.db != nil {
			value, err = r.persist(ctx, x, value)
			if errors.Is(err, registry.ErrChanged) {
				s.Reason = "invalid"
				break
			}
			if errors.Is(err, registry.ErrDuplicate) {
				s.Reason = "duplicate"
				break
			}
			if errors.Is(err, registry.ErrStale) {
				s.Reason = "expired"
				break
			}
			if err != nil {
				r.storageErr = err
				return
			}
		}
		r.facts[id] = value
		r.owners[value] = id
		s.State = "committed"
		took := time.Since(began)
		r.count(func(m *Metrics) {
			m.Accepted++
			m.CommitTime += took
		})
		r.set(id, s)
		return
	}
	r.reject(s.Reason)
	permanent := r.plan.Version >= 4 && permanentFailure(s.Reason, x.err)
	if r.db != nil {
		if releaseErr := r.db.store.ReleaseWithPolicy(ctx, r.intent(x.task), int64(x.token), s.Reason, x.task.Attempts, r.plan.Retry, permanent); releaseErr != nil {
			if r.plan.Version >= 4 && (errors.Is(releaseErr, registry.ErrStale) || errors.Is(releaseErr, registry.ErrBlocked)) {
				// Another dispatcher resolved this attempt. Drain independent work before reloading.
				r.reconcile = true
				return
			}
			if !errors.Is(releaseErr, registry.ErrStale) {
				r.storageErr = releaseErr
				return
			}
		}
	}
	s.State = "pending"
	if permanent || s.Attempts >= x.task.Attempts {
		s.State = "blocked"
	}
	r.set(id, s)
}

// Execute drains active calls before returning. Only paused runs resume.
// A completed run can be acknowledged again without invoking the provider.
func (r *Run) Execute(ctx context.Context, p Provider, d Domain, observe func() Sample) error {
	var m Monitor
	if observe != nil {
		m.Observe = func() Observation { return Observation{Sample: observe()} }
	}
	return r.execute(ctx, p, d, m, false)
}

func (r *Run) execute(ctx context.Context, p Provider, d Domain, m Monitor, strict bool) error {
	r.mu.Lock()
	if r.executing {
		r.mu.Unlock()
		return errors.New("already executing")
	}
	r.executing = true
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.executing = false; r.mu.Unlock() }()
	if r.db != nil {
		r.storageErr = nil
		r.reconcile = false
		if err := r.restore(ctx); err != nil {
			if ctx.Err() != nil {
				return errors.Join(ctx.Err(), r.checkpointCancel(ctx))
			}
			return err
		}
		if r.cancelled {
			return context.Canceled
		}
	}
	out := make(chan result)
	active := 0
	for len(r.facts) < len(r.plan.Tasks) {
		if r.plan.Version >= 4 && errors.Is(r.storageErr, registry.ErrBlocked) {
			r.reconcile = true
			r.storageErr = nil
		}
		if ctx.Err() != nil || r.storageErr != nil {
			cause := r.storageErr
			if ctx.Err() != nil {
				cause = ctx.Err()
				if r.db != nil {
					if err := r.checkpointCancel(ctx); err != nil {
						cause = errors.Join(cause, err)
					}
				}
			}
			for active > 0 {
				x := <-out
				if r.db == nil {
					r.finish(ctx, d, x)
				}
				active--
			}
			if r.db == nil {
				r.stopPending("cancelled")
			}
			if errors.Is(cause, registry.ErrCancelled) {
				if err := r.restore(ctx); err != nil {
					return err
				}
				return context.Canceled
			}
			return cause
		}
		if (r.reconcile && active == 0) || (!strict && m.Observe == nil) {
			return ErrPaused
		}

		r.waiting = false
		r.decisionPending = false
		r.nextRetry = time.Time{}
		var observation Observation
		if m.Observe != nil {
			observation = m.Observe()
		}
		r.admit(observation, m.Required, strict)
		for _, t := range r.plan.Tasks {
			if r.reconcile || active >= r.capacity || ctx.Err() != nil || r.storageErr != nil {
				break
			}
			if r.status[t.ID].State != "pending" {
				continue
			}
			if p == nil || d == nil {
				return errors.New("missing adapter")
			}
			if !r.validatorMatches(d) {
				r.storageErr = ErrValidator
				break
			}
			if r.start(ctx, p, d, t, observation.ContextBytes, out) {
				active++
			}
		}
		if ctx.Err() != nil || r.storageErr != nil {
			continue
		}
		if active == 0 && r.nextRetry.IsZero() {
			if r.decisionPending {
				return ErrDecisionMissing
			}
			if r.capacity == 0 || r.waiting {
				return ErrPaused
			}
			if r.db != nil {
				var items []registry.Intent
				for _, t := range r.plan.Tasks {
					if r.status[t.ID].State == "pending" {
						items = append(items, r.intent(t))
					}
				}
				if len(items) > 0 {
					if err := r.db.store.Stop(ctx, items, "dependency"); err != nil {
						return err
					}
				}
			}
			r.stopPending("blocked")
			return ErrBlocked
		}
		var wake <-chan time.Time
		if !r.nextRetry.IsZero() {
			wake = time.After(time.Until(r.nextRetry))
		}
		select {
		case <-r.cancelWake:
			r.storageErr = registry.ErrCancelled
		case <-wake:
			continue
		case <-ctx.Done():
			continue
		case x := <-out:
			r.finish(ctx, d, x)
			active--
		}
	}
	return nil
}

func (r *Run) stopPending(state string) {
	for id, s := range r.status {
		if s.State == "pending" {
			s.State, s.Reason = state, "dependency"
			if state == "cancelled" {
				s.Reason = state
			}
			r.set(id, s)
		}
	}
}
