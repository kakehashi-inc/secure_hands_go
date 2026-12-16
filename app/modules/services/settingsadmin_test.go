package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image"
	"image/png"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/settings"
)

// settingsFixture runs the settings operations over the account fixture
// with a keyring of its own and a public URL with HTTPS, and counts the
// calls of Saved.
type settingsFixture struct {
	*accountFixture
	keyring  *encryption.Keyring
	settings *Settings
	saved    int
}

func newSettingsFixture(t *testing.T) *settingsFixture {
	t.Helper()
	f := newAccountFixture(t)
	f.setSetting(t, settings.ServerPublicURL, "https://files.example.org")
	keyring, err := encryption.Generate(f.clock.t)
	if err != nil {
		t.Fatal(err)
	}
	sf := &settingsFixture{accountFixture: f, keyring: keyring, settings: NewSettings(f.users, keyring)}
	sf.settings.now = f.clock.now
	sf.settings.Saved = func() { sf.saved++ }
	return sf
}

// members returns a change of the settings from pairs of a key and the JSON
// text of its value.
func members(kv ...string) SettingsPatch {
	var p SettingsPatch
	for i := 0; i+1 < len(kv); i += 2 {
		p.Values = append(p.Values, SettingInput{Key: kv[i], Value: jsontext.Value(kv[i+1])})
	}
	return p
}

