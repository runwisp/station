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
	svc := authsvc.New(
		platformrepo.New(platformDB, mx),
		session.NewDBStore(platformsqlc.New(platformDB), nil),
		nil, timex.System(), config.AuthConfig{}, nil, authsvc.AccessPolicy{},
	)
	pw := rand.Text()
	return pw, svc.SetPassword(ctx, email, pw)
}
