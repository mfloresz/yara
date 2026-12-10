package store

import (
	"path/filepath"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"translator-server/internal/secure"
)

func TestMcpTokenLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	app := pocketbase.NewWithConfig(pocketbase.Config{DefaultDataDir: dataDir})
	if err := app.Bootstrap(); err != nil {
		t.Fatalf("bootstrap pocketbase: %v", err)
	}
	t.Cleanup(func() { app.ResetBootstrapState() })

	encryptor, err := secure.NewEncryptorFromConfig("", filepath.Join(dataDir, "app.key"))
	if err != nil {
		t.Fatalf("create encryptor: %v", err)
	}

	st := New(app, encryptor)
	if err := st.EnsureSchema(); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	created, err := st.CreateUser("mcp-owner@example.com", "secret123", "Owner")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	other, err := st.CreateUser("mcp-other@example.com", "secret123", "Other")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	// Default scope is read; write is explicit.
	token, plaintext, err := st.CreateMcpToken(created.User.ID, "laptop", "")
	if err != nil {
		t.Fatalf("create MCP token: %v", err)
	}
	if token.Scopes != McpScopeRead {
		t.Fatalf("default scopes = %q, want %q", token.Scopes, McpScopeRead)
	}
	if token.ExpiresAt == "" {
		t.Fatal("expected expiresAt to be set on a freshly created MCP token")
	}
	if _, _, err := st.CreateMcpToken(created.User.ID, "bad", "admin"); err == nil {
		t.Fatal("invalid scopes should be rejected")
	}

	writeToken, writePlaintext, err := st.CreateMcpToken(created.User.ID, "agent", McpScopeWrite)
	if err != nil {
		t.Fatalf("create write MCP token: %v", err)
	}
	if !writeToken.HasWrite() {
		t.Fatal("write token should report HasWrite")
	}

	// A fresh token validates and reports its scopes.
	validated, err := st.ValidateMcpToken(plaintext)
	if err != nil {
		t.Fatalf("fresh token should validate: %v", err)
	}
	if validated.Scopes != McpScopeRead || validated.HasWrite() {
		t.Fatalf("validated scopes = %q, want read-only", validated.Scopes)
	}
	if validated.LastUsedAt == "" {
		// last_used_at is persisted on the record; the returned struct is
		// built from the pre-save record, so only require the record update.
		record, err := app.FindFirstRecordByFilter(McpTokensCollection, "token_hash = {:hash}", dbx.Params{"hash": token.TokenHash})
		if err != nil {
			t.Fatalf("find token record: %v", err)
		}
		if record.GetString("last_used_at") == "" {
			t.Fatal("expected last_used_at to be recorded on validate")
		}
	}

	// Revoking another user's token is forbidden; revoking own works.
	if err := st.RevokeMcpToken(other.User.ID, writeToken.ID); err != ErrForbidden {
		t.Fatalf("revoke foreign token: got %v, want ErrForbidden", err)
	}
	if err := st.RevokeMcpToken(created.User.ID, writeToken.ID); err != nil {
		t.Fatalf("revoke own token: %v", err)
	}
	if _, err := st.ValidateMcpToken(writePlaintext); err == nil {
		t.Fatal("revoked token should not validate")
	}

	// An expired token is rejected with the generic failure.
	record, err := app.FindFirstRecordByFilter(McpTokensCollection, "token_hash = {:hash}", dbx.Params{"hash": token.TokenHash})
	if err != nil {
		t.Fatalf("find token record: %v", err)
	}
	record.Set("expires_at", types.NowDateTime().Add(-time.Hour))
	if err := app.Save(record); err != nil {
		t.Fatalf("expire token: %v", err)
	}
	if _, err := st.ValidateMcpToken(plaintext); err == nil {
		t.Fatal("expired token should not validate")
	}

	// Tokens predating the TTL (empty expires_at) fail closed.
	record.Set("expires_at", "")
	if err := app.Save(record); err != nil {
		t.Fatalf("clear expiry: %v", err)
	}
	if _, err := st.ValidateMcpToken(plaintext); err == nil {
		t.Fatal("legacy token without expiry should not validate")
	}
}

func TestMcpTokenBlockedOwnerRejected(t *testing.T) {
	dataDir := t.TempDir()
	app := pocketbase.NewWithConfig(pocketbase.Config{DefaultDataDir: dataDir})
	if err := app.Bootstrap(); err != nil {
		t.Fatalf("bootstrap pocketbase: %v", err)
	}
	t.Cleanup(func() { app.ResetBootstrapState() })

	encryptor, err := secure.NewEncryptorFromConfig("", filepath.Join(dataDir, "app.key"))
	if err != nil {
		t.Fatalf("create encryptor: %v", err)
	}

	st := New(app, encryptor)
	if err := st.EnsureSchema(); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	created, err := st.CreateUser("mcp-blocked@example.com", "secret123", "Blocked")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	_, plaintext, err := st.CreateMcpToken(created.User.ID, "agent", McpScopeRead)
	if err != nil {
		t.Fatalf("create MCP token: %v", err)
	}

	record, err := app.FindRecordById(UsersCollection, created.User.ID)
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	record.Set("blocked", true)
	if err := app.Save(record); err != nil {
		t.Fatalf("block user: %v", err)
	}
	if _, err := st.ValidateMcpToken(plaintext); err == nil {
		t.Fatal("token of a blocked user should not validate")
	}
}
