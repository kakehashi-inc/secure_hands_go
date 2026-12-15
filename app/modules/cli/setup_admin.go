package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// setupAdminResult is the administrator that setup created, in the --json
// result.
type setupAdminResult struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

// passwordMinLength returns the shortest password that the saved settings
// will allow: --set security.password_min_length, or the value of base.
func (s *setupRun) passwordMinLength(base *settings.Snapshot) int {
	if v, ok := s.given[settings.SecurityPasswordMinLength]; ok {
		if n, err := strconv.Atoi(v.value); err == nil {
			return n
		}
	}
	return int(base.Int(settings.SecurityPasswordMinLength))
}

// resolveAdmin returns the administrator that this run creates, or nil: the
// one of --admin-email and --admin-password-file, else, when asking is set
// and --no-admin is not given, the answers to the questions. db is the
// database of a set-up installation, nil for a new one; values are the
// setup items to save, whose default language and time zone are the
// defaults of the administrator; minLength is the shortest password. An
// argument that fails the checks is an ExitError with ExitArgument.
func (s *setupRun) resolveAdmin(ctx context.Context, db models.Querier, values map[string]string, minLength int, asking bool) (*services.SetupAdmin, error) {
	flags := &s.cmd.AdminFlags
	if flags.AdminEmail != nil {
		return s.adminFromFlags(ctx, db, values, minLength)
	}
	if flags.NoAdmin || !asking || s.prompter == nil {
		return nil, nil
	}
	admins := int64(0)
	if db != nil {
		var err error
		if admins, err = models.CountActiveAdmins(ctx, db); err != nil {
			return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to read the users: %v", err)
		}
	}
	question := "Create the first administrator?"
	if admins > 0 {
		question = "Add an administrator?"
	}
	admin, err := s.askAdmin(ctx, db, values, minLength, question, admins == 0)
	if errors.Is(err, errInputClosed) {
		return nil, argumentErrorf("%s", setupCancelledMessage)
	}
	return admin, err
}

// adminFromFlags returns the administrator of the --admin-* arguments.
func (s *setupRun) adminFromFlags(ctx context.Context, db models.Querier, values map[string]string, minLength int) (*services.SetupAdmin, error) {
	flags := &s.cmd.AdminFlags
	admin := &services.SetupAdmin{}
	var err error
	if admin.Email, err = adminEmail(ctx, db, *flags.AdminEmail); err != nil {
		return nil, argumentErrorf("invalid --admin-email %q: %v", *flags.AdminEmail, err)
	}
	admin.DisplayName, _, _ = strings.Cut(admin.Email, "@")
	if flags.AdminDisplayName != nil {
		if admin.DisplayName, err = adminDisplayName(*flags.AdminDisplayName); err != nil {
			return nil, argumentErrorf("invalid --admin-display-name: %v", err)
		}
	}
	password, err := readPasswordFile(s.env, *flags.AdminPasswordFile)
	if err != nil {
		return nil, err
	}
	if admin.Password, err = adminPassword(password, minLength, admin.Email); err != nil {
		return nil, argumentErrorf("invalid password in --admin-password-file: %v", err)
	}
	admin.Language = values[settings.SiteDefaultLanguage]
	if flags.AdminLanguage != nil {
		if admin.Language, err = adminLanguage(*flags.AdminLanguage); err != nil {
			return nil, argumentErrorf("invalid --admin-language %q: %v", *flags.AdminLanguage, err)
		}
	}
	admin.Timezone = values[settings.SiteDefaultTimezone]
	if flags.AdminTimezone != nil {
		if admin.Timezone, err = i18n.NormalizeTimeZone(*flags.AdminTimezone); err != nil {
			return nil, argumentErrorf("invalid --admin-timezone %q: %v", *flags.AdminTimezone, err)
		}
	}
	return admin, nil
}

