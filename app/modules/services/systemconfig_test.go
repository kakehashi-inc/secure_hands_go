package services

import (
	"testing"

	"secure_hands/app/modules/settings"
)

func TestNewSystemConfig(t *testing.T) {
	snap := settings.Defaults()
	cfg := NewSystemConfig(snap, true, nil)
	if cfg.SiteName != "SecureHands" || cfg.LogoURL != nil || cfg.PrivacyPolicyURL != nil || cfg.FooterLinks == nil ||
		len(cfg.FooterLinks) != 0 || cfg.LoginNotice != "" {
		t.Errorf("site values = %+v", cfg)
	}
	if cfg.Limits.MaxFilesPerUpload != MaxFilesPerUpload || cfg.Limits.MaxFileBytes != snap.Int(settings.UploadMaxFileBytes) ||
		cfg.Limits.ChunkSize != snap.Int(settings.UploadChunkBytes) || cfg.Limits.Parallel != 3 || cfg.Limits.MaxExpiryDays != 0 {
		t.Errorf("limits = %+v", cfg.Limits)
	}
	if want := (SystemRequests{DefaultExpiryDays: 14, MaxFiles: 100,
		MaxFileBytes: snap.Int(settings.RequestsMaxFileBytes)}); cfg.Requests != want {
		t.Errorf("requests = %+v, want %+v", cfg.Requests, want)
	}
	if cfg.Encryption.Server != settings.PolicyOptionalOn || cfg.Encryption.E2E != "optional" || !cfg.Features.E2EAvailable ||
		!cfg.Features.ServiceWorkerDownloads || cfg.MailAvailable || cfg.PasswordResetAvailable {
		t.Errorf("https = %+v %+v", cfg.Encryption, cfg.Features)
	}
	cfg = NewSystemConfig(snap, false, nil)
	if cfg.Encryption.E2E != encryptionUnavailable || cfg.Features.E2EAvailable || cfg.Features.ServiceWorkerDownloads {
		t.Errorf("http = %+v %+v", cfg.Encryption, cfg.Features)
	}
}

func TestEncryptionPolicies(t *testing.T) {
	for _, tc := range []struct {
		policy      string
		https       bool
		server, e2e string
	}{
		{settings.PolicyDisabled, true, "unavailable", "unavailable"},
		{settings.PolicyOptionalOff, true, "optional_off", "optional"},
		{settings.PolicyOptionalOn, true, "optional_on", "optional"},
		{settings.PolicyRequired, true, "required", "required"},
		{settings.PolicyRequired, false, "required", "unavailable"},
	} {
		if got := serverEncryption(tc.policy); got != tc.server {
			t.Errorf("serverEncryption(%s) = %s", tc.policy, got)
		}
		if got := e2eEncryption(tc.policy, tc.https); got != tc.e2e {
			t.Errorf("e2eEncryption(%s, %v) = %s", tc.policy, tc.https, got)
		}
	}
}
