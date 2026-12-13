package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Roles, from most to least powerful.
var Roles = []string{"admin", "editor", "viewer"}

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool {
	for _, x := range Roles {
		if x == r {
			return true
		}
	}
	return false
}

// RoleRank orders roles: admin 3, editor 2, viewer 1, unknown 0.
func RoleRank(r string) int {
	switch r {
	case "admin":
		return 3
	case "editor":
		return 2
	case "viewer":
		return 1
	}
	return 0
}

// LowerRole returns the less powerful of two roles.
func LowerRole(a, b string) string {
	if RoleRank(a) <= RoleRank(b) {
		return a
	}
	return b
}

// ErrEmailTaken is returned when another account uses the email.
var ErrEmailTaken = errors.New("another account already uses this email")

// ErrUsernameTaken is returned when a username is already in use.
var ErrUsernameTaken = errors.New("another account already uses this username")

// uniqueError tells which unique column a failed write hit.
func uniqueError(err error) error {
	switch msg := err.Error(); {
	case strings.Contains(msg, "users.username"):
		return ErrUsernameTaken
	case strings.Contains(msg, "users.email"):
		return ErrEmailTaken
	}
	return err
}

// ErrLastAdmin protects the only admin from being removed or demoted.
var ErrLastAdmin = errors.New("keep at least one admin")

// ListUsers returns every account, oldest first.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CreateUser adds an account. hash may be empty for single sign-on users,
// who then cannot sign in with a password.
func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	if !ValidRole(u.Role) {
		return u, fmt.Errorf("unknown role %q", u.Role)
	}
	if u.Username == "" {
		u.Username = u.Email
	}
	if u.Username == "" {
		return u, errors.New("a username is required")
	}
	u.CreatedAt = now()
	res, err := s.W.ExecContext(ctx, `INSERT INTO users (username, email, name, password_hash, role, oidc_subject, created_at, must_change_password) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Username, nullStr(u.Email), u.Name, u.PasswordHash, u.Role, nullStr(u.OIDCSubject), u.CreatedAt, u.MustChangePassword)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return u, uniqueError(err)
		}
		return u, fmt.Errorf("insert user: %w", err)
	}
	u.ID, err = res.LastInsertId()
	u.SSO = u.OIDCSubject != ""
	u.HasPassword = u.PasswordHash != ""
	return u, err
}

// UpdateProfile changes what people may edit about themselves.
func (s *Store) UpdateProfile(ctx context.Context, id int64, username, email, name string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE users SET username = ?, email = ?, name = ? WHERE id = ?`, username, nullStr(email), name, id)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return uniqueError(err)
	}
	return err
}

// countOtherAdmins counts admins other than id.
func countOtherAdmins(ctx context.Context, tx *sql.Tx, id int64) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND id != ?`, id).Scan(&n)
	return n, err
}

// UpdateUser changes a user's username, email, name and role. Demoting the
// last admin fails.
func (s *Store) UpdateUser(ctx context.Context, id int64, username, email, name, role string) error {
	if !ValidRole(role) {
		return fmt.Errorf("unknown role %q", role)
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if role != "admin" {
			n, err := countOtherAdmins(ctx, tx, id)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrLastAdmin
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE users SET username = ?, email = ?, name = ?, role = ? WHERE id = ?`, username, nullStr(email), name, role, id)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return uniqueError(err)
			}
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		// A demoted user's keys must not keep the old powers.
		_, err = tx.ExecContext(ctx, `UPDATE api_keys SET role = ? WHERE user_id = ? AND role != ? AND
			CASE role WHEN 'admin' THEN 3 WHEN 'editor' THEN 2 ELSE 1 END > CASE ? WHEN 'admin' THEN 3 WHEN 'editor' THEN 2 ELSE 1 END`, role, id, role, role)
		return err
	})
}

// DeleteUser removes an account with its sessions and keys. Deleting the
// last admin fails.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		n, err := countOtherAdmins(ctx, tx, id)
		if err != nil {
			return err
		}
		var role string
		if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = ?`, id).Scan(&role); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if role == "admin" && n == 0 {
			return ErrLastAdmin
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return err
	})
}

// SetPassword replaces a user's password hash and signs out their other
// sessions (all of them when keepSession is empty). mustChange asks them to
// pick their own at the next sign-in (an admin chose this one).
func (s *Store) SetPassword(ctx context.Context, id int64, hash, keepSession string, mustChange bool) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = ? WHERE id = ?`, hash, mustChange, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, id, keepSession)
		return err
	})
}

// MarkLogin records a successful sign-in.
func (s *Store) MarkLogin(ctx context.Context, id int64) error {
	_, err := s.W.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, now(), id)
	return err
}

// LinkOIDC ties a user to a single sign-on subject.
func (s *Store) LinkOIDC(ctx context.Context, id int64, subject string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE users SET oidc_subject = ? WHERE id = ?`, subject, id)
	return err
}

// UserByOIDC finds the user linked to a single sign-on subject.
func (s *Store) UserByOIDC(ctx context.Context, subject string) (User, error) {
	return scanUser(s.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE oidc_subject = ?`, subject))
}

