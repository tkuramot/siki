package core

import (
	"fmt"
	"strings"
)

// ApplyOptions are the flags of siki project apply (§4.6).
type ApplyOptions struct {
	Base         *int64 // reject unless the last plan.applied has this seq
	AllowRemove  bool   // allow dropping tasks that are not done
	AllowRestore bool   // allow bringing history tasks back into the plan
}

// ChangeKind is what applying a plan does to one task.
type ChangeKind string

// Change kinds.
const (
	ChangeAdded     ChangeKind = "add"
	ChangeModified  ChangeKind = "modify"
	ChangeRestored  ChangeKind = "restore"
	ChangeDeleted   ChangeKind = "delete"
	ChangeToHistory ChangeKind = "to-history"
)

// Change is what applying a plan does to one task: one line of the diff apply prints.
type Change struct {
	TaskID string
	Kind   ChangeKind
	Fields []string // for Modified and Restored: which of title, deps, vars differ
}

// String formats the change as one line of the diff.
func (c Change) String() string {
	if len(c.Fields) == 0 {
		return fmt.Sprintf("%-10s %s", c.Kind, c.TaskID)
	}
	return fmt.Sprintf("%-10s %s (%s)", c.Kind, c.TaskID, strings.Join(c.Fields, ", "))
}
