package cli

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/storage"
)

// Messages of the storage of setup.
const (
	skipCheckWarning   = "the connection check of the S3 storage was skipped: uploads fail until the storage works"
	httpAnswerHint     = "an http endpoint needs the arguments --storage s3 and --s3-allow-http"
	storageRaceMessage = "the storage changed while setup was running; nothing was saved, run setup again"
)

// storageChangeKey names the change of the storage among the changes that
// setup shows.
const storageChangeKey = "storage"

// storageFlags are the arguments that choose the storage of new uploads: the
// local storage, or an S3 compatible service with its settings.
type storageFlags struct {
	Storage       *string `placeholder:"local|s3" help:"Storage of new uploads: local (the blobs directory of the data directory) or s3 (an S3 compatible service)"`
	S3Endpoint    *string `name:"s3-endpoint" placeholder:"URL" help:"Endpoint of the S3 service: an https URL (http needs --s3-allow-http); empty for AWS"`
	S3Region      *string `name:"s3-region" placeholder:"REGION" help:"Region of the bucket (required with --storage s3)"`
	S3Bucket      *string `name:"s3-bucket" placeholder:"BUCKET" help:"Bucket (required with --storage s3)"`
	S3Prefix      *string `name:"s3-prefix" placeholder:"PREFIX" help:"Prefix of the object keys in the bucket"`
	S3PathStyle   *bool   `name:"s3-path-style" negatable:"" help:"Use path-style URLs (default: on with --s3-endpoint, off for AWS)"`
	S3AccessKeyID *string `name:"s3-access-key-id" placeholder:"ID" help:"Access key ID, with --s3-secret-file; without both, the standard AWS credentials are used"`
	S3SecretFile  *string `name:"s3-secret-file" placeholder:"FILE|-" help:"File with the secret access key on its first line (- for the standard input)"`
	S3AllowHTTP   bool    `name:"s3-allow-http" help:"Allow an http endpoint (the traffic to the storage is not encrypted)"`
	S3CAFile      *string `name:"s3-ca-file" placeholder:"FILE" help:"PEM file of CA certificates trusted besides those of the system"`
	S3Delivery    *string `name:"s3-delivery" placeholder:"proxy|redirect" help:"Delivery of downloads: proxy (through the server, default) or redirect (presigned URLs for some downloads)"`
	S3Checksum    *string `name:"s3-checksum" placeholder:"when_required|when_supported" help:"Checksums of the requests: when_required (default) or when_supported"`
}

// s3Flags returns the names of the S3 arguments that are given.
func (s *storageFlags) s3Flags() []string {
	var names []string
	add := func(given bool, name string) {
		if given {
			names = append(names, name)
		}
	}
	add(s.S3Endpoint != nil, "--s3-endpoint")
	add(s.S3Region != nil, "--s3-region")
	add(s.S3Bucket != nil, "--s3-bucket")
	add(s.S3Prefix != nil, "--s3-prefix")
	add(s.S3PathStyle != nil, "--s3-path-style")
	add(s.S3AccessKeyID != nil, "--s3-access-key-id")
	add(s.S3SecretFile != nil, "--s3-secret-file")
	add(s.S3AllowHTTP, "--s3-allow-http")
	add(s.S3CAFile != nil, "--s3-ca-file")
	add(s.S3Delivery != nil, "--s3-delivery")
	add(s.S3Checksum != nil, "--s3-checksum")
	return names
}

// isS3 reports whether --storage s3 is given.
func (s *storageFlags) isS3() bool {
	return s.Storage != nil && *s.Storage == models.StorageKindS3
}

// check validates the storage arguments: --storage is local or s3, the
// other arguments (extra, by name) need --storage s3, --storage s3 needs
// --s3-region and --s3-bucket, and the S3 arguments must be valid, each
// with its reason.
func (s *storageFlags) check(extra ...string) error {
	if s.Storage != nil && *s.Storage != models.StorageKindLocal && *s.Storage != models.StorageKindS3 {
		return argumentErrorf("invalid --storage %q: must be local or s3", *s.Storage)
	}
	if names := append(s.s3Flags(), extra...); len(names) > 0 && !s.isS3() {
		return argumentErrorf("%s require --storage s3", strings.Join(names, ", "))
	}
	if !s.isS3() {
		return nil
	}
	var missing []string
	if s.S3Region == nil {
		missing = append(missing, "--s3-region")
	}
	if s.S3Bucket == nil {
		missing = append(missing, "--s3-bucket")
	}
	if len(missing) > 0 {
		return argumentErrorf("missing required arguments: %s", strings.Join(missing, ", "))
	}
	_, err := s.input()
	return err
}

