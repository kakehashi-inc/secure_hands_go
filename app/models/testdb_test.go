package models_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
)

var ctx = context.Background()

// openDB returns a new database in a private data directory, opened and
// migrated by modules.OpenDB with the schema of the repository.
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
	modules.MigrationsFS = os.DirFS("../..")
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

// mustExec runs a statement and fails the test on error.
func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		t.Fatalf("%s: %v", strings.Join(strings.Fields(query), " "), err)
	}
}

// expectReason fails the test unless err is a trigger rejection with reason.
func expectReason(t *testing.T, err error, reason string) {
	t.Helper()
	if got := models.TriggerReason(err); got != reason {
		t.Errorf("error = %v (reason %q), want trigger reason %q", err, got, reason)
	}
}

// expectCheck fails the test unless err is a CHECK constraint failure.
func expectCheck(t *testing.T, err error) {
	t.Helper()
	if !models.IsCheckViolation(err) {
		t.Errorf("error = %v, want a CHECK constraint failure", err)
	}
}

// count returns the result of a SELECT count(*) query.
func count(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// hex64 returns a 64-character lowercase hex string derived from n.
func hex64(n int) string { return fmt.Sprintf("%064x", n) }

// hex32 returns a 32-character lowercase hex string derived from n.
func hex32(n int) string { return fmt.Sprintf("%032x", n) }

// token returns a 26-character link token derived from n.
func token(n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, 26)
	for i := range b {
		b[i] = alphabet[n%32]
		n /= 32
	}
	return string(b)
}

func ptr[T any](v T) *T { return &v }

// newUser adds an active user with role and returns its id.
func newUser(t *testing.T, db *sql.DB, email, role string) int64 {
	t.Helper()
	u := models.User{
		Email: email, DisplayName: email, PasswordHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		Role: role, Language: "en", Timezone: "UTC", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertUser(ctx, db, &u); err != nil {
		t.Fatalf("InsertUser(%s) = %v", email, err)
	}
	return u.ID
}

// newGroup adds a group named name and returns its id.
func newGroup(t *testing.T, db *sql.DB, name string) int64 {
	t.Helper()
	g := models.Group{Name: name, NameFold: strings.ToLower(name), CreatedAt: 1, UpdatedAt: 1}
	if err := models.InsertGroup(ctx, db, &g); err != nil {
		t.Fatalf("InsertGroup(%s) = %v", name, err)
	}
	return g.ID
}

// newBlob adds a plaintext blob of size bytes on the local backend and
// returns its id.
func newBlob(t *testing.T, db *sql.DB, n int, size int64) int64 {
	t.Helper()
	b := models.Blob{
		StorageBackendID: models.LocalStorageBackendID, ObjectKey: hex32(n), ContentSize: size,
		StoredSize: size, StoredDigest: hex64(n), DigestChunkBytes: 65536, CreatedAt: 1,
	}
	if err := models.InsertBlob(ctx, db, &b); err != nil {
		t.Fatalf("InsertBlob = %v", err)
	}
	return b.ID
}

// sentFile returns a sent plaintext file on blobID owned by the user.
func sentFile(n int, blobID, size, ownerUserID int64) models.File {
	return models.File{
		ShareToken: ptr(token(n)), OwnerUserID: ptr(ownerUserID), UploadedByUserID: ptr(ownerUserID),
		BlobID: blobID, Name: "report.pdf", NameFold: "report.pdf", ContentType: "application/pdf",
		TypeCategory: models.TypeDocument, SizeBytes: size, CreatedAt: 1, UpdatedAt: 1,
	}
}

// newFile adds a sent plaintext file on blobID owned by the user and returns
// its id.
func newFile(t *testing.T, db *sql.DB, n int, blobID, size, ownerUserID int64) int64 {
	t.Helper()
	f := sentFile(n, blobID, size, ownerUserID)
	if err := models.InsertFile(ctx, db, &f); err != nil {
		t.Fatalf("InsertFile = %v", err)
	}
	return f.ID
}

// newFileRequest adds a link owned by the user and returns its id.
func newFileRequest(t *testing.T, db *sql.DB, n int, ownerUserID *int64, ownerGroupID *int64) int64 {
	t.Helper()
	r := models.FileRequest{
		RequestToken: token(n), OwnerUserID: ownerUserID, OwnerGroupID: ownerGroupID,
		Title: "Documents", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := models.InsertFileRequest(ctx, db, &r); err != nil {
		t.Fatalf("InsertFileRequest = %v", err)
	}
	return r.ID
}

// publicKey returns a 65-byte uncompressed point placeholder.
func publicKey(n byte) []byte {
	k := make([]byte, 65)
	k[0], k[1] = 4, n
	return k
}

// wrapped returns a placeholder wrapped key of size bytes.
func wrapped(size int, n byte) []byte {
	b := make([]byte, size)
	b[0] = n
	return b
}

// userUpload returns an open plaintext upload session of the user.
func userUpload(n int, userID int64) models.UploadSession {
	return models.UploadSession{
		PublicID: token(n + 1000), WriteTokenHash: hex64(n + 1000), Kind: models.UploadKindUser,
		UserID: &userID, StorageBackendID: models.LocalStorageBackendID, ObjectKey: hex32(n + 1000),
		Name: "notes.txt", DeclaredContentType: "text/plain", DeclaredSize: 10, ChunkBytes: 10,
		ChunkCount: 1, Status: models.UploadOpen, CreatedAt: 1, LastActivityAt: 1, ExpiresAt: 100,
	}
}
