package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Checks of Maintenance.Verify, in the order they run.
const (
	CheckIntegrity        = "integrity"
	CheckForeignKeys      = "foreign_keys"
	CheckObjects          = "objects"
	CheckOrphanObjects    = "orphan_objects"
	CheckDataKeys         = "data_key_generations"
	CheckStaleUploads     = "stale_uploads"
	CheckSettings         = "settings"
	CheckMultipartUploads = "multipart_uploads"
	CheckSchemaVersion    = "schema_version"
	CheckSecretKey        = "secret_key"
	CheckRefCounts        = "ref_counts"
	CheckGarbageRetries   = "garbage_retries"
	CheckNameFold         = "name_fold"
	CheckDeletedGroups    = "deleted_group_owners"
)

// Statuses of a check of Maintenance.Verify.
const (
	VerifyOK    = "ok"
	VerifyWarn  = "warn"
	VerifyError = "error"
)

// Limits of Maintenance.Verify.
const (
	// VerifyMinAge is how old an object without a blob and a multipart
	// upload without a session must be to be reported, so that the objects
	// and uploads being written are left alone.
	VerifyMinAge = 24 * time.Hour
	// VerifyTempMinAge is how long a temporary file of tmp/uploads without a
	// session must have been left unwritten to be reported.
	VerifyTempMinAge = time.Hour
	// VerifyDetailLimit bounds the details listed per check.
	VerifyDetailLimit = 20
	// GarbageRetryWarning is the number of failed attempts from which a
	// queued deletion is reported.
	GarbageRetryWarning = 3
	// verifyBatch is the number of rows read per query.
	verifyBatch = 500
	// nameFoldBatch is the number of folded names written per transaction.
	nameFoldBatch = 100
)

// VerifyCheck is the result of one check: its status, the number of
// problems found, how many of them --fix repaired, and the details (at
// most VerifyDetailLimit problems, then the number of the others).
type VerifyCheck struct {
	Check   string   `json:"check"`
	Status  string   `json:"status"`
	Count   int64    `json:"count"`
	Fixed   int64    `json:"fixed"`
	Details []string `json:"details"`
}

// VerifyReport is the result of Maintenance.Verify: every check in order
// and the number of checks with the status error.
type VerifyReport struct {
	Checks []VerifyCheck `json:"checks"`
	Errors int           `json:"errors"`
}

// VerifyOptions are the choices of Maintenance.Verify.
type VerifyOptions struct {
	// Fix removes the objects without a blob, the temporary files without
	// a session and the leftover import directories, aborts the multipart
	// uploads without a session and stores the folded names again. No other
	// row of the database changes.
	Fix bool
	// Content reads every object and compares it with the stored digest of
	// its blob.
	Content bool
}

// Maintenance checks the database, the key file and the storages against
// each other and repairs what can be repaired without losing data.
type Maintenance struct {
	files   *Files
	keyring *encryption.Keyring
	now     func() time.Time
}

// NewMaintenance returns the checks of the database and the storages of
// files, with the key file keyring.
func NewMaintenance(files *Files, keyring *encryption.Keyring) *Maintenance {
	return &Maintenance{files: files, keyring: keyring, now: time.Now}
}

// checkBuilder collects the result of one check.
type checkBuilder struct {
	c       VerifyCheck
	omitted int64
}

func newCheck(name string) *checkBuilder {
	return &checkBuilder{c: VerifyCheck{Check: name, Status: VerifyOK, Details: []string{}}}
}

// raise makes status the status of the check unless it already is worse.
func (b *checkBuilder) raise(status string) {
	if b.c.Status == VerifyError || status == VerifyOK || (b.c.Status == VerifyWarn && status == VerifyWarn) {
		return
	}
	b.c.Status = status
}

// detail adds a line to the details, or counts it once the details are
// full.
func (b *checkBuilder) detail(format string, args ...any) {
	if len(b.c.Details) < VerifyDetailLimit {
		b.c.Details = append(b.c.Details, fmt.Sprintf(format, args...))
		return
	}
	b.omitted++
}

// problem counts one problem of status with its detail.
func (b *checkBuilder) problem(status, format string, args ...any) {
	b.c.Count++
	b.raise(status)
	b.detail(format, args...)
}

// fail records that the check could not run to its end because of err.
func (b *checkBuilder) fail(err error) {
	b.raise(VerifyError)
	b.detail("cannot check: %v", err)
}

