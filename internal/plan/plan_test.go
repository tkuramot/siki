package plan

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	milestones := []string{"ready"}
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{name: "empty", yaml: ""},
		{name: "bare and milestone deps", yaml: `
tasks:
  - id: a
    vars: {repo: backend, restart: 1}
  - id: b
    deps: [a]
  - id: c
    deps:
      - {task_id: b, milestone: ready}
`},
		{name: "dependency outside the plan", yaml: "tasks: [{id: a, deps: [done-elsewhere]}]"},
		{name: "JSON", yaml: `{"tasks": [{"id": "a"}, {"id": "b", "deps": ["a", {"task_id": "a", "milestone": "ready"}], "vars": {"repo": "backend"}}]}`},
		{name: "second document", yaml: "tasks: [{id: a}]\n---\ntasks: [{id: b}]", wantErr: true},
		{name: "unknown task key", yaml: "tasks: [{id: a, holds: [x]}]", wantErr: true},
		{name: "unknown dependency key", yaml: "tasks: [{id: a}, {id: b, deps: [{task: a}]}]", wantErr: true},
		{name: "malformed ID", yaml: "tasks: [{id: A_1}]", wantErr: true},
		{name: "malformed var key", yaml: "tasks: [{id: a, vars: {Repo: x}}]", wantErr: true},
		{name: "duplicate ID", yaml: "tasks: [{id: a}, {id: a}]", wantErr: true},
		{name: "undeclared milestone", yaml: "tasks: [{id: a}, {id: b, deps: [{task_id: a, milestone: merged}]}]", wantErr: true},
		{name: "self dependency", yaml: "tasks: [{id: a, deps: [a]}]", wantErr: true},
		{name: "cycle", yaml: "tasks: [{id: a, deps: [c]}, {id: b, deps: [a]}, {id: c, deps: [b]}]", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml), milestones)
			if (err != nil) != tt.wantErr {
				t.Errorf("Parse err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestParseValues(t *testing.T) {
	p, err := Parse([]byte(`
tasks:
  - id: a
    vars: {restart: 1}
  - id: b
    deps: [a, {task_id: a, milestone: ready}]
`), []string{"ready"})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Tasks[0].Vars["restart"]; got != "1" {
		t.Errorf("var = %q, want the string 1", got)
	}
	want := []Dep{{TaskID: "a"}, {TaskID: "a", Milestone: "ready"}}
	if !slices.Equal(p.Tasks[1].Deps, want) {
		t.Errorf("deps = %v, want %v", p.Tasks[1].Deps, want)
	}
}

// The plan in plan.applied has the shape of a task in siki task show --json,
// empty fields included (D14).
func TestTaskJSON(t *testing.T) {
	tests := []struct {
		name string
		task Task
		want string
	}{
		{name: "empty", task: Task{ID: "a"}, want: `{"id":"a","title":"","deps":[],"vars":{}}`},
		{
			name: "full",
			task: Task{ID: "b", Title: "B", Deps: []Dep{{TaskID: "a"}, {TaskID: "c", Milestone: "ready"}}, Vars: map[string]string{"repo": "x"}},
			want: `{"id":"b","title":"B","deps":[{"task_id":"a"},{"task_id":"c","milestone":"ready"}],"vars":{"repo":"x"}}`,
		},
		{name: "html characters", task: Task{ID: "a", Title: "<a&b>"}, want: `{"id":"a","title":"<a&b>","deps":[],"vars":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Called directly: json.Marshal would escape & < > again around it.
			got, err := tt.task.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}
