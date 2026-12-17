package council_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	council "high-council"
)

// model stands in for an inference backend.
type model struct{}

func (model) Generate(_ context.Context, e council.Envelope) (string, error) {
	if e.Task == "city" {
		return "Aldport", nil
	}
	return "Born in " + e.Input, nil
}

// world decides what each task sees and what it accepts.
type world struct{}

func (world) Context(t council.Task, facts map[string]string) (string, error) {
	return facts["city"], nil
}

func (world) Validate(_ council.Task, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("empty")
	}
	return raw, nil
}

func Example() {
	run, err := council.New(council.Plan{
		World: "demo", ID: "run-1", Version: 1, MaxTasks: 8, Timeout: time.Second,
		Tasks: []council.Task{
			{ID: "city", Scope: "city", Attempts: 2},
			{ID: "hero", Scope: "hero", Attempts: 2, Depends: []string{"city"}},
		},
	})
	if err != nil {
		panic(err)
	}
	// The host measures its own machine; these numbers are made up.
	sample := func() council.Sample {
		return council.Sample{Window: 1, Stable: true, Slots: 2, Control: 1, ContextBytes: 4096,
			Rates:     []float64{1},
			Resources: []council.Resource{{Total: 100, Reserve: 5, Peak: []uint64{10}}}}
	}
	if err := run.Execute(context.Background(), model{}, world{}, sample); err != nil {
		panic(err)
	}
	status := run.Status()
	fmt.Println(status["city"].State, status["hero"].State)
	// Output: committed committed
}