// jsonText returns v as JSON text.
func jsonText(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// lastDetailsOf returns the details of the newest audit_logs row, decoded.
func (f *accountFixture) lastDetailsOf(t *testing.T) map[string]any {
	t.Helper()
	rows := f.auditRows(t)
	if len(rows) == 0 {
		t.Fatal("no audit rows")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(rows[len(rows)-1].Details), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// testPNG returns a PNG image of w by h pixels.
func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSettingsGetAndSchema(t *testing.T) {
	f := newSettingsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)

	got, err := f.settings.Get(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		settings.SiteName:             "SecureHands",
		settings.UploadParallel:       int64(3),
		settings.UploadAllowNoExpiry:  true,
		settings.SMTPPassword:         SecretState{},
		settings.ServerTrustedProxies: []string{"127.0.0.1/32", "::1/128"},
		settings.SiteFooterLinks:      jsontext.Value("[]"),
		settings.ServerPublicURL:      "https://files.example.org",
	} {
		if !reflect.DeepEqual(got.Values[key], want) {
			t.Errorf("%s = %#v, want %#v", key, got.Values[key], want)
		}
	}
	if _, ok := got.Values[settings.CompatLegacyPasswordSalt]; ok {
		t.Error("an internal setting is returned")
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	first, mid, last := strings.Index(text, `"server.public_url"`), strings.Index(text, `"site.name"`),
		strings.Index(text, `"smtp.timeout_seconds"`)
	if first < 0 || !(first < mid && mid < last) {
		t.Errorf("the values are not in the order of the settings table: %s", text)
	}

	schema, err := f.settings.Schema(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Items) != len(adminDefinitions()) {
		t.Errorf("schema has %d items, want %d", len(schema.Items), len(adminDefinitions()))
	}
	items := map[string]SettingDefinition{}
	for _, it := range schema.Items {
		items[it.Key] = it
	}
	if _, ok := items[settings.CompatLegacyPasswordSalt]; ok {
		t.Error("the schema lists an internal setting")
	}
	pw := items[settings.SMTPPassword]
	if pw.Type != "secret" || !pw.Secret || pw.Required || pw.RequiredWhen != "smtp.auth=true" ||
		pw.Default != (SecretState{}) || pw.Category != "mail" {
		t.Errorf("smtp.password = %+v", pw)
	}
	chunk := items[settings.UploadChunkBytes]
	if chunk.Type != "bytes" || chunk.Step == nil || *chunk.Step != int64(settings.MiB) || *chunk.Minimum != int64(5*settings.MiB) ||
		chunk.Default != int64(8*settings.MiB) {
		t.Errorf("upload.chunk_bytes = %+v", chunk)
	}
	name := items[settings.SiteName]
	if name.Type != "string" || *name.MinLength != 1 || *name.MaxLength != 64 || name.Minimum != nil || name.Default != "SecureHands" {
		t.Errorf("site.name = %+v", name)
	}
	url := items[settings.ServerPublicURL]
	if !url.Required || !url.RestartRequired || url.Category != "general" {
		t.Errorf("server.public_url = %+v", url)
	}
	if mode := items[settings.LogsIPMode]; !slices.Equal(mode.Enum, []string{"full", "truncated", "none"}) || mode.RestartRequired {
		t.Errorf("logs.ip_mode = %+v", mode)
	}

	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.settings.Get(ctx, user); errCode(err) != CodeForbidden {
		t.Errorf("Get by a user = %v", err)
	}
	if _, err := f.settings.Schema(ctx, user); errCode(err) != CodeForbidden {
		t.Errorf("Schema by a user = %v", err)
	}
}

func TestUpdateSettings(t *testing.T) {
	f := newSettingsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)
	before, err := f.settings.Get(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	f.clearAudit(t)

	in := members(
		settings.HotlinkEnabled, `false`, settings.UploadParallel, `2`, settings.SiteName, `"Files"`,
		settings.ServerTrustedProxies, `["10.0.0.0/8"]`, settings.UsersDefaultPermissions, `["requests.create"]`,
		settings.UploadMaxFileBytes, `"21474836480"`,
	)
	got, err := f.settings.Update(ctx, admin, in, false, ETag(before.Revision))
	if err != nil {
		t.Fatalf("Update = %v", err)
	}
	for key, want := range map[string]any{
		settings.HotlinkEnabled:          false,
		settings.UploadParallel:          int64(2),
		settings.SiteName:                "Files",
		settings.ServerTrustedProxies:    []string{"10.0.0.0/8"},
		settings.UsersDefaultPermissions: jsontext.Value(`["requests.create"]`),
		settings.UploadMaxFileBytes:      int64(20 * settings.GiB),
	} {
		if !reflect.DeepEqual(got.Values[key], want) {
			t.Errorf("%s = %#v, want %#v", key, got.Values[key], want)
		}
	}
	if got.Revision == before.Revision || f.saved != 1 {
		t.Errorf("revision %d -> %d, saved %d", before.Revision, got.Revision, f.saved)
	}
	if !slices.Equal(f.actions(t), []string{ActionSettingsUpdate}) {
		t.Fatalf("actions = %v", f.actions(t))
	}
	d := f.lastDetailsOf(t)
	wantChanged := []any{
		settings.ServerTrustedProxies, settings.SiteName, settings.UploadMaxFileBytes, settings.UploadParallel,
		settings.UsersDefaultPermissions, settings.HotlinkEnabled,
	}
	if !reflect.DeepEqual(d["changed"], wantChanged) {
		t.Errorf("changed = %v", d["changed"])
	}
	if b, a := d["before"].(map[string]any), d["after"].(map[string]any); b[settings.UploadParallel] != 3.0 ||
		a[settings.UploadParallel] != 2.0 || a[settings.SiteName] != "Files" || b[settings.HotlinkEnabled] != true {
		t.Errorf("before %v after %v", d["before"], d["after"])
	}

	// Saving the same values changes and records nothing.
	again, err := f.settings.Update(ctx, admin, in, false, "")
	if err != nil || again.Revision != got.Revision || f.saved != 1 || len(f.actions(t)) != 1 {
		t.Errorf("same values = %v, revision %d, saved %d, actions %v", err, again.Revision, f.saved, f.actions(t))
	}
	if _, err := f.settings.Update(ctx, admin, members(settings.SiteName, `"Other"`), false, ETag(before.Revision)); errCode(err) != CodePreconditionFailed {
		t.Errorf("stale If-Match = %v", err)
	}
	reset, err := f.settings.Update(ctx, admin, members(settings.UploadParallel, `null`), false, ETag(got.Revision))
	if err != nil || reset.Values[settings.UploadParallel] != int64(3) {
		t.Errorf("reset = %v %v", err, reset.Values[settings.UploadParallel])
	}

	for _, c := range []struct {
		in   SettingsPatch
		want []string
	}{
		{members(settings.UploadParallel, `true`), []string{"upload.parallel:invalid_format"}},
		{members(settings.UploadParallel, `-1`), []string{"upload.parallel:invalid_format"}},
		{members(settings.UploadParallel, `9`), []string{"upload.parallel:out_of_range"}},
		{members(settings.SMTPPassword, `5`), []string{"smtp.password:invalid_format"}},
		{members("nope", `1`, settings.CompatLegacyPasswordSalt, `"x"`),
			[]string{"nope:not_allowed", "compat.legacy_password_salt:not_allowed"}},
	} {
		if _, err := f.settings.Update(ctx, admin, c.in, false, ""); !reflect.DeepEqual(fieldRules(err), c.want) {
			t.Errorf("Update(%v) = %v, want %v", c.in.Values[0].Key, err, c.want)
		}
		if _, err := f.settings.Preview(ctx, admin, c.in, false, ""); !reflect.DeepEqual(fieldRules(err), c.want) {
			t.Errorf("Preview(%v) = %v, want %v", c.in.Values[0].Key, err, c.want)
		}
	}

	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.settings.Update(ctx, user, members(settings.SiteName, `"X"`), false, ""); errCode(err) != CodeForbidden {
		t.Errorf("Update by a user = %v", err)
	}
	if _, err := f.settings.Preview(ctx, user, members(settings.SiteName, `"X"`), false, ""); errCode(err) != CodeForbidden {
		t.Errorf("Preview by a user = %v", err)
	}
}

func TestUpdateSettingsRules(t *testing.T) {
	f := newSettingsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)

	// The E2E policy needs a public URL with HTTPS.
	f.setSetting(t, settings.ServerPublicURL, "http://files.example.org")
	for _, run := range []func() error{
		func() error {
			_, err := f.settings.Update(ctx, admin, members(settings.EncryptionE2EPolicy, `"optional_on"`), false, "")
			return err
		},
		func() error {
			_, err := f.settings.Preview(ctx, admin, members(settings.EncryptionE2EPolicy, `"optional_on"`), false, "")
			return err
		},
	} {
		err := run()
		if se, ok := err.(*Error); !ok || se.Code != CodeStateConflict || se.Params["reason"] != ReasonE2ERequiresHTTPS {
			t.Errorf("E2E over http = %v", err)
		}
	}
	f.setSetting(t, settings.ServerPublicURL, "https://files.example.org")

	// compat.enabled is recorded apart from the other keys.
	f.clearAudit(t)
	if _, err := f.settings.Update(ctx, admin, members(settings.CompatEnabled, `true`, settings.SiteName, `"Box"`), false, ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.actions(t), []string{ActionCompatEnable, ActionSettingsUpdate}) {
		t.Errorf("actions = %v", f.actions(t))
	}
	if d := f.lastDetailsOf(t); !reflect.DeepEqual(d["changed"], []any{settings.SiteName}) {
		t.Errorf("details = %v", d)
	}
	f.clearAudit(t)
	if _, err := f.settings.Update(ctx, admin, members(settings.CompatEnabled, `false`), false, ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.actions(t), []string{ActionCompatDisable}) {
		t.Errorf("actions = %v", f.actions(t))
	}

	// A secret is stored encrypted, never returned and never recorded.
	f.clearAudit(t)
	got, err := f.settings.Update(ctx, admin, members(settings.SMTPPassword, `"s3cret"`, settings.SMTPFromAddress, `"files@example.org"`), false, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Values[settings.SMTPPassword] != (SecretState{Set: true}) || got.Values[settings.SMTPFromAddress] != "files@example.org" {
		t.Errorf("values = %v %v", got.Values[settings.SMTPPassword], got.Values[settings.SMTPFromAddress])
	}
	stored, found, err := models.GetSetting(ctx, f.db, settings.SMTPPassword)
	if err != nil || !found || strings.Contains(stored, "s3cret") {
		t.Fatalf("stored = %q %v %v", stored, found, err)
	}
	if plain, err := f.keyring.OpenSetting(settings.SMTPPassword, stored); err != nil || string(plain) != "s3cret" {
		t.Errorf("OpenSetting = %q %v", plain, err)
	}
	d := f.lastDetailsOf(t)
	if !reflect.DeepEqual(d["changed"], []any{settings.SMTPFromAddress, settings.SMTPPassword}) || d["before"] != nil || d["after"] != nil {
		t.Errorf("details = %v", d)
	}
	if raw := f.auditRows(t)[0].Details; strings.Contains(raw, "s3cret") || strings.Contains(raw, "files@example.org") {
		t.Errorf("the details hold a redacted value: %s", raw)
	}

	// Values too long for the details are left out.
	for _, r := range []rune{0x20000, 0x20001} {
		f.clearAudit(t)
		notice := jsonText(t, strings.Repeat(string(r), 1000))
		if _, err := f.settings.Update(ctx, admin, members(settings.SiteLoginNotice, notice), false, ""); err != nil {
			t.Fatal(err)
		}
	}
	if d := f.lastDetailsOf(t); d["values_omitted"] != true || d["before"] != nil ||
		!reflect.DeepEqual(d["changed"], []any{settings.SiteLoginNotice}) {
		t.Errorf("long values = %v", d)
	}
}

func TestUpdateSettingsApplyIPMode(t *testing.T) {
	f := newSettingsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)
	if _, err := f.settings.Update(ctx, admin, members(settings.SiteName, `"X"`), true, ""); !reflect.DeepEqual(fieldRules(err), []string{"apply_ip_mode_to_existing:not_allowed"}) {
		t.Errorf("without logs.ip_mode = %v", err)
	}
	f.clearAudit(t)
	addLogRows(t, f.db, f.clock.t.Unix()-100)

	if _, err := f.settings.Update(ctx, admin, members(settings.LogsIPMode, `"truncated"`), true, ""); err != nil {
		t.Fatal(err)
	}
	var accessIP string
	if err := f.db.QueryRow(`SELECT ip FROM access_logs`).Scan(&accessIP); err != nil || accessIP != "192.0.2.0/24" {
		t.Errorf("access_logs ip = %q %v", accessIP, err)
	}
	rows := f.auditRows(t)
	var got []string
	for _, r := range rows {
		got = append(got, r.Action+" "+*r.IP)
	}
	want := []string{"file.purge 192.0.2.0/24", "settings.update 192.0.2.0/24", "logs.anonymize 192.0.2.0/24"}
	if !slices.Equal(got, want) {
		t.Errorf("audit rows = %v", got)
	}
	d := f.lastDetailsOf(t)
	if matched := d["matched"].(map[string]any); d["operation"] != "apply_ip_mode" || d["ip_mode"] != "truncated" ||
		matched["access_logs"] != 1.0 || matched["sessions"] != 1.0 {
		t.Errorf("logs.anonymize = %v", d)
	}

	if _, err := f.settings.Update(ctx, admin, members(settings.LogsIPMode, `"none"`), true, ""); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM access_logs WHERE ip IS NOT NULL OR user_agent IS NOT NULL)
	                              + (SELECT count(*) FROM audit_logs WHERE ip IS NOT NULL)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows with an IP = %d %v", left, err)
	}
}

