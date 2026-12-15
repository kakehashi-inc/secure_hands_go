package settings

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// tableKeys are the keys of the settings table, in its order.
var tableKeys = []string{
	"server.public_url", "server.listen_address", "server.port", "server.tls_cert_file", "server.tls_key_file",
	"server.trusted_proxies",
	"site.default_language", "site.default_timezone",
	"site.name", "site.login_notice", "site.privacy_policy_url", "site.footer_links",
	"encryption.server_policy", "encryption.e2e_policy", "e2e.blob_fallback_max_bytes",
	"upload.max_file_bytes", "upload.chunk_bytes", "upload.parallel", "upload.allow_no_expiry",
	"upload.allow_unlimited_downloads", "upload.max_expiry_days", "upload.max_downloads",
	"upload.user_quota_bytes", "upload.min_free_bytes",
	"requests.enabled", "requests.require_password", "requests.allow_no_expiry", "requests.default_expiry_days",
	"requests.max_files", "requests.max_file_bytes", "requests.received_retention_days",
	"security.password_min_length", "security.totp_policy", "security.session_idle_hours",
	"security.session_absolute_hours", "security.login_max_failures", "security.login_window_minutes",
	"security.api_key_default_days", "security.api_key_max_days", "security.password_reset_enabled",
	"users.default_permissions",
	"logs.ip_mode", "logs.ip_retention_days", "logs.retention_days", "logs.app_file_days",
	"logs.error_file_days", "logs.auth_file_days", "logs.access_file_days", "logs.audit_file_days",
	"hotlink.enabled", "hotlink.allow_video",
	"compat.enabled", "compat.legacy_password_salt",
	"smtp.host", "smtp.port", "smtp.security", "smtp.from_address", "smtp.auth", "smtp.auth_method",
	"smtp.username", "smtp.password", "smtp.tls_verify", "smtp.ca_file", "smtp.from_name", "smtp.reply_to",
	"smtp.envelope_from", "smtp.helo_name", "smtp.timeout_seconds",
}

func TestRegistry(t *testing.T) {
	var keys []string
	keyPattern := regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)
	for _, d := range All() {
		keys = append(keys, d.Key)
		if !keyPattern.MatchString(d.Key) || len(d.Key) < 3 || len(d.Key) > 64 {
			t.Errorf("%s does not follow the key rule", d.Key)
		}
		if !slices.Contains(Sections, d.Section) || d.Section == SectionStorage {
			t.Errorf("%s: section %q", d.Key, d.Section)
		}
		if d.Apply != ApplyImmediate && d.Apply != ApplyRestart {
			t.Errorf("%s: apply %q", d.Key, d.Apply)
		}
		if (d.Apply == ApplyRestart) != strings.HasPrefix(d.Key, ServerPrefix) {
			t.Errorf("%s: only server.* settings take effect after a restart", d.Key)
		}
		if (d.Access == AccessInternal) != (d.Key == CompatLegacyPasswordSalt) {
			t.Errorf("%s: access %q", d.Key, d.Access)
		}
		if d.Secret() && !d.Redact {
			t.Errorf("%s: a secret must be redacted", d.Key)
		}
		if d.Kind == KindEmail && !d.Redact {
			t.Errorf("%s: an email setting must be redacted", d.Key)
		}
		if d.Kind == KindEnum && !slices.Contains(d.Choices, d.Default) {
			t.Errorf("%s: default %q is not a choice", d.Key, d.Default)
		}
		// Every default is already in stored form.
		if d.Default != "" {
			if got, err := normalize(d, d.Default, false); err != nil || got != d.Default {
				t.Errorf("%s: default %q normalizes to %q, %v", d.Key, d.Default, got, err)
			}
		}
	}
	if !slices.Equal(keys, tableKeys) {
		t.Errorf("defined keys differ from the settings table:\n got %v\nwant %v", keys, tableKeys)
	}
	if _, ok := Lookup("server.api_port"); ok {
		t.Error("Lookup found an undefined key")
	}
	for key, want := range map[string]string{
		ServerPublicURL: "always", SMTPHost: "always", SMTPPassword: "smtp.auth=true", SMTPUsername: "smtp.auth=true",
		SiteName: "none", SMTPReplyTo: "none",
	} {
		if got := mustLookup(key).Required.String(); got != want {
			t.Errorf("%s required %q, want %q", key, got, want)
		}
	}
}
