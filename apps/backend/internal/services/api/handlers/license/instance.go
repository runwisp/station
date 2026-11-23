package licensehandlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// InstanceSettings is the station configuration the overview reports.
type InstanceSettings struct {
	SignupMode   string
	EmailEnabled bool
	OIDCEnabled  bool
	OIDCOnly     bool
	// OIDCEnterprise: the provider is an enterprise identity provider, which
	// needs a license key (oidc.EnterpriseIssuer).
	OIDCEnterprise bool
	UpdateCheck    bool
}

// InstanceInput has no parameters.
type InstanceInput struct{}

// InstanceLicenseDTO is the license and its machine meter.
type InstanceLicenseDTO struct {
	Kind              string     `json:"kind" enum:"community,pro,trial,noncommercial,enterprise,early_access"`
	Licensee          string     `json:"licensee,omitempty"`
	ExpiresAt         *time.Time `json:"expiresAt,omitempty"`
	EarlyAccessEndsAt *time.Time `json:"earlyAccessEndsAt,omitempty" doc:"when an Early Access key stops working on this release; updating to a newer Early Access release moves it. Absent unless kind is early_access"`
	Limit             int        `json:"limit" doc:"machines the license is sized for, 0 for unlimited"`
	Machines          int        `json:"machines" doc:"machines counted: the 95th percentile of hourly connected daemons over the last 30 days"`
	ConnectedNow      int        `json:"connectedNow" doc:"daemons connected right now, one per connection"`
	Over              bool       `json:"over" doc:"more machines are connected than the license is sized for; only a notice"`
	Users             int        `json:"users" doc:"accounts on the station"`
	KeySource         string     `json:"keySource" enum:",env,settings" doc:"where the key comes from: none, RUNWISP_LICENSE_KEY, or set from the dashboard"`
	Online            bool       `json:"online" doc:"the key is leased from the license server and renewed daily"`
	LeaseUntil        *time.Time `json:"leaseUntil,omitempty" doc:"when the lease runs out unless renewed"`
	RenewedAt         *time.Time `json:"renewedAt,omitempty"`
	RenewError        string     `json:"renewError,omitempty" doc:"why the last renewal failed"`
	InUse             bool       `json:"inUseElsewhere" doc:"the key is active on another station; moving it takes it over"`
	Server            string     `json:"server,omitempty" doc:"the license server free Early Access keys are requested from; absent when this installation has none"`
}

// licenseDTO is st as the operator sees it.
func licenseDTO(st core.LicenseStatus, live core.LiveMachineLister) InstanceLicenseDTO {
	d := InstanceLicenseDTO{
		Kind: st.Kind, Licensee: st.Licensee, ExpiresAt: st.ExpiresAt, EarlyAccessEndsAt: st.EarlyAccessEndsAt,
		Limit: st.Limit, Machines: st.Machines,
		Over:  st.Over(),
		Users: st.Users, KeySource: st.KeySource, Online: st.Online,
		LeaseUntil: st.LeaseUntil, RenewedAt: st.RenewedAt, RenewError: st.RenewError, InUse: st.InUseElsewhere, Server: st.Server,
	}
	if live != nil {
		d.ConnectedNow = len(live.LiveMachines())
	}
	return d
}

// InstanceOrgDTO is one org.
type InstanceOrgDTO struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	CreatedAt *time.Time `json:"createdAt,omitempty" doc:"absent for orgs created before it was recorded"`
	Members   int        `json:"members"`
	Runners   int        `json:"runners"`
}

