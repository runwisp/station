package router

import (
	"errors"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

func TestPublicDetail(t *testing.T) {
	for in, want := range map[string]string{
		"taskmgmt: invalid cron expression: cron: invalid expression: x: expected 5 to 6 fields": "Invalid cron expression: x: expected 5 to 6 fields.",
		"dispatchmgmt: invalid input values: missing required parameter(s): env":                 "Invalid input values: missing required parameter(s): env.",
		"task name already in use":   "Task name already in use.",
		"Invalid email or password.": "Invalid email or password.",
		"":                           "",
	} {
		if got := publicDetail(in); got != want {
			t.Errorf("publicDetail(%q) = %q, want %q", in, got, want)
		}
	}
}

// A server error's cause stays out of the response; a client error's and a
// bad gateway's (the runner's own answer) go out.
func TestServerErrorCausesHidden(t *testing.T) {
	cause := errors.New("orgmgmt: insert: ERROR: duplicate key value violates unique constraint (SQLSTATE 23505)")
	if m := huma.Error500InternalServerError("Couldn't save.", cause).(*huma.ErrorModel); len(m.Errors) != 0 {
		t.Fatalf("500 leaked its cause: %+v", m.Errors[0])
	}
	if m := huma.Error422UnprocessableEntity("Bad input.", cause).(*huma.ErrorModel); len(m.Errors) != 1 {
		t.Fatalf("422 lost its detail: %+v", m.Errors)
	}
	if m := huma.Error502BadGateway("The runner couldn't read this log.", cause).(*huma.ErrorModel); len(m.Errors) != 1 {
		t.Fatalf("502 lost the runner's answer: %+v", m.Errors)
	}
}
