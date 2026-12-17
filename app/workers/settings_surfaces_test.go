package workers

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// settingSamples returns, for every setting that an administrator changes,
// the assignments "KEY=VALUE" of a value other than its default, with the
// other settings that the rules between settings need for it; dir receives
// the certificate files that the path settings name.
func settingSamples(t *testing.T, dir string) map[string][]string {
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeTestCert(t, cert, key, "localhost", time.Now())
	pair := []string{settings.ServerTLSCertFile + "=" + cert, settings.ServerTLSKeyFile + "=" + key}
	mailHost := []string{settings.SMTPHost + "=mail.example.org", settings.SMTPFromAddress + "=sender@example.org"}
	one := func(key, value string) []string { return []string{key + "=" + value} }
	return map[string][]string{
		settings.ServerPublicURL:      one(settings.ServerPublicURL, "https://other.example.org"),
		settings.ServerListenAddress:  one(settings.ServerListenAddress, "::1"),
		settings.ServerPort:           one(settings.ServerPort, "8443"),
		settings.ServerTLSCertFile:    pair,
		settings.ServerTLSKeyFile:     pair,
		settings.ServerTrustedProxies: one(settings.ServerTrustedProxies, "10.0.0.0/8"),

		settings.SiteDefaultLanguage:  one(settings.SiteDefaultLanguage, "en"),
		settings.SiteDefaultTimezone:  one(settings.SiteDefaultTimezone, "UTC"),
		settings.SiteName:             one(settings.SiteName, "Box"),
		settings.SiteLoginNotice:      one(settings.SiteLoginNotice, "Sign in with the login ID of your account."),
		settings.SitePrivacyPolicyURL: one(settings.SitePrivacyPolicyURL, "https://example.org/privacy"),
		settings.SiteFooterLinks:      one(settings.SiteFooterLinks, `[{"label":"Help","url":"https://example.org/help"}]`),

		settings.EncryptionServerPolicy:  one(settings.EncryptionServerPolicy, settings.PolicyRequired),
		settings.EncryptionE2EPolicy:     one(settings.EncryptionE2EPolicy, settings.PolicyOptionalOn),
		settings.E2EBlobFallbackMaxBytes: one(settings.E2EBlobFallbackMaxBytes, "1073741824"),

		settings.UploadMaxFileBytes:            one(settings.UploadMaxFileBytes, "21474836480"),
		settings.UploadChunkBytes:              one(settings.UploadChunkBytes, "16777216"),
		settings.UploadParallel:                one(settings.UploadParallel, "2"),
		settings.UploadAllowNoExpiry:           one(settings.UploadAllowNoExpiry, "false"),
		settings.UploadAllowUnlimitedDownloads: one(settings.UploadAllowUnlimitedDownloads, "false"),
		settings.UploadMaxExpiryDays:           {settings.UploadMaxExpiryDays + "=30", settings.UploadAllowNoExpiry + "=false"},
		settings.UploadMaxDownloads:            {settings.UploadMaxDownloads + "=100", settings.UploadAllowUnlimitedDownloads + "=false"},
		settings.UploadUserQuotaBytes:          one(settings.UploadUserQuotaBytes, "1073741824"),
		settings.UploadMinFreeBytes:            one(settings.UploadMinFreeBytes, "2147483648"),

		settings.RequestsEnabled:               one(settings.RequestsEnabled, "false"),
		settings.RequestsRequirePassword:       one(settings.RequestsRequirePassword, "true"),
		settings.RequestsAllowNoExpiry:         one(settings.RequestsAllowNoExpiry, "true"),
		settings.RequestsDefaultExpiryDays:     one(settings.RequestsDefaultExpiryDays, "7"),
		settings.RequestsMaxFiles:              one(settings.RequestsMaxFiles, "50"),
		settings.RequestsMaxFileBytes:          one(settings.RequestsMaxFileBytes, "1073741824"),
		settings.RequestsReceivedRetentionDays: one(settings.RequestsReceivedRetentionDays, "30"),

		settings.SecurityPasswordMinLength:    one(settings.SecurityPasswordMinLength, "16"),
		settings.SecurityTOTPPolicy:           one(settings.SecurityTOTPPolicy, settings.TOTPAdmins),
		settings.SecuritySessionIdleHours:     one(settings.SecuritySessionIdleHours, "24"),
		settings.SecuritySessionAbsoluteHours: one(settings.SecuritySessionAbsoluteHours, "240"),
		settings.SecurityLoginMaxFailures:     one(settings.SecurityLoginMaxFailures, "5"),
		settings.SecurityLoginWindowMinutes:   one(settings.SecurityLoginWindowMinutes, "30"),
		settings.SecurityAPIKeyDefaultDays:    one(settings.SecurityAPIKeyDefaultDays, "30"),
		settings.SecurityAPIKeyMaxDays:        one(settings.SecurityAPIKeyMaxDays, "180"),
		settings.SecurityPasswordResetEnabled: one(settings.SecurityPasswordResetEnabled, "true"),

		settings.UsersDefaultPermissions: one(settings.UsersDefaultPermissions, `["requests.create"]`),

		settings.LogsIPMode:          one(settings.LogsIPMode, settings.IPModeTruncated),
		settings.LogsIPRetentionDays: one(settings.LogsIPRetentionDays, "30"),
		settings.LogsRetentionDays:   one(settings.LogsRetentionDays, "400"),
		settings.LogsAppFileDays:     one(settings.LogsAppFileDays, "10"),
		settings.LogsErrorFileDays:   one(settings.LogsErrorFileDays, "10"),
		settings.LogsAuthFileDays:    one(settings.LogsAuthFileDays, "10"),
		settings.LogsAccessFileDays:  one(settings.LogsAccessFileDays, "10"),
		settings.LogsAuditFileDays:   one(settings.LogsAuditFileDays, "10"),

		settings.HotlinkEnabled:    one(settings.HotlinkEnabled, "false"),
		settings.HotlinkAllowVideo: one(settings.HotlinkAllowVideo, "true"),

		settings.CompatEnabled: one(settings.CompatEnabled, "true"),

		settings.SMTPHost:           mailHost,
		settings.SMTPPort:           one(settings.SMTPPort, "2525"),
		settings.SMTPSecurity:       one(settings.SMTPSecurity, settings.SMTPSecurityTLS),
		settings.SMTPFromAddress:    mailHost,
		settings.SMTPAuth:           one(settings.SMTPAuth, "true"),
		settings.SMTPAuthMethod:     one(settings.SMTPAuthMethod, settings.SMTPAuthPlain),
		settings.SMTPUsername:       one(settings.SMTPUsername, "mailer"),
		settings.SMTPPassword:       one(settings.SMTPPassword, "a mail password"),
		settings.SMTPTLSVerify:      one(settings.SMTPTLSVerify, "false"),
		settings.SMTPCAFile:         one(settings.SMTPCAFile, cert),
		settings.SMTPFromName:       one(settings.SMTPFromName, "Box"),
		settings.SMTPReplyTo:        one(settings.SMTPReplyTo, "reply@example.org"),
		settings.SMTPEnvelopeFrom:   one(settings.SMTPEnvelopeFrom, "bounce@example.org"),
		settings.SMTPHeloName:       one(settings.SMTPHeloName, "mail.example.org"),
		settings.SMTPTimeoutSeconds: one(settings.SMTPTimeoutSeconds, "15"),
	}
}

