package event

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestLog(t *testing.T) (*Log, string) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	return NewLog(path, filepath.Join(dir, "events.lock"), time.Now), path
}

func appendOne(ctx context.Context, l *Log) error {
	_, err := l.Update(ctx, Cursor{}, func(Tail) ([]Event, error) {
		return []Event{New(ProjectPaused, "", nil)}, nil
	})
	return err
}

func TestUpdateAssignsSeq(t *testing.T) {
	l, _ := newTestLog(t)
	ctx := context.Background()
	for range 3 {
		if err := appendOne(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	events, err := l.Read()
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Errorf("event %d has seq %d", i, e.Seq)
		}
	}
}

// Concurrent appends never share a seq, because seq is assigned under the lock (§5.2).
func TestUpdateConcurrent(t *testing.T) {
	l, _ := newTestLog(t)
	ctx := context.Background()
	const n = 20
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			// A separate Log per goroutine stands in for separate processes.
			other := NewLog(l.path, l.lockPath, time.Now)
			if err := appendOne(ctx, other); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	events, err := l.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != n {
		t.Fatalf("%d events, want %d", len(events), n)
	}
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Fatalf("event %d has seq %d", i, e.Seq)
		}
	}
}

// A partial last line from a crashed append is ignored by readers and
// dropped by the next append.
func TestPartialLine(t *testing.T) {
	l, path := newTestLog(t)
	ctx := context.Background()
	if err := appendOne(ctx, l); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"seq":2,"type":"proj`)
	f.Close()

	if events, err := l.Read(); err != nil || len(events) != 1 {
		t.Fatalf("Read = %d events, %v; want 1", len(events), err)
	}
	if err := appendOne(ctx, l); err != nil {
		t.Fatal(err)
	}
	events, err := l.Read()
	if err != nil || len(events) != 2 || events[1].Seq != 2 {
		t.Fatalf("after append: %v, %v; want two events ending at seq 2", events, err)
	}
}

