package cli

import (
	"errors"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
)

// resolve returns the value of every setup item, in stored form, for an
// installation whose current settings are base (the defaults when initial).
// A value given on the command line is used as given; the others are asked
// when the questions run, and otherwise are the defaults of the exposure
// (initial setup, or a change of the exposure) or the current values.
//
// The questions run when setup may ask and, for a new installation, a
// required value (public URL, exposure) is missing, or, for an existing
// one, no setting is given at all. Without questions, missing required
// arguments are an ExitError with ExitArgument that names all of them.
func (s *setupRun) resolve(base *settings.Snapshot, initial bool) (map[string]string, error) {
	_, urlGiven := s.given[settings.ServerPublicURL]
	urlMissing := !urlGiven && base.String(settings.ServerPublicURL) == ""
	exposureMissing := initial && s.cmd.Exposure == nil
	ask := s.prompter
	if initial && !urlMissing && !exposureMissing || !initial && s.anySettingGiven() {
		ask = nil
	}
	if ask == nil {
		var missing []string
		if urlMissing {
			missing = append(missing, "--public-url")
		}
		if exposureMissing {
			missing = append(missing, "--exposure")
		}
		if initial && !s.cmd.AdminFlags.NoAdmin && s.cmd.AdminFlags.AdminEmail == nil && s.prompter == nil {
			missing = append(missing, "--admin-email with --admin-password-file (or --no-admin)")
		}
		if len(missing) > 0 {
			return nil, argumentErrorf("missing required arguments: %s", strings.Join(missing, ", "))
		}
	}
	s.asked = ask != nil
	r := &resolver{s: s, base: base, ask: ask, values: map[string]string{}}
	if err := r.resolve(initial); err != nil {
		if errors.Is(err, errInputClosed) {
			return nil, argumentErrorf("%s", setupCancelledMessage)
		}
		return nil, err
	}
	return r.values, nil
}

// resolver decides the value of every setup item.
type resolver struct {
	s      *setupRun
	base   *settings.Snapshot
	ask    *Prompter // nil: no questions
	values map[string]string
}

// pick sets the value of key: the given one, else the answer to q when the
// questions run, else def. Answers are checked with settings.NormalizeValue
// after q.Check, when q has one.
func (r *resolver) pick(key string, q Question, def string) error {
	if v, ok := r.s.given[key]; ok {
		r.values[key] = v.value
		return nil
	}
	if r.ask == nil {
		r.values[key] = def
		return nil
	}
	if q.Default == "" {
		q.Default = def
	}
	check := q.Check
	q.Check = func(answer string) (string, error) {
		if check != nil {
			var err error
			if answer, err = check(answer); err != nil {
				return "", err
			}
		}
		v, err := settings.NormalizeValue(key, answer)
		if err != nil {
			return "", errors.New(fieldMessage(err))
		}
		return v, nil
	}
	v, err := r.ask.Ask(q)
	if err != nil {
		return err
	}
	r.values[key] = v
	return nil
}

// given reports whether key is given on the command line.
func (r *resolver) given(key string) bool {
	_, ok := r.s.given[key]
	return ok
}

// resolve decides every item in the order of the questions.
func (r *resolver) resolve(initial bool) error {
	if err := r.pick(settings.ServerPublicURL, Question{
		Label: "Public URL (for example https://files.example.org)",
	}, r.base.String(settings.ServerPublicURL)); err != nil {
		return err
	}
	publicURL := r.values[settings.ServerPublicURL]
	warnPublicURL(publicURL)

	exposure, changed, err := r.exposure(initial)
	if err != nil {
		return err
	}
	if err := r.listener(exposure, initial || changed); err != nil {
		return err
	}
	if err := r.site(initial); err != nil {
		return err
	}
	if err := r.storage(); err != nil {
		return err
	}
	return r.encryption(publicURL)
}

// currentExposure returns the exposure of the current settings: direct when
// no trusted proxy is saved, proxy otherwise.
func currentExposure(base *settings.Snapshot) string {
	if base.String(settings.ServerTrustedProxies) == "" {
		return exposureDirect
	}
	return exposureProxy
}

// exposure returns the exposure, and whether it differs from the current
// one of an existing installation.
func (r *resolver) exposure(initial bool) (exposure string, changed bool, err error) {
	current := ""
	if !initial {
		current = currentExposure(r.base)
	}
	switch {
	case r.s.cmd.Exposure != nil:
		exposure = *r.s.cmd.Exposure
	case r.ask != nil:
		exposure, err = r.ask.Ask(Question{
			Label:   "Exposure: direct (the server faces the network) or proxy (behind a reverse proxy)",
			Default: current,
			Check: func(s string) (string, error) {
				s = strings.ToLower(s)
				if s != exposureDirect && s != exposureProxy {
					return "", errors.New("answer direct or proxy")
				}
				return s, nil
			},
		})
		if err != nil {
			return "", false, err
		}
	default:
		exposure = current
	}
	return exposure, !initial && exposure != current, nil
}

