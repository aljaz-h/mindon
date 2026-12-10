package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	_ "time/tzdata" // quiet hours use IANA zones; the image has no zoneinfo

	"github.com/aljaz-h/mindon/internal/hub/store"
)

// QuietHours mutes warnings (not critical alerts) during a daily window.
type QuietHours struct {
	Enabled bool   `json:"enabled"`
	From    string `json:"from"` // "22:00"
	To      string `json:"to"`   // "07:00"; may be earlier than From (overnight)
	TZ      string `json:"tz"`   // IANA zone, e.g. "Europe/Ljubljana"; "" = hub local time
}

const quietKey = "quiet_hours"

// DefaultQuietHours is off, 22:00–07:00.
var DefaultQuietHours = QuietHours{From: "22:00", To: "07:00"}

// LoadQuietHours reads the setting.
func LoadQuietHours(ctx context.Context, st *store.Store) QuietHours {
	v, err := st.GetKV(ctx, quietKey)
	q := DefaultQuietHours
	if err == nil {
		_ = json.Unmarshal([]byte(v), &q)
	}
	return q
}

// SaveQuietHours validates and stores the setting.
func SaveQuietHours(ctx context.Context, st *store.Store, q QuietHours) error {
	if _, err := clock(q.From); err != nil {
		return err
	}
	if _, err := clock(q.To); err != nil {
		return err
	}
	if q.TZ != "" {
		if _, err := time.LoadLocation(q.TZ); err != nil {
			return fmt.Errorf("unknown time zone %q", q.TZ)
		}
	}
	b, _ := json.Marshal(q)
	return st.SetKV(ctx, quietKey, string(b))
}

// Active reports whether t falls inside the window.
func (q QuietHours) Active(t time.Time) bool {
	if !q.Enabled {
		return false
	}
	from, err1 := clock(q.From)
	to, err2 := clock(q.To)
	if err1 != nil || err2 != nil || from == to {
		return false
	}
	if q.TZ != "" {
		if loc, err := time.LoadLocation(q.TZ); err == nil {
			t = t.In(loc)
		}
	}
	m := t.Hour()*60 + t.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to // overnight
}

// clock parses "HH:MM" into minutes after midnight.
func clock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, errors.New("times must look like 22:00")
	}
	return t.Hour()*60 + t.Minute(), nil
}