// ReadAfter returns only the events after the cursor, and a cursor never
// moves past a partial line, which the next append replaces.
func TestReadAfter(t *testing.T) {
	l, path := newTestLog(t)
	ctx := context.Background()
	seqs := func(tl Tail) []int64 {
		var s []int64
		for _, e := range tl.Events {
			s = append(s, e.Seq)
		}
		return s
	}
	if err := appendOne(ctx, l); err != nil {
		t.Fatal(err)
	}
	tl, err := l.ReadAfter(Cursor{})
	if err != nil || !slices.Equal(seqs(tl), []int64{1}) || !tl.FromStart {
		t.Fatalf("from the start: %v, from start %v, %v", seqs(tl), tl.FromStart, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"seq":2,"type":"proj`)
	f.Close()
	if tl, err = l.ReadAfter(tl.Next); err != nil || len(tl.Events) != 0 || tl.FromStart {
		t.Fatalf("with a partial line: %v, from start %v, %v", seqs(tl), tl.FromStart, err)
	}
	for range 2 {
		if err := appendOne(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if tl, err = l.ReadAfter(tl.Next); err != nil || !slices.Equal(seqs(tl), []int64{2, 3}) || tl.FromStart {
		t.Fatalf("after appends: %v, from start %v, %v", seqs(tl), tl.FromStart, err)
	}
}

func TestUpdateErrorAppendsNothing(t *testing.T) {
	l, _ := newTestLog(t)
	_, err := l.Update(context.Background(), Cursor{}, func(Tail) ([]Event, error) {
		return []Event{New(ProjectPaused, "", nil)}, os.ErrInvalid
	})
	if err == nil {
		t.Fatal("Update succeeded")
	}
	if events, _ := l.Read(); len(events) != 0 {
		t.Errorf("%d events appended after a rejected write", len(events))
	}
}

// Scan with follow emits each committed event once, in order, including across a
// partial line that a later append drops (§5.4).
func TestScanFollow(t *testing.T) {
	l, path := newTestLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 2 {
		if err := appendOne(ctx, l); err != nil {
			t.Fatal(err)
		}
	}

	seqs := make(chan int64)
	done := make(chan error)
	go func() {
		done <- l.Scan(ctx, 1, true, time.Millisecond, func(e Event, _ []byte) error {
			seqs <- e.Seq
			return nil
		})
	}()
	next := func(want int64) {
		t.Helper()
		select {
		case got := <-seqs:
			if got != want {
				t.Fatalf("got seq %d, want %d", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("seq %d was not emitted", want)
		}
	}

	next(2)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"seq":3,"type":"proj`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	time.Sleep(10 * time.Millisecond) // let Scan poll, likely while the partial line is there
	if err := appendOne(ctx, l); err != nil {
		t.Fatal(err)
	}
	next(3)
	if err := appendOne(ctx, l); err != nil {
		t.Fatal(err)
	}
	next(4)

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Scan returned %v, want context.Canceled", err)
	}
}

// Scan passes each line as committed, so fields this version does not know
// reach the reader (§11.1).
func TestScanKeepsLines(t *testing.T) {
	l, path := newTestLog(t)
	lines := []string{
		`{"seq":1,"time":"2026-11-29T16:40:00+09:00","type":"project.paused"}`,
		`{"seq":2,"time":"2026-11-29T16:40:00.5+09:00","type":"some.future_type","later":true}`,
	}
	if err := os.WriteFile(path, []byte(lines[0]+"\n"+lines[1]+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	err := l.Scan(context.Background(), 0, false, time.Millisecond, func(_ Event, line []byte) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil || !slices.Equal(got, lines) {
		t.Errorf("Scan = %q, %v; want %q", got, err, lines)
	}
}

// A value keeps & < > as written, so a --match pattern can name them (§5.4).
func TestUpdateKeepsHTMLCharacters(t *testing.T) {
	l, _ := newTestLog(t)
	_, err := l.Update(context.Background(), Cursor{}, func(Tail) ([]Event, error) {
		return []Event{New(OutputsSet, "a", map[string]any{"outputs": map[string]string{"url": "https://x/?a=1&b=<2>"}})}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	err = l.Scan(context.Background(), 0, false, time.Millisecond, func(_ Event, line []byte) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil || len(got) != 1 || !strings.Contains(got[0], `"url":"https://x/?a=1&b=<2>"`) {
		t.Errorf("Scan = %q, %v", got, err)
	}
}

// Appended events record the format (§5.1).
func TestFormatRecorded(t *testing.T) {
	l, path := newTestLog(t)
	if err := appendOne(context.Background(), l); err != nil {
		t.Fatal(err)
	}
	events, err := l.Read()
	if err != nil {
		t.Fatal(err)
	}
	if events[0].Format != Format {
		t.Errorf("format %d, want %d", events[0].Format, Format)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"format":2,`; !strings.Contains(string(data), want) {
		t.Errorf("log does not contain %s:\n%s", want, data)
	}
}

// A log that a newer siki wrote to is neither replayed nor appended to, but
// Scan still passes its lines on (§5.1).
func TestNewerFormat(t *testing.T) {
	l, path := newTestLog(t)
	newer := `{"seq":1,"format":3,"time":"2026-12-01T00:00:00Z","type":"task.canceled","task_id":"a","attempt":1}` + "\n"
	if err := os.WriteFile(path, []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Read(); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("Read: %v, want ErrNewerFormat", err)
	}
	if err := appendOne(context.Background(), l); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("Update: %v, want ErrNewerFormat", err)
	}
	if data, _ := os.ReadFile(path); string(data) != newer {
		t.Errorf("log changed:\n%s", data)
	}
	var lines []string
	err := l.Scan(context.Background(), 0, false, time.Millisecond, func(_ Event, line []byte) error {
		lines = append(lines, string(line))
		return nil
	})
	if err != nil || len(lines) != 1 {
		t.Errorf("Scan: %v, %d lines, want 1", err, len(lines))
	}
}
