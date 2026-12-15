package services

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
	"secure_hands/app/modules/storage"
)

// Audit of the storage backends.
const (
	// ActionStorageSet is the audit action of a change of the upload
	// target; details backend_id, kind, created and changed.
	ActionStorageSet = "storage.set"
	// ActionStorageUpdate is the audit action of a change of the options
	// or the secret of a row; details changed.
	ActionStorageUpdate = "storage.update"
	// ActionStorageDelete is the audit action of the removal of a row;
	// details kind and name.
	ActionStorageDelete = "storage.delete"
	// TargetStorageBackend is the target type of a row of
	// storage_backends.
	TargetStorageBackend = "storage_backend"
)

// Limits of the storage backends.
const (
	// MaxStorageNameLength is the longest name of a row of
	// storage_backends, in characters.
	MaxStorageNameLength = 64
	// storageNamePrefix starts the default name of a new S3 row, followed
	// by its id.
	storageNamePrefix = "s3-"
	// StorageCheckTimeout bounds a whole connection check.
	StorageCheckTimeout = 2 * time.Minute
)

// errStorageChanged answers a change of a row of storage_backends that
// another change overtook between its check and its transaction.
var errStorageChanged = NewError(CodeStateConflict, "the storage changed meanwhile")

// StorageLocationInput is the location of an S3 row in a request body.
type StorageLocationInput struct {
	Endpoint  Optional[string] `json:"endpoint"`
	AllowHTTP Optional[bool]   `json:"allow_http"`
	Bucket    Optional[string] `json:"bucket"`
	Prefix    Optional[string] `json:"prefix"`
}

// StorageOptionsInput is the options of an S3 row in a request body.
type StorageOptionsInput struct {
	Region      Optional[string] `json:"region"`
	PathStyle   Optional[bool]   `json:"path_style"`
	AccessKeyID Optional[string] `json:"access_key_id"`
	CAFile      Optional[string] `json:"ca_file"`
	Delivery    Optional[string] `json:"delivery"`
	Checksum    Optional[string] `json:"checksum"`
}

// StorageTarget is the body of PUT /system/storage and POST
// /system/storage/test: an existing row (BackendID), or the kind with the
// members of a row (Kind).
type StorageTarget struct {
	BackendID Optional[int64]                `json:"backend_id"`
	Kind      Optional[string]               `json:"kind"`
	Name      Optional[string]               `json:"name"`
	Location  Optional[StorageLocationInput] `json:"location"`
	Options   Optional[StorageOptionsInput]  `json:"options"`
	Secret    Optional[string]               `json:"secret"`
	Reauth    *Reauth                        `json:"reauth"`
}

// StorageUpdate is the body of PATCH /system/storage/{id}: the options to
// change and the secret (null clears it).
type StorageUpdate struct {
	Options Optional[StorageOptionsInput] `json:"options"`
	Secret  Optional[string]              `json:"secret"`
	Reauth  *Reauth                       `json:"reauth"`
}

// StorageBackend is a row of storage_backends in the answers of the API:
// the secret is never shown, only whether it is set. Location and Options
// are empty objects for the local storage.
type StorageBackend struct {
	ID             int64  `json:"id"`
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	IsUploadTarget bool   `json:"is_upload_target"`
	Location       any    `json:"location"`
	Options        any    `json:"options"`
	SecretSet      bool   `json:"secret_set"`
	BlobCount      int64  `json:"blob_count"`
	StoredBytes    int64  `json:"stored_bytes"`
}

// StorageBackends is the answer of GET /system/storage.
type StorageBackends struct {
	Items []StorageBackend `json:"items"`
}

// StorageTestResult is the answer of POST /system/storage/test: the steps
// of the connection check, up to the first one that failed.
type StorageTestResult struct {
	OK    bool                  `json:"ok"`
	Steps []storage.CheckResult `json:"steps"`
}

// Storage manages the storage backends: their status, the connection
// check, the change of the upload target and the change of the options and
// the secret of a row. Every operation is for administrators; the changes
// need a re-authentication and a successful connection check.
type Storage struct {
	files *Files
	// check runs the connection check of cfg; storage.S3.Check through
	// NewS3 unless replaced.
	check func(ctx context.Context, cfg storage.S3Config) ([]storage.CheckResult, bool)
}

