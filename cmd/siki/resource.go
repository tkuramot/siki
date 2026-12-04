package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
)

// resourceAcquire requests the resources and blocks until run grants them
// all. It fails if the request is dropped, and withdraws it if interrupted (§4.4).
func (a *app) resourceAcquire(ctx context.Context, cmd *cli.Command) error {
	names, err := positional(cmd, 1, -1)
	if err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	requested, err := st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		t, token, err := a.pipelineTask(b)
		if err != nil {
			return nil, err
		}
		return b.Acquire(t, token, names)
	})
	if err != nil || len(requested) == 0 {
		return err
	}

	req := requested[0]
	granted, err := st.AwaitGrant(ctx, req.Seq, a.poll)
	switch {
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return fmt.Errorf("task %s: interrupted while waiting for %s", req.TaskID, strings.Join(names, ", "))
	case err != nil:
		return err
	case !granted:
		return fmt.Errorf("task %s (attempt %d): the request for %s was dropped because the task was relaunched or finished",
			req.TaskID, req.Attempt, strings.Join(names, ", "))
	}
	return nil
}

func (a *app) resourceRelease(ctx context.Context, cmd *cli.Command) error {
	names, err := positional(cmd, 1, -1)
	if err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		t, token, err := a.pipelineTask(b)
		if err != nil {
			return nil, err
		}
		return b.Release(t, token, names)
	})
	return err
}

// resourceList prints each resource's capacity, holders, and waiters for
// people, or one JSON object per resource with --json (§6.3).
func (a *app) resourceList(_ context.Context, cmd *cli.Command) error {
	if _, err := positional(cmd, 0, 0); err != nil {
		return err
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}
	b, err := st.Read()
	if err != nil {
		return err
	}
	for _, v := range resourceViews(b) {
		if cmd.Bool("json") {
			if err := printJSON(a.stdout, v); err != nil {
				return err
			}
			continue
		}
		if v.Reserved > 0 {
			fmt.Fprintf(a.stdout, "%s (capacity %d, %d reserved)\n", v.Name, v.Capacity, v.Reserved)
		} else {
			fmt.Fprintf(a.stdout, "%s (capacity %d)\n", v.Name, v.Capacity)
		}
		for _, h := range v.Holders {
			fmt.Fprintf(a.stdout, "  held by    %s (attempt %d) since %s\n", h.TaskID, h.Attempt, h.Since.Format(timeLayout))
		}
		for _, w := range v.Waiters {
			fmt.Fprintf(a.stdout, "  waited by  %s (attempt %d) since %s\n", w.TaskID, w.Attempt, w.Since.Format(timeLayout))
		}
	}
	return nil
}
