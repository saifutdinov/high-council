package registry

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestRetryFencing(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	a, b := openTest(t, path), openTest(t, path)
	now := time.Unix(100, 0)
	clock := func() time.Time { return now }
	a.now, b.now = clock, clock
	p := RetryPolicy{Initial: time.Second, MaxDelay: 3 * time.Second, MaxElapsed: time.Minute}
	i := request()
	for step, bound := range []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second} {
		c, err := a.LeaseWithPolicy(ctx, i, time.Minute, 6, p)
		if err != nil || c.Token != int64(step+1) {
			t.Fatal(c, err)
		}
		if err = a.ReleaseWithPolicy(ctx, i, c.Token, "provider", 6, p, false); err != nil {
			t.Fatal(err)
		}
		waiting, err := b.LeaseWithPolicy(ctx, i, time.Minute, 6, p)
		delay := waiting.RetryAt.Sub(now)
		if err != nil || waiting.Token != 0 || delay < bound/2 || delay > bound {
			t.Fatal(waiting, err)
		}
		if _, err = b.CommitUnique(ctx, i, c.Token, "late", "v"); !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
		now = waiting.RetryAt
	}
	now = time.Unix(161, 0)
	expired, err := b.LeaseWithPolicy(ctx, i, time.Minute, 6, p)
	if err != nil || expired.Stop != "expired" || expired.Token != 0 {
		t.Fatal(expired, err)
	}
}

func TestTimeoutTakeoverBackoff(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	a, b := openTest(t, path), openTest(t, path)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	b.now = a.now
	p := RetryPolicy{Initial: time.Second, MaxDelay: time.Second, MaxElapsed: time.Minute}
	i := request()
	first, err := a.LeaseWithPolicy(ctx, i, time.Second, 3, p)
	if err != nil {
		t.Fatal(err)
	}
	now = first.LeaseEnd
	if _, err = b.Inspect(ctx, i); err != nil {
		t.Fatal(err)
	}
	delayed, err := b.LeaseWithPolicy(ctx, i, time.Second, 3, p)
	if err != nil || delayed.Token != 0 || delayed.RetryAt.Sub(now) < time.Second/2 {
		t.Fatal(delayed, err)
	}
	if err = a.ReleaseWithPolicy(ctx, i, first.Token, "provider", 3, p, true); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	now = delayed.RetryAt
	second, err := b.LeaseWithPolicy(ctx, i, time.Second, 3, p)
	if err != nil || second.Token != 2 {
		t.Fatal(second, err)
	}
}