// NewStorage returns the management of the storage backends of files.
func NewStorage(files *Files) *Storage {
	return &Storage{files: files, check: CheckS3}
}

// CheckS3 runs the connection check (storage.S3.Check) of cfg within
// StorageCheckTimeout. A configuration that cannot be opened fails at the
// first step with the reason.
func CheckS3(ctx context.Context, cfg storage.S3Config) ([]storage.CheckResult, bool) {
	ctx, cancel := context.WithTimeout(ctx, StorageCheckTimeout)
	defer cancel()
	s, err := storage.NewS3(ctx, cfg)
	if err != nil {
		return []storage.CheckResult{{Step: storage.CheckPutObject, Message: err.Error()}}, false
	}
	defer s.Close()
	return s.Check(ctx)
}

// Status returns every row of storage_backends with the number and the
// stored size of its blobs.
func (s *Storage) Status(ctx context.Context, actor *Actor) (StorageBackends, error) {
	if err := RequireAdmin(actor); err != nil {
		return StorageBackends{}, err
	}
	rows, err := models.ListStorageBackends(ctx, s.files.db)
	if err != nil {
		return StorageBackends{}, err
	}
	usage, err := models.ListBlobUsageByBackend(ctx, s.files.db)
	if err != nil {
		return StorageBackends{}, err
	}
	out := StorageBackends{Items: make([]StorageBackend, 0, len(rows))}
	for i := range rows {
		item, err := storageView(&rows[i], usage[rows[i].ID])
		if err != nil {
			return StorageBackends{}, err
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// storageView returns the API form of row with its usage.
func storageView(row *models.StorageBackend, usage models.BlobUsage) (StorageBackend, error) {
	v := StorageBackend{ID: row.ID, Kind: row.Kind, Name: row.Name, IsUploadTarget: row.IsUploadTarget,
		Location: struct{}{}, Options: struct{}{}, SecretSet: row.SecretEnc != nil,
		BlobCount: usage.Count, StoredBytes: usage.Bytes}
	if row.Kind != models.StorageKindS3 {
		return v, nil
	}
	loc, err := storage.ParseLocation(row.Location)
	if err != nil {
		return v, err
	}
	opts, err := storage.ParseOptions(row.Options)
	if err != nil {
		return v, err
	}
	v.Location, v.Options = loc, opts
	return v, nil
}

// Test runs the connection check of in and saves nothing. The local
// storage passes without steps.
func (s *Storage) Test(ctx context.Context, actor *Actor, in StorageTarget) (StorageTestResult, error) {
	if err := RequireAdmin(actor); err != nil {
		return StorageTestResult{}, err
	}
	change, err := PlanStorage(ctx, s.files.db, s.files.keyring, in)
	if err != nil {
		return StorageTestResult{}, err
	}
	if err := s.files.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return StorageTestResult{}, err
	}
	steps, ok := s.checkChange(ctx, &change)
	return StorageTestResult{OK: ok, Steps: steps}, nil
}

// checkChange runs the connection check of change: none for the local
// storage.
func (s *Storage) checkChange(ctx context.Context, change *StorageChange) ([]storage.CheckResult, bool) {
	if change.Kind != models.StorageKindS3 {
		return []storage.CheckResult{}, true
	}
	return s.check(ctx, change.Config)
}

// checkFailed returns the storage_unavailable error of a connection check
// that failed, with the steps in params.steps.
func checkFailed(steps []storage.CheckResult) *Error {
	e := NewError(CodeStorageUnavailable, "the connection check of the storage failed")
	e.Params["steps"] = steps
	return e
}

// Set makes in the upload target (PlanStorage), once its connection check
// passed: a failed check is storage_unavailable with params.steps and saves
// nothing. It is audited as storage.set.
func (s *Storage) Set(ctx context.Context, actor *Actor, in StorageTarget) (StorageBackend, error) {
	if err := RequireAdmin(actor); err != nil {
		return StorageBackend{}, err
	}
	change, err := PlanStorage(ctx, s.files.db, s.files.keyring, in)
	if err != nil {
		return StorageBackend{}, err
	}
	if err := s.files.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return StorageBackend{}, err
	}
	if steps, ok := s.checkChange(ctx, &change); !ok {
		return StorageBackend{}, checkFailed(steps)
	}
	var row models.StorageBackend
	err = s.files.audit.inTx(ctx, s.files.db, func(tx *sql.Tx, audit *auditBatch) error {
		if !actor.Local {
			if err := requireAdminIn(ctx, tx, actor); err != nil {
				return err
			}
		}
		if err := change.Recheck(ctx, tx); err != nil {
			return err
		}
		row, err = change.Apply(ctx, tx, s.files.keyring, s.files.now().Unix())
		if err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, change.AuditEvent(row.ID))
	})
	if err != nil {
		return StorageBackend{}, err
	}
	change.warnOverlapping(row.ID)
	return s.view(ctx, &row)
}

