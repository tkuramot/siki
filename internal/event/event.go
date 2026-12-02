// Package event defines the event envelope and payloads of events.jsonl (§5)
// and reads and appends the log.
package event

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/plan"
)

// Type is an event type. Readers must tolerate types they do not know (§11.1).
type Type string

// Facts, appended by any command.
const (
	PlanApplied       Type = "plan.applied"
	MilestoneDeclared Type = "milestone.declared"
	ResourceDeclared  Type = "resource.declared"
	LimitsSet         Type = "limits.set"
	OutputsSet        Type = "outputs.set"
	MilestoneReached  Type = "milestone.reached"
	TaskRetried       Type = "task.retried"
	ProjectPaused     Type = "project.paused"
	ProjectResumed    Type = "project.resumed"
	ResourceRequested Type = "resource.requested"
	ResourceReleased  Type = "resource.released"
	ResourceWithdrawn Type = "resource.withdrawn"
)

// Decisions, appended only by siki project run.
const (
	TaskStarted     Type = "task.started"
	TaskRelaunched  Type = "task.relaunched"
	ResourceGranted Type = "resource.granted"
	TaskDone        Type = "task.done"
	TaskFailed      Type = "task.failed"
)

// Types returns every type this version of siki defines, facts first.
func Types() []Type {
	return []Type{
		PlanApplied, MilestoneDeclared, ResourceDeclared, LimitsSet, OutputsSet, MilestoneReached, TaskRetried, ProjectPaused, ProjectResumed,
		ResourceRequested, ResourceReleased, ResourceWithdrawn,
		TaskStarted, TaskRelaunched, ResourceGranted, TaskDone, TaskFailed,
	}
}

// Known reports whether this version of siki defines the type.
func (t Type) Known() bool { return slices.Contains(Types(), t) }

// Format is the log format this version of siki writes and the newest it
// reads. It goes up when an older siki, skipping what it does not know, would
// replay the log into a different board (§5.1).
const Format = 1

// Event is one line of events.jsonl. Seq, Format, and Time are assigned by
// Log.Update. Every task event carries TaskID and Attempt, the attempt it
// belongs to (§5.1).
type Event struct {
	Seq int64 `json:"seq"`
	// Format is absent from events appended before it was recorded; they are format 1.
	Format  int             `json:"format,omitempty"`
	Time    time.Time       `json:"time"`
	Type    Type            `json:"type"`
	TaskID  string          `json:"task_id,omitempty"`
	Attempt int             `json:"attempt,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// New returns an event of typ for taskID with data as its payload. data may be nil.
func New(typ Type, taskID string, data any) Event {
	e := Event{Type: typ, TaskID: taskID}
	if data != nil {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		// Values stay as written, so a --match pattern with & < > finds them (§5.4).
		enc.SetEscapeHTML(false)
		if err := enc.Encode(data); err != nil {
			// Payloads are the fixed structs below, which always marshal.
			panic(fmt.Sprintf("event %s: marshal data: %v", typ, err))
		}
		e.Data = bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	}
	return e
}

// Decode unmarshals the payload into v.
func (e Event) Decode(v any) error {
	if err := json.Unmarshal(e.Data, v); err != nil {
		return fmt.Errorf("event %d (%s): decode data: %w", e.Seq, e.Type, err)
	}
	return nil
}

// PlanAppliedData is the payload of plan.applied.
type PlanAppliedData struct {
	Plan plan.Plan `json:"plan"`
}

// MilestoneDeclaredData is the payload of milestone.declared: every milestone
// in effect, in declaration order.
type MilestoneDeclaredData struct {
	Milestones []string `json:"milestones"`
}

// ResourceDeclaredData is the payload of resource.declared: every resource in
// effect, in declaration order, which acquire relies on (§4.4).
type ResourceDeclaredData struct {
	Resources []config.Resource `json:"resources"`
}

// LimitsSetData is the payload of limits.set: every limit, defaults applied.
type LimitsSetData struct {
	Limits config.Limits `json:"limits"`
}

// OutputsSetData is the payload of outputs.set.
type OutputsSetData struct {
	Outputs map[string]string `json:"outputs"`
}

// MilestoneReachedData is the payload of milestone.reached.
type MilestoneReachedData struct {
	Milestone string `json:"milestone"`
}

// ResourceRequestedData is the payload of resource.requested.
type ResourceRequestedData struct {
	Resources []string `json:"resources"`
}

// ResourceReleasedData is the payload of resource.released.
type ResourceReleasedData = ResourceRequestedData

// ResourceGrantedData is the payload of resource.granted. RequestSeq names the
// resource.requested event that the grant settles.
type ResourceGrantedData struct {
	Resources  []string `json:"resources"`
	RequestSeq int64    `json:"request_seq"`
}

// ResourceWithdrawnData is the payload of resource.withdrawn, settling the
// request that RequestSeq names.
type ResourceWithdrawnData = ResourceGrantedData

// TaskStartedData is the payload of task.started. The log holds only the hash of
// the attempt token; run keeps the token itself in the attempt's directory (§6.1).
type TaskStartedData struct {
	TokenHash string `json:"token_hash"`
}

// HashToken returns the hash recorded for an attempt token: its SHA-256 in hex.
// The token is 128 random bits, so the hash needs no salt.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TaskFailedData is the payload of task.failed. Exactly one of ExitCode and Error
// is set: Error says why there is no exit code, such as a signal or a failed
// spawn (§6.2).
type TaskFailedData struct {
	ExitCode *int   `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
}
