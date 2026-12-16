package api

import (
	"errors"
	"net/http"
	"net/mail"
	"regexp"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/store"
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{2,31}$`)

func validEmail(e string) bool {
	if e == "" {
		return true
	}
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254
}

// canManage enforces the hierarchy: only owners may create or touch owners/admins.
func canManage(actor *store.User, targetRole string) bool {
	if actor.Role == auth.RoleOwner {
		return true
	}
	return targetRole == auth.RoleDeveloper || targetRole == auth.RoleViewer
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	writeJSON(w, 200, users)
}

type userInput struct {
	Username string   `json:"username"`
	Email    string   `json:"email"`
	Password string   `json:"password"`
	Role     string   `json:"role"`
	Disabled bool     `json:"disabled"`
	SiteIDs  []string `json:"site_ids"`
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in userInput
	if !readJSON(w, r, &in) {
		return
	}
	actor := userFrom(r.Context())
	switch {
	case !usernameRe.MatchString(in.Username):
		writeErr(w, 422, "username must be 3-32 characters: letters, digits, . _ -")
		return
	case !validEmail(in.Email):
		writeErr(w, 422, "invalid email")
		return
	case !auth.ValidRole(in.Role):
		writeErr(w, 422, "invalid role")
		return
	case !canManage(actor, in.Role):
		writeErr(w, 403, "only an owner can create owners or admins")
		return
	}
	if err := auth.ValidatePassword(in.Password); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	u := &store.User{Username: in.Username, Email: in.Email, PasswordHash: hash, Role: in.Role}
	if err := s.store.CreateUser(r.Context(), u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, 409, "username already taken")
			return
		}
		internalErr(w, r, err)
		return
	}
	if err := s.store.SetUserSites(r.Context(), u.ID, in.SiteIDs); err != nil {
		internalErr(w, r, err)
		return
	}
	s.audit(r, "user.created", u.Username+" ("+u.Role+")")
	writeJSON(w, 201, u)
}

func (s *Server) loadTarget(w http.ResponseWriter, r *http.Request) (*store.User, bool) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "user not found")
		return nil, false
	}
	u, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		if isNotFound(err) {
			writeErr(w, 404, "user not found")
		} else {
			internalErr(w, r, err)
		}
		return nil, false
	}
	if !canManage(userFrom(r.Context()), u.Role) {
		writeErr(w, 403, "only an owner can manage owners or admins")
		return nil, false
	}
	return u, true
}

func (s *Server) ownerCount(r *http.Request) (int, error) {
	users, err := s.store.ListUsers(r.Context())
	n := 0
	for _, u := range users {
		if u.Role == auth.RoleOwner && !u.Disabled {
			n++
		}
	}
	return n, err
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	var in userInput
	if !readJSON(w, r, &in) {
		return
	}
	s.ownersMu.Lock() // two owners demoting each other must not leave none
	defer s.ownersMu.Unlock()
	target, ok := s.loadTarget(w, r)
	if !ok {
		return
	}
	actor := userFrom(r.Context())
	if !validEmail(in.Email) || !auth.ValidRole(in.Role) {
		writeErr(w, 422, "invalid email or role")
		return
	}
	if !canManage(actor, in.Role) {
		writeErr(w, 403, "only an owner can grant owner or admin")
		return
	}
	if target.ID == actor.ID && (in.Role != target.Role || in.Disabled) {
		writeErr(w, 422, "you cannot change your own role or disable yourself")
		return
	}
	if target.Role == auth.RoleOwner && !target.Disabled && (in.Role != auth.RoleOwner || in.Disabled) {
		if n, err := s.ownerCount(r); err != nil || n <= 1 {
			writeErr(w, 422, "at least one active owner is required")
			return
		}
	}
	target.Email, target.Role, target.Disabled = in.Email, in.Role, in.Disabled
	if err := s.store.UpdateUser(r.Context(), target); err != nil {
		internalErr(w, r, err)
		return
	}
	if err := s.store.SetUserSites(r.Context(), target.ID, in.SiteIDs); err != nil {
		internalErr(w, r, err)
		return
	}
	if target.Disabled {
		_ = s.store.DeleteUserSessions(r.Context(), target.ID, "")
	}
	s.hub.DisconnectUser(target.ID) // re-evaluate realtime access
	s.audit(r, "user.updated", target.Username+" ("+target.Role+")")
	writeJSON(w, 200, target)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	s.ownersMu.Lock() // two owners demoting each other must not leave none
	defer s.ownersMu.Unlock()
	target, ok := s.loadTarget(w, r)
	if !ok {
		return
	}
	if target.ID == userFrom(r.Context()).ID {
		writeErr(w, 422, "you cannot delete yourself")
		return
	}
	if target.Role == auth.RoleOwner && !target.Disabled {
		if n, err := s.ownerCount(r); err != nil || n <= 1 {
			writeErr(w, 422, "at least one active owner is required")
			return
		}
	}
	if err := s.store.DeleteUser(r.Context(), target.ID); err != nil {
		internalErr(w, r, err)
		return
	}
	s.hub.DisconnectUser(target.ID)
	s.audit(r, "user.deleted", target.Username)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) resetUserPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	target, ok := s.loadTarget(w, r)
	if !ok {
		return
	}
	if err := auth.ValidatePassword(in.Password); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	if err := s.store.SetPassword(r.Context(), target.ID, hash); err != nil {
		internalErr(w, r, err)
		return
	}
	_ = s.store.DeleteUserSessions(r.Context(), target.ID, "")
	s.hub.DisconnectUser(target.ID)
	s.audit(r, "user.password_reset", target.Username)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
