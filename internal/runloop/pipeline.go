//go:build unix

package runloop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/project"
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
	exitCode *int   // nil when the pipeline was killed, never started, or could not be continued
	errText  string // why exitCode is nil
}

// checkPipelineExecutable reports an error unless the pipeline's first word
// resolves to an executable, relative to siki.yaml or in PATH. run checks it
// once at start so that a typo does not fail every startable task (§6.2).
func checkPipelineExecutable(p *project.Project, cfg *config.Config) error {
	if _, err := exec.LookPath(p.PipelineCommand(cfg)[0]); err != nil {
		return fmt.Errorf("pipeline %s: %w", cfg.Pipeline[0], err)
	}
	return nil
}

// spawn starts the pipeline of a task's attempt as §6.1 describes: in the
// directory of siki.yaml, stdin from /dev/null, output appended to the
// attempt's pipeline log, and the three SIKI_ variables added to the environment.
func spawn(p *project.Project, cfg *config.Config, taskID string, attempt int, token string) (*pipeline, error) {
	dir := p.StateDir
	// The task directory also holds the pid file, so it is created with the attempt's.
	if err := os.MkdirAll(dir.AttemptDir(taskID, attempt), 0o755); err != nil {
		return nil, fmt.Errorf("create attempt directory: %w", err)
	}
	out, err := os.OpenFile(dir.PipelineLogFile(taskID, attempt), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open pipeline log: %w", err)
	}
	defer out.Close()

	argv := p.PipelineCommand(cfg)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = p.Dir()
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(os.Environ(),
		"SIKI_PROJECT="+p.Name,
		"SIKI_TASK="+taskID,
		"SIKI_ATTEMPT_TOKEN="+token,
	)
	// A process group of its own keeps terminal signals meant for run away from the pipeline (§6.2).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start pipeline: %w", err)
	}
	return &pipeline{taskID: taskID, attempt: attempt, cmd: cmd}, nil
}

// wait blocks until the pipeline exits.
func (pl *pipeline) wait() exit {
	err := pl.cmd.Wait()
	ex := exit{taskID: pl.taskID, attempt: pl.attempt}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		ex.errText = err.Error()
		return ex
	}
	if code := pl.cmd.ProcessState.ExitCode(); code >= 0 {
		ex.exitCode = &code
	} else {
		// A signal ended the process; the state names it, e.g. "signal: killed".
		ex.errText = pl.cmd.ProcessState.String()
	}
	return ex
}

// kill kills the pipeline process, never its group (D18).
func (pl *pipeline) kill() {
	_ = pl.cmd.Process.Kill()
}
