package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