// listener decides the listen address, port, TLS files and trusted proxies
// for exposure. With useDefaults, the listen address and trusted proxies
// that are not given take the defaults of the exposure, and a change to
// proxy clears the TLS files. A TLS file given for proxy, a trusted proxy
// given for direct, and proxy without a trusted proxy are ExitErrors with
// ExitArgument.
func (r *resolver) listener(exposure string, useDefaults bool) error {
	defaults := exposureDefaults[exposure]
	cur := r.base.String
	listen, trusted := cur(settings.ServerListenAddress), cur(settings.ServerTrustedProxies)
	if useDefaults {
		listen, trusted = defaults.listen, defaults.trusted
	}
	if err := r.pick(settings.ServerListenAddress, Question{Label: "Listen address"}, listen); err != nil {
		return err
	}
	if err := r.pick(settings.ServerPort, Question{Label: "Port"}, cur(settings.ServerPort)); err != nil {
		return err
	}
	cert, key := r.s.given[settings.ServerTLSCertFile], r.s.given[settings.ServerTLSKeyFile]
	if exposure == exposureProxy {
		for _, v := range []setupValue{cert, key} {
			if v.value != "" {
				return argumentErrorf("%s cannot be used with the proxy exposure: TLS ends at the reverse proxy", v.source)
			}
		}
		if err := r.pick(settings.ServerTrustedProxies, Question{
			Label: "Trusted proxies (IP addresses or CIDRs, comma-separated)",
			Check: requireAnswer("at least one trusted proxy is required"),
		}, trusted); err != nil {
			return err
		}
		if r.values[settings.ServerTrustedProxies] == "" {
			return argumentErrorf("%s must name at least one address for the proxy exposure",
				r.s.given[settings.ServerTrustedProxies].source)
		}
		if useDefaults {
			r.values[settings.ServerTLSCertFile], r.values[settings.ServerTLSKeyFile] = "", ""
		} else {
			r.keep(settings.ServerTLSCertFile, settings.ServerTLSKeyFile)
		}
		return nil
	}
	if v, ok := r.s.given[settings.ServerTrustedProxies]; ok && v.value != "" {
		return argumentErrorf("%s cannot be used with the direct exposure: it uses no forwarding headers", v.source)
	}
	r.values[settings.ServerTrustedProxies] = ""
	return r.certificate()
}

// keep sets keys to their given or current values.
func (r *resolver) keep(keys ...string) {
	for _, k := range keys {
		if v, ok := r.s.given[k]; ok {
			r.values[k] = v.value
		} else {
			r.values[k] = r.base.String(k)
		}
	}
}

// certificate decides the TLS certificate and key files of the direct
// exposure. When both are asked, the pair must load and must not have
// expired, or both are asked again.
func (r *resolver) certificate() error {
	certKey, keyKey := settings.ServerTLSCertFile, settings.ServerTLSKeyFile
	if r.ask == nil || r.given(certKey) || r.given(keyKey) {
		r.keep(certKey, keyKey)
		return nil
	}
	for {
		if err := r.pick(certKey, Question{
			Label: "TLS certificate file for HTTPS (PEM; empty for none)", Optional: true, Check: absPath,
		}, r.base.String(certKey)); err != nil {
			return err
		}
		if r.values[certKey] == "" {
			r.values[keyKey] = ""
			return nil
		}
		if err := r.pick(keyKey, Question{
			Label: "TLS private key file (PEM)", Check: absPath,
		}, r.base.String(keyKey)); err != nil {
			return err
		}
		_, err := settings.LoadCertificatePair(r.values[certKey], r.values[keyKey])
		if err == nil {
			return nil
		}
		r.ask.fail(err.Error())
	}
}

// absPath returns the absolute form of a file path answer.
func absPath(p string) (string, error) {
	return filepath.Abs(p)
}

// requireAnswer returns a check that rejects the empty answer with msg.
func requireAnswer(msg string) func(string) (string, error) {
	return func(s string) (string, error) {
		if strings.TrimSpace(s) == "" {
			return "", errors.New(msg)
		}
		return s, nil
	}
}

// site decides the site name and the default language and time zone of new
// users. A new installation takes the language and time zone of the OS as
// defaults.
func (r *resolver) site(initial bool) error {
	cur := r.base.String
	if err := r.pick(settings.SiteName, Question{Label: "Site name"}, cur(settings.SiteName)); err != nil {
		return err
	}
	lang, tz := cur(settings.SiteDefaultLanguage), cur(settings.SiteDefaultTimezone)
	langNote, tzNote := "", ""
	if initial {
		if l, ok := i18n.DetectOSLanguage(); ok {
			lang = l
		} else {
			langNote = " (could not detect from the OS)"
		}
		if z, ok := i18n.DetectOSTimeZone(); ok {
			tz = z
		} else {
			tzNote = " (could not detect from the OS)"
		}
	}
	if err := r.pick(settings.SiteDefaultLanguage, Question{
		Label: "Default language of new users (" + strings.Join(i18n.Languages, ", ") + ")" + langNote,
	}, lang); err != nil {
		return err
	}
	return r.pick(settings.SiteDefaultTimezone, Question{
		Label: "Default time zone of new users (for example Asia/Tokyo or UTC)" + tzNote,
	}, tz)
}

