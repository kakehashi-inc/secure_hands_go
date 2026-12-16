package services

import (
	"context"
	"strings"
	"testing"

	"secure_hands/app/models"
)

func TestVerificationExpiryTarget(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	a := addTestUser(t, db, "a@example.test", models.RoleUser, testHash)
	b := addTestUser(t, db, "b@example.test", models.RoleUser, testHash)
	target := newVerificationExpiry(db)

	if _, has, err := target.next(ctx, 0); has || err != nil {
		t.Fatalf("next without rows = %v, %v", has, err)
	}
	if err := models.PutPasswordResetToken(ctx, db, models.PasswordResetToken{
		UserID: a.ID, TokenHash: strings.Repeat("a", 64), ExpiresAt: 2_000, CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := models.PutEmailChangeRequest(ctx, db, models.EmailChangeRequest{
		UserID: b.ID, NewEmail: "new@example.test", CodeMAC: strings.Repeat("b", 64), ExpiresAt: 1_000, CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}

	// The earlier of the two expiries comes first, and each run removes
	// what expired by then.
	for _, step := range []struct {
		at          int64
		reset, code bool // whether each row stays after the run
	}{{1_000, true, false}, {2_000, false, false}} {
		if at, has, err := target.next(ctx, 0); !has || err != nil || at != step.at {
			t.Errorf("next = %d %v %v, want %d", at, has, err, step.at)
		}
		if err := target.run(ctx, step.at); err != nil {
			t.Fatal(err)
		}
		_, err := models.GetPasswordResetTokenByHash(ctx, db, strings.Repeat("a", 64))
		if (err == nil) != step.reset {
			t.Errorf("at %d: reset stays = %v", step.at, err == nil)
		}
		_, err = models.GetEmailChangeRequest(ctx, db, b.ID)
		if (err == nil) != step.code {
			t.Errorf("at %d: change stays = %v", step.at, err == nil)
		}
	}
	if _, has, err := target.next(ctx, 0); has || err != nil {
		t.Errorf("next after all = %v, %v", has, err)
	}
}
