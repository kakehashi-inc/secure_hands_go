package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
)

// Exposures of the server, chosen in setup.
const (
	exposureDirect = "direct"
	exposureProxy  = "proxy"
)

// exposureDefault is what setup saves for an exposure unless given.
type exposureDefault struct {
	listen  string
	trusted string
}

// exposureDefaults are the listen address and trusted proxies of each
// exposure.
var exposureDefaults = map[string]exposureDefault{
	exposureDirect: {listen: "0.0.0.0", trusted: ""},
	exposureProxy:  {listen: "127.0.0.1", trusted: "127.0.0.1/32,::1/128"},
}

// Messages of setup.
const (
	serverRunningMessage = "server is running: stop it with \"" + modules.AppName +
		" service stop\", then run setup again"
	keyWithoutDBMessage = "secret.key exists but the database is missing: restore the database backup, " +
		"or move secret.key out of the data directory to set up a new installation"
	incompleteSetupMessage = "a previous setup did not complete: move " + modules.DBFileName +
		" (and secret.key, if present) out of the data directory, then run setup again"
	setupRaceMessage = "another process set up the data directory while setup was running; " +
		"nothing was saved, run setup again"
	setupCancelledMessage = "setup cancelled; nothing was saved"
	confirmationMessage   = "confirmation required: pass -y"
	e2eUnchangedMessage   = "E2E policy is left unchanged because the public URL is not HTTPS"
	stdinOnceMessage      = "standard input can be used by only one argument"
	noS3Message           = "setup can set up only the local storage: use --storage local"
	subPathWarning        = "the public URL has a path: do not run other web applications on the same origin"
	urlChangeWarning      = "changing the public URL: links show the new URL after the restart, " +
		"and links already shared work only if the old address forwards to the new one"
	urlOriginWarning = "changing the scheme or host of the public URL logs everyone out, " +
		"and browsers register the web interface again for the new address"
	urlHSTSWarning = "changing the public URL from HTTPS to HTTP: browsers that visited the HTTPS " +
		"address refuse the HTTP address while their HSTS record lasts"
)

// tlsExpiryWarning is how close the end of the certificate's validity must
// be for setup to warn.
const tlsExpiryWarning = 30 * 24 * time.Hour

// setupItemKeys are the settings that setup asks for or has an argument
// for, in the order setup shows them.
var setupItemKeys = []string{
	settings.ServerPublicURL, settings.ServerListenAddress, settings.ServerPort,
	settings.ServerTLSCertFile, settings.ServerTLSKeyFile, settings.ServerTrustedProxies,
	settings.SiteName, settings.SiteDefaultLanguage, settings.SiteDefaultTimezone,
	settings.EncryptionServerPolicy, settings.EncryptionE2EPolicy,
}

// SetupCmd creates a new installation in the data directory, or changes the
// settings of a set-up data directory while the server is stopped, and
// creates an administrator when asked.
type SetupCmd struct {
	localCommand
	PublicURL        *string  `name:"public-url" placeholder:"URL" help:"Public URL of the site: http or https, with an optional port and path"`
	Exposure         *string  `placeholder:"direct|proxy" help:"How the server is reached: direct (it faces the network) or proxy (behind a reverse proxy)"`
	Listen           *string  `placeholder:"ADDR" help:"Listen address: an IPv4 or IPv6 address (default: 0.0.0.0 for direct, 127.0.0.1 for proxy)"`
	Port             *int     `placeholder:"N" help:"Listen port (default: ${default_port})"`
	TLSCert          *string  `name:"tls-cert" placeholder:"FILE" help:"TLS certificate file (PEM) for HTTPS, with --tls-key; direct only, empty for none"`
	TLSKey           *string  `name:"tls-key" placeholder:"FILE" help:"TLS private key file (PEM), with --tls-cert; direct only, empty for none"`
	TrustedProxy     []string `name:"trusted-proxy" placeholder:"CIDR" help:"Reverse proxy whose X-Forwarded-For is used: an IP address or CIDR, repeated or comma-separated; proxy only (default: 127.0.0.1/32,::1/128)"`
	SiteName         *string  `name:"site-name" placeholder:"NAME" help:"Site name"`
	DefaultLanguage  *string  `name:"default-language" placeholder:"CODE" help:"Default language of new users (default: from the OS locale, or ja)"`
	DefaultTimezone  *string  `name:"default-timezone" placeholder:"ZONE" help:"Default time zone of new users, such as Asia/Tokyo or UTC (default: from the OS, or Asia/Tokyo)"`
	ServerEncryption *string  `name:"server-encryption" placeholder:"POLICY" help:"Server-side encryption policy: disabled, optional_off, optional_on or required"`
	E2E              *string  `name:"e2e" placeholder:"POLICY" help:"End-to-end encryption policy: disabled, optional_off, optional_on or required (only disabled can be chosen while the public URL is not HTTPS)"`

	StorageFlags setupStorageFlags `embed:""`
	AdminFlags   setupAdminFlags   `embed:""`

	Set []string `name:"set" sep:"none" placeholder:"KEY=VALUE" help:"Any other setting that is not secret; repeatable"`
	Yes bool     `short:"y" help:"Change the public URL without asking for confirmation"`
}

