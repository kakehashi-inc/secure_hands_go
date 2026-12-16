package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/storage"
)

// progressInterval is how often a long local operation prints its
// progress.
const progressInterval = 5 * time.Second

// StorageCmd groups the commands on the storages of the files.
type StorageCmd struct {
	Status          StorageStatusCmd          `cmd:"" help:"List the storages with the number and size of their stored files"`
	Test            StorageTestCmd            `cmd:"" help:"Check the connection to a storage without saving anything"`
	Set             StorageSetCmd             `cmd:"" help:"Make a storage the storage of new uploads (an S3 storage is checked first)"`
	Update          StorageUpdateCmd          `cmd:"" help:"Change the access key or the options of an S3 storage (it is checked first)"`
	EncryptExisting StorageEncryptExistingCmd `cmd:"" name:"encrypt-existing" help:"Encrypt on the server the stored files that have no server-side encryption (local mode only)"`
	Move            StorageMoveCmd            `cmd:"" help:"Move the stored files to another storage while the server may keep running (local mode only)"`
	Delete          StorageDeleteCmd          `cmd:"" help:"Delete a storage that holds nothing (local mode only)"`
}

// StorageStatusCmd lists the storages.
type StorageStatusCmd struct{}

// Run prints the table of the storages; -q prints their IDs.
func (c *StorageStatusCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	list, err := b.StorageStatus(ctx)
	if err != nil {
		return err
	}
	rows := [][]string{{"ID", "NAME", "KIND", "UPLOADS", "LOCATION", "FILES", "SIZE"}}
	for _, s := range list.Items {
		target := "-"
		if s.IsUploadTarget {
			target = "target"
		}
		rows = append(rows, []string{idText(s.ID), s.Name, s.Kind, target, storageLocationText(s),
			strconv.FormatInt(s.BlobCount, 10), formatBytes(uint64(max(0, s.StoredBytes)))})
		env.Quiet(idText(s.ID))
	}
	env.Table(rows)
	return env.JSON(list)
}

// storageLocationText returns where the storage s keeps its objects: the
// data directory, or the S3 endpoint (AWS when empty), bucket and prefix.
func storageLocationText(s services.StorageBackend) string {
	if s.Kind != models.StorageKindS3 {
		return "data directory"
	}
	var loc storage.S3Location
	raw, err := json.Marshal(s.Location)
	if err != nil || json.Unmarshal(raw, &loc) != nil {
		return "-"
	}
	return strings.TrimSuffix(strings.TrimPrefix(s3Label(loc), "s3 ("), ")")
}

// storageTargetFlags are the arguments of storage test and storage set:
// the storage arguments of setup and the re-authentication of the remote
// mode.
type storageTargetFlags struct {
	StorageFlags storageFlags `embed:""`
	Reauth       ReauthFlags  `embed:""`
}

func (f *storageTargetFlags) stdinArgs() []*string {
	return []*string{f.StorageFlags.S3SecretFile, f.Reauth.ReauthPasswordFile}
}

// target checks the arguments and returns the storage they describe:
// --storage is required, and in the remote mode --s3-ca-file names a file
// of the server by its absolute path.
func (f *storageTargetFlags) target(env *Env) (services.StorageTarget, error) {
	flags := &f.StorageFlags
	if flags.Storage == nil {
		return services.StorageTarget{}, argumentErrorf("--storage is required")
	}
	if err := flags.check(); err != nil {
		return services.StorageTarget{}, err
	}
	if err := checkRemoteCAFile(env, flags.S3CAFile); err != nil {
		return services.StorageTarget{}, err
	}
	return flags.target(env)
}

// checkRemoteCAFile rejects a relative --s3-ca-file in the remote mode,
// where the path names a file of the server.
func checkRemoteCAFile(env *Env, caFile *string) error {
	if env.Conn.Remote && caFile != nil && *caFile != "" && !filepath.IsAbs(*caFile) {
		return argumentErrorf("invalid --s3-ca-file: give the absolute path of the CA file on the server")
	}
	return nil
}

// StorageTestCmd runs the connection check of a storage.
type StorageTestCmd struct {
	storageTargetFlags
}

