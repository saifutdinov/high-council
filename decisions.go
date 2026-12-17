package council

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"

	"high-council/internal/registry"
)

// AuthorizeCouncil grants run-wide access. Appending requires both read and write.
type AuthorizeCouncil func(ctx context.Context, world, run string, write bool) bool

const MaxDecisions = registry.MaxDecisions
const ErrDecisionLimit = registry.ErrDecisionLimit

// Decision is a host-approved audit record. It cannot change the active plan.
type Decision struct{ ID, Text, Reason string }

type DecisionRecord struct {
	Decision
	Revision int64
}

func (d Decision) valid() bool {
	if len(d.ID) > 256 || len(d.Text)+len(d.Reason) > 16384 {
		return false
	}
	for _, v := range []string{d.ID, d.Text, d.Reason} {
		if strings.TrimSpace(v) == "" || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return false
		}
	}
	return true
}

// RecordDecision persists a decision once per run and ID. A changed replay conflicts.
func (r *Run) RecordDecision(ctx context.Context, d Decision) (DecisionRecord, error) {
	if r.db == nil {
		return DecisionRecord{}, errors.New("durable run required")
	}
	if !d.valid() {
		return DecisionRecord{}, errors.New("invalid council decision")
	}
	p := r.plan
	plan := registry.Intent{World: p.World, Key: p.ID, Rules: p.Rules, Scenario: p.Scenario, Schema: p.Schema}
	value := base64.RawStdEncoding.EncodeToString([]byte(d.Text + "\x00" + d.Reason))
	receipt, err := r.db.store.RecordDecision(ctx, plan, d.ID, value)
	if err != nil {
		return DecisionRecord{}, err
	}
	return DecisionRecord{d, receipt.Revision}, nil
}

// Decisions reconstructs the run's private log in commit order, including after Resume.
func (r *Run) Decisions(ctx context.Context) ([]DecisionRecord, error) {
	if r.db == nil {
		return nil, errors.New("durable run required")
	}
	entries, err := r.db.store.Decisions(ctx, r.plan.World, r.plan.ID)
	if err != nil {
		return nil, err
	}
	records := make([]DecisionRecord, 0, len(entries))
	for _, e := range entries {
		raw, err := base64.RawStdEncoding.DecodeString(e.Value)
		text, reason, ok := strings.Cut(string(raw), "\x00")
		d := Decision{e.ID, text, reason}
		if err != nil || !ok || !d.valid() {
			return nil, errors.New("invalid stored council decision")
		}
		records = append(records, DecisionRecord{d, e.Revision})
	}
	return records, nil
}
