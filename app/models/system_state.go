package models

import (
	"context"
	"database/sql"
	"errors"
)

// SystemState is the single row of system_state.
type SystemState struct {
	SettingsRevision int64
	KeyringID        *string // 32 lowercase hex characters
	KeyCanary        []byte
	SetupCompletedAt *int64
}

// GetSystemState returns the row of system_state.
func GetSystemState(ctx context.Context, q Querier) (SystemState, error) {
	var s SystemState
	err := q.QueryRowContext(ctx,
		`SELECT settings_revision, keyring_id, key_canary, setup_completed_at
		   FROM system_state WHERE id = 1`).
		Scan(&s.SettingsRevision, &s.KeyringID, &s.KeyCanary, &s.SetupCompletedAt)
	return s, err
}

// GetSetupCompletedAt returns setup_completed_at, nil while setup has not
// completed. It reads that column only, so it also works on a database
// whose later migrations are pending.
func GetSetupCompletedAt(ctx context.Context, q Querier) (*int64, error) {
	var at *int64
	err := q.QueryRowContext(ctx, `SELECT setup_completed_at FROM system_state WHERE id = 1`).Scan(&at)
	return at, err
}

// GetSettingsRevision returns settings_revision.
func GetSettingsRevision(ctx context.Context, q Querier) (int64, error) {
	var rev int64
	err := q.QueryRowContext(ctx, `SELECT settings_revision FROM system_state WHERE id = 1`).Scan(&rev)
	return rev, err
}

// AdvanceSettingsRevision adds 1 to settings_revision when it equals from
// and returns the new value. ok is false, with no error and nothing changed,
// when settings_revision differs from from.
func AdvanceSettingsRevision(ctx context.Context, q Querier, from int64) (rev int64, ok bool, err error) {
	err = q.QueryRowContext(ctx,
		`UPDATE system_state SET settings_revision = settings_revision + 1
		 WHERE id = 1 AND settings_revision = ?
		 RETURNING settings_revision`, from).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return rev, true, nil
}

// SetKeyring stores the keyring identifier and the key canary.
func SetKeyring(ctx context.Context, q Querier, keyringID string, canary []byte) error {
	_, err := q.ExecContext(ctx,
		`UPDATE system_state SET keyring_id = ?, key_canary = ? WHERE id = 1`, keyringID, canary)
	return err
}

// SetKeyCanary replaces the key canary.
func SetKeyCanary(ctx context.Context, q Querier, canary []byte) error {
	_, err := q.ExecContext(ctx, `UPDATE system_state SET key_canary = ? WHERE id = 1`, canary)
	return err
}

// SetSetupCompleted stores the time the setup completed.
func SetSetupCompleted(ctx context.Context, q Querier, at int64) error {
	_, err := q.ExecContext(ctx, `UPDATE system_state SET setup_completed_at = ? WHERE id = 1`, at)
	return err
}
