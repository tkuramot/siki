// Package store is a project's state as its event log replayed through
// core.Reduce. Commands and run read state and append events only through
// it, so every write is validated under the append lock (§5.2).
package store

import (
	"context"
	"fmt"
	"time"

	"github.com/tkuramot/siki/internal/core"
	"github.com/tkuramot/siki/internal/event"
	"github.com/tkuramot/siki/internal/project"
)

// withdrawTimeout bounds how long an interrupted AwaitGrant waits for the append
// lock to withdraw its request.
const withdrawTimeout = 5 * time.Second

// Store reads and updates one project's state.
type Store struct {
	log *event.Log
}

// Open returns the store in dir. now stamps appended events.
func Open(dir project.StateDir, now func() time.Time) *Store {
	return &Store{log: event.NewLog(dir.EventsFile(), dir.EventsLockFile(), now)}
}

// Read replays the log without taking the append lock, for reads.
func (s *Store) Read() (*core.State, error) {
	events, err := s.log.Read()
	if err != nil {
		return nil, err
	}
	return core.Reduce(events)
}

// Update replays the log under the append lock, lets write validate against
// the state, and appends the events it returns. It returns them with seq
// and time assigned.
func (s *Store) Update(ctx context.Context, write func(*core.State) ([]event.Event, error)) ([]event.Event, error) {
	return s.log.Update(ctx, func(events []event.Event) ([]event.Event, error) {
		st, err := core.Reduce(events)
		if err != nil {
			return nil, err
		}
		return write(st)
	})
}

// AwaitGrant polls until the resource request appended at seq is settled and
// reports whether it was granted rather than dropped (§4.4). If ctx is done
// first, it withdraws the request; a grant that won the race still counts.
func (s *Store) AwaitGrant(ctx context.Context, seq int64, poll time.Duration) (granted bool, err error) {
	for {
		st, err := s.Read()
		if err != nil {
			return false, err
		}
		if waiting, granted := st.Queue.Outcome(seq); !waiting {
			return granted, nil
		}
		select {
		case <-ctx.Done():
			return s.withdraw(seq, ctx.Err())
		case <-time.After(poll):
		}
	}
}

// withdraw gives up the request after an interrupt; cause is returned unless
// the request was granted first.
func (s *Store) withdraw(seq int64, cause error) (granted bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), withdrawTimeout)
	defer cancel()
	var outcome bool
	_, err = s.Update(ctx, func(st *core.State) ([]event.Event, error) {
		_, outcome = st.Queue.Outcome(seq)
		return st.Queue.Withdraw(seq), nil
	})
	if err != nil {
		return false, fmt.Errorf("withdraw request %d: %w", seq, err)
	}
	if outcome {
		return true, nil
	}
	return false, cause
}