// setupStorageFlags are the storage arguments of setup. Setup sets up the
// local storage only, so the S3 arguments are rejected.
type setupStorageFlags struct {
	Storage       *string `placeholder:"local|s3" hidden:"" help:"Storage of new uploads"`
	S3Endpoint    *string `name:"s3-endpoint" placeholder:"URL" hidden:""`
	S3Region      *string `name:"s3-region" placeholder:"REGION" hidden:""`
	S3Bucket      *string `name:"s3-bucket" placeholder:"BUCKET" hidden:""`
	S3Prefix      *string `name:"s3-prefix" placeholder:"PREFIX" hidden:""`
	S3PathStyle   *bool   `name:"s3-path-style" negatable:"" hidden:""`
	S3AccessKeyID *string `name:"s3-access-key-id" placeholder:"ID" hidden:""`
	S3SecretFile  *string `name:"s3-secret-file" placeholder:"FILE|-" hidden:""`
	S3AllowHTTP   bool    `name:"s3-allow-http" hidden:""`
	S3CAFile      *string `name:"s3-ca-file" placeholder:"FILE" hidden:""`
	S3Delivery    *string `name:"s3-delivery" placeholder:"proxy|redirect" hidden:""`
	S3Checksum    *string `name:"s3-checksum" placeholder:"when_required|when_supported" hidden:""`
	SkipCheck     bool    `name:"skip-check" hidden:""`
}

// s3Flags returns the names of the S3 arguments that are given.
func (s *setupStorageFlags) s3Flags() []string {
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
	add(s.SkipCheck, "--skip-check")
	return names
}

// check validates the storage arguments: --storage is local or s3, the S3
// arguments need --storage s3, and the S3 storage is rejected.
func (s *setupStorageFlags) check() error {
	if s.Storage != nil && *s.Storage != models.StorageKindLocal && *s.Storage != models.StorageKindS3 {
		return argumentErrorf("invalid --storage %q: must be local or s3", *s.Storage)
	}
	s3 := s.Storage != nil && *s.Storage == models.StorageKindS3
	if names := s.s3Flags(); len(names) > 0 && !s3 {
		return argumentErrorf("%s require --storage s3", strings.Join(names, ", "))
	}
	if s3 {
		return argumentErrorf("%s", noS3Message)
	}
	return nil
}

