package services

import (
	"context"
	"database/sql"

	"secure_hands/app/models"
)

// verificationExpiry is the expiry target of the pending password resets
// (password_reset_tokens) and of the email address changes waiting for
// their confirmation code (email_change_requests): each row is deleted at
// its expiry, 30 minutes after it was made. The operations refuse expired
// rows themselves, so this target only removes them; it keeps running while
// SMTP is not set up.
type verificationExpiry struct {
	db *sql.DB
}

// newVerificationExpiry returns the verification expiry of db.
func newVerificationExpiry(db *sql.DB) *verificationExpiry {
	return &verificationExpiry{db: db}
}

func (v *verificationExpiry) name() string { return "verifications" }

func (v *verificationExpiry) next(ctx context.Context, _ int64) (int64, bool, error) {
	var at *int64
	for _, f := range []func(context.Context, models.Querier) (*int64, error){
		models.NextPasswordResetExpiry, models.NextEmailChangeExpiry,
	} {
		t, err := f(ctx, v.db)
		if err != nil {
			return 0, false, err
		}
		if t != nil && (at == nil || *t < *at) {
			at = t
		}
	}
	if at == nil {
		return 0, false, nil
	}
	return *at, true, nil
}

func (v *verificationExpiry) run(ctx context.Context, now int64) error {
	for _, f := range []func(context.Context, models.Querier, int64, int) (int64, error){
		models.DeleteExpiredPasswordResetTokens, models.DeleteExpiredEmailChangeRequests,
	} {
		if _, err := inBatches(ctx, v.db, func(tx *sql.Tx) (int64, error) {
			return f(ctx, tx, now, ExpiryBatchRows)
		}); err != nil {
			return err
		}
	}
	return nil
}
