package taskmgmt

import (
	"context"
	"fmt"
	"reflect"
	"sort"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
)

// SetAudit wires the audit log the task, schedule and org setting changes are
// recorded in. Without one nothing is recorded.
func (s *Service) SetAudit(a core.AuditRecorder) { s.audit = a }

// SetArchives sets the blob store deletes reach. Without it a deleted
// task's or runner's log archives stay on disk (tests).
func (s *Service) SetArchives(a logobject.ArchiveDeleter) { s.archives = a }

// deleteArchives deletes paths' log archives, a no-op before SetArchives.
func (s *Service) deleteArchives(ctx context.Context, orgID string, paths []string) error {
	if s.archives == nil {
		return nil
	}
	if err := s.archives.Delete(ctx, orgID, paths); err != nil {
		return fmt.Errorf("delete log archives: %w", err)
	}
	return nil
}

func (s *Service) record(ctx context.Context, orgID string, e domain.AuditEntry) {
	if s.audit != nil {
		s.audit.Record(ctx, orgID, e)
	}
}

// recordTask audits a change to one task (its schedules and triggers
// included: they change through the task).
func (s *Service) recordTask(ctx context.Context, orgID, action string, t domain.Task, details map[string]any) {
	s.record(ctx, orgID, domain.AuditEntry{
		Action: action, TargetKind: "task", TargetID: t.ID, TargetName: t.Name, Details: details,
	})
}

// changedFields lists, sorted, the REST names of the task fields that differ
// between before and after, plus schedules and triggers when they changed.
func changedFields(before, after domain.Task, schedules, triggers bool) []string {
	var keys []string
	b, a := reflect.ValueOf(before), reflect.ValueOf(after)
	for _, f := range definitionFields {
		was, is := b.FieldByIndex(f.task).Interface(), a.FieldByIndex(f.task).Interface()
		if get, ok := overrideFields[f.key]; ok {
			was, is = get(before), get(after)
		}
		if !reflect.DeepEqual(was, is) {
			keys = append(keys, f.key)
		}
	}
	if schedules {
		keys = append(keys, overrideSchedules)
	}
	if triggers {
		keys = append(keys, triggersField)
	}
	sort.Strings(keys)
	return keys
}

// updateDetails says which fields a task update changed, the names of the
// secrets it set or removed, and its entry in the task's history (changeID).
func updateDetails(fields []string, secrets map[string]any, changeID string) map[string]any {
	if len(fields) == 0 && secrets == nil {
		return nil
	}
	d := map[string]any{"changeId": changeID}
	if len(fields) > 0 {
		d["fields"] = fields
	}
	if secrets != nil {
		d["secrets"] = secrets
	}
	return d
}

// sameTriggers reports whether a and b hold the same trigger set.
func sameTriggers(a, b []domain.TaskTrigger) bool {
	set := func(ts []domain.TaskTrigger) map[string]bool {
		m := map[string]bool{}
		for _, t := range ts {
			m[t.TargetTaskID+"|"+string(t.Condition)] = true
		}
		return m
	}
	return reflect.DeepEqual(set(a), set(b))
}
