package loudcrowd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	council "high-council"
)

var trustQuestion = Question{ID: "trust", Text: "Do you trust this colleague?", Respondent: 1, Target: 2, Events: []string{"release"}, Options: []string{"yes", "no"}}

func surveyRoster() Roster {
	reverse := trustQuestion
	reverse.Respondent, reverse.Target = 2, 1
	// Same options and therefore the same value as trust: answers are not unique by text.
	again := trustQuestion
	again.ID = "again"
	return Roster{Company: "co", Attempts: 3,
		Departments: []Department{{"root", ""}},
		Employees:   []Employee{{1, "root"}, {2, "root"}},
		Pairs:       []Pair{{2, 1}},
		Events: []Event{{ID: "release", Title: "Release of project P", Participants: []int{1, 2}, Outcomes: []string{"success", "failure"}},
			// Only employee 2 attended.
			{ID: "solo", Title: "Offsite", Participants: []int{2}, Outcomes: []string{"success", "failure"}}},
		Views: []View{{From: 1, To: 2, Events: []string{"release"}}, {From: 2, To: 1, Events: []string{"release"}}},
		Surveys: []Survey{
			{Attempt: "spring", Questions: []Question{trustQuestion, reverse, again,
				{ID: "tags", Text: "Pick the words that fit", Respondent: 1, Options: []string{"calm", "loud", "kind"}, Multiple: true},
				{ID: "note", Text: "Anything else?", Respondent: 2}}},
			{Attempt: "autumn", Questions: []Question{trustQuestion}},
		},
	}
}

func oneSlot() council.Sample {
	return council.Sample{Slots: 1, Rates: []float64{1}, Resources: []council.Resource{{Total: 10, Reserve: 1, Peak: []uint64{1}}}, ContextBytes: 4096}
}

func TestSurveyPrivacy(t *testing.T) {
	ctx := t.Context()
	base := base()
	base.MaxTasks = 32
	p, d, err := Build(base, surveyRoster())
	if err != nil {
		t.Fatal(err)
	}
	// A host that wires a foreign perception or a public fact the respondent
	// does not know into an answer must not leak it.
	i := slices.IndexFunc(p.Tasks, func(t council.Task) bool { return t.ID == "answer/spring/trust/1/2" })
	p.Tasks[i].Depends = append(p.Tasks[i].Depends, "view/2/1", "event/solo")
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := council.OpenDatabase(ctx, path, func(context.Context, string, string, string) bool { return true })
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
	var mu sync.Mutex
	inputs := map[string]string{}
	provider := generator(func(_ context.Context, e council.Envelope) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		inputs[e.Task] = e.Input
		kind, _, _ := strings.Cut(e.Task, "/")
		switch {
		case kind == "department":
			return "Core", nil
		case kind == "employee":
			return map[string]string{"employee/1": "Anna Orlova", "employee/2": "Boris Petrov"}[e.Task], nil
		case kind == "pair":
			return "Worked on one team", nil
		case kind == "event":
			return "success", nil
		case e.Task == "view/1/2":
			return "fully", nil
		case e.Task == "view/2/1":
			return "not_at_all", nil
		case strings.Contains(e.Task, "/tags/"):
			return "kind\ncalm", nil
		case strings.Contains(e.Task, "/note/"):
			return "  nothing   to add ", nil
		case e.Task == "answer/spring/trust/1/2" && e.Attempt == 1:
			return "maybe", nil
		}
		return "yes", nil
	})
	if err = r.Execute(ctx, provider, d, oneSlot); err != nil {
		t.Fatal(err, r.Status())
	}
	if got := r.Status()["answer/spring/trust/1/2"].Attempts; got != 2 {
		t.Fatal("unknown option accepted", got)
	}
	mine := inputs["answer/spring/trust/1/2"]
	for _, want := range []string{"view/1/2=\"fully\"", "event/release=\"success\"", "pair/1/2=", "employee/2=\"Boris Petrov\"", "department/root=\"Core\"", "Do you trust", "yes no", "Release of project P", "about employee 2"} {
		if !strings.Contains(mine, want) {
			t.Error("missing", want, mine)
		}
	}
	if strings.Contains(mine, "event/solo") || strings.Contains(mine, "Offsite") {
		t.Error("unknown event leaked", mine)
	}
	if !strings.Contains(inputs["view/1/2"], "Release of project P") {
		t.Error("memory without meaning", inputs["view/1/2"])
	}
	for task, input := range inputs {
		// Only the author of a perception and the answers that author gives may see it.
		if strings.Contains(input, "\nview/2/1=") {
			if task != "answer/spring/trust/2/1" && task != "view/2/1" {
				t.Error("private perception leaked to", task)
			}
		}
		if strings.Contains(input, "\nanswer/") {
			t.Error("report fed back into generation", task)
		}
	}
	if !strings.Contains(inputs["answer/spring/trust/2/1"], "view/2/1=\"not_at_all\"") {
		t.Error("own perception missing")
	}
	// Restart with a rebuilt domain: committed answers are not generated again.
	_, d, err = Build(base, surveyRoster())
	if err != nil {
		t.Fatal(err)
	}
	if r, err = db.Resume(ctx, p.World, p.ID); err != nil {
		t.Fatal(err)
	}
	if err = r.Execute(ctx, generator(func(_ context.Context, e council.Envelope) (string, error) {
		t.Error("regenerated", e.Task)
		return "", nil
	}), d, oneSlot); err != nil {
		t.Fatal(err)
	}
}

