package registry

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func request() Intent {
	return Intent{World: "w", Kind: "answer", Key: "k", Scope: "attempt1", Rules: "1", Scenario: "1", Schema: "1", Input: "q"}
}
func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, func(context.Context, Intent) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestReplay(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	s := openTest(t, path)
	i := request()
	a, err := s.Acquire(ctx, i, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Commit(ctx, i, a.Token, "fact", "model/v1")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, path)
	b, err := s.Acquire(ctx, i, time.Minute)
	if err != nil || b.Receipt != first || first.Revision == 0 || b.Token != 0 {
		t.Fatal(b, err)
	}
	i.Rules = "2"
	if _, err = s.Acquire(ctx, i, time.Minute); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	i = request()
	i.Key = "k2"
	i.Scope = "attempt2"
	if _, err = s.Acquire(ctx, i, time.Minute); err != nil {
		t.Fatal(err)
	}
	s.allow = func(context.Context, Intent) bool { return false }
	if _, err = s.Acquire(ctx, request(), time.Minute); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
}

func TestRaceAndFence(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	a, b := openTest(t, path), openTest(t, path)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	b.now = a.now
	i := request()
	results := make(chan error, 2)
	for _, s := range []*Store{a, b} {
		go func() { _, err := s.Acquire(ctx, i, time.Second); results <- err }()
	}
	one, two := <-results, <-results
	if one != nil {
		one, two = two, one
	}
	if one != nil || !errors.Is(two, ErrBusy) {
		t.Fatal(one, two)
	}
	now = now.Add(time.Second)
	next, err := a.Acquire(ctx, i, time.Minute)
	if err != nil || next.Token != 2 {
		t.Fatal(next, err)
	}
	if _, err = b.Commit(ctx, i, 1, "late", "v1"); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if _, err = a.Commit(ctx, i, 2, "winner", "v1"); err != nil {
		t.Fatal(err)
	}
	other := i
	other.Key = "other"
	if _, err = b.Acquire(ctx, other, time.Second); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestProcessRecovery(t *testing.T) {
	if path := os.Getenv("HC_TEST_CHILD_DB"); path != "" {
		s := openTest(t, path)
		a, err := s.Acquire(t.Context(), request(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("HC_TEST_PHASE") == "after" {
			if _, err = s.Commit(t.Context(), request(), a.Token, "saved", "model"); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(23)
	}
	for _, phase := range []string{"before", "after"} {
		path := filepath.Join(t.TempDir(), "state.db")
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProcessRecovery$")
		cmd.Env = append(os.Environ(), "HC_TEST_CHILD_DB="+path, "HC_TEST_PHASE="+phase)
		output, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 23 {
			t.Fatalf("%v %s", err, output)
		}
		s := openTest(t, path)
		s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
		a, err := s.Acquire(t.Context(), request(), time.Hour)
		if err != nil || phase == "before" && a.Token != 2 || phase == "after" && a.Receipt.Revision == 0 {
			t.Fatal(phase, a, err)
		}
	}
}