// view returns the API form of row with its current usage.
func (s *Storage) view(ctx context.Context, row *models.StorageBackend) (StorageBackend, error) {
	usage, err := models.ListBlobUsageByBackend(ctx, s.files.db)
	if err != nil {
		return StorageBackend{}, err
	}
	return storageView(row, usage[row.ID])
}

// Update changes the options and the secret of the S3 row id, once the
// connection check of the result passed (a failure is storage_unavailable
// with params.steps and saves nothing). Omitted options and an omitted
// secret are kept; a null secret clears it, with the access key ID, for
// the standard credential chain. The local row has nothing to change
// (validation_failed). It is audited as storage.update with the names of
// the changed members.
func (s *Storage) Update(ctx context.Context, actor *Actor, id int64, in StorageUpdate) (StorageBackend, error) {
	if err := RequireAdmin(actor); err != nil {
		return StorageBackend{}, err
	}
	row, err := models.GetStorageBackend(ctx, s.files.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return StorageBackend{}, ErrNotFound
	}
	if err != nil {
		return StorageBackend{}, err
	}
	cfg, changed, err := planUpdate(&row, s.files.keyring, in)
	if err != nil {
		return StorageBackend{}, err
	}
	if err := s.files.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return StorageBackend{}, err
	}
	options, err := storage.MarshalOptions(cfg.Options)
	if err != nil {
		return StorageBackend{}, err
	}
	if steps, ok := s.check(ctx, cfg); !ok {
		return StorageBackend{}, checkFailed(steps)
	}
	err = s.files.audit.inTx(ctx, s.files.db, func(tx *sql.Tx, audit *auditBatch) error {
		if !actor.Local {
			if err := requireAdminIn(ctx, tx, actor); err != nil {
				return err
			}
		}
		current, err := models.GetStorageBackend(ctx, tx, id)
		if err != nil {
			return err
		}
		if current.Options != row.Options || !slices.Equal(current.SecretEnc, row.SecretEnc) {
			return errStorageChanged
		}
		secret, err := sealStorageSecret(ctx, tx, s.files.keyring, id, cfg.Secret)
		if err != nil {
			return err
		}
		at := s.files.now().Unix()
		if err := models.UpdateStorageBackendConfig(ctx, tx, id, options, secret, at); err != nil {
			return err
		}
		row.Options, row.SecretEnc, row.UpdatedAt = options, secret, &at
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionStorageUpdate, TargetType: TargetStorageBackend,
			TargetID: id, Details: map[string]any{"changed": changed}})
	})
	if err != nil {
		return StorageBackend{}, err
	}
	return s.view(ctx, &row)
}

// planUpdate returns the configuration of the S3 row after in and the
// names of the members it changes (options.<key> and secret).
func planUpdate(row *models.StorageBackend, keyring *encryption.Keyring, in StorageUpdate) (storage.S3Config, []string, error) {
	var errs []FieldError
	if row.Kind != models.StorageKindS3 {
		if in.Options.Set {
			errs = append(errs, Field("options", RuleNotAllowed))
		}
		if in.Secret.Set {
			errs = append(errs, Field("secret", RuleNotAllowed))
		}
		if len(errs) == 0 {
			errs = append(errs, Field("options", RuleRequired))
		}
		return storage.S3Config{}, nil, Invalid(errs...)
	}
	cfg, err := S3ConfigOf(row, keyring)
	if err != nil {
		return cfg, nil, err
	}
	errs = append(errs, notNullable(nullMember{"options", in.Options.Null})...)
	input := s3Input(nil, &in.Options.Value, &errs)
	opts, problems := storage.NormalizeS3Options(input, cfg.Options, cfg.Location)
	errs = append(errs, problemErrors(problems)...)
	secret := cfg.Secret
	switch {
	case in.Secret.Null:
		secret = ""
		if !in.Options.Value.AccessKeyID.Set {
			opts.AccessKeyID = ""
		}
	case in.Secret.Set:
		secret = in.Secret.Value
	}
	if len(errs) == 0 {
		errs = append(errs, problemErrors(storage.CheckS3Secret(opts, secret))...)
	}
	if len(errs) > 0 {
		return cfg, nil, Invalid(errs...)
	}
	changed := changedOptions(cfg.Options, opts)
	if secret != cfg.Secret {
		changed = append(changed, "secret")
	}
	cfg.Options, cfg.Secret = opts, secret
	return cfg, changed, nil
}

