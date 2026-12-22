package store

import (
	"context"
	"fmt"
	"time"
)

// PushDevice is a browser or phone that gets push notifications.
type PushDevice struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"-"`
	Name       string `json:"name"`
	Endpoint   string `json:"-"` // whoever knows it and the keys can send to the device
	P256dh     string `json:"-"`
	Auth       string `json:"-"`
	CreatedAt  int64  `json:"createdAt"`
	LastSentAt int64  `json:"lastSentAt"`
}

// MaxPushDevices is how many devices one person can have.
const MaxPushDevices = 20

// SavePushDevice adds a device. A browser has one endpoint, so signing in as
// someone else on it moves it to them.
func (s *Store) SavePushDevice(ctx context.Context, d PushDevice) (PushDevice, error) {
	d.CreatedAt = time.Now().UnixMilli()
	err := s.W.QueryRowContext(ctx, `INSERT INTO push_devices (user_id, name, endpoint, p256dh, auth, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id = excluded.user_id, name = excluded.name, p256dh = excluded.p256dh, auth = excluded.auth
		RETURNING id, created_at`, d.UserID, d.Name, d.Endpoint, d.P256dh, d.Auth, d.CreatedAt).Scan(&d.ID, &d.CreatedAt)
	if err != nil {
		return d, fmt.Errorf("save push device: %w", err)
	}
	return d, nil
}

// PushDevices lists one person's devices, or everyone's when userID is 0.
func (s *Store) PushDevices(ctx context.Context, userID int64) ([]PushDevice, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, user_id, name, endpoint, p256dh, auth, created_at, last_sent_at FROM push_devices
		WHERE ? = 0 OR user_id = ? ORDER BY id`, userID, userID)
	if err != nil {
		return nil, fmt.Errorf("push devices: %w", err)
	}
	defer rows.Close()
	out := []PushDevice{}
	for rows.Next() {
		var d PushDevice
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.Endpoint, &d.P256dh, &d.Auth, &d.CreatedAt, &d.LastSentAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeletePushDevice removes a device; userID 0 removes it whoever owns it.
func (s *Store) DeletePushDevice(ctx context.Context, id, userID int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM push_devices WHERE id = ? AND (? = 0 OR user_id = ?)`, id, userID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearPushDevices removes every device (their keys no longer match ours).
func (s *Store) ClearPushDevices(ctx context.Context) error {
	_, err := s.W.ExecContext(ctx, `DELETE FROM push_devices`)
	return err
}

// PushSent records a delivery.
func (s *Store) PushSent(ctx context.Context, id int64) error {
	_, err := s.W.ExecContext(ctx, `UPDATE push_devices SET last_sent_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	return err
}
