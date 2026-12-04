package event

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"time"

	"github.com/tkuramot/siki/internal/lock"
)

// ErrNewerFormat reports a log that a newer siki has written to (§5.1).
var ErrNewerFormat = errors.New("event log written by a newer siki")

// Log is a project's events.jsonl, with the lock file that serializes appends.
type Log struct {
	path     string
	lockPath string
	now      func() time.Time
}

// NewLog returns the log at path, serialized by the lock at lockPath. now
// stamps appended events.
func NewLog(path, lockPath string, now func() time.Time) *Log {
	return &Log{path: path, lockPath: lockPath, now: now}
}

// Cursor is a place in the log just after a committed line, as a Tail's Next
// gives it. The zero Cursor is the start of the log.
type Cursor struct {
	file   os.FileInfo // the file read; nil before the first read
	offset int64
	lines  int   // lines before offset
	seq    int64 // seq of the last event before offset
}

// Tail is the committed events of the log after a Cursor.
type Tail struct {
	Events []Event
	Next   Cursor // just after Events
	// FromStart reports that Events start at the beginning of the log: the
	// cursor was the zero Cursor, or the log was replaced or shortened since.
	FromStart bool
}

// Read returns every complete event in the log. A missing log is empty. A log
// with an event of a newer format is rejected with ErrNewerFormat.
func (l *Log) Read() ([]Event, error) {
	t, err := l.ReadAfter(Cursor{})
	return t.Events, err
}

// ReadAfter returns the complete events after c, as Read does for the whole log.
func (l *Log) ReadAfter(c Cursor) (Tail, error) {
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return Tail{FromStart: true}, nil
	}
	if err != nil {
		return Tail{}, fmt.Errorf("read event log: %w", err)
	}
	defer f.Close()
	t, _, err := readTail(f, c)
	return t, err
}

// Update holds the append lock while it passes write the events after c and
// appends the events write returns, assigning seq, format, and time.
// Validating inside write is what keeps a check and its append atomic (§5.2).
// It returns the appended events.
func (l *Log) Update(ctx context.Context, c Cursor, write func(Tail) ([]Event, error)) ([]Event, error) {
	lk, err := lock.Acquire(ctx, l.lockPath)
	if err != nil {
		return nil, err
	}
	defer lk.Release()

	f, err := os.OpenFile(l.path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open event log: %w", err)
	}
	defer f.Close()

	t, size, err := readTail(f, c)
	if err != nil {
		return nil, err
	}

	added, err := write(t)
	if err != nil || len(added) == 0 {
		return nil, err
	}

	// A partial last line is an append that crashed before finishing; it was
	// never committed, so drop it rather than glue the next line onto it.
	if t.Next.offset < size {
		if err := f.Truncate(t.Next.offset); err != nil {
			return nil, fmt.Errorf("truncate partial event: %w", err)
		}
	}

	seq := t.Next.seq
	now := l.now()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// Values stay as written, so a --match pattern with & < > finds them (§5.4).
	enc.SetEscapeHTML(false)
	for i := range added {
		seq++
		added[i].Seq = seq
		added[i].Format = Format
		added[i].Time = now
		// Encode ends the line with the newline that commits it.
		if err := enc.Encode(added[i]); err != nil {
			return nil, fmt.Errorf("encode event %s: %w", added[i].Type, err)
		}
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		return nil, fmt.Errorf("append events: %w", err)
	}
	if err := f.Sync(); err != nil {
		return nil, fmt.Errorf("sync event log: %w", err)
	}
	return added, nil
}

// Scan passes emit every committed event with a seq greater than after, in
// order, with its line exactly as committed (without the newline), so a reader
// sees envelope fields this version does not know (§5.4, §11.1). It reads a
// log of a newer format too, since it only passes lines on. With follow,
// it then keeps polling for new events until ctx is done.
func (l *Log) Scan(ctx context.Context, after int64, follow bool, poll time.Duration, emit func(Event, []byte) error) error {
	// offset only ever advances to just past a newline. Update truncates only
	// bytes after the last newline, so the file never shrinks below offset.
	var offset int64
	for {
		data, err := l.readFrom(offset)
		if err != nil {
			return err
		}
		n := completeLen(data)
		for line := range bytes.SplitSeq(bytes.TrimSuffix(data[:n], []byte("\n")), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var e Event
			if err := json.Unmarshal(line, &e); err != nil {
				return fmt.Errorf("event log: %w", err)
			}
			if e.Seq > after {
				if err := emit(e, line); err != nil {
					return err
				}
			}
		}
		offset += int64(n)
		if !follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// readFrom returns the log's bytes from offset on. A missing log is empty.
func (l *Log) readFrom(offset int64) ([]byte, error) {
	f, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read event log: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.NewSectionReader(f, offset, math.MaxInt64-offset))
	if err != nil {
		return nil, fmt.Errorf("read event log: %w", err)
	}
	return data, nil
}

// readTail returns the committed events of f after c, or from the start when
// c does not fit f, and f's size as read, which is past the tail's Next when
// f ends in a partial line.
func readTail(f *os.File, c Cursor) (Tail, int64, error) {
	fi, err := f.Stat()
	if err != nil {
		return Tail{}, 0, fmt.Errorf("read event log: %w", err)
	}
	// Appends only add lines after the last committed one, so a cursor fits
	// as long as the file is the same one and still reaches it.
	if c.file == nil || !os.SameFile(fi, c.file) || fi.Size() < c.offset {
		c = Cursor{}
	}
	data, err := io.ReadAll(io.NewSectionReader(f, c.offset, math.MaxInt64-c.offset))
	if err != nil {
		return Tail{}, 0, fmt.Errorf("read event log: %w", err)
	}
	n := completeLen(data)
	events, lines, err := parse(data[:n], c.lines)
	if err != nil {
		return Tail{}, 0, err
	}
	next := Cursor{file: fi, offset: c.offset + int64(n), lines: lines, seq: c.seq}
	if len(events) > 0 {
		next.seq = events[len(events)-1].Seq
	}
	return Tail{Events: events, Next: next, FromStart: c.offset == 0}, c.offset + int64(len(data)), nil
}

// completeLen is the length of data up to and including its last newline.
func completeLen(data []byte) int {
	return bytes.LastIndexByte(data, '\n') + 1
}

// parse returns the events of the complete lines in data, which follow the
// given number of lines, and the number of lines up to the end of data.
func parse(data []byte, lines int) ([]Event, int, error) {
	var events []Event
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		line := data[:end]
		data = data[end+1:]
		lines++
		if len(line) == 0 {
			continue
		}
		var e Event
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, 0, fmt.Errorf("event log line %d: %w", lines, err)
		}
		// Replaying while skipping what it does not know would give a wrong
		// board, and decisions or writes validated against it.
		if e.Format > Format {
			return nil, 0, fmt.Errorf("%w: event %d has format %d, and this siki reads up to format %d; upgrade siki", ErrNewerFormat, e.Seq, e.Format, Format)
		}
		events = append(events, e)
	}
	return events, lines, nil
}