// InstanceUserDTO is one user.
type InstanceUserDTO struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	Name         string     `json:"name"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastActiveAt *time.Time `json:"lastActiveAt,omitempty" doc:"newest session activity; absent when the user has no session left"`
	Verified     bool       `json:"verified" doc:"the email address is verified"`
}

// InstanceOutput is the operator's overview of the installation.
type InstanceOutput struct {
	Body struct {
		SignupMode       string             `json:"signupMode" enum:"open,invite-only,disabled"`
		EmailEnabled     bool               `json:"emailEnabled" doc:"email delivery is configured (RUNWISP_SMTP_HOST)"`
		OIDCEnabled      bool               `json:"oidcEnabled" doc:"single sign-on is configured"`
		OIDCOnly         bool               `json:"oidcOnly" doc:"password sign-in is off (RUNWISP_OIDC_ONLY)"`
		OIDCNeedsLicense bool               `json:"oidcNeedsLicense" doc:"the provider is an enterprise identity provider and no license key is in force: sign-in through it is paused, and only the operator may sign in with a password"`
		UpdateCheck      bool               `json:"updateCheckEnabled" doc:"the update check (RUNWISP_CHECK_UPDATES) is on"`
		License          InstanceLicenseDTO `json:"license"`
	}
}

// InstanceListInput selects one page of the installation's orgs or users.
type InstanceListInput struct {
	pagecursor.Params
	Q string `query:"q" maxLength:"200" doc:"Substring of the org name or id, or of the user's email or name, any case"`
}

// InstanceOrgsOutput is one page of the active orgs, by name.
type InstanceOrgsOutput struct {
	Body struct {
		Orgs []InstanceOrgDTO `json:"orgs"`
		pagecursor.Page
	}
}

// InstanceUsersOutput is one page of the users, by sign-up time.
type InstanceUsersOutput struct {
	Body struct {
		Users []InstanceUserDTO `json:"users"`
		pagecursor.Page
	}
}

// The one order each operator list pages in.
const (
	instanceOrgSort  = "name"
	instanceUserSort = "created"
)

func registerInstance(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "instance-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/instance",
		Summary:     "Get the instance overview",
		Description: "The station's settings, license and machine meter. Its orgs and users page through GET /api/v1/instance/orgs and /users. Only for the installation operator (the account that claimed the setup).",
		Tags:        []string{"license"},
	}, func(ctx context.Context, _ *InstanceInput) (*InstanceOutput, error) {
		if err := instanceGate(ctx, deps); err != nil {
			return nil, err
		}
		out := &InstanceOutput{}
		b := &out.Body
		s := deps.Settings
		b.SignupMode, b.EmailEnabled, b.OIDCEnabled, b.OIDCOnly, b.UpdateCheck = s.SignupMode, s.EmailEnabled, s.OIDCEnabled, s.OIDCOnly, s.UpdateCheck
		b.OIDCNeedsLicense = s.OIDCEnterprise && (deps.License == nil || !deps.License.Status().Has(core.GrantEnterpriseSSO))
		if deps.License != nil {
			b.License = licenseDTO(deps.License.Status(), deps.LiveMachines)
			// The license's own count refreshes hourly; this one is current,
			// so a fresh install doesn't show 0 users to its first one.
			n, err := deps.Instance.UserCount(ctx)
			if err != nil {
				return nil, huma.Error500InternalServerError("Couldn't count the users.", err)
			}
			b.License.Users = n
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "instance-orgs-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/instance/orgs",
		Summary:     "List the installation's orgs",
		Description: "One page of the active orgs, by name, with member and runner counts. Only for the installation operator.",
		Tags:        []string{"license"},
	}, func(ctx context.Context, in *InstanceListInput) (*InstanceOrgsOutput, error) {
		if err := instanceGate(ctx, deps); err != nil {
			return nil, err
		}
		var afterName, afterID string
		if in.After != "" {
			if err := pagecursor.Decode(in.After, instanceOrgSort, &afterName, &afterID); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		orgs, more, total, err := deps.Instance.Orgs(ctx, in.Q, afterName, afterID, in.Limit)
		if err != nil {
			return nil, huma.Error500InternalServerError("Couldn't list the organizations.", err)
		}
		out := &InstanceOrgsOutput{}
		out.Body.Orgs = make([]InstanceOrgDTO, len(orgs))
		for i, o := range orgs {
			out.Body.Orgs[i] = InstanceOrgDTO{ID: o.ID, Name: o.Name, CreatedAt: o.CreatedAt, Members: o.Members, Runners: o.Runners}
		}
		if more {
			last := orgs[len(orgs)-1]
			out.Body.NextCursor = pagecursor.Encode(instanceOrgSort, last.Name, last.ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "instance-users-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/instance/users",
		Summary:     "List the installation's users",
		Description: "One page of the users, by sign-up time. Only for the installation operator.",
		Tags:        []string{"license"},
	}, func(ctx context.Context, in *InstanceListInput) (*InstanceUsersOutput, error) {
		if err := instanceGate(ctx, deps); err != nil {
			return nil, err
		}
		var (
			afterAt time.Time
			afterID string
		)
		if in.After != "" {
			var err error
			if afterAt, afterID, err = pagecursor.DecodeAt(in.After, instanceUserSort); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		users, more, total, err := deps.Instance.Users(ctx, in.Q, afterAt, afterID, in.Limit)
		if err != nil {
			return nil, huma.Error500InternalServerError("Couldn't list the users.", err)
		}
		out := &InstanceUsersOutput{}
		out.Body.Users = make([]InstanceUserDTO, len(users))
		for i, u := range users {
			out.Body.Users[i] = InstanceUserDTO{
				ID: u.ID, Email: u.Email, Name: u.Name, CreatedAt: u.CreatedAt,
				LastActiveAt: u.LastActiveAt, Verified: u.EmailVerifiedAt != nil,
			}
		}
		if more {
			last := users[len(users)-1]
			out.Body.NextCursor = pagecursor.EncodeAt(instanceUserSort, last.CreatedAt, last.ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}

// instanceGate admits only the installation operator, and answers 503 while
// the overview isn't wired.
func instanceGate(ctx context.Context, deps Deps) error {
	if !isOperator(ctx, deps.Operator) {
		return huma.Error403Forbidden("Only the installation operator can see this.")
	}
	if deps.Instance == nil {
		return huma.Error503ServiceUnavailable("The instance overview isn't available.")
	}
	return nil
}