// s3Input returns the members of loc and opts (either may be nil) as a
// storage.S3Input; a null member is not_nullable.
func s3Input(loc *StorageLocationInput, opts *StorageOptionsInput, errs *[]FieldError) storage.S3Input {
	var in storage.S3Input
	if loc != nil {
		in.Endpoint = given(loc.Endpoint, "location.endpoint", errs)
		in.AllowHTTP = given(loc.AllowHTTP, "location.allow_http", errs)
		in.Bucket = given(loc.Bucket, "location.bucket", errs)
		in.Prefix = given(loc.Prefix, "location.prefix", errs)
	}
	if opts != nil {
		in.Region = given(opts.Region, "options.region", errs)
		in.PathStyle = given(opts.PathStyle, "options.path_style", errs)
		in.AccessKeyID = given(opts.AccessKeyID, "options.access_key_id", errs)
		in.CAFile = given(opts.CAFile, "options.ca_file", errs)
		in.Delivery = given(opts.Delivery, "options.delivery", errs)
		in.Checksum = given(opts.Checksum, "options.checksum", errs)
	}
	return in
}

// given returns the value of o, or nil when it is absent; null is added to
// errs as not_nullable of field.
func given[T any](o Optional[T], field string, errs *[]FieldError) *T {
	if o.Null {
		*errs = append(*errs, Field(field, RuleNotNullable))
	}
	if !o.Present() {
		return nil
	}
	v := o.Value
	return &v
}

// problemErrors returns problems as the entries of validation_failed.
func problemErrors(problems []storage.ConfigProblem) []FieldError {
	errs := make([]FieldError, 0, len(problems))
	for _, p := range problems {
		errs = append(errs, Field(p.Field, p.Rule))
	}
	return errs
}

// changedOptions returns the names (options.<key>) of the options that
// differ between a and b.
func changedOptions(a, b storage.S3Options) []string {
	changed := []string{}
	add := func(differ bool, key string) {
		if differ {
			changed = append(changed, "options."+key)
		}
	}
	add(a.Region != b.Region, "region")
	add(a.PathStyle != b.PathStyle, "path_style")
	add(a.AccessKeyID != b.AccessKeyID, "access_key_id")
	add(a.CAFile != b.CAFile, "ca_file")
	add(a.Delivery != b.Delivery, "delivery")
	add(a.Checksum != b.Checksum, "checksum")
	return changed
}

// StorageChange is a checked change of the upload target: an existing row
// (Row, with new options and secret for an S3 row given again by its
// location), or a new S3 row.
type StorageChange struct {
	// Kind is local or s3.
	Kind string
	// Row is the existing row that becomes the upload target; nil for a
	// new row.
	Row *models.StorageBackend
	// Name is the name of a new row.
	Name string
	// Config is the configuration of the S3 row after the change.
	Config storage.S3Config
	// Changed are the names of the members of an existing row that the
	// change sets anew (options.<key> and secret).
	Changed []string
	// Overlapping are the IDs of the S3 rows whose location overlaps the
	// one of a new row at another endpoint (storage.OverlapsAtOtherEndpoint).
	Overlapping []int64
	location    string
	options     string
}

