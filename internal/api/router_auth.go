package api

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"translator-server/internal/store"
)

const authCookieName = "auth.token"

// authCookieSecure mirrors the deployment topology: TLS directly on the Go
// server or HTTPS terminated at the tunnel/reverse proxy (signalled via
// X-Forwarded-Proto). Set and clear must agree, otherwise the browser keeps a
// Secure session cookie after logout on HTTPS deployments.
func authCookieSecure(e *core.RequestEvent) bool {
	return e.Request.TLS != nil || strings.HasPrefix(e.Request.Header.Get("X-Forwarded-Proto"), "https")
}

func setAuthCookie(e *core.RequestEvent, token string) {
	secure := authCookieSecure(e)
	e.SetCookie(&http.Cookie{
		Name:     authCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   30 * 24 * 60 * 60, // 30 days
	})
}

func clearAuthCookie(e *core.RequestEvent) {
	e.SetCookie(&http.Cookie{
		Name:     authCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   authCookieSecure(e),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// loadAuthFromCookie populates e.Auth from the HttpOnly auth cookie when the
// request has no (or an invalid) Authorization header. PocketBase's built-in
// loadAuthToken middleware only reads the Authorization header, so without
// this the cookie-based token is never picked up and apis.RequireAuth()
// rejects every request once the token is no longer readable by JS.
func loadAuthFromCookie() *hook.Handler[*core.RequestEvent] {
	return &hook.Handler[*core.RequestEvent]{
		Id: "loadAuthFromCookie",
		Func: func(e *core.RequestEvent) error {
			if e.Auth != nil {
				return e.Next()
			}
			cookie, err := e.Request.Cookie(authCookieName)
			if err != nil || cookie.Value == "" {
				return e.Next()
			}
			record, err := e.App.FindAuthRecordByToken(cookie.Value, core.TokenTypeAuth)
			if err == nil && record != nil {
				e.Auth = record
			}
			return e.Next()
		},
	}
}

// Shared auth handler functions. Mounted under /api/v1/auth/*.
func handleAuthRegister(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			Email      string `json:"email"`
			Password   string `json:"password"`
			Name       string `json:"name"`
			SetupToken string `json:"setupToken"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if strings.TrimSpace(body.Email) == "" || strings.TrimSpace(body.Password) == "" {
			return e.BadRequestError("email and password are required", nil)
		}
		if len(body.Password) < 8 {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "password must be at least 8 characters")
		}

		// First user on a fresh install becomes the admin, but only after
		// presenting the setup token: without it, an internet-exposed
		// uninitialized instance could be claimed by the first visitor to
		// find it. Everything after that requires an invitation
		// (handleInvitationAccept creates the invited users itself and never
		// goes through this handler).
		s.bootstrapMu.Lock()
		userCount, err := s.Store.CountUsers()
		if err != nil {
			s.bootstrapMu.Unlock()
			return e.InternalServerError("failed to count users", err)
		}
		if userCount > 0 {
			s.bootstrapMu.Unlock()
			return writeV1Error(e, http.StatusForbidden, "forbidden", "registration requires an invitation")
		}
		if !s.bootstrapSecretMatches(body.SetupToken) {
			s.bootstrapMu.Unlock()
			return writeV1Error(e, http.StatusForbidden, "forbidden", "a valid setup token is required for the first registration")
		}
		result, err := s.Store.CreateUser(body.Email, body.Password, body.Name)
		if err != nil {
			s.bootstrapMu.Unlock()
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "failed to create user")
		}
		promoted, err := s.Store.UpdateUserRole(result.User.ID, store.RoleAdmin)
		if err != nil {
			s.bootstrapMu.Unlock()
			return e.InternalServerError("failed to promote first user", err)
		}
		s.bootstrapMu.Unlock()

		result.User = promoted
		setAuthCookie(e, result.Token)
		slog.Info("first user registered as admin", "userId", result.User.ID)
		// Bootstrap completed: the setup token has no further use, and the
		// generated copy must not linger on disk. Best effort — a leftover
		// file is inert once users exist (the token branch above is
		// unreachable).
		if path := s.setupKeyPath(); path != "" {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				slog.Warn("failed to remove setup key file", "path", path, "error", err)
			}
		}
		// The session token is only delivered via the HttpOnly cookie; it is
		// never echoed in the response body where JS-readable XSS payloads
		// could exfiltrate it.
		return v1Respond(e, http.StatusCreated, map[string]any{"user": result.User}, nil, nil)
	}
}

// bootstrapSecretMatches reports whether the submitted setup token matches
// the configured one, in constant time. An empty configured secret fails
// closed: it can never match an (empty) submission.
func (s *Server) bootstrapSecretMatches(token string) bool {
	secret := ""
	if s.Cfg != nil {
		secret = s.Cfg.BootstrapSecret
	}
	if secret == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
}

// setupKeyPath is where main.go persists a generated setup token; empty when
// no data dir is configured (bare test servers).
func (s *Server) setupKeyPath() string {
	if s.Cfg == nil || s.Cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(s.Cfg.DataDir, "setup.key")
}

// handleAuthSetupStatus tells a fresh install's UI that the first (admin)
// user can still register directly. Public by necessity: it is called before
// any user exists. It leaks nothing beyond "this install has no users".
func handleAuthSetupStatus(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		userCount, err := s.Store.CountUsers()
		if err != nil {
			return e.InternalServerError("failed to count users", err)
		}
		return v1Respond(e, http.StatusOK, map[string]any{"needsSetup": userCount == 0}, nil, nil)
	}
}

func handleAuthLogin(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		// Per-account failure ceiling: the IP limiters cannot see a
		// brute-force that rotates source addresses, so failed logins are
		// also counted against the normalized email itself. Checked before
		// the credential verification so a locked account stops paying the
		// bcrypt cost.
		accountKey := strings.ToLower(strings.TrimSpace(body.Email))
		if s.loginFailures.blocked(accountKey) {
			slog.Warn("login failure limit exceeded", "path", e.Request.URL.Path)
			e.Response.Header().Set("Retry-After", "900")
			return writeV1Error(e, http.StatusTooManyRequests, "rate_limited", "too many failed login attempts, try again later")
		}
		result, err := s.Store.AuthenticateUser(body.Email, body.Password)
		if err != nil {
			if err == store.ErrForbidden {
				return writeV1Error(e, http.StatusForbidden, "account_blocked", "account is blocked")
			}
			s.loginFailures.record(accountKey)
			// Deliberately vague: unknown email and wrong password are
			// indistinguishable so the response cannot be used to
			// enumerate accounts.
			return writeV1Error(e, http.StatusBadRequest, "invalid_credentials", "Email o contraseña incorrectos")
		}
		s.loginFailures.reset(accountKey)
		setAuthCookie(e, result.Token)
		return v1Respond(e, http.StatusOK, map[string]any{"user": result.User}, nil, nil)
	}
}

func handleAuthMe(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		user := store.User{ID: e.Auth.Id, Email: e.Auth.Email(), Name: e.Auth.GetString("name"), Role: store.RoleUser, Theme: defaultTheme(e.Auth.GetString("theme")), CreatedAt: e.Auth.GetString("created"), UpdatedAt: e.Auth.GetString("updated")}
		if e.Auth.GetString("role") == store.RoleAdmin {
			user.Role = store.RoleAdmin
		}
		return v1Respond(e, http.StatusOK, user, nil, nil)
	}
}

func handleAuthRefresh(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		token := bearerToken(e.Request)
		result, err := s.Store.RefreshAuth(token)
		if err != nil {
			if err == store.ErrForbidden {
				return writeV1Error(e, http.StatusForbidden, "account_blocked", "account is blocked")
			}
			return e.UnauthorizedError("invalid token", err)
		}
		setAuthCookie(e, result.Token)
		return v1Respond(e, http.StatusOK, map[string]any{"user": result.User}, nil, nil)
	}
}

// handleAuthChangePassword is deliberately self-service only: the target and
// token key come from authenticated server state, never from the request body.
func handleAuthChangePassword(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		if e.Auth == nil || e.Auth.Collection().Name != store.UsersCollection {
			return e.UnauthorizedError("user authentication required", nil)
		}
		body := struct {
			CurrentPassword    string `json:"currentPassword"`
			NewPassword        string `json:"newPassword"`
			NewPasswordConfirm string `json:"newPasswordConfirm"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "invalid body")
		}
		// A separate namespace prevents a successful login from resetting the
		// password-guessing ceiling; user IDs remain stable across email changes.
		key := "change-password:" + e.Auth.Id
		if s.loginFailures.blocked(key) {
			e.Response.Header().Set("Retry-After", "900")
			return writeV1Error(e, http.StatusTooManyRequests, "rate_limited", "too many failed password change attempts, try again later")
		}
		err := s.Store.ChangePassword(e.Auth.Id, e.Auth.TokenKey(), body.CurrentPassword, body.NewPassword, body.NewPasswordConfirm)
		switch {
		case errors.Is(err, store.ErrInvalidCurrentPassword):
			s.loginFailures.record(key)
			return writeV1Error(e, http.StatusBadRequest, "invalid_credentials", "current password is incorrect")
		case errors.Is(err, store.ErrInvalidInput):
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "provide the current password and a different new password matching its confirmation and password policy")
		case errors.Is(err, store.ErrForbidden):
			return e.UnauthorizedError("session is no longer valid", nil)
		case err != nil:
			return e.InternalServerError("failed to change password", err)
		}
		s.loginFailures.reset(key)
		closePasswordChangeWorkers(e.Auth.Id)
		clearAuthCookie(e)
		return e.NoContent(http.StatusNoContent)
	}
}

