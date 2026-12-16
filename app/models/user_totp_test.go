package models_test

import (
	"testing"

	"secure_hands/app/models"
)

func TestUserTOTP(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	version := func() int64 {
		got, err := models.GetUser(ctx, db, u)
		if err != nil {
			t.Fatal(err)
		}
		return got.RowVersion
	}
	start := version()

	if ok, err := models.SetUserTOTPPending(ctx, db, u, []byte("pending"), 100); err != nil || !ok {
		t.Fatalf("SetUserTOTPPending = %v, %v", ok, err)
	}
	// Enabling needs the same pending secret.
	if ok, err := models.EnableUserTOTP(ctx, db, u, []byte("other"), []byte("secret"), 5, 50); err != nil || ok {
		t.Errorf("EnableUserTOTP with another pending secret = %v, %v", ok, err)
	}
	if ok, err := models.EnableUserTOTP(ctx, db, u, []byte("pending"), []byte("secret"), 5, 50); err != nil || !ok {
		t.Fatalf("EnableUserTOTP = %v, %v", ok, err)
	}
	got, _ := models.GetUser(ctx, db, u)
	if !got.TOTPEnabled || string(got.TOTPSecretEnc) != "secret" || *got.TOTPLastStep != 5 || got.TOTPPendingSecretEnc != nil ||
		got.TOTPPendingExpiresAt != nil || got.RowVersion != start+1 || got.UpdatedAt != 50 {
		t.Errorf("after EnableUserTOTP: %+v", got)
	}
	if ok, err := models.SetUserTOTPPending(ctx, db, u, []byte("again"), 200); err != nil || ok {
		t.Errorf("SetUserTOTPPending while enabled = %v, %v", ok, err)
	}

	// A time step is accepted once, and only after the last one.
	for _, c := range []struct {
		step int64
		ok   bool
	}{{4, false}, {5, false}, {6, true}, {6, false}} {
		if ok, err := models.UseUserTOTPStep(ctx, db, u, c.step); err != nil || ok != c.ok {
			t.Errorf("UseUserTOTPStep(%d) = %v, %v", c.step, ok, err)
		}
	}
	if version() != start+1 {
		t.Error("UseUserTOTPStep changed row_version")
	}

	for i := range 3 {
		if err := models.InsertUserTOTPRecoveryCode(ctx, db, &models.UserTOTPRecoveryCode{UserID: u, CodeHash: hex64(i), CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := models.UseUserTOTPRecoveryCode(ctx, db, u, hex64(1), 9); err != nil || !ok {
		t.Fatalf("UseUserTOTPRecoveryCode = %v, %v", ok, err)
	}
	if ok, _ := models.UseUserTOTPRecoveryCode(ctx, db, u, hex64(1), 9); ok {
		t.Error("a used recovery code was accepted again")
	}
	if n, err := models.CountUnusedUserTOTPRecoveryCodes(ctx, db, u); err != nil || n != 2 {
		t.Errorf("CountUnusedUserTOTPRecoveryCodes = %d, %v", n, err)
	}

	if ids, err := models.ListActiveTOTPUserIDs(ctx, db); err != nil || len(ids) != 1 || ids[0] != u {
		t.Errorf("ListActiveTOTPUserIDs = %v, %v", ids, err)
	}
	if ok, err := models.ClearUserTOTP(ctx, db, u, 60); err != nil || !ok {
		t.Fatalf("ClearUserTOTP = %v, %v", ok, err)
	}
	got, _ = models.GetUser(ctx, db, u)
	if got.TOTPEnabled || got.TOTPSecretEnc != nil || got.TOTPLastStep != nil || got.RowVersion != start+2 {
		t.Errorf("after ClearUserTOTP: %+v", got)
	}
	if ok, _ := models.ClearUserTOTP(ctx, db, u, 61); ok {
		t.Error("ClearUserTOTP of a user without two-factor authentication changed it")
	}

	other := newUser(t, db, "o@example.test", models.RoleUser)
	for _, id := range []int64{u, other} {
		if ok, err := models.SetUserTOTPPending(ctx, db, id, []byte("p"), 300); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	if n, err := models.ClearAllUserTOTPPending(ctx, db); err != nil || n != 2 {
		t.Errorf("ClearAllUserTOTPPending = %d, %v", n, err)
	}
	if n := count(t, db, `SELECT count(*) FROM users WHERE totp_pending_secret_enc IS NOT NULL`); n != 0 {
		t.Errorf("%d pending secrets left", n)
	}
}

func TestSessionAttempts(t *testing.T) {
	db := openDB(t)
	u := newUser(t, db, "u@example.test", models.RoleUser)
	pending := addSession(t, db, u, 1, models.SessionMFAPending, 10)
	active := addSession(t, db, u, 2, models.SessionActive, 10)
	for want := int64(1); want <= 5; want++ {
		if n, err := models.TakeSessionAttempt(ctx, db, pending.ID, 5); err != nil || n != want {
			t.Fatalf("try %d = %d, %v", want, n, err)
		}
	}
	if n, err := models.TakeSessionAttempt(ctx, db, pending.ID, 5); err != nil || n != 0 {
		t.Errorf("sixth try = %d, %v", n, err)
	}
	if got, _ := models.GetSession(ctx, db, pending.ID); got.FailedAttempts != 5 {
		t.Errorf("failed_attempts = %d", got.FailedAttempts)
	}
	if n, err := models.TakeSessionAttempt(ctx, db, active.ID, 5); err != nil || n != 0 {
		t.Errorf("try of an active session = %d, %v", n, err)
	}
	if ok, err := models.DeletePendingSession(ctx, db, active.ID); err != nil || ok {
		t.Errorf("DeletePendingSession of an active session = %v, %v", ok, err)
	}
	if ok, err := models.DeletePendingSession(ctx, db, pending.ID); err != nil || !ok {
		t.Errorf("DeletePendingSession = %v, %v", ok, err)
	}
	if count(t, db, `SELECT count(*) FROM sessions WHERE id IN (?, ?)`, pending.ID, active.ID) != 1 {
		t.Error("DeletePendingSession removed the wrong sessions")
	}
	if n, err := models.TakeSessionAttempt(ctx, db, pending.ID, 5); err != nil || n != 0 {
		t.Errorf("try of a removed session = %d, %v", n, err)
	}
}
