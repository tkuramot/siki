//go:build unix

package runloop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// pipeline is one running pipeline process.
type pipeline struct {
	taskID  string
	attempt int
	cmd     *exec.Cmd
}

// exit is a pipeline's exit as observed by run.
type exit struct {
	taskID   string
	attempt  int
	exitCode *int // nil when the pipeline was killed or never started
}

// checkPipeline refuses to run when pipeline[0] is not an executable, so a
// typo does not fail every startable task (§6.2).
func (r *runner) checkPipeline() error {
	name := r.p.Config.Pipeline[0]
	if strings.Contains(name, "/") && !filepath.IsAbs(name) {
		name = filepath.Join(r.p.Dir(), name)
	}
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("pipeline %s: %w", r.p.Config.Pipeline[0], err)
	}
	return nil
}

// spawn starts the pipeline of a task's attempt as §6.1 describes: in the
// directory of siki.yaml, stdin from /dev/null, output appended to the
// attempt's log, and the three SIKI_ variables added to the environment.
func (r *runner) spawn(taskID string, attempt int, token string) (*pipeline, error) {
	dir := r.p.StateDir
	if err := os.MkdirAll(dir.TaskDir(taskID), 0o755); err != nil {
		return nil, fmt.Errorf("task %s: %w", taskID, err)
	}
	out, err := os.OpenFile(dir.AttemptLogFile(taskID, attempt), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("task %s: open log: %w", taskID, err)
	}
	defer out.Close()

	cfg := r.p.Config
	cmd := exec.Command(cfg.Pipeline[0], cfg.Pipeline[1:]...)
	cmd.Dir = r.p.Dir()
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(os.Environ(),
		"SIKI_PROJECT="+cfg.Name,
		"SIKI_TASK="+taskID,
		"SIKI_ATTEMPT_TOKEN="+token,
	)
	// A process group of its own keeps terminal signals meant for run away from the pipeline (§6.2).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("task %s: start pipeline: %w", taskID, err)
	}
	// The PID is only for siki task status; it is not a fact, so it is not in the log.
	_ = os.WriteFile(dir.PIDFile(taskID), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644)
	return &pipeline{taskID: taskID, attempt: attempt, cmd: cmd}, nil
}

// forget drops a pipeline that has exited.
func (r *runner) forget(taskID string) {
	delete(r.pipelines, taskID)
	_ = os.Remove(r.p.StateDir.PIDFile(taskID))
}

// wait blocks until the pipeline exits.
func (pl *pipeline) wait() exit {
	err := pl.cmd.Wait()
	ex := exit{taskID: pl.taskID, attempt: pl.attempt}
	var exitErr *exec.ExitError
	if err == nil || errors.As(err, &exitErr) {
		// ExitCode is -1 when a signal ended the process.
		if code := pl.cmd.ProcessState.ExitCode(); code >= 0 {
			ex.exitCode = &code
		}
	}
	return ex
}

// kill kills the pipeline process, never its group (D18).
func (pl *pipeline) kill() {
	_ = pl.cmd.Process.Kill()
}
