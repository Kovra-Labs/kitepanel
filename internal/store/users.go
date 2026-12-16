package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

type User struct {
	ID           string   `json:"id"`
	Username     string   `json:"username"`
	Email        string   `json:"email"`
	PasswordHash string   `json:"-"`
	Role         string   `json:"role"`
	TOTPSecret   string   `json:"-"`
	TOTPEnabled  bool     `json:"totp_enabled"`
	Theme        string   `json:"theme"`
	Disabled     bool     `json:"disabled"`
	ReauthOnce   bool     `json:"reauth_once"` // confirm the password once per sign-in, not every 15 minutes
	CreatedAt    int64    `json:"created_at"`
	LastLoginAt  *int64   `json:"last_login_at"`
	SiteIDs      []string `json:"site_ids"`
}

const userCols = `id, username, email, password_hash, role, totp_secret, totp_enabled, theme, disabled, created_at, last_login_at, reauth_once`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	var last sql.NullInt64
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.TOTPSecret, &u.TOTPEnabled, &u.Theme, &u.Disabled, &u.CreatedAt, &last, &u.ReauthOnce)
	if err != nil {
		return nil, notFound(err)
	}
	if last.Valid {
		u.LastLoginAt = &last.Int64
	}
	return u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=?`, id))
}

func (s *Store) UserByName(ctx context.Context, name string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username=?`, name))
}

func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	byID := map[string]*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		u.SiteIDs = []string{}
		out = append(out, u)
		byID[u.ID] = u
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// One query for all assignments avoids N+1.
	ar, err := s.DB.QueryContext(ctx, `SELECT user_id, site_id FROM user_sites ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer ar.Close()
	for ar.Next() {
		var uid, sid string
		if err := ar.Scan(&uid, &sid); err != nil {
			return nil, err
		}
		if u := byID[uid]; u != nil {
			u.SiteIDs = append(u.SiteIDs, sid)
		}
	}
	return out, ar.Err()
}

func (s *Store) CreateUser(ctx context.Context, u *User) error {
	u.ID = NewID()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO users(id, username, email, password_hash, role, created_at) VALUES(?,?,?,?,?,?)`,
		u.ID, u.Username, u.Email, u.PasswordHash, u.Role, now())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrConflict
		}
		return err
	}
	u.CreatedAt = now()
	if u.Theme == "" {
		u.Theme = "system"
	}
	return nil
}

func (s *Store) UpdateUser(ctx context.Context, u *User) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET email=?, role=?, disabled=?, theme=? WHERE id=?`,
		u.Email, u.Role, u.Disabled, u.Theme, u.ID)
	return err
}

// UpdateProfile changes only what users may edit themselves: role and status may have been
// changed by an admin since the caller read the user.
func (s *Store) UpdateProfile(ctx context.Context, id, email, theme string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET email=?, theme=? WHERE id=?`, email, theme, id)
	return err
}

func (s *Store) SetPassword(ctx context.Context, id string, hash string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash=? WHERE id=?`, hash, id)
	return err
}

// SetTOTP stores the 2FA seed; turning 2FA off also drops the recovery codes.
func (s *Store) SetTOTP(ctx context.Context, id string, sealed string, enabled bool) error {
	q := `UPDATE users SET totp_secret=?, totp_enabled=? WHERE id=?`
	if !enabled {
		q = `UPDATE users SET totp_secret=?, totp_enabled=?, recovery_codes='[]' WHERE id=?`
	}
	_, err := s.DB.ExecContext(ctx, q, sealed, enabled, id)
	return err
}

func (s *Store) TouchLogin(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET last_login_at=? WHERE id=?`, now(), id)
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, id)
	return err
}

