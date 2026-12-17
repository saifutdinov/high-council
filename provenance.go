package council

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/gob"
	"errors"
	"strings"
	"unicode/utf8"

	"high-council/internal/registry"
)

const ErrDecisionMissing = registry.ErrDecisionMissing
const ErrValidator stop = "validator version mismatch"

// VersionedDomain is required for new work in a durable version 3 or later plan.
type VersionedDomain interface {
	Domain
	ValidatorVersion() string
}

type Reference struct {
	ID       string
	Revision int64
}

// Proof contains identifiers only. Facts are the inputs supplied to Domain.Context.
type Proof struct {
	Validator, Model, Rules, Scenario, Schema string
	Attempt                                   int
	Revision                                  int64
	Facts                                     []Reference
	Decision                                  Reference
}

func validAuditPlan(p Plan, tasks map[string]Task) bool {
	if p.Version < 3 {
		return p.Validator == "" && len(p.DecisionIDs) == 0
	}
	valid := func(v string) bool {
		return len(v) <= 256 && strings.TrimSpace(v) != "" && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
	}
	if !valid(p.Validator) {
		return false
	}
	unique := make(map[string]bool)
	for id, decision := range p.DecisionIDs {
		unique[decision] = true
		if len(unique) > MaxDecisions {
			return false
		}
		if _, ok := tasks[id]; !ok || !valid(decision) {
			return false
		}
	}
	return true
}

func (r *Run) validatorMatches(d Domain) bool {
	if r.plan.Version < 3 {
		return true
	}
	if r.plan.Version == 5 {
		if _, ok := d.(KeyedDomain); !ok {
			return false
		}
	}
	v, ok := d.(VersionedDomain)
	return ok && v.ValidatorVersion() == r.plan.Validator
}

const proofPrefix = "proof/v1/"

func (r *Run) encodeProof(x result) (string, error) {
	p := r.plan
	proof := Proof{Validator: p.Validator, Model: p.Model, Rules: p.Rules, Scenario: p.Scenario, Schema: p.Schema, Attempt: x.token}
	for _, read := range x.reads {
		ref := Reference{read.Source.Key, read.Revision}
		if strings.HasPrefix(read.Source.Kind, registry.DecisionPrefix) {
			proof.Decision = ref
		} else {
			proof.Facts = append(proof.Facts, ref)
		}
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(proof); err != nil {
		return "", err
	}
	return proofPrefix + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// Provenance returns the original evidence for a committed v3 or later task.
// Access to the task, referenced facts and any linked Council log is required.
func (r *Run) Provenance(ctx context.Context, id string) (Proof, error) {
	t, ok := r.byID[id]
	if !ok || r.db == nil || r.plan.Version < 3 {
		return Proof{}, errors.New("durable v3 or later task required")
	}
	s := r.db.store
	data, revision, err := s.Provenance(ctx, r.intent(t))
	if err != nil {
		return Proof{}, err
	}
	encoded, ok := strings.CutPrefix(data, proofPrefix)
	if !ok {
		return Proof{}, errors.New("unsupported proof format")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Proof{}, err
	}
	var proof Proof
	if err = gob.NewDecoder(bytes.NewReader(raw)).Decode(&proof); err != nil {
		return Proof{}, err
	}
	if proof.Validator != r.plan.Validator || proof.Decision.ID != r.plan.DecisionIDs[id] {
		return Proof{}, ErrConflict
	}
	if proof.Decision.ID != "" {
		if err = s.CheckCouncil(ctx, r.plan.World, r.plan.ID); err != nil {
			return Proof{}, err
		}
	}
	for _, ref := range proof.Facts {
		source, ok := r.byID[ref.ID]
		if !ok {
			return Proof{}, ErrConflict
		}
		if err = s.Check(ctx, r.intent(source)); err != nil {
			return Proof{}, err
		}
	}
	proof.Revision = revision
	return proof, nil
}
