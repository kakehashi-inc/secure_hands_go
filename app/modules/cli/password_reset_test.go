package cli

import (
	"testing"

	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

func TestPasswordResetLink(t *testing.T) {
	token, _, err := security.NewPrefixedToken(security.PasswordResetTokenPrefix)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ link, server string }{
		{"https://files.example.org/password/reset#token=" + token, "https://files.example.org"},
		{"  https://example.org/files/password/reset/#token=" + token + "\n", "https://example.org/files"},
		{"http://127.0.0.1:8080/password/reset#token=" + token, "http://127.0.0.1:8080"},
	} {
		server, got, err := passwordResetLink(tc.link)
		if err != nil || got != token || server.String() != tc.server {
			t.Errorf("passwordResetLink(%q) = %v, %q, %v", tc.link, server, got, err)
		}
	}
	for _, link := range []string{
		"https://files.example.org/password/reset#token=shp_short",
		"https://files.example.org/password/reset?token=" + token,
		"https://files.example.org/login#token=" + token,
		"ftp://files.example.org/password/reset#token=" + token,
		"/password/reset#token=" + token,
		token,
	} {
		if _, _, err := passwordResetLink(link); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("passwordResetLink(%q) = %v", link, err)
		}
	}
}

func TestPasswordResetCompleteArguments(t *testing.T) {
	env, _, _ := newEnv(modules.OutputText)
	code, file := "123456", "codes.txt"
	c := &PasswordResetCompleteCmd{TOTPCode: &code, RecoveryCodeFile: &file}
	if err := c.Run(env); modules.ExitCodeOf(err) != modules.ExitArgument || err.Error() != passwordResetCodeFlags {
		t.Errorf("both second factors = %v", err)
	}
	env.Terminal = false
	if err := (&PasswordResetCompleteCmd{}).Run(env); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("no link without a terminal = %v", err)
	}
}
