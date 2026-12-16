package settings

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/security"
)

// Change is one requested change of a setting.
type Change struct {
	Key string
	// Value is the new value in stored form; a bytes value may end with KiB,
	// MiB, GiB or TiB, and a secret is given as its plaintext.
	Value string
	// Reset removes the stored value so that the default applies.
	Reset bool
}

// Sealer encrypts the plaintext of a secret setting into its text form;
// *encryption.Keyring implements it.
type Sealer interface {
	SealSetting(key string, plaintext []byte) (string, error)
}

// Diff is one setting that a plan changes. Before and After are the
// effective values in stored form; both are empty when Redacted (secret
// settings and settings that hold email addresses).
type Diff struct {
	Key           string
	Before, After string
	Redacted      bool
}

// Plan is a validated set of changes, ready to be written in one
// transaction.
type Plan struct {
	base *Snapshot
	// writes maps each changed key to its new row; nil removes the row.
	writes map[string]*string
	diffs  []Diff
}

// now returns the current time; tests replace it.
var now = time.Now

// Prepare validates changes against base and returns the plan that writes
// them. Every value is checked first (its kind and range, then the files a
// saved path names), then the rules between settings on the values after
// the changes, and a failure of any of them is one *ValidationError listing
// every rejected value. A change of encryption.e2e_policy away from its
// value in base to anything but disabled while the public URL is not a
// secure connection is ErrE2ERequiresHTTPS. Secret values are encrypted
// with sealer, which may be nil when no secret is set.
func Prepare(base *Snapshot, changes []Change, sealer Sealer) (*Plan, error) {
	var errs []*FieldError
	next := map[string]string{}
	reset := map[string]bool{}
	for _, c := range changes {
		d, ok := Lookup(c.Key)
		switch {
		case !ok:
			errs = append(errs, &FieldError{Key: c.Key, Rule: RuleNotAllowed, Message: "is not a setting"})
			continue
		case d.Access != AccessAdmin:
			errs = append(errs, &FieldError{Key: c.Key, Rule: RuleNotAllowed, Message: "cannot be changed"})
			continue
		}
		if _, dup := next[c.Key]; dup || reset[c.Key] {
			errs = append(errs, &FieldError{Key: c.Key, Rule: RuleNotAllowed, Message: "is given more than once"})
			continue
		}
		if c.Reset {
			reset[c.Key] = true
			continue
		}
		v, err := checkValue(d, c.Value)
		if err != nil {
			errs = append(errs, fieldError(c.Key, err))
			continue
		}
		next[c.Key] = v
	}
	if len(errs) > 0 {
		return nil, &ValidationError{Errors: errs}
	}

	merged := mergedView{base: base, next: next, reset: reset}
	errs = append(errs, crossRules(merged)...)
	errs = append(errs, checkTLSFiles(merged)...)
	if len(errs) > 0 {
		return nil, &ValidationError{Errors: errs}
	}
	if v, ok := next[EncryptionE2EPolicy]; ok && v != PolicyDisabled &&
		v != base.String(EncryptionE2EPolicy) && !IsSecurePublicURL(merged.text(ServerPublicURL)) {
		return nil, ErrE2ERequiresHTTPS
	}

	p := &Plan{base: base, writes: map[string]*string{}}
	keys := make([]string, 0, len(next)+len(reset))
	for k := range next {
		keys = append(keys, k)
	}
	for k := range reset {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return index[a] - index[b] })
	for _, k := range keys {
		d := mustLookup(k)
		var row *string
		if v, ok := next[k]; ok && v != d.Default {
			if d.Secret() {
				if sealer == nil {
					return nil, fmt.Errorf("no key to encrypt %s", k)
				}
				sealed, err := sealer.SealSetting(k, []byte(v))
				if err != nil {
					return nil, fmt.Errorf("failed to encrypt %s: %w", k, err)
				}
				v = sealed
			}
			row = &v
		}
		stored, exists := base.rows[k]
		if row == nil && !exists || row != nil && exists && stored == *row {
			continue
		}
		p.writes[k] = row
		diff := Diff{Key: k, Redacted: d.Redact}
		if !d.Redact {
			diff.Before, diff.After = base.String(k), merged.text(k)
		}
		p.diffs = append(p.diffs, diff)
	}
	return p, nil
}

// checkValue runs the checks of one changed value of d (its kind and range,
// then the files a saved path names) and returns its stored form.
func checkValue(d Definition, s string) (string, error) {
	v, err := normalize(d, s, true)
	if err == nil && d.checkFile != nil {
		err = d.checkFile(v)
	}
	return v, err
}

