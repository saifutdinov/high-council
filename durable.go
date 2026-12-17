package council

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/gob"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"high-council/internal/registry"
)

const ErrConflict = registry.ErrConflict
const ErrDenied = registry.ErrDenied

// Database owns a private, trusted SQLite file. Close it after all calls drain.
type Database struct{ store *registry.Store }

// Authorize checks the caller for the world, run and task. Empty task means plan access.
type Authorize func(ctx context.Context, world, run, task string) bool

func OpenDatabase(ctx context.Context, path string, allow Authorize) (*Database, error) {
	return OpenDatabaseWithCouncil(ctx, path, allow, nil)
}

// OpenDatabaseWithCouncil enables the decision log only with explicit permission.
// The caller also needs plan access. A nil council policy disables the log.
func OpenDatabaseWithCouncil(ctx context.Context, path string, allow Authorize, council AuthorizeCouncil) (*Database, error) {
	if allow == nil {
		return nil, ErrDenied
	}
	s, err := registry.Open(ctx, path, func(ctx context.Context, i registry.Intent) bool {
		if i.Kind == "plan/v1" {
			return allow(ctx, i.World, i.Key, "")
		}
		if run, ok := strings.CutPrefix(i.Kind, registry.DecisionPrefix); ok {
			return council != nil && allow(ctx, i.World, run, "") && council(ctx, i.World, run, false) && (i.Key == "" || council(ctx, i.World, run, true))
		}
		run, ok := strings.CutPrefix(i.Kind, "task/v1/")
		return ok && allow(ctx, i.World, run, "") && allow(ctx, i.World, run, i.Key)
	})
	if err != nil {
		return nil, err
	}
	return &Database{s}, nil
}

func (db *Database) Close() error { return db.store.Close() }

func planIntent(world, id string) registry.Intent {
	return registry.Intent{World: world, Kind: "plan/v1", Key: id, Scope: "plan/" + id, Rules: "v1", Scenario: "v1", Schema: "v1", Input: "plan/v1"}
}

// Create stores a validated immutable plan before any provider call.
func (db *Database) Create(ctx context.Context, p Plan) (*Run, error) {
	r, err := newRun(p)
	if err != nil {
		return nil, err
	}
	if p.Rules == "" || p.Scenario == "" || p.Schema == "" || p.Model == "" {
		return nil, errors.New("missing durable plan metadata")
	}
	for _, t := range r.plan.Tasks {
		if err := db.store.Check(ctx, r.intent(t)); err != nil {
			return nil, err
		}
	}
	var buf bytes.Buffer
	if err = gob.NewEncoder(&buf).Encode(r.plan); err != nil {
		return nil, err
	}
	c, err := db.store.RegisterPlan(ctx, planIntent(p.World, p.ID), base64.StdEncoding.EncodeToString(buf.Bytes()))
	if err != nil {
		return nil, err
	}
	saved, err := db.load(ctx, c, p.World, p.ID)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(saved.plan, r.plan) {
		return nil, ErrConflict
	}
	return saved, nil
}

func (db *Database) Resume(ctx context.Context, world, id string) (*Run, error) {
	c, err := db.store.Inspect(ctx, planIntent(world, id))
	if err != nil {
		return nil, err
	}
	return db.load(ctx, c, world, id)
}

