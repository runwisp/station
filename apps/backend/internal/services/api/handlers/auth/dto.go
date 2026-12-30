// Package authhandlers exposes the api module's auth endpoints over huma.
//
// Handlers are thin: they parse the input DTO, call into authsvc.Service, and
// translate sentinel errors to huma error responses. They never import db
// packages directly (AGENTS.md hard rule 1).
package authhandlers

import (
	"net/http"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/buildinfo"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// UserDTO is the user shape returned by /auth/* and /me.
type UserDTO struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	Image           *string    `json:"image,omitempty"`
	EmailVerifiedAt *time.Time `json:"emailVerifiedAt,omitempty"`
	PendingEmail    string     `json:"pendingEmail,omitempty" doc:"The address email changes to once the link mailed there is opened"`
	CreatedAt       time.Time  `json:"createdAt"`
}

// OrgDTO is the organization shape returned by /me.
type OrgDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func userToDTO(u domain.User) UserDTO {
	return UserDTO{
		ID:              u.ID,
		Name:            u.Name,
		Email:           u.Email,
		Image:           u.Image,
		EmailVerifiedAt: u.EmailVerifiedAt,
		PendingEmail:    u.PendingEmail,
		CreatedAt:       u.CreatedAt,
	}
}

func orgsToDTOs(orgs []domain.Organization) []OrgDTO {
	out := make([]OrgDTO, len(orgs))
	for i, o := range orgs {
		out[i] = OrgDTO{ID: o.ID, Name: o.Name}
	}
	return out
}

// ListMyOrgsInput selects one page of the caller's orgs, by name.
type ListMyOrgsInput struct {
	pagecursor.Params
	Q string `query:"q" maxLength:"200" doc:"Substring of the org name, any case"`
}

// ListMyOrgsOutput is one page of the caller's orgs.
type ListMyOrgsOutput struct {
	Body struct {
		Orgs []OrgDTO `json:"orgs"`
		pagecursor.Page
	}
}

// SignupInput is the JSON body for POST /api/v1/auth/signup.
type SignupInput struct {
	Body struct {
		Email       string `json:"email"                 format:"email"   doc:"User email address"`
		Password    string `json:"password"              minLength:"8"    maxLength:"72" doc:"Plain-text password (8 to 72 bytes)"`
		Name        string `json:"name"                  minLength:"1"    pattern:"\\S" patternDescription:"a name that isn't blank" doc:"Display name"`
		InviteToken string `json:"inviteToken,omitempty"                  doc:"Optional invite token; required when signup mode is invite-only and the user table is non-empty"`
		SetupToken  string `json:"setupToken,omitempty"                   doc:"Setup token from the link the station logs at boot; required for the first account"`
	}
}

// SignupOutput returns the new user and sets the session cookie.
//
// EmailVerificationRequired tells the dash whether an email was dispatched.
// When false (SMTP disabled, or operator chose to skip verification), the
// dash sends the user straight into the app instead of showing an "email
// sent" page.
type SignupOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      struct {
		User                      UserDTO `json:"user"`
		EmailVerificationRequired bool    `json:"emailVerificationRequired"`
	}
}

// LoginInput is the JSON body for POST /api/v1/auth/login.
type LoginInput struct {
	// Device is the browser's device token from an earlier sign-in.
	Device string `cookie:"runwisp_device" hidden:"true"`
	Body   struct {
		Email    string `json:"email"    format:"email"`
		Password string `json:"password" minLength:"1"`
		Code     string `json:"code,omitempty" maxLength:"64" doc:"Authenticator app code or a recovery code, for an account with two-factor sign-in"`
	}
}

// LoginOutput returns the user and sets the session cookie, or says that the
// account needs a code and carries neither.
type LoginOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      struct {
		User              *UserDTO `json:"user,omitempty"    doc:"Absent while twoFactorRequired"`
		TwoFactorRequired bool     `json:"twoFactorRequired" doc:"The password is right and the account has two-factor sign-in: no session was started, send the request again with a code"`
	}
}

// LogoutInput has no body.
type LogoutInput struct{}

// LogoutOutput clears the session cookie.
type LogoutOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

// MeInput has no body.
type MeInput struct{}

// MeOutput is the JSON shape returned by GET /api/v1/me.
type MeOutput struct {
	Body MeOutputBody
}