// setupAdminFlags are the administrator arguments of setup: the
// administrator to create, or --no-admin to create none.
type setupAdminFlags struct {
	AdminEmail        *string `name:"admin-email" placeholder:"EMAIL" help:"Login ID (email address) of an administrator to create, with --admin-password-file"`
	AdminDisplayName  *string `name:"admin-display-name" placeholder:"NAME" help:"Display name of the administrator (default: the part of the email address before @)"`
	AdminPasswordFile *string `name:"admin-password-file" placeholder:"FILE|-" help:"File with the password of the administrator on its first line (- for the standard input)"`
	AdminLanguage     *string `name:"admin-language" placeholder:"CODE" help:"Language of the administrator (default: the default language of the site)"`
	AdminTimezone     *string `name:"admin-timezone" placeholder:"ZONE" help:"Time zone of the administrator (default: the default time zone of the site)"`
	NoAdmin           bool    `name:"no-admin" help:"Create no administrator (without questions, a new installation needs this or --admin-email)"`
}

// adminFlags returns the names of the --admin-* arguments that are given.
func (a *setupAdminFlags) adminFlags() []string {
	var names []string
	for _, f := range []struct {
		given bool
		name  string
	}{
		{a.AdminEmail != nil, "--admin-email"},
		{a.AdminDisplayName != nil, "--admin-display-name"},
		{a.AdminPasswordFile != nil, "--admin-password-file"},
		{a.AdminLanguage != nil, "--admin-language"},
		{a.AdminTimezone != nil, "--admin-timezone"},
	} {
		if f.given {
			names = append(names, f.name)
		}
	}
	return names
}

// check validates the combination of the administrator arguments:
// --no-admin excludes every --admin-* argument, --admin-email and
// --admin-password-file go together and the other --admin-* arguments need
// them.
func (a *setupAdminFlags) check() error {
	names := a.adminFlags()
	switch {
	case len(names) == 0:
		return nil
	case a.NoAdmin:
		return argumentErrorf("--no-admin cannot be used with %s", strings.Join(names, ", "))
	case (a.AdminEmail == nil) != (a.AdminPasswordFile == nil):
		return argumentErrorf("--admin-email and --admin-password-file must be given together")
	case a.AdminEmail == nil:
		return argumentErrorf("%s require --admin-email and --admin-password-file", strings.Join(names, ", "))
	}
	return nil
}

// setupValue is a setting value given on the command line.
type setupValue struct {
	// value is the stored form.
	value string
	// source names the argument that gave the value, for messages.
	source string
}

// argumentErrorf returns an ExitError with ExitArgument.
func argumentErrorf(format string, args ...any) error {
	return modules.NewExitErrorf(modules.ExitArgument, format, args...)
}

// Run checks the arguments, then creates a new installation when the data
// directory has no database, or changes the settings of the set-up data
// directory.
func (c *SetupCmd) Run(env *Env) error {
	if err := c.checkStdin(); err != nil {
		return err
	}
	if err := c.StorageFlags.check(); err != nil {
		return err
	}
	if err := c.AdminFlags.check(); err != nil {
		return err
	}
	if c.Exposure != nil && *c.Exposure != exposureDirect && *c.Exposure != exposureProxy {
		return argumentErrorf("invalid --exposure %q: must be direct or proxy", *c.Exposure)
	}
	given, setKeys, err := c.givenSettings()
	if err != nil {
		return err
	}
	dir, err := modules.DataDir()
	if err != nil {
		return err
	}
	if err := control.CheckSocketPath(control.SocketPath(dir)); err != nil {
		return err
	}
	modules.WarnRunningAsRoot()
	s := &setupRun{env: env, cmd: c, dir: dir, given: given, setKeys: setKeys, now: time.Now()}
	if env.Interactive() && !c.readsStdin() {
		s.prompter = NewPrompter(env.Stdin, env.Stdout, env.Stderr)
	}
	return s.run(context.Background())
}

// stdinFiles returns the file arguments that can name the standard input.
func (c *SetupCmd) stdinFiles() []*string {
	return []*string{c.AdminFlags.AdminPasswordFile, c.StorageFlags.S3SecretFile}
}

// readsStdin reports whether a file argument names the standard input.
func (c *SetupCmd) readsStdin() bool {
	return slices.ContainsFunc(c.stdinFiles(), func(p *string) bool { return p != nil && *p == "-" })
}