func TestPreviewSettings(t *testing.T) {
	f := newRequestFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.ServerPublicURL, "https://files.example.org")
	s := NewSettings(f.users, f.files.keyring)
	s.now = f.clock.now
	owner := f.session(t, f.addCreator(t, "owner@example.test"))
	link := f.createLink(t, owner, FileRequestCreate{})
	f.send(t, visitor(link, "", ""), "a.txt", "aaa")
	_, _, err := f.files.CreatePublicUpload(ctx, visitor(link, "", ""), PublicUploadCreate{Name: set("b.txt"), Size: set(int64(3))})
	if err != nil {
		t.Fatal(err)
	}
	f.clock.t = f.clock.t.Add(48 * time.Hour)
	admin := f.session(t, f.admin)
	before, err := s.Get(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	f.clearAudit(t)

	in := members(settings.RequestsRequirePassword, `true`, settings.RequestsReceivedRetentionDays, `1`, settings.ServerPort, `8443`)
	got, err := s.Preview(ctx, admin, in, false, ETag(before.Revision))
	want := SettingsImpact{ReceivedFilesToDelete: 1, UploadsToAbort: 1, RequestsStopped: 1, RestartRequired: []string{settings.ServerPort}}
	if err != nil || !reflect.DeepEqual(got.Impacts, want) {
		t.Errorf("Preview = %+v %v, want %+v", got.Impacts, err, want)
	}
	after, err := s.Get(ctx, admin)
	if err != nil || after.Revision != before.Revision || len(f.actions(t)) != 0 {
		t.Errorf("Preview saved: revision %d, actions %v", after.Revision, f.actions(t))
	}
	none, err := s.Preview(ctx, admin, members(settings.SiteName, `"X"`), false, "")
	if err != nil || !reflect.DeepEqual(none.Impacts, SettingsImpact{RestartRequired: []string{}}) {
		t.Errorf("Preview without impacts = %+v %v", none.Impacts, err)
	}

	if _, err := s.Update(ctx, admin, members(settings.RequestsRequirePassword, `true`), false, ""); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := f.db.QueryRow(`SELECT status || ':' || coalesce(error_code, '') FROM upload_sessions
	                         WHERE file_request_id = ? AND status <> 'completed'`, link.ID).Scan(&status); err != nil ||
		status != "aborted:"+CodeUploadRevoked {
		t.Errorf("open upload = %q %v", status, err)
	}
}

