package runloop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPipelineExecutable(t *testing.T) {
	tests := []struct {
		name     string
		pipeline []string
		wantErr  bool
	}{
		{name: "relative to siki.yaml", pipeline: []string{"./pipeline"}},
		{name: "in PATH", pipeline: []string{"sh", "-c", "true"}},
		{name: "missing", pipeline: []string{"./missing"}, wantErr: true},
		{name: "missing from PATH", pipeline: []string{"siki-no-such-command"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := newProject(t)
			p.Config.Pipeline = tt.pipeline
			if err := checkPipelineExecutable(p); (err != nil) != tt.wantErr {
				t.Errorf("checkPipelineExecutable err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// spawn runs the pipeline per §6.1: in the directory of siki.yaml, with the
// three variables, writing to the attempt's log.
func TestSpawn(t *testing.T) {
	p, _ := newProject(t, "ok")
	pl, err := spawn(p, "ok", 2, "tok")
	if err != nil {
		t.Fatal(err)
	}
	ex := pl.wait()
	if ex.exitCode == nil || *ex.exitCode != 0 {
		t.Errorf("exit = %v, want 0", ex.exitCode)
	}
	out, err := os.ReadFile(p.StateDir.PipelineLogFile("ok", 2))
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := filepath.EvalSymlinks(p.Dir())
	want := "project=test task=ok token=tok dir=" + dir
	if !strings.Contains(string(out), want) {
		t.Errorf("pipeline output = %q, want %q", out, want)
	}
}
