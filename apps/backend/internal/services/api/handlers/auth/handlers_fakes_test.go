package authhandlers_test

import (
	"context"
	"time"
)

// fakeSender accepts every token and sends nothing.
type fakeSender struct{}

func (fakeSender) VerifyPasswordReset(_ context.Context, _, _ string) error { return nil }

func (fakeSender) VerifyEmailToken(_ context.Context, _, _, _ string) error { return nil }

func (fakeSender) SendPasswordReset(_ context.Context, _, _ string) error { return nil }

func (fakeSender) SendEmailVerification(_ context.Context, _, _, _ string) error { return nil }

func (fakeSender) SendAccountExists(_ context.Context, _, _ string) error { return nil }

func (fakeSender) SendEmailChanged(_ context.Context, _, _ string, _ bool) error { return nil }

func (fakeSender) VerifyTokenForIdentifier(_, _ string, _, _ time.Time) error { return nil }
