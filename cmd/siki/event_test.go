package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// eventSeqs parses JSON lines of events and returns their seqs.
func eventSeqs(t *testing.T, out string) []int64 {
	t.Helper()
	var seqs []int64
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		var e struct {
			Seq int64 `json:"seq"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		seqs = append(seqs, e.Seq)
	}
	return seqs
}

func TestEventList(t *testing.T) {
	dir := newProject(t)
	// seqs 1 and 2: milestone.declared and resource.declared, by newProject's load
	siki(t, dir, "project", "apply", "plan.yaml") // seq 3: plan.applied
	startTask(t, dir, "a")                        // seq 4: task.started
	siki(t, dir, "task", "set", "ref=abc")        // seq 5: outputs.set
	siki(t, dir, "task", "milestone", "ready")    // seq 6: milestone.reached

	tests := []struct {
		name     string
		args     []string
		wantSeqs []int64
		wantErr  bool
	}{
		{name: "all", wantSeqs: []int64{1, 2, 3, 4, 5, 6}},
		{name: "after", args: []string{"--after-seq", "4"}, wantSeqs: []int64{5, 6}},
		{name: "after the last", args: []string{"--after-seq", "6"}},
		{name: "type", args: []string{"--type", "outputs.set"}, wantSeqs: []int64{5}},
		{name: "types", args: []string{"--type", "task.started", "--type", "milestone.reached"}, wantSeqs: []int64{4, 6}},
		{name: "declarations", args: []string{"--type", "milestone.declared", "--type", "resource.declared"}, wantSeqs: []int64{1, 2}},
		{name: "limit", args: []string{"--limit", "2"}, wantSeqs: []int64{1, 2}},
		{name: "limit counts matches", args: []string{"--type", "milestone.reached", "--limit", "1"}, wantSeqs: []int64{6}},
		{name: "follow returns at the limit", args: []string{"--follow", "--after-seq", "3", "--limit", "1"}, wantSeqs: []int64{4}},
		{name: "match", args: []string{"--match", `"ref":"abc"`}, wantSeqs: []int64{5}},
		{name: "match task", args: []string{"--after-seq", "3", "--match", `"task_id":"a"`}, wantSeqs: []int64{4, 5, 6}},
		{name: "matches all", args: []string{"--after-seq", "3", "--match", `"task_id":"a"`, "--match", `milestone`}, wantSeqs: []int64{6}},
		{name: "match and type", args: []string{"--type", "task.started", "--match", `"ref"`}},
		{name: "limit counts match", args: []string{"--after-seq", "3", "--match", `"task_id":"a"`, "--limit", "1"}, wantSeqs: []int64{4}},
		{name: "match with a comma", args: []string{"--match", `"seq":[1-9],`}, wantSeqs: []int64{1, 2, 3, 4, 5, 6}},
		{name: "match with a quantifier", args: []string{"--match", `"seq":3{1,2},`}, wantSeqs: []int64{3}},
		{name: "types are not split on commas", args: []string{"--type", "task.started,milestone.reached"}, wantErr: true},
		{name: "bad match", args: []string{"--match", "("}, wantErr: true},
		{name: "unknown type", args: []string{"--type", "task.faild"}, wantErr: true},
		{name: "zero limit", args: []string{"--limit", "0"}, wantErr: true},
		{name: "negative after-seq", args: []string{"--after-seq", "-1"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := sikiErr(dir, append([]string{"event", "list", "--json"}, tt.args...)...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got := eventSeqs(t, out); !slices.Equal(got, tt.wantSeqs) {
				t.Errorf("seqs %v, want %v", got, tt.wantSeqs)
			}
		})
	}

	if got := showProject(t, dir).LastSeq; got != 6 {
		t.Errorf("last_seq = %d, want 6", got)
	}
	out := siki(t, dir, "event", "list", "--after-seq", "5")
	if !strings.HasPrefix(out, "6  ") || !strings.Contains(out, "milestone.reached  a  (attempt 1)  {\"milestone\":\"ready\"}") {
		t.Errorf("event list for people = %q", out)
	}
	// --match reads the committed line, not the text printed for people.
	if out := siki(t, dir, "event", "list", "--match", `"seq":2,`); !strings.HasPrefix(out, "2  ") || strings.Count(out, "\n") != 1 {
		t.Errorf("event list --match for people = %q", out)
	}
	// plan.applied carries the whole plan; the text leaves it out.
	if out := siki(t, dir, "event", "list", "--type", "plan.applied"); !strings.HasSuffix(out, "  plan.applied\n") {
		t.Errorf("plan.applied for people = %q", out)
	}
}

// A follow waits for an event appended later, and an interrupted follow
// exits non-zero so that a shell loop around it stops (§5.4).
func TestEventListFollow(t *testing.T) {
	dir := newProject(t)
	siki(t, dir, "project", "apply", "plan.yaml") // seq 3, after the load's two

	t.Run("waits for the next matching event", func(t *testing.T) {
		var out bytes.Buffer
		done := make(chan error)
		go func() {
			done <- newApp(dir, &out, io.Discard).dispatch(context.Background(), []string{"event", "list", "--json", "--follow", "--after-seq", "3", "--match", `"project.resumed"`, "--limit", "1"})
		}()
		time.Sleep(30 * time.Millisecond)
		// Whether the first read has happened yet is not observable here; the
		// waiting itself is covered by TestScanFollow in internal/event.
		select {
		case err := <-done:
			t.Fatalf("follow returned before any event: %v", err)
		default:
		}
		siki(t, dir, "project", "pause")  // seq 4, not matched
		siki(t, dir, "project", "resume") // seq 5
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("follow did not return after the event")
		}
		if got := eventSeqs(t, out.String()); !slices.Equal(got, []int64{5}) {
			t.Errorf("seqs %v, want [5]", got)
		}
	})

	t.Run("interrupted", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		err := newApp(dir, io.Discard, io.Discard).dispatch(ctx, []string{"event", "list", "--follow", "--type", "task.failed"})
		if err == nil || err.Error() != "interrupted" {
			t.Errorf("err = %v, want interrupted", err)
		}
	})
}
