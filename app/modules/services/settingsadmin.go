package services

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// ActionSettingsUpdate is the audit action of a saved change of the
// settings or of the logo.
const ActionSettingsUpdate = "settings.update"

// Members of the details of settings.update.
const (
	detailChanged       = "changed"
	detailBefore        = "before"
	detailAfter         = "after"
	detailValuesOmitted = "values_omitted"
	detailLogoSHA256    = "logo_sha256"
	// logoKey is the name of the logo in details.changed.
	logoKey = "logo"
)

// auditDetailsMargin is the room kept free below MaxAuditDetailsBytes for
// the members that the audit adds to the details itself (localDetails).
const auditDetailsMargin = 256

// Values of the logo.
const (
	// logoVersionLength is how many hex characters of the SHA-256 of the
	// logo name its URL.
	logoVersionLength = 16
	// logoField is the field of validation_failed of a rejected logo.
	logoField = "logo"
	// reauthMember is the member of the body of PATCH /settings that holds
	// the re-authentication.
	reauthMember = "reauth"
	// applyIPModeField is the query parameter that applies logs.ip_mode to
	// the stored IPs.
	applyIPModeField = "apply_ip_mode_to_existing"
)

// stopKeys are the settings whose change can stop links from accepting
// uploads (requestStatus).
var stopKeys = []string{
	settings.RequestsEnabled, settings.RequestsRequirePassword,
	settings.EncryptionServerPolicy, settings.EncryptionE2EPolicy,
}

// Settings runs the operations of the administrators on the server settings
// and on the logo of the site.
type Settings struct {
	db     *sql.DB
	users  *Users
	audit  *Audit
	sealer settings.Sealer
	now    func() time.Time
	// Saved, when set, is told that a change of the settings committed, so
	// that the new values take effect at once.
	Saved func()
}

// NewSettings returns the settings operations over the account operations
// users. Secret values are encrypted with sealer; with a nil sealer a
// change of a secret setting fails.
func NewSettings(users *Users, sealer settings.Sealer) *Settings {
	return &Settings{db: users.db, users: users, audit: users.audit, sealer: sealer, now: time.Now}
}

// SecretState is the value of a secret setting in the API: whether it has a
// value. The value itself is never returned.
type SecretState struct {
	Set bool `json:"set"`
}

// SettingValues are the values of the settings by key in the API form: a
// boolean for bool, an integer for int and bytes, an array of strings for
// cidr_list, the JSON value for json, SecretState for secret and a string
// for the other kinds. It is written in the order of the settings table.
type SettingValues map[string]any

