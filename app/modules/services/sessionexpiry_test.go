package services

import (
	"context"
	"testing"
	"time"

	"secure_hands/app/models"
)

func TestSessionExpiryTarget(t *testing.T) {
	ctx := context.Background()
	db, _ := openTestDB(t)
	clock := &testClock{t: time.Unix(1_000_000, 0)}
	s := newTestSessions(t, db, clock)
	u := addTestUser(t, db, "u@example.test", models.RoleUser, testHash)
	target := newSessionExpiry(db)

	if _, has, err := target.next(ctx, 0); has || err != nil {
		t.Fatalf("next without sessions = %v, %v", has, err)
	}
	_, pending, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionMFAPending, IP: testIP})
	if err != nil {
		t.Fatal(err)
	}
	_, active, _, err := s.Create(ctx, NewSession{UserID: u.ID, State: models.SessionActive, IP: testIP})
	if err != nil {
		t.Fatal(err)
	}
	if at, has, err := target.next(ctx, 0); !has || err != nil || at != pending.IdleExpiresAt {
		t.Errorf("next = %d %v %v, want %d", at, has, err, pending.IdleExpiresAt)
	}
	if err := target.run(ctx, pending.IdleExpiresAt); err != nil {
		t.Fatal(err)
	}
	if _, err := models.GetSession(ctx, db, pending.ID); err == nil {
		t.Error("the expired session stays")
	}
	if at, has, err := target.next(ctx, 0); !has || err != nil || at != active.IdleExpiresAt {
		t.Errorf("next after run = %d %v %v, want %d", at, has, err, active.IdleExpiresAt)
	}
}
