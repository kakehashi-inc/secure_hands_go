package services

import (
	"context"
	"database/sql"
	"time"

	"secure_hands/app/models"
)

// APIKeyRowRetention is how long the row of a revoked or expired API key is
// kept as such in the key lists.
const APIKeyRowRetention = 90 * 24 * time.Hour

// apiKeyExpiry is the expiry target of the API keys: at expires_at the
// encrypted value of the key (key_enc) is dropped and the row stays as an
// expired key; APIKeyRowRetention after the earlier of the revocation and
// the expiry the row is deleted with its scopes.
type apiKeyExpiry struct {
	db *sql.DB
}

// newAPIKeyExpiry returns the API key expiry of db.
func newAPIKeyExpiry(db *sql.DB) *apiKeyExpiry {
	return &apiKeyExpiry{db: db}
}

func (a *apiKeyExpiry) name() string { return "api_keys" }

func (a *apiKeyExpiry) next(ctx context.Context, _ int64) (int64, bool, error) {
	expiry, err := models.NextAPIKeyExpiry(ctx, a.db)
	if err != nil {
		return 0, false, err
	}
	end, err := models.OldestAPIKeyEnd(ctx, a.db)
	if err != nil {
		return 0, false, err
	}
	if end != nil {
		deletion := *end + int64(APIKeyRowRetention/time.Second)
		if expiry == nil || deletion < *expiry {
			expiry = &deletion
		}
	}
	if expiry == nil {
		return 0, false, nil
	}
	return *expiry, true, nil
}

func (a *apiKeyExpiry) run(ctx context.Context, now int64) error {
	if _, err := inBatches(ctx, a.db, func(tx *sql.Tx) (int64, error) {
		return models.ClearExpiredAPIKeys(ctx, tx, now, ExpiryBatchRows)
	}); err != nil {
		return err
	}
	cutoff := now - int64(APIKeyRowRetention/time.Second)
	_, err := inBatches(ctx, a.db, func(tx *sql.Tx) (int64, error) {
		return models.DeleteEndedAPIKeys(ctx, tx, cutoff, ExpiryBatchRows)
	})
	return err
}