// PlanStorage checks in against the rows of q and returns the change it
// asks for. BackendID designates an existing row as it is. Kind local is
// the local row. Kind s3 with the location of an existing row updates its
// options and secret (an omitted secret is kept); another location is a
// new row named Name (s3-<id> by default), with an omitted secret meaning
// the standard credential chain. A location whose prefix nests in the
// prefix of another row of the same endpoint and bucket, or the reverse,
// is refused, as is a name already used. Invalid members are
// validation_failed. keyring opens the secret of an existing S3 row.
func PlanStorage(ctx context.Context, q models.Querier, keyring *encryption.Keyring, in StorageTarget) (StorageChange, error) {
	var errs []FieldError
	errs = append(errs, notNullable(nullMember{"backend_id", in.BackendID.Null}, nullMember{"kind", in.Kind.Null},
		nullMember{"name", in.Name.Null}, nullMember{"location", in.Location.Null}, nullMember{"options", in.Options.Null},
		nullMember{"secret", in.Secret.Null})...)
	if len(errs) > 0 {
		return StorageChange{}, Invalid(errs...)
	}
	if in.BackendID.Set {
		for _, m := range []presentMember{{"kind", in.Kind.Set}, {"name", in.Name.Set}, {"location", in.Location.Set},
			{"options", in.Options.Set}, {"secret", in.Secret.Set}} {
			if m.present {
				errs = append(errs, Field(m.name, RuleNotAllowed))
			}
		}
		if len(errs) > 0 {
			return StorageChange{}, Invalid(errs...)
		}
		return planExisting(ctx, q, keyring, in.BackendID.Value)
	}
	switch in.Kind.Value {
	case "":
		return StorageChange{}, Invalid(Field("kind", RuleRequired))
	case models.StorageKindLocal:
		for _, m := range []presentMember{{"name", in.Name.Set}, {"location", in.Location.Set},
			{"options", in.Options.Set}, {"secret", in.Secret.Set}} {
			if m.present {
				errs = append(errs, Field(m.name, RuleNotAllowed))
			}
		}
		if len(errs) > 0 {
			return StorageChange{}, Invalid(errs...)
		}
		return planExisting(ctx, q, keyring, models.LocalStorageBackendID)
	case models.StorageKindS3:
		return planS3(ctx, q, keyring, in)
	}
	return StorageChange{}, Invalid(Field("kind", RuleInvalidFormat))
}

// planExisting returns the change that makes the row id the upload target
// as it is; a row that does not exist is validation_failed of backend_id.
func planExisting(ctx context.Context, q models.Querier, keyring *encryption.Keyring, id int64) (StorageChange, error) {
	row, err := models.GetStorageBackend(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) {
		return StorageChange{}, Invalid(Field("backend_id", RuleNotAllowed))
	}
	if err != nil {
		return StorageChange{}, err
	}
	change := StorageChange{Kind: row.Kind, Row: &row, Changed: []string{}, location: row.Location, options: row.Options}
	if row.Kind == models.StorageKindS3 {
		if change.Config, err = S3ConfigOf(&row, keyring); err != nil {
			return StorageChange{}, err
		}
	}
	return change, nil
}

// planS3 returns the change of the S3 members of in (PlanStorage).
func planS3(ctx context.Context, q models.Querier, keyring *encryption.Keyring, in StorageTarget) (StorageChange, error) {
	var errs []FieldError
	if !in.Location.Set {
		errs = append(errs, Field("location.bucket", RuleRequired))
	}
	input := s3Input(&in.Location.Value, &in.Options.Value, &errs)
	loc, problems := storage.NormalizeS3Location(input)
	errs = append(errs, problemErrors(problems)...)
	if len(errs) > 0 {
		return StorageChange{}, Invalid(errs...)
	}
	location, err := storage.MarshalLocation(loc)
	if err != nil {
		return StorageChange{}, err
	}
	change := StorageChange{Kind: models.StorageKindS3, location: location}
	var base storage.S3Options
	secret := ""
	row, err := models.GetStorageBackendByLocation(ctx, q, models.StorageKindS3, location)
	switch {
	case err == nil:
		cfg, err := S3ConfigOf(&row, keyring)
		if err != nil {
			return StorageChange{}, err
		}
		change.Row, base, secret = &row, cfg.Options, cfg.Secret
		if in.Name.Set && in.Name.Value != row.Name {
			errs = append(errs, Field("name", RuleNotAllowed))
		}
	case errors.Is(err, sql.ErrNoRows):
		if change.Name, err = newStorageName(ctx, q, in.Name, &errs); err != nil {
			return StorageChange{}, err
		}
		if change.Overlapping, err = checkNested(ctx, q, loc, &errs); err != nil {
			return StorageChange{}, err
		}
	default:
		return StorageChange{}, err
	}
	opts, problems := storage.NormalizeS3Options(input, base, loc)
	errs = append(errs, problemErrors(problems)...)
	if in.Secret.Set {
		secret = in.Secret.Value
	}
	if len(errs) == 0 {
		errs = append(errs, problemErrors(storage.CheckS3Secret(opts, secret))...)
	}
	if len(errs) > 0 {
		return StorageChange{}, Invalid(errs...)
	}
	if change.options, err = storage.MarshalOptions(opts); err != nil {
		return StorageChange{}, err
	}
	change.Changed = []string{}
	if change.Row != nil {
		change.Changed = changedOptions(base, opts)
		if in.Secret.Set && in.Secret.Value != secretOf(keyring, change.Row) {
			change.Changed = append(change.Changed, "secret")
		}
	}
	change.Config = storage.S3Config{Location: loc, Options: opts, Secret: secret}
	return change, nil
}

