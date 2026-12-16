package workers

import (
	"context"
	"encoding/base32"
	"strconv"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
)

// currentCode returns the current code of the secret of the user with id
// (the pending one when pending) and forgets the last code used, since the
// scenarios run faster than the period of the codes.
func currentCode(t *testing.T, f *apiFixture, id int64, pending bool) string {
	t.Helper()
	ctx := context.Background()
	u, err := models.GetUser(ctx, f.c.db, id)
	if err != nil {
		t.Fatal(err)
	}
	column, sealed := models.UserTOTPSecretColumn, u.TOTPSecretEnc
	if pending {
		column, sealed = models.UserTOTPPendingSecretColumn, u.TOTPPendingSecretEnc
	}
	keyring, err := encryption.Load(f.c.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := keyring.Open(encryption.PurposeTOTP, encryption.ColumnAAD("users", column, id), sealed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.db.ExecContext(ctx, `UPDATE users SET totp_last_step = NULL WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	return security.TOTPCode(secret, security.TOTPStep(time.Now()))
}

// enableTOTPInDB marks the user with id as using two-factor authentication
// with a secret that is never opened.
func enableTOTPInDB(t *testing.T, f *apiFixture, id int64) {
	t.Helper()
	if _, err := f.c.db.Exec(`UPDATE users SET totp_enabled = 1, totp_secret_enc = x'00' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
}

// cliTwoFactorScenario turns on two-factor authentication of the
// administrator who owns the key of r, replaces the recovery codes, resets
// it for the user and turns it off again, in the remote mode with the
// password in the file pw.
func cliTwoFactorScenario(t *testing.T, f *apiFixture, r *cliRunner, pw string) {
	asked := ""
	r.readSecret = func(prompt string) (string, error) {
		asked = prompt
		return currentCode(t, f, f.admin.ID, true), nil
	}
	defer func() { r.readSecret = nil }()
	lines := strings.Fields(r.must(modules.OutputQuiet, "me", "2fa", "enable", "--reauth-password-file", pw))
	if len(lines) != 12 || !strings.HasPrefix(lines[0], "otpauth://totp/SecureHands:admin%40example.test?secret="+lines[1]+"&") ||
		asked != "Code from the authenticator app: " {
		t.Fatalf("me 2fa enable -q printed %q after asking %q", lines, asked)
	}
	if secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(lines[1]); err != nil || len(secret) != 20 {
		t.Errorf("secret %q: %v", lines[1], err)
	}
	var me struct {
		TOTPEnabled bool  `json:"totp_enabled"`
		Remaining   int64 `json:"recovery_codes_remaining"`
	}
	r.mustJSON(&me, "me", "show")
	if !me.TOTPEnabled || me.Remaining != 10 {
		t.Errorf("me show after enable = %+v", me)
	}
	if out := r.must(modules.OutputText, "me", "show"); !strings.Contains(out, "Recovery codes left:") {
		t.Errorf("me show lacks the recovery codes:\n%s", out)
	}
	codes := strings.Fields(r.must(modules.OutputQuiet, "me", "2fa", "recovery-codes", "--reauth-password-file", pw,
		"--totp-code", currentCode(t, f, f.admin.ID, false)))
	if len(codes) != 10 || codes[0] == lines[2] {
		t.Errorf("me 2fa recovery-codes -q printed %q", codes)
	}
	r.expectExit(modules.ExitAuth, "re-authentication failed", "me", "2fa", "recovery-codes", "--reauth-password-file", pw,
		"--totp-code", codes[0])

	enableTOTPInDB(t, f, f.user.ID)
	if got := r.must(modules.OutputQuiet, "user", "reset-2fa", f.user.Email, "--reauth-password-file", pw,
		"--totp-code", currentCode(t, f, f.admin.ID, false)); got != strconv.FormatInt(f.user.ID, 10)+"\n" {
		t.Errorf("user reset-2fa -q printed %q", got)
	}
	if u, _ := models.GetUser(context.Background(), f.c.db, f.user.ID); u.TOTPEnabled {
		t.Error("user reset-2fa left it on")
	}
	r.expectExit(modules.ExitAuth, "", "user", "reset-2fa", f.admin.Email, "--reauth-password-file", pw,
		"--totp-code", currentCode(t, f, f.admin.ID, false))
	r.expectExit(modules.ExitArgument, "local mode", "user", "reset-2fa", "--all", "-y")

	if got := r.must(modules.OutputQuiet, "me", "2fa", "disable", "--reauth-password-file", pw,
		"--totp-code", currentCode(t, f, f.admin.ID, false)); got != "disabled\n" {
		t.Errorf("me 2fa disable -q printed %q", got)
	}
	r.expectExit(modules.ExitArgument, "not enabled", "me", "2fa", "disable", "--reauth-password-file", pw)
}

// cliLocalTwoFactorScenario resets two-factor authentication of one user
// and of every user in the local mode.
func cliLocalTwoFactorScenario(t *testing.T, f *apiFixture, r *cliRunner) {
	enableTOTPInDB(t, f, f.user.ID)
	enableTOTPInDB(t, f, f.admin.ID)
	r.must(modules.OutputText, "user", "reset-2fa", f.admin.Email)
	r.expectExit(modules.ExitArgument, "", "user", "reset-2fa", f.admin.Email)
	r.expectExit(modules.ExitArgument, "USER or --all", "user", "reset-2fa", f.user.Email, "--all")
	r.expectExit(modules.ExitArgument, "-y", "user", "reset-2fa", "--all")
	if got := r.must(modules.OutputQuiet, "user", "reset-2fa", "--all", "-y"); got != "1\n" {
		t.Errorf("user reset-2fa --all -q printed %q", got)
	}
	for _, args := range [][]string{{"me", "2fa", "enable"}, {"me", "2fa", "disable"}, {"me", "2fa", "recovery-codes"}} {
		r.expectExit(modules.ExitArgument, "--remote", args...)
	}
}
