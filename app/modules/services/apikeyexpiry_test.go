package services

import (
	"context"
	"testing"

	"secure_hands/app/models"
)

func TestAPIKeyExpiryTarget(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	target := newAPIKeyExpiry(db)
	retention := int64(APIKeyRowRetention.Seconds())

	if _, has, err := target.next(ctx, 0); has || err != nil {
		t.Fatalf("next without keys = %v, %v", has, err)
	}
	revokedAt := int64(5_000)
	expiring := models.APIKey{UserID: u.ID, Name: "a", KeyPrefix: "shk_aaaaaaaa", KeyMAC: "a" + testMAC, KeyEnc: []byte{1},
		CreatedVia: "api", ExpiresAt: 10_000, CreatedAt: 1}
	revoked := models.APIKey{UserID: u.ID, Name: "b", KeyPrefix: "shk_bbbbbbbb", KeyMAC: "b" + testMAC,
		CreatedVia: "api", ExpiresAt: 50_000_000, RevokedAt: &revokedAt, CreatedAt: 1}
	for _, k := range []*models.APIKey{&expiring, &revoked} {
		if err := models.InsertAPIKey(ctx, db, k); err != nil {
			t.Fatal(err)
		}
	}

	// The expiry of a key that holds its value comes first.
	if at, has, err := target.next(ctx, 0); !has || err != nil || at != expiring.ExpiresAt {
		t.Errorf("next = %d %v %v, want %d", at, has, err, expiring.ExpiresAt)
	}
	if err := target.run(ctx, expiring.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	if k, _ := models.GetAPIKey(ctx, db, expiring.ID); k.KeyEnc != nil {
		t.Error("the expired key keeps its value")
	}
	// Then the deletion of the rows that ended APIKeyRowRetention ago.
	if at, has, err := target.next(ctx, 0); !has || err != nil || at != revokedAt+retention {
		t.Errorf("next = %d %v %v, want %d", at, has, err, revokedAt+retention)
	}
	if err := target.run(ctx, revokedAt+retention); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetAPIKey(ctx, db, revoked.ID); err == nil {
		t.Error("the revoked key stays")
	}
	if at, has, err := target.next(ctx, 0); !has || err != nil || at != expiring.ExpiresAt+retention {
		t.Errorf("next = %d %v %v, want %d", at, has, err, expiring.ExpiresAt+retention)
	}
	if err := target.run(ctx, expiring.ExpiresAt+retention); err != nil {
		t.Fatal(err)
	}
	if _, has, err := target.next(ctx, 0); has || err != nil {
		t.Errorf("next after all = %v, %v", has, err)
	}
}

// testMAC is 63 hexadecimal digits, a key MAC without its first digit.
const testMAC = "000000000000000000000000000000000000000000000000000000000000000"
