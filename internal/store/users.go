package store

import (
	"context"
	"database/sql"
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
	CreatedAt    int64    `json:"created_at"`
	LastLoginAt  *int64   `json:"last_login_at"`
	SiteIDs      []string `json:"site_ids"`
}

const userCols = `id, username, email, password_hash, role, totp_secret, totp_enabled, theme, disabled, created_at, last_login_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	var last sql.NullInt64
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.TOTPSecret, &u.TOTPEnabled, &u.Theme, &u.Disabled, &u.CreatedAt, &last)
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

func (s *Store) SetPassword(ctx context.Context, id string, hash string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash=? WHERE id=?`, hash, id)
	return err
}

func (s *Store) SetTOTP(ctx context.Context, id string, sealed string, enabled bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_secret=?, totp_enabled=? WHERE id=?`, sealed, enabled, id)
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
	UserID     string
	CSRF       string
	MFAPending bool
	ExpiresAt  int64
}

func (s *Store) CreateSession(ctx context.Context, tokenHash string, ss Session, ip, ua string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, csrf, mfa_pending, ip, user_agent, created_at, expires_at) VALUES(?,?,?,?,?,?,?,?)`,
		tokenHash, ss.UserID, ss.CSRF, ss.MFAPending, ip, ua, now(), ss.ExpiresAt)
	return err
}

func (s *Store) SessionByHash(ctx context.Context, tokenHash string) (*Session, error) {
	ss := &Session{}
	err := s.DB.QueryRowContext(ctx, `SELECT user_id, csrf, mfa_pending, expires_at FROM sessions WHERE token_hash=? AND expires_at>?`, tokenHash, now()).
		Scan(&ss.UserID, &ss.CSRF, &ss.MFAPending, &ss.ExpiresAt)
	if err != nil {
		return nil, notFound(err)
	}
	return ss, nil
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
