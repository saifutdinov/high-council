package council

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Terminate only the test child between a durable commit and dispatch of its child.
func TestDispatcherProcessRecovery(t *testing.T) {
	ctx := t.Context()
	if path := os.Getenv("HC_DISPATCHER_TEST_DB"); path != "" {
		db := database(t, path)
		r, err := db.Create(ctx, durablePlan())
		if err != nil {
			t.Fatal(err)
		}
		p := fake(func(_ context.Context, e Envelope) (string, error) { return e.Task, nil })
		err = r.Execute(ctx, p, domain{}, func() Sample {
			if r.Status()["a"].State == "committed" {
				os.Exit(24)
			}
			return sample()
		})
		t.Fatalf("missed crash point: %v", err)
	}
	path := filepath.Join(t.TempDir(), "state.db")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDispatcherProcessRecovery$")
	cmd.Env = append(os.Environ(), "HC_DISPATCHER_TEST_DB="+path)
	output, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 24 {
		t.Fatalf("%v %s", err, output)
	}
	r, err := database(t, path).Resume(ctx, "world", "run")
	if err != nil {
		t.Fatal(err)
	}
	if s := r.Status(); s["a"].State != "committed" || s["b"].Attempts != 0 {
		t.Fatal(s)
	}
	calls := make(chan Envelope, 4)
	p := fake(func(_ context.Context, e Envelope) (string, error) { calls <- e; return e.Task, nil })
	if err = r.Execute(ctx, p, domain{}, sample); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatal(len(calls))
	}
	if e := <-calls; e.Task != "b" || e.Input != "a" || e.Attempt != 1 {
		t.Fatal(e)
	}
}