// checkStdin rejects more than one file argument naming the standard input.
func (c *SetupCmd) checkStdin() error {
	n := 0
	for _, p := range c.stdinFiles() {
		if p != nil && *p == "-" {
			n++
		}
	}
	if n > 1 {
		return argumentErrorf("%s", stdinOnceMessage)
	}
	return nil
}

// settingArgs returns the settings given with their own arguments, as
// (key, argument, value) with nil for an argument not given. Relative TLS
// file paths are made absolute.
func (c *SetupCmd) settingArgs() ([]struct {
	key, flag string
	value     *string
}, error) {
	var port, trusted *string
	if c.Port != nil {
		p := strconv.Itoa(*c.Port)
		port = &p
	}
	if c.TrustedProxy != nil {
		t := strings.Join(c.TrustedProxy, ",")
		trusted = &t
	}
	abs := func(p *string, flag string) (*string, error) {
		if p == nil || *p == "" {
			return p, nil
		}
		a, err := filepath.Abs(*p)
		if err != nil {
			return nil, argumentErrorf("invalid %s %q: %v", flag, *p, err)
		}
		return &a, nil
	}
	cert, err := abs(c.TLSCert, "--tls-cert")
	if err != nil {
		return nil, err
	}
	key, err := abs(c.TLSKey, "--tls-key")
	if err != nil {
		return nil, err
	}
	return []struct {
		key, flag string
		value     *string
	}{
		{settings.ServerPublicURL, "--public-url", c.PublicURL},
		{settings.ServerListenAddress, "--listen", c.Listen},
		{settings.ServerPort, "--port", port},
		{settings.ServerTLSCertFile, "--tls-cert", cert},
		{settings.ServerTLSKeyFile, "--tls-key", key},
		{settings.ServerTrustedProxies, "--trusted-proxy", trusted},
		{settings.SiteName, "--site-name", c.SiteName},
		{settings.SiteDefaultLanguage, "--default-language", c.DefaultLanguage},
		{settings.SiteDefaultTimezone, "--default-timezone", c.DefaultTimezone},
		{settings.EncryptionServerPolicy, "--server-encryption", c.ServerEncryption},
		{settings.EncryptionE2EPolicy, "--e2e", c.E2E},
	}, nil
}

// givenSettings returns the settings given on the command line, by key,
// each checked on its own (settings.NormalizeValue) and in stored form, and
// the keys given with --set that have no argument of their own, in order. A
// --set of a setting that has its own argument counts as that argument.
// Malformed, unknown, secret and repeated settings, and invalid values, are
// ExitErrors with ExitArgument.
func (c *SetupCmd) givenSettings() (map[string]setupValue, []string, error) {
	args, err := c.settingArgs()
	if err != nil {
		return nil, nil, err
	}
	raw := map[string]setupValue{}
	flagOf := map[string]string{}
	for _, a := range args {
		flagOf[a.key] = a.flag
		if a.value != nil {
			raw[a.key] = setupValue{value: *a.value, source: a.flag}
		}
	}
	var setKeys []string
	for _, kv := range c.Set {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			return nil, nil, argumentErrorf("invalid --set %q: expected KEY=VALUE", kv)
		}
		source := "--set " + key
		if d, found := settings.Lookup(key); found && d.Access == settings.AccessAdmin && d.Secret() {
			return nil, nil, argumentErrorf("secret settings cannot be given with --set: %s", key)
		}
		if prev, dup := raw[key]; dup {
			if prev.source == source {
				return nil, nil, argumentErrorf("%s is given more than once", source)
			}
			return nil, nil, argumentErrorf("%s cannot be used with %s", source, prev.source)
		}
		raw[key] = setupValue{value: value, source: source}
		if _, own := flagOf[key]; !own {
			setKeys = append(setKeys, key)
		}
	}
	given := make(map[string]setupValue, len(raw))
	for key, v := range raw {
		norm, err := settings.NormalizeValue(key, v.value)
		if err != nil {
			return nil, nil, argumentErrorf("invalid %s: %s", v.source, fieldMessage(err))
		}
		given[key] = setupValue{value: norm, source: v.source}
	}
	return given, setKeys, nil
}

