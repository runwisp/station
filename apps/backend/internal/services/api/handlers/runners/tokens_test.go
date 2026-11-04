package runnershandlers_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestRunnerTokenMintListRevoke(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners",
		testutil.MustJSON(t, map[string]any{"id": "r"})).Body.Close()

	// Mint
	mintRes := do(t, c, http.MethodPost, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tokens",
		testutil.MustJSON(t, map[string]any{}))
	if mintRes.StatusCode != http.StatusOK {
		t.Fatalf("mint status = %d", mintRes.StatusCode)
	}
	var minted struct {
		Token  string `json:"token"`
		Hash   string `json:"hash"`
		Hint   string `json:"hint"`
		Record struct {
			Hash     string `json:"hash"`
			RunnerID string `json:"runnerId"`
			Hint     string `json:"hint"`
		} `json:"record"`
	}
	decode(t, mintRes, &minted)
	if minted.Token == "" || minted.Hash == "" || minted.Hint == "" {
		t.Fatalf("missing fields: %+v", minted)
	}
	if !strings.HasPrefix(minted.Token, domain.RunnerTokenPrefix) {
		t.Fatalf("token prefix wrong: %q", minted.Token)
	}
	if minted.Record.Hash != minted.Hash || minted.Record.RunnerID != "r" {
		t.Fatalf("record mismatch: %+v", minted.Record)
	}

	// List
	listRes := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tokens", "")
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", listRes.StatusCode)
	}
	var listed struct {
		Tokens []struct {
			Hash string `json:"hash"`
			Hint string `json:"hint"`
		} `json:"tokens"`
	}
	decode(t, listRes, &listed)
	if len(listed.Tokens) != 1 || listed.Tokens[0].Hash != minted.Hash {
		t.Fatalf("listed tokens = %+v", listed.Tokens)
	}
	// Plaintext is never persisted: no field on the listed token holds it.
	if strings.HasPrefix(listed.Tokens[0].Hint, domain.RunnerTokenPrefix) {
		t.Fatalf("hint leaked plaintext: %q", listed.Tokens[0].Hint)
	}

	// Revoke unknown hash → 404
	bad := do(t, c, http.MethodDelete,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/tokens/deadbeef", "")
	if bad.StatusCode != http.StatusNotFound {
		t.Fatalf("revoke missing status = %d, want 404", bad.StatusCode)
	}
	bad.Body.Close()

	// Revoke happy
	rev := do(t, c, http.MethodDelete,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/tokens/"+minted.Hash, "")
	if rev.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke status = %d, want 204", rev.StatusCode)
	}
	rev.Body.Close()

	// Listing now empty
	final := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tokens", "")
	decode(t, final, &listed)
	if len(listed.Tokens) != 0 {
		t.Fatalf("after revoke tokens = %+v", listed.Tokens)
	}
}

func TestRunnerTokenMintForMissingRunnerReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "*")
	res := do(t, c, http.MethodPost,
		h.srv.URL+"/api/v1/orgs/org-1/runners/missing/tokens",
		testutil.MustJSON(t, map[string]any{}))
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}

func TestRunnerTokenRequiresManagePerm(t *testing.T) {
	h := newHarness(t)
	// runners.read does not grant tokens: they require runners.manage.
	c := h.authedClient(t, "org-1", "runners.read")
	res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/r/tokens", "")
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
}