// Close existing extension connections too: revoking their stored credential
// prevents reconnects, but would otherwise leave already-open sockets usable.
func closePasswordChangeWorkers(userID string) {
	// The exclusive snapshot waits for registrations that validated before
	// revocation to finish publishing their identity under the read lock.
	// Later registrations validate revoked credentials and cannot authenticate.
	browserWorkersMu.Lock()
	workers := make([]*BrowserWorker, 0, len(browserWorkers))
	for _, worker := range browserWorkers {
		workers = append(workers, worker)
	}
	browserWorkersMu.Unlock()
	// Never wait for a worker's I/O mutex with the global registry locked:
	// a blocked socket must not freeze registration or unrelated dispatch.
	for _, worker := range workers {
		worker.mu.Lock()
		matches := worker.UserID == userID
		worker.mu.Unlock()
		if matches {
			evictWorker(worker)
		}
	}
}

func handleAuthLogout(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		clearAuthCookie(e)
		return e.NoContent(http.StatusNoContent)
	}
}

// handleAuthLogoutAll invalidates every outstanding session token for the
// calling user. PocketBase signs auth JWTs with the record's tokenKey plus
// the collection secret, so rotating the tokenKey (RefreshTokenKey + save)
// kills all previously issued tokens at once — this is the deliberate
// "logout everywhere" action; the plain logout above only clears the
// calling client's cookie.
func handleAuthLogoutAll(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		e.Auth.RefreshTokenKey()
		if err := e.App.Save(e.Auth); err != nil {
			return e.InternalServerError("failed to invalidate sessions", err)
		}
		slog.Info("all sessions invalidated", "userId", e.Auth.Id)
		clearAuthCookie(e)
		return e.NoContent(http.StatusNoContent)
	}
}