// fieldMessage returns the message of a *settings.FieldError without its
// key, or the text of any other error.
func fieldMessage(err error) string {
	var fe *settings.FieldError
	if errors.As(err, &fe) {
		return fe.Message
	}
	return err.Error()
}

// anySettingGiven reports whether an argument that changes the installation
// is given: a setting, the exposure, or an administrator to create.
func (s *setupRun) anySettingGiven() bool {
	return len(s.given) > 0 || s.cmd.Exposure != nil || s.cmd.AdminFlags.AdminEmail != nil
}

// setupRun is one run of setup.
type setupRun struct {
	env     *Env
	cmd     *SetupCmd
	dir     string
	given   map[string]setupValue
	setKeys []string
	now     time.Time
	// prompter asks the questions and confirmations; nil when setup may not
	// ask (no terminal, -q, --json, or an argument reads the standard
	// input).
	prompter *Prompter
	// asked is set when the questions of the setup items run.
	asked bool
}

// run creates a new installation or changes the existing one, depending on
// what the data directory holds.
func (s *setupRun) run(ctx context.Context) error {
	dirExists, err := pathExists(s.dir)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot access the data directory: %v", err)
	}
	if dirExists {
		if err := modules.CheckDataDir(); err != nil {
			return err
		}
	}
	dbExists, keyExists, err := s.installationFiles()
	if err != nil {
		return err
	}
	switch {
	case !dbExists && keyExists:
		return modules.NewExitError(modules.ExitConfig, keyWithoutDBMessage)
	case !dbExists:
		return s.create(ctx, dirExists)
	default:
		return s.update(ctx)
	}
}

// dbPath returns the path of the database.
func (s *setupRun) dbPath() string {
	return filepath.Join(s.dir, modules.DBFileName)
}

// installationFiles reports whether the database and secret.key exist.
func (s *setupRun) installationFiles() (dbExists, keyExists bool, err error) {
	if dbExists, err = pathExists(s.dbPath()); err != nil {
		return false, false, modules.NewExitErrorf(modules.ExitFileIO, "cannot access the database: %v", err)
	}
	if keyExists, err = pathExists(encryption.KeyPath(s.dir)); err != nil {
		return false, false, modules.NewExitErrorf(modules.ExitFileIO, "cannot access secret.key: %v", err)
	}
	return dbExists, keyExists, nil
}

// pathExists reports whether path exists, without following a final
// symbolic link.
func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// lock takes the data directory lock without waiting; a lock held by
// another process is reported as a running server.
func lock() error {
	err := modules.Lock()
	if err != nil && modules.ExitCodeOf(err) == modules.ExitConfig {
		return modules.NewExitError(modules.ExitConfig, serverRunningMessage)
	}
	return err
}

// setupOutput is the --json result of setup.
type setupOutput struct {
	// Result is created, updated or unchanged.
	Result        string            `json:"result"`
	DataDir       string            `json:"data_dir"`
	SecretKeyFile string            `json:"secret_key_file"`
	PublicURL     string            `json:"public_url"`
	Settings      map[string]string `json:"settings"`
	Storage       string            `json:"storage"`
	Changes       []setupChange     `json:"changes,omitempty"`
	BackupFile    string            `json:"backup_file,omitempty"`
	// Admin is the administrator that this run created.
	Admin     *setupAdminResult `json:"admin,omitempty"`
	NextSteps []string          `json:"next_steps"`
}

// setupChange is one saved change of the --json result. Before and After
// are left out for settings whose values are not shown.
type setupChange struct {
	Key      string  `json:"key"`
	Before   *string `json:"before,omitempty"`
	After    *string `json:"after,omitempty"`
	Redacted bool    `json:"redacted,omitempty"`
}

