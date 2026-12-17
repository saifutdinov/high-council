// Package loudcrowd expands a trusted company roster into durable generation tasks.
package loudcrowd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	council "high-council"
)

type Department struct{ ID, Parent string }
type Employee struct {
	// Number is a stable positive position in the company's personnel plan.
	Number     int
	Department string
}
type Pair struct{ A, B int }

// Event is one objective fact. The model picks exactly one declared outcome.
type Event struct {
	ID, Title    string
	Participants []int
	Outcomes     []string
}

// View is the private trust of From in To, within a declared pair.
type View struct {
	From, To int
	// Events that From took part in and recalls here.
	Events []string
}

// Question asks one respondent. Target is zero when the question has none.
// Without Options the answer is free text.
type Question struct {
	ID, Text           string
	Respondent, Target int
	Options            []string
	Multiple           bool
	Events             []string
}

// Survey is one attempt. A repeated survey is a new Attempt.
type Survey struct {
	Attempt   string
	Questions []Question
}

type Roster struct {
	Company     string
	Attempts    int
	Departments []Department
	Employees   []Employee
	Pairs       []Pair
	Events      []Event
	Views       []View
	Surveys     []Survey
}

const (
	version = "loudcrowd/roster/v1"
	// surveyVersion prefixes the validator of plans with events, views or
	// answers. A hash of their specs follows it, so an older adapter or an
	// edited roster is refused before any task is touched. Uniqueness
	// namespaces stay under version.
	surveyVersion = "loudcrowd/roster/v2"
)

// Trust is the closed scale of a directed perception.
var trust = []string{"fully", "rather_yes", "neutral", "rather_no", "not_at_all"}

// spec is what the trusted roster says about an event, view or answer task.
type spec struct {
	request  string
	deps     []string
	options  []string
	multiple bool
}

type adapter struct {
	prefix, scenario, version string
	specs                     map[string]spec
}

func identifier(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return true
}

func employee(n int) string { return "employee/" + strconv.Itoa(n) }

