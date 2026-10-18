package core

import (
	"context"
	"errors"
)

// ErrAPITokenPaused: the token is valid, but its creator is linked to the
// single sign-on provider, which has not vouched for them recently (or
// refused to). Signing in through the provider resumes it.
var ErrAPITokenPaused = errors.New("api token paused: its owner must sign in through single sign-on again")

// APITokenAuthenticator resolves a plaintext org API token into a Session
// (APIToken=true, ActiveOrgID = the token's org, Permissions = the token's
// fixed grant). ok=false means unknown, revoked, or expired; a paused token
// fails with ErrAPITokenPaused.
type APITokenAuthenticator interface {
	AuthenticateAPIToken(ctx context.Context, token string) (sess Session, ok bool, err error)
}
