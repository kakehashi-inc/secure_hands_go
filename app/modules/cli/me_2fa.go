package cli

import (
	"context"
	"strings"

	"secure_hands/app/modules/services"
)

// MeTwoFACmd groups the commands on the two-factor authentication of the
// account.
type MeTwoFACmd struct {
	Enable        MeTwoFAEnableCmd        `cmd:"" help:"Turn on two-factor authentication: add the account to an authenticator app and enter one of its codes"`
	Disable       MeTwoFADisableCmd       `cmd:"" help:"Turn off two-factor authentication, unless the security policy requires it of you"`
	RecoveryCodes MeTwoFARecoveryCodesCmd `cmd:"" name:"recovery-codes" help:"Replace your recovery codes with new ones"`
}

// groupedSecret renders a base32 secret in groups of four characters.
func groupedSecret(secret string) string {
	var groups []string
	for len(secret) > 4 {
		groups = append(groups, secret[:4])
		secret = secret[4:]
	}
	return strings.Join(append(groups, secret), " ")
}

// printRecoveryCodes prints recovery codes after the line intro: the codes
// one per line in the text mode and with -q, and the list with --json.
func printRecoveryCodes(env *Env, intro string, codes services.RecoveryCodes) error {
	env.Text("%s", intro)
	for _, code := range codes.RecoveryCodes {
		env.Text("  %s", code)
		env.Quiet(code)
	}
	env.Text("Keep them in a safe place; each one works once instead of a code, and they are not shown again.")
	return env.JSON(codes)
}

// MeTwoFAEnableCmd turns on two-factor authentication of the account.
type MeTwoFAEnableCmd struct {
	remoteCommand
	ReauthPasswordFile *string `name:"reauth-password-file" placeholder:"FILE|-" help:"File with your password, for the re-authentication (default: ask on the terminal)"`
}

func (c *MeTwoFAEnableCmd) stdinArgs() []*string {
	return []*string{c.ReauthPasswordFile}
}

// Run starts the enrollment, prints the otpauth URI and the secret (with
// -q one per line, with --json the enrollment as JSON), asks on the
// terminal for a code of the authenticator app and prints the recovery
// codes once.
func (c *MeTwoFAEnableCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.remoteBackend(&ReauthFlags{ReauthPasswordFile: c.ReauthPasswordFile})
	if err != nil {
		return err
	}
	setup, err := b.StartTOTPSetup(ctx)
	if err != nil {
		return err
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	env.Text("Add the account to your authenticator app with this URI, or by typing the secret:")
	env.Text("  URI:    %s", setup.OTPAuthURI)
	env.Text("  Secret: %s", groupedSecret(setup.Secret))
	env.Text("Then enter the code that the app shows before %s.", tableTime(&setup.ExpiresAt, loc))
	env.Quiet(setup.OTPAuthURI)
	env.Quiet(setup.Secret)
	if err := env.JSONAt(setup, loc); err != nil {
		return err
	}
	code, err := env.askSecret("Code from the authenticator app: ")
	if err != nil {
		return cancelled(err)
	}
	if code = strings.TrimSpace(code); code == "" {
		return argumentErrorf("the code is empty; nothing was changed")
	}
	codes, err := b.EnableTOTP(ctx, code)
	if err != nil {
		return err
	}
	return printRecoveryCodes(env, "Two-factor authentication is on. Your other browser sessions were signed out. Your recovery codes:", codes)
}

// MeTwoFADisableCmd turns off two-factor authentication of the account.
type MeTwoFADisableCmd struct {
	remoteCommand
	Reauth ReauthFlags `embed:""`
}

func (c *MeTwoFADisableCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run turns it off.
func (c *MeTwoFADisableCmd) Run(env *Env) error {
	b, err := env.remoteBackend(&c.Reauth)
	if err != nil {
		return err
	}
	if err := b.DisableTOTP(context.Background()); err != nil {
		return err
	}
	env.Text("Two-factor authentication is off. Your other browser sessions were signed out.")
	env.Quiet("disabled")
	return env.JSON(map[string]bool{"disabled": true})
}

// MeTwoFARecoveryCodesCmd replaces the recovery codes of the account.
type MeTwoFARecoveryCodesCmd struct {
	remoteCommand
	Reauth ReauthFlags `embed:""`
}

func (c *MeTwoFARecoveryCodesCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run replaces the codes and prints the new ones once.
func (c *MeTwoFARecoveryCodesCmd) Run(env *Env) error {
	b, err := env.remoteBackend(&c.Reauth)
	if err != nil {
		return err
	}
	codes, err := b.RegenerateRecoveryCodes(context.Background())
	if err != nil {
		return err
	}
	return printRecoveryCodes(env, "Your new recovery codes (the earlier ones no longer work):", codes)
}
