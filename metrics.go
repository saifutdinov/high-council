package council

import (
	"maps"
	"time"
)

// Metrics is a content-free snapshot of one Run object. It holds no task IDs.
// It is meant for the operator: in a small run the counts and times can still
// describe one actor's private task.
// Counters and task states can lag each other while Execute runs, and Running
// can stay above zero after a run pauses to reload another dispatcher's result
// or returns a storage, lease or validator error.
// Calls need not equal Accepted plus Rejected: cancelled and drained calls have
// no outcome here, and a context rejection makes no call.
type Metrics struct {
	// Plan summary by task state, including results restored from the store.
	Requested, Pending, Running, Committed, Blocked, Cancelled int
	// The remaining fields count this object's own work and are not persisted.
	Calls, Retries, Accepted int
	// Active is provider calls in flight as seen by the client. It does not show
	// that the server runs them concurrently.
	Active int
	// Rejected counts refused attempts by reason: context, duplicate, expired,
	// invalid or provider.
	Rejected map[string]int
	// ProviderTime sums finished provider calls. CommitTime sums validation and
	// storage of accepted results.
	ProviderTime, CommitTime time.Duration
}

// Metrics may be called while the run executes.
func (r *Run) Metrics() Metrics {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.counters
	m.Rejected = maps.Clone(m.Rejected)
	m.Requested = len(r.status)
	for _, s := range r.status {
		switch s.State {
		case "pending":
			m.Pending++
		case "running":
			m.Running++
		case "committed":
			m.Committed++
		case "blocked":
			m.Blocked++
		case "cancelled":
			m.Cancelled++
		}
	}
	return m
}

func (r *Run) count(f func(*Metrics)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(&r.counters)
}

func (r *Run) reject(reason string) {
	r.count(func(m *Metrics) {
		if m.Rejected == nil {
			m.Rejected = make(map[string]int)
		}
		m.Rejected[reason]++
	})
}