// secretOf returns the secret of the S3 row, or "" when it has none or it
// cannot be opened.
func secretOf(keyring *encryption.Keyring, row *models.StorageBackend) string {
	cfg, err := S3ConfigOf(row, keyring)
	if err != nil {
		return ""
	}
	return cfg.Secret
}

// newStorageName returns the name of a new S3 row: the given one, checked,
// or s3-<the next id>.
func newStorageName(ctx context.Context, q models.Querier, name Optional[string], errs *[]FieldError) (string, error) {
	if !name.Set {
		id, err := models.NextStorageBackendID(ctx, q)
		return storageNamePrefix + strconv.FormatInt(id, 10), err
	}
	n := utf8.RuneCountInString(name.Value)
	switch {
	case n == 0:
		*errs = append(*errs, FieldLimit("name", RuleTooShort, 1))
		return "", nil
	case n > MaxStorageNameLength:
		*errs = append(*errs, FieldLimit("name", RuleTooLong, MaxStorageNameLength))
		return "", nil
	case !utf8.ValidString(name.Value) || hasControl(name.Value):
		*errs = append(*errs, Field("name", RuleInvalidFormat))
		return "", nil
	}
	exists, err := models.StorageBackendNameExists(ctx, q, name.Value)
	if exists {
		*errs = append(*errs, Field("name", RuleNotAllowed))
	}
	return name.Value, err
}

// hasControl reports whether s has a control character.
func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7F || (r >= 0x80 && r < 0xA0) {
			return true
		}
	}
	return false
}

// checkNested adds a not_allowed entry of location.prefix to errs when loc
// nests in the location of an S3 row of q (storage.Nested), and returns the
// IDs of the S3 rows of q whose location overlaps loc at another endpoint
// (storage.OverlapsAtOtherEndpoint).
func checkNested(ctx context.Context, q models.Querier, loc storage.S3Location, errs *[]FieldError) ([]int64, error) {
	rows, err := models.ListStorageBackends(ctx, q)
	if err != nil {
		return nil, err
	}
	nested := false
	var overlapping []int64
	for i := range rows {
		if rows[i].Kind != models.StorageKindS3 {
			continue
		}
		other, err := storage.ParseLocation(rows[i].Location)
		if err != nil {
			return nil, err
		}
		nested = nested || storage.Nested(loc, other)
		if storage.OverlapsAtOtherEndpoint(loc, other) {
			overlapping = append(overlapping, rows[i].ID)
		}
	}
	if nested {
		*errs = append(*errs, Field("location.prefix", RuleNotAllowed))
	}
	return overlapping, nil
}

// warnOverlapping logs a warning when the new row id overlaps other S3 rows
// at other endpoints (Overlapping): when the endpoints reach one service,
// the rows share their objects.
func (c *StorageChange) warnOverlapping(id int64) {
	if len(c.Overlapping) > 0 {
		slog.Warn("the new S3 storage has the bucket and prefix of another storage at another endpoint; "+
			"if both endpoints reach the same service, keep using only one of the storages",
			"backend", id, "others", c.Overlapping)
	}
}

