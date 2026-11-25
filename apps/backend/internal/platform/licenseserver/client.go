// Package licenseserver is the HTTP client of the license server that leases
// online license keys.
package licenseserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Request asks for a lease of Key for one installation.
type Request struct {
	Key            string `json:"key"`
	InstallationID string `json:"installationId"`
	Version        string `json:"version"`
	Machines       int    `json:"machines"`
	Users          int    `json:"users"`
	// Move takes the key over from the installation it is active on.
	Move bool `json:"move,omitempty"`
}

// Reply is the server's answer: a signed Lease, or the Reason it refused.
type Reply struct {
	Lease    string     `json:"lease"`
	Reason   string     `json:"reason"`
	LastSeen *time.Time `json:"lastSeen"`
}

// Client talks to the license server at URL.
type Client struct {
	url  string
	http *http.Client
}

// New is a client of the server at url with a 15 s timeout.
func New(url string) *Client {
	return &Client{url: strings.TrimSuffix(url, "/"), http: &http.Client{Timeout: 15 * time.Second}}
}

// Lease requests a lease. A refusal (403 or 409 with a reason) is a Reply
// with Reason set; anything else that isn't a lease is an error.
func (c *Client) Lease(ctx context.Context, r Request) (Reply, error) {
	body, _ := json.Marshal(r)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/v1/lease", bytes.NewReader(body))
	if err != nil {
		return Reply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return Reply{}, fmt.Errorf("license server unreachable: %w", err)
	}
	defer resp.Body.Close()
	var out Reply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return Reply{}, fmt.Errorf("license server: HTTP %d", resp.StatusCode)
	}
	switch {
	case resp.StatusCode == http.StatusOK && out.Lease != "":
		return Reply{Lease: out.Lease}, nil
	case (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusConflict) && out.Reason != "":
		return Reply{Reason: out.Reason, LastSeen: out.LastSeen}, nil
	}
	return Reply{}, fmt.Errorf("license server: HTTP %d", resp.StatusCode)
}
