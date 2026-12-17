package registry

import (
	"context"
	"math/rand/v2"
	"time"
)

const schemaV3 = `
ALTER TABLE operations ADD COLUMN deadline INTEGER NOT NULL DEFAULT 0;
ALTER TABLE operations ADD COLUMN retry_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE operations ADD COLUMN failures INTEGER NOT NULL DEFAULT 0;
PRAGMA user_version=3;`

type RetryPolicy struct {
	Initial, MaxDelay, MaxElapsed time.Duration
}

func (p RetryPolicy) Valid() bool {
	return p.Initial > 0 && p.Initial <= p.MaxDelay && p.MaxElapsed > 0
}

// Equal jitter in the upper half of the capped exponential interval.
func (p RetryPolicy) delay(failures int64) time.Duration {
	ceiling := p.Initial
	for failures > 0 && ceiling < p.MaxDelay {
		ceiling += min(ceiling, p.MaxDelay-ceiling)
		failures--
	}
	half := ceiling / 2
	return ceiling - time.Duration(rand.Int64N(int64(half)+1))
}

func (s *Store) LeaseWithPolicy(ctx context.Context, i Intent, ttl time.Duration, limit int, p RetryPolicy, reads ...Read) (Claim, error) {
	if limit <= 0 || ttl <= 0 || p != (RetryPolicy{}) && !p.Valid() {
		return Claim{}, ErrInvalid
	}
	return s.apply(ctx, i, operation{reads: reads, ttl: ttl, limit: int64(limit), policy: p})
}

func (s *Store) ReleaseWithPolicy(ctx context.Context, i Intent, token int64, reason string, limit int, p RetryPolicy, permanent bool) error {
	if token <= 0 || p != (RetryPolicy{}) && !p.Valid() || (reason != "invalid" && reason != "expired" && reason != "provider" && reason != "duplicate") {
		return ErrInvalid
	}
	claim, err := s.apply(ctx, i, operation{release: true, token: token, reason: reason, limit: int64(limit), policy: p, permanent: permanent})
	if err == nil && p.Valid() && claim.Receipt.Revision != 0 {
		return ErrStale
	}
	return err
}
