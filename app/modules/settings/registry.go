// Package settings defines every server setting in one place (type, default,
// range, required condition, secrecy, when a change takes effect, who can
// change it and its section of the settings screen), validates and stores
// changes, and keeps the typed snapshot that the server reads.
package settings

import (
	"slices"
	"strconv"
	"time"

	"secure_hands/app/modules/i18n"
)

// Kind is the type of a setting value.
type Kind string

// Kinds of setting values. The stored text of each kind is described in
// normalize.
const (
	KindBool     Kind = "bool"
	KindInt      Kind = "int"
	KindBytes    Kind = "bytes"
	KindEnum     Kind = "enum"
	KindString   Kind = "string"
	KindURL      Kind = "url"
	KindIP       Kind = "ip"
	KindHost     Kind = "host"
	KindEmail    Kind = "email"
	KindPath     Kind = "path"
	KindCIDRList Kind = "cidr_list"
	KindJSON     Kind = "json"
	KindSecret   Kind = "secret"
)

// Apply tells when a saved change takes effect.
type Apply string

const (
	// ApplyImmediate takes effect on the next request.
	ApplyImmediate Apply = "immediate"
	// ApplyRestart takes effect when the server starts again.
	ApplyRestart Apply = "restart"
)

// Access tells who can change and see a setting.
type Access string

const (
	// AccessAdmin settings can be changed by an admin on the settings screen,
	// through the API and with the CLI.
	AccessAdmin Access = "admin"
	// AccessInternal settings are written only by the migration script and
	// are never shown or changed by the screen, the API or the CLI.
	AccessInternal Access = "internal"
)

// Section is the ID of a section of the settings screen. The same ID is the
// value of /admin/settings/:section and of "settings list --category".
type Section string

// Sections of the settings screen. SectionStorage has no setting keys; its
// form uses the storage backend API.
const (
	SectionGeneral    Section = "general"
	SectionBranding   Section = "branding"
	SectionUploads    Section = "uploads"
	SectionHotlink    Section = "hotlink"
	SectionRequests   Section = "requests"
	SectionEncryption Section = "encryption"
	SectionSecurity   Section = "security"
	SectionLogs       Section = "logs"
	SectionMail       Section = "mail"
	SectionStorage    Section = "storage"
)

// Sections lists every section in the order of the settings screen.
var Sections = []Section{
	SectionGeneral, SectionBranding, SectionUploads, SectionHotlink, SectionRequests,
	SectionEncryption, SectionSecurity, SectionLogs, SectionMail, SectionStorage,
}

// Requirement is the required condition of a setting, shown as "required",
// "optional" or "required when <key> is <value>" on the settings screen and
// in the REQUIRED column of "settings schema". It is a display attribute;
// the conditions are enforced by the cross-setting rules.
type Requirement struct {
	// Always is true for a setting that is always required.
	Always bool
	// WhenKey and WhenValue make the setting required while WhenKey has the
	// stored value WhenValue.
	WhenKey, WhenValue string
}

// String returns "always", "none" or "<key>=<value>".
func (r Requirement) String() string {
	switch {
	case r.Always:
		return "always"
	case r.WhenKey != "":
		return r.WhenKey + "=" + r.WhenValue
	default:
		return "none"
	}
}

// Definition describes one setting.
type Definition struct {
	Key  string
	Kind Kind
	// Default is the value in stored form used when no row is saved. A row
	// whose value equals Default is never kept.
	Default string
	// Min and Max bound an int or bytes value, and Step is the unit a bytes
	// value must be a multiple of (0 for any).
	Min, Max, Step uint64
	// MinLength and MaxLength bound a string value in characters and a
	// secret value in bytes.
	MinLength, MaxLength int
	// Choices are the values of an enum.
	Choices  []string
	Apply    Apply
	Access   Access
	Required Requirement
	Section  Section
	// Redact keeps the value out of logs and the audit log, which record only
	// the key: secrets and settings that hold email addresses.
	Redact bool
	// check validates and normalizes the value further after the checks of
	// its kind; it returns the stored form.
	check func(string) (string, error)
	// checkFile runs the checks of a saved change that read files.
	checkFile func(string) error
}

// Secret reports whether the value is stored encrypted and never shown.
func (d Definition) Secret() bool {
	return d.Kind == KindSecret
}