// Build expands only declared pairs. Database.Create validates the final DAG
// and rejects duplicate positions, cycles and missing references before dispatch.
func Build(p council.Plan, r Roster) (council.Plan, council.KeyedDomain, error) {
	invalid := errors.New("invalid company roster")
	if !identifier(r.Company) || !identifier(p.Scenario) || r.Attempts <= 0 || len(p.Tasks) != 0 || len(r.Departments) == 0 ||
		p.Version != 0 && p.Version != 5 {
		return council.Plan{}, nil, invalid
	}
	count := len(r.Departments) + len(r.Employees) + len(r.Pairs) + len(r.Events) + len(r.Views)
	for _, survey := range r.Surveys {
		count += len(survey.Questions)
	}
	if count > p.MaxTasks {
		return council.Plan{}, nil, invalid
	}
	extended := len(r.Events)+len(r.Views)+len(r.Surveys) > 0
	d := adapter{version + "/" + r.Company + "/", p.Scenario, version, map[string]spec{}}
	p.Version = 5
	// Once respondents are actors, company facts must be public to reach them.
	// Which of them a task gets is decided by its dependencies.
	add := func(id string, deps ...string) {
		p.Tasks = append(p.Tasks, council.Task{ID: id, Scope: d.scope(id), Actor: r.Company, Public: extended, Depends: deps, Attempts: r.Attempts})
	}
	private := func(id string, actor int, deps []string) {
		p.Tasks = append(p.Tasks, council.Task{ID: id, Scope: d.scope(id), Actor: employee(actor), Depends: deps, Attempts: r.Attempts})
	}
	for _, dept := range r.Departments {
		if !identifier(dept.ID) || dept.Parent != "" && !identifier(dept.Parent) {
			return council.Plan{}, nil, invalid
		}
		id := "department/" + dept.ID
		if dept.Parent == "" {
			add(id)
		} else {
			add(id, "department/"+dept.Parent)
		}
	}
	for _, person := range r.Employees {
		if person.Number <= 0 || !identifier(person.Department) {
			return council.Plan{}, nil, invalid
		}
		add(employee(person.Number), "department/"+person.Department)
	}
	departments := make(map[int]string, len(r.Employees))
	for _, person := range r.Employees {
		departments[person.Number] = "department/" + person.Department
	}
	seen := make(map[Pair]bool)
	for _, pair := range r.Pairs {
		if pair.A <= 0 || pair.B <= 0 || pair.A == pair.B {
			return council.Plan{}, nil, invalid
		}
		if pair.A > pair.B {
			pair.A, pair.B = pair.B, pair.A
		}
		if seen[pair] {
			continue
		}
		seen[pair] = true
		add(pairID(pair.A, pair.B), employee(pair.A), employee(pair.B))
	}
	events := make(map[string]Event, len(r.Events))
	for _, e := range r.Events {
		id := "event/" + e.ID
		if _, ok := events[e.ID]; ok || !identifier(e.ID) || !text(e.Title) || len(e.Participants) == 0 || !options(e.Outcomes) {
			return council.Plan{}, nil, invalid
		}
		deps := make([]string, 0, len(e.Participants))
		for _, n := range e.Participants {
			if departments[n] == "" || slices.Contains(deps, employee(n)) {
				return council.Plan{}, nil, invalid
			}
			deps = append(deps, employee(n))
		}
		events[e.ID] = e
		d.specs[id] = newSpec(fmt.Sprintf("What happened: %q. Return only one outcome ID", e.Title), deps, e.Outcomes, false)
		add(id, deps...)
	}
	// recall returns the event dependencies an employee may remember and the
	// titles that give their outcomes a meaning.
	recall := func(n int, ids []string) (deps []string, titles string, ok bool) {
		for _, id := range ids {
			if !slices.Contains(events[id].Participants, n) || slices.Contains(deps, "event/"+id) {
				return nil, "", false
			}
			deps = append(deps, "event/"+id)
			titles += fmt.Sprintf(" You remember event/%s: %q.", id, events[id].Title)
		}
		return deps, titles, true
	}
	// about lists what one employee knows when thinking about another.
	about := func(from, to int) []string {
		deps := []string{employee(from), departments[from]}
		if to == 0 {
			return deps
		}
		deps = append(deps, employee(to))
		if departments[to] != departments[from] {
			deps = append(deps, departments[to])
		}
		if pair := (Pair{min(from, to), max(from, to)}); seen[pair] {
			deps = append(deps, pairID(pair.A, pair.B))
		}
		return deps
	}
	for _, view := range r.Views {
		id := viewID(view.From, view.To)
		memory, titles, ok := recall(view.From, view.Events)
		if _, dup := d.specs[id]; dup || !ok || !seen[Pair{min(view.From, view.To), max(view.From, view.To)}] {
			return council.Plan{}, nil, invalid
		}
		deps := append(about(view.From, view.To), memory...)
		d.specs[id] = newSpec(fmt.Sprintf("How much does employee %d privately trust employee %d?%s Return only one ID", view.From, view.To, titles), deps, trust, false)
		private(id, view.From, deps)
	}
	for _, survey := range r.Surveys {
		for _, q := range survey.Questions {
			id := fmt.Sprintf("answer/%s/%s/%d/%d", survey.Attempt, q.ID, q.Respondent, q.Target)
			memory, titles, ok := recall(q.Respondent, q.Events)
			if _, dup := d.specs[id]; dup || !ok || !identifier(survey.Attempt) || !identifier(q.ID) || !text(q.Text) ||
				departments[q.Respondent] == "" || q.Target != 0 && (departments[q.Target] == "" || q.Target == q.Respondent) ||
				len(q.Options) > 0 && !options(q.Options) || len(q.Options) == 0 && q.Multiple {
				return council.Plan{}, nil, invalid
			}
			deps := append(about(q.Respondent, q.Target), memory...)
			if view := viewID(q.Respondent, q.Target); d.specs[view].request != "" {
				deps = append(deps, view)
			}
			request := fmt.Sprintf("You are employee %d. Answer the survey question %q.", q.Respondent, q.Text)
			if q.Target != 0 {
				request += fmt.Sprintf(" The question is about employee %d.", q.Target)
			}
			request += titles
			switch {
			case len(q.Options) == 0:
				request += " Return only a short answer"
			case q.Multiple:
				request += " Return only option IDs separated by spaces"
			default:
				request += " Return only one option ID"
			}
			d.specs[id] = newSpec(request, deps, q.Options, q.Multiple)
			private(id, q.Respondent, deps)
		}
	}
	if extended {
		d.version = surveyVersion + "/" + d.digest()
	}
	if p.Validator != "" && p.Validator != d.version {
		return council.Plan{}, nil, invalid
	}
	p.Validator = d.version
	return p, d, nil
}

