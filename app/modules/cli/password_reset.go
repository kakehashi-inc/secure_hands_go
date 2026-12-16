package cli

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// Messages of the password reset commands.
const (
	// passwordResetSentMessage is the answer of every request, whether or
	// not the login ID is registered.
	passwordResetSentMessage = "If the login ID is registered, a password reset email has been sent."
	// passwordResetUnavailable is the error of a site that does not reset
	// passwords by email.
	passwordResetUnavailable = "this site does not reset passwords by email: ask an administrator to reset your password"
	// passwordResetPath is the path of the screen that the link of a
	// password reset email opens, after the public URL.
	passwordResetPath = "/password/reset"
	// passwordResetCodeFlags is the error of both second factor arguments.
	passwordResetCodeFlags = "give only one of --totp-code and --recovery-code-file"
)

// PasswordResetCmd groups the commands that reset a forgotten password by
// email.
type PasswordResetCmd struct {
	Request  PasswordResetRequestCmd  `cmd:"" help:"Ask a site to send a password reset email to your login ID"`
	Complete PasswordResetCompleteCmd `cmd:"" help:"Set a new password with the link of a password reset email"`
}

// PasswordResetRequestCmd asks for a password reset email.
type PasswordResetRequestCmd struct {
	publicCommand
	URL   string `arg:"" placeholder:"URL" help:"Public URL of the site"`
	Email string `arg:"" placeholder:"EMAIL" help:"Your login ID (email address)"`
}

// Run checks that the site resets passwords by email (an ExitError with
// ExitAuth otherwise) and asks for the mail. The answer is the same
// whether or not the login ID is registered.
func (c *PasswordResetRequestCmd) Run(env *Env) error {
	server, err := client.ParseServerURL(c.URL)
	if err != nil {
		return argumentErrorf("invalid URL %q: %v", c.URL, err)
	}
	pc, err := OpenPublicClient(env, server)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var av services.PasswordResetAvailability
	if _, err := pc.Do(ctx, client.Request{Method: http.MethodGet, Path: "/auth/password-reset"}, &av); err != nil {
		return err
	}
	if !av.Available {
		return modules.NewExitError(modules.ExitAuth, passwordResetUnavailable)
	}
	body := services.PasswordResetRequest{Email: services.Value(c.Email)}
	if _, err := pc.Do(ctx, client.Request{Method: http.MethodPost, Path: "/auth/password-reset", Body: body}, nil); err != nil {
		return err
	}
	env.Text("%s", passwordResetSentMessage)
	env.Quiet("requested")
	return env.JSON(map[string]bool{"requested": true})
}

// PasswordResetCompleteCmd sets a new password with the link of a password
// reset email.
type PasswordResetCompleteCmd struct {
	publicCommand
	URLFile          *string `name:"url-file" placeholder:"FILE|-" help:"File with the link of the password reset email on its first line (default: ask on the terminal)"`
	PasswordFile     *string `name:"password-file" placeholder:"FILE|-" help:"File with the new password on its first line (default: ask twice on the terminal)"`
	TOTPCode         *string `name:"totp-code" placeholder:"CODE" help:"Two-factor authentication code, when your account uses two-factor authentication (default: ask on the terminal)"`
	RecoveryCodeFile *string `name:"recovery-code-file" placeholder:"FILE|-" help:"File with a recovery code of two-factor authentication, used instead of --totp-code"`
}

func (c *PasswordResetCompleteCmd) stdinArgs() []*string {
	return []*string{c.URLFile, c.PasswordFile, c.RecoveryCodeFile}
}

// Help explains why the link is not an argument.
func (c *PasswordResetCompleteCmd) Help() string {
	return "The link works like a password until it expires, so it is read from --url-file or asked on the terminal, " +
		"never taken as an argument. Completing the reset signs out every session of the account."
}