func TestSurveyCandidates(t *testing.T) {
	base := base()
	base.MaxTasks = 32
	p, d, err := Build(base, surveyRoster())
	if err != nil {
		t.Fatal(err)
	}
	find := func(id string) council.Task {
		i := slices.IndexFunc(p.Tasks, func(t council.Task) bool { return t.ID == id })
		if i < 0 {
			t.Fatal("no task", id)
		}
		return p.Tasks[i]
	}
	for _, c := range []struct{ task, raw, want string }{
		{"event/release", "failure", "failure"},
		{"event/release", "partly", ""},
		{"view/1/2", "neutral", "neutral"},
		{"view/1/2", "I rather trust them", ""},
		{"answer/spring/trust/1/2", " no ", "no"},
		{"answer/spring/trust/1/2", "yes no", ""},
		{"answer/spring/tags/1/0", "kind calm", "calm kind"},
		{"answer/spring/tags/1/0", "kind kind", ""},
		{"answer/spring/tags/1/0", "rude", ""},
		{"answer/spring/tags/1/0", "", ""},
		{"answer/spring/note/2/0", " a   b ", "a b"},
		{"answer/spring/note/2/0", "a\x00", ""},
		{"pair/1/2", "old friends", "old friends"},
		{"pair/1/2", "a\x1bb", ""},
		{"pair/1/2", strings.Repeat("a", 1025), ""},
	} {
		got, err := d.Validate(find(c.task), c.raw)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Error(c.task, c.raw, got, err)
		}
	}
	// Perceptions and answers belong to their author.
	for id, actor := range map[string]string{"view/2/1": "employee/2", "answer/spring/trust/1/2": "employee/1", "event/release": "co", "employee/1": "co"} {
		task := find(id)
		if task.Actor != actor || task.Public != (actor == "co") {
			t.Error(id, task.Actor, task.Public)
		}
	}
	key := func(id string) string {
		keys, err := d.UniqueKeys(find(id), "yes")
		if err != nil || len(keys) != 1 {
			t.Fatal(keys, err)
		}
		return keys[0].Namespace + "|" + keys[0].Value
	}
	if key("answer/spring/trust/1/2") == key("answer/autumn/trust/1/2") {
		t.Error("attempts share a key")
	}
}

