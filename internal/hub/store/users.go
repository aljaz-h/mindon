package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// User is an account that can sign in.
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"` // what they sign in with
	Email        string `json:"email"`    // optional`
	Name         string `json:"name"`
	Role         string `json:"role"`
	PasswordHash string `json:"-"`
	CreatedAt    int64  `json:"createdAt"`
	TOTPEnabled  bool   `json:"totpEnabled"`
	TOTPSecret   string `json:"-"` // sealed with the hub secret
	TOTPLastStep int64  `json:"-"`
	OIDCSubject  string `json:"-"`
	SSO          bool   `json:"sso"` // linked to the single sign-on provider
	HasPassword  bool   `json:"hasPassword"`
	LastLoginAt  int64  `json:"lastLoginAt"`
	// MustChangePassword is set when an admin chose the password: the
	// account can do nothing else until its owner picks a new one.
	MustChangePassword bool `json:"mustChangePassword"`
}

// Session is a signed-in browser.
type Session struct {
	TokenHash string
	UserID    int64
	CSRF      string
	ExpiresAt int64
}

// CountUsers returns how many accounts exist.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.R.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// ErrSetupDone is returned when creating the first admin after setup.
var ErrSetupDone = errors.New("setup already completed")

// CreateFirstAdmin creates the admin account, but only when no user exists.
// The check and insert run in one transaction so two racing requests cannot
// both create an admin.
func (s *Store) CreateFirstAdmin(ctx context.Context, username, email, name, hash string) (User, error) {
	u := User{Username: username, Email: email, Name: name, Role: "admin", PasswordHash: hash, CreatedAt: now(), HasPassword: hash != ""}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupDone
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO users (username, email, name, password_hash, role, created_at) VALUES (?, ?, ?, ?, 'admin', ?)`,
			u.Username, nullStr(u.Email), u.Name, u.PasswordHash, u.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert user: %w", err)
		}
		u.ID, err = res.LastInsertId()
		return err
	})
	return u, err
}

const userCols = `id, username, coalesce(email, ''), name, role, password_hash, created_at, totp_enabled, coalesce(totp_secret, ''), totp_last_step, coalesce(oidc_subject, ''), last_login_at, must_change_password`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.Name, &u.Role, &u.PasswordHash, &u.CreatedAt, &u.TOTPEnabled, &u.TOTPSecret, &u.TOTPLastStep, &u.OIDCSubject, &u.LastLoginAt, &u.MustChangePassword)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.SSO = u.OIDCSubject != ""
	u.HasPassword = u.PasswordHash != ""
	return u, err
}

// UserByEmail finds a user by email (case-insensitive).
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, email))
}

// UserByLogin finds the user signing in with a username or an email
// (case-insensitive). A username wins over another account's email.
func (s *Store) UserByLogin(ctx context.Context, login string) (User, error) {
	return scanUser(s.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ? OR email = ? ORDER BY username = ? DESC LIMIT 1`, login, login, login))
}

// Label names a user in audit entries, notes and authenticator apps.
func (u User) Label() string {
	return u.Username
}

// UserByID finds a user by id.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// CreateSession stores a new session.
func (s *Store) CreateSession(ctx context.Context, sess Session, ip, ua string) error {
	t := now()
	_, err := s.W.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, csrf, ip, user_agent, created_at, expires_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.TokenHash, sess.UserID, sess.CSRF, ip, ua, t, sess.ExpiresAt, t)
	return err
}

// SessionByHash finds a session that has not expired.
func (s *Store) SessionByHash(ctx context.Context, hash string) (Session, error) {
	var sess Session
	err := s.R.QueryRowContext(ctx, `SELECT token_hash, user_id, csrf, expires_at FROM sessions WHERE token_hash = ? AND expires_at > ?`, hash, now()).
		Scan(&sess.TokenHash, &sess.UserID, &sess.CSRF, &sess.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrNotFound
	}
	return sess, err
}

// TouchSession extends a session's expiry.
func (s *Store) TouchSession(ctx context.Context, hash string, expiresAt int64) error {
	_, err := s.W.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE token_hash = ?`, now(), expiresAt, hash)
	return err
}

// DeleteSession signs a session out.
func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash)
	return err
}
