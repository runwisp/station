package taskmgmt

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
)

// validateCron accepts exactly what the scheduler can run (and the daemon
// accepts): the shared cron grammar.
func validateCron(expr string) error {
	if err := cron.Validate(expr); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidCron, err)
	}
	return nil
}

func validateTimezone(tz string) error {
	if tz == "" {
		return nil
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidTimezone, err)
	}
	return nil
}

func validateDistribution(d domain.Distribution) error {
	switch d {
	case domain.DistributionLoadBalanced, domain.DistributionFanOut:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidDistribution, d)
	}
}

func validateConcurrencyBehavior(b domain.ConcurrencyBehavior) error {
	if !b.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidConcurrency, b)
	}
	return nil
}

func validateRestartPolicy(p domain.RestartPolicy) error {
	switch p {
	case domain.RestartNever, domain.RestartAlways, domain.RestartOnFailure:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidRestartPolicy, p)
	}
}

func validateRetryBackoff(b domain.RetryBackoff) error {
	switch b {
	case domain.RetryBackoffLinear, domain.RetryBackoffExponential:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidRetryBackoff, b)
	}
}

func validateTriggerCondition(c domain.TaskTriggerCondition) error {
	switch c {
	case domain.TaskTriggerOnSuccess, domain.TaskTriggerOnFailure, domain.TaskTriggerAlways:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidTriggerCond, c)
	}
}

// defaultedTriggerCondition applies the empty-value default (onSuccess).
// Single source of the default shared by validation and insertTriggers.
func defaultedTriggerCondition(c domain.TaskTriggerCondition) domain.TaskTriggerCondition {
	if c == "" {
		return domain.TaskTriggerOnSuccess
	}
	return c
}

func validateScheduleInputs(in []ScheduleInput) error {
	if len(in) > maxTaskSchedules {
		return fmt.Errorf("%w: %d schedules on one task (at most %d)", ErrInvalid, len(in), maxTaskSchedules)
	}
	for _, s := range in {
		if err := validateCron(s.Cron); err != nil {
			return err
		}
		if err := validateTimezone(s.Timezone); err != nil {
			return err
		}
	}
	return nil
}

// validateInputDefinition checks a task's parameter definitions in isolation
// (Kind/Type enums, non-empty Choices): it does not look at InputValues,
// since a required parameter with no default is a normal declaration, not a
// conflict (see validateInputValues for the value-side checks).
func validateInputDefinition(def domain.InputDefinition) error {
	if err := def.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInputDefinition, err)
	}
	return nil
}

// validateInputValues checks a value map against its definition, for every
// key that has a declaration: "number"-typed values that don't parse, and
// values outside Choices (unless AllowCustom). An undeclared key is left
// alone: see domain.InputDefinition.ValidateValues. Callers pass the
// merged/effective value map: this does not itself merge task defaults with
// overrides.
func validateInputValues(def domain.InputDefinition, values domain.InputValues) error {
	if err := def.ValidateValues(values); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInputValues, err)
	}
	return nil
}

func validateTriggerInputs(in []TriggerInput) error {
	if len(in) > maxTaskTriggers {
		return fmt.Errorf("%w: %d triggers on one task (at most %d)", ErrInvalid, len(in), maxTaskTriggers)
	}
	for _, tr := range in {
		if err := validateTriggerCondition(defaultedTriggerCondition(tr.Condition)); err != nil {
			return err
		}
	}
	return nil
}

// Bounds on a task's free text and its schedule and trigger rows. One org's
// oversized tasks would weigh on every read, on the scheduler's wake index
// and on the database every org shares. Far above any hand-written task.
const (
	maxTaskDescription = 16 << 10
	maxTaskScript      = 256 << 10
	maxTaskEnv         = 64 << 10 // keys and values together
	maxTaskSchedules   = 100
	maxTaskTriggers    = 100
)

// validateTaskSize refuses a description, script or env past its bound; nil
// means not supplied.
func validateTaskSize(desc *string, script *json.RawMessage, env *map[string]string) error {
	if desc != nil && len(*desc) > maxTaskDescription {
		return fmt.Errorf("%w: description longer than %d bytes", ErrInvalid, maxTaskDescription)
	}
	if script != nil && len(*script) > maxTaskScript {
		return fmt.Errorf("%w: script larger than %d bytes", ErrInvalid, maxTaskScript)
	}
	if env != nil {
		n := 0
		for k, v := range *env {
			n += len(k) + len(v)
		}
		if n > maxTaskEnv {
			return fmt.Errorf("%w: env larger than %d bytes", ErrInvalid, maxTaskEnv)
		}
	}
	return nil
}

// taskFields is the validatable subset of Create/Update task input. Nil
// pointers mean "not supplied" and are skipped (Update semantics); Create
// passes the address of every defaulted value.
type taskFields struct {
	Description         *string
	Script              *json.RawMessage
	Env                 *map[string]string
	Distribution        *domain.Distribution
	ConcurrencyBehavior *domain.ConcurrencyBehavior
	RestartPolicy       *domain.RestartPolicy
	RetryBackoff        *domain.RetryBackoff
	CatchUp             *domain.MissedRunPolicy
	MaxCatchUpRuns      *int
	Jitter              *int
	Kind                *domain.TaskKind
	Instances           *int
	RestartBackoff      *domain.ServiceRestartBackoff
	RetentionRuns       *int
	RetentionInterval   *time.Duration
	Schedules           *[]ScheduleInput
	Triggers            *[]TriggerInput
	InputDefinition     *domain.InputDefinition
	Failures            *[]string
}