// report prints the result: the settings of the setup items and of --set,
// the storage, the administrator created (admin, nil for none), the
// secret.key backup advice for a new installation and the next steps. With
// -q it prints the public URL only.
func (s *setupRun) report(ctx context.Context, db models.Querier, result string, diffs []settings.Diff, backup string, admin *setupAdminResult) error {
	snap, err := settings.Read(ctx, db)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read settings: %v", err)
	}
	admins, err := models.CountActiveAdmins(ctx, db)
	if err != nil {
		return modules.NewExitErrorf(modules.ExitConfig, "failed to read the users: %v", err)
	}
	keys := append(slices.Clone(setupItemKeys), s.setKeys...)
	out := setupOutput{
		Result:        result,
		DataDir:       s.dir,
		SecretKeyFile: encryption.KeyPath(s.dir),
		PublicURL:     snap.String(settings.ServerPublicURL),
		Settings:      make(map[string]string, len(keys)),
		Storage:       models.StorageKindLocal,
		BackupFile:    backup,
		Admin:         admin,
		NextSteps:     s.nextSteps(snap, result, diffs, admin, admins > 0),
	}
	rows := [][]string{{"KEY", "VALUE"}}
	for _, k := range keys {
		v := snap.String(k)
		out.Settings[k] = v
		rows = append(rows, []string{k, displayValue(v)})
	}
	for _, d := range diffs {
		c := setupChange{Key: d.Key, Redacted: d.Redacted}
		if !d.Redacted {
			before, after := d.Before, d.After
			c.Before, c.After = &before, &after
		}
		out.Changes = append(out.Changes, c)
	}

	switch result {
	case "created":
		s.env.Text("Setup completed in %s.", s.dir)
	case "updated":
		s.env.Text("Settings saved.")
	}
	s.env.Text("")
	s.env.Table(rows)
	s.env.Text("Storage: local (%s)", filepath.Join(s.dir, "blobs"))
	if admin != nil {
		s.env.Text("Administrator: %s (ID %d)", admin.Email, admin.ID)
	}
	if result == "created" {
		s.env.Text("")
		s.env.Text("secret.key: %s", out.SecretKeyFile)
		s.env.Text("Back up secret.key now and keep the copy apart from the database backups: without it, " +
			"encrypted files, API keys and other encrypted data cannot be recovered.")
	}
	if len(out.NextSteps) > 0 {
		s.env.Text("")
		s.env.Text("Next steps:")
		for _, step := range out.NextSteps {
			s.env.Text("- %s", step)
		}
	}
	s.env.Quiet(out.PublicURL)
	return s.env.JSON(out)
}

// nextSteps returns what to do after setup: start the server, sign in as
// the administrator created (admin), or create one when there is no active
// administrator (hasAdmin false), and after a change of an encryption
// policy, note that it applies to new uploads only.
func (s *setupRun) nextSteps(snap *settings.Snapshot, result string, diffs []settings.Diff, admin *setupAdminResult, hasAdmin bool) []string {
	var steps []string
	switch result {
	case "created":
		steps = append(steps, "Start the server: "+commandLine(s.dir, "service", "start"))
	case "updated":
		steps = append(steps, "Start the server to apply the changes: "+commandLine(s.dir, "service", "start"))
	}
	switch {
	case admin != nil:
		steps = append(steps, "Sign in at "+snap.String(settings.ServerPublicURL)+"/login as "+admin.Email+".")
	case !hasAdmin:
		steps = append(steps, "Create an administrator: "+
			commandLine(s.dir, "user", "create", "<email>", "--role", "admin", "--generate-password"))
	}
	if slices.ContainsFunc(diffs, func(d settings.Diff) bool {
		return d.Key == settings.EncryptionServerPolicy || d.Key == settings.EncryptionE2EPolicy
	}) {
		steps = append(steps, "The new encryption policy applies to new uploads only; existing files do not change.")
	}
	return steps
}

// commandLine returns the command line that runs args on the data
// directory dir, in double quotes when the path contains a space.
func commandLine(dir string, args ...string) string {
	if strings.ContainsAny(dir, " \t") {
		dir = `"` + dir + `"`
	}
	return strings.Join(append([]string{modules.AppName, "--data-dir", dir}, args...), " ")
}
