package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
)

// resourceAcquire requests the resources and blocks until run grants them
// all. It fails if the request is dropped, and withdraws it if interrupted (§4.4).
func (a *app) resourceAcquire(ctx context.Context, args []string) error {
	c := newCommand("resource acquire")
	names, err := c.parse(args, 1, -1)
	if err != nil {
		return err
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	requested, err := st.Update(ctx, func(s *core.State) ([]event.Event, error) {
		t, token, err := a.writer(s)
		if err != nil {
			return nil, err
		}
		return t.Request(p.Config, token, names, s.Queue.Of(t.ID))
	})
	if err != nil || len(requested) == 0 {
		return err
	}

	req := requested[0]
	granted, err := st.Await(ctx, req.Seq, a.poll)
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

func (a *app) resourceRelease(ctx context.Context, args []string) error {
	c := newCommand("resource release")
	names, err := c.parse(args, 1, -1)
	if err != nil {
		return err
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	_, err = st.Update(ctx, func(s *core.State) ([]event.Event, error) {
		t, token, err := a.writer(s)
		if err != nil {
			return nil, err
		}
		return t.Release(p.Config, token, names)
	})
	return err
}

// resourceList prints each resource's capacity, holders, and waiters, for the human.
func (a *app) resourceList(args []string) error {
	c := newCommand("resource list")
	if _, err := c.parse(args, 0, 0); err != nil {
		return err
	}
	p, st, err := a.open(c)
	if err != nil {
		return err
	}
	s, err := st.Read()
	if err != nil {
		return err
	}
	for _, r := range p.Config.Resources {
		fmt.Fprintf(a.stdout, "%s (capacity %d)\n", r.Name, r.Capacity)
		for _, h := range s.Tasks.Holders(r.Name) {
			fmt.Fprintf(a.stdout, "  held by    %s (attempt %d) since %s\n", h.TaskID, h.Attempt, h.Since.Format(timeLayout))
		}
		for _, req := range s.Queue.For(r.Name, &s.Tasks) {
			fmt.Fprintf(a.stdout, "  waited by  %s since %s\n", req.TaskID, req.Since.Format(timeLayout))
		}
	}
	return nil
}
