package services

import (
	"context"
	"database/sql"

	"secure_hands/app/models"
)

// sessionExpiry is the expiry target of the browser sessions: a session is
// deleted at its idle deadline, which is never later than its absolute
// deadline. Sessions waiting for their second factor expire the same way.
type sessionExpiry struct {
	db *sql.DB
}

// newSessionExpiry returns the session expiry of db.
func newSessionExpiry(db *sql.DB) *sessionExpiry {
	return &sessionExpiry{db: db}
}

func (s *sessionExpiry) name() string { return "sessions" }

func (s *sessionExpiry) next(ctx context.Context, _ int64) (int64, bool, error) {
	at, err := models.NextSessionExpiry(ctx, s.db)
	if err != nil || at == nil {
		return 0, false, err
	}
	return *at, true, nil
}

func (s *sessionExpiry) run(ctx context.Context, now int64) error {
	_, err := inBatches(ctx, s.db, func(tx *sql.Tx) (int64, error) {
		ids, err := models.DeleteExpiredSessions(ctx, tx, now, ExpiryBatchRows)
		return int64(len(ids)), err
	})
	return err
}