func TestSiteLogo(t *testing.T) {
	f := newSettingsFixture(t)
	ctx := context.Background()
	admin := f.session(t, f.admin)
	if _, ok, err := LogoName(ctx, f.db); ok || err != nil {
		t.Fatalf("LogoName without a logo = %v %v", ok, err)
	}
	if u, err := LogoURL(ctx, f.db, ""); u != nil || err != nil {
		t.Errorf("LogoURL without a logo = %v %v", u, err)
	}
	f.clearAudit(t)

	data := testPNG(t, 3, 2)
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	if err := f.settings.PutLogo(ctx, admin, modules.LogoPNG, data); err != nil {
		t.Fatalf("PutLogo = %v", err)
	}
	name, ok, err := LogoName(ctx, f.db)
	if err != nil || !ok || name != "logo-"+hexSum[:16]+".png" {
		t.Fatalf("LogoName = %q %v %v", name, ok, err)
	}
	if u, err := LogoURL(ctx, f.db, "/files"); err != nil || u == nil || *u != "/files/branding/"+name {
		t.Errorf("LogoURL = %v %v", u, err)
	}
	l, err := LogoByName(ctx, f.db, name)
	if err != nil || !bytes.Equal(l.Data, data) || l.Width != 3 || l.Height != 2 || l.ContentType != modules.LogoPNG ||
		l.UpdatedByUserID == nil || *l.UpdatedByUserID != f.admin.ID {
		t.Errorf("LogoByName = %+v %v", l, err)
	}
	for _, other := range []string{"logo-0000000000000000.png", strings.TrimSuffix(name, ".png") + ".webp", "logo.png"} {
		if _, err := LogoByName(ctx, f.db, other); err != ErrNotFound {
			t.Errorf("LogoByName(%s) = %v", other, err)
		}
	}
	d := f.lastDetailsOf(t)
	if !reflect.DeepEqual(d, map[string]any{"changed": []any{"logo"}, "logo_sha256": hexSum}) {
		t.Errorf("details = %v", d)
	}

	if err := f.settings.PutLogo(ctx, admin, modules.LogoPNG, data); err != nil || len(f.actions(t)) != 1 {
		t.Errorf("the same logo = %v, actions %v", err, f.actions(t))
	}
	if err := f.settings.PutLogo(ctx, admin, modules.LogoWebP, data); !reflect.DeepEqual(fieldRules(err), []string{"logo:invalid_format"}) {
		t.Errorf("PNG as WebP = %v", err)
	}
	if err := f.settings.PutLogo(ctx, admin, modules.LogoPNG, make([]byte, modules.MaxLogoBytes+1)); errCode(err) != CodePayloadTooLarge {
		t.Errorf("too large = %v", err)
	}
	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if err := f.settings.PutLogo(ctx, user, modules.LogoPNG, data); errCode(err) != CodeForbidden {
		t.Errorf("PutLogo by a user = %v", err)
	}
	if err := f.settings.DeleteLogo(ctx, user); errCode(err) != CodeForbidden {
		t.Errorf("DeleteLogo by a user = %v", err)
	}

	if err := f.settings.DeleteLogo(ctx, admin); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := LogoName(ctx, f.db); ok {
		t.Error("the logo is still set")
	}
	if _, err := LogoByName(ctx, f.db, name); err != ErrNotFound {
		t.Errorf("LogoByName after the deletion = %v", err)
	}
	if d := f.lastDetailsOf(t); !reflect.DeepEqual(d, map[string]any{"changed": []any{"logo"}, "logo_sha256": nil}) {
		t.Errorf("details = %v", d)
	}
	if err := f.settings.DeleteLogo(ctx, admin); err != nil || len(f.actions(t)) != 2 {
		t.Errorf("deleting no logo = %v, actions %v", err, f.actions(t))
	}
}