// digest covers the company and scenario too: stored scopes carry both.
func (d adapter) digest() string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%q %q\n", d.prefix, d.scenario)
	for _, id := range slices.Sorted(maps.Keys(d.specs)) {
		s := d.specs[id]
		_, _ = fmt.Fprintf(h, "%q %q %q %q %t\n", id, s.request, s.deps, s.options, s.multiple)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func pairID(a, b int) string     { return fmt.Sprintf("pair/%d/%d", a, b) }
func viewID(from, to int) string { return fmt.Sprintf("view/%d/%d", from, to) }
func text(s string) bool {
	return len(s) <= 1024 && utf8.ValidString(s) && strings.TrimSpace(s) != "" && !strings.ContainsRune(s, 0)
}

func options(list []string) bool {
	if len(list) < 2 || len(list) > 16 {
		return false
	}
	for i, o := range list {
		if !identifier(o) || slices.Contains(list[:i], o) {
			return false
		}
	}
	return true
}

func newSpec(request string, deps, choices []string, multiple bool) spec {
	choices = slices.Clone(choices)
	if len(choices) > 0 {
		request += " from: " + strings.Join(choices, " ")
	}
	return spec{request, slices.Clone(deps), choices, multiple}
}

// perScenario reports task kinds that may differ between simulation scenarios.
func perScenario(id string) bool {
	kind, _, _ := strings.Cut(id, "/")
	return kind == "pair" || kind == "view" || kind == "answer"
}

func (d adapter) scope(id string) string {
	if perScenario(id) {
		return d.prefix + "scenario/" + d.scenario + "/" + id
	}
	return d.prefix + id
}

func (d adapter) ValidatorVersion() string { return d.version }

func (d adapter) Context(t council.Task, facts map[string]string) (string, error) {
	if t.Scope != d.scope(t.ID) {
		return "", errors.New("roster scope mismatch")
	}
	var b strings.Builder
	kind, _, _ := strings.Cut(t.ID, "/")
	var request string
	deps := t.Depends
	switch kind {
	case "employee":
		request = "Return only a full name of at least two words"
	case "department":
		request = "Return only a department name"
	case "pair":
		request = "Return only one shared relationship description without private thoughts"
	case "event", "view", "answer":
		s, ok := d.specs[t.ID]
		if !ok {
			return "", errors.New("unknown roster task")
		}
		// The roster, not the stored plan, says what this task may see.
		request, deps = s.request, s.deps
	default:
		return "", errors.New("unknown roster task")
	}
	fmt.Fprintf(&b, "%s for %s. Reference data:", request, t.ID)
	for _, id := range deps {
		value, ok := facts[id]
		if !ok {
			return "", errors.New("missing visible company dependency")
		}
		fmt.Fprintf(&b, "\n%s=%q", id, value)
	}
	return b.String(), nil
}

func (d adapter) Validate(t council.Task, raw string) (string, error) {
	invalid := errors.New("invalid roster candidate")
	if t.Scope != d.scope(t.ID) || len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", invalid
	}
	fields := strings.Fields(raw)
	value := strings.Join(fields, " ")
	if value == "" {
		return "", invalid
	}
	if s, ok := d.specs[t.ID]; ok && len(s.options) > 0 {
		var chosen []string
		for _, option := range s.options {
			if slices.Contains(fields, option) {
				chosen = append(chosen, option)
			}
		}
		// Equal lengths mean no unknown or repeated ID.
		if len(chosen) != len(fields) || !s.multiple && len(chosen) != 1 {
			return "", invalid
		}
		return strings.Join(chosen, " "), nil
	}
	limit := 512
	if strings.HasPrefix(t.ID, "pair/") {
		limit = 1024
	}
	if len(value) > limit || strings.HasPrefix(t.ID, "employee/") && len(fields) < 2 {
		return "", invalid
	}
	if strings.HasPrefix(t.ID, "employee/") {
		for _, word := range fields {
			letter := false
			for _, r := range word {
				if unicode.IsLetter(r) {
					letter = true
					continue
				}
				if !letter || (!unicode.IsMark(r) && !strings.ContainsRune("-’'", r)) {
					return "", invalid
				}
				if !unicode.IsMark(r) {
					letter = false
				}
			}
			if !letter {
				return "", invalid
			}
		}
	}
	for _, r := range value {
		if !unicode.IsPrint(r) {
			return "", invalid
		}
	}
	return value, nil
}

func (d adapter) UniqueKeys(t council.Task, value string) ([]council.UniqueKey, error) {
	if t.Scope != d.scope(t.ID) {
		return nil, errors.New("roster scope mismatch")
	}
	kind, id, _ := strings.Cut(t.ID, "/")
	switch kind {
	case "employee":
		return []council.UniqueKey{{Namespace: d.prefix + "full-name", Value: strings.ToLower(value)}, {Namespace: d.prefix + "number", Value: id}}, nil
	case "department":
		return []council.UniqueKey{{Namespace: d.prefix + "department-name", Value: strings.ToLower(value)}}, nil
	case "pair":
		return []council.UniqueKey{{Namespace: d.prefix + "pair/" + d.scenario, Value: id}}, nil
	case "event":
		return []council.UniqueKey{{Namespace: d.prefix + "event", Value: id}}, nil
	case "view", "answer":
		return []council.UniqueKey{{Namespace: d.prefix + kind + "/" + d.scenario, Value: id}}, nil
	default:
		return nil, errors.New("unknown roster task")
	}
}
