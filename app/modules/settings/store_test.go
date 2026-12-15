package settings_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
)

var ctx = context.Background()

// openDB returns a new migrated database in a private data directory.
func openDB(t *testing.T) *sql.DB {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	old := modules.MigrationsFS
	modules.MigrationsFS = os.DirFS("../../..")
	db, err := modules.OpenDB("")
	if err != nil {
		t.Fatalf("OpenDB = %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		modules.MigrationsFS = old
		_ = modules.SetDataDir("")
	})
	return db
}

// clock is a settable time for the store.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// newStore returns a store over a new database whose public URL is set,
// driven by the returned clock.
func newStore(t *testing.T) (*settings.Store, *sql.DB, *clock) {
	t.Helper()
	db := openDB(t)
	if err := models.SetSetting(ctx, db, settings.ServerPublicURL, "https://files.example.org"); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)}
	t.Cleanup(settings.SetNow(c.now))
	snap, err := settings.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return settings.NewStore(db, snap), db, c
}

func TestStoreSave(t *testing.T) {
	store, db, _ := newStore(t)
	k, err := encryption.Generate(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.Save(ctx, []settings.Change{
		{Key: settings.SiteName, Value: " Files "},
		{Key: settings.UploadParallel, Value: "2"},
		{Key: settings.SMTPPassword, Value: "pepper"},
	}, k)
	if err != nil {
		t.Fatalf("Save = %v", err)
	}
	if len(plan.Diffs()) != 3 {
		t.Errorf("diffs = %+v", plan.Diffs())
	}
	snap := store.Snapshot(ctx)
	if snap.Revision() != 1 || snap.String(settings.SiteName) != "Files" || snap.Int(settings.UploadParallel) != 2 {
		t.Errorf("snapshot after save: revision %d, name %q, parallel %d",
			snap.Revision(), snap.String(settings.SiteName), snap.Int(settings.UploadParallel))
	}
	// A secret is stored sealed and opens with the keyring that sealed it.
	stored, _, err := models.GetSetting(ctx, db, settings.SMTPPassword)
	if err != nil || !strings.HasPrefix(stored, encryption.TextPrefix) || strings.Contains(stored, "pepper") {
		t.Errorf("stored secret = %q, %v", stored, err)
	}
	if got, err := snap.OpenSecret(settings.SMTPPassword, k); err != nil || string(got) != "pepper" {
		t.Errorf("OpenSecret = %q, %v", got, err)
	}

	// A value equal to the default removes the row.
	if _, err := store.Save(ctx, []settings.Change{{Key: settings.UploadParallel, Value: "3"}}, k); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := models.GetSetting(ctx, db, settings.UploadParallel); found {
		t.Error("a value equal to the default is stored")
	}
	if snap := store.Snapshot(ctx); snap.Revision() != 2 || snap.IsStored(settings.UploadParallel) {
		t.Errorf("revision %d, stored %v", snap.Revision(), snap.IsStored(settings.UploadParallel))
	}

	// A rejected change saves nothing.
	_, err = store.Save(ctx, []settings.Change{
		{Key: settings.SiteName, Value: "Other"},
		{Key: settings.UploadParallel, Value: "0"},
	}, k)
	var ve *settings.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("invalid change = %v", err)
	}
	if snap := store.Snapshot(ctx); snap.Revision() != 2 || snap.String(settings.SiteName) != "Files" {
		t.Errorf("a rejected save changed the settings: revision %d, name %q", snap.Revision(), snap.String(settings.SiteName))
	}

	// Saving the current values writes nothing.
	if _, err := store.Save(ctx, []settings.Change{{Key: settings.SiteName, Value: "Files"}}, k); err != nil {
		t.Fatal(err)
	}
	if rev, _ := models.GetSettingsRevision(ctx, db); rev != 2 {
		t.Errorf("revision after an empty save = %d", rev)
	}
}

