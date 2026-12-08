package domain

import "time"

// Task list orders. TaskSortGroup lists grouped tasks first, by group then
// name, so a group reads as a block; TaskSortName is by name alone. Both end
// on the id, so every row has its own place in the order. TaskSortFailing
// lists the tasks whose newest run failed first, then by name; it orders one
// runner's tasks only, as working the flag out reads every task it orders.
const (
	TaskSortGroup   = "group"
	TaskSortName    = "name"
	TaskSortFailing = "failing"
)

// Task list status filters. TaskStatusFailing keeps the tasks whose newest
// run failed, TaskStatusDisabled the disabled ones, TaskStatusStopped the
// services someone stopped (desired state stopped).
const (
	TaskStatusFailing  = "failing"
	TaskStatusDisabled = "disabled"
	TaskStatusStopped  = "stopped"
)

// TaskListFilter is one page of the task list: the rows after After in Sort
// order that pass every set filter.
type TaskListFilter struct {
	Sort     string // TaskSortGroup or TaskSortName
	Desc     bool
	Q        string // case-insensitive substring of the name, runner, group or id; "" = all
	RunnerID string // "" = all
	Group    string // "" = all
	Status   string // one of TaskStatus*; "" = all
	Deleted  bool   // the trash instead of the live tasks
	Scope    *TaskScope
	After    *TaskListKey // nil = the first page
	Limit    int
}

// TaskListKey is a task's place in the list order, the keyset a page
// resumes after.
type TaskListKey struct {
	Failing   bool // TaskSortFailing only: the task's newest run failed
	Ungrouped bool
	Group     string
	Name      string
	ID        string
}

// ListKey returns t's place in the task list order.
func (t Task) ListKey() TaskListKey {
	return TaskListKey{Ungrouped: t.Group == "", Group: t.Group, Name: t.Name, ID: t.ID}
}

// UpcomingRun is one scheduled fire of an enabled task.
type UpcomingRun struct {
	TaskID, RunnerID, Name string
	DisplayName            string // Task.DisplayName
	At                     time.Time
}
