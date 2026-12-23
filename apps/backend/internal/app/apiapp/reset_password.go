package apiapp

import (
	"context"
	"crypto/rand"
	"database/sql"

	"github.com/runwisp/station-backend/internal/auth/session"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// ResetPassword gives the user with email a new random password, signs out
// all their sessions, and returns the password. It backs `station
// reset-password`, the recovery path on installs without SMTP.
func ResetPassword(ctx context.Context, platformDB *sql.DB, mx *metrics.Registry, email string) (string, error) {
	pw := rand.Text()
	return pw, offlineAuth(platformDB, mx).SetPassword(ctx, email, pw)
}

// ResetTwoFactor turns two-factor sign-in off for the user with email. It
// backs `station reset-two-factor`, the way back in when both the phone and
// the recovery codes are lost.
func ResetTwoFactor(ctx context.Context, platformDB *sql.DB, mx *metrics.Registry, email string) error {
	return offlineAuth(platformDB, mx).ResetTwoFactor(ctx, email)
}

// offlineAuth is the auth service for a one-shot command: it sends no mail
// and signs nobody in.
func offlineAuth(platformDB *sql.DB, mx *metrics.Registry) *authsvc.Service {
	return authsvc.New(
		platformrepo.New(platformDB, mx),
		session.NewDBStore(platformsqlc.New(platformDB), nil),
		nil, timex.System(), config.AuthConfig{}, nil, authsvc.AccessPolicy{},
	)
}
