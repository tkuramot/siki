package core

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
	ChangeAdded    ChangeKind = "add"
	ChangeModified ChangeKind = "modify"
	ChangeRestored ChangeKind = "restore"
	ChangeDeleted  ChangeKind = "delete" // dropped from the plan before it ever started: gone
	ChangeRemoved  ChangeKind = "remove" // dropped from the plan after it started: kept as history (§4.6)
)

// ChangeField is a part of a task that applying a plan changes.
type ChangeField string

// Change fields.
const (
	FieldTitle ChangeField = "title"
	FieldDeps  ChangeField = "deps"
	FieldVars  ChangeField = "vars"
	FieldOrder ChangeField = "order" // the task moved among the tasks that stay in the plan, so its priority changed (§4.4)
)

// Change is what applying a plan does to one task: one entry of the diff apply prints.
type Change struct {
	TaskID string
	Kind   ChangeKind
	Fields []ChangeField // for Modified and Restored
}