// askAdmin asks whether to create an administrator (question, def), then
// its email address, display name, password (twice), language and time
// zone. An invalid answer is asked again. The end of the input is
// errInputClosed.
func (s *setupRun) askAdmin(ctx context.Context, db models.Querier, values map[string]string, minLength int, question string, def bool) (*services.SetupAdmin, error) {
	p := s.prompter
	create, err := p.Confirm(question, def)
	if err != nil || !create {
		return nil, err
	}
	admin := &services.SetupAdmin{}
	if admin.Email, err = p.Ask(Question{
		Label: "Administrator login ID (email address)",
		Check: func(a string) (string, error) { return adminEmail(ctx, db, a) },
	}); err != nil {
		return nil, err
	}
	local, _, _ := strings.Cut(admin.Email, "@")
	if admin.DisplayName, err = p.Ask(Question{Label: "Administrator display name", Default: local, Check: adminDisplayName}); err != nil {
		return nil, err
	}
	for admin.Password == "" {
		first, err := s.env.askSecret("Administrator password: ")
		if err != nil {
			return nil, err
		}
		if admin.Password, err = adminPassword(first, minLength, admin.Email); err != nil {
			p.fail(err.Error())
			continue
		}
		again, err := s.env.askSecret("Administrator password (again): ")
		if err != nil {
			return nil, err
		}
		if again != first {
			admin.Password = ""
			p.fail("the passwords do not match")
		}
	}
	if admin.Language, err = p.Ask(Question{
		Label: "Administrator language", Default: values[settings.SiteDefaultLanguage], Check: adminLanguage,
	}); err != nil {
		return nil, err
	}
	if admin.Timezone, err = p.Ask(Question{
		Label: "Administrator time zone", Default: values[settings.SiteDefaultTimezone], Check: i18n.NormalizeTimeZone,
	}); err != nil {
		return nil, err
	}
	return admin, nil
}

// adminEmail returns the normalized form of the email address s, which no
// active user of db (nil for a new installation) may have.
func adminEmail(ctx context.Context, db models.Querier, s string) (string, error) {
	email, err := mail.NormalizeAddress(s)
	if err != nil {
		return "", errors.New("not a valid email address")
	}
	if db == nil {
		return email, nil
	}
	exists, err := services.ActiveUserExists(ctx, db, email)
	switch {
	case err != nil:
		return "", err
	case exists:
		return "", errors.New("an active user already has this address")
	}
	return email, nil
}

// adminDisplayName returns the stored form of the display name s.
func adminDisplayName(s string) (string, error) {
	name, err := services.NormalizeDisplayName(s, "display_name")
	if err != nil {
		return "", fmt.Errorf("give 1 to %d characters", services.MaxDisplayNameLength)
	}
	return name, nil
}

// adminPassword returns the normalized form of the password s after the
// checks of a user password (minLength characters or more, the rules of
// security.CheckUserPassword for email).
func adminPassword(s string, minLength int, email string) (string, error) {
	password, err := security.NormalizePassword(s)
	if err == nil {
		err = security.CheckUserPassword(password, minLength, email)
	}
	if err != nil {
		return "", err
	}
	return password, nil
}

// adminLanguage checks the language code s.
func adminLanguage(s string) (string, error) {
	if !i18n.IsLanguage(s) {
		return "", fmt.Errorf("use one of %s", strings.Join(i18n.Languages, ", "))
	}
	return s, nil
}

// createAdmin adds admin through tx; an address that an active user has is
// an ExitError with ExitArgument.
func (s *setupRun) createAdmin(ctx context.Context, tx *sql.Tx, admin *services.SetupAdmin) (*setupAdminResult, error) {
	id, err := services.CreateSetupAdmin(ctx, tx, *admin, s.now)
	switch {
	case errors.Is(err, services.ErrEmailTaken):
		return nil, argumentErrorf("cannot create the administrator %s: an active user already has this address", admin.Email)
	case err != nil:
		return nil, modules.NewExitErrorf(modules.ExitConfig, "failed to create the administrator: %v", err)
	}
	return &setupAdminResult{ID: id, Email: admin.Email}, nil
}
