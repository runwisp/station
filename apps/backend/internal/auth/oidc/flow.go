package oidc

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"time"
)

// FlowTTL is how long a sign-in attempt may spend at the provider before its
// flow cookie is refused.
const FlowTTL = 10 * time.Minute

// Flow is what a sign-in attempt carries from Begin to Finish besides the
// protocol secrets: where the provider sends the browser back and what the
// station does once it is back.
type Flow struct {
	// RedirectURI is the callback URL registered at the provider. The token
	// exchange must repeat it exactly, so it travels with the attempt.
	RedirectURI string `json:"r"`
	// Next is the same-origin path to land on after sign-in.
	Next string `json:"n,omitempty"`
	// Invite and Setup are an invite token and the first-account setup token,
	// for an attempt that may create the account.
	Invite string `json:"i,omitempty"`
	Setup  string `json:"s,omitempty"`
	// Link is the user signed in when the attempt started: the one account
	// the installation operator's may be linked to by email (see
	// authsvc.Service.oidcUser).
	Link string `json:"l,omitempty"`
}

// flowState is the sealed content of the flow cookie. AES-GCM both hides the
// PKCE verifier and setup token and makes the cookie tamper-proof: only this
// station can mint one, and the state in it must come back from the provider.
type flowState struct {
	Flow
	State    string `json:"st"`
	Nonce    string `json:"no"`
	Verifier string `json:"pv"`
	Exp      int64  `json:"x"`
}

func (p *Provider) sealFlow(f flowState) (string, error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return "", fmt.Errorf("oidc: encode flow: %w", err)
	}
	return p.flowBox.Seal(string(raw))
}

// openFlow returns the attempt sealed in cookie if it is intact, unexpired,
// and state is the one it was started with.
func (p *Provider) openFlow(cookie, state string) (flowState, error) {
	if cookie == "" {
		return flowState{}, fmt.Errorf("%w: no flow cookie", ErrInvalidFlow)
	}
	raw, err := p.flowBox.Open(cookie)
	if err != nil {
		return flowState{}, fmt.Errorf("%w: flow cookie does not open", ErrInvalidFlow)
	}
	var f flowState
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return flowState{}, fmt.Errorf("%w: flow cookie does not decode", ErrInvalidFlow)
	}
	if p.clock.Now().Unix() > f.Exp {
		return flowState{}, fmt.Errorf("%w: sign-in attempt expired", ErrInvalidFlow)
	}
	if f.State == "" || subtle.ConstantTimeCompare([]byte(state), []byte(f.State)) != 1 {
		return flowState{}, fmt.Errorf("%w: state mismatch", ErrInvalidFlow)
	}
	return f, nil
}
