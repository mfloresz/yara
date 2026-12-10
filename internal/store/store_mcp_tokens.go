package store

import (
	"fmt"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

// MCP token scopes. A write token implies read access; there is no other
// granularity in v1.
const (
	McpScopeRead  = "read"
	McpScopeWrite = "write"
)

// mcpTokenTTL bounds how long an MCP personal access token stays valid,
// mirroring workerTokenTTL: a leaked token must not be usable forever.
// Renewal = revoke + create a new one from Settings.
const mcpTokenTTL = 90 * 24 * time.Hour

type McpToken struct {
	ID         string `json:"id"`
	UserID     string `json:"userId"`
	Label      string `json:"label"`
	Scopes     string `json:"scopes"`
	TokenHash  string `json:"-"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
	ExpiresAt  string `json:"expiresAt,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
	Revoked    bool   `json:"revoked"`
}

// HasWrite reports whether the token may call write tools.
func (t *McpToken) HasWrite() bool {
	return t != nil && t.Scopes == McpScopeWrite
}

func normalizeMcpScopes(scopes string) (string, error) {
	switch strings.TrimSpace(scopes) {
	case "", McpScopeRead:
		return McpScopeRead, nil
	case McpScopeWrite:
		return McpScopeWrite, nil
	default:
		return "", fmt.Errorf("%w: invalid MCP token scopes %q", ErrInvalidInput, scopes)
	}
}

func (s *Store) CreateMcpToken(userID, label, scopes string) (*McpToken, string, error) {
	normalized, err := normalizeMcpScopes(scopes)
	if err != nil {
		return nil, "", err
	}
	plaintext, hash, err := generateToken()
	if err != nil {
		return nil, "", err
	}

	collection, err := s.App.FindCollectionByNameOrId(McpTokensCollection)
	if err != nil {
		return nil, "", err
	}

	record := core.NewRecord(collection)
	record.Set("owner", userID)
	record.Set("token_hash", hash)
	record.Set("label", label)
	record.Set("scopes", normalized)
	record.Set("revoked", false)
	record.Set("expires_at", types.NowDateTime().Add(mcpTokenTTL))

	if err := s.App.Save(record); err != nil {
		return nil, "", fmt.Errorf("save MCP token: %w", err)
	}

	token := &McpToken{
		ID:        record.Id,
		UserID:    userID,
		Label:     label,
		Scopes:    normalized,
		TokenHash: hash,
		ExpiresAt: record.GetDateTime("expires_at").String(),
		CreatedAt: record.GetString("created"),
	}

	return token, plaintext, nil
}

func (s *Store) ValidateMcpToken(token string) (*McpToken, error) {
	hash := hashToken(token)

	records, err := s.App.FindRecordsByFilter(
		McpTokensCollection,
		"token_hash = {:hash} && revoked = false",
		"",
		1, 0,
		dbx.Params{"hash": hash},
	)
	if err != nil || len(records) == 0 {
		return nil, fmt.Errorf("invalid or revoked token")
	}

	record := records[0]
	ownerID := record.GetString("owner")

	// Fail closed on tokens that predate the TTL (no expires_at), same as
	// worker tokens.
	expiresAt := record.GetDateTime("expires_at")
	if expiresAt.IsZero() || expiresAt.Before(types.NowDateTime()) {
		return nil, fmt.Errorf("invalid or revoked token")
	}

	if owner, err := s.App.FindRecordById(UsersCollection, ownerID); err != nil || owner.GetBool("blocked") {
		return nil, fmt.Errorf("invalid or revoked token")
	}

	// A password change may revoke this token after the read above. Persist
	// only the timestamp, never the stale revoked=false or other token fields.
	record.IgnoreUnchangedFields(true)
	record.Set("last_used_at", time.Now().Format(time.RFC3339))
	if err := s.App.Save(record); err != nil {
		return nil, fmt.Errorf("update last used: %w", err)
	}

	return &McpToken{
		ID:         record.Id,
		UserID:     ownerID,
		Label:      record.GetString("label"),
		Scopes:     record.GetString("scopes"),
		TokenHash:  hash,
		LastUsedAt: record.GetString("last_used_at"),
		ExpiresAt:  expiresAt.String(),
		CreatedAt:  record.GetString("created"),
	}, nil
}

func (s *Store) ListMcpTokens(userID string) ([]McpToken, error) {
	records, err := s.App.FindRecordsByFilter(
		McpTokensCollection,
		"owner = {:owner}",
		"-created",
		100, 0,
		dbx.Params{"owner": userID},
	)
	if err != nil {
		return nil, err
	}

	tokens := make([]McpToken, 0, len(records))
	for _, record := range records {
		tokens = append(tokens, McpToken{
			ID:         record.Id,
			UserID:     record.GetString("owner"),
			Label:      record.GetString("label"),
			Scopes:     record.GetString("scopes"),
			LastUsedAt: record.GetString("last_used_at"),
			ExpiresAt:  record.GetDateTime("expires_at").String(),
			CreatedAt:  record.GetString("created"),
			Revoked:    record.GetBool("revoked"),
		})
	}
	return tokens, nil
}

func (s *Store) RevokeMcpToken(userID, tokenID string) error {
	records, err := s.App.FindRecordsByFilter(
		McpTokensCollection,
		"id = {:id}",
		"",
		1, 0,
		dbx.Params{"id": tokenID},
	)
	if err != nil || len(records) == 0 {
		return ErrNotFound
	}

	record := records[0]
	if record.GetString("owner") != userID {
		return ErrForbidden
	}

	record.Set("revoked", true)
	if err := s.App.Save(record); err != nil {
		return fmt.Errorf("revoke MCP token: %w", err)
	}
	return nil
}

func (s *Store) DeleteMcpToken(userID, tokenID string) error {
	records, err := s.App.FindRecordsByFilter(
		McpTokensCollection,
		"id = {:id}",
		"",
		1, 0,
		dbx.Params{"id": tokenID},
	)
	if err != nil || len(records) == 0 {
		return ErrNotFound
	}

	record := records[0]
	if record.GetString("owner") != userID {
		return ErrForbidden
	}
	if err := s.App.Delete(record); err != nil {
		return fmt.Errorf("delete MCP token: %w", err)
	}
	return nil
}

// revokeAllMcpTokens revokes every active MCP token of a user. Called on
// password reset and on block, mirroring revokeAllWorkerTokens; the
// self-service password change revokes inside its own transaction instead.
func (s *Store) revokeAllMcpTokens(userID string) error {
	records, err := s.App.FindRecordsByFilter(McpTokensCollection, "owner = {:owner} && revoked = false", "", 500, 0, dbx.Params{"owner": userID})
	if err != nil {
		return err
	}
	for _, record := range records {
		record.Set("revoked", true)
		if err := s.App.Save(record); err != nil {
			return err
		}
	}
	return nil
}
