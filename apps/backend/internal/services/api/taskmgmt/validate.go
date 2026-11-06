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

// validateTaskFields is the shared Create/Update field validation sequence.
func validateTaskFields(f taskFields) error {
	if err := validateTaskSize(f.Description, f.Script, f.Env); err != nil {
		return err
	}
	if f.Distribution != nil {
		if err := validateDistribution(*f.Distribution); err != nil {
			return err
		}
	}
	if f.ConcurrencyBehavior != nil {
		if err := validateConcurrencyBehavior(*f.ConcurrencyBehavior); err != nil {
			return err
		}
	}
	if f.RestartPolicy != nil {
		if err := validateRestartPolicy(*f.RestartPolicy); err != nil {
			return err
		}
	}
	if f.RetryBackoff != nil {
		if err := validateRetryBackoff(*f.RetryBackoff); err != nil {
			return err
		}
	}
	if err := validateCatchUp(f.CatchUp, f.MaxCatchUpRuns); err != nil {
		return err
	}
	if err := validateJitter(f.Jitter); err != nil {
		return err
	}
	if err := validateService(f.Kind, f.Instances, f.RestartBackoff); err != nil {
		return err
	}
	if err := validateRetention(f.RetentionRuns, f.RetentionInterval); err != nil {
		return err
	}
	if f.Schedules != nil {
		if err := validateScheduleInputs(*f.Schedules); err != nil {
			return err
		}
	}
	if f.Triggers != nil {
		if err := validateTriggerInputs(*f.Triggers); err != nil {
			return err
		}
	}
	if f.InputDefinition != nil {
		if err := validateInputDefinition(*f.InputDefinition); err != nil {
			return err
		}
	}
	if f.Failures != nil {
		if err := validateFailures(*f.Failures); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidFailures, err)
		}
	}
	return nil
}

// validateCatchUp enforces the missed-tick policy knobs:
//   - catch_up, when supplied (non-empty), must be a known MissedRunPolicy.
//     The empty string is accepted as "unset" (the scheduler treats it as the
//     latest default), so an omitted field never errors.
//   - max_catch_up_runs, when supplied, must be >= 1 (mirrors the daemon's
//     "must be a positive integer"); it only takes effect under catch_up=all.
//
// catchUp is a pointer so Update can pass nil for "not supplied"; Create
// passes the address of its (possibly empty) value.
func validateCatchUp(catchUp *domain.MissedRunPolicy, maxRuns *int) error {
	if catchUp != nil && *catchUp != "" && !catchUp.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidCatchUp, *catchUp)
	}
	if maxRuns != nil && *maxRuns < 1 {
		return fmt.Errorf("%w: maxCatchUpRuns must be >= 1", ErrInvalidCatchUp)
	}
	return nil
}

// JitterCapMS bounds the per-task start-jitter window at a full day, in
// milliseconds. Mirrors the daemon's config.JitterCap (24h) so station rejects a
// window the daemon would reject anyway.
const JitterCapMS = 24 * 60 * 60 * 1000

// validateJitter enforces the start-jitter window: when supplied it must be
// non-negative and within JitterCapMS. Nil (Update) or 0 (Create default) means
// no jitter and is always accepted.
func validateJitter(jitter *int) error {
	if jitter == nil {
		return nil
	}
	if *jitter < 0 {
		return fmt.Errorf("%w: jitter must be >= 0", ErrInvalidJitter)
	}
	if *jitter > JitterCapMS {
		return fmt.Errorf("%w: jitter %dms exceeds the cap of %dms", ErrInvalidJitter, *jitter, JitterCapMS)
	}
	return nil
}

// MaxServiceInstances caps the instances a single service can request. Mirrors
// the daemon's config.MaxServiceInstances so station rejects what the daemon
// would reject anyway.
const MaxServiceInstances = 64

// validateService enforces the always-on service knobs:
//   - kind, when supplied, must be a known TaskKind ("task" or "service").
//     There is no empty spelling: Create passes the caller's explicit kind and
//     the REST layer requires it, so an empty kind is a rejected value.
//   - instances, when supplied, must be in [1, MaxServiceInstances].
//   - restart_backoff, when supplied (non-empty), must be a known curve.
//
// Each is a pointer so Update can pass nil for "not supplied"; Create passes
// the address of its explicit value.
func validateService(kind *domain.TaskKind, instances *int, backoff *domain.ServiceRestartBackoff) error {
	if kind != nil && !kind.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidService, *kind)
	}
	if instances != nil && (*instances < 1 || *instances > MaxServiceInstances) {
		return fmt.Errorf("%w: instances must be between 1 and %d", ErrInvalidService, MaxServiceInstances)
	}
	if backoff != nil && *backoff != "" && !backoff.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidService, *backoff)
	}
	return nil
}

