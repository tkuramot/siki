package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/core/coretest"
	"github.com/tkuramot/siki/internal/project"
)

// The task JSON is a contract (§6.3): every field, spelled out, never the token.
func TestTaskViewContract(t *testing.T) {
	p := &project.Project{
		Config:   viewConfig(config.Resource{Name: "agents", Capacity: 1}),
		StateDir: project.StateDir(t.TempDir()),
	}
	b, _ := coretest.Replay(t,
		coretest.Applied(coretest.Task("a"), coretest.Task("b", coretest.OnMilestone("a", "ready"), coretest.OnDone("a"))),
		coretest.Started("a", 1),
		coretest.Requested("a", "agents"),
		coretest.Paused(),
	)
	logA := p.StateDir.PipelineLogFile("a", 1)
	exit := 3
	tests := []struct {
		name string
		task *core.Task
		want string
	}{
		{
			name: "active, waiting for a resource",
			task: b.Tasks.Get("a"),
			want: `{"id":"a","title":"","in_plan":true,"state":"active","attempt":1,"deps":[],"milestones":[],"resources":[],"vars":{},"outputs":{},` +
				`"waiting_for":[{"kind":"resource","resources":["agents"],"since":"0001-01-01T00:00:00Z"}],"pipeline_log":"` + logA + `"}`,
		},
		{
			name: "pending, waiting for the pause and its dependencies",
			task: b.Tasks.Get("b"),
			want: `{"id":"b","title":"","in_plan":true,"state":"pending","attempt":0,"deps":[{"task_id":"a","milestone":"ready"},{"task_id":"a"}],"milestones":[],"resources":[],"vars":{},"outputs":{},` +
				`"waiting_for":[{"kind":"pause"},{"kind":"dependency","task_id":"a","milestone":"ready"},{"kind":"dependency","task_id":"a"}]}`,
		},
		{
			name: "failed with an exit code",
			task: &core.Task{ID: "c", State: core.Failed, Attempt: 1, ExitCode: &exit, TokenHash: "secret"},
			want: `{"id":"c","title":"","in_plan":false,"state":"failed","attempt":1,"deps":[],"milestones":[],"resources":[],"vars":{},"outputs":{},"waiting_for":[],"exit_code":3,"pipeline_log":"` +
				p.StateDir.PipelineLogFile("c", 1) + `"}`,
		},
		{
			name: "failed without an exit code",
			task: &core.Task{ID: "d", State: core.Failed, Attempt: 1, Error: "signal: killed"},
			want: `{"id":"d","title":"","in_plan":false,"state":"failed","attempt":1,"deps":[],"milestones":[],"resources":[],"vars":{},"outputs":{},"waiting_for":[],"error":"signal: killed","pipeline_log":"` +
				p.StateDir.PipelineLogFile("d", 1) + `"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(taskView(p, b, tt.task))
			if err != nil {
				t.Fatal(err)
			}
			got := string(data)
			if strings.Contains(got, "secret") || strings.Contains(got, "token") {
				t.Errorf("task JSON contains the token: %s", got)
			}
			if got != tt.want {
				t.Errorf("task JSON = %s\nwant %s", got, tt.want)
			}
		})
	}
}

// States and kinds are wire values of the contract, pinned apart from core's constants (§11.1).
func TestKindContract(t *testing.T) {
	states := map[core.TaskState]string{core.Pending: "pending", core.Active: "active", core.Done: "done", core.Failed: "failed"}
	for s, want := range states {
		if got := taskState(s); got != want {
			t.Errorf("taskState(%s) = %s, want %s", s, got, want)
		}
	}
	waits := map[core.WaitKind]string{
		core.WaitPaused:    "pause",
		core.WaitDepDone:   "dependency",
		core.WaitMilestone: "dependency",
		core.WaitDepth:     "speculation_depth",
		core.WaitResource:  "resource",
	}
	for k, want := range waits {
		if got := waitKind(k); got != want {
			t.Errorf("waitKind(%s) = %s, want %s", k, got, want)
		}
	}
	changes := map[core.ChangeKind]string{
		core.ChangeAdded:    "add",
		core.ChangeModified: "modify",
		core.ChangeRestored: "restore",
		core.ChangeRemoved:  "remove",
	}
	for k, want := range changes {
		if got := changeKind(k); got != want {
			t.Errorf("changeKind(%s) = %s, want %s", k, got, want)
		}
	}
}

func TestApplyViewContract(t *testing.T) {
	seq := int64(7)
	tests := []struct {
		name    string
		planSeq *int64
		want    string
	}{
		{name: "applied", planSeq: &seq, want: `{"base_seq":6,"plan_seq":7,"changes":[{"task_id":"a","kind":"add","fields":[]},{"task_id":"b","kind":"modify","fields":["deps"]}]}`},
		{name: "dry run", want: `{"base_seq":6,"changes":[{"task_id":"a","kind":"add","fields":[]},{"task_id":"b","kind":"modify","fields":["deps"]}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(applyView(6, []core.Change{
				{TaskID: "a", Kind: core.ChangeAdded},
				{TaskID: "b", Kind: core.ChangeModified, Fields: []core.ChangeField{core.FieldDeps}},
			}, tt.planSeq))
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.want {
				t.Errorf("apply JSON = %s\nwant %s", data, tt.want)
			}
		})
	}
}

// Holders and waiters carry what resource list shows people (D14).
func TestResourceViewContract(t *testing.T) {
	p := &project.Project{Config: viewConfig(config.Resource{Name: "agents", Capacity: 1})}
	b, _ := coretest.Replay(t,
		coretest.Applied(coretest.Task("a"), coretest.Task("b")),
		coretest.Started("a", 1),
		coretest.Requested("a", "agents"), // seq 3
		coretest.Granted("a", 3, "agents"),
		coretest.Started("b", 1),
		coretest.Requested("b", "agents"),
	)
	data, err := json.Marshal(resourceViews(p, b))
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"name":"agents","capacity":1,"holders":[{"task_id":"a","attempt":1,"since":"0001-01-01T00:00:00Z"}],"waiters":[{"task_id":"b","attempt":1,"since":"0001-01-01T00:00:00Z"}]}]`
	if string(data) != want {
		t.Errorf("resource JSON = %s\nwant %s", data, want)
	}
}

// The project JSON carries what siki.yaml declares beside the board (§6.3).
func TestProjectViewContract(t *testing.T) {
	p := &project.Project{
		Config:   viewConfig(config.Resource{Name: "agents", Capacity: 1}),
		StateDir: project.StateDir(t.TempDir()),
	}
	b, _ := coretest.Replay(t, coretest.Paused())
	data, err := json.Marshal(projectView(p, b))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"test","paused":true,"plan_seq":0,"last_seq":1,"milestones":["ready","merged"],"limits":{"speculation_depth":1},"tasks":[],` +
		`"resources":[{"name":"agents","capacity":1,"holders":[],"waiters":[]}]}`
	if string(data) != want {
		t.Errorf("project JSON = %s\nwant %s", data, want)
	}
}

// viewConfig is a siki.yaml of project test declaring the resources.
func viewConfig(resources ...config.Resource) *config.Config {
	return &config.Config{Name: "test", Pipeline: []string{"./pipeline"}, Declarations: *coretest.Declarations(1, resources...)}
}
