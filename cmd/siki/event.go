package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/tkuramot/siki/internal/event"
)

// errLimitReached ends a listing once --limit events have been printed.
var errLimitReached = errors.New("limit reached")

// eventList prints the event log, one event per line, for people or with
// --json as committed; optionally filtered by type and by regular expressions
// on the committed line, limited in count, and following new appends (§5.4).
func (a *app) eventList(ctx context.Context, cmd *cli.Command) error {
	if _, err := positional(cmd, 0, 0); err != nil {
		return err
	}
	after := cmd.Int64("after-seq")
	if after < 0 {
		return usageError(cmd, "--after-seq must not be negative")
	}
	limit := cmd.Int("limit")
	if cmd.IsSet("limit") && limit < 1 {
		return usageError(cmd, "--limit must be at least 1")
	}
	var types []event.Type
	for _, s := range cmd.StringSlice("type") {
		typ := event.Type(s)
		// A type siki never writes is a typo, which would otherwise wait forever.
		if !typ.Known() {
			return usageError(cmd, "unknown event type %q", s)
		}
		types = append(types, typ)
	}
	var matches []*regexp.Regexp
	for _, s := range cmd.StringSlice("match") {
		re, err := regexp.Compile(s)
		if err != nil {
			return usageError(cmd, "--match: %v", err)
		}
		matches = append(matches, re)
	}
	_, st, err := a.open(cmd)
	if err != nil {
		return err
	}

	asJSON := cmd.Bool("json")
	printed := 0
	emit := func(e event.Event, line []byte) error {
		if len(types) > 0 && !slices.Contains(types, e.Type) {
			return nil
		}
		for _, re := range matches {
			if !re.Match(line) {
				return nil
			}
		}
		if !asJSON {
			line = []byte(eventLine(e))
		}
		if _, err := fmt.Fprintf(a.stdout, "%s\n", line); err != nil {
			return err
		}
		printed++
		if printed == limit {
			return errLimitReached
		}
		return nil
	}

	err = st.Scan(ctx, after, cmd.Bool("follow"), a.poll, emit)
	switch {
	case errors.Is(err, errLimitReached):
		return nil
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		// Exiting non-zero makes a shell loop around an interrupted follow stop.
		return errors.New("interrupted")
	}
	return err
}

// eventLine formats an event for people: seq, time, type, then the task,
// attempt, and data when the event has them.
func eventLine(e event.Event) string {
	fields := []string{strconv.FormatInt(e.Seq, 10), e.Time.Format(timeLayout), string(e.Type)}
	if e.TaskID != "" {
		fields = append(fields, e.TaskID)
	}
	if e.Attempt != 0 {
		fields = append(fields, fmt.Sprintf("(attempt %d)", e.Attempt))
	}
	// A plan.applied carries the whole plan, which siki project show presents better.
	if len(e.Data) > 0 && e.Type != event.PlanApplied {
		fields = append(fields, string(e.Data))
	}
	return strings.Join(fields, "  ")
}