// Size units of bytes settings.
const (
	KiB uint64 = 1 << 10
	MiB uint64 = 1 << 20
	GiB uint64 = 1 << 30
	TiB uint64 = 1 << 40
	PiB uint64 = 1 << 50
)

// RevisionCheckInterval is how long a snapshot is used before the next read
// of system_state.settings_revision.
const RevisionCheckInterval = 2 * time.Second

// Code defaults of the public listener.
const (
	DefaultListenAddress = "127.0.0.1"
	DefaultPort          = 8080
)

// ServerPrefix starts the keys of the server.* settings, which take effect
// only after a restart.
const ServerPrefix = "server."

// Setting keys.
const (
	ServerPublicURL      = "server.public_url"
	ServerListenAddress  = "server.listen_address"
	ServerPort           = "server.port"
	ServerTLSCertFile    = "server.tls_cert_file"
	ServerTLSKeyFile     = "server.tls_key_file"
	ServerTrustedProxies = "server.trusted_proxies"

	SiteDefaultLanguage  = "site.default_language"
	SiteDefaultTimezone  = "site.default_timezone"
	SiteName             = "site.name"
	SiteLoginNotice      = "site.login_notice"
	SitePrivacyPolicyURL = "site.privacy_policy_url"
	SiteFooterLinks      = "site.footer_links"

	EncryptionServerPolicy  = "encryption.server_policy"
	EncryptionE2EPolicy     = "encryption.e2e_policy"
	E2EBlobFallbackMaxBytes = "e2e.blob_fallback_max_bytes"

	UploadMaxFileBytes            = "upload.max_file_bytes"
	UploadChunkBytes              = "upload.chunk_bytes"
	UploadParallel                = "upload.parallel"
	UploadAllowNoExpiry           = "upload.allow_no_expiry"
	UploadAllowUnlimitedDownloads = "upload.allow_unlimited_downloads"
	UploadMaxExpiryDays           = "upload.max_expiry_days"
	UploadMaxDownloads            = "upload.max_downloads"
	UploadUserQuotaBytes          = "upload.user_quota_bytes"
	UploadMinFreeBytes            = "upload.min_free_bytes"

	RequestsEnabled               = "requests.enabled"
	RequestsRequirePassword       = "requests.require_password"
	RequestsAllowNoExpiry         = "requests.allow_no_expiry"
	RequestsDefaultExpiryDays     = "requests.default_expiry_days"
	RequestsMaxFiles              = "requests.max_files"
	RequestsMaxFileBytes          = "requests.max_file_bytes"
	RequestsReceivedRetentionDays = "requests.received_retention_days"

	SecurityPasswordMinLength    = "security.password_min_length"
	SecurityTOTPPolicy           = "security.totp_policy"
	SecuritySessionIdleHours     = "security.session_idle_hours"
	SecuritySessionAbsoluteHours = "security.session_absolute_hours"
	SecurityLoginMaxFailures     = "security.login_max_failures"
	SecurityLoginWindowMinutes   = "security.login_window_minutes"
	SecurityAPIKeyDefaultDays    = "security.api_key_default_days"
	SecurityAPIKeyMaxDays        = "security.api_key_max_days"
	SecurityPasswordResetEnabled = "security.password_reset_enabled"

	UsersDefaultPermissions = "users.default_permissions"

	LogsIPMode          = "logs.ip_mode"
	LogsIPRetentionDays = "logs.ip_retention_days"
	LogsRetentionDays   = "logs.retention_days"
	LogsAppFileDays     = "logs.app_file_days"
	LogsErrorFileDays   = "logs.error_file_days"
	LogsAuthFileDays    = "logs.auth_file_days"
	LogsAccessFileDays  = "logs.access_file_days"
	LogsAuditFileDays   = "logs.audit_file_days"

	HotlinkEnabled    = "hotlink.enabled"
	HotlinkAllowVideo = "hotlink.allow_video"

	CompatEnabled            = "compat.enabled"
	CompatLegacyPasswordSalt = "compat.legacy_password_salt"

	SMTPHost           = "smtp.host"
	SMTPPort           = "smtp.port"
	SMTPSecurity       = "smtp.security"
	SMTPFromAddress    = "smtp.from_address"
	SMTPAuth           = "smtp.auth"
	SMTPAuthMethod     = "smtp.auth_method"
	SMTPUsername       = "smtp.username"
	SMTPPassword       = "smtp.password"
	SMTPTLSVerify      = "smtp.tls_verify"
	SMTPCAFile         = "smtp.ca_file"
	SMTPFromName       = "smtp.from_name"
	SMTPReplyTo        = "smtp.reply_to"
	SMTPEnvelopeFrom   = "smtp.envelope_from"
	SMTPHeloName       = "smtp.helo_name"
	SMTPTimeoutSeconds = "smtp.timeout_seconds"
)