// input returns the S3 arguments as a storage.S3Input, checked; a relative
// --s3-ca-file is made absolute. Invalid arguments are an ExitError with
// ExitArgument.
func (s *storageFlags) input() (storage.S3Input, error) {
	in := storage.S3Input{Endpoint: s.S3Endpoint, Bucket: s.S3Bucket, Prefix: s.S3Prefix, Region: s.S3Region,
		PathStyle: s.S3PathStyle, AccessKeyID: s.S3AccessKeyID, CAFile: s.S3CAFile, Delivery: s.S3Delivery,
		Checksum: s.S3Checksum}
	if s.S3AllowHTTP {
		in.AllowHTTP = &s.S3AllowHTTP
	}
	if s.S3CAFile != nil && *s.S3CAFile != "" {
		abs, err := filepath.Abs(*s.S3CAFile)
		if err != nil {
			return in, argumentErrorf("invalid --s3-ca-file %q: %v", *s.S3CAFile, err)
		}
		in.CAFile = &abs
	}
	loc, problems := storage.NormalizeS3Location(in)
	_, more := storage.NormalizeS3Options(in, storage.S3Options{}, loc)
	if problems = append(problems, more...); len(problems) > 0 {
		return in, problemError(problems)
	}
	return in, nil
}

// s3ArgNames maps the members of a storage change to their arguments.
var s3ArgNames = map[string]string{
	"location.endpoint": "--s3-endpoint", "location.allow_http": "--s3-allow-http", "location.bucket": "--s3-bucket",
	"location.prefix": "--s3-prefix", "options.region": "--s3-region", "options.path_style": "--s3-path-style",
	"options.access_key_id": "--s3-access-key-id", "options.ca_file": "--s3-ca-file",
	"options.delivery": "--s3-delivery", "options.checksum": "--s3-checksum", "secret": "--s3-secret-file",
}

// target returns the storage change of the arguments (input), reading the
// secret from --s3-secret-file.
func (s *storageFlags) target(env *Env) (services.StorageTarget, error) {
	if !s.isS3() {
		return services.StorageTarget{Kind: services.Value(models.StorageKindLocal)}, nil
	}
	in, err := s.input()
	if err != nil {
		return services.StorageTarget{}, err
	}
	var secret *string
	if s.S3SecretFile != nil {
		v, err := readPasswordFile(env, *s.S3SecretFile)
		if err != nil {
			return services.StorageTarget{}, err
		}
		secret = &v
	}
	return s3Target(in, secret), nil
}

// problemError returns the ExitError with ExitArgument of problems, naming
// the argument of each.
func problemError(problems []storage.ConfigProblem) error {
	parts := make([]string, len(problems))
	for i, p := range problems {
		parts[i] = "invalid " + argName(p.Field) + ": " + p.Message
	}
	return argumentErrorf("%s", strings.Join(parts, "; "))
}

// argName returns the argument of the member field of a storage change.
func argName(field string) string {
	if name, ok := s3ArgNames[field]; ok {
		return name
	}
	return field
}

// s3Target returns the storage change of kind s3 with the given members of
// in and the secret (nil when not given).
func s3Target(in storage.S3Input, secret *string) services.StorageTarget {
	opt := func(p *string) services.Optional[string] {
		if p == nil {
			return services.Optional[string]{}
		}
		return services.Value(*p)
	}
	optBool := func(p *bool) services.Optional[bool] {
		if p == nil {
			return services.Optional[bool]{}
		}
		return services.Value(*p)
	}
	return services.StorageTarget{
		Kind: services.Value(models.StorageKindS3),
		Location: services.Value(services.StorageLocationInput{Endpoint: opt(in.Endpoint), AllowHTTP: optBool(in.AllowHTTP),
			Bucket: opt(in.Bucket), Prefix: opt(in.Prefix)}),
		Options: services.Value(services.StorageOptionsInput{Region: opt(in.Region), PathStyle: optBool(in.PathStyle),
			AccessKeyID: opt(in.AccessKeyID), CAFile: opt(in.CAFile), Delivery: opt(in.Delivery), Checksum: opt(in.Checksum)}),
		Secret: opt(secret),
	}
}