// SetUserSites replaces the website assignments of a user.
func (s *Store) SetUserSites(ctx context.Context, userID string, siteIDs []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_sites WHERE user_id=?`, userID); err != nil {
		return err
	}
	for _, sid := range siteIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_sites(user_id, site_id) SELECT ?, id FROM sites WHERE id=?`, userID, sid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UserSiteIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT site_id FROM user_sites WHERE user_id=?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Sessions

type Session struct {
	ID          string `json:"id"`
	UserID      string `json:"-"`
	CSRF        string `json:"-"`
	MFAPending  bool   `json:"-"`
	MFAAttempts int    `json:"-"`
	IP          string `json:"ip"`
	UserAgent   string `json:"user_agent"`
	CreatedAt   int64  `json:"created_at"`
	LastSeenAt  int64  `json:"last_seen_at"`
	ReauthAt    int64  `json:"-"`
	ExpiresAt   int64  `json:"expires_at"`
	Current     bool   `json:"current"`
	Hash        string `json:"-"`
}

const sessionCols = `token_hash, id, user_id, csrf, mfa_pending, mfa_attempts, ip, user_agent, created_at, last_seen_at, reauth_at, expires_at`

func scanSession(row interface{ Scan(...any) error }) (*Session, error) {
	ss := &Session{}
	err := row.Scan(&ss.Hash, &ss.ID, &ss.UserID, &ss.CSRF, &ss.MFAPending, &ss.MFAAttempts, &ss.IP, &ss.UserAgent, &ss.CreatedAt, &ss.LastSeenAt, &ss.ReauthAt, &ss.ExpiresAt)
	if err != nil {
		return nil, notFound(err)
	}
	return ss, nil
}

func (s *Store) CreateSession(ctx context.Context, tokenHash string, ss Session, ip, ua string) error {
	t := now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash, id, user_id, csrf, mfa_pending, ip, user_agent, created_at, last_seen_at, reauth_at, expires_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		tokenHash, NewID(), ss.UserID, ss.CSRF, ss.MFAPending, ip, ua, t, t, ss.ReauthAt, ss.ExpiresAt)
	return err
}

func (s *Store) SessionByHash(ctx context.Context, tokenHash string) (*Session, error) {
	return scanSession(s.DB.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE token_hash=? AND expires_at>?`, tokenHash, now()))
}

// ListUserSessions returns a user's signed-in sessions, newest activity first.
func (s *Store) ListUserSessions(ctx context.Context, userID string) ([]*Session, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE user_id=? AND mfa_pending=0 AND expires_at>? ORDER BY last_seen_at DESC`, userID, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Session{}
	for rows.Next() {
		ss, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ss)
	}
	return out, rows.Err()
}

// UserSessionByID finds one of a user's sessions by its public id.
func (s *Store) UserSessionByID(ctx context.Context, userID, id string) (*Session, error) {
	return scanSession(s.DB.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE user_id=? AND id=? AND id<>''`, userID, id))
}

// TouchSession records activity (callers throttle it).
func (s *Store) TouchSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen_at=? WHERE token_hash=?`, now(), tokenHash)
	return err
}

func (s *Store) SetUserReauthOnce(ctx context.Context, userID string, once bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET reauth_once=? WHERE id=?`, once, userID)
	return err
}

// SetSessionReauth marks the moment the user last confirmed their identity.
func (s *Store) SetSessionReauth(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET reauth_at=? WHERE token_hash=?`, now(), tokenHash)
	return err
}

// AddMFAAttempt counts a 2FA attempt and returns the new count.
func (s *Store) AddMFAAttempt(ctx context.Context, tokenHash string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `UPDATE sessions SET mfa_attempts=mfa_attempts+1 WHERE token_hash=? RETURNING mfa_attempts`, tokenHash).Scan(&n)
	return n, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// DeleteUserSessions logs a user out everywhere, optionally keeping one session.
func (s *Store) DeleteUserSessions(ctx context.Context, userID string, keepHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=? AND token_hash<>?`, userID, keepHash)
	return err
}

func (s *Store) PurgeExpiredSessions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at<=?`, now())
	return err
}

// PurgeIdleSessions removes sessions without activity for longer than idle seconds.
func (s *Store) PurgeIdleSessions(ctx context.Context, idle int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE mfa_pending=0 AND last_seen_at<?`, now()-idle)
	return err
}

// Recovery codes (2FA): stored as a JSON array of SHA-256 hashes.

func (s *Store) SetRecoveryCodes(ctx context.Context, userID string, hashes []string) error {
	if hashes == nil {
		hashes = []string{}
	}
	b, _ := json.Marshal(hashes)
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET recovery_codes=? WHERE id=?`, string(b), userID)
	return err
}

func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(json_array_length(recovery_codes),0) FROM users WHERE id=?`, userID).Scan(&n)
	return n, notFound(err)
}

// UseRecoveryCode removes a matching code hash atomically; false when it is not one of the user's codes.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET recovery_codes=(
		SELECT COALESCE(json_group_array(e.value), '[]') FROM json_each(users.recovery_codes) e WHERE e.value<>?)
		WHERE id=? AND EXISTS (SELECT 1 FROM json_each(users.recovery_codes) e WHERE e.value=?)`, hash, userID, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}
