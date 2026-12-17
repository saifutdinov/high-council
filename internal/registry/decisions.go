package registry

import (
	"context"
	"errors"
	"fmt"
)

const ErrDecisionMissing failure = "required decision missing"

func (s *Store) CheckCouncil(ctx context.Context, world, run string) error {
	if !s.allow(ctx, Intent{World: world, Kind: DecisionPrefix + run}) {
		return ErrDenied
	}
	return nil
}

const DecisionPrefix = "decision/v1/"
const MaxDecisions = 256
const ErrDecisionLimit failure = "decision limit reached"

// The run length makes the scope unambiguous even for IDs containing slashes.
func (s *Store) RecordDecision(ctx context.Context, plan Intent, id, value string) (Receipt, error) {
	if id == "" || value == "" {
		return Receipt{}, ErrInvalid
	}
	i := Intent{World: plan.World, Kind: DecisionPrefix + plan.Key, Key: id,
		Scope: fmt.Sprintf("decision/%d/%s/%s", len(plan.Key), plan.Key, id),
		Rules: plan.Rules, Scenario: plan.Scenario, Schema: plan.Schema, Input: value}
	c, err := s.apply(ctx, i, operation{direct: true, limit: MaxDecisions, value: value, provenance: "decision/v1"})
	return c.Receipt, err
}

type Entry struct {
	ID, Value string
	Revision  int64
}

func (s *Store) Decisions(ctx context.Context, world, run string) (entries []Entry, err error) {
	i := Intent{World: world, Kind: DecisionPrefix + run}
	if err = s.CheckCouncil(ctx, world, run); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT op,value,revision FROM facts WHERE world=? AND kind=? ORDER BY revision LIMIT ?", world, i.Kind, MaxDecisions+1)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		if len(entries) >= MaxDecisions {
			return nil, ErrDecisionLimit
		}
		var e Entry
		if err = rows.Scan(&e.ID, &e.Value, &e.Revision); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}