// encryption decides the server-side and end-to-end encryption policies.
// The end-to-end policy is not asked while publicURL is not HTTPS.
func (r *resolver) encryption(publicURL string) error {
	cur := r.base.String
	policies := "(disabled, optional_off, optional_on, required)"
	if err := r.pick(settings.EncryptionServerPolicy, Question{
		Label: "Server-side encryption policy " + policies,
	}, cur(settings.EncryptionServerPolicy)); err != nil {
		return err
	}
	if r.ask != nil && !r.given(settings.EncryptionE2EPolicy) && !settings.IsSecurePublicURL(publicURL) {
		r.s.env.Text("%s", e2eUnchangedMessage)
		r.values[settings.EncryptionE2EPolicy] = cur(settings.EncryptionE2EPolicy)
		return nil
	}
	return r.pick(settings.EncryptionE2EPolicy, Question{
		Label: "End-to-end encryption policy " + policies,
	}, cur(settings.EncryptionE2EPolicy))
}

// warnPublicURL warns when publicURL is not a secure connection and when it
// has a path.
func warnPublicURL(publicURL string) {
	if !settings.IsSecurePublicURL(publicURL) {
		slog.Warn(settings.NotHTTPSWarning, "url", publicURL)
	}
	if u, err := url.Parse(publicURL); err == nil && u.Path != "" {
		slog.Warn(subPathWarning, "origin", u.Scheme+"://"+u.Host)
	}
}

// changes returns the changes from base to values, followed by the other
// settings given with --set, leaving out values equal to the current ones.
func (s *setupRun) changes(base *settings.Snapshot, values map[string]string) []settings.Change {
	var changes []settings.Change
	add := func(key, value string) {
		if value != base.String(key) {
			changes = append(changes, settings.Change{Key: key, Value: value})
		}
	}
	for _, key := range setupItemKeys {
		add(key, values[key])
	}
	for _, key := range s.setKeys {
		add(key, s.given[key].value)
	}
	return changes
}

// settingsError converts a failure of settings.Prepare into an ExitError:
// rejected values and the end-to-end policy rule are ExitArgument, naming
// the argument that gave each value.
func (s *setupRun) settingsError(err error) error {
	var ve *settings.ValidationError
	switch {
	case errors.As(err, &ve):
		parts := make([]string, len(ve.Errors))
		for i, fe := range ve.Errors {
			name := fe.Key
			if v, ok := s.given[fe.Key]; ok {
				name = v.source
			}
			parts[i] = name + ": " + fe.Message
		}
		return argumentErrorf("invalid settings: %s", strings.Join(parts, "; "))
	case errors.Is(err, settings.ErrE2ERequiresHTTPS):
		return argumentErrorf("%s", err.Error())
	}
	return modules.NewExitErrorf(modules.ExitConfig, "failed to check the settings: %v", err)
}

// warnCertificate warns about the TLS certificate of values: a key file that
// other users can access, a certificate that expires within
// tlsExpiryWarning, and, for the direct exposure, one that does not cover the
// host of the public URL. With unchecked, the pair has
// not been checked by settings.Prepare (the paths are unchanged), and a pair
// that does not load or has expired is warned about as well.
func (s *setupRun) warnCertificate(values map[string]string, unchecked bool) {
	cert, key := values[settings.ServerTLSCertFile], values[settings.ServerTLSKeyFile]
	if cert == "" || key == "" {
		return
	}
	leaf, err := settings.LoadCertificatePair(cert, key)
	if err != nil {
		if unchecked {
			slog.Warn("the saved TLS certificate cannot be used; the server does not start until it is fixed", "error", err)
		}
		return
	}
	settings.WarnOpenTLSKey(key)
	if leaf.NotAfter.Before(s.now.Add(tlsExpiryWarning)) {
		slog.Warn("the TLS certificate expires within 30 days", "expires", i18n.FormatRFC3339(leaf.NotAfter, time.UTC))
	}
	if values[settings.ServerTrustedProxies] != "" {
		return
	}
	u, err := url.Parse(values[settings.ServerPublicURL])
	if err != nil {
		return
	}
	if leaf.VerifyHostname(u.Hostname()) != nil {
		slog.Warn("the TLS certificate does not cover the host of the public URL", "host", u.Hostname())
	}
}
