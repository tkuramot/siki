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

// AttemptDir is the directory of one attempt of a task, created when the attempt first starts.
func (d StateDir) AttemptDir(taskID string, attempt int) string {
	return filepath.Join(d.TaskDir(taskID), strconv.Itoa(attempt))
}

// PipelineLogFile is the path where the pipeline of a task's attempt writes its output.
func (d StateDir) PipelineLogFile(taskID string, attempt int) string {
	return filepath.Join(d.AttemptDir(taskID, attempt), "pipeline.log")
}

// TokenFile is the path of an attempt's token, which run keeps for relaunching
// it; the log holds only the token's hash (§6.1).
func (d StateDir) TokenFile(taskID string, attempt int) string {
	return filepath.Join(d.AttemptDir(taskID, attempt), "token")
}

// WriteToken stores an attempt's token durably, replacing any left by a start
// that crashed before recording task.started. run calls it before appending
// task.started, so a recorded attempt always has its token (§6.2).
func (d StateDir) WriteToken(taskID string, attempt int, token string) error {
	dir := d.AttemptDir(taskID, attempt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("task %s: %w", taskID, err)
	}
	f, err := os.OpenFile(d.TokenFile(taskID, attempt), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("task %s: write token: %w", taskID, err)
	}
	_, err = f.WriteString(token + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("task %s: write token: %w", taskID, err)
	}
	// MkdirAll may have created every directory from tasks/ down; sync each
	// parent so that their entries survive a power loss too.
	for _, p := range []string{dir, d.TaskDir(taskID), d.join("tasks"), string(d)} {
		if err := syncDir(p); err != nil {
			return fmt.Errorf("task %s: write token: %w", taskID, err)
		}
	}
	return nil
}

// ReadToken returns an attempt's token as stored by WriteToken.
func (d StateDir) ReadToken(taskID string, attempt int) (string, error) {
	data, err := os.ReadFile(d.TokenFile(taskID, attempt))
	if err != nil {
		return "", fmt.Errorf("task %s (attempt %d): read token: %w", taskID, attempt, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// WritePID records the PID of a task's running pipeline. It is only for siki
// task status; it is not a fact, so it is not in the log (§8).
func (d StateDir) WritePID(taskID string, pid int) error {
	return os.WriteFile(d.pidFile(taskID), []byte(strconv.Itoa(pid)+"\n"), 0o644)
}

// ReadPID returns the recorded PID of a task's running pipeline, and false if
// none is recorded.
func (d StateDir) ReadPID(taskID string) (int, bool) {
	data, err := os.ReadFile(d.pidFile(taskID))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid, err == nil
}

// RemovePID removes the recorded PID once the task's pipeline has exited.
// Removing one that is not recorded does nothing.
func (d StateDir) RemovePID(taskID string) error {
	if err := os.Remove(d.pidFile(taskID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (d StateDir) pidFile(taskID string) string { return filepath.Join(d.TaskDir(taskID), "pid") }

func (d StateDir) join(elem ...string) string {
	return filepath.Join(append([]string{string(d)}, elem...)...)
}

// readConfigPath reads which siki.yaml the directory belongs to from its
// config-path file, or returns "" if none is recorded.
func (d StateDir) readConfigPath() (string, error) {
	data, err := os.ReadFile(d.configPathFile())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read config-path: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// writeConfigPath records in the config-path file which siki.yaml the
// directory belongs to, creating the directory if it does not exist (§8).
func (d StateDir) writeConfigPath(configPath string) error {
	if err := os.MkdirAll(string(d), 0o755); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	if err := os.WriteFile(d.configPathFile(), []byte(configPath+"\n"), 0o644); err != nil {
		return fmt.Errorf("write config-path: %w", err)
	}
	return nil
}

func (d StateDir) configPathFile() string { return d.join("config-path") }
