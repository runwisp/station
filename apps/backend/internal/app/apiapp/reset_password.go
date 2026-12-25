package apiapp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/auth/session"
	"github.com/runwisp/station-backend/internal/core"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
	"github.com/runwisp/station-backend/internal/util"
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

// SetOperator makes the user with email the station's operator. It backs
// `station set-operator`: the way to hand the role on, and to fill it on a
// station whose operator deleted their account.
func SetOperator(ctx context.Context, platformDB *sql.DB, mx *metrics.Registry, email string) error {
	repo := platformrepo.New(platformDB, mx)
	user, err := repo.GetUserByEmail(ctx, util.NormalizeEmail(email))
	if errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("no user with email %q", email)
	} else if err != nil {
		return err
	}
	return repo.SetInstallationOperator(ctx, user.ID)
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