// MarshalJSONTo writes the values as one object in the order of the
// settings table.
func (v SettingValues) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, d := range settings.All() {
		val, ok := v[d.Key]
		if !ok {
			continue
		}
		if err := enc.WriteToken(jsontext.String(d.Key)); err != nil {
			return err
		}
		if err := json.MarshalEncode(enc, val); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

// SettingsValues is the answer of GET and PATCH /settings: the revision of
// the settings (the ETag) and the value of every setting that
// administrators can change.
type SettingsValues struct {
	Revision int64         `json:"revision"`
	Values   SettingValues `json:"values"`
}

// SettingDefinition is the definition of one setting in the API form (GET
// /settings/schema). Type is the kind of the setting (settings.Kind).
// Minimum and Maximum bound an int or bytes value and Step is the unit of
// a bytes value; MinLength and MaxLength bound a string value in characters
// and a secret value in bytes.
type SettingDefinition struct {
	Key             string   `json:"key"`
	Category        string   `json:"category"`
	Type            string   `json:"type"`
	Default         any      `json:"default"`
	Minimum         *int64   `json:"minimum,omitzero"`
	Maximum         *int64   `json:"maximum,omitzero"`
	Step            *int64   `json:"step,omitzero"`
	MinLength       *int64   `json:"min_length,omitzero"`
	MaxLength       *int64   `json:"max_length,omitzero"`
	Enum            []string `json:"enum,omitzero"`
	Required        bool     `json:"required"`
	RequiredWhen    string   `json:"required_when,omitzero"`
	RestartRequired bool     `json:"restart_required"`
	Secret          bool     `json:"secret"`
}

// SettingsSchema is the answer of GET /settings/schema: the definitions of
// the settings that administrators can change, in the order of the
// settings table.
type SettingsSchema struct {
	Items []SettingDefinition `json:"items"`
}

// SettingInput is one member of the body of PATCH /settings: a setting key
// and its JSON value; null resets the setting to its default.
type SettingInput struct {
	Key   string
	Value jsontext.Value
}

// SettingText returns the member that sets key to value in the text form
// of "settings set" (a bytes value may end with KiB, MiB, GiB or TiB, a
// cidr_list is comma-separated and a json value is its JSON text). Invalid
// UTF-8 in value is replaced by U+FFFD.
func SettingText(key, value string) SettingInput {
	quoted, _ := jsontext.AppendQuote(nil, value)
	return SettingInput{Key: key, Value: quoted}
}

// SettingReset returns the member that resets key to its default.
func SettingReset(key string) SettingInput {
	return SettingInput{Key: key, Value: jsontext.Value("null")}
}

// SettingsPatch is the body of PATCH /settings: the new values by setting
// key, in the order given, and the re-authentication of an API key.
type SettingsPatch struct {
	Values []SettingInput
	Reauth *Reauth
}

// MarshalJSONTo writes the patch as one object: the members of Values,
// then reauth when set.
func (p SettingsPatch) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, in := range p.Values {
		if err := enc.WriteToken(jsontext.String(in.Key)); err != nil {
			return err
		}
		if err := enc.WriteValue(in.Value); err != nil {
			return err
		}
	}
	if p.Reauth != nil {
		if err := enc.WriteToken(jsontext.String(reauthMember)); err != nil {
			return err
		}
		if err := json.MarshalEncode(enc, p.Reauth); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

// UnmarshalJSONFrom reads the patch from one object: the member reauth (null
// is the same as absent) and every other member as a setting.
func (p *SettingsPatch) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	*p = SettingsPatch{}
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '{' {
		return errors.New("the body must be a JSON object")
	}
	for dec.PeekKind() != '}' {
		name, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if key := name.String(); key != reauthMember {
			v, err := dec.ReadValue()
			if err != nil {
				return err
			}
			p.Values = append(p.Values, SettingInput{Key: key, Value: v.Clone()})
			continue
		}
		if dec.PeekKind() == 'n' {
			if _, err := dec.ReadToken(); err != nil {
				return err
			}
			continue
		}
		p.Reauth = new(Reauth)
		if err := json.UnmarshalDecode(dec, p.Reauth); err != nil {
			return err
		}
	}
	_, err = dec.ReadToken()
	return err
}

// SettingsImpact is what saving a change of the settings does at once: the
// received files that requests.received_retention_days removes, the open
// uploads of the links that stop accepting uploads and the number of those
// links, and the changed settings that take effect after a restart.
type SettingsImpact struct {
	ReceivedFilesToDelete int64    `json:"received_files_to_delete"`
	UploadsToAbort        int64    `json:"uploads_to_abort"`
	RequestsStopped       int64    `json:"requests_stopped"`
	RestartRequired       []string `json:"restart_required"`
}

// SettingsImpacts is the answer of PATCH /settings?dry_run=true.
type SettingsImpacts struct {
	Impacts SettingsImpact `json:"impacts"`
}

// apiValue returns the value of the setting d in snap in the API form
// (SettingValues).
func apiValue(snap *settings.Snapshot, d settings.Definition) any {
	switch d.Kind {
	case settings.KindSecret:
		return SecretState{Set: snap.SecretSet(d.Key)}
	case settings.KindBool:
		return snap.Bool(d.Key)
	case settings.KindInt, settings.KindBytes:
		return snap.Int(d.Key)
	case settings.KindCIDRList:
		out := []string{}
		for _, p := range snap.Prefixes(d.Key) {
			out = append(out, p.String())
		}
		return out
	case settings.KindJSON:
		return jsontext.Value(snap.String(d.Key))
	}
	return snap.String(d.Key)
}

// adminDefinitions returns the definitions of the settings that
// administrators can change, in the order of the settings table.
func adminDefinitions() []settings.Definition {
	return slices.DeleteFunc(settings.All(), func(d settings.Definition) bool {
		return d.Access != settings.AccessAdmin
	})
}

// settingsValues returns the answer of GET /settings for snap.
func settingsValues(snap *settings.Snapshot) SettingsValues {
	values := SettingValues{}
	for _, d := range adminDefinitions() {
		values[d.Key] = apiValue(snap, d)
	}
	return SettingsValues{Revision: snap.Revision(), Values: values}
}

// Get returns the saved settings, read from the database. Admins only.
func (s *Settings) Get(ctx context.Context, actor *Actor) (SettingsValues, error) {
	if err := RequireAdmin(actor); err != nil {
		return SettingsValues{}, err
	}
	snap, err := settings.Load(ctx, s.db)
	if err != nil {
		return SettingsValues{}, err
	}
	return settingsValues(snap), nil
}

// Schema returns the definitions of the settings that administrators can
// change. Admins only.
func (s *Settings) Schema(_ context.Context, actor *Actor) (SettingsSchema, error) {
	if err := RequireAdmin(actor); err != nil {
		return SettingsSchema{}, err
	}
	defaults := settings.Defaults()
	defs := adminDefinitions()
	out := SettingsSchema{Items: make([]SettingDefinition, 0, len(defs))}
	for _, d := range defs {
		item := SettingDefinition{
			Key: d.Key, Category: string(d.Section), Type: string(d.Kind), Default: apiValue(defaults, d),
			Enum: d.Choices, Required: d.Required.Always, RestartRequired: d.Apply == settings.ApplyRestart,
			Secret: d.Secret(),
		}
		if d.Required.WhenKey != "" {
			item.RequiredWhen = d.Required.String()
		}
		switch d.Kind {
		case settings.KindInt, settings.KindBytes:
			item.Minimum, item.Maximum = int64Ptr(int64(d.Min)), int64Ptr(int64(d.Max))
			if d.Step > 0 {
				item.Step = int64Ptr(int64(d.Step))
			}
		case settings.KindString, settings.KindSecret:
			if d.MinLength > 0 {
				item.MinLength = int64Ptr(int64(d.MinLength))
			}
			if d.MaxLength > 0 {
				item.MaxLength = int64Ptr(int64(d.MaxLength))
			}
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// int64Ptr returns a pointer to v.
func int64Ptr(v int64) *int64 {
	return &v
}

// inputText returns the text form of the JSON value v of a change of d: a
// string as it is, and for the kinds that have them a boolean, an unsigned
// integer, an array of strings (cidr_list, joined by commas) and an array
// or object (json, compacted). ok is false for any other JSON type.
func inputText(d settings.Definition, v jsontext.Value) (string, bool) {
	kind := v.Kind()
	if kind == '"' {
		var s string
		return s, json.Unmarshal(v, &s) == nil
	}
	switch d.Kind {
	case settings.KindBool:
		if kind == 't' || kind == 'f' {
			return string(v), true
		}
	case settings.KindInt, settings.KindBytes:
		var n uint64
		if kind == '0' && json.Unmarshal(v, &n) == nil {
			return strconv.FormatUint(n, 10), true
		}
	case settings.KindCIDRList:
		var list []string
		if kind == '[' && json.Unmarshal(v, &list) == nil {
			return strings.Join(list, ","), true
		}
	case settings.KindJSON:
		if kind == '[' || kind == '{' {
			c := v.Clone()
			return string(c), c.Compact() == nil
		}
	}
	return "", false
}

// checkPatch returns the changes of the members of in: null resets a key,
// and any other value is converted to its text form (inputText; another
// JSON type is invalid_format of the key). Keys that are not settings
// administrators can change are passed on for settings.Prepare to reject.
// applyIPMode needs logs.ip_mode among the members (not_allowed of
// apply_ip_mode_to_existing otherwise).
func checkPatch(in SettingsPatch, applyIPMode bool) ([]settings.Change, error) {
	var errs []FieldError
	changes := make([]settings.Change, 0, len(in.Values))
	ipMode := false
	for _, v := range in.Values {
		ipMode = ipMode || v.Key == settings.LogsIPMode
		if v.Value.Kind() == 'n' {
			changes = append(changes, settings.Change{Key: v.Key, Reset: true})
			continue
		}
		d, ok := settings.Lookup(v.Key)
		if !ok || d.Access != settings.AccessAdmin {
			changes = append(changes, settings.Change{Key: v.Key})
			continue
		}
		text, ok := inputText(d, v.Value)
		if !ok {
			errs = append(errs, Field(v.Key, RuleInvalidFormat))
			continue
		}
		changes = append(changes, settings.Change{Key: v.Key, Value: text})
	}
	if applyIPMode && !ipMode {
		errs = append(errs, Field(applyIPModeField, RuleNotAllowed))
	}
	if len(errs) > 0 {
		return nil, Invalid(errs...)
	}
	return changes, nil
}

// settingsError returns the API error of a change that settings.Prepare or
// Plan.Write rejected: validation_failed with the rejected keys, 409
// state_conflict e2e_requires_https, and server_busy for a change saved by
// someone else at the same time.
func settingsError(err error) error {
	if ve, ok := errors.AsType[*settings.ValidationError](err); ok {
		errs := make([]FieldError, len(ve.Errors))
		for i, fe := range ve.Errors {
			errs[i] = FieldError{Field: fe.Key, Rule: fe.Rule, Limit: fe.Limit}
		}
		return Invalid(errs...)
	}
	switch {
	case errors.Is(err, settings.ErrE2ERequiresHTTPS):
		return StateConflict(ReasonE2ERequiresHTTPS, err.Error(), 0)
	case errors.Is(err, settings.ErrConcurrentChange):
		return ServerBusy(1)
	}
	return err
}

// prepare checks in against the saved settings base and If-Match ifMatch
// (the revision) and returns the plan of its changes.
func (s *Settings) prepare(base *settings.Snapshot, changes []settings.Change, ifMatch string) (*settings.Plan, error) {
	if err := matchETag(ifMatch, base.Revision()); err != nil {
		return nil, err
	}
	plan, err := settings.Prepare(base, changes, s.sealer)
	if err != nil {
		return nil, settingsError(err)
	}
	return plan, nil
}

// Preview checks the change in as Update does and returns what saving it
// would do at once, saving nothing and without re-authentication. Admins
// only.
func (s *Settings) Preview(ctx context.Context, actor *Actor, in SettingsPatch, applyIPMode bool, ifMatch string) (SettingsImpacts, error) {
	if err := RequireAdmin(actor); err != nil {
		return SettingsImpacts{}, err
	}
	changes, err := checkPatch(in, applyIPMode)
	if err != nil {
		return SettingsImpacts{}, err
	}
	base, err := settings.Load(ctx, s.db)
	if err != nil {
		return SettingsImpacts{}, err
	}
	plan, err := s.prepare(base, changes, ifMatch)
	if err != nil {
		return SettingsImpacts{}, err
	}
	impact, err := s.impact(ctx, s.db, base, plan)
	return SettingsImpacts{Impacts: impact}, err
}

// impact returns what saving plan over base does at once.
func (s *Settings) impact(ctx context.Context, q models.Querier, base *settings.Snapshot, plan *settings.Plan) (SettingsImpact, error) {
	out := SettingsImpact{RestartRequired: []string{}}
	for _, d := range plan.Diffs() {
		if def, ok := settings.Lookup(d.Key); ok && def.Apply == settings.ApplyRestart {
			out.RestartRequired = append(out.RestartRequired, d.Key)
		}
	}
	after := plan.After()
	now := s.now().Unix()
	ids, err := stoppedLinks(ctx, q, base, after, now)
	if err != nil {
		return SettingsImpact{}, err
	}
	out.RequestsStopped = int64(len(ids))
	if out.UploadsToAbort, err = models.CountOpenRequestUploads(ctx, q, ids); err != nil {
		return SettingsImpact{}, err
	}
	if out.ReceivedFilesToDelete, err = receivedToDelete(ctx, q, base, after, now); err != nil {
		return SettingsImpact{}, err
	}
	return out, nil
}

// stoppedLinks returns the ids of the links, neither deleted nor expired at
// now, that accept uploads under before and are stopped under after
// (requestStatus).
func stoppedLinks(ctx context.Context, q models.Querier, before, after *settings.Snapshot, now int64) ([]int64, error) {
	if !slices.ContainsFunc(stopKeys, func(k string) bool { return before.String(k) != after.String(k) }) {
		return nil, nil
	}
	links, err := models.ListLiveFileRequests(ctx, q, now)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for i := range links {
		r := &links[i]
		if requestStatus(before, r, now) == RequestAccepting && requestStatus(after, r, now) == RequestStopped {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

// receivedToDelete returns how many received files the expiry timer
// removes at once when requests.received_retention_days changes from its
// value in before to its value in after: the files received that many days
// before now or earlier, counted while the new value is above 0 and either
// the old value was 0 or the new one is shorter.
func receivedToDelete(ctx context.Context, q models.Querier, before, after *settings.Snapshot, now int64) (int64, error) {
	days, prev := after.Int(settings.RequestsReceivedRetentionDays), before.Int(settings.RequestsReceivedRetentionDays)
	if days == 0 || (prev != 0 && days >= prev) {
		return 0, nil
	}
	return models.CountReceivedFilesBefore(ctx, q, now-days*secondsPerDay+1)
}

// Update saves the change in (a critical operation) and returns the saved
// settings. Every member is checked together first (checkPatch,
// settings.Prepare) and If-Match ifMatch must be the current revision; then
// the re-authentication. In one transaction it writes the change, aborts
// the open uploads of the links that stop accepting uploads
// (upload_revoked), records the audit rows (auditSettings) and, with
// applyIPMode, applies the new logs.ip_mode to the stored IPs
// (anonymizeExisting). The audit rows of the transaction record the IP of
// the actor by the new logs.ip_mode. A change that saves the current values
// writes and records nothing. Admins only.
func (s *Settings) Update(ctx context.Context, actor *Actor, in SettingsPatch, applyIPMode bool, ifMatch string) (SettingsValues, error) {
	if err := RequireAdmin(actor); err != nil {
		return SettingsValues{}, err
	}
	changes, err := checkPatch(in, applyIPMode)
	if err != nil {
		return SettingsValues{}, err
	}
	base, err := settings.Load(ctx, s.db)
	if err != nil {
		return SettingsValues{}, err
	}
	if _, err := s.prepare(base, changes, ifMatch); err != nil {
		return SettingsValues{}, err
	}
	if err := s.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return SettingsValues{}, err
	}
	var aborted, erased int64
	saved := false
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		base, err := settings.Read(ctx, tx)
		if err != nil {
			return err
		}
		plan, err := s.prepare(base, changes, ifMatch)
		if err != nil {
			return err
		}
		if _, err := plan.Write(ctx, tx); err != nil {
			return settingsError(err)
		}
		saved = plan.Changed()
		after := plan.After()
		audit.ipMode = after.String(settings.LogsIPMode)
		now := s.now().Unix()
		ids, err := stoppedLinks(ctx, tx, base, after, now)
		if err != nil {
			return err
		}
		if aborted, err = models.AbortRequestUploadSessions(ctx, tx, ids, CodeUploadRevoked, now); err != nil {
			return err
		}
		if err := auditSettings(ctx, tx, audit, actor, base, after, plan.Diffs()); err != nil {
			return err
		}
		if applyIPMode {
			erased, err = anonymizeExisting(ctx, tx, audit, actor, after.String(settings.LogsIPMode))
		}
		return err
	})
	if err != nil {
		return SettingsValues{}, err
	}
	if erased > 0 {
		truncateWAL(ctx, s.db, sleepCtx)
	}
	s.users.uploadsAborted(aborted)
	if saved && s.Saved != nil {
		s.Saved()
	}
	return s.Get(ctx, actor)
}

// auditSettings records the changes diffs from base to after: a change of
// compat.enabled as compat.enable or compat.disable, and the other keys in
// one settings.update whose details hold the changed keys and, for the keys
// that are not redacted (settings.Definition.Redact), the values before and
// after in the API form. When the values would make the details too long,
// only the keys are recorded, with values_omitted true.
func auditSettings(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, base, after *settings.Snapshot, diffs []settings.Diff) error {
	var changed []string
	before, next := map[string]any{}, map[string]any{}
	for _, d := range diffs {
		if d.Key == settings.CompatEnabled {
			action := ActionCompatDisable
			if after.Bool(settings.CompatEnabled) {
				action = ActionCompatEnable
			}
			if err := audit.add(ctx, tx, actor, AuditEvent{Action: action}); err != nil {
				return err
			}
			continue
		}
		changed = append(changed, d.Key)
		if def, ok := settings.Lookup(d.Key); ok && !d.Redacted {
			before[d.Key], next[d.Key] = apiValue(base, def), apiValue(after, def)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	details := map[string]any{detailChanged: changed}
	if len(before) > 0 {
		details[detailBefore], details[detailAfter] = before, next
		if raw, err := json.Marshal(details, json.Deterministic(true)); err != nil ||
			len(raw) > MaxAuditDetailsBytes-auditDetailsMargin {
			delete(details, detailBefore)
			delete(details, detailAfter)
			details[detailValuesOmitted] = true
		}
	}
	return audit.add(ctx, tx, actor, AuditEvent{Action: ActionSettingsUpdate, Details: details})
}

// LogoURL returns the URL path of the logo under basePath (the path of the
// public URL): <basePath>/branding/<LogoName>, or nil while no logo is set.
func LogoURL(ctx context.Context, q models.Querier, basePath string) (*string, error) {
	name, ok, err := LogoName(ctx, q)
	if err != nil || !ok {
		return nil, err
	}
	u := basePath + "/branding/" + name
	return &u, nil
}

// LogoName returns the file name of the logo: logo-<the first 16 hex
// characters of its SHA-256>.<png or webp>. ok is false while no logo is
// set. Only the media type and the SHA-256 are read.
func LogoName(ctx context.Context, q models.Querier) (string, bool, error) {
	v, err := models.GetSiteLogoVersion(ctx, q)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return logoName(v.ContentType, v.SHA256), true, nil
}

// logoName returns the file name of a logo of contentType whose SHA-256 is
// the hex sum.
func logoName(contentType, sum string) string {
	ext := "png"
	if contentType == modules.LogoWebP {
		ext = "webp"
	}
	return "logo-" + sum[:logoVersionLength] + "." + ext
}

// LogoByName returns the logo whose file name (LogoName) is name;
// ErrNotFound for any other name and while no logo is set.
func LogoByName(ctx context.Context, q models.Querier, name string) (models.SiteLogo, error) {
	current, ok, err := LogoName(ctx, q)
	if err != nil {
		return models.SiteLogo{}, err
	}
	if !ok || current != name {
		return models.SiteLogo{}, ErrNotFound
	}
	l, err := models.GetSiteLogo(ctx, q)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && logoName(l.ContentType, l.SHA256) != name) {
		return models.SiteLogo{}, ErrNotFound
	}
	return l, err
}

// LogoTooLarge returns the payload_too_large error of a logo larger than
// modules.MaxLogoBytes.
func LogoTooLarge() *Error {
	return &Error{
		Code: CodePayloadTooLarge, Message: "the logo is larger than 512 KiB",
		Params: map[string]any{"limit": modules.MaxLogoBytes},
	}
}

// PutLogo stores data, an image of contentType, as the logo of the site (a
// critical operation). A logo larger than modules.MaxLogoBytes is
// payload_too_large; one that modules.InspectLogo rejects is
// validation_failed (field logo, invalid_format). The change is audited as
// settings.update (changed logo, logo_sha256) and notified as
// settings.changed; storing the current logo again changes and records
// nothing. Admins only.
func (s *Settings) PutLogo(ctx context.Context, actor *Actor, contentType string, data []byte) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	if len(data) > modules.MaxLogoBytes {
		return LogoTooLarge()
	}
	img, err := modules.InspectLogo(data, contentType)
	if err != nil {
		return Invalid(Field(logoField, RuleInvalidFormat))
	}
	if err := s.users.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	return s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		cur, err := models.GetSiteLogoVersion(ctx, tx)
		switch {
		case err == nil && cur.SHA256 == hexSum && cur.ContentType == img.ContentType:
			return nil
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var by *int64
		if !actor.Local {
			by = &actor.User.ID
		}
		err = models.PutSiteLogo(ctx, tx, models.SiteLogo{
			ContentType: img.ContentType, Data: data, SHA256: hexSum, Width: int64(img.Width), Height: int64(img.Height),
			UpdatedByUserID: by, UpdatedAt: s.now().Unix(),
		})
		if err != nil {
			return err
		}
		audit.notify(Event{Kind: EventSettingsChanged})
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionSettingsUpdate, Details: map[string]any{
			detailChanged: []string{logoKey}, detailLogoSHA256: hexSum,
		}})
	})
}

// DeleteLogo removes the logo of the site (a critical operation), audited
// as settings.update (changed logo, logo_sha256 null) and notified as
// settings.changed. Without a logo it changes and records nothing. Admins
// only.
func (s *Settings) DeleteLogo(ctx context.Context, actor *Actor) error {
	if err := RequireAdmin(actor); err != nil {
		return err
	}
	if err := s.users.requireReauth(ctx, actor, nil); err != nil {
		return err
	}
	return s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		_, err := models.GetSiteLogoVersion(ctx, tx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := models.DeleteSiteLogo(ctx, tx); err != nil {
			return err
		}
		audit.notify(Event{Kind: EventSettingsChanged})
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionSettingsUpdate, Details: map[string]any{
			detailChanged: []string{logoKey}, detailLogoSHA256: nil,
		}})
	})
}