// done returns the result: a check whose problems were all repaired is ok.
func (b *checkBuilder) done() VerifyCheck {
	if b.omitted > 0 {
		b.c.Details = append(b.c.Details, fmt.Sprintf("and %d more", b.omitted))
	}
	if b.c.Fixed > 0 && b.c.Fixed == b.c.Count && b.c.Status == VerifyWarn {
		b.c.Status = VerifyOK
	}
	return b.c
}

// Verify runs every check in order and returns their results. A check that
// cannot run to its end has the status error and the reason in its
// details; the others still run. It stops only when ctx ends.
func (m *Maintenance) Verify(ctx context.Context, opts VerifyOptions) (VerifyReport, error) {
	checks := []func(context.Context, VerifyOptions) VerifyCheck{
		m.checkIntegrity, m.checkForeignKeys, m.checkObjects, m.checkOrphanObjects, m.checkDataKeys,
		m.checkStaleUploads, m.checkSettings, m.checkMultipartUploads, m.checkSchemaVersion, m.checkSecretKey,
		m.checkRefCounts, m.checkGarbageRetries, m.checkNameFold, m.checkDeletedGroups,
	}
	report := VerifyReport{Checks: make([]VerifyCheck, 0, len(checks))}
	for _, check := range checks {
		c := check(ctx, opts)
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if c.Status == VerifyError {
			report.Errors++
		}
		report.Checks = append(report.Checks, c)
	}
	return report, nil
}

// checkIntegrity runs PRAGMA integrity_check.
func (m *Maintenance) checkIntegrity(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckIntegrity)
	lines, err := models.IntegrityCheck(ctx, m.files.db)
	switch {
	case err != nil:
		b.fail(err)
	case len(lines) != 1 || lines[0] != "ok":
		for _, line := range lines {
			b.problem(VerifyError, "%s", line)
		}
	}
	return b.done()
}

// checkForeignKeys runs PRAGMA foreign_key_check.
func (m *Maintenance) checkForeignKeys(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckForeignKeys)
	rows, err := models.ForeignKeyCheck(ctx, m.files.db)
	if err != nil {
		b.fail(err)
	}
	for _, r := range rows {
		id := "-"
		if r.RowID != nil {
			id = fmt.Sprint(*r.RowID)
		}
		b.problem(VerifyError, "%s row %s refers to a missing row of %s", r.Table, id, r.Parent)
	}
	return b.done()
}

// backendCache opens the storage of each row once.
type backendCache struct {
	m      *Maintenance
	opened map[int64]storage.Backend
	failed map[int64]error
}

func (m *Maintenance) newBackendCache() *backendCache {
	return &backendCache{m: m, opened: map[int64]storage.Backend{}, failed: map[int64]error{}}
}

// get returns the storage of the row id.
func (c *backendCache) get(ctx context.Context, id int64) (storage.Backend, error) {
	if b, ok := c.opened[id]; ok {
		return b, nil
	}
	if err, ok := c.failed[id]; ok {
		return nil, err
	}
	b, err := c.m.files.backends.Get(ctx, id)
	if err != nil {
		err = fmt.Errorf("the storage %d cannot be opened: %w", id, err)
		c.failed[id] = err
		return nil, err
	}
	c.opened[id] = b
	return b, nil
}

// checkObjects checks that the object of every blob exists with its stored
// size and, with Content, that its content matches the stored digest.
func (m *Maintenance) checkObjects(ctx context.Context, opts VerifyOptions) VerifyCheck {
	b := newCheck(CheckObjects)
	backends := m.newBackendCache()
	var after int64
	for {
		blobs, err := models.ListBlobsAfter(ctx, m.files.db, after, verifyBatch)
		if err != nil {
			b.fail(err)
			break
		}
		if len(blobs) == 0 {
			break
		}
		for i := range blobs {
			if ctx.Err() != nil {
				return b.done()
			}
			if msg := m.checkObject(ctx, backends, &blobs[i], opts.Content); msg != "" {
				b.problem(VerifyError, "blob %d (storage %d, object %s): %s", blobs[i].ID,
					blobs[i].StorageBackendID, blobs[i].ObjectKey, msg)
			}
		}
		after = blobs[len(blobs)-1].ID
	}
	return b.done()
}