func TestSessionLifetimeClamp(t *testing.T) {
	store, db, _ := newStore(t)
	u := models.User{
		Email: "u@example.test", DisplayName: "u", Role: models.RoleUser, Language: "en", Timezone: "UTC",
		PasswordHash: "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUser(ctx, db, &u); err != nil {
		t.Fatal(err)
	}
	const created, lastSeen = 1_000_000, 1_100_000
	sess := models.Session{
		UserID: u.ID, TokenHash: strings.Repeat("a", 64), State: models.SessionActive, CSRFSecret: make([]byte, 32),
		CreatedAt: created, RotatedAt: created, LastSeenAt: lastSeen,
		IdleExpiresAt: lastSeen + 168*3600, AbsoluteExpiresAt: created + 720*3600,
	}
	if err := models.InsertSession(ctx, db, &sess); err != nil {
		t.Fatal(err)
	}
	deadlines := func() (int64, int64) {
		t.Helper()
		got, err := models.GetSession(ctx, db, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.IdleExpiresAt, got.AbsoluteExpiresAt
	}

	// Other settings leave the sessions alone.
	if _, err := store.Save(ctx, []settings.Change{{Key: settings.SiteName, Value: "Files"}}, nil); err != nil {
		t.Fatal(err)
	}
	if idle, abs := deadlines(); idle != sess.IdleExpiresAt || abs != sess.AbsoluteExpiresAt {
		t.Errorf("deadlines moved by another setting: %d %d", idle, abs)
	}
	// Shorter lifetimes move the deadlines back in the same write.
	if _, err := store.Save(ctx, []settings.Change{
		{Key: settings.SecuritySessionIdleHours, Value: "24"},
		{Key: settings.SecuritySessionAbsoluteHours, Value: "100"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if idle, abs := deadlines(); idle != lastSeen+24*3600 || abs != created+100*3600 {
		t.Errorf("after shortening: idle %d absolute %d", idle, abs)
	}
	// Longer lifetimes, here by going back to the defaults, extend nothing.
	if _, err := store.Save(ctx, []settings.Change{
		{Key: settings.SecuritySessionIdleHours, Reset: true},
		{Key: settings.SecuritySessionAbsoluteHours, Reset: true},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if idle, abs := deadlines(); idle != lastSeen+24*3600 || abs != created+100*3600 {
		t.Errorf("after lengthening: idle %d absolute %d", idle, abs)
	}
}

func TestPlanWriteConcurrentChange(t *testing.T) {
	db := openDB(t)
	base, err := settings.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := settings.Prepare(base, []settings.Change{
		{Key: settings.ServerPublicURL, Value: "https://files.example.org"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := models.AdvanceSettingsRevision(ctx, db, 0); !ok || err != nil {
		t.Fatalf("advance = %v, %v", ok, err)
	}
	if _, err := plan.Write(ctx, db); !errors.Is(err, settings.ErrConcurrentChange) {
		t.Errorf("stale plan = %v", err)
	}
	if _, found, _ := models.GetSetting(ctx, db, settings.ServerPublicURL); found {
		t.Error("a stale plan wrote a row")
	}
}

func TestStoreRevisionCheck(t *testing.T) {
	store, db, c := newStore(t)
	changes := 0
	store.OnChange(func() { changes++ })
	// Another process changes the settings.
	if _, ok, err := models.AdvanceSettingsRevision(ctx, db, 0); !ok || err != nil {
		t.Fatalf("advance = %v, %v", ok, err)
	}
	if err := models.SetSetting(ctx, db, settings.SiteName, "Changed"); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(settings.RevisionCheckInterval - time.Millisecond)
	if got := store.Snapshot(ctx).String(settings.SiteName); got == "Changed" {
		t.Error("the revision was read before the interval passed")
	}
	c.t = c.t.Add(time.Millisecond)
	if snap := store.Snapshot(ctx); snap.Revision() != 1 || snap.String(settings.SiteName) != "Changed" {
		t.Errorf("after the interval: revision %d, name %q", snap.Revision(), snap.String(settings.SiteName))
	}
	if changes != 1 {
		t.Errorf("OnChange calls after a new revision = %d, want 1", changes)
	}

	// Reload reads the settings at once.
	if _, ok, err := models.AdvanceSettingsRevision(ctx, db, 1); !ok || err != nil {
		t.Fatalf("advance = %v, %v", ok, err)
	}
	if err := models.SetSetting(ctx, db, settings.SiteName, "Again"); err != nil {
		t.Fatal(err)
	}
	if err := store.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if snap := store.Snapshot(ctx); snap.Revision() != 2 || snap.String(settings.SiteName) != "Again" {
		t.Errorf("after Reload: revision %d, name %q", snap.Revision(), snap.String(settings.SiteName))
	}
	// A reload of the same revision changes nothing.
	if err := store.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if changes != 2 {
		t.Errorf("OnChange calls after two new revisions and a reload = %d, want 2", changes)
	}

	// A failed check keeps the current snapshot.
	cur := store.Snapshot(ctx)
	db.Close()
	c.t = c.t.Add(settings.RevisionCheckInterval)
	if store.Snapshot(ctx) != cur {
		t.Error("a failed check replaced the snapshot")
	}
}

func TestStoreConcurrentSnapshot(t *testing.T) {
	store, db, c := newStore(t)
	if _, ok, err := models.AdvanceSettingsRevision(ctx, db, 0); !ok || err != nil {
		t.Fatalf("advance = %v, %v", ok, err)
	}
	c.t = c.t.Add(settings.RevisionCheckInterval)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if store.Snapshot(ctx) == nil {
				t.Error("nil snapshot")
			}
		})
	}
	wg.Wait()
	if rev := store.Snapshot(ctx).Revision(); rev != 1 {
		t.Errorf("revision after concurrent checks = %d", rev)
	}
}

func TestReadInt(t *testing.T) {
	db := openDB(t)
	if got, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes); err != nil || got != 1<<30 {
		t.Errorf("default = %d, %v", got, err)
	}
	if err := models.SetSetting(ctx, db, settings.UploadMinFreeBytes, "2048"); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes); err != nil || got != 2048 {
		t.Errorf("stored = %d, %v", got, err)
	}
	if err := models.SetSetting(ctx, db, settings.UploadMinFreeBytes, "-1"); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.ReadInt(ctx, db, settings.UploadMinFreeBytes); err != nil || got != 1<<30 {
		t.Errorf("invalid = %d, %v", got, err)
	}
}

func TestKeysFitTheSettingsTable(t *testing.T) {
	db := openDB(t)
	for _, d := range settings.All() {
		if err := models.SetSetting(ctx, db, d.Key, "x"); err != nil {
			t.Errorf("%s: %v", d.Key, err)
		}
	}
}
