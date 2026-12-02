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
	if p.Name != "checkout-v2" {
		t.Errorf("template name = %q, want checkout-v2", p.Name)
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

// Resolving by name reads only config-path, so a malformed siki.yaml does not
// stop it; ReadConfig parses the file and checks it still names the project (§8).
func TestResolveByNameDoesNotParse(t *testing.T) {
	stateHome := t.TempDir()
	dir := t.TempDir()
	configPath := filepath.Join(dir, ConfigFile)
	if err := os.WriteFile(configPath, []byte("name: one\npipeline: [x]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(dir, stateHome, false); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		content  string
		wantRead string // substring of ReadConfig's error, or "" for success
	}{
		{name: "valid", content: "name: one\npipeline: [x]\n"},
		{name: "malformed", content: "name: one\npipelin", wantRead: "siki.yaml"},
		{name: "unknown key", content: "name: one\npipeline: [x]\nresourc: []\n", wantRead: "siki.yaml"},
		{name: "renamed", content: "name: two\npipeline: [x]\n", wantRead: "names project two, not one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(configPath, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			p, err := Resolve("one", t.TempDir(), stateHome)
			if err != nil {
				t.Fatalf("Resolve by name: %v", err)
			}
			if p.Name != "one" || p.ConfigPath != configPath || p.StateDir != StateDir(filepath.Join(stateHome, "one")) {
				t.Errorf("Resolve by name = %+v", p)
			}
			_, err = p.ReadConfig()
			if tt.wantRead == "" {
				if err != nil {
					t.Errorf("ReadConfig: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantRead) {
				t.Errorf("ReadConfig err = %v, want one containing %q", err, tt.wantRead)
			}
		})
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
		p := &Project{ConfigPath: "/work/checkout/siki.yaml"}
		cfg := &config.Config{Pipeline: slices.Clone(tt.pipeline)}
		if got := p.PipelineCommand(cfg); !slices.Equal(got, tt.want) {
			t.Errorf("PipelineCommand() for %v = %v, want %v", tt.pipeline, got, tt.want)
		}
		if !slices.Equal(cfg.Pipeline, tt.pipeline) {
			t.Errorf("PipelineCommand() changed the configuration to %v", cfg.Pipeline)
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