// Recheck confirms, inside the transaction of q, that the rows did not
// change since the change was planned: the existing row still has its
// options and secret, or no row took the location or the name of the new
// one. Anything else is state_conflict.
func (c *StorageChange) Recheck(ctx context.Context, q models.Querier) error {
	if c.Row != nil {
		row, err := models.GetStorageBackend(ctx, q, c.Row.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return errStorageChanged
		}
		if err != nil {
			return err
		}
		if row.Options != c.Row.Options || !slices.Equal(row.SecretEnc, c.Row.SecretEnc) {
			return errStorageChanged
		}
		return nil
	}
	_, err := models.GetStorageBackendByLocation(ctx, q, c.Kind, c.location)
	if err == nil {
		return errStorageChanged
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var errs []FieldError
	if _, err := checkNested(ctx, q, c.Config.Location, &errs); err != nil {
		return err
	}
	exists, err := models.StorageBackendNameExists(ctx, q, c.Name)
	if err != nil {
		return err
	}
	if exists || len(errs) > 0 {
		return errStorageChanged
	}
	return nil
}

// Apply writes the change in the transaction tx at the time at: a new row
// is inserted, the options and the secret of an existing S3 row are
// replaced, and the row becomes the upload target. The secret is sealed
// with keyring (Keyring.Sync runs first). It returns the row as written.
func (c *StorageChange) Apply(ctx context.Context, tx *sql.Tx, keyring *encryption.Keyring, at int64) (models.StorageBackend, error) {
	if c.Row == nil {
		row := models.StorageBackend{Kind: c.Kind, Name: c.Name, Location: c.location, Options: c.options,
			CreatedAt: at}
		if err := models.InsertStorageBackend(ctx, tx, &row); err != nil {
			return row, err
		}
		c.Row = &row
	} else if c.Kind == models.StorageKindS3 {
		c.Row.Options, c.Row.UpdatedAt = c.options, &at
	}
	row := *c.Row
	if c.Kind == models.StorageKindS3 {
		secret, err := sealStorageSecret(ctx, tx, keyring, row.ID, c.Config.Secret)
		if err != nil {
			return row, err
		}
		if err := models.UpdateStorageBackendConfig(ctx, tx, row.ID, c.options, secret, at); err != nil {
			return row, err
		}
		row.SecretEnc, row.UpdatedAt = secret, &at
	}
	if err := models.SetUploadTargetStorageBackend(ctx, tx, row.ID, at); err != nil {
		return row, err
	}
	row.IsUploadTarget = true
	return row, nil
}

// Unchanged reports whether the change leaves everything as it is: the row
// is the upload target already and nothing is set anew.
func (c *StorageChange) Unchanged() bool {
	return c.Row != nil && c.Row.IsUploadTarget && len(c.Changed) == 0
}

// NewS3Config checks the S3 members of in (kind s3) as those of a new row
// and returns its configuration; invalid members are validation_failed. It
// reads no rows, so it does not compare the location with the rows.
func NewS3Config(in StorageTarget) (storage.S3Config, error) {
	var errs []FieldError
	input := s3Input(&in.Location.Value, &in.Options.Value, &errs)
	loc, problems := storage.NormalizeS3Location(input)
	errs = append(errs, problemErrors(problems)...)
	opts, problems := storage.NormalizeS3Options(input, storage.S3Options{}, loc)
	errs = append(errs, problemErrors(problems)...)
	if len(errs) == 0 {
		errs = append(errs, problemErrors(storage.CheckS3Secret(opts, in.Secret.Value))...)
	}
	if len(errs) > 0 {
		return storage.S3Config{}, Invalid(errs...)
	}
	return storage.S3Config{Location: loc, Options: opts, Secret: in.Secret.Value}, nil
}

// SetupStorage applies change in the transaction tx at the time at
// (Recheck, then Apply), logs the warning of an overlapping new row, and
// returns the row. With audited, it records storage.set by the CLI in local
// mode in audit_logs through tx; it writes no log file.
func SetupStorage(ctx context.Context, tx *sql.Tx, keyring *encryption.Keyring, change *StorageChange, at time.Time, audited bool) (models.StorageBackend, error) {
	if err := change.Recheck(ctx, tx); err != nil {
		return models.StorageBackend{}, err
	}
	row, err := change.Apply(ctx, tx, keyring, at.Unix())
	if err != nil {
		return row, err
	}
	change.warnOverlapping(row.ID)
	if !audited {
		return row, nil
	}
	defaults := settings.Defaults()
	batch := &auditBatch{a: NewAudit(func(context.Context) *settings.Snapshot { return defaults }, nil)}
	return row, batch.add(ctx, tx, LocalActor(), change.AuditEvent(row.ID))
}

// AuditEvent returns the storage.set event of the applied change to the row
// id: its kind, whether the row is new and the members it set anew.
func (c *StorageChange) AuditEvent(id int64) AuditEvent {
	return AuditEvent{Action: ActionStorageSet, TargetType: TargetStorageBackend, TargetID: id,
		Details: map[string]any{"kind": c.Kind, "created": c.Name != "", "changed": c.Changed}}
}

// sealStorageSecret returns the secret of the row id sealed for
// storage_backends.secret_enc, or nil for an empty secret; it runs
// Keyring.Sync in tx first.
func sealStorageSecret(ctx context.Context, tx *sql.Tx, keyring *encryption.Keyring, id int64, secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}
	if keyring == nil {
		return nil, errors.New("the secret of an S3 storage needs secret.key")
	}
	if err := keyring.Sync(ctx, tx); err != nil {
		return nil, err
	}
	return keyring.Seal(encryption.PurposeSettings,
		encryption.ColumnAAD(storageBackendsTable, storageSecretColumn, id), []byte(secret))
}

