package retry

import (
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestBackoff_Linear(t *testing.T) {
	b := domain.RetryBackoffLinear
	if got := Backoff(1000, &b, 0); got != 1000 {
		t.Errorf("attempt=0: %d", got)
	}
	if got := Backoff(1000, &b, 2); got != 3000 {
		t.Errorf("attempt=2: %d", got)
	}
	// Cap at MaxRetryDelayMs (300000).
	if got := Backoff(100_000, &b, 5); got != MaxRetryDelayMs {
		t.Errorf("cap: %d", got)
	}
}

func TestBackoff_Exponential(t *testing.T) {
	b := domain.RetryBackoffExponential
	if got := Backoff(1000, &b, 0); got != 1000 {
		t.Errorf("attempt=0: %d", got)
	}
	if got := Backoff(1000, &b, 3); got != 8000 {
		t.Errorf("attempt=3: %d", got)
	}
	if got := Backoff(1000, &b, 20); got != MaxRetryDelayMs {
		t.Errorf("cap: %d", got)
	}
}

func TestBackoff_NilCurveAndZeroDelay(t *testing.T) {
	if got := Backoff(2000, nil, 4); got != 2000 {
		t.Errorf("nil curve should be constant: %d", got)
	}
	if got := Backoff(0, nil, 1); got != 0 {
		t.Errorf("zero delay: %d", got)
	}
	if got := Backoff(-1, new(domain.RetryBackoffLinear), 1); got != 0 {
		t.Errorf("negative delay: %d", got)
	}
}

func TestShouldRetry(t *testing.T) {
	cases := []struct {
		policy   domain.RestartPolicy
		status   domain.ExecutionStatus
		attempt  int
		maxRetry int
		want     bool
	}{
		{domain.RestartNever, domain.ExecutionStatusErr, 0, 3, false},
		{domain.RestartAlways, domain.ExecutionStatusOK, 0, 3, true},
		{domain.RestartAlways, domain.ExecutionStatusErr, 2, 3, true},
		{domain.RestartAlways, domain.ExecutionStatusErr, 3, 3, false},
		{domain.RestartOnFailure, domain.ExecutionStatusOK, 0, 3, false},
		{domain.RestartOnFailure, domain.ExecutionStatusErr, 0, 3, true},
		{domain.RestartOnFailure, domain.ExecutionStatusCrashed, 0, 3, true},
		{"", domain.ExecutionStatusErr, 0, 3, true},                    // default = on-failure
		{"", domain.ExecutionStatusOK, 0, 3, false},                    // default = on-failure
		{domain.RestartAlways, domain.ExecutionStatusErr, 0, 0, false}, // 0 retries
		{domain.RestartAlways, domain.ExecutionStatusStopped, 0, 3, false},
		{domain.RestartOnFailure, domain.ExecutionStatusStopped, 0, 3, false},
	}
	for i, c := range cases {
		failed := Failed(domain.Task{}, c.status, "", nil)
		if got := ShouldRetry(c.policy, c.status, failed, c.attempt, c.maxRetry); got != c.want {
			t.Errorf("case %d (policy=%q status=%q attempt=%d max=%d): got %v want %v",
				i, c.policy, c.status, c.attempt, c.maxRetry, got, c.want)
		}
	}
}

func TestShouldRetryHonorsFailureVerdict(t *testing.T) {
	cases := []struct {
		status    domain.ExecutionStatus
		isFailure bool
		want      bool
	}{
		{domain.ExecutionStatusErr, false, false},    // exit code excluded by `failures`
		{domain.ExecutionStatusErr, true, true},      // classified failure
		{domain.ExecutionStatusStopped, true, false}, // never retry an operator stop
		{domain.ExecutionStatusTimeout, false, false},
	}
	for _, c := range cases {
		failed := Failed(domain.Task{}, c.status, "", new(c.isFailure))
		if got := ShouldRetry(domain.RestartOnFailure, c.status, failed, 0, 3); got != c.want {
			t.Errorf("status=%q isFailure=%v: got %v want %v", c.status, c.isFailure, got, c.want)
		}
	}
}

func TestFailedWithoutVerdict(t *testing.T) {
	cases := []struct {
		name      string
		failures  []string
		status    domain.ExecutionStatus
		endReason domain.EndReason
		isFailure *bool
		want      bool
	}{
		{"timeout excluded", []string{"-timeout"}, domain.ExecutionStatusTimeout, "", nil, false},
		{"reaper timeout, bare list without timeout", []string{"failed"}, domain.ExecutionStatusCrashed, domain.EndReasonTimeout, nil, false},
		{"timeout, default list", nil, domain.ExecutionStatusTimeout, "", nil, true},
		{"timeout, bare list with timeout", []string{"timeout"}, domain.ExecutionStatusTimeout, "", nil, true},
		{"daemon verdict wins", []string{"timeout"}, domain.ExecutionStatusErr, "", new(false), false},
		{"err, no verdict", []string{"-timeout"}, domain.ExecutionStatusErr, "", nil, true},
		{"ok", nil, domain.ExecutionStatusOK, "", nil, false},
	}
	for _, c := range cases {
		if got := Failed(domain.Task{Failures: c.failures}, c.status, c.endReason, c.isFailure); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestShouldRetryNeverRetriesStop(t *testing.T) {
	if ShouldRetry(domain.RestartOnFailure, domain.ExecutionStatusStopped, true, 0, 3) {
		t.Error("a stopped run must not retry")
	}
}
