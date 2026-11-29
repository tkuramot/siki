package lock

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestTryAcquire(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.lock")
	first, err := TryAcquire(path)
	if err != nil || first == nil {
		t.Fatalf("first TryAcquire = %v, %v", first, err)
	}
	if second, err := TryAcquire(path); err != nil || second != nil {
		t.Fatalf("TryAcquire while held = %v, %v; want nil, nil", second, err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	again, err := TryAcquire(path)
	if err != nil || again == nil {
		t.Fatalf("TryAcquire after release = %v, %v", again, err)
	}
	again.Release()
}

func TestAcquireHonorsContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.lock")
	held, err := TryAcquire(path)
	if err != nil || held == nil {
		t.Fatal(err)
	}
	defer held.Release()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Acquire while held = %v, want deadline exceeded", err)
	}
}
