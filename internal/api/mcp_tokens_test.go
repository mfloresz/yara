package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestMcpTokenCRUD(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp@example.com", "secret123", "Alice")
	bob := registerUser(t, env, "bob-mcp@example.com", "secret123", "Bob")

	// Create: 201 + Location + plaintext exactly once.
	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/mcp-tokens", alice.Token, map[string]any{
		"label": "laptop", "scopes": "write",
	})
	assertStatus(t, resp, http.StatusCreated)
	if loc := resp.Header().Get("Location"); !strings.HasPrefix(loc, "/api/v1/mcp-tokens/") {
		t.Fatalf("Location = %q, want /api/v1/mcp-tokens/{id}", loc)
	}
	var created struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Scopes string `json:"scopes"`
		Token  string `json:"token"`
	}
	decodeData(t, resp, &created)
	if created.Token == "" {
		t.Fatal("create response must carry the plaintext token once")
	}
	if created.Scopes != "write" {
		t.Fatalf("scopes = %q, want write", created.Scopes)
	}

	// The created plaintext is a working credential at the store layer.
	if _, err := env.store.ValidateMcpToken(created.Token); err != nil {
		t.Fatalf("created token should validate: %v", err)
	}

	// List: no plaintext, no hash anywhere in the payload.
	resp = doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/mcp-tokens", alice.Token, nil)
	assertStatus(t, resp, http.StatusOK)
	body := resp.Body.String()
	if strings.Contains(body, created.Token) {
		t.Fatal("list response must never contain the plaintext token")
	}
	if strings.Contains(body, "tokenHash") || strings.Contains(body, "token_hash") {
		t.Fatal("list response must never contain the token hash")
	}
	var listed []struct {
		ID string `json:"id"`
	}
	decodeData(t, resp, &listed)
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("listed = %+v, want the created token", listed)
	}

	// Invalid scope is a validation failure.
	resp = doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/mcp-tokens", alice.Token, map[string]any{
		"label": "bad", "scopes": "admin",
	})
	assertStatus(t, resp, http.StatusBadRequest)

	// Another user cannot revoke Alice's token.
	resp = doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/mcp-tokens/"+created.ID, bob.Token, nil)
	if resp.Code != http.StatusForbidden && resp.Code != http.StatusNotFound {
		t.Fatalf("foreign revoke: got %d, want 403 or 404: %s", resp.Code, resp.Body.String())
	}

	// Unauthenticated create is rejected.
	resp = doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/mcp-tokens", "", map[string]any{"label": "x"})
	assertStatus(t, resp, http.StatusUnauthorized)

	// Owner revoke: 204 and the token stops validating.
	resp = doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/mcp-tokens/"+created.ID, alice.Token, nil)
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := env.store.ValidateMcpToken(created.Token); err == nil {
		t.Fatal("revoked token should not validate")
	}
}
