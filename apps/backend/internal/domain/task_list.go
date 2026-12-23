package domain

import "time"

// Task list orders. TaskSortGroup lists grouped tasks first, by group then
// name, so a group reads as a block; TaskSortName is by name alone. Both end
// on the id, so every row has its own place in the order. TaskSortFailing
// lists the tasks whose newest run failed first, then by name; it orders one
// runner's tasks only, as working the flag out reads every task it orders.
// The list pages by task: the copies of one name (on several runners) share a
// list key and always land on the same page.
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

// TaskListFilter is one page of the task list: the copies that pass every set
// filter of the first Limit tasks after After in Sort order.
type TaskListFilter struct {
	Sort     string // TaskSortGroup or TaskSortName
	Desc     bool
	Q        string   // case-insensitive substring of the name, runner, group or id; "" = all
	RunnerID string   // "" = all
	Group    string   // "" = all
	Kind     TaskKind // "" = tasks and services
	Status   string   // one of TaskStatus*; "" = all
	Deleted  bool     // the trash instead of the live tasks
	Scope    *TaskScope
	After    *TaskListKey // nil = the first page
	Limit    int
}

// TaskListKey is a task's place in the list order, the keyset a page
// resumes after. Every copy of a task has the same key.
type TaskListKey struct {
	Failing   bool // TaskSortFailing only: the task's newest run failed
	Ungrouped bool
	Group     string
	Name      string
}

// ListKey returns t's place in the task list order.
func (t Task) ListKey() TaskListKey {
	return TaskListKey{Ungrouped: t.Group == "", Group: t.Group, Name: t.Name}
}

// TrimTaskPage keeps the copies of the first limit tasks of rows, a page read
// in sort order, and reports whether more followed. The failing order lists
// one runner, so a name is a key there; any other sort is the group order.
func TrimTaskPage(rows []Task, sort string, limit int) ([]Task, bool) {
	n := 0
	for i, t := range rows {
		if i == 0 || t.Name != rows[i-1].Name || (sort != TaskSortName && sort != TaskSortFailing && t.Group != rows[i-1].Group) {
			n++
		}
		if n > limit {
			return rows[:i], true
		}
	}
	return rows, false
}

// UpcomingRun is one scheduled fire of an enabled task.
type UpcomingRun struct {
	TaskID, RunnerID, Name string
	DisplayName            string // Task.DisplayName
	At                     time.Time
}
