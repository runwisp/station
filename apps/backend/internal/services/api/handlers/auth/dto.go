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
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// UserDTO is the user shape returned by /auth/* and /me.
type UserDTO struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	Image           *string    `json:"image,omitempty"`
	EmailVerifiedAt *time.Time `json:"emailVerifiedAt,omitempty"`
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
		Name        string `json:"name"                  minLength:"1"    doc:"Display name"`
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
	Body struct {
		Email    string `json:"email"    format:"email"`
		Password string `json:"password" minLength:"1"`
	}
}

// LoginOutput returns the user and sets the session cookie.
type LoginOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      struct {
		User UserDTO `json:"user"`
	}
}

// LogoutInput has no body.
type LogoutInput struct{}

// LogoutOutput clears the session cookie.
type LogoutOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