// MaxRetentionInterval caps the time-based retention clamp at one year, a
// reasonable upper bound.
const MaxRetentionInterval = 365 * 24 * time.Hour

// validateRetention enforces:
//   - retention_runs >= 1 if set (keeping zero runs isn't a policy; leave it
//     unset for the station default).
//   - retention_interval > 0 and <= MaxRetentionInterval if set.
//
// Either knob may be set alone. With both, an execution goes once it is past
// the newest retention_runs AND older than retention_interval; an interval
// alone evicts by age only; neither falls back to the station-wide
// RUNWISP_RETENTION_RUNS (see scheduler/retention).
func validateRetention(runs *int, interval *time.Duration) error {
	if runs != nil && *runs < 1 {
		return fmt.Errorf("%w: retentionRuns must be >= 1", ErrInvalidRetention)
	}
	if interval != nil {
		if *interval <= 0 {
			return fmt.Errorf("%w: retentionInterval must be > 0", ErrInvalidRetention)
		}
		if *interval > MaxRetentionInterval {
			return fmt.Errorf("%w: retentionInterval must be <= %s", ErrInvalidRetention, MaxRetentionInterval)
		}
	}
	return nil
}

// failureReasons are the end reasons a `failures` token may name: the daemon's
// model.AllEndReasons minus "succeeded". Mirrors the daemon so Station rejects
// at save time a list the daemon would reject at dispatch.
var failureReasons = []string{
	"failed", "stopped", "timeout", "crashed", "skipped", "log_overflow", "queue_full",
	"dst_skipped", "daemon_stopped", "missed", "start_failed", "unhealthy",
}

// validateFailures checks a `failures` list against the daemon's grammar
// (model.ParseFailures): each token is an end reason, an exit code 1-255 or
// range "lo-hi", or "output:<RE2 regex>", optionally prefixed with + or -; a
// list is either all bare tokens or all +/- deltas.
func validateFailures(tokens []string) error {
	sawDelta, sawBare := false, false
	for _, raw := range tokens {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			return errors.New("empty token")
		}
		if tok[0] == '+' || tok[0] == '-' {
			sawDelta = true
			tok = strings.TrimSpace(tok[1:])
		} else {
			sawBare = true
		}
		if err := validateFailureToken(tok, raw); err != nil {
			return err
		}
	}
	if sawDelta && sawBare {
		return errors.New("cannot mix bare tokens with +/- deltas")
	}
	return nil
}

func validateFailureToken(tok, raw string) error {
	if pattern, ok := strings.CutPrefix(tok, "output:"); ok {
		if pattern == "" {
			return fmt.Errorf("%q has an empty output: pattern", raw)
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("%q is not a valid output pattern: %w", raw, err)
		}
		return nil
	}
	if tok != "" && tok[0] >= '0' && tok[0] <= '9' {
		loS, hiS, isRange := strings.Cut(tok, "-")
		if !isRange {
			hiS = loS
		}
		lo, errLo := strconv.Atoi(loS)
		hi, errHi := strconv.Atoi(hiS)
		if errLo != nil || errHi != nil || lo < 1 || hi > 255 || lo > hi {
			return fmt.Errorf("%q must be an exit code or range within 1-255", raw)
		}
		return nil
	}
	if !slices.Contains(failureReasons, tok) {
		return fmt.Errorf("%q is not a known end reason, exit code, or output: pattern", raw)
	}
	return nil
}

// isConfigScript reports whether script is a reference to a task in the
// runner's own runwisp.toml (type "config").
func isConfigScript(script json.RawMessage) bool {
	var head struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(script, &head) == nil && head.Type == "config"
}

// StationScript is t's script as the API shows it: nil while a runwisp.toml
// task runs what its TOML defines. The config reference stored then is how
// dispatch asks the daemon for its own TOML task; it isn't a script anyone
// edits, so it stays out of the API (ResolvedScript shows that command).
func StationScript(t domain.Task) json.RawMessage {
	if isConfigScript(t.Script) {
		return nil
	}
	return t.Script
}
