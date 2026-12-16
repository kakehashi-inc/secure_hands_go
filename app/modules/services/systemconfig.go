package services

import (
	"secure_hands/app/modules/settings"
)

// MaxFilesPerUpload is how many files one drop or selection of files may
// add to the upload queue.
const MaxFilesPerUpload = 1000

// SystemLimits are the upload limits in GET /system/config. A zero
// MaxExpiryDays or MaxDownloads is no limit. Parallel is how many chunks an
// upload client sends at once.
type SystemLimits struct {
	MaxFileBytes            int64 `json:"max_file_bytes"`
	MaxFilesPerUpload       int64 `json:"max_files_per_upload"`
	MaxExpiryDays           int64 `json:"max_expiry_days"`
	MaxDownloads            int64 `json:"max_downloads"`
	AllowNoExpiry           bool  `json:"allow_no_expiry"`
	AllowUnlimitedDownloads bool  `json:"allow_unlimited_downloads"`
	ChunkSize               int64 `json:"chunk_size"`
	Parallel                int64 `json:"parallel"`
}

// SystemEncryption is the encryption policy in GET /system/config.
type SystemEncryption struct {
	// Server is unavailable, optional_off, optional_on or required.
	Server string `json:"server"`
	// E2E is unavailable, optional or required.
	E2E             string `json:"e2e"`
	E2EBlobMaxBytes int64  `json:"e2e_blob_max_bytes"`
}

// SystemFeatures tells which features the site offers.
type SystemFeatures struct {
	Requests               bool `json:"requests"`
	Hotlinks               bool `json:"hotlinks"`
	E2EAvailable           bool `json:"e2e_available"`
	ServiceWorkerDownloads bool `json:"service_worker_downloads"`
}

// SystemRequests are the values of new file request links in GET
// /system/config. DefaultExpiryDays is the expiry given when none is chosen
// (0 is no expiry). MaxFiles and MaxFileBytes are the values given when
// none is chosen and the most that users other than administrators may
// choose. RequirePassword is set when every link needs an access password.
type SystemRequests struct {
	DefaultExpiryDays int64 `json:"default_expiry_days"`
	AllowNoExpiry     bool  `json:"allow_no_expiry"`
	MaxFiles          int64 `json:"max_files"`
	MaxFileBytes      int64 `json:"max_file_bytes"`
	RequirePassword   bool  `json:"require_password"`
}

// SystemConfig is the answer of GET /system/config: the site values that
// the screens and the CLI read.
type SystemConfig struct {
	SiteName               string                `json:"site_name"`
	LogoURL                *string               `json:"logo_url"`
	PrivacyPolicyURL       *string               `json:"privacy_policy_url"`
	FooterLinks            []settings.FooterLink `json:"footer_links"`
	LoginNotice            string                `json:"login_notice"`
	Limits                 SystemLimits          `json:"limits"`
	Requests               SystemRequests        `json:"requests"`
	Encryption             SystemEncryption      `json:"encryption"`
	Features               SystemFeatures        `json:"features"`
	MailAvailable          bool                  `json:"mail_available"`
	PasswordResetAvailable bool                  `json:"password_reset_available"`
}

// NewSystemConfig returns the site values of snap for a site that browsers
// reach over HTTPS when https is set. Over plain HTTP the downloads through
// the Service Worker are unavailable, and end-to-end encryption is
// unavailable unless the public URL is still a secure connection for
// browsers (an http URL of the local host, settings.IsSecurePublicURL).
// Mail is available when smtp.host is set, and password reset when mail is
// available and security.password_reset_enabled is on. logoURL is the URL
// path of the logo (LogoURL), nil while none is set.
func NewSystemConfig(snap *settings.Snapshot, https bool, logoURL *string) SystemConfig {
	cfg := SystemConfig{
		SiteName:    snap.String(settings.SiteName),
		LogoURL:     logoURL,
		FooterLinks: snap.FooterLinks(),
		LoginNotice: snap.String(settings.SiteLoginNotice),
		Limits: SystemLimits{
			MaxFileBytes:            snap.Int(settings.UploadMaxFileBytes),
			MaxFilesPerUpload:       MaxFilesPerUpload,
			MaxExpiryDays:           snap.Int(settings.UploadMaxExpiryDays),
			MaxDownloads:            snap.Int(settings.UploadMaxDownloads),
			AllowNoExpiry:           snap.Bool(settings.UploadAllowNoExpiry),
			AllowUnlimitedDownloads: snap.Bool(settings.UploadAllowUnlimitedDownloads),
			ChunkSize:               snap.Int(settings.UploadChunkBytes),
			Parallel:                snap.Int(settings.UploadParallel),
		},
		Requests: SystemRequests{
			DefaultExpiryDays: snap.Int(settings.RequestsDefaultExpiryDays),
			AllowNoExpiry:     snap.Bool(settings.RequestsAllowNoExpiry),
			MaxFiles:          snap.Int(settings.RequestsMaxFiles),
			MaxFileBytes:      snap.Int(settings.RequestsMaxFileBytes),
			RequirePassword:   snap.Bool(settings.RequestsRequirePassword),
		},
		Encryption: SystemEncryption{
			Server:          serverEncryption(snap.String(settings.EncryptionServerPolicy)),
			E2E:             e2eEncryption(snap.String(settings.EncryptionE2EPolicy), https || secureURL(snap)),
			E2EBlobMaxBytes: snap.Int(settings.E2EBlobFallbackMaxBytes),
		},
		MailAvailable: snap.String(settings.SMTPHost) != "",
	}
	if cfg.FooterLinks == nil {
		cfg.FooterLinks = []settings.FooterLink{}
	}
	if u := snap.String(settings.SitePrivacyPolicyURL); u != "" {
		cfg.PrivacyPolicyURL = &u
	}
	cfg.Features = SystemFeatures{
		Requests:               snap.Bool(settings.RequestsEnabled),
		Hotlinks:               snap.Bool(settings.HotlinkEnabled),
		E2EAvailable:           cfg.Encryption.E2E != encryptionUnavailable,
		ServiceWorkerDownloads: https,
	}
	cfg.PasswordResetAvailable = cfg.MailAvailable && snap.Bool(settings.SecurityPasswordResetEnabled)
	return cfg
}

// encryptionUnavailable is the encryption policy of a disabled kind of
// encryption in SystemEncryption.
const encryptionUnavailable = "unavailable"

// serverEncryption returns the server value of SystemEncryption for
// encryption.server_policy.
func serverEncryption(policy string) string {
	if policy == settings.PolicyDisabled {
		return encryptionUnavailable
	}
	return policy
}

// e2eEncryption returns the e2e value of SystemEncryption for
// encryption.e2e_policy on a site whose public URL is a secure connection
// for browsers when secure is set.
func e2eEncryption(policy string, secure bool) string {
	switch {
	case !secure || policy == settings.PolicyDisabled:
		return encryptionUnavailable
	case policy == settings.PolicyRequired:
		return settings.PolicyRequired
	}
	return "optional"
}

// secureURL reports whether the public URL of snap is a secure connection
// for browsers (settings.IsSecurePublicURL).
func secureURL(snap *settings.Snapshot) bool {
	return settings.IsSecurePublicURL(snap.String(settings.ServerPublicURL))
}

// E2EAvailable reports whether end-to-end encryption can be used under
// snap: its policy is not disabled and the public URL is a secure
// connection for browsers. Otherwise it is off everywhere, whatever the
// policy says.
func E2EAvailable(snap *settings.Snapshot) bool {
	return e2eEncryption(snap.String(settings.EncryptionE2EPolicy), secureURL(snap)) != encryptionUnavailable
}
