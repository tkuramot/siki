package project

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tkuramot/siki/internal/config"
)

func TestInitAndFind(t *testing.T) {
	stateHome := t.TempDir()
	dir := filepath.Join(t.TempDir(), "Checkout V2")
	sub := filepath.Join(dir, "worktree", "src")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Nearest(dir, stateHome); err == nil {
		t.Fatal("Nearest before init succeeded")
	}
	p, err := Init(dir, stateHome, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "checkout-v2" {
		t.Errorf("template name = %q, want checkout-v2", p.Name)
	}

	byDir, err := Nearest(sub, stateHome)
	if err != nil || byDir.ConfigPath != p.ConfigPath {
		t.Errorf("Nearest from a subdirectory = %v, %v", byDir, err)
	}
	byName, err := Named("checkout-v2", stateHome)
	if err != nil || byName.ConfigPath != p.ConfigPath {
		t.Errorf("Named = %v, %v", byName, err)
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
	if _, err := Nearest(two, stateHome); err == nil {
		t.Error("Nearest of the other siki.yaml succeeded")
	}
	if _, err := Init(two, stateHome, true); err != nil {
		t.Errorf("Init --force: %v", err)
	}
	if _, err := Nearest(two, stateHome); err != nil {
		t.Errorf("Nearest after --force: %v", err)
	}
}

// Named reads only config-path, so a malformed siki.yaml does not
// stop it; ReadConfig parses the file and checks it still names the project (§8).
func TestNamedDoesNotParse(t *testing.T) {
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
			p, err := Named("one", stateHome)
			if err != nil {
				t.Fatalf("Named: %v", err)
			}
			if p.Name != "one" || p.ConfigPath != configPath || p.StateDir != StateDir(filepath.Join(stateHome, "one")) {
				t.Errorf("Named = %+v", p)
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

// State lives where §8 says, so a change here would hide every project's state.
func TestStateHome(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    string
		wantErr bool
	}{
		{name: "XDG_STATE_HOME", env: map[string]string{"XDG_STATE_HOME": "/xdg", "HOME": "/home/u"}, want: "/xdg/siki"},
		{name: "HOME", env: map[string]string{"HOME": "/home/u"}, want: "/home/u/.local/state/siki"},
		{name: "neither", env: map[string]string{}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := StateHome(func(k string) string { return tt.env[k] })
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("StateHome = %q, %v; want %q, wantErr %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// Named validates the name before joining it to stateHome, so --project and
// $SIKI_PROJECT cannot reach outside it.
func TestNamedRejects(t *testing.T) {
	root := t.TempDir()
	stateHome := filepath.Join(root, "siki")
	// A recorded project outside stateHome, which only the name check keeps out of reach.
	if err := StateDir(filepath.Join(root, "escape")).writeConfigPath("/elsewhere/siki.yaml"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"../escape", "never-initialized"} {
		if p, err := Named(n, stateHome); err == nil {
			t.Errorf("Named(%q) = %+v, want an error", n, p)
		}
	}
}

// init writes a template whose name must parse, whatever the directory is called.
func TestTemplateName(t *testing.T) {
	tests := []struct{ dir, want string }{
		{"Checkout V2", "checkout-v2"},
		{"--a__b--", "a-b"},
		{"注文API", "api"},
		{"プロジェクト", "project"},
	}
	for _, tt := range tests {
		if got := templateName(tt.dir); got != tt.want {
			t.Errorf("templateName(%q) = %q, want %q", tt.dir, got, tt.want)
		}
	}
}
