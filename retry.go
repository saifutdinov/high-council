package council

import (
	"context"
	"errors"
	"time"

	"high-council/internal/registry"
)

// RetryPolicy bounds one task from its first lease, including downtime.
type RetryPolicy = registry.RetryPolicy

// ErrTransient marks a retryable provider failure in plan v4.
const ErrTransient stop = "temporary provider failure"

func permanentFailure(reason string, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrDenied) || errors.Is(err, context.Canceled) || errors.Is(err, ErrValidator) {
		return true
	}
	if reason == "expired" && errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return !errors.Is(err, ErrTransient)
}

func (r *Run) deferUntil(at time.Time) {
	if r.nextRetry.IsZero() || at.Before(r.nextRetry) {
		r.nextRetry = at
	}
}

// Avoid rebuilding a context during backoff. Lease rechecks the persisted time.
func (r *Run) retryReady(ctx context.Context, t Task) bool {
	if r.plan.Version < 4 || r.status[t.ID].Attempts == 0 {
		return true
	}
	c, err := r.db.store.Inspect(ctx, r.intent(t))
	if err != nil {
		r.storageErr = err
		return false
	}
	switch {
	case c.Stop == "cancelled":
		r.storageErr = registry.ErrCancelled
	case c.Stop != "":
		r.set(t.ID, Status{State: "blocked", Reason: c.Stop, Attempts: int(c.Attempts)})
	case c.Receipt.Revision != 0 || c.Active:
		r.waiting = true
	case !c.RetryAt.IsZero():
		r.deferUntil(c.RetryAt)
	default:
		return true
	}
	return false
}
