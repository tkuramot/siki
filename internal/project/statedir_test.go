package project

import (
	"path/filepath"
	"testing"
)

func TestStateDirLayout(t *testing.T) {
	d := StateDir("/state/checkout")
	tests := []struct{ got, want string }{
		{d.EventsFile(), "/state/checkout/events.jsonl"},
		{d.EventsLockFile(), "/state/checkout/events.lock"},
		{d.RunLockFile(), "/state/checkout/run.lock"},
		{d.AttemptDir("orders-page", 2), "/state/checkout/tasks/orders-page/2"},
		{d.PipelineLogFile("orders-page", 2), "/state/checkout/tasks/orders-page/2/pipeline.log"},
		{d.TokenFile("orders-page", 2), "/state/checkout/tasks/orders-page/2/token"},
		{d.pidFile("orders-page"), "/state/checkout/tasks/orders-page/pid"},
		{d.configPathFile(), "/state/checkout/config-path"},
	}
	for _, tt := range tests {
		if tt.got != filepath.FromSlash(tt.want) {
			t.Errorf("got %s, want %s", tt.got, tt.want)
		}
	}
}

func TestStateDirConfigPath(t *testing.T) {
	d := StateDir(filepath.Join(t.TempDir(), "p"))
	if got, err := d.readConfigPath(); err != nil || got != "" {
		t.Fatalf("before writeConfigPath: %q, %v", got, err)
	}
	if err := d.writeConfigPath("/work/siki.yaml"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.readConfigPath(); err != nil || got != "/work/siki.yaml" {
		t.Errorf("after writeConfigPath: %q, %v", got, err)
	}
}
