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

// EventsFile is the path of the event log.
func (d StateDir) EventsFile() string { return d.join("events.jsonl") }

// EventsLockFile is the path of the lock file that serializes appends to the event log.
func (d StateDir) EventsLockFile() string { return d.join("events.lock") }

// RunLockFile is the path of the lock that allows one siki project run per project.
func (d StateDir) RunLockFile() string { return d.join("run.lock") }

// TaskDir is the directory of one task, created when it first starts.
func (d StateDir) TaskDir(taskID string) string { return d.join("tasks", taskID) }

// AttemptLogFile is the path where the pipeline of a task's attempt writes its output.
func (d StateDir) AttemptLogFile(taskID string, attempt int) string {
	return filepath.Join(d.TaskDir(taskID), "attempt-"+strconv.Itoa(attempt)+".log")
}

// PIDFile is the path of the file holding the PID of a task's running pipeline, for siki task status.
func (d StateDir) PIDFile(taskID string) string { return filepath.Join(d.TaskDir(taskID), "pid") }

func (d StateDir) join(elem ...string) string {
	return filepath.Join(append([]string{string(d)}, elem...)...)
}

// readConfigPath reads which siki.yaml the directory belongs to from its
// config-path file, or returns "" if none is recorded.
func (d StateDir) readConfigPath() (string, error) {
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
