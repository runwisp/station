package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestValidateJitter(t *testing.T) {
	ms := func(v int) *int { return &v }
	cases := []struct {
		name    string
		jitter  *int
		wantErr bool
	}{
		{"nil is unset", nil, false},
		{"zero is no jitter", ms(0), false},
		{"positive within cap", ms(30 * 60 * 1000), false},
		{"exactly the cap", ms(JitterCapMS), false},
		{"negative rejected", ms(-1), true},
		{"over the cap rejected", ms(JitterCapMS + 1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateJitter(tc.jitter)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidJitter) {
					t.Fatalf("err = %v, want ErrInvalidJitter", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
		})
	}
}

func TestValidateInputDefinition(t *testing.T) {
	cases := []struct {
		name    string
		def     domain.InputDefinition
		wantErr bool
	}{
		{"nil ok", nil, false},
		{"valid kind and type", domain.InputDefinition{"x": {Kind: domain.TaskParamEnv, Type: domain.TaskParamTypeString}}, false},
		{"invalid kind rejected", domain.InputDefinition{"x": {Kind: "bogus"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateInputDefinition(tc.def)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInputDefinition) {
					t.Fatalf("err = %v, want ErrInvalidInputDefinition", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
		})
	}
}

func TestValidateInputValues(t *testing.T) {
	def := domain.InputDefinition{"count": {Type: domain.TaskParamTypeNumber}}
	cases := []struct {
		name    string
		values  domain.InputValues
		wantErr bool
	}{
		{"valid", domain.InputValues{"count": "1"}, false},
		{"not a number", domain.InputValues{"count": "nope"}, true},
		{"undeclared key is left alone", domain.InputValues{"other": "1"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateInputValues(def, tc.values)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInputValues) {
					t.Fatalf("err = %v, want ErrInvalidInputValues", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
		})
	}
}

func TestValidateScheduleZone(t *testing.T) {
	for tz, ok := range map[string]bool{"": true, "Europe/Bratislava": true, "Local": false} {
		err := validateTaskFields(UpdateTaskInput{Schedules: &[]ScheduleInput{{Cron: "0 3 * * *", Timezone: tz}}})
		if ok != (err == nil) || !ok && !errors.Is(err, ErrInvalidTimezone) {
			t.Errorf("%q: err = %v", tz, err)
		}
	}
}

func TestValidateFailures(t *testing.T) {
	ok := [][]string{
		nil,
		{"failed", "timeout", "1-23", "42", "output:(?i)error"},
		{"+stopped", "-missed", "+30-35", "-output:x"},
	}
	for _, tokens := range ok {
		if err := validateTaskFields(UpdateTaskInput{Failures: &tokens}); err != nil {
			t.Errorf("%q: %v", tokens, err)
		}
	}
	bad := [][]string{
		{"succeeded"},
		{"bogus"},
		{"0"},
		{"256"},
		{"5-2"},
		{"1-x"},
		{"output:"},
		{"output:("},
		{""},
		{"+"},
		{"failed", "+timeout"},
	}
	for _, tokens := range bad {
		if err := validateTaskFields(UpdateTaskInput{Failures: &tokens}); !errors.Is(err, ErrInvalidFailures) {
			t.Errorf("%q: err = %v, want ErrInvalidFailures", tokens, err)
		}
	}
}

func TestCreateTaskStationDispatchGate(t *testing.T) {
	off, on := false, true
	shell := json.RawMessage(`{"type":"shell","script":"echo hi"}`)
	config := json.RawMessage(`{"type":"config","taskName":"backup"}`)
	cases := []struct {
		name     string
		dispatch *bool
		script   json.RawMessage
		wantErr  bool
	}{
		{"opted out, shell", &off, shell, true},
		{"opted out, config reference", &off, config, false},
		{"opted in, shell", &on, shell, false},
		{"never connected, shell", nil, shell, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, repo, _ := newService()
			repo.Get("org-1").Runners["runner-a"] = domain.Runner{ID: "runner-a", Enabled: true, StationDispatch: c.dispatch}
			_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
				RunnerIDs: []string{"runner-a"}, Name: "x", Kind: domain.KindTask, Script: c.script,
			})
			if got := errors.Is(err, ErrStationDispatchOff); got != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}
