//go:build unix

// Package lock provides the exclusive file locks siki uses for run.lock and
// for serializing appends to the event log (§8). They are flock(2) locks, so
// the OS releases them when the holder exits and a crash never leaves a stale
// lock.
package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const retryDelay = 10 * time.Millisecond

// Lock is a held exclusive file lock.
type Lock struct {
	f *os.File
}

// Acquire blocks until it holds the lock at path or ctx is done.
func Acquire(ctx context.Context, path string) (*Lock, error) {
	for {
		l, err := TryAcquire(path)
		if err != nil || l != nil {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("lock %s: %w", path, ctx.Err())
		case <-time.After(retryDelay):
		}
	}
}

// TryAcquire takes the lock at path without waiting. It returns nil and no
// error when another process holds it.
func TryAcquire(path string) (*Lock, error) {
	// os.OpenFile sets O_CLOEXEC, so pipelines never inherit the lock (§8).
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		f.Close()
		return nil, nil
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &Lock{f: f}, nil
}

// Release releases the lock.
func (l *Lock) Release() error {
	return l.f.Close()
}