// planError converts a failure of services.PlanStorage or
// services.NewS3Config into an ExitError: invalid members are ExitArgument,
// naming their arguments.
func planError(err error) error {
	var se *services.Error
	if !errors.As(err, &se) || se.Code != services.CodeValidationFailed {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read the storage: %v", err)
	}
	errs, _ := se.Params["errors"].([]services.FieldError)
	parts := make([]string, len(errs))
	for i, fe := range errs {
		reason := fe.Rule
		switch {
		case fe.Field == "location.prefix" && fe.Rule == services.RuleNotAllowed:
			reason = "the prefix nests in the prefix of another storage in the same bucket"
		case fe.Field == "secret" && fe.Rule == services.RuleRequired:
			reason = "the secret is required with an access key ID"
		case fe.Field == "options.access_key_id" && fe.Rule == services.RuleRequired:
			reason = "the access key ID is required with a secret"
		}
		parts[i] = "invalid " + argName(fe.Field) + ": " + reason
	}
	return argumentErrorf("%s", strings.Join(parts, "; "))
}

// storageLabel returns how setup shows the row: the local storage with its
// directory under dir, or the S3 endpoint (AWS when empty), bucket and
// prefix.
func storageLabel(dir string, row *models.StorageBackend) string {
	if row == nil || row.Kind != models.StorageKindS3 {
		return "local (" + filepath.Join(dir, "blobs") + ")"
	}
	loc, err := storage.ParseLocation(row.Location)
	if err != nil {
		return "s3"
	}
	return s3Label(loc)
}

// s3Label returns how setup shows an S3 location.
func s3Label(loc storage.S3Location) string {
	endpoint := loc.Endpoint
	if endpoint == "" {
		endpoint = "AWS"
	}
	return "s3 (" + endpoint + ", bucket " + loc.Bucket + ", prefix " + displayValue(loc.Prefix) + ")"
}

// currentStorage returns the upload target of db with its configuration
// (opened with keyring), or nil for a new installation (db nil).
func currentStorage(ctx context.Context, db models.Querier, keyring *encryption.Keyring) (*models.StorageBackend, *storage.S3Config, error) {
	if db == nil {
		return nil, nil, nil
	}
	row, err := models.GetUploadTargetStorageBackend(ctx, db)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, modules.NewExitErrorf(modules.ExitConfig, "failed to read the storage: %v", err)
	}
	if row.Kind != models.StorageKindS3 {
		return &row, nil, nil
	}
	cfg, err := services.S3ConfigOf(&row, keyring)
	if err != nil {
		return nil, nil, modules.NewExitErrorf(modules.ExitConfig, "failed to read the storage: %v", err)
	}
	return &row, &cfg, nil
}

// storage decides the storage of new uploads: the one of the arguments,
// else, when the questions run, the answers (the current storage is the
// default), else none (nothing changes; a new installation uses the local
// storage).
func (r *resolver) storage() error {
	flags := &r.s.cmd.StorageFlags
	if flags.Storage != nil {
		t, err := flags.target(r.s.env)
		if err != nil {
			return err
		}
		r.s.storage = &t
		return nil
	}
	if r.ask == nil {
		return nil
	}
	_, cur, err := currentStorage(context.Background(), r.s.db, r.s.keyring)
	if err != nil {
		return err
	}
	kind := models.StorageKindLocal
	if cur != nil {
		kind = models.StorageKindS3
	}
	kind, err = r.ask.Ask(Question{Label: "Storage of new uploads (local, s3)", Default: kind,
		Check: func(s string) (string, error) {
			s = strings.ToLower(s)
			if s != models.StorageKindLocal && s != models.StorageKindS3 {
				return "", errors.New("answer local or s3")
			}
			return s, nil
		}})
	if err != nil {
		return err
	}
	if kind == models.StorageKindLocal {
		t := services.StorageTarget{Kind: services.Value(models.StorageKindLocal)}
		r.s.storage = &t
		return nil
	}
	t, err := r.askS3(cur)
	if err != nil {
		return err
	}
	r.s.storage = &t
	return nil
}

