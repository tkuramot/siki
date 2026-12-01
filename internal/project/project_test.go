package project

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tkuramot/siki/internal/config"
)

func TestInitAndResolve(t *testing.T) {
	stateHome := t.TempDir()
	dir := filepath.Join(t.TempDir(), "Checkout V2")
	sub := filepath.Join(dir, "worktree", "src")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Resolve("", dir, stateHome); err == nil {
		t.Fatal("Resolve before init succeeded")
	}
	p, err := Init(dir, stateHome, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Config.Name != "checkout-v2" {
		t.Errorf("template name = %q, want checkout-v2", p.Config.Name)
	}

	byDir, err := Resolve("", sub, stateHome)
	if err != nil || byDir.ConfigPath != p.ConfigPath {
		t.Errorf("Resolve from a subdirectory = %v, %v", byDir, err)
	}
	byName, err := Resolve("checkout-v2", t.TempDir(), stateHome)
	if err != nil || byName.ConfigPath != p.ConfigPath {
		t.Errorf("Resolve by name = %v, %v", byName, err)
	}
}

func TestInitRefusesAnotherConfigWithTheSameName(t *testing.T) {
	stateHome := t.TempDir()
	one, two := t.TempDir(), t.TempDir()
	for _, dir := range []string{one, two} {
		if err := os.WriteFile(filepath.Join(dir, ConfigFile), []byte("name: same\npipeline: [x]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Init(one, stateHome, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(two, stateHome, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("second Init err = %v, want a refusal naming --force", err)
	}
	if _, err := Resolve("", two, stateHome); err == nil {
		t.Error("Resolve of the other siki.yaml succeeded")
	}
	if _, err := Init(two, stateHome, true); err != nil {
		t.Errorf("Init --force: %v", err)
	}
	if _, err := Resolve("", two, stateHome); err != nil {
		t.Errorf("Resolve after --force: %v", err)
	}
}

func TestPipelineCommand(t *testing.T) {
	tests := []struct {
		pipeline []string
		want     []string
	}{
		{[]string{"./pipeline", "--fast"}, []string{"/work/checkout/pipeline", "--fast"}},
		{[]string{"bin/pipeline"}, []string{"/work/checkout/bin/pipeline"}},
		{[]string{"/usr/local/bin/pipeline"}, []string{"/usr/local/bin/pipeline"}},
		{[]string{"pipeline"}, []string{"pipeline"}},
	}
	for _, tt := range tests {
		p := &Project{Config: &config.Config{Pipeline: slices.Clone(tt.pipeline)}, ConfigPath: "/work/checkout/siki.yaml"}
		if got := p.PipelineCommand(); !slices.Equal(got, tt.want) {
			t.Errorf("PipelineCommand() for %v = %v, want %v", tt.pipeline, got, tt.want)
		}
		if !slices.Equal(p.Config.Pipeline, tt.pipeline) {
			t.Errorf("PipelineCommand() changed the configuration to %v", p.Config.Pipeline)
		}
	}
}

func TestNames(t *testing.T) {
	stateHome := filepath.Join(t.TempDir(), "siki")
	if names, err := Names(stateHome); err != nil || names != nil {
		t.Errorf("Names before any init = %q, %v; want none", names, err)
	}
	for _, n := range []string{"beta", "alpha"} {
		dir := filepath.Join(t.TempDir(), n)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(dir, stateHome, false); err != nil {
			t.Fatal(err)
		}
	}
	// A directory without config-path is not a project.
	if err := os.MkdirAll(filepath.Join(stateHome, "stray"), 0o755); err != nil {
		t.Fatal(err)
	}
	names, err := Names(stateHome)
	if err != nil || !slices.Equal(names, []string{"alpha", "beta"}) {
		t.Errorf("Names = %q, %v; want [alpha beta]", names, err)
	}
}