// checkObject returns what is wrong with the object of blob, or "".
func (m *Maintenance) checkObject(ctx context.Context, backends *backendCache, blob *models.Blob, content bool) string {
	backend, err := backends.get(ctx, blob.StorageBackendID)
	if err != nil {
		return err.Error()
	}
	obj, err := backend.Open(ctx, blob.ObjectKey)
	if errors.Is(err, storage.ErrNotExist) {
		return "the object is missing"
	}
	if err != nil {
		return err.Error()
	}
	defer obj.Close()
	if obj.Size() != blob.StoredSize {
		return fmt.Sprintf("the object has %d bytes, %d expected", obj.Size(), blob.StoredSize)
	}
	if !content {
		return ""
	}
	h := &pieceHasher{size: blob.DigestChunkBytes}
	if _, err := io.Copy(h, obj); err != nil {
		return "cannot read the object: " + err.Error()
	}
	if digest, err := h.digest(); err != nil || digest != blob.StoredDigest {
		return "the content does not match the stored digest"
	}
	return ""
}

// objectLister lists the objects of a storage.
type objectLister interface {
	ListObjects(ctx context.Context, fn func(storage.ObjectInfo) error) error
}

// checkOrphanObjects reports the objects, older than VerifyMinAge, that no
// blob, open or completing upload session or queued deletion of any storage
// backend refers to (objectInUse), and removes them with Fix.
func (m *Maintenance) checkOrphanObjects(ctx context.Context, opts VerifyOptions) VerifyCheck {
	b := newCheck(CheckOrphanObjects)
	rows, err := models.ListStorageBackends(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	cutoff := m.now().Add(-VerifyMinAge)
	backends := m.newBackendCache()
	for i := range rows {
		row := &rows[i]
		backend, err := backends.get(ctx, row.ID)
		if err != nil {
			b.fail(err)
			continue
		}
		lister, ok := backend.(objectLister)
		if !ok {
			continue
		}
		err = lister.ListObjects(ctx, func(info storage.ObjectInfo) error {
			if info.Key == "" || info.Modified.After(cutoff) {
				return nil
			}
			used, err := m.objectInUse(ctx, info.Key)
			if err != nil || used {
				return err
			}
			b.problem(VerifyWarn, "storage %d: %s (%d bytes)", row.ID, info.Name, info.Size)
			if opts.Fix {
				if err := backend.Delete(ctx, info.Key); err != nil {
					b.detail("cannot remove %s: %v", info.Name, err)
				} else {
					b.c.Fixed++
				}
			}
			return nil
		})
		if err != nil {
			b.fail(listError(row.ID, err, "s3:ListBucket"))
		}
	}
	return b.done()
}

// objectInUse reports whether a blob, an open or completing upload session
// or a queued deletion of any storage backend refers to the object key.
// Object keys are 128-bit random values, so a key of another row is the
// same object seen through another row that reaches the same place.
func (m *Maintenance) objectInUse(ctx context.Context, key string) (bool, error) {
	for _, exists := range []func(context.Context, models.Querier, string) (bool, error){
		models.BlobKeyExists, models.UploadKeyActive, models.StorageGarbageKeyExists,
	} {
		if used, err := exists(ctx, m.files.db, key); err != nil || used {
			return used, err
		}
	}
	return false, nil
}

// listError describes a failed listing of the storage backendID; an access
// denial names the permission perm.
func listError(backendID int64, err error, perm string) error {
	if storage.IsAccessDenied(err) {
		return fmt.Errorf("storage %d: access denied: grant %s", backendID, perm)
	}
	return fmt.Errorf("storage %d: %w", backendID, err)
}

// checkDataKeys reports the blobs whose data key is wrapped with a key
// generation that secret.key does not hold.
func (m *Maintenance) checkDataKeys(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckDataKeys)
	gens, err := models.ListBlobKEKIDs(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	held := m.keyring.Generations()
	slices.Sort(gens)
	for _, gen := range gens {
		if gen > 0 && gen <= 1<<31-1 && slices.Contains(held, uint32(gen)) {
			continue
		}
		n, err := models.CountBlobsOfKEK(ctx, m.files.db, gen)
		if err != nil {
			b.fail(err)
			continue
		}
		b.c.Count += n
		b.raise(VerifyError)
		b.detail("key generation %d: %d blobs", gen, n)
	}
	return b.done()
}

// checkStaleUploads reports the open upload sessions past their expiry
// (the running server expires them), the temporary files of tmp/uploads
// that belong to no open or completing session and were not written for
// VerifyTempMinAge, and the import directories left in tmp; Fix removes
// the files and the directories.
func (m *Maintenance) checkStaleUploads(ctx context.Context, opts VerifyOptions) VerifyCheck {
	b := newCheck(CheckStaleUploads)
	now := m.now()
	expired, err := models.CountExpiredUploads(ctx, m.files.db, now.Unix())
	if err != nil {
		b.fail(err)
	} else if expired > 0 {
		b.c.Count += expired
		b.raise(VerifyWarn)
		b.detail("%d open upload sessions are past their expiry; the server expires them while it runs", expired)
	}
	store := m.files.store
	active, err := models.ListActiveUploadPublicIDs(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	names, err := store.ListUploads()
	if err != nil {
		b.fail(err)
	}
	for _, name := range names {
		if slices.Contains(active, tempSession(name)) {
			continue
		}
		fi, err := store.StatUpload(name)
		if err != nil || fi.ModTime().After(now.Add(-VerifyTempMinAge)) {
			continue
		}
		b.problem(VerifyWarn, "%s/%s (%d bytes)", storage.UploadsDir, name, fi.Size())
		if opts.Fix {
			if err := store.RemoveUpload(name); err != nil {
				b.detail("cannot remove %s: %v", name, err)
			} else {
				b.c.Fixed++
			}
		}
	}
	imports, err := store.ListImports()
	if err != nil {
		b.fail(err)
	}
	for _, name := range imports {
		b.problem(VerifyWarn, "tmp/%s", name)
		if opts.Fix {
			if err := store.RemoveImport(name); err != nil {
				b.detail("cannot remove %s: %v", name, err)
			} else {
				b.c.Fixed++
			}
		}
	}
	return b.done()
}

// checkSettings reports the saved settings that are unknown or fail their
// definition, and the rules between settings that the saved values break.
func (m *Maintenance) checkSettings(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckSettings)
	snap, err := settings.Load(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	for _, p := range snap.Problems() {
		status := VerifyError
		if p.Unknown {
			status = VerifyWarn
		}
		b.problem(status, "%s", p.Message())
	}
	if _, err := settings.Prepare(snap, nil, nil); err != nil {
		var ve *settings.ValidationError
		if !errors.As(err, &ve) {
			b.fail(err)
			return b.done()
		}
		for _, fe := range ve.Errors {
			b.problem(VerifyError, "%s", fe.Error())
		}
	}
	return b.done()
}

// checkMultipartUploads reports the multipart uploads of the S3 storages,
// started more than VerifyMinAge ago, that no open or completing session of
// any storage backend has, and aborts them with Fix.
func (m *Maintenance) checkMultipartUploads(ctx context.Context, opts VerifyOptions) VerifyCheck {
	b := newCheck(CheckMultipartUploads)
	rows, err := models.ListStorageBackends(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	cutoff := m.now().Add(-VerifyMinAge)
	for i := range rows {
		row := &rows[i]
		if row.Kind != models.StorageKindS3 {
			continue
		}
		s3, err := m.files.backends.S3(ctx, row.ID)
		if err != nil {
			b.fail(fmt.Errorf("the storage %d cannot be opened: %w", row.ID, err))
			continue
		}
		err = s3.ListMultiparts(ctx, func(u storage.MultipartInfo) error {
			if u.Initiated.After(cutoff) {
				return nil
			}
			active, err := models.UploadMultipartActive(ctx, m.files.db, u.UploadID)
			if err != nil || active {
				return err
			}
			b.problem(VerifyWarn, "storage %d: %s (started %s)", row.ID, u.Name, i18n.NewUTCTime(u.Initiated))
			if opts.Fix {
				if err := s3.AbortMultipartByName(ctx, u.Name, u.UploadID); err != nil {
					b.detail("cannot abort %s: %v", u.Name, err)
				} else {
					b.c.Fixed++
				}
			}
			return nil
		})
		if err != nil {
			b.fail(listError(row.ID, err, "s3:ListBucketMultipartUploads"))
		}
	}
	return b.done()
}

// checkSchemaVersion checks that the database has the version of the last
// embedded migration.
func (m *Maintenance) checkSchemaVersion(context.Context, VerifyOptions) VerifyCheck {
	b := newCheck(CheckSchemaVersion)
	version, err := modules.SchemaVersion(m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	latest, err := modules.LatestSchemaVersion()
	if err != nil {
		b.fail(err)
		return b.done()
	}
	if version != latest {
		b.problem(VerifyError, "the database has version %d, this executable %d", version, latest)
	} else {
		b.detail("version %d", version)
	}
	return b.done()
}

// checkSecretKey checks secret.key against the database (the key ring
// identifier, the key canary and the generations in use) and warns about a
// key rotation that did not finish.
func (m *Maintenance) checkSecretKey(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckSecretKey)
	if err := encryption.VerifyDatabase(ctx, m.files.db, m.keyring); err != nil {
		b.problem(VerifyError, "%v", err)
	}
	if len(m.keyring.Generations()) > 1 {
		b.problem(VerifyWarn, "key rotation is not finished; run key rotate again")
	}
	return b.done()
}

// checkRefCounts reports the blobs whose ref_count differs from the number
// of the files that point to them.
func (m *Maintenance) checkRefCounts(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckRefCounts)
	rows, err := models.ListBlobRefMismatches(ctx, m.files.db)
	if err != nil {
		b.fail(err)
	}
	for _, r := range rows {
		b.problem(VerifyError, "blob %d: ref_count %d, %d files", r.ID, r.RefCount, r.Files)
	}
	return b.done()
}

// checkGarbageRetries reports the queued deletions that failed at least
// GarbageRetryWarning times.
func (m *Maintenance) checkGarbageRetries(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckGarbageRetries)
	rows, err := models.ListRetriedStorageGarbage(ctx, m.files.db, GarbageRetryWarning)
	if err != nil {
		b.fail(err)
	}
	for _, g := range rows {
		since := "-"
		if g.FirstFailedAt != nil {
			since = i18n.NewUTCTime(time.Unix(*g.FirstFailedAt, 0)).String()
		}
		last := ""
		if g.LastError != nil {
			last = *g.LastError
		}
		b.problem(VerifyWarn, "storage %d, object %s (%s): %d attempts, failing since %s: %s",
			g.StorageBackendID, g.ObjectKey, g.Reason, g.Attempts, since, last)
	}
	return b.done()
}

// checkNameFold reports the files whose name_fold is not the folded form
// of their name, and stores it again with Fix, nameFoldBatch files per
// transaction, without changing their row version.
func (m *Maintenance) checkNameFold(ctx context.Context, opts VerifyOptions) VerifyCheck {
	b := newCheck(CheckNameFold)
	var wrong []models.FileNameFold
	var after int64
	for {
		rows, err := models.ListFileNameFolds(ctx, m.files.db, after, verifyBatch)
		if err != nil {
			b.fail(err)
			break
		}
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			if FoldName(r.Name) != r.NameFold {
				b.problem(VerifyWarn, "file %d", r.ID)
				wrong = append(wrong, r)
			}
		}
		after = rows[len(rows)-1].ID
	}
	if !opts.Fix {
		return b.done()
	}
	for chunk := range slices.Chunk(wrong, nameFoldBatch) {
		var fixed int64
		err := inTx(ctx, m.files.db, func(tx *sql.Tx) error {
			fixed = 0
			for _, r := range chunk {
				ok, err := models.SetFileNameFold(ctx, tx, r.ID, r.Name, FoldName(r.Name))
				if err != nil {
					return err
				}
				if ok {
					fixed++
				}
			}
			return nil
		})
		if err != nil {
			b.detail("cannot store the folded names: %v", err)
			break
		}
		b.c.Fixed += fixed
	}
	return b.done()
}

// checkDeletedGroups reports the files and links that are not deleted and
// belong to a deleted group, as a database restored from a backup can
// have.
func (m *Maintenance) checkDeletedGroups(ctx context.Context, _ VerifyOptions) VerifyCheck {
	b := newCheck(CheckDeletedGroups)
	files, err := models.CountDeletedGroupFiles(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	links, err := models.CountDeletedGroupFileRequests(ctx, m.files.db)
	if err != nil {
		b.fail(err)
		return b.done()
	}
	if files > 0 {
		b.c.Count += files
		b.raise(VerifyError)
		b.detail("%d files of deleted groups", files)
	}
	if links > 0 {
		b.c.Count += links
		b.raise(VerifyError)
		b.detail("%d file requests of deleted groups", links)
	}
	return b.done()
}