func TestChangedRosterRefused(t *testing.T) {
	ctx := t.Context()
	base := base()
	base.MaxTasks = 32
	p, d, err := Build(base, surveyRoster())
	if err != nil {
		t.Fatal(err)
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
	if _, err = db.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	silent := generator(func(_ context.Context, e council.Envelope) (string, error) {
		t.Error("called", e.Task)
		return "", nil
	})
	other := base
	other.Scenario = "year2"
	for name, edit := range map[string]func(*Roster){
		"company":  func(r *Roster) { r.Company = "rival" },
		"scenario": func(*Roster) {},
		"question": func(r *Roster) { r.Surveys[0].Questions[0].Text += " " },
		"event":    func(r *Roster) { r.Events[0].Title = "Cancellation of project Q" },
		"memory":   func(r *Roster) { r.Views[0].Events = nil },
	} {
		changed := surveyRoster()
		edit(&changed)
		host := base
		if name == "scenario" {
			host = other
		}
		_, rebuilt, err := Build(host, changed)
		if err != nil {
			t.Fatal(name, err)
		}
		r, err := db.Resume(ctx, p.World, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Execute(ctx, silent, rebuilt, oneSlot); !errors.Is(err, council.ErrValidator) {
			t.Error(name, err)
		}
	}
	r, err := db.Resume(ctx, p.World, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for id, status := range r.Status() {
		if status.State != "pending" {
			t.Fatal(id, status)
		}
	}
	answers := generator(func(_ context.Context, e council.Envelope) (string, error) {
		kind, _, _ := strings.Cut(e.Task, "/")
		switch {
		case e.Task == "employee/1":
			return "Anna Orlova", nil
		case e.Task == "employee/2":
			return "Boris Petrov", nil
		case kind == "event":
			return "success", nil
		case kind == "view":
			return "neutral", nil
		case strings.Contains(e.Task, "/tags/"):
			return "calm", nil
		}
		return "yes", nil
	})
	if err = r.Execute(ctx, answers, d, oneSlot); err != nil {
		t.Fatal(err, r.Status())
	}
}

func TestInvalidSurveyRoster(t *testing.T) {
	question := func(r *Roster) *Question { return &r.Surveys[0].Questions[0] }
	for name, edit := range map[string]func(*Roster){
		"event without participants": func(r *Roster) { r.Events[0].Participants = nil },
		"unknown participant":        func(r *Roster) { r.Events[0].Participants = []int{9} },
		"one outcome":                func(r *Roster) { r.Events[0].Outcomes = []string{"success"} },
		"duplicate event":            func(r *Roster) { r.Events = append(r.Events, r.Events[0]) },
		"view without pair":          func(r *Roster) { r.Pairs = nil },
		"duplicate view":             func(r *Roster) { r.Views[1] = r.Views[0] },
		"view of unknown event":      func(r *Roster) { r.Views[0].Events = []string{"other"} },
		"foreign event":              func(r *Roster) { r.Events[0].Participants = []int{2} },
		"self target":                func(r *Roster) { question(r).Target = 1 },
		"unknown respondent":         func(r *Roster) { question(r).Respondent = 9 },
		"blank question":             func(r *Roster) { question(r).Text = " " },
		"option with space":          func(r *Roster) { question(r).Options = []string{"a b", "c"} },
		"multiple without options":   func(r *Roster) { question(r).Options, question(r).Multiple = nil, true },
		"duplicate question":         func(r *Roster) { r.Surveys[0].Questions = append(r.Surveys[0].Questions, *question(r)) },
		"bad attempt":                func(r *Roster) { r.Surveys[0].Attempt = "a/b" },
		"over task limit": func(r *Roster) {
			for range 32 {
				r.Surveys = append(r.Surveys, Survey{Attempt: fmt.Sprintf("x%d", len(r.Surveys)), Questions: []Question{*question(r)}})
			}
		},
	} {
		base := base()
		base.MaxTasks = 32
		spec := surveyRoster()
		edit(&spec)
		if _, _, err := Build(base, spec); err == nil {
			t.Error("accepted:", name)
		}
	}
}

func TestRosterWithoutSurveysKeepsContract(t *testing.T) {
	p, d, err := Build(base(), roster())
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range p.Tasks {
		if task.Public || task.Actor != "co" {
			t.Error(task)
		}
	}
	if p.Validator != "loudcrowd/roster/v1" || d.ValidatorVersion() != p.Validator {
		t.Error(p.Validator)
	}
	p, _, err = Build(func() council.Plan { b := base(); b.MaxTasks = 32; return b }(), surveyRoster())
	if err != nil || !strings.HasPrefix(p.Validator, "loudcrowd/roster/v2/") {
		t.Error(p.Validator, err)
	}
}