// Values of the enum settings.
const (
	PolicyDisabled    = "disabled"
	PolicyOptionalOff = "optional_off"
	PolicyOptionalOn  = "optional_on"
	PolicyRequired    = "required"

	TOTPOptional = "optional"
	TOTPAdmins   = "admins"
	TOTPAll      = "all"

	IPModeFull      = "full"
	IPModeTruncated = "truncated"
	IPModeNone      = "none"

	SMTPSecurityNone     = "none"
	SMTPSecuritySTARTTLS = "starttls"
	SMTPSecurityTLS      = "tls"

	SMTPAuthAuto    = "auto"
	SMTPAuthPlain   = "plain"
	SMTPAuthLogin   = "login"
	SMTPAuthCRAMMD5 = "cram_md5"
)

var policies = []string{PolicyDisabled, PolicyOptionalOff, PolicyOptionalOn, PolicyRequired}

// definitions lists every setting in the order of the settings table.
var definitions = []Definition{
	// server: restart, general
	{Key: ServerPublicURL, Kind: KindURL, Apply: ApplyRestart, Section: SectionGeneral,
		Required: Requirement{Always: true}, check: normalizePublicURL},
	{Key: ServerListenAddress, Kind: KindIP, Default: DefaultListenAddress, Apply: ApplyRestart, Section: SectionGeneral},
	{Key: ServerPort, Kind: KindInt, Default: strconv.Itoa(DefaultPort), Min: 1, Max: 65535,
		Apply: ApplyRestart, Section: SectionGeneral},
	{Key: ServerTLSCertFile, Kind: KindPath, Apply: ApplyRestart, Section: SectionGeneral},
	{Key: ServerTLSKeyFile, Kind: KindPath, Apply: ApplyRestart, Section: SectionGeneral},
	{Key: ServerTrustedProxies, Kind: KindCIDRList, Default: "127.0.0.1/32,::1/128", Max: maxTrustedProxies,
		Apply: ApplyRestart, Section: SectionGeneral},

	// site: defaults of new users, general
	{Key: SiteDefaultLanguage, Kind: KindEnum, Default: "ja", Choices: i18n.Languages, Section: SectionGeneral},
	{Key: SiteDefaultTimezone, Kind: KindString, Default: "Asia/Tokyo", Section: SectionGeneral, check: normalizeTimeZone},

	// site: branding
	{Key: SiteName, Kind: KindString, Default: "SecureHands", MinLength: 1, MaxLength: 64,
		Section: SectionBranding, check: lineText},
	{Key: SiteLoginNotice, Kind: KindString, MaxLength: 1000, Section: SectionBranding, check: multilineText},
	{Key: SitePrivacyPolicyURL, Kind: KindURL, Section: SectionBranding, check: normalizeHTTPSURL},
	{Key: SiteFooterLinks, Kind: KindJSON, Default: "[]", Section: SectionBranding, check: normalizeFooterLinks},

	// encryption
	{Key: EncryptionServerPolicy, Kind: KindEnum, Default: PolicyOptionalOn, Choices: policies, Section: SectionEncryption},
	{Key: EncryptionE2EPolicy, Kind: KindEnum, Default: PolicyOptionalOff, Choices: policies, Section: SectionEncryption},
	{Key: E2EBlobFallbackMaxBytes, Kind: KindBytes, Default: strconv.FormatUint(500*MiB, 10),
		Min: 64 * MiB, Max: 4 * GiB, Section: SectionEncryption},

	// upload: uploads
	{Key: UploadMaxFileBytes, Kind: KindBytes, Default: strconv.FormatUint(10*GiB, 10),
		Min: MiB, Max: 625 * GiB, Section: SectionUploads},
	{Key: UploadChunkBytes, Kind: KindBytes, Default: strconv.FormatUint(8*MiB, 10),
		Min: 5 * MiB, Max: 64 * MiB, Step: MiB, Section: SectionUploads},
	{Key: UploadParallel, Kind: KindInt, Default: "3", Min: 1, Max: 4, Section: SectionUploads},
	{Key: UploadAllowNoExpiry, Kind: KindBool, Default: "true", Section: SectionUploads},
	{Key: UploadAllowUnlimitedDownloads, Kind: KindBool, Default: "true", Section: SectionUploads},
	{Key: UploadMaxExpiryDays, Kind: KindInt, Default: "0", Max: 3650, Section: SectionUploads},
	{Key: UploadMaxDownloads, Kind: KindInt, Default: "0", Max: 1000000, Section: SectionUploads},
	{Key: UploadUserQuotaBytes, Kind: KindBytes, Default: "0", Max: PiB, Section: SectionUploads},
	{Key: UploadMinFreeBytes, Kind: KindBytes, Default: strconv.FormatUint(GiB, 10), Max: TiB, Section: SectionUploads},

	// requests
	{Key: RequestsEnabled, Kind: KindBool, Default: "true", Section: SectionRequests},
	{Key: RequestsRequirePassword, Kind: KindBool, Default: "false", Section: SectionRequests},
	{Key: RequestsAllowNoExpiry, Kind: KindBool, Default: "false", Section: SectionRequests},
	{Key: RequestsDefaultExpiryDays, Kind: KindInt, Default: "14", Max: 3650, Section: SectionRequests},
	{Key: RequestsMaxFiles, Kind: KindInt, Default: "100", Min: 1, Max: 10000, Section: SectionRequests},
	{Key: RequestsMaxFileBytes, Kind: KindBytes, Default: strconv.FormatUint(10*GiB, 10),
		Min: MiB, Max: 625 * GiB, Section: SectionRequests},
	{Key: RequestsReceivedRetentionDays, Kind: KindInt, Default: "0", Max: 3650, Section: SectionRequests},

	// security
	{Key: SecurityPasswordMinLength, Kind: KindInt, Default: "12", Min: 8, Max: 64, Section: SectionSecurity},
	{Key: SecurityTOTPPolicy, Kind: KindEnum, Default: TOTPOptional,
		Choices: []string{TOTPOptional, TOTPAdmins, TOTPAll}, Section: SectionSecurity},
	{Key: SecuritySessionIdleHours, Kind: KindInt, Default: "168", Min: 1, Max: 720, Section: SectionSecurity},
	{Key: SecuritySessionAbsoluteHours, Kind: KindInt, Default: "720", Min: 1, Max: 2160, Section: SectionSecurity},
	{Key: SecurityLoginMaxFailures, Kind: KindInt, Default: "10", Min: 3, Max: 100, Section: SectionSecurity},
	{Key: SecurityLoginWindowMinutes, Kind: KindInt, Default: "15", Min: 1, Max: 1440, Section: SectionSecurity},
	{Key: SecurityAPIKeyDefaultDays, Kind: KindInt, Default: "90", Min: 1, Max: 365, Section: SectionSecurity},
	{Key: SecurityAPIKeyMaxDays, Kind: KindInt, Default: "365", Min: 1, Max: 365, Section: SectionSecurity},
	{Key: SecurityPasswordResetEnabled, Kind: KindBool, Default: "false", Section: SectionSecurity},

	// users: general
	{Key: UsersDefaultPermissions, Kind: KindJSON, Default: `["requests.create","api_keys.create"]`,
		Section: SectionGeneral, check: normalizePermissions},

	// logs
	{Key: LogsIPMode, Kind: KindEnum, Default: IPModeFull,
		Choices: []string{IPModeFull, IPModeTruncated, IPModeNone}, Section: SectionLogs},
	{Key: LogsIPRetentionDays, Kind: KindInt, Default: "90", Min: 1, Max: 3650, Section: SectionLogs},
	{Key: LogsRetentionDays, Kind: KindInt, Default: "365", Min: 30, Max: 3650, Section: SectionLogs},
	{Key: LogsAppFileDays, Kind: KindInt, Default: "30", Min: 1, Max: 3650, Section: SectionLogs},
	{Key: LogsErrorFileDays, Kind: KindInt, Default: "90", Min: 1, Max: 3650, Section: SectionLogs},
	{Key: LogsAuthFileDays, Kind: KindInt, Default: "90", Min: 1, Max: 3650, Section: SectionLogs},
	{Key: LogsAccessFileDays, Kind: KindInt, Default: "30", Min: 1, Max: 3650, Section: SectionLogs},
	{Key: LogsAuditFileDays, Kind: KindInt, Default: "90", Min: 1, Max: 3650, Section: SectionLogs},

	// hotlink
	{Key: HotlinkEnabled, Kind: KindBool, Default: "true", Section: SectionHotlink},
	{Key: HotlinkAllowVideo, Kind: KindBool, Default: "false", Section: SectionHotlink},

	// compat: general
	{Key: CompatEnabled, Kind: KindBool, Default: "false", Section: SectionGeneral},
	{Key: CompatLegacyPasswordSalt, Kind: KindSecret, MinLength: 1, MaxLength: maxSecretBytes,
		Access: AccessInternal, Section: SectionGeneral, Redact: true},

	// smtp: mail
	{Key: SMTPHost, Kind: KindHost, Required: Requirement{Always: true}, Section: SectionMail},
	{Key: SMTPPort, Kind: KindInt, Default: "0", Max: 65535, Required: Requirement{Always: true}, Section: SectionMail},
	{Key: SMTPSecurity, Kind: KindEnum, Default: SMTPSecuritySTARTTLS,
		Choices:  []string{SMTPSecurityNone, SMTPSecuritySTARTTLS, SMTPSecurityTLS},
		Required: Requirement{Always: true}, Section: SectionMail},
	{Key: SMTPFromAddress, Kind: KindEmail, Required: Requirement{Always: true}, Section: SectionMail, Redact: true},
	{Key: SMTPAuth, Kind: KindBool, Default: "false", Section: SectionMail},
	{Key: SMTPAuthMethod, Kind: KindEnum, Default: SMTPAuthAuto,
		Choices: []string{SMTPAuthAuto, SMTPAuthPlain, SMTPAuthLogin, SMTPAuthCRAMMD5}, Section: SectionMail},
	{Key: SMTPUsername, Kind: KindString, MaxLength: 254, Required: Requirement{WhenKey: SMTPAuth, WhenValue: "true"},
		Section: SectionMail, Redact: true, check: credentialText},
	{Key: SMTPPassword, Kind: KindSecret, MinLength: 1, MaxLength: maxSecretBytes,
		Required: Requirement{WhenKey: SMTPAuth, WhenValue: "true"}, Section: SectionMail, Redact: true},
	{Key: SMTPTLSVerify, Kind: KindBool, Default: "true", Section: SectionMail},
	{Key: SMTPCAFile, Kind: KindPath, Section: SectionMail, checkFile: checkCAFile},
	{Key: SMTPFromName, Kind: KindString, MaxLength: 100, Section: SectionMail, check: lineText},
	{Key: SMTPReplyTo, Kind: KindEmail, Section: SectionMail, Redact: true},
	{Key: SMTPEnvelopeFrom, Kind: KindEmail, Section: SectionMail, Redact: true},
	{Key: SMTPHeloName, Kind: KindHost, Section: SectionMail},
	{Key: SMTPTimeoutSeconds, Kind: KindInt, Default: "10", Min: 1, Max: 20, Section: SectionMail},
}

// index maps every key to its position in definitions.
var index = func() map[string]int {
	m := make(map[string]int, len(definitions))
	for i := range definitions {
		d := &definitions[i]
		if d.Apply == "" {
			d.Apply = ApplyImmediate
		}
		if d.Access == "" {
			d.Access = AccessAdmin
		}
		m[d.Key] = i
	}
	return m
}()

// All returns every definition in the order of the settings table.
func All() []Definition {
	return slices.Clone(definitions)
}

// Lookup returns the definition of key.
func Lookup(key string) (Definition, bool) {
	i, ok := index[key]
	if !ok {
		return Definition{}, false
	}
	return definitions[i], true
}

// mustLookup returns the definition of a key that the package defines.
func mustLookup(key string) Definition {
	d, ok := Lookup(key)
	if !ok {
		panic("settings: undefined key " + key)
	}
	return d
}