// NormalizeValue checks one value of the setting key on its own, as Prepare
// checks each change before the rules between settings, and returns its
// stored form. A rejected value, an unknown key and a key that cannot be
// changed are a *FieldError. A secret is returned as its plaintext.
func NormalizeValue(key, value string) (string, error) {
	d, ok := Lookup(key)
	switch {
	case !ok:
		return "", &FieldError{Key: key, Rule: RuleNotAllowed, Message: "is not a setting"}
	case d.Access != AccessAdmin:
		return "", &FieldError{Key: key, Rule: RuleNotAllowed, Message: "cannot be changed"}
	}
	v, err := checkValue(d, value)
	if err != nil {
		return "", fieldError(key, err)
	}
	return v, nil
}

// Changed reports whether the plan writes anything.
func (p *Plan) Changed() bool {
	return len(p.writes) > 0
}

// Diffs returns the settings that the plan changes, in the order of the
// settings table.
func (p *Plan) Diffs() []Diff {
	return slices.Clone(p.diffs)
}

// Write stores the plan with q, which should be a transaction: it adds 1 to
// settings_revision, which must still be the revision of the base snapshot
// (ErrConcurrentChange otherwise), then inserts, replaces or removes the
// rows. A row equal to the default is never kept. When the plan changes
// the session lifetimes, the deadlines of the existing sessions are moved
// back to the new lifetimes in the same transaction (longer lifetimes do
// not extend them). A plan without changes writes nothing and returns the
// base revision.
func (p *Plan) Write(ctx context.Context, q models.Querier) (int64, error) {
	if !p.Changed() {
		return p.base.revision, nil
	}
	rev, ok, err := models.AdvanceSettingsRevision(ctx, q, p.base.revision)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrConcurrentChange
	}
	for _, diff := range p.diffs {
		row := p.writes[diff.Key]
		if row == nil {
			err = models.DeleteSetting(ctx, q, diff.Key)
		} else {
			err = models.SetSetting(ctx, q, diff.Key, *row)
		}
		if err != nil {
			return 0, fmt.Errorf("failed to save %s: %w", diff.Key, err)
		}
	}
	if err := p.clampSessions(ctx, q); err != nil {
		return 0, fmt.Errorf("failed to apply the session lifetimes: %w", err)
	}
	return rev, nil
}

// clampSessions moves the deadlines of the existing sessions back to the
// session lifetimes after the plan when the plan changes one of them.
func (p *Plan) clampSessions(ctx context.Context, q models.Querier) error {
	idle, absolute := p.base.Int(SecuritySessionIdleHours), p.base.Int(SecuritySessionAbsoluteHours)
	changed := false
	for _, d := range p.diffs {
		target := &idle
		switch d.Key {
		case SecuritySessionIdleHours:
		case SecuritySessionAbsoluteHours:
			target = &absolute
		default:
			continue
		}
		v, err := strconv.ParseInt(d.After, 10, 64)
		if err != nil {
			return err
		}
		*target, changed = v, true
	}
	if !changed {
		return nil
	}
	return models.ClampSessionDeadlines(ctx, q, idle*3600, absolute*3600)
}

// mergedView is the value of every setting after a set of changes.
type mergedView struct {
	base  *Snapshot
	next  map[string]string
	reset map[string]bool
}

// text returns the stored form of key after the changes. A secret returns
// "" when it has no value and a non-empty text otherwise.
func (m mergedView) text(key string) string {
	if v, ok := m.next[key]; ok {
		return v
	}
	if m.reset[key] {
		return mustLookup(key).Default
	}
	if mustLookup(key).Secret() {
		if m.base.SecretSet(key) {
			return "set"
		}
		return ""
	}
	return m.base.String(key)
}

// num returns the number of an int or bytes setting after the changes.
func (m mergedView) num(key string) int64 {
	n, _ := strconv.ParseInt(m.text(key), 10, 64)
	return n
}

// changed reports whether any of keys is changed or reset.
func (m mergedView) changed(keys ...string) bool {
	for _, k := range keys {
		if _, ok := m.next[k]; ok || m.reset[k] {
			return true
		}
	}
	return false
}

