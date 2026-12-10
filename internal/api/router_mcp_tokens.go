package api

import (
	"errors"
	"net/http"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbrouter "ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"translator-server/internal/store"
)

// registerV1McpTokenRoutes mounts the CRUD surface for MCP personal access
// tokens under /api/v1/mcp-tokens. The plaintext token is returned exactly
// once, in the create response; every other response goes through
// mcpTokenRecord, which never carries the hash or the secret.
func registerV1McpTokenRoutes(api *pbrouter.RouterGroup[*core.RequestEvent], s *Server) {
	api.POST("/mcp-tokens", func(e *core.RequestEvent) error {
		body := struct {
			Label  string `json:"label"`
			Scopes string `json:"scopes"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "invalid body")
		}
		label := strings.TrimSpace(body.Label)
		if len(label) > 250 {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "label must be at most 250 characters")
		}
		token, plaintext, err := s.Store.CreateMcpToken(e.Auth.Id, label, body.Scopes)
		if err != nil {
			if errors.Is(err, store.ErrInvalidInput) {
				return writeV1Error(e, http.StatusBadRequest, "validation_failed", "scopes must be \"read\" or \"write\"")
			}
			return e.InternalServerError("failed to create MCP token", err)
		}
		record := mcpTokenRecord(*token)
		record["token"] = plaintext
		e.Response.Header().Set("Location", "/api/v1/mcp-tokens/"+token.ID)
		return v1Respond(e, http.StatusCreated, record, nil, nil)
	})

	api.GET("/mcp-tokens", func(e *core.RequestEvent) error {
		tokens, err := s.Store.ListMcpTokens(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list MCP tokens", err)
		}
		out := make([]map[string]any, 0, len(tokens))
		for _, token := range tokens {
			out = append(out, mcpTokenRecord(token))
		}
		page, perPage, _, _ := parsePagination(e.Request.URL.Query())
		return v1RespondList(e, http.StatusOK, out, page, perPage, len(out), false, e.Request.URL.Path)
	})

	// DELETE revokes (soft): the row stays as an audit trail with
	// revoked=true and stops validating immediately.
	api.DELETE("/mcp-tokens/{id}", func(e *core.RequestEvent) error {
		if err := s.Store.RevokeMcpToken(e.Auth.Id, e.Request.PathValue("id")); err != nil {
			return notFoundOrForbidden(e, err)
		}
		return e.NoContent(http.StatusNoContent)
	})
}
