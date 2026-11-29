package project

import (
	"path/filepath"
	"testing"
)

func TestStateDirLayout(t *testing.T) {
	d := StateDir("/state/checkout")
	tests := []struct{ got, want string }{
		{d.Events(), "/state/checkout/events.jsonl"},
		{d.EventsLock(), "/state/checkout/events.lock"},
		{d.RunLock(), "/state/checkout/run.lock"},
		{d.AttemptLog("orders-page", 2), "/state/checkout/tasks/orders-page/attempt-2.log"},
		{d.PID("orders-page"), "/state/checkout/tasks/orders-page/pid"},
	}
	for _, tt := range tests {
		if tt.got != filepath.FromSlash(tt.want) {
			t.Errorf("got %s, want %s", tt.got, tt.want)
		}
	}
}

func TestStateDirConfigPath(t *testing.T) {
	d := StateDir(filepath.Join(t.TempDir(), "p"))
	if got, err := d.configPath(); err != nil || got != "" {
		t.Fatalf("before create: %q, %v", got, err)
	}
	if err := d.create("/work/siki.yaml"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.configPath(); err != nil || got != "/work/siki.yaml" {
		t.Errorf("after create: %q, %v", got, err)
	}
}
