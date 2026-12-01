package taskshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	runnershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runners"
)

// ServiceInstanceDTO is one supervised service instance's latest reported state.
type ServiceInstanceDTO struct {
	Index        int        `json:"index"`
	State        string     `json:"state" enum:"running,restarting,stopped,fatal"`
	PID          int        `json:"pid,omitempty"`
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	RestartCount int        `json:"restartCount"`
	StartFails   *int       `json:"startFails,omitempty" doc:"Failed starts in a row since the instance last ran healthy; operator stops and restarts don't count. Absent for daemons too old to report it."`
	LastExitCode *int       `json:"lastExitCode,omitempty" doc:"Exit code of the instance's latest ended run, when it exited on its own."`
	LastSignal   string     `json:"lastSignal,omitempty" doc:"Signal that killed the instance's latest ended run (SIGKILL); lastExitCode is then absent."`
	// RunID is the instance's current or latest run; absent before its first.
	RunID string `json:"runId,omitempty"`
	// Daemon labels the daemon running the instance when several daemons
	// serve the runner.
	Daemon string `json:"daemon,omitempty"`
}

// ServiceStatusDTO is a service's latest supervisor snapshot reported by the
// daemon. reportedAt is when station recorded it: the freshness anchor.
type ServiceStatusDTO struct {
	TaskID           string               `json:"taskId"`
	State            string               `json:"state" enum:"running,degraded,stopped,fatal"`
	DesiredInstances int                  `json:"desiredInstances"`
	RunningInstances int                  `json:"runningInstances"`
	Instances        []ServiceInstanceDTO `json:"instances"`
	ReportedAt       time.Time            `json:"reportedAt"`
}

func toServiceStatusDTO(s domain.ServiceStatus) ServiceStatusDTO {
	instances := make([]ServiceInstanceDTO, len(s.Instances))
	for i, in := range s.Instances {
		instances[i] = ServiceInstanceDTO{
			Index:        in.Index,
			State:        string(in.State),
			PID:          in.PID,
			StartedAt:    in.StartedAt,
			RestartCount: in.RestartCount,
			StartFails:   in.StartFails,
			LastExitCode: in.LastExitCode,
			LastSignal:   in.LastSignal,
			RunID:        in.ExecutionID,
			Daemon:       in.Daemon,
		}
	}
	return ServiceStatusDTO{
		TaskID:           s.TaskID,
		State:            string(s.State),
		DesiredInstances: s.DesiredInstances,
		RunningInstances: s.RunningInstances,
		Instances:        instances,
		ReportedAt:       s.ReportedAt,
	}
}

// GetServiceStatusOutput returns a service's latest supervisor snapshot.
// available=false (nil status) means none is on hand: the runner is offline (the
// snapshot expired with its connection) or the service has never reported.
type GetServiceStatusOutput struct {
	Body struct {
		Available bool              `json:"available"`
		Status    *ServiceStatusDTO `json:"status,omitempty"`
	}
}

// ControlServiceInput is a start/stop/restart action on a service task.
type ControlServiceInput struct {
	OrgID  string `path:"orgId"`
	TaskID string `path:"taskId"`
	Body   struct {
		Action string `json:"action" enum:"start,stop,restart"`
	}
}

// ControlServiceOutput is each connected daemon's answer to the action.
type ControlServiceOutput struct {
	Body runnershandlers.DaemonResults
}
