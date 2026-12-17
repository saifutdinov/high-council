package loudcrowd

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	council "high-council"
)

func base() council.Plan {
	return council.Plan{World: "world", ID: "one", Scenario: "year1", Rules: "rules", Schema: "names", Model: "fake", MaxTasks: 16, Timeout: 5 * time.Second, Retry: council.RetryPolicy{Initial: time.Millisecond, MaxDelay: time.Second, MaxElapsed: time.Minute}}
}

func roster() Roster {
	return Roster{Company: "co", Attempts: 3, Departments: []Department{{"root", ""}, {"branch", "root"}, {"team", "branch"}}, Employees: []Employee{{1, "team"}, {2, "team"}, {3, "team"}, {4, "team"}}, Pairs: []Pair{{1, 2}, {2, 1}}}
}

type generator func(context.Context, council.Envelope) (string, error)

func (g generator) Generate(ctx context.Context, e council.Envelope) (string, error) {
	return g(ctx, e)
}

func TestRoster(t *testing.T) {
	ctx := t.Context()
	p, d, err := Build(base(), roster())
	if err != nil || len(p.Tasks) != 8 {
		t.Fatal(err, p.Tasks)
	}
	db, err := council.OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(context.Context, string, string, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	r, err := db.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	var window uint64
	sample := func() council.Sample {
		window++
		return council.Sample{Window: window, Stable: true, Slots: 5, Control: 1, Rates: []float64{1, 2, 3, 4}, Resources: []council.Resource{{Total: 100, Reserve: 5, Peak: []uint64{10, 20, 30, 40}}}, ContextBytes: 1024}
	}
	var arrivals, retries, pairs atomic.Int32
	gate := make(chan struct{})
	provider := generator(func(c context.Context, e council.Envelope) (string, error) {
		switch {
		case strings.HasPrefix(e.Task, "employee/"):
			if e.Attempt == 1 {
				if arrivals.Add(1) == 4 {
					close(gate)
				}
				select {
				case <-c.Done():
					return "", c.Err()
				case <-gate:
				}
				if e.Task == "employee/1" {
					return "  Анна   Волкова ", nil
				}
				return "АННА Волкова", nil
			}
			retries.Add(1)
			return "Анна " + map[string]string{"employee/1": "Орлова", "employee/2": "Иванова", "employee/3": "Петрова", "employee/4": "Миронова"}[e.Task], nil
		case strings.HasPrefix(e.Task, "pair/"):
			pairs.Add(1)
			if e.Task != "pair/1/2" || !strings.Contains(e.Input, "employee/1") || !strings.Contains(e.Input, "employee/2") {
				t.Error(e)
			}
			return "Совместная работа", nil
		default:
			if e.Task == "department/branch" && e.Attempt == 1 {
				return " ROOT ", nil
			}
			return strings.TrimPrefix(e.Task, "department/"), nil
		}
	})
	if err = r.Execute(ctx, provider, d, sample); err != nil {
		t.Fatal(err, r.Status())
	}
	if retries.Load() != 3 || pairs.Load() != 1 || r.Status()["department/branch"].Attempts != 2 {
		t.Fatal(retries.Load(), pairs.Load(), r.Status())
	}
	for _, task := range p.Tasks {
		if strings.HasPrefix(task.ID, "employee/") {
			keys, err := d.UniqueKeys(task, "Анна Волкова")
			if err != nil || len(keys) != 2 || keys[1].Value != strings.TrimPrefix(task.ID, "employee/") {
				t.Fatal(keys, err)
			}
		}
	}
}

func TestInvalidRoster(t *testing.T) {
	for _, edit := range []func(*Roster){
		func(r *Roster) { r.Company = "a/b" },
		func(r *Roster) { r.Employees[1].Number = 1 },
		func(r *Roster) { r.Employees[0].Department = "missing" },
		func(r *Roster) { r.Departments[0].Parent = "team" },
		func(r *Roster) { r.Pairs[0] = Pair{1, 1} },
		func(r *Roster) { r.Pairs[0] = Pair{1, 999} },
	} {
		spec := roster()
		edit(&spec)
		p, d, err := Build(base(), spec)
		if err == nil {
			db, e := council.OpenDatabase(t.Context(), filepath.Join(t.TempDir(), "state.db"), func(context.Context, string, string, string) bool { return true })
			if e != nil {
				t.Fatal(e)
			}
			_, err = db.Create(t.Context(), p)
			if e = db.Close(); e != nil {
				t.Fatal(e)
			}
			if err == nil {
				t.Fatal("invalid roster accepted", p, d)
			}
		}
	}
}

func TestNameRules(t *testing.T) {
	p, d, err := Build(base(), roster())
	if err != nil {
		t.Fatal(err)
	}
	task := p.Tasks[3]
	for _, candidate := range []string{"Анна", "Анна 1", "Анна \u200bВолкова", "Анна Волкова\x00"} {
		if _, err = d.Validate(task, candidate); err == nil {
			t.Error("invalid name accepted")
		}
	}
	if _, err = d.Validate(task, "Анна-Мария О’Коннор"); err != nil {
		t.Fatal(err)
	}
}

func TestCompanyNamesAcrossRuns(t *testing.T) {
	ctx := t.Context()
	db, err := council.OpenDatabase(ctx, filepath.Join(t.TempDir(), "state.db"), func(context.Context, string, string, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	for i, company := range []string{"one", "one", "two"} {
		p := base()
		p.ID = []string{"a", "b", "c"}[i]
		spec := Roster{Company: company, Attempts: 2, Departments: []Department{{p.ID, ""}}, Employees: []Employee{{i + 1, p.ID}}}
		p, d, err := Build(p, spec)
		if err != nil {
			t.Fatal(err)
		}
		r, err := db.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		err = r.Execute(ctx, generator(func(_ context.Context, e council.Envelope) (string, error) {
			if strings.HasPrefix(e.Task, "department/") {
				return e.Task, nil
			}
			if e.Attempt == 1 {
				return "Иван Петров", nil
			}
			return "Иван Сидоров", nil
		}), d, func() council.Sample {
			return council.Sample{Slots: 1, Rates: []float64{1}, Resources: []council.Resource{{Total: 10, Reserve: 1, Peak: []uint64{1}}}, ContextBytes: 1024}
		})
		if err != nil || r.Status()[employee(i+1)].Attempts != []int{1, 2, 1}[i] {
			t.Fatal(err, r.Status())
		}
	}
}
