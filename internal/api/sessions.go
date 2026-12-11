package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/store"
)

// sudoWindow is how long a re-authentication unlocks sensitive actions.
const sudoWindow = 10 * time.Minute

// touchEvery throttles last-seen writes.
const touchEvery = time.Minute

func sessionFrom(ctx context.Context) *store.Session {
	ss, _ := ctx.Value(ctxSession).(*store.Session)
	return ss
}

func (s *Server) idleLimit() time.Duration {
	n, err := strconv.Atoi(s.settings.Get("session_idle_minutes"))
	if err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Minute
}

// needs2FA reports whether the "require 2FA" policy applies to a user who has not set it up.
func (s *Server) needs2FA(u *store.User) bool {
	if u.TOTPEnabled {
		return false
	}
	switch s.settings.Get("require_2fa") {
	case "all":
		return true
	case "admins":
		return auth.AllSites(u.Role)
	}
	return false
}

// setupPaths stay reachable while a user must still turn on 2FA.
var setupPaths = map[string]bool{
	"/api/auth/me": true, "/api/auth/2fa/setup": true, "/api/auth/2fa/enable": true,
	"/api/auth/password": true, "/api/changelog": true, "/api/auth/reauth": true,
}

// sudoActive reports whether the session re-authenticated recently.
func sudoActive(ss *store.Session) bool {
	return ss != nil && time.Since(time.Unix(ss.ReauthAt, 0)) < sudoWindow
}

// requireSudo guards a sensitive action: without a recent re-authentication it answers 403 + reauth.
func (s *Server) requireSudo(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sudoActive(sessionFrom(r.Context())) {
			writeJSON(w, 403, map[string]any{"error": "confirm your identity to continue", "reauth": true})
			return
		}
		next(w, r)
	}
}

// checkSecondFactor accepts a TOTP code or an unused recovery code (consumed and audited).
func (s *Server) checkSecondFactor(r *http.Request, u *store.User, code string) bool {
	code = strings.TrimSpace(code)
	if auth.IsRecoveryCode(code) {
		ok, err := s.store.UseRecoveryCode(r.Context(), u.ID, auth.HashRecoveryCode(code))
		if err != nil || !ok {
			return false
		}
		s.store.Audit(context.WithoutCancel(r.Context()), &u.ID, u.Username, "auth.recovery_code_used", "", s.clientIP(r))
		return true
	}
	secret, err := s.sealer.Open(u.TOTPSecret)
	if err != nil || u.TOTPSecret == "" {
		return false
	}
	step, ok := auth.VerifyTOTPStep(secret, code)
	return ok && s.useTOTPStep(u.ID, step)
}

// verifyIdentity checks the password (and the second factor when 2FA is on), rate limited per user.
func (s *Server) verifyIdentity(w http.ResponseWriter, r *http.Request, password, code string) bool {
	u := userFrom(r.Context())
	key := "id:" + u.ID
	if ok, wait := s.reauthUser.Allowed(key); !ok {
		writeErr(w, 429, "too many attempts, try again in "+wait.Round(time.Second).String())
		return false
	}
	if len(password) > 128 || !auth.VerifyPassword(password, u.PasswordHash) {
		s.reauthUser.Fail(key)
		s.audit(r, "auth.reauth_failed", "")
		writeErr(w, 422, "password is wrong")
		return false
	}
	if u.TOTPEnabled && !s.checkSecondFactor(r, u, code) {
		s.reauthUser.Fail(key)
		s.audit(r, "auth.reauth_failed", "")
		writeErr(w, 422, "invalid two-factor code")
		return false
	}
	s.reauthUser.Reset(key)
	return true
}

// reauth confirms the user's identity and unlocks sensitive actions for sudoWindow.
func (s *Server) reauth(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !readJSON(w, r, &in) || !s.verifyIdentity(w, r, in.Password, in.Code) {
		return
	}
	hash, _ := r.Context().Value(ctxSessionHash).(string)
	if err := s.store.SetSessionReauth(r.Context(), hash); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "auth.reauth", "")
	writeJSON(w, 200, map[string]any{"ok": true, "expires_in": int(sudoWindow.Seconds())})
}

func (s *Server) reauthStatus(w http.ResponseWriter, r *http.Request) {
	ss := sessionFrom(r.Context())
	left := 0
	if sudoActive(ss) {
		left = int((sudoWindow - time.Since(time.Unix(ss.ReauthAt, 0))).Seconds())
	}
	writeJSON(w, 200, map[string]any{"active": left > 0, "expires_in": left, "totp": userFrom(r.Context()).TOTPEnabled})
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	list, err := s.store.ListUserSessions(r.Context(), u.ID)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	cur, _ := r.Context().Value(ctxSessionHash).(string)
	for _, ss := range list {
		ss.Current = ss.Hash == cur
	}
	writeJSON(w, 200, list)
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	id := r.PathValue("id")
	if len(id) > 64 {
		writeErr(w, 404, "session not found")
		return
	}
	ss, err := s.store.UserSessionByID(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, 404, "session not found")
		return
	}
	if err := s.store.DeleteSession(r.Context(), ss.Hash); err != nil {
		internalErr(w, r, err)
		return
	}
	s.hub.DisconnectSession(ss.Hash)
	s.audit(r, "auth.session_revoked", ss.IP)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) revokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	cur, _ := r.Context().Value(ctxSessionHash).(string)
	if err := s.store.DeleteUserSessions(r.Context(), u.ID, cur); err != nil {
		internalErr(w, r, err)
		return
	}
	s.hub.DisconnectSessions(u.ID, cur)
	s.audit(r, "auth.sessions_revoked", "")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// newRecoveryCodes replaces a user's recovery codes (needs password + 2FA).
func (s *Server) newRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	u := userFrom(r.Context())
	if !u.TOTPEnabled {
		writeErr(w, 409, "turn on two-factor authentication first")
		return
	}
	if !s.verifyIdentity(w, r, in.Password, in.Code) {
		return
	}
	codes, hashes := auth.NewRecoveryCodes()
	if err := s.store.SetRecoveryCodes(r.Context(), u.ID, hashes); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "auth.recovery_codes_created", "")
	writeJSON(w, 200, map[string]any{"recovery_codes": codes})
}
