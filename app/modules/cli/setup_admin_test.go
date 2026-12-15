package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

func TestSetupAdminArguments(t *testing.T) {
	dir, _ := setupTest(t)
	pwFile := filepath.Join(t.TempDir(), "pw")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(pwFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"--public-url", "https://files.example.org", "--exposure", "proxy", "--admin-password-file", pwFile}

	// Arguments that fail the checks create nothing.
	for _, tc := range []struct {
		password string
		args     []string
		want     string
	}{
		{"short\n", []string{"--admin-email", "admin@example.org"}, "invalid password in --admin-password-file: the password must be at least 12 characters"},
		{"admin@example.org pw\n", []string{"--admin-email", "admin@example.org"}, "invalid password in --admin-password-file: the password is not allowed"},
		{"a long enough password\n", []string{"--admin-email", "nobody"}, `invalid --admin-email "nobody": not a valid email address`},
		{"a long enough password\n", []string{"--admin-email", "a@example.org", "--admin-language", "xx"}, `invalid --admin-language "xx": use one of ja, en,`},
		{"a long enough password\n", []string{"--admin-email", "a@example.org", "--admin-timezone", "Mars/Base"}, `invalid --admin-timezone "Mars/Base"`},
		{"a long enough password\n", []string{"--admin-email", "a@example.org", "--admin-display-name", " "}, "invalid --admin-display-name: give 1 to 100 characters"},
		{"\n", []string{"--admin-email", "a@example.org"}, "is empty"},
	} {
		write(tc.password)
		env, _, _ := newEnv(modules.OutputText)
		err := runSetup(t, env, append(append([]string{}, base...), tc.args...)...)
		if modules.ExitCodeOf(err) != modules.ExitArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: setup = %v, want %q", tc.args, err, tc.want)
		}
		mustNotExist(t, dir)
	}

	// The password keeps its spaces; one CRLF is removed.
	write(" a long enough password \r\n")
	env, out, _ := newEnv(modules.OutputJSON)
	if err := runSetup(t, env, append(base, "--admin-email", "Admin@Example.org", "--admin-display-name", "Site admin",
		"--admin-language", "ja", "--admin-timezone", "utc")...); err != nil {
		t.Fatal(err)
	}
	var got setupOutput
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Admin == nil || got.Admin.Email != "admin@example.org" || len(got.NextSteps) != 2 ||
		got.NextSteps[1] != "Sign in at https://files.example.org/login as admin@example.org." {
		t.Errorf("--json = %+v", got)
	}
	_, db := openSnapshot(t, dir)
	ctx := context.Background()
	admin, err := models.GetActiveUserByEmail(ctx, db, "admin@example.org")
	if err != nil || admin.Role != models.RoleAdmin || admin.DisplayName != "Site admin" || admin.Language != "ja" ||
		admin.Timezone != "UTC" || admin.MustChangePassword {
		t.Fatalf("administrator = %+v, %v", admin, err)
	}
	if ok, _, _ := security.UserPasswords.Verify(ctx, " a long enough password ", admin.PasswordHash); !ok {
		t.Error("the password with its spaces does not verify")
	}
	var action, actor string
	if err := db.QueryRowContext(ctx, `SELECT action, actor_type FROM audit_logs WHERE target_id = ?`, admin.ID).Scan(&action, &actor); err != nil ||
		action != "user.create" || actor != models.ActorCLILocal {
		t.Errorf("audit row = %q %q %v", action, actor, err)
	}

	// A re-run refuses an address in use and adds another administrator.
	write("another long password\n")
	env, _, _ = newEnv(modules.OutputQuiet)
	err = runSetup(t, env, "--admin-email", "admin@example.org", "--admin-password-file", pwFile)
	if modules.ExitCodeOf(err) != modules.ExitArgument || !strings.Contains(err.Error(), "an active user already has this address") {
		t.Errorf("re-run with the same address = %v", err)
	}
	env, out, _ = newEnv(modules.OutputText)
	if err := runSetup(t, env, "--admin-email", "second@example.org", "--admin-password-file", pwFile); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Administrator: second@example.org (ID 2)") {
		t.Errorf("re-run printed %q", out)
	}
	if n, err := models.CountActiveAdmins(ctx, db); err != nil || n != 2 {
		t.Errorf("administrators = %d, %v", n, err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, modules.BackupsDirName))
	if err != nil || len(entries) != 1 {
		t.Errorf("backups = %v, %v", entries, err)
	}
}