// Run checks the storage of the arguments and prints each step; a failed
// check is ExitExec. -q prints ok when the check passed.
func (c *StorageTestCmd) Run(env *Env) error {
	ctx := context.Background()
	in, err := c.target(env)
	if err != nil {
		return err
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	result, err := b.TestStorage(ctx, in)
	if err != nil {
		return storageError(err)
	}
	if len(result.Steps) == 0 {
		env.Text("The local storage needs no connection check.")
	}
	printSteps(env, result.Steps)
	if err := env.JSON(result); err != nil {
		return err
	}
	if !result.OK {
		return checkFailedError(result.Steps)
	}
	env.Text("The connection check passed.")
	env.Quiet("ok")
	return nil
}

// printSteps prints the steps of a connection check in the text mode.
func printSteps(env *Env, steps []storage.CheckResult) {
	for _, step := range steps {
		if step.OK {
			env.Text("  %s: ok", step.Step)
		} else {
			env.Text("  %s: failed: %s", step.Step, step.Message)
		}
	}
}

// checkFailedError returns the ExitError with ExitExec of a failed
// connection check, naming the step that failed.
func checkFailedError(steps []storage.CheckResult) error {
	for _, step := range steps {
		if !step.OK {
			return &modules.ExitError{Code: modules.ExitExec, ErrorCode: services.CodeStorageUnavailable,
				Message: fmt.Sprintf("the connection check of the storage failed at %s: %s; nothing was saved",
					step.Step, step.Message)}
		}
	}
	return &modules.ExitError{Code: modules.ExitExec, ErrorCode: services.CodeStorageUnavailable,
		Message: "the connection check of the storage failed; nothing was saved"}
}

// failedSteps returns the steps of the connection check that err, a
// storage_unavailable answer of a change, carries in params.steps.
func failedSteps(err error) ([]storage.CheckResult, bool) {
	var params map[string]any
	var se *services.Error
	var apiErr *client.APIError
	switch {
	case errors.As(err, &se) && se.Code == services.CodeStorageUnavailable:
		if steps, ok := se.Params["steps"].([]storage.CheckResult); ok {
			return steps, true
		}
		return nil, false
	case errors.As(err, &apiErr) && apiErr.Code == services.CodeStorageUnavailable:
		params = apiErr.Params
	default:
		return nil, false
	}
	raw, err := json.Marshal(params["steps"])
	var steps []storage.CheckResult
	if err != nil || json.Unmarshal(raw, &steps) != nil || len(steps) == 0 {
		return nil, false
	}
	return steps, true
}

// storageError converts the failure of a storage operation: invalid
// members of the body name their arguments (ExitArgument); others are
// returned as they are.
func storageError(err error) error {
	fields, ok := invalidFields(err)
	if !ok {
		return err
	}
	parts := make([]string, len(fields))
	for i, fe := range fields {
		reason := fe.Rule
		switch {
		case fe.Field == "location.prefix" && fe.Rule == services.RuleNotAllowed:
			reason = "the prefix nests in the prefix of another storage in the same bucket"
		case fe.Field == "name" && fe.Rule == services.RuleNotAllowed:
			reason = "the name is used by another storage, or an existing storage of the same place has another name"
		case fe.Field == "secret" && fe.Rule == services.RuleRequired:
			reason = "the secret is required with an access key ID"
		case fe.Field == "options.access_key_id" && fe.Rule == services.RuleRequired:
			reason = "the access key ID is required with a secret"
		case fe.Field == "options" && fe.Rule == services.RuleNotAllowed:
			reason = "the local storage has no options"
		case fe.Field == "secret" && fe.Rule == services.RuleNotAllowed:
			reason = "the local storage has no secret"
		}
		parts[i] = "invalid " + storageArgName(fe.Field) + ": " + reason
	}
	return &modules.ExitError{Code: modules.ExitArgument, ErrorCode: services.CodeValidationFailed,
		Message: strings.Join(parts, "; ")}
}

// storageArgName returns the argument of the member field of a storage
// body.
func storageArgName(field string) string {
	switch field {
	case "name":
		return "--name"
	case "secret":
		return "--s3-secret-file"
	case "options":
		return "ID"
	}
	return argName(field)
}

// invalidFields returns the field errors of a validation_failed error of
// the local or the remote mode.
func invalidFields(err error) ([]services.FieldError, bool) {
	var se *services.Error
	if errors.As(err, &se) {
		if se.Code != services.CodeValidationFailed {
			return nil, false
		}
		fields, _ := se.Params["errors"].([]services.FieldError)
		return fields, len(fields) > 0
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != services.CodeValidationFailed {
		return nil, false
	}
	raw, err := json.Marshal(apiErr.Params["errors"])
	var fields []services.FieldError
	if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return nil, false
	}
	return fields, true
}

// StorageSetCmd changes the storage of new uploads.
type StorageSetCmd struct {
	storageTargetFlags
	Name *string `placeholder:"NAME" help:"Name of a new S3 storage (default: s3-<ID>)"`
}

// Run makes the storage of the arguments the upload target, after its
// connection check, and prints it; -q prints its ID.
func (c *StorageSetCmd) Run(env *Env) error {
	ctx := context.Background()
	in, err := c.target(env)
	if err != nil {
		return err
	}
	if c.Name != nil {
		if in.Kind.Value != models.StorageKindS3 {
			return argumentErrorf("--name requires --storage s3")
		}
		in.Name = services.Value(*c.Name)
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	if in.Kind.Value == models.StorageKindS3 {
		env.Text("Checking the S3 storage...")
	}
	row, err := b.SetStorage(ctx, in)
	if steps, ok := failedSteps(err); ok {
		printSteps(env, steps)
		return checkFailedError(steps)
	}
	if err != nil {
		return storageError(err)
	}
	env.Text("New uploads go to the storage %s (ID %d): %s.", row.Name, row.ID, storageLocationText(row))
	env.Text("Files already stored stay where they are and keep being served from there.")
	env.Quiet(idText(row.ID))
	return env.JSON(row)
}

// StorageUpdateCmd changes the options and the secret of an S3 storage.
type StorageUpdateCmd struct {
	ID                   string      `arg:"" placeholder:"ID" help:"ID of the storage (see storage status)"`
	S3Region             *string     `name:"s3-region" placeholder:"REGION" help:"Region of the bucket"`
	S3PathStyle          *bool       `name:"s3-path-style" negatable:"" help:"Use path-style URLs"`
	S3AccessKeyID        *string     `name:"s3-access-key-id" placeholder:"ID" help:"Access key ID"`
	S3SecretFile         *string     `name:"s3-secret-file" placeholder:"FILE|-" help:"File with the secret access key on its first line (- for the standard input)"`
	S3StandardCredential bool        `name:"s3-standard-credentials" help:"Remove the access key ID and the secret and use the standard AWS credentials"`
	S3CAFile             *string     `name:"s3-ca-file" placeholder:"FILE" help:"PEM file of CA certificates trusted besides those of the system (empty for none)"`
	S3Delivery           *string     `name:"s3-delivery" placeholder:"proxy|redirect" help:"Delivery of downloads: proxy (through the server) or redirect (presigned URLs for some downloads)"`
	S3Checksum           *string     `name:"s3-checksum" placeholder:"when_required|when_supported" help:"Checksums of the requests"`
	Reauth               ReauthFlags `embed:""`
}

func (c *StorageUpdateCmd) stdinArgs() []*string {
	return []*string{c.S3SecretFile, c.Reauth.ReauthPasswordFile}
}

// update returns the body of the arguments: the options given and the
// secret (read from --s3-secret-file, or null with
// --s3-standard-credentials).
func (c *StorageUpdateCmd) update(env *Env) (services.StorageUpdate, error) {
	var in services.StorageUpdate
	if c.S3StandardCredential && (c.S3AccessKeyID != nil || c.S3SecretFile != nil) {
		return in, argumentErrorf("--s3-standard-credentials cannot be used with --s3-access-key-id or --s3-secret-file")
	}
	if err := checkRemoteCAFile(env, c.S3CAFile); err != nil {
		return in, err
	}
	caFile := c.S3CAFile
	if !env.Conn.Remote && caFile != nil && *caFile != "" {
		abs, err := filepath.Abs(*caFile)
		if err != nil {
			return in, argumentErrorf("invalid --s3-ca-file %q: %v", *caFile, err)
		}
		caFile = &abs
	}
	opt := func(p *string) services.Optional[string] {
		if p == nil {
			return services.Optional[string]{}
		}
		return services.Value(*p)
	}
	opts := services.StorageOptionsInput{Region: opt(c.S3Region), AccessKeyID: opt(c.S3AccessKeyID),
		CAFile: opt(caFile), Delivery: opt(c.S3Delivery), Checksum: opt(c.S3Checksum)}
	if c.S3PathStyle != nil {
		opts.PathStyle = services.Value(*c.S3PathStyle)
	}
	if opts != (services.StorageOptionsInput{}) {
		in.Options = services.Value(opts)
	}
	switch {
	case c.S3StandardCredential:
		in.Secret = services.Null[string]()
	case c.S3SecretFile != nil:
		secret, err := readPasswordFile(env, *c.S3SecretFile)
		if err != nil {
			return in, err
		}
		in.Secret = services.Value(secret)
	}
	if !in.Options.Set && !in.Secret.Set {
		return in, argumentErrorf("give at least one of --s3-region, --s3-path-style, --s3-access-key-id, " +
			"--s3-secret-file, --s3-standard-credentials, --s3-ca-file, --s3-delivery and --s3-checksum")
	}
	return in, nil
}

// Run changes the storage after the connection check of the result and
// prints it; -q prints its ID.
func (c *StorageUpdateCmd) Run(env *Env) error {
	ctx := context.Background()
	id, ok := parseID(c.ID)
	if !ok {
		return argumentErrorf("invalid ID %q: give the numeric ID of a storage", c.ID)
	}
	in, err := c.update(env)
	if err != nil {
		return err
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	env.Text("Checking the S3 storage...")
	row, err := b.UpdateStorage(ctx, id, in)
	if steps, ok := failedSteps(err); ok {
		printSteps(env, steps)
		return checkFailedError(steps)
	}
	if err != nil {
		return storageError(err)
	}
	env.Text("Updated the storage %s (ID %d).", row.Name, row.ID)
	env.Quiet(idText(row.ID))
	return env.JSON(row)
}

// StorageEncryptExistingCmd encrypts the stored files that have no
// server-side encryption.
type StorageEncryptExistingCmd struct {
	localCommand
	DryRun bool `name:"dry-run" help:"Only count the files that would be encrypted"`
}

// Run encrypts the files one at a time while the server may keep running,
// printing the progress; an interrupted run continues on the next one. A
// run where some files failed is ExitGeneral, and a run stopped for the
// free space of the data directory is ExitFileIO. -q prints the number of
// files encrypted (or to encrypt with --dry-run).
func (c *StorageEncryptExistingCmd) Run(env *Env) error {
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	ctx, stop := interruptContext()
	defer stop()
	last := time.Now()
	progress := func(done, total int64) {
		if now := time.Now(); now.Sub(last) >= progressInterval || done == total {
			last = now
			env.Text("  %d of %d files", done, total)
		}
	}
	out, err := b.EncryptExisting(ctx, c.DryRun, progress)
	if ctx.Err() != nil {
		return modules.NewExitErrorf(modules.ExitExec,
			"interrupted after encrypting %d files; run storage encrypt-existing again to continue", out.Blobs)
	}
	if space, ok := errors.AsType[*services.TempSpaceError](err); ok {
		return modules.NewExitErrorf(modules.ExitFileIO,
			"stopped after encrypting %d files: %v; free some space, then run storage encrypt-existing again to continue",
			out.Blobs, space)
	}
	if err != nil {
		return err
	}
	env.Quiet(strconv.FormatInt(out.Blobs, 10))
	if err := env.JSON(out); err != nil {
		return err
	}
	if c.DryRun {
		env.Text("%d files (%s) have no server-side encryption.", out.Blobs, formatBytes(uint64(out.Bytes)))
		return nil
	}
	env.Text("Encrypted %d files (%s).", out.Blobs, formatBytes(uint64(out.Bytes)))
	if out.Failed > 0 {
		return modules.NewExitErrorf(modules.ExitGeneral,
			"%d files could not be encrypted; see the errors above, then run storage encrypt-existing again", out.Failed)
	}
	return nil
}

// StorageMoveCmd moves the stored files between storages.
type StorageMoveCmd struct {
	localCommand
	To     *string `placeholder:"ID" help:"ID of the storage to move to (default: the storage of new uploads)"`
	From   *string `placeholder:"ID" help:"ID of the storage to move from (default: every storage other than the one moved to)"`
	DryRun bool    `name:"dry-run" help:"Only count the files that would be moved"`
}

// storageIDFlag reads the value of the storage ID flag name, 0 when it is
// not given.
func storageIDFlag(name string, value *string) (int64, error) {
	if value == nil {
		return 0, nil
	}
	id, ok := parseID(*value)
	if !ok {
		return 0, argumentErrorf("invalid %s %q: give the numeric ID of a storage", name, *value)
	}
	return id, nil
}

// Run moves the files one at a time while the server may keep running,
// printing the progress; an interrupted run continues on the next one. A
// run where some files failed is ExitGeneral, and a run stopped for the
// free space of the data directory is ExitFileIO. -q prints the number of
// files moved (or to move with --dry-run).
func (c *StorageMoveCmd) Run(env *Env) error {
	to, err := storageIDFlag("--to", c.To)
	if err != nil {
		return err
	}
	from, err := storageIDFlag("--from", c.From)
	if err != nil {
		return err
	}
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	ctx, stop := interruptContext()
	defer stop()
	last := time.Now()
	progress := func(done, total int64) {
		if now := time.Now(); now.Sub(last) >= progressInterval || done == total {
			last = now
			env.Text("  %d of %d files", done, total)
		}
	}
	out, err := b.MoveStorage(ctx, to, from, c.DryRun, progress)
	if ctx.Err() != nil {
		return modules.NewExitErrorf(modules.ExitExec,
			"interrupted after moving %d files; run storage move again to continue", out.Blobs)
	}
	if space, ok := errors.AsType[*services.TempSpaceError](err); ok {
		return modules.NewExitErrorf(modules.ExitFileIO,
			"stopped after moving %d files: %v; free some space, then run storage move again to continue",
			out.Blobs, space)
	}
	if err != nil {
		return storageMoveError(err)
	}
	env.Quiet(strconv.FormatInt(out.Blobs, 10))
	if err := env.JSON(out); err != nil {
		return err
	}
	if c.DryRun {
		env.Text("%d files (%s) would move to the storage %d.", out.Blobs, formatBytes(uint64(out.Bytes)), out.To)
		return nil
	}
	env.Text("Moved %d files (%s) to the storage %d.", out.Blobs, formatBytes(uint64(out.Bytes)), out.To)
	if out.Failed > 0 {
		return modules.NewExitErrorf(modules.ExitGeneral,
			"%d files could not be moved; see the errors above, then run storage move again", out.Failed)
	}
	return nil
}

// storageMoveError converts the rejection of --to or --from by storage move
// into an ExitError with ExitArgument; other errors are returned as they
// are.
func storageMoveError(err error) error {
	fields, ok := invalidFields(err)
	if !ok {
		return err
	}
	parts := make([]string, len(fields))
	for i, fe := range fields {
		switch fe.Field {
		case "to":
			parts[i] = "invalid --to: no storage has this ID"
		case "from":
			parts[i] = "invalid --from: no storage has this ID, or it is the storage moved to"
		default:
			parts[i] = "invalid " + fe.Field + ": " + fe.Rule
		}
	}
	return &modules.ExitError{Code: modules.ExitArgument, ErrorCode: services.CodeValidationFailed,
		Message: strings.Join(parts, "; ")}
}

// StorageDeleteCmd deletes a storage.
type StorageDeleteCmd struct {
	localCommand
	ID  string `arg:"" placeholder:"ID" help:"ID of the storage (see storage status)"`
	Yes bool   `short:"y" help:"Do not ask for confirmation"`
}

// Run deletes the storage after the confirmation: only a storage that is
// not the local one, not the upload target and holds nothing. The objects
// in the storage itself are not touched. -q prints the ID.
func (c *StorageDeleteCmd) Run(env *Env) error {
	ctx := context.Background()
	id, ok := parseID(c.ID)
	if !ok {
		return argumentErrorf("invalid ID %q: give the numeric ID of a storage", c.ID)
	}
	b, err := env.localBackend()
	if err != nil {
		return err
	}
	list, err := b.StorageStatus(ctx)
	if err != nil {
		return err
	}
	var row *services.StorageBackend
	for i := range list.Items {
		if list.Items[i].ID == id {
			row = &list.Items[i]
		}
	}
	if row == nil {
		return &modules.ExitError{Code: modules.ExitArgument, ErrorCode: services.CodeNotFound,
			Message: "storage not found: " + c.ID}
	}
	if err := env.confirm(c.Yes, fmt.Sprintf("Delete the storage %s (ID %d)? Its bucket is not touched", row.Name, id)); err != nil {
		return err
	}
	if err := b.DeleteStorage(ctx, id); err != nil {
		return err
	}
	env.Text("Deleted the storage %s (ID %d).", row.Name, id)
	env.Quiet(idText(id))
	return env.JSON(row)
}