// TestEveryAdminSettingChangeable checks, from the definitions of the
// settings, that an administrator can change every setting through each
// of the three ways, so that no setting can be changed by the CLI only:
// the settings screen (GET /settings/schema lists the setting in a section
// of the screen, whose form shows every definition of its section), the
// API (PATCH /settings) and the CLI in both modes (settings set and
// settings reset, a secret through --secret-file). Each change saves a
// value other than the one before, which the next change brings back.
func TestEveryAdminSettingChangeable(t *testing.T) {
	ctx := context.Background()
	f := newAPIFixture(t)
	samples := settingSamples(t, t.TempDir())
	var defs []settings.Definition
	for _, d := range settings.All() {
		if d.Access == settings.AccessAdmin {
			defs = append(defs, d)
		}
	}
	if len(defs) < 60 {
		t.Fatalf("only %d settings", len(defs))
	}

	// The screen: every setting is in the schema, in a section of the
	// settings screen that has setting keys.
	var schema struct {
		Items []struct {
			Key      string `json:"key"`
			Category string `json:"category"`
		} `json:"items"`
	}
	rec := f.do(t, http.MethodGet, "/api/v1/settings/schema", "", f.newSession(t, f.admin))
	if err := json.Unmarshal(rec.Body.Bytes(), &schema); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("GET /settings/schema = %d %s, %v", rec.Code, rec.Body, err)
	}
	if len(schema.Items) != len(defs) {
		t.Errorf("the schema lists %d settings, want %d", len(schema.Items), len(defs))
	}

	load := func(t *testing.T) *settings.Snapshot {
		t.Helper()
		snap, err := settings.Load(ctx, f.c.db)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	// state is what the settings screen tells of a setting: whether a
	// secret is set, or the stored text of any other setting.
	state := func(snap *settings.Snapshot, d settings.Definition) string {
		if d.Secret() {
			return strconv.FormatBool(snap.SecretSet(d.Key))
		}
		return strconv.FormatBool(snap.IsStored(d.Key)) + " " + snap.String(d.Key)
	}

	// reload makes the server read the settings that a command of the
	// local mode saved, as the notice of the local mode to a running server
	// does.
	reload := func(r *cliRunner) {
		t.Helper()
		if !r.remote {
			if err := f.c.settings.Reload(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	local := localRunner(t, f)
	pw := writeSecret(t, apiPassword)
	for _, d := range defs {
		i := slices.IndexFunc(schema.Items, func(it struct {
			Key      string `json:"key"`
			Category string `json:"category"`
		}) bool {
			return it.Key == d.Key
		})
		switch {
		case i < 0:
			t.Errorf("%s is not in the schema", d.Key)
		case schema.Items[i].Category != string(d.Section) || d.Section == settings.SectionStorage:
			t.Errorf("%s is in the section %q of the screen", d.Key, schema.Items[i].Category)
		}
		sample, ok := samples[d.Key]
		if !ok {
			t.Errorf("%s has no sample value", d.Key)
			continue
		}
		// Each setting has an API key of its own: the request rate is
		// limited per key, and the requests for all settings together
		// exceed it.
		admin := caller{f: f, key: f.addKey(t, f.admin, models.AllScopes...)}
		remote := remoteRunner(t, newRecordingTransport(f), admin.key)

		// The settings that are stored before the change get their value
		// back afterwards, and the others are reset to their defaults.
		before := load(t)
		initial := state(before, d)
		var resetKeys, restore []string
		changes, restores := map[string]any{}, map[string]any{}
		for _, a := range sample {
			k, v, _ := strings.Cut(a, "=")
			changes[k], restores[k] = v, nil
			if before.IsStored(k) && !slices.ContainsFunc(defs, func(x settings.Definition) bool { return x.Key == k && x.Secret() }) {
				restores[k] = before.String(k)
				restore = append(restore, k+"="+before.String(k))
			} else {
				resetKeys = append(resetKeys, k)
			}
		}
		check := func(how string, changed bool) {
			t.Helper()
			got := state(load(t), d)
			if changed && got == initial || !changed && got != initial {
				t.Errorf("%s by %s: %q, before %q", d.Key, how, got, initial)
			}
		}
		restoreBy := func(r *cliRunner, reauth ...string) {
			t.Helper()
			if len(restore) > 0 {
				r.must(modules.OutputQuiet, append(append([]string{"settings", "set", "-y"}, restore...), reauth...)...)
			}
			if len(resetKeys) > 0 {
				r.must(modules.OutputQuiet, append(append([]string{"settings", "reset"}, resetKeys...), reauth...)...)
			}
			reload(r)
		}
		// Requiring two-factor authentication of administrators stops at
		// once the API key of the administrator, who has none; the local
		// mode, the way back from such a lockout, brings the value back.
		lockout := d.Key == settings.SecurityTOTPPolicy

		// The API.
		body, _ := json.Marshal(changes)
		expect(t, d.Key+": PATCH /settings", admin.do(t, http.MethodPatch, "/api/v1/settings", string(body), reauthBody), 200, "")
		check("the API", true)
		if lockout {
			restoreBy(local)
		} else {
			body, _ = json.Marshal(restores)
			expect(t, d.Key+": PATCH /settings back", admin.do(t, http.MethodPatch, "/api/v1/settings", string(body), reauthBody), 200, "")
		}
		check("the API", false)

		// The CLI.
		for _, r := range []*cliRunner{local, remote} {
			how, reauth := "settings set", []string{}
			if r.remote {
				how, reauth = "settings set --remote", []string{"--reauth-password-file", pw}
			}
			args := []string{"settings", "set", "-y"}
			for _, a := range sample {
				if k, v, _ := strings.Cut(a, "="); slices.ContainsFunc(defs, func(x settings.Definition) bool { return x.Key == k && x.Secret() }) {
					args = append(args, "--secret-file", k+"="+writeSecret(t, v))
					continue
				}
				args = append(args, a)
			}
			r.must(modules.OutputQuiet, append(args, reauth...)...)
			reload(r)
			check(how, true)
			if lockout {
				restoreBy(local)
			} else {
				restoreBy(r, reauth...)
			}
			check(how, false)
		}
	}
}
