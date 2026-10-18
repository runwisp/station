package domain

import "slices"

// TaskScope narrows an org-wide task or execution list to what a caller's
// scoped grants cover: the listed tasks, and every task of the listed
// runners. A nil *TaskScope is unrestricted.
type TaskScope struct {
	TaskIDs   []string
	RunnerIDs []string
}

// Allows reports whether the task taskID on runnerID is in scope.
func (s *TaskScope) Allows(taskID, runnerID string) bool {
	return s == nil || slices.Contains(s.TaskIDs, taskID) || slices.Contains(s.RunnerIDs, runnerID)
}

// Empty reports whether a non-nil scope covers nothing.
func (s *TaskScope) Empty() bool {
	return s != nil && len(s.TaskIDs) == 0 && len(s.RunnerIDs) == 0
}

// NotificationScope narrows the in-app inbox to what a caller may read: a
// notification about a task needs that task in Tasks (a task-read scope), one
// about a runner but no task needs read access to that runner, and any other
// stays visible. A nil *NotificationScope is unrestricted.
type NotificationScope struct {
	Tasks      *TaskScope // nil: every task
	AllRunners bool       // every runner is readable; RunnerIDs is then unused
	RunnerIDs  []string
}

// Allows reports whether a notification about taskID and runnerID (either may
// be empty) is in scope.
func (s *NotificationScope) Allows(taskID, runnerID string) bool {
	switch {
	case s == nil:
		return true
	case taskID != "":
		return s.Tasks.Allows(taskID, runnerID)
	case runnerID != "":
		return s.AllRunners || slices.Contains(s.RunnerIDs, runnerID)
	}
	return true
}