// passwordResetLink reads the link of a password reset email
// (<public URL>/password/reset#token=TOKEN) and returns the public URL of
// its site and its token.
func passwordResetLink(link string) (*url.URL, string, error) {
	bad := argumentErrorf("invalid link: give the link of the password reset email (.../password/reset#token=...)")
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" {
		return nil, "", bad
	}
	prefix, ok := strings.CutSuffix(strings.TrimSuffix(u.Path, "/"), passwordResetPath)
	if !ok {
		return nil, "", bad
	}
	fragment, err := url.ParseQuery(u.Fragment)
	token := fragment.Get("token")
	if err != nil || !security.ValidPrefixedToken(security.PasswordResetTokenPrefix, token) {
		return nil, "", bad
	}
	server, err := client.ParseServerURL(u.Scheme + "://" + u.Host + prefix)
	if err != nil {
		return nil, "", bad
	}
	return server, token, nil
}

// link returns the link from --url-file or the terminal.
func (c *PasswordResetCompleteCmd) link(env *Env) (string, error) {
	if c.URLFile != nil {
		return readFirstLine(env, *c.URLFile)
	}
	s, err := env.askSecret("Link of the password reset email: ")
	return s, cancelled(err)
}

// newPassword returns the new password from --password-file or asked twice
// on the terminal.
func (c *PasswordResetCompleteCmd) newPassword(env *Env) (string, error) {
	if c.PasswordFile == nil {
		return env.askNewPassword("New password")
	}
	p, err := readPasswordFile(env, *c.PasswordFile)
	if err == nil && p == "" {
		err = argumentErrorf("%s is empty", fileLabel(*c.PasswordFile))
	}
	return p, err
}

// secondFactor sets the code of two-factor authentication of body: from
// --totp-code, from --recovery-code-file or asked on the terminal.
func (c *PasswordResetCompleteCmd) secondFactor(env *Env, body *services.PasswordResetComplete) error {
	switch {
	case c.TOTPCode != nil:
		body.TOTPCode = services.Value(strings.TrimSpace(*c.TOTPCode))
	case c.RecoveryCodeFile != nil:
		code, err := readFirstLine(env, *c.RecoveryCodeFile)
		if err != nil {
			return err
		}
		body.RecoveryCode = services.Value(code)
	default:
		code, err := env.askSecret("Two-factor authentication code: ")
		if err != nil {
			return cancelled(err)
		}
		body.TOTPCode = services.Value(strings.TrimSpace(code))
	}
	return nil
}

// Run reads the link, checks it with the site, reads the new password and,
// when the account uses two-factor authentication, its code, and sets the
// password. Every session of the account is signed out.
func (c *PasswordResetCompleteCmd) Run(env *Env) error {
	if c.TOTPCode != nil && c.RecoveryCodeFile != nil {
		return argumentErrorf("%s", passwordResetCodeFlags)
	}
	raw, err := c.link(env)
	if err != nil {
		return err
	}
	server, token, err := passwordResetLink(raw)
	if err != nil {
		return err
	}
	pc, err := OpenPublicClient(env, server)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var check services.PasswordResetCheck
	req := client.Request{Method: http.MethodPost, Path: "/auth/password-reset/check",
		Body: services.PasswordResetToken{Token: services.Value(token)}}
	if _, err := pc.Do(ctx, req, &check); err != nil {
		return err
	}
	password, err := c.newPassword(env)
	if err != nil {
		return err
	}
	body := services.PasswordResetComplete{Token: services.Value(token), Password: services.Value(password)}
	if check.TOTPRequired {
		if err := c.secondFactor(env, &body); err != nil {
			return err
		}
	}
	req = client.Request{Method: http.MethodPost, Path: "/auth/password-reset/complete", Body: body}
	if _, err := pc.Do(ctx, req, nil); err != nil {
		return err
	}
	env.Text("Set the new password. Every session of the account was signed out; sign in with the new password.")
	env.Quiet("reset")
	return env.JSON(map[string]bool{"reset": true})
}
