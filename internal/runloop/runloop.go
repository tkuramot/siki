// Package runloop implements siki project run: the one process per project
// that starts pipelines, observes their exits, and appends every decision
// (§5.3, §6.2).
package runloop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/lock"
	"github.com/tkuramot/siki/internal/project"
	"github.com/tkuramot/siki/internal/store"
)

// Options configure Run.
type Options struct {
	PollInterval time.Duration // how often to re-read the log for new facts
	Output       io.Writer     // progress messages for the human; may be nil
}

// runner is one Run. Only Run's goroutine touches it.
type runner struct {
	p         *project.Project
	store     *store.Store
	opts      Options
	pipelines map[string]*pipeline // running, by task ID
	exits     chan exit
	stopping  chan struct{}  // closed when run stops; watchers then drop exits
	watchers  sync.WaitGroup // one per pipeline, until its exit is delivered or dropped
}

// Run runs the runloop until ctx is done, then kills its pipelines without
// recording their exits, so their tasks stay active and are relaunched by the
// next run (§6.2).
func Run(ctx context.Context, p *project.Project, st *store.Store, opts Options) error {
	runLock, err := lock.TryAcquire(p.StateDir.RunLockFile())
	if err != nil {
		return err
	}
	if runLock == nil {
		return fmt.Errorf("project %s: another siki project run is running", p.Config.Name)
	}
	defer runLock.Release()

	r := &runner{p: p, store: st, opts: opts, pipelines: map[string]*pipeline{}, exits: make(chan exit), stopping: make(chan struct{})}
	if err := checkPipelineExecutable(p); err != nil {
		return err
	}
	defer r.stop()
	return ignoreStopped(ctx, r.loop(ctx))
}

func (r *runner) loop(ctx context.Context) error {
	if err := r.relaunch(ctx); err != nil {
		return err
	}
	ticker := time.NewTicker(r.opts.PollInterval)
	defer ticker.Stop()
	// Once ctx is done, run is stopping: it decides and records nothing more (§6.1).
	for ctx.Err() == nil {
		if err := r.decide(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case ex := <-r.exits:
			r.forget(ex.taskID)
			if ctx.Err() == nil {
				if err := r.recordExit(ctx, ex); err != nil {
					return err
				}
			}
		case <-ticker.C:
		}
	}
	return nil
}

// relaunch continues every active task's attempt with its existing token. All
// relaunches are appended before any grant (§4.4).
func (r *runner) relaunch(ctx context.Context) error {
	var board *core.Board
	relaunched, err := r.store.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		board = b
		return b.DecideRelaunches(), nil
	})
	if err != nil {
		return err
	}
	for _, e := range relaunched {
		t := board.Tasks.Get(e.TaskID)
		r.logf("relaunch %s (attempt %d)", t.ID, t.Attempt)
		token, err := r.p.StateDir.ReadToken(t.ID, t.Attempt)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			// Possibly transient (permissions, I/O): stop rather than fail an
			// attempt that a later run could continue.
			return err
		case event.HashToken(token) != t.TokenHash:
			err = fmt.Errorf("task %s (attempt %d): the stored token does not match the log", t.ID, t.Attempt)
		}
		if err != nil {
			// Without the attempt's token the pipeline could not write; the attempt
			// cannot be continued, so it fails like one that cannot be started (§6.2).
			r.logf("%v", err)
			if err := r.recordExit(ctx, exit{taskID: t.ID, attempt: t.Attempt}); err != nil {
				return err
			}
			continue
		}
		if err := r.start(ctx, t.ID, t.Attempt, token); err != nil {
			return err
		}
	}
	return nil
}

// decide appends run's decisions for the board as it is and starts the
// pipelines of the tasks it started. Each new attempt's token is stored before
// task.started is appended, and the pipeline spawned only after (§6.2).
func (r *runner) decide(ctx context.Context) error {
	tokens := map[string]string{}
	decisions, err := r.store.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		clear(tokens)
		decisions := b.Decide(r.p.Config, func(taskID string) string {
			tokens[taskID] = newToken()
			return tokens[taskID]
		})
		for _, e := range decisions {
			if e.Type != event.TaskStarted {
				continue
			}
			var d event.StartedData
			if err := e.Decode(&d); err != nil {
				return nil, err
			}
			if err := r.p.StateDir.WriteToken(e.TaskID, d.Attempt, tokens[e.TaskID]); err != nil {
				return nil, err
			}
		}
		return decisions, nil
	})
	if err != nil {
		return err
	}
	for _, e := range decisions {
		switch e.Type {
		case event.TaskStarted:
			var d event.StartedData
			if err := e.Decode(&d); err != nil {
				return err
			}
			r.logf("start %s (attempt %d)", e.TaskID, d.Attempt)
			if err := r.start(ctx, e.TaskID, d.Attempt, tokens[e.TaskID]); err != nil {
				return err
			}
		case event.ResourceGranted:
			var d event.ResourcesData
			if err := e.Decode(&d); err != nil {
				return err
			}
			r.logf("grant %v to %s", d.Resources, e.TaskID)
		}
	}
	return nil
}

// start spawns a pipeline and watches it. A spawn failure is recorded as the
// task failing.
func (r *runner) start(ctx context.Context, taskID string, attempt int, token string) error {
	pl, err := spawn(r.p, taskID, attempt, token)
	if err != nil {
		r.logf("%v", err)
		return r.recordExit(ctx, exit{taskID: taskID, attempt: attempt})
	}
	r.pipelines[taskID] = pl
	_ = r.p.StateDir.WritePID(taskID, pl.cmd.Process.Pid)
	r.watchers.Add(1)
	go func() {
		defer r.watchers.Done()
		ex := pl.wait()
		select {
		case r.exits <- ex:
		case <-r.stopping:
		}
	}()
	return nil
}

// recordExit appends the decision for a pipeline's exit.
func (r *runner) recordExit(ctx context.Context, ex exit) error {
	decisions, err := r.store.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		if t := b.Tasks.Get(ex.taskID); t != nil {
			return t.DecideExit(ex.attempt, ex.exitCode), nil
		}
		return nil, nil
	})
	for _, e := range decisions {
		r.logf("%s %s", e.Type, e.TaskID)
	}
	return err
}

// stop kills every pipeline and waits for each to exit, without recording
// the exits. Every watcher started by start has ended when it returns.
func (r *runner) stop() {
	close(r.stopping)
	for id, pl := range r.pipelines {
		pl.kill()
		r.forget(id)
	}
	r.watchers.Wait()
}

// forget drops a pipeline that has exited.
func (r *runner) forget(taskID string) {
	delete(r.pipelines, taskID)
	_ = r.p.StateDir.RemovePID(taskID)
}

func (r *runner) logf(format string, args ...any) {
	if r.opts.Output != nil {
		fmt.Fprintf(r.opts.Output, format+"\n", args...)
	}
}

// ignoreStopped treats an error caused by run being stopped as a clean stop.
func ignoreStopped(ctx context.Context, err error) error {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return nil
	}
	return err
}

// newToken returns a new attempt token: 128 random bits as 32 hex digits (§6.1).
func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	return hex.EncodeToString(b)
}