func (db *Database) load(ctx context.Context, c registry.Claim, world, id string) (*Run, error) {
	if c.Receipt.Revision == 0 {
		return nil, errors.New("plan not found")
	}
	raw, err := base64.StdEncoding.DecodeString(c.Value)
	if err != nil {
		return nil, err
	}
	var p Plan
	if err = gob.NewDecoder(bytes.NewReader(raw)).Decode(&p); err != nil {
		return nil, err
	}
	if p.World != world || p.ID != id {
		return nil, ErrConflict
	}
	r, err := newRun(p)
	if err != nil {
		return nil, err
	}
	r.db = db
	if p.Version >= 4 {
		r.cancelWake = make(chan struct{}, 1)
	}
	if err := r.restore(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Run) intent(t Task) registry.Intent {
	p := r.plan
	return registry.Intent{World: p.World, Kind: "task/v1/" + p.ID, Key: t.ID, Scope: "task/" + t.Scope, Rules: p.Rules, Scenario: p.Scenario, Schema: p.Schema, Input: p.Model}
}

func (r *Run) restore(ctx context.Context) error {
	r.cancelled = false
	for _, t := range r.plan.Tasks {
		c, err := r.db.store.Inspect(ctx, r.intent(t))
		if err != nil {
			return err
		}
		s := Status{State: "pending", Attempts: int(c.Attempts)}
		if c.Receipt.Revision != 0 {
			r.facts[t.ID] = c.Value
			r.owners[c.Value] = t.ID
			s.State = "committed"
		} else if c.Stop == "cancelled" {
			r.cancelled = true
			s.State, s.Reason = "cancelled", "cancelled"
		} else if c.Stop != "" {
			s.State, s.Reason = "blocked", c.Stop
		} else if !c.Active {
			s.Reason = c.Reason
			if s.Attempts >= t.Attempts {
				s.State = "blocked"
				if s.Reason == "" {
					s.Reason = "attempts"
				}
			}
		}
		r.set(t.ID, s)
	}
	return nil
}

func (r *Run) lease(ctx context.Context, t Task, s *Status, reads []registry.Read, leaseEnd *time.Time) bool {
	c, err := r.db.store.LeaseWithPolicy(ctx, r.intent(t), r.plan.Timeout, t.Attempts, r.plan.Retry, reads...)
	switch {
	case errors.Is(err, registry.ErrBusy), errors.Is(err, registry.ErrChanged):
		r.waiting = true
	case errors.Is(err, registry.ErrExhausted):
		s.State, s.Reason = "blocked", "attempts"
		r.set(t.ID, *s)
	case err != nil:
		r.storageErr = err
	case c.Stop != "":
		s.State, s.Reason = "blocked", c.Stop
		r.set(t.ID, *s)
	case !c.RetryAt.IsZero():
		r.deferUntil(c.RetryAt)
	case c.Receipt.Revision != 0:
		r.waiting = true
	default:
		*leaseEnd = c.LeaseEnd
		s.Attempts = int(c.Token)
		return true
	}
	return false
}

func (r *Run) persist(ctx context.Context, x result, value string) (string, error) {
	if r.plan.Version >= 3 {
		proof, err := r.encodeProof(x)
		if err != nil {
			return "", err
		}
		if r.plan.Version == 5 {
			c, err := r.db.store.CommitKeys(ctx, r.intent(x.task), int64(x.token), value, proof, x.keys, x.reads...)
			return c.Value, err
		}
		c, err := r.db.store.CommitUnique(ctx, r.intent(x.task), int64(x.token), value, proof, x.reads...)
		return c.Value, err
	}
	var provenance strings.Builder
	if r.plan.Version == 1 {
		fmt.Fprintf(&provenance, "attempt=%d model=%s", x.token, r.plan.Model)
	} else {
		fmt.Fprintf(&provenance, "attempt=%d model=%q", x.token, r.plan.Model)
	}
	for _, read := range x.reads {
		fmt.Fprintf(&provenance, " read=%q@%d", read.Source.Key, read.Revision)
	}
	c, err := r.db.store.CommitUnique(ctx, r.intent(x.task), int64(x.token), value, provenance.String(), x.reads...)
	return c.Value, err
}

// Cancel permanently fences unfinished work in a durable run. Providers already
// executing elsewhere may drain, but cannot publish late results.
func (r *Run) Cancel(ctx context.Context) error {
	if r.db == nil {
		return errors.New("durable run required")
	}
	items := make([]registry.Intent, 0, len(r.plan.Tasks))
	for _, t := range r.plan.Tasks {
		items = append(items, r.intent(t))
	}
	if err := r.db.store.Stop(ctx, items, "cancelled"); err != nil {
		return err
	}
	select {
	case r.cancelWake <- struct{}{}:
	default:
	}
	return nil
}

// AttemptHistory reports completed attempts retained since schema version 2.
func (r *Run) AttemptHistory(ctx context.Context, id string) (map[int64]string, error) {
	if r.db != nil {
		for _, t := range r.plan.Tasks {
			if t.ID == id {
				return r.db.store.History(ctx, r.intent(t))
			}
		}
	}
	return nil, errors.New("unknown durable task")
}

func (r *Run) checkpointCancel(ctx context.Context) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := r.Cancel(cleanup); err != nil {
		return fmt.Errorf("persist cancellation: %w", err)
	}
	return r.restore(cleanup)
}

func (r *Run) snapshot(ctx context.Context, t Task) (map[string]string, []registry.Read, error) {
	if r.db != nil && r.plan.Version >= 2 {
		sources := make([]registry.Intent, 0, len(t.Depends))
		for _, id := range t.Depends {
			sources = append(sources, r.intent(r.byID[id]))
		}
		return r.db.store.Snapshot(ctx, r.intent(t), sources, r.plan.DecisionIDs[t.ID])
	}
	facts := make(map[string]string, len(t.Depends))
	for _, id := range t.Depends {
		facts[id] = r.facts[id]
	}
	return facts, nil, nil
}