// Reasons of the state_conflict of Storage.Delete (params.reason).
const (
	// ReasonStorageLocal: the local storage cannot be removed.
	ReasonStorageLocal = "local_storage"
	// ReasonStorageUploadTarget: the upload target cannot be removed.
	ReasonStorageUploadTarget = "upload_target"
	// ReasonStorageInUse: blobs, queued deletions or upload sessions still
	// refer to the row (params.blobs, params.garbage, params.uploads).
	ReasonStorageInUse = "in_use"
)

// Delete removes the row id of storage_backends. The local row, the upload
// target and a row that blobs, storage_garbage rows or upload sessions
// (in any status) refer to stay: state_conflict with params.reason. A row
// that does not exist is not_found. It is audited as storage.delete.
func (s *Storage) Delete(ctx context.Context, actor *Actor, id int64) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	return s.files.audit.inTx(ctx, s.files.db, func(tx *sql.Tx, audit *auditBatch) error {
		if !actor.Local {
			if err := requireAdminIn(ctx, tx, actor); err != nil {
				return err
			}
		}
		row, err := models.GetStorageBackend(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case row.Kind == models.StorageKindLocal:
			return storageConflict(ReasonStorageLocal, "the local storage cannot be deleted")
		case row.IsUploadTarget:
			return storageConflict(ReasonStorageUploadTarget,
				"the storage receives the new uploads: make another storage the upload target first")
		}
		usage, err := models.ListBlobUsageByBackend(ctx, tx)
		if err != nil {
			return err
		}
		garbage, err := models.CountStorageGarbageOfBackend(ctx, tx, id)
		if err != nil {
			return err
		}
		uploads, err := models.CountUploadSessionsOfBackend(ctx, tx, id)
		if err != nil {
			return err
		}
		if blobs := usage[id].Count; blobs > 0 || garbage > 0 || uploads > 0 {
			e := storageConflict(ReasonStorageInUse, "the storage is still in use: "+
				strconv.FormatInt(blobs, 10)+" stored files, "+strconv.FormatInt(garbage, 10)+
				" objects waiting for deletion, "+strconv.FormatInt(uploads, 10)+" upload sessions")
			e.Params["blobs"], e.Params["garbage"], e.Params["uploads"] = blobs, garbage, uploads
			return e
		}
		if err := models.DeleteStorageBackend(ctx, tx, id); err != nil {
			return err
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionStorageDelete, TargetType: TargetStorageBackend,
			TargetID: id, Details: map[string]any{"kind": row.Kind, "name": row.Name}})
	})
}

// storageConflict returns the state_conflict error of Storage.Delete with
// params.reason.
func storageConflict(reason, message string) *Error {
	e := NewError(CodeStateConflict, message)
	e.Params["reason"] = reason
	return e
}
