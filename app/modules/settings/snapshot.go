package settings

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"secure_hands/app/models"
)

// Snapshot is the typed value of every setting at one revision of the
// settings table. A Snapshot is never changed, so a request can keep using
// the snapshot it started with while a newer one replaces it.
type Snapshot struct {
	revision int64
	// rows are the stored rows of the defined keys, as stored.
	rows map[string]string
	// values are the effective values of every defined key.
	values   map[string]value
	problems []Problem
}

// value is the effective value of one setting, parsed for its kind.
type value struct {
	// text is the stored form; for a secret, the encrypted text form.
	text     string
	num      int64
	flag     bool
	prefixes []netip.Prefix
	links    []FooterLink
	perms    []string
}

// Problem is a stored row that a snapshot ignores: an unknown key, or a value
// that fails the checks of its definition (the default is used instead).
type Problem struct {
	Key     string
	Value   string
	Reason  string
	Unknown bool
	redact  bool
}

// Message returns the log message of the problem. Values of settings that
// are secret or hold email addresses are left out.
func (p Problem) Message() string {
	switch {
	case p.Unknown:
		return fmt.Sprintf("unknown saved setting %s is ignored", p.Key)
	case p.redact:
		return fmt.Sprintf("invalid saved setting %s: %s; using the default", p.Key, p.Reason)
	default:
		return fmt.Sprintf("invalid saved setting %s=%q: %s; using the default", p.Key, p.Value, p.Reason)
	}
}

// defaultValues holds the parsed default of every definition.
var defaultValues = func() map[string]value {
	m := make(map[string]value, len(definitions))
	for _, d := range definitions {
		if d.Default == "" {
			m[d.Key] = value{}
			continue
		}
		v, err := parseValue(d, d.Default)
		if err != nil {
			panic(fmt.Sprintf("settings: invalid default of %s: %v", d.Key, err))
		}
		m[d.Key] = v
	}
	return m
}()

// Defaults returns the snapshot of revision 0 with no stored rows: every
// setting has its default.
func Defaults() *Snapshot {
	return FromRows(0, nil)
}

// Load reads the revision and every row of the settings table in one read
// transaction and returns their snapshot.
func Load(ctx context.Context, db *sql.DB) (*Snapshot, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return Read(ctx, tx)
}

