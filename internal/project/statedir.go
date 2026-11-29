package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// StateDir is a project's state directory and the layout inside it (§8).
type StateDir string

// Events is the event log.
func (d StateDir) Events() string { return d.join("events.jsonl") }

// EventsLock is the lock file that serializes appends to the event log.
func (d StateDir) EventsLock() string { return d.join("events.lock") }

// RunLock is the lock that allows one siki project run per project.
func (d StateDir) RunLock() string { return d.join("run.lock") }

// TaskDir is the directory of one task, created when it first starts.
func (d StateDir) TaskDir(taskID string) string { return d.join("tasks", taskID) }

// AttemptLog is where the pipeline of a task's attempt writes its output.
func (d StateDir) AttemptLog(taskID string, attempt int) string {
	return filepath.Join(d.TaskDir(taskID), "attempt-"+strconv.Itoa(attempt)+".log")
}

// PID holds the PID of a task's running pipeline, for siki task status.
func (d StateDir) PID(taskID string) string { return filepath.Join(d.TaskDir(taskID), "pid") }

func (d StateDir) join(elem ...string) string {
	return filepath.Join(append([]string{string(d)}, elem...)...)
}

// configPath returns the siki.yaml the directory belongs to, or "" if none is recorded.
func (d StateDir) configPath() (string, error) {
	data, err := os.ReadFile(d.join("config-path"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read config-path: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// create makes the directory and records the siki.yaml it belongs to.
func (d StateDir) create(configPath string) error {
	if err := os.MkdirAll(string(d), 0o755); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	if err := os.WriteFile(d.join("config-path"), []byte(configPath+"\n"), 0o644); err != nil {
		return fmt.Errorf("write config-path: %w", err)
	}
	return nil
}
