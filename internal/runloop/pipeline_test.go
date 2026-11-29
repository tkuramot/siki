package runloop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPipeline(t *testing.T) {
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
			p, st := newProject(t)
			p.Config.Pipeline = tt.pipeline
			r := &runner{p: p, store: st}
			if err := r.checkPipeline(); (err != nil) != tt.wantErr {
				t.Errorf("checkPipeline err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// spawn runs the pipeline per §6.1: in the directory of siki.yaml, with the
// three variables, writing to the attempt's log.
func TestSpawn(t *testing.T) {
	p, st := newProject(t, "ok")
	r := &runner{p: p, store: st, pipelines: map[string]*pipeline{}}
	pl, err := r.spawn("ok", 2, "tok")
	if err != nil {
		t.Fatal(err)
	}
	ex := pl.wait()
	if ex.exitCode == nil || *ex.exitCode != 0 {
		t.Errorf("exit = %v, want 0", ex.exitCode)
	}
	out, err := os.ReadFile(p.StateDir.AttemptLogFile("ok", 2))
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := filepath.EvalSymlinks(p.Dir())
	want := "project=test task=ok token=tok dir=" + dir
	if !strings.Contains(string(out), want) {
		t.Errorf("pipeline output = %q, want %q", out, want)
	}
	if _, err := os.Stat(p.StateDir.PIDFile("ok")); err != nil {
		t.Errorf("pid file: %v", err)
	}
	r.forget("ok")
	if _, err := os.Stat(p.StateDir.PIDFile("ok")); !os.IsNotExist(err) {
		t.Errorf("pid file after forget: %v", err)
	}
}
