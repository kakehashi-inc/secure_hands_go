package models

import (
	"context"
	"database/sql"
	"errors"
)

// Setting is one row of settings: a server setting whose value differs from
// the code default.
type Setting struct {
	Key   string
	Value string
}

// GetSetting returns the stored value of key. found is false, with no error,
// when the key has no row.
func GetSetting(ctx context.Context, q Querier, key string) (value string, found bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// ListSettings returns every stored setting ordered by key.
func ListSettings(ctx context.Context, q Querier) ([]Setting, error) {
	return queryRows(ctx, q, func(r rowScanner) (Setting, error) {
		var s Setting
		err := r.Scan(&s.Key, &s.Value)
		return s, err
	}, `SELECT key, value FROM settings ORDER BY key`)
}

// SetSetting stores value for key, replacing a stored value.
func SetSetting(ctx context.Context, q Querier, key, value string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}

// DeleteSetting removes the row of key; a missing row is not an error.
func DeleteSetting(ctx context.Context, q Querier, key string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}