// askS3 asks the settings of an S3 storage, with the current ones (cur, nil
// when the storage is local) as defaults. The CA file and an http endpoint
// are kept from cur and otherwise need the arguments.
func (r *resolver) askS3(cur *storage.S3Config) (services.StorageTarget, error) {
	var base storage.S3Config
	if cur != nil {
		base = *cur
	}
	var in storage.S3Input
	keepHTTP := func(endpoint string) *bool {
		allow := base.Location.AllowHTTP && endpoint == base.Location.Endpoint
		return &allow
	}
	endpoint, err := r.ask.Ask(Question{Label: "S3 endpoint URL (empty for AWS)", Default: base.Location.Endpoint,
		Optional: true, Check: func(s string) (string, error) {
			err := locationProblem("location.endpoint", storage.S3Input{Endpoint: &s, AllowHTTP: keepHTTP(s)})
			if err != nil && strings.HasPrefix(strings.ToLower(s), "http://") {
				return "", errors.New(httpAnswerHint)
			}
			return s, err
		}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	in.Endpoint, in.AllowHTTP = &endpoint, keepHTTP(endpoint)
	region, err := r.ask.Ask(Question{Label: "S3 region", Default: base.Options.Region, Check: func(s string) (string, error) {
		return s, optionsProblem("options.region", storage.S3Input{Region: &s})
	}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	bucket, err := r.ask.Ask(Question{Label: "S3 bucket", Default: base.Location.Bucket, Check: func(s string) (string, error) {
		return s, locationProblem("location.bucket", storage.S3Input{Bucket: &s})
	}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	prefix, err := r.ask.Ask(Question{Label: "Prefix of the object keys", Default: base.Location.Prefix, Optional: true,
		Check: func(s string) (string, error) {
			return s, locationProblem("location.prefix", storage.S3Input{Prefix: &s})
		}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	pathStyle := endpoint != ""
	if cur != nil && endpoint == base.Location.Endpoint {
		pathStyle = base.Options.PathStyle
	}
	if pathStyle, err = r.ask.Confirm("Use path-style URLs?", pathStyle); err != nil {
		return services.StorageTarget{}, err
	}
	keyID, err := r.ask.Ask(Question{Label: "Access key ID (empty for the standard AWS credentials)",
		Default: base.Options.AccessKeyID, Optional: true, Check: func(s string) (string, error) {
			return s, optionsProblem("options.access_key_id", storage.S3Input{AccessKeyID: &s})
		}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	var secret *string
	if keyID != "" {
		if secret, err = r.askS3Secret(base.Secret != "" && keyID == base.Options.AccessKeyID); err != nil {
			return services.StorageTarget{}, err
		}
	}
	delivery, err := r.ask.Ask(Question{Label: "Delivery of downloads (proxy, redirect)",
		Default: cmpOr(base.Options.Delivery, storage.DeliveryProxy), Check: func(s string) (string, error) {
			return s, optionsProblem("options.delivery", storage.S3Input{Delivery: &s})
		}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	checksum, err := r.ask.Ask(Question{Label: "Checksums (when_required, when_supported)",
		Default: cmpOr(base.Options.Checksum, storage.ChecksumWhenRequired), Check: func(s string) (string, error) {
			return s, optionsProblem("options.checksum", storage.S3Input{Checksum: &s})
		}})
	if err != nil {
		return services.StorageTarget{}, err
	}
	in.Bucket, in.Prefix, in.Region, in.PathStyle = &bucket, &prefix, &region, &pathStyle
	in.AccessKeyID, in.Delivery, in.Checksum = &keyID, &delivery, &checksum
	if base.Options.CAFile != "" {
		in.CAFile = &base.Options.CAFile
	}
	return s3Target(in, secret), nil
}

// askS3Secret asks the secret access key without echo; with keep, an empty
// answer keeps the current one (nil).
func (r *resolver) askS3Secret(keep bool) (*string, error) {
	label := "Secret access key: "
	if keep {
		label = "Secret access key (empty keeps the current one): "
	}
	for {
		v, err := r.s.env.askSecret(label)
		if err != nil {
			return nil, err
		}
		switch {
		case v != "":
			if p := storage.CheckS3Secret(storage.S3Options{AccessKeyID: "x"}, v); len(p) > 0 {
				r.ask.fail(p[0].Message)
				continue
			}
			return &v, nil
		case keep:
			return nil, nil
		}
		r.ask.fail("a value is required")
	}
}

// cmpOr returns v, or def when v is empty.
func cmpOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// locationProblem returns the problem of the location member field of in,
// or nil.
func locationProblem(field string, in storage.S3Input) error {
	_, problems := storage.NormalizeS3Location(in)
	return firstProblem(field, problems)
}

// optionsProblem returns the problem of the options member field of in, or
// nil.
func optionsProblem(field string, in storage.S3Input) error {
	_, problems := storage.NormalizeS3Options(in, storage.S3Options{}, storage.S3Location{})
	return firstProblem(field, problems)
}

// firstProblem returns the message of the first problem of field.
func firstProblem(field string, problems []storage.ConfigProblem) error {
	for _, p := range problems {
		if p.Field == field {
			return errors.New(p.Message)
		}
	}
	return nil
}

// checkStorage runs the connection check of the S3 configuration cfg and
// prints its steps, unless --skip-check is given (then it warns). A failed
// check is an ExitError with ExitExec; nothing is saved.
func (s *setupRun) checkStorage(ctx context.Context, cfg storage.S3Config) error {
	if s.cmd.SkipCheck {
		slog.Warn(skipCheckWarning)
		return nil
	}
	s.env.Text("Checking the S3 storage...")
	steps, ok := services.CheckS3(ctx, cfg)
	for _, step := range steps {
		if step.OK {
			s.env.Text("  %s: ok", step.Step)
		} else {
			s.env.Text("  %s: failed: %s", step.Step, step.Message)
		}
	}
	if ok {
		return nil
	}
	last := steps[len(steps)-1]
	return modules.NewExitErrorf(modules.ExitExec, "the connection check of the S3 storage failed at %s: %s; nothing was saved",
		last.Step, last.Message)
}

// prepareNewStorage checks the storage of a new installation: an S3 storage
// must have valid settings and pass the connection check. It returns the
// change to apply, nil for the local storage.
func (s *setupRun) prepareNewStorage(ctx context.Context) (*services.StorageTarget, error) {
	if s.storage == nil || s.storage.Kind.Value != models.StorageKindS3 {
		return nil, nil
	}
	cfg, err := services.NewS3Config(*s.storage)
	if err != nil {
		return nil, planError(err)
	}
	if err := s.checkStorage(ctx, cfg); err != nil {
		return nil, err
	}
	return s.storage, nil
}

// planStorage returns the change of the storage of a set-up installation
// (db, keyring), checked against its rows and, for S3, by the connection
// check; nil when nothing changes.
func (s *setupRun) planStorage(ctx context.Context, db models.Querier, keyring *encryption.Keyring) (*services.StorageChange, error) {
	if s.storage == nil {
		return nil, nil
	}
	change, err := services.PlanStorage(ctx, db, keyring, *s.storage)
	if err != nil {
		return nil, planError(err)
	}
	if change.Unchanged() {
		return nil, nil
	}
	if change.Kind == models.StorageKindS3 {
		if err := s.checkStorage(ctx, change.Config); err != nil {
			return nil, err
		}
	}
	return &change, nil
}

// storageChangeLabel returns the new storage of change as setup shows it,
// with the names of the members it sets anew.
func (s *setupRun) storageChangeLabel(change *services.StorageChange) string {
	if change.Kind != models.StorageKindS3 {
		return storageLabel(s.dir, nil)
	}
	label := s3Label(change.Config.Location)
	if len(change.Changed) > 0 {
		label += " with new " + strings.Join(change.Changed, ", ")
	}
	return label
}
