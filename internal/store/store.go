// Package store is a project's board: its event log replayed through
// core.Reduce. Commands and run read the board and append events only through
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

// Store reads and updates one project's board.
type Store struct {
	log *event.Log
}

// Open returns the store in dir. now stamps appended events.
func Open(dir project.StateDir, now func() time.Time) *Store {
	return &Store{log: event.NewLog(dir.EventsFile(), dir.EventsLockFile(), now)}
}

// Read replays the log without taking the append lock, for reads.
func (s *Store) Read() (*core.Board, error) {
	events, err := s.log.Read()
	if err != nil {
		return nil, err
	}
	return core.Reduce(events)
}

// Update replays the log under the append lock, lets write validate against
// the board, and appends the events it returns. It returns them with seq
// and time assigned. write must not keep the board past its return.
func (s *Store) Update(ctx context.Context, write func(*core.Board) ([]event.Event, error)) ([]event.Event, error) {
	return s.log.Update(ctx, func(events []event.Event) ([]event.Event, error) {
		b, err := core.Reduce(events)
		if err != nil {
			return nil, err
		}
		return write(b)
	})
}

// Scan passes emit each committed event after the seq after, with its line as
// committed; with follow, it keeps passing new ones until ctx is done (§5.4).
func (s *Store) Scan(ctx context.Context, after int64, follow bool, poll time.Duration, emit func(event.Event, []byte) error) error {
	return s.log.Scan(ctx, after, follow, poll, emit)
}

// AwaitGrant polls until the resource request appended at seq is settled and
// reports whether it was granted rather than dropped (§4.4). If ctx is done
// first, it withdraws the request; a grant that won the race still counts.
func (s *Store) AwaitGrant(ctx context.Context, seq int64, poll time.Duration) (granted bool, err error) {
	for {
		b, err := s.Read()
		if err != nil {
			return false, err
		}
		if waiting, granted := b.Outcome(seq); !waiting {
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
	_, err = s.Update(ctx, func(b *core.Board) ([]event.Event, error) {
		_, outcome = b.Outcome(seq)
		return b.Withdraw(seq), nil
	})
	if err != nil {
		return false, fmt.Errorf("withdraw request %d: %w", seq, err)
	}
	if outcome {
		return true, nil
	}
	return false, cause
}
