package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pocketbase/pocketbase/core"
	pbrouter "github.com/pocketbase/pocketbase/tools/router"
)

type mcpTokenAuth struct {
	UserID  string
	TokenID string
	Scopes  string
}

type mcpAuthContextKey struct{}

// registerMcpRoutes mounts the MCP Streamable HTTP endpoint at /mcp. It is
// deliberately outside /api/v1: the protocol is JSON-RPC, not REST, and its
// credential is the MCP personal access token, never the session cookie.
func registerMcpRoutes(router *pbrouter.Router[*core.RequestEvent], s *Server) {
	handler := s.mcpHTTPHandler()
	delegate := func(e *core.RequestEvent) error {
		handler.ServeHTTP(e.Response, e.Request)
		return nil
	}
	router.GET("/mcp", delegate)
	router.POST("/mcp", delegate)
	router.DELETE("/mcp", delegate)
}

// mcpHTTPHandler builds the stateless Streamable HTTP handler: bearer-token
// auth first, then a per-request MCP server for the token's owner/scopes.
func (s *Server) mcpHTTPHandler() http.Handler {
	sdkHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		auth, _ := r.Context().Value(mcpAuthContextKey{}).(*mcpTokenAuth)
		if auth == nil {
			return nil
		}
		return s.buildMcpServer(auth.UserID, auth.TokenID, auth.Scopes)
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// Behind cloudflared the TCP peer is loopback while Host is the
		// public origin, which the SDK's localhost protection would reject.
		// Every request still requires a valid bearer token, which a
		// DNS-rebinding page cannot supply.
		DisableLocalhostProtection: true,
		CrossOriginProtection:      http.NewCrossOriginProtection(),
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerTokenFromRequest(r)
		if token == "" {
			writeMcpProblem(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
			return
		}
		validated, err := s.Store.ValidateMcpToken(token)
		if err != nil {
			slog.Warn("mcp auth failed", "path", r.URL.Path, "error", err)
			writeMcpProblem(w, http.StatusUnauthorized, "unauthorized", "invalid or revoked token")
			return
		}
		if !s.mcpLimiter.allow(validated.UserID) {
			w.Header().Set("Retry-After", "60")
			writeMcpProblem(w, http.StatusTooManyRequests, "rate_limited", "too many MCP requests, try again later")
			return
		}
		auth := &mcpTokenAuth{UserID: validated.UserID, TokenID: validated.ID, Scopes: validated.Scopes}
		ctx := context.WithValue(r.Context(), mcpAuthContextKey{}, auth)
		sdkHandler.ServeHTTP(w, r.WithContext(ctx))
	})
}

func bearerTokenFromRequest(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

func writeMcpProblem(w http.ResponseWriter, status int, code, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}