// crossRules checks the rules between settings on the values after the
// changes and returns a FieldError for each broken rule.
func crossRules(m mergedView) []*FieldError {
	var errs []*FieldError
	fail := func(key, rule, msg string) {
		errs = append(errs, &FieldError{Key: key, Rule: rule, Message: msg})
	}
	if m.text(ServerPublicURL) == "" {
		fail(ServerPublicURL, RuleRequired, "must be set")
	}
	if m.num(LogsIPRetentionDays) > m.num(LogsRetentionDays) {
		fail(LogsIPRetentionDays, RuleOutOfRange, "must not exceed "+LogsRetentionDays)
	}
	if m.num(SecuritySessionIdleHours) > m.num(SecuritySessionAbsoluteHours) {
		fail(SecuritySessionAbsoluteHours, RuleOutOfRange, "must not be less than "+SecuritySessionIdleHours)
	}
	if m.num(SecurityAPIKeyDefaultDays) > m.num(SecurityAPIKeyMaxDays) {
		fail(SecurityAPIKeyMaxDays, RuleOutOfRange, "must not be less than "+SecurityAPIKeyDefaultDays)
	}
	if m.num(UploadMaxExpiryDays) != 0 && m.text(UploadAllowNoExpiry) == "true" {
		fail(UploadAllowNoExpiry, RuleNotAllowed, "must be false while "+UploadMaxExpiryDays+" is not 0")
	}
	if m.num(UploadMaxDownloads) != 0 && m.text(UploadAllowUnlimitedDownloads) == "true" {
		fail(UploadAllowUnlimitedDownloads, RuleNotAllowed, "must be false while "+UploadMaxDownloads+" is not 0")
	}
	if m.num(RequestsDefaultExpiryDays) == 0 && m.text(RequestsAllowNoExpiry) != "true" {
		fail(RequestsDefaultExpiryDays, RuleNotAllowed, "can be 0 (no expiry) only while "+RequestsAllowNoExpiry+" is true")
	}
	if m.num(RequestsMaxFileBytes) > m.num(UploadMaxFileBytes) {
		fail(RequestsMaxFileBytes, RuleOutOfRange, "must not exceed "+UploadMaxFileBytes)
	}
	if (m.text(ServerTLSCertFile) == "") != (m.text(ServerTLSKeyFile) == "") {
		key := ServerTLSKeyFile
		if m.text(ServerTLSCertFile) == "" {
			key = ServerTLSCertFile
		}
		fail(key, RuleRequired, "the certificate and the key must be set together")
	}
	if host := m.text(SMTPHost); host != "" {
		if m.text(SMTPFromAddress) == "" {
			fail(SMTPFromAddress, RuleRequired, "must be set while "+SMTPHost+" is set")
		}
		if m.text(SMTPAuth) == "true" {
			if m.text(SMTPUsername) == "" {
				fail(SMTPUsername, RuleRequired, "must be set while "+SMTPAuth+" is true")
			}
			if m.text(SMTPPassword) == "" {
				fail(SMTPPassword, RuleRequired, "must be set while "+SMTPAuth+" is true")
			}
			if m.text(SMTPSecurity) == SMTPSecurityNone && !mail.IsLoopbackHost(host) {
				fail(SMTPAuth, RuleNotAllowed,
					"authentication without TLS is allowed only to localhost, 127.0.0.1 or ::1")
			}
		}
	}
	return errs
}

// checkTLSFiles loads the certificate and key of the server when either
// path changes and both are set (see LoadCertificatePair).
func checkTLSFiles(m mergedView) []*FieldError {
	cert, key := m.text(ServerTLSCertFile), m.text(ServerTLSKeyFile)
	if cert == "" || key == "" || !m.changed(ServerTLSCertFile, ServerTLSKeyFile) {
		return nil
	}
	if _, err := LoadCertificatePair(cert, key); err != nil {
		return []*FieldError{{Key: ServerTLSCertFile, Rule: RuleInvalidFormat, Message: err.Error()}}
	}
	return nil
}

// TLSKeyOpenWarning is the WARN for a TLS private key file that other users
// can access.
const TLSKeyOpenWarning = "TLS private key is readable by other users"

// WarnOpenTLSKey gives the TLSKeyOpenWarning with the path when the key file
// grants access to other users (security.GrantsOthersAccess). A file that
// cannot be checked gives no warning.
func WarnOpenTLSKey(key string) {
	if open, err := security.GrantsOthersAccess(key); err == nil && open {
		slog.Warn(TLSKeyOpenWarning, "path", key)
	}
}

// LoadCertificatePair loads the TLS certificate and key files of the server
// and returns the first certificate of the chain. A pair that does not load
// and a first certificate that has expired are errors.
func LoadCertificatePair(cert, key string) (*x509.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, fmt.Errorf("cannot load the certificate and key: %w", err)
	}
	leaf := pair.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return nil, fmt.Errorf("cannot parse the certificate: %w", err)
		}
	}
	if now().After(leaf.NotAfter) {
		return nil, errors.New("the certificate expired on " + i18n.FormatRFC3339(leaf.NotAfter, time.UTC))
	}
	return leaf, nil
}

// After returns the snapshot of the values after the plan, at the revision
// that writing it gives.
func (p *Plan) After() *Snapshot {
	rows := make([]models.Setting, 0, len(p.base.rows)+len(p.writes))
	for k, v := range p.base.rows {
		if _, ok := p.writes[k]; !ok {
			rows = append(rows, models.Setting{Key: k, Value: v})
		}
	}
	for k, v := range p.writes {
		if v != nil {
			rows = append(rows, models.Setting{Key: k, Value: *v})
		}
	}
	rev := p.base.revision
	if p.Changed() {
		rev++
	}
	return FromRows(rev, rows)
}
