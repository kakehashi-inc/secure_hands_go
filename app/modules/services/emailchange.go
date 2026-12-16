package services

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/models"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
)

// Rules of the confirmation codes of the email address changes.
const (
	// emailCodeDigits is the number of digits of a code.
	emailCodeDigits = 6
	// EmailCodeValidity is how long a code can be entered.
	EmailCodeValidity = 30 * time.Minute
	// EmailCodeMaxFailures wrong entries of a code remove its change.
	EmailCodeMaxFailures = 5
	// maxEmailCodeInput caps the code as entered.
	maxEmailCodeInput = 32
)

// errVerificationExpired: no change waits for its code, or it expired.
var errVerificationExpired = StateConflict(ReasonVerificationExpired, "no email address change is waiting for its code", 0)

// EmailChangePending is the answer of POST /me/email-change: the address
// waiting for its confirmation code and when the code expires.
type EmailChangePending struct {
	PendingEmail string       `json:"pending_email"`
	ExpiresAt    i18n.UTCTime `json:"expires_at"`
}

// EmailChangeVerify is the body of POST /me/email-change/verify.
type EmailChangeVerify struct {
	Code Optional[string] `json:"code"`
}

// RequestEmailChange starts the change of the own email address (a
// critical operation). Without SMTP (smtp.host empty) it is forbidden
// (feature_disabled) and the user asks an administrator instead. The new
// address must be another valid address (not_allowed for the current one).
// The request then counts against the rate limit of the mails of the code
// (AuthLimits.TakeEmailCode) before the address is looked up, so that a
// request for an address that another active user has (email_taken) counts
// as well. It replaces the pending change of the user with one for the new
// address and a new six-digit code, valid for EmailCodeValidity, and sends
// the code to the new address at once; when the mail cannot be sent the
// change is removed again and the answer is mail_unavailable.
func (u *Users) RequestEmailChange(ctx context.Context, actor *Actor, in EmailChangeInput) (EmailChangePending, error) {
	if actor.Local {
		return EmailChangePending{}, errNoAccount
	}
	snap := u.snapshot(ctx)
	if !MailAvailable(snap) || u.Mailer == nil {
		return EmailChangePending{}, Forbidden(ReasonFeatureDisabled)
	}
	if in.Email.Null {
		return EmailChangePending{}, Invalid(Field("email", RuleNotNullable))
	}
	if !in.Email.Set {
		return EmailChangePending{}, Invalid(Field("email", RuleRequired))
	}
	email, err := mail.NormalizeAddress(in.Email.Value)
	switch {
	case err != nil:
		return EmailChangePending{}, Invalid(Field("email", RuleInvalidFormat))
	case email == actor.User.Email:
		return EmailChangePending{}, Invalid(Field("email", RuleNotAllowed))
	}
	if err := u.requireReauth(ctx, actor, in.Reauth); err != nil {
		return EmailChangePending{}, err
	}
	if u.limits != nil {
		if err := u.limits.TakeEmailCode(actor.User.ID); err != nil {
			return EmailChangePending{}, err
		}
	}
	if _, err := models.GetActiveUserByEmail(ctx, u.db, email); err == nil {
		return EmailChangePending{}, ErrEmailTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return EmailChangePending{}, err
	}
	code, err := newEmailCode()
	if err != nil {
		return EmailChangePending{}, err
	}
	mac, err := u.emailCodeMAC(actor.User.ID, email, code)
	if err != nil {
		return EmailChangePending{}, err
	}
	now := u.now()
	expiresAt := now.Add(EmailCodeValidity).Truncate(time.Second)
	err = models.PutEmailChangeRequest(ctx, u.db, models.EmailChangeRequest{
		UserID: actor.User.ID, NewEmail: email, CodeMAC: mac, ExpiresAt: expiresAt.Unix(), CreatedAt: now.Unix(),
	})
	if err != nil {
		return EmailChangePending{}, err
	}
	u.verificationsChanged()
	if err := u.Mailer.Send(ctx, emailCodeMail(snap, &actor.User, email, code, expiresAt)); err != nil {
		if err := models.DeleteEmailChangeRequestWithCode(context.WithoutCancel(ctx), u.db, actor.User.ID, mac); err != nil {
			return EmailChangePending{}, err
		}
		u.verificationsChanged()
		u.audit.Notify(ctx, Event{Kind: EventMeChanged, ID: actor.User.ID})
		return EmailChangePending{}, ErrMailUnavailable
	}
	u.audit.Notify(ctx, Event{Kind: EventMeChanged, ID: actor.User.ID})
	return EmailChangePending{PendingEmail: email, ExpiresAt: i18n.NewUTCTime(expiresAt)}, nil
}