// Read reads the revision and every row of the settings table with q and
// returns their snapshot. Inside a transaction the two reads are
// consistent.
func Read(ctx context.Context, q models.Querier) (*Snapshot, error) {
	rev, err := models.GetSettingsRevision(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := models.ListSettings(ctx, q)
	if err != nil {
		return nil, err
	}
	return FromRows(rev, rows), nil
}

// FromRows returns the snapshot of the stored rows at revision. Unknown keys
// and invalid values become Problems and the default is used.
func FromRows(revision int64, rows []models.Setting) *Snapshot {
	s := &Snapshot{
		revision: revision,
		rows:     make(map[string]string, len(rows)),
		values:   make(map[string]value, len(definitions)),
	}
	for k, v := range defaultValues {
		s.values[k] = v
	}
	for _, r := range rows {
		d, ok := Lookup(r.Key)
		if !ok {
			s.problems = append(s.problems, Problem{Key: r.Key, Unknown: true})
			continue
		}
		s.rows[r.Key] = r.Value
		v, err := parseValue(d, r.Value)
		if err != nil {
			s.problems = append(s.problems, Problem{Key: r.Key, Value: r.Value, Reason: err.Error(), redact: d.Redact})
			continue
		}
		s.values[r.Key] = v
	}
	return s
}

// parseValue checks the stored text of d and parses it for its kind.
func parseValue(d Definition, stored string) (value, error) {
	if d.Kind == KindSecret {
		if !validSealedText(stored) {
			return value{}, errors.New("is not an encrypted value")
		}
		return value{text: stored}, nil
	}
	text, err := normalize(d, stored, false)
	if err != nil {
		return value{}, err
	}
	v := value{text: text}
	switch d.Kind {
	case KindBool:
		v.flag = text == "true"
	case KindInt, KindBytes:
		v.num, err = strconv.ParseInt(text, 10, 64)
	case KindCIDRList:
		v.prefixes = parsePrefixes(text)
	case KindJSON:
		switch d.Key {
		case SiteFooterLinks:
			err = json.Unmarshal([]byte(text), &v.links)
		case UsersDefaultPermissions:
			err = json.Unmarshal([]byte(text), &v.perms)
		}
	}
	return v, err
}

// Minimum size and prefix of the text form of an encrypted value
// (generation 4, nonce 12 and tag 16 bytes, in base64url without padding
// after "enc:v1:").
const (
	sealedTextPrefix   = "enc:v1:"
	minSealedTextBytes = 32
)

// validSealedText reports whether s has the text form of an encrypted value:
// the prefix and base64url without padding or line breaks.
func validSealedText(s string) bool {
	rest, ok := strings.CutPrefix(s, sealedTextPrefix)
	if !ok || strings.ContainsAny(rest, "\r\n") {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(rest)
	return err == nil && len(b) >= minSealedTextBytes
}

// Revision returns system_state.settings_revision of the snapshot.
func (s *Snapshot) Revision() int64 {
	return s.revision
}

// Problems returns the stored rows that the snapshot ignores.
func (s *Snapshot) Problems() []Problem {
	return slices.Clone(s.problems)
}

// ServerProblem returns, as an error, the first invalid server.* value, or
// nil. The server does not start with such a value.
func (s *Snapshot) ServerProblem() error {
	for _, p := range s.problems {
		if !p.Unknown && strings.HasPrefix(p.Key, ServerPrefix) {
			return fmt.Errorf("invalid saved setting %s=%q: %s", p.Key, p.Value, p.Reason)
		}
	}
	return nil
}

// LogProblems writes a WARN for every problem, leaving out the invalid
// server.* values when skipServer is true.
func (s *Snapshot) LogProblems(skipServer bool) {
	for _, p := range s.problems {
		if skipServer && !p.Unknown && strings.HasPrefix(p.Key, ServerPrefix) {
			continue
		}
		slog.Warn(p.Message())
	}
}

// IsStored reports whether key has a stored row.
func (s *Snapshot) IsStored(key string) bool {
	_, ok := s.rows[key]
	return ok
}

// String returns the stored form of the value of key. Secret settings
// return "" (see SecretSet and OpenSecret).
func (s *Snapshot) String(key string) string {
	if mustLookup(key).Secret() {
		return ""
	}
	return s.values[key].text
}

// Bool returns the value of a bool setting.
func (s *Snapshot) Bool(key string) bool {
	return s.typed(key, KindBool).flag
}

// Int returns the value of an int or bytes setting.
func (s *Snapshot) Int(key string) int64 {
	d := mustLookup(key)
	if d.Kind != KindInt && d.Kind != KindBytes {
		panic("settings: " + key + " is not a number")
	}
	return s.values[key].num
}

// Prefixes returns the prefixes of a cidr_list setting.
func (s *Snapshot) Prefixes(key string) []netip.Prefix {
	return slices.Clone(s.typed(key, KindCIDRList).prefixes)
}

// FooterLinks returns site.footer_links.
func (s *Snapshot) FooterLinks() []FooterLink {
	return slices.Clone(s.values[SiteFooterLinks].links)
}

// DefaultPermissions returns users.default_permissions.
func (s *Snapshot) DefaultPermissions() []string {
	return slices.Clone(s.values[UsersDefaultPermissions].perms)
}

// SecretSet reports whether the secret setting key has a value.
func (s *Snapshot) SecretSet(key string) bool {
	return s.typed(key, KindSecret).text != ""
}

// Opener decrypts the text form of a secret setting; *encryption.Keyring
// implements it.
type Opener interface {
	OpenSetting(key, text string) ([]byte, error)
}

// OpenSecret returns the plaintext of the secret setting key, or nil when
// it has no value.
func (s *Snapshot) OpenSecret(key string, o Opener) ([]byte, error) {
	text := s.typed(key, KindSecret).text
	if text == "" {
		return nil, nil
	}
	return o.OpenSetting(key, text)
}

// typed returns the value of key, which must be of kind.
func (s *Snapshot) typed(key string, kind Kind) value {
	if mustLookup(key).Kind != kind {
		panic("settings: " + key + " is not of kind " + string(kind))
	}
	return s.values[key]
}