// MeOutputBody is the signed-in user's view: GET /api/v1/me and
// POST /api/v1/me/active-org both return it.
type MeOutputBody struct {
	User        UserDTO  `json:"user"`
	ActiveOrgID *string  `json:"activeOrgId"`
	ActiveOrg   *OrgDTO  `json:"activeOrg" doc:"The active org; the user's other orgs page through GET /api/v1/me/orgs"`
	Permissions []string `json:"permissions"`
	// Version is the station release, for the dashboard footer. Only
	// signed-in users see it: the public /healthz doesn't report it.
	Version  string      `json:"version"  doc:"Station release version"`
	Instance InstanceDTO `json:"instance" doc:"Station settings the dashboard adapts to"`
}

// InstanceDTO tells a signed-in user's dashboard what this station is set up
// to do. HasPassword is per user; the rest is the station's configuration.
type InstanceDTO struct {
	SendmailEnabled    bool         `json:"sendmailEnabled"  doc:"The sendmail notification channel is available (RUNWISP_NOTIFY_SENDMAIL_PATH)"`
	EmailEnabled       bool         `json:"emailEnabled"     doc:"Email delivery is configured (RUNWISP_SMTP_HOST)"`
	UpdateCheckEnabled bool         `json:"updateCheckEnabled" doc:"The update check (RUNWISP_CHECK_UPDATES) is on"`
	LatestVersion      string       `json:"latestVersion,omitempty" doc:"A Station release newer than this one, when the update check found one"`
	HasPassword        bool         `json:"hasPassword"      doc:"The current user has a password; accounts created through single sign-on don't"`
	SSOLinked          bool         `json:"ssoLinked"        doc:"The current user's account is linked to the configured single sign-on provider"`
	Licensee           string       `json:"licensee,omitempty" doc:"Who the station's license key is issued to; absent without a valid key"`
	Licensed           bool         `json:"licensed"         doc:"A license is in force; grants lists what it unlocks"`
	Grants             []core.Grant `json:"grants" enum:"audit_log,custom_roles,member_permissions,enterprise_sso" doc:"The licensed features the license in force unlocks; empty under Community"`
	PublicURL          string       `json:"publicUrl,omitempty" doc:"The station's public origin (RUNWISP_DASH_URL, else the address the instance operator last signed in through); absent while unknown"`
	Operator           bool         `json:"operator"         doc:"The current user is the installation operator (the account that claimed the setup), who sees GET /api/v1/instance"`
	UntrustedProxy     string       `json:"untrustedProxy,omitempty" doc:"Operator only: the address of a proxy this request came through whose forwarding headers are ignored because it isn't in RUNWISP_HTTP_TRUSTED_PROXIES"`
}

// meBody builds the /me view of me.
func meBody(me authsvc.MeResult, instance InstanceDTO) MeOutputBody {
	instance.HasPassword = me.User.PasswordHash != nil
	instance.SSOLinked = me.SSOLinked
	instance.Operator = me.Operator
	var (
		active   *OrgDTO
		activeID *string
	)
	if me.ActiveOrg != nil {
		active = &OrgDTO{ID: me.ActiveOrg.ID, Name: me.ActiveOrg.Name}
		activeID = &active.ID
	}
	return MeOutputBody{
		User:        userToDTO(me.User),
		ActiveOrgID: activeID,
		ActiveOrg:   active,
		Permissions: ptr.OrEmpty(me.Permissions),
		Version:     buildinfo.Version,
		Instance:    instance,
	}
}

// SetActiveOrgInput is the JSON body for POST /api/v1/me/active-org.
type SetActiveOrgInput struct {
	Body struct {
		OrgID string `json:"orgId" minLength:"1"`
	}
}

// SetActiveOrgOutput rotates the session cookie and returns a fresh /me.
type SetActiveOrgOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      MeOutputBody
}

// ForgotPasswordInput is the JSON body for POST /api/v1/auth/forgot-password.
type ForgotPasswordInput struct {
	Body struct {
		Email string `json:"email" format:"email"`
	}
}

// ForgotPasswordOutput is empty (always returns 204).
type ForgotPasswordOutput struct{}

// ResetPasswordInput is the JSON body for POST /api/v1/auth/reset-password.
type ResetPasswordInput struct {
	Body struct {
		Email       string `json:"email"       format:"email"`
		Token       string `json:"token"       minLength:"1"`
		NewPassword string `json:"newPassword" minLength:"8" maxLength:"72"`
	}
}

// ResetPasswordOutput is empty (always returns 204).
type ResetPasswordOutput struct{}

// VerifyEmailInput is the JSON body for POST /api/v1/auth/verify-email.
type VerifyEmailInput struct {
	Body struct {
		Email string `json:"email" format:"email"`
		Token string `json:"token" minLength:"1"`
	}
}

// VerifyEmailOutput is empty (always returns 204).
type VerifyEmailOutput struct{}