// VerifyEmailChange completes the pending change of the own email address
// with its confirmation code: six digits, ignoring spaces and hyphens after
// NFKC normalization (validation_failed otherwise). In one write
// transaction it compares the code in constant time; a wrong code is
// verification_failed with params.remaining_attempts, and the
// EmailCodeMaxFailures-th wrong code removes the change. Without a change
// in time it is state_conflict (verification_expired). The right code sets
// the address (email_taken, removing the change, when another active user
// took it meanwhile), removes the change and the pending password reset of
// the user and records user.email_change; the previous address then gets a
// notice in the background. The answer is the account as GET /me returns
// it.
func (u *Users) VerifyEmailChange(ctx context.Context, actor *Actor, in EmailChangeVerify) (Me, error) {
	if actor.Local {
		return Me{}, errNoAccount
	}
	switch {
	case in.Code.Null:
		return Me{}, Invalid(Field("code", RuleNotNullable))
	case !in.Code.Set:
		return Me{}, Invalid(Field("code", RuleRequired))
	}
	code, ok := normalizeEmailCode(in.Code.Value)
	if !ok {
		return Me{}, Invalid(Field("code", RuleInvalidFormat))
	}
	var result error
	var removed bool
	var previous string
	var user models.User
	var me Me
	now := u.now()
	err := u.audit.inTx(ctx, u.db, func(tx *sql.Tx, audit *auditBatch) error {
		result, removed = nil, false
		req, err := models.GetEmailChangeRequest(ctx, tx, actor.User.ID)
		if errors.Is(err, sql.ErrNoRows) {
			result = errVerificationExpired
			return nil
		}
		if err != nil {
			return err
		}
		if req.ExpiresAt <= now.Unix() {
			result, removed = errVerificationExpired, true
			return models.DeleteEmailChangeRequest(ctx, tx, actor.User.ID)
		}
		mac, err := u.emailCodeMAC(actor.User.ID, req.NewEmail, code)
		if err != nil {
			return err
		}
		if !hmac.Equal([]byte(mac), []byte(req.CodeMAC)) {
			failures := req.FailedAttempts + 1
			result = VerificationFailed(EmailCodeMaxFailures - failures)
			if failures >= EmailCodeMaxFailures {
				removed = true
				return models.DeleteEmailChangeRequest(ctx, tx, actor.User.ID)
			}
			return models.SetEmailChangeFailures(ctx, tx, actor.User.ID, failures)
		}
		removed = true
		if err := models.DeleteEmailChangeRequest(ctx, tx, actor.User.ID); err != nil {
			return err
		}
		if user, err = getActiveUser(ctx, tx, actor.User.ID); err != nil {
			return err
		}
		previous, user.Email = user.Email, req.NewEmail
		if err := u.saveUser(ctx, tx, &user); err != nil {
			if errors.Is(err, ErrEmailTaken) {
				result = ErrEmailTaken
				return nil
			}
			return err
		}
		if _, err := models.DeletePasswordResetToken(ctx, tx, user.ID); err != nil {
			return err
		}
		if err := audit.add(ctx, tx, actor, AuditEvent{Action: ActionEmailChange, TargetType: TargetUser, TargetID: user.ID}); err != nil {
			return err
		}
		actor.User = user
		me, err = u.me(ctx, tx, actor, &user)
		return err
	})
	if err != nil {
		return Me{}, err
	}
	if removed {
		u.verificationsChanged()
	}
	if result != nil {
		if removed {
			u.audit.Notify(ctx, Event{Kind: EventMeChanged, ID: actor.User.ID})
		}
		return Me{}, result
	}
	if snap := u.snapshot(ctx); MailAvailable(snap) && u.Mailer != nil {
		u.Mailer.Queue(emailChangedMail(snap, &user, previous, user.Email, now))
	}
	return me, nil
}

// CancelEmailChange removes the pending change of the own email address, if
// any, and notifies me.changed.
func (u *Users) CancelEmailChange(ctx context.Context, actor *Actor) error {
	if actor.Local {
		return errNoAccount
	}
	if err := models.DeleteEmailChangeRequest(ctx, u.db, actor.User.ID); err != nil {
		return err
	}
	u.verificationsChanged()
	u.audit.Notify(ctx, Event{Kind: EventMeChanged, ID: actor.User.ID})
	return nil
}

// verificationsChanged tells VerificationsChanged that a pending password
// reset or email address change was stored or removed.
func (u *Users) verificationsChanged() {
	if u.VerificationsChanged != nil {
		u.VerificationsChanged()
	}
}

// newEmailCode returns a code of six digits, chosen uniformly from 000000
// to 999999.
func newEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", emailCodeDigits, n.Int64()), nil
}

// emailCodeMAC returns the HMAC-SHA256 of the code of the change of the
// user to newEmail, keyed with the current generation of the email-code key,
// in lower-case hexadecimal.
func (u *Users) emailCodeMAC(userID int64, newEmail, code string) (string, error) {
	if u.Keyring == nil {
		return "", errors.New("no keyring for the confirmation codes")
	}
	key, err := u.Keyring.Derive(encryption.PurposeEmailCode)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("email-code|" + strconv.FormatInt(userID, 10) + "|" + newEmail + "|" + code))
	return hex.EncodeToString(m.Sum(nil)), nil
}

// normalizeEmailCode returns the code as entered after NFKC normalization
// without spaces and hyphens, and whether it is six ASCII digits.
func normalizeEmailCode(s string) (string, bool) {
	if utf8.RuneCountInString(s) > maxEmailCodeInput {
		return "", false
	}
	code := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, norm.NFKC.String(s))
	if len(code) != emailCodeDigits {
		return "", false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return "", false
		}
	}
	return code, true
}