// SetTOTPSecret stores a pending (not yet enabled) sealed TOTP secret.
func (s *Store) SetTOTPSecret(ctx context.Context, id int64, sealed string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE users SET totp_secret = ?, totp_enabled = 0, totp_last_step = 0 WHERE id = ?`, sealed, id)
	return err
}

// EnableTOTP turns two-factor sign-in on and replaces the recovery codes.
func (s *Store) EnableTOTP(ctx context.Context, id int64, step int64, codeHashes []string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_last_step = ? WHERE id = ?`, step, id); err != nil {
			return err
		}
		return replaceRecovery(ctx, tx, id, codeHashes)
	})
}

// ReplaceRecoveryCodes swaps a user's recovery codes for new ones.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, id int64, codeHashes []string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return replaceRecovery(ctx, tx, id, codeHashes) })
}

func replaceRecovery(ctx context.Context, tx *sql.Tx, id int64, codeHashes []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, id); err != nil {
		return err
	}
	for _, h := range codeHashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, id, h); err != nil {
			return err
		}
	}
	return nil
}

// DisableTOTP turns two-factor sign-in off and forgets the secret and codes.
func (s *Store) DisableTOTP(ctx context.Context, id int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 0, totp_secret = NULL, totp_last_step = 0 WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, id)
		return err
	})
}

// UseTOTPStep records the time step of an accepted code. It fails when the
// step is not newer than the last one, so a code cannot be replayed.
func (s *Store) UseTOTPStep(ctx context.Context, id, step int64) (bool, error) {
	res, err := s.W.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, id, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UseRecoveryCode marks an unused recovery code as used.
func (s *Store) UseRecoveryCode(ctx context.Context, id int64, codeHash string) (bool, error) {
	res, err := s.W.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`, now(), id, codeHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RecoveryCodesLeft counts a user's unused recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.R.QueryRowContext(ctx, `SELECT count(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, id).Scan(&n)
	return n, err
}

// APIKey is a long-lived token for scripts and integrations.
type APIKey struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"userId"`
	UserEmail  string `json:"userEmail,omitempty"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	TokenHash  string `json:"-"`
	Role       string `json:"role"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
	ExpiresAt  int64  `json:"expiresAt"` // 0 = never
}

const apiKeyCols = `k.id, k.user_id, u.username, k.name, k.prefix, k.token_hash, k.role, k.created_at, k.last_used_at, k.expires_at`

func scanAPIKey(row interface{ Scan(...any) error }) (APIKey, error) {
	var k APIKey
	err := row.Scan(&k.ID, &k.UserID, &k.UserEmail, &k.Name, &k.Prefix, &k.TokenHash, &k.Role, &k.CreatedAt, &k.LastUsedAt, &k.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

// CreateAPIKey stores a key (its hash only).
func (s *Store) CreateAPIKey(ctx context.Context, k APIKey) (APIKey, error) {
	if !ValidRole(k.Role) {
		return k, fmt.Errorf("unknown role %q", k.Role)
	}
	k.CreatedAt = now()
	res, err := s.W.ExecContext(ctx, `INSERT INTO api_keys (user_id, name, prefix, token_hash, role, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		k.UserID, k.Name, k.Prefix, k.TokenHash, k.Role, k.CreatedAt, k.ExpiresAt)
	if err != nil {
		return k, fmt.Errorf("insert api key: %w", err)
	}
	k.ID, err = res.LastInsertId()
	return k, err
}

// ListAPIKeys returns keys, newest first; userID 0 lists everyone's.
func (s *Store) ListAPIKeys(ctx context.Context, userID int64) ([]APIKey, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+apiKeyCols+` FROM api_keys k JOIN users u ON u.id = k.user_id WHERE ? = 0 OR k.user_id = ? ORDER BY k.id DESC`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// APIKeyByHash finds an unexpired key.
func (s *Store) APIKeyByHash(ctx context.Context, hash string) (APIKey, error) {
	return scanAPIKey(s.R.QueryRowContext(ctx, `SELECT `+apiKeyCols+` FROM api_keys k JOIN users u ON u.id = k.user_id
		WHERE k.token_hash = ? AND (k.expires_at = 0 OR k.expires_at > ?)`, hash, now()))
}

// TouchAPIKey records when a key was last used (at most once a minute).
func (s *Store) TouchAPIKey(ctx context.Context, id int64) error {
	t := now()
	_, err := s.W.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ? AND last_used_at < ?`, t, id, t-60_000)
	return err
}

// DeleteAPIKey revokes a key; userID 0 may revoke anyone's.
func (s *Store) DeleteAPIKey(ctx context.Context, id, userID int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ? AND (? = 0 OR user_id = ?)`, id, userID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
