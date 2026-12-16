package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// Messages of the settings commands.
const (
	secretArgumentMessage = "secret settings must be given with --secret-file or on a terminal"
	noSettingsMessage     = "give at least one KEY=VALUE, a secret KEY or --secret-file KEY=PATH"
	applyToExistingOnly   = "--apply-to-existing applies only to a change of " + settings.LogsIPMode
	localTestMailMessage  = "the local mode needs --to: it has no address of its own"
)

// SettingsCmd groups the commands on the server settings and the logo of
// the site (administrators only).
type SettingsCmd struct {
	List     SettingsListCmd     `cmd:"" help:"List the settings and their values (a secret setting shows only whether it is set)"`
	Get      SettingsGetCmd      `cmd:"" help:"Show the value of one setting"`
	Set      SettingsSetCmd      `cmd:"" help:"Change settings: every change is checked together and saved at once"`
	Reset    SettingsResetCmd    `cmd:"" help:"Set settings back to their defaults"`
	Schema   SettingsSchemaCmd   `cmd:"" help:"Show the type, default, range and requirement of every setting"`
	TestMail SettingsTestMailCmd `cmd:"" name:"test-mail" help:"Send a test mail with the saved SMTP settings"`
	Logo     SettingsLogoCmd     `cmd:"" help:"Set or remove the logo of the site"`
}

// settingKeys returns the keys of values: those of the settings table in
// its order, then the others by name.
func settingKeys(values services.SettingValues) []string {
	var keys, others []string
	for _, d := range settings.All() {
		if _, ok := values[d.Key]; ok {
			keys = append(keys, d.Key)
		}
	}
	for k := range values {
		if _, known := settings.Lookup(k); !known {
			others = append(others, k)
		}
	}
	slices.Sort(others)
	return append(keys, others...)
}

// settingText renders the value v of the setting key in the text form that
// "settings set" takes: a string as it is, a cidr_list joined by commas, a
// secret as "set" or "not set", and any other value as compact JSON.
func settingText(key string, v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	val := jsontext.Value(raw)
	d, known := settings.Lookup(key)
	switch {
	case val.Kind() == '"':
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
	case known && d.Secret():
		var st services.SecretState
		if json.Unmarshal(raw, &st) == nil {
			if st.Set {
				return "set"
			}
			return "not set"
		}
	case known && d.Kind == settings.KindCIDRList:
		var list []string
		if json.Unmarshal(raw, &list) == nil {
			return strings.Join(list, ",")
		}
	}
	if err := val.Compact(); err != nil {
		return string(raw)
	}
	return string(val)
}

// orderedValues are setting values written as one JSON object in the order
// of keys.
type orderedValues struct {
	keys   []string
	values services.SettingValues
}

// MarshalJSONTo writes the values in the order of keys.
func (o orderedValues) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, k := range o.keys {
		if err := enc.WriteToken(jsontext.String(k)); err != nil {
			return err
		}
		if err := json.MarshalEncode(enc, o.values[k]); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

// settingsJSON is the --json output of the settings: the revision and the
// values.
type settingsJSON struct {
	Revision int64         `json:"revision"`
	Values   orderedValues `json:"values"`
}

// printSettingsJSON prints the settings keys of v with --json; the settings
// hold no date-times, so no time zone is needed.
func printSettingsJSON(env *Env, v services.SettingsValues, keys []string) error {
	return env.JSONAt(settingsJSON{Revision: v.Revision, Values: orderedValues{keys: keys, values: v.Values}}, time.UTC)
}

// SettingsListCmd lists the settings.
type SettingsListCmd struct {
	Category *string `placeholder:"C" help:"Only the settings of one section of the settings screen"`
}

// sectionsText names the sections that --category takes.
func sectionsText() string {
	names := make([]string, len(settings.Sections))
	for i, s := range settings.Sections {
		names[i] = string(s)
	}
	return "Sections of --category: " + strings.Join(names, ", ") + ". The storage section has no keys; see storage status."
}

// Help lists the sections of --category.
func (*SettingsListCmd) Help() string {
	return sectionsText()
}

// Run prints the table of the settings and their values (KEY, VALUE); -q
// prints the keys and --json the revision and the values.
func (c *SettingsListCmd) Run(env *Env) error {
	var section settings.Section
	if c.Category != nil {
		section = settings.Section(*c.Category)
		if !slices.Contains(settings.Sections, section) {
			return argumentErrorf("invalid --category %q: %s", *c.Category, sectionsText())
		}
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	v, err := b.GetSettings(context.Background())
	if err != nil {
		return err
	}
	keys := slices.DeleteFunc(settingKeys(v.Values), func(k string) bool {
		d, known := settings.Lookup(k)
		return section != "" && (!known || d.Section != section)
	})
	rows := [][]string{{"KEY", "VALUE"}}
	for _, k := range keys {
		rows = append(rows, []string{k, displayValue(settingText(k, v.Values[k]))})
		env.Quiet(k)
	}
	if len(keys) == 0 {
		env.Text("No settings in this section.")
	} else {
		env.Table(rows)
	}
	return printSettingsJSON(env, v, keys)
}

// SettingsGetCmd shows one setting.
type SettingsGetCmd struct {
	Key string `arg:"" placeholder:"KEY" help:"Key of the setting, such as site.name"`
}

// Run prints the value in the text form of settings set ("(none)" for an
// empty value; -q prints it as it is) and with --json {key, value}.
func (c *SettingsGetCmd) Run(env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	v, err := b.GetSettings(context.Background())
	if err != nil {
		return err
	}
	value, ok := v.Values[c.Key]
	if !ok {
		return unknownSetting(c.Key)
	}
	text := settingText(c.Key, value)
	env.Text("%s", displayValue(text))
	env.Quiet(text)
	return env.JSONAt(map[string]any{"key": c.Key, "value": value}, time.UTC)
}

// unknownSetting is the error of a key that names no setting that
// administrators can change: not_found with ExitArgument.
func unknownSetting(key string) error {
	return &modules.ExitError{Code: modules.ExitArgument, ErrorCode: services.CodeNotFound,
		Message: fmt.Sprintf("unknown setting %q: settings list shows the keys", key)}
}

// SettingsSetCmd changes settings.
type SettingsSetCmd struct {
	Values          []string    `arg:"" optional:"" sep:"none" placeholder:"KEY=VALUE|KEY" help:"A setting and its new value; a secret setting is given as KEY alone and typed on the terminal"`
	SecretFile      []string    `name:"secret-file" sep:"none" placeholder:"KEY=PATH" help:"Read the value of a secret setting from the first line of PATH (- for the standard input); repeatable"`
	DryRun          bool        `name:"dry-run" help:"Show what saving would do at once (received files deleted, uploads aborted, links stopped, restarts needed) and save nothing"`
	ApplyToExisting bool        `name:"apply-to-existing" help:"With logs.ip_mode: also apply the new mode to the IP addresses already stored"`
	Yes             bool        `short:"y" help:"Do not ask for confirmation of a change of server.public_url"`
	Reauth          ReauthFlags `embed:""`
}

func (c *SettingsSetCmd) stdinArgs() []*string {
	out := []*string{c.Reauth.ReauthPasswordFile}
	for _, kv := range c.SecretFile {
		if _, path, ok := strings.Cut(kv, "="); ok {
			out = append(out, &path)
		}
	}
	return out
}

// mailDefaultNotes explain the empty or zero defaults of the mail settings.
var mailDefaultNotes = map[string]string{
	settings.SMTPHost:         "empty: no mail is sent",
	settings.SMTPPort:         "0: 25, 587 or 465 by smtp.security",
	settings.SMTPFromName:     "empty: site.name",
	settings.SMTPEnvelopeFrom: "empty: smtp.from_address",
	settings.SMTPHeloName:     "empty: host of server.public_url",
}

// requirementText renders the required condition of a setting: required,
// optional, or "required when <key>=<value>".
func requirementText(r settings.Requirement) string {
	switch {
	case r.Always:
		return "required"
	case r.WhenKey != "":
		return "required when " + r.String()
	}
	return "optional"
}

// Help lists the mail settings with their requirement and default, from
// the definitions of the settings.
func (*SettingsSetCmd) Help() string {
	rows := [][]string{{"KEY", "REQUIRED", "DEFAULT"}}
	defaults := settings.Defaults()
	for _, d := range settings.All() {
		if d.Section != settings.SectionMail || d.Access != settings.AccessAdmin {
			continue
		}
		def := displayValue(settingText(d.Key, settingDefault(defaults, d)))
		if note, ok := mailDefaultNotes[d.Key]; ok {
			def += " (" + note + ")"
		}
		rows = append(rows, []string{d.Key, requirementText(d.Required), def})
	}
	var b strings.Builder
	b.WriteString("Every change given is checked together and saved at once. A secret setting (such as " +
		settings.SMTPPassword + ") is never given as KEY=VALUE: give it with --secret-file KEY=PATH, or as KEY alone " +
		"to type it on a terminal. \"settings schema\" shows every setting.\n\nMail (SMTP) settings:\n\n")
	writeAligned(&b, rows, "    ")
	return b.String()
}

// settingDefault returns the default of d in the API form, as GET /settings
// returns it.
func settingDefault(defaults *settings.Snapshot, d settings.Definition) any {
	switch d.Kind {
	case settings.KindSecret:
		return services.SecretState{Set: false}
	case settings.KindBool:
		return defaults.Bool(d.Key)
	case settings.KindInt, settings.KindBytes:
		return defaults.Int(d.Key)
	}
	return defaults.String(d.Key)
}

// writeAligned writes rows to w as columns aligned like Env.Table, each
// line after indent.
func writeAligned(w io.Writer, rows [][]string, indent string) {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], displayWidth(cell))
		}
	}
	for _, row := range rows {
		line := indent
		for i, cell := range row {
			if i == len(row)-1 {
				line += cell
				break
			}
			line += cell + strings.Repeat(" ", widths[i]-displayWidth(cell)+2)
		}
		fmt.Fprintln(w, line)
	}
}

// settingInput is one setting of settings set: its key, and its value
// once read (secret is set for a value from --secret-file or the terminal).
type settingInput struct {
	key, value string
	secret     bool
	// file is the --secret-file path of a secret, "" for the terminal.
	file string
}

// inputs checks the arguments and returns the settings in the order given,
// reading nothing yet: KEY=VALUE for a setting that is not secret, KEY
// alone or --secret-file KEY=PATH for a secret one. A secret given as
// KEY=VALUE stops everything with secretArgumentMessage.
func (c *SettingsSetCmd) inputs() ([]settingInput, error) {
	var out []settingInput
	seen := map[string]bool{}
	add := func(in settingInput) error {
		if seen[in.key] {
			return argumentErrorf("%s is given more than once", in.key)
		}
		seen[in.key] = true
		out = append(out, in)
		return nil
	}
	secret := func(key string) bool {
		d, known := settings.Lookup(key)
		return known && d.Secret()
	}
	for _, arg := range c.Values {
		if key, value, ok := strings.Cut(arg, "="); ok && secret(key) {
			return nil, argumentErrorf("%s", secretArgumentMessage)
		} else if ok {
			if key == "" {
				return nil, argumentErrorf("invalid argument %q: expected KEY=VALUE", arg)
			}
			if err := add(settingInput{key: key, value: value}); err != nil {
				return nil, err
			}
			continue
		}
		if !secret(arg) {
			return nil, argumentErrorf("%s needs a value: give %s=VALUE", arg, arg)
		}
		if err := add(settingInput{key: arg, secret: true}); err != nil {
			return nil, err
		}
	}
	for _, kv := range c.SecretFile {
		key, path, ok := strings.Cut(kv, "=")
		switch {
		case !ok || key == "" || path == "":
			return nil, argumentErrorf("invalid --secret-file %q: expected KEY=PATH", kv)
		case !secret(key):
			return nil, argumentErrorf("--secret-file takes only secret settings; give %s as KEY=VALUE", key)
		}
		if err := add(settingInput{key: key, secret: true, file: path}); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, argumentErrorf("%s", noSettingsMessage)
	}
	if c.ApplyToExisting && !seen[settings.LogsIPMode] {
		return nil, argumentErrorf("%s", applyToExistingOnly)
	}
	return out, nil
}

// readSecrets reads the values of the secret settings of inputs: from the
// first line of their --secret-file (only the line ending is removed), or
// twice on the terminal without echo.
func readSecrets(env *Env, inputs []settingInput) error {
	for i := range inputs {
		in := &inputs[i]
		switch {
		case !in.secret:
		case in.file != "":
			v, err := readPasswordFile(env, in.file)
			if err != nil {
				return err
			}
			in.value = v
		case env.Interactive():
			v, err := env.askNewPassword("Value of " + in.key)
			if err != nil {
				return err
			}
			in.value = v
		default:
			return argumentErrorf("%s is secret: give it with --secret-file %s=PATH or run on a terminal", in.key, in.key)
		}
	}
	return nil
}

// Run checks the arguments, reads the secret values and, with --dry-run,
// prints what saving would do; otherwise it saves every change at once
// (saveSettings).
func (c *SettingsSetCmd) Run(env *Env) error {
	inputs, err := c.inputs()
	if err != nil {
		return err
	}
	if err := readSecrets(env, inputs); err != nil {
		return err
	}
	var patch services.SettingsPatch
	after := map[string]string{}
	for _, in := range inputs {
		patch.Values = append(patch.Values, services.SettingText(in.key, in.value))
		if !in.secret {
			after[in.key] = in.value
		}
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	if c.DryRun {
		return previewSettings(env, b, patch, c.ApplyToExisting)
	}
	return saveSettings(env, b, settingsChange{patch: patch, after: after, applyIPMode: c.ApplyToExisting, yes: c.Yes})
}

// previewSettings prints what saving patch would do at once.
func previewSettings(env *Env, b Backend, patch services.SettingsPatch, applyIPMode bool) error {
	out, err := b.PreviewSettings(context.Background(), patch, applyIPMode)
	if err != nil {
		return err
	}
	im := out.Impacts
	env.Text("Saving would:")
	env.Pairs([][2]string{
		{"Delete received files at once", strconv.FormatInt(im.ReceivedFilesToDelete, 10)},
		{"Abort uploads", strconv.FormatInt(im.UploadsToAbort, 10)},
		{"Stop links from accepting uploads", strconv.FormatInt(im.RequestsStopped, 10)},
		{"Need a restart for", joinOrDash(im.RestartRequired)},
	})
	env.Text("Nothing was saved (--dry-run).")
	env.Quiet("received_files_to_delete=" + strconv.FormatInt(im.ReceivedFilesToDelete, 10))
	env.Quiet("uploads_to_abort=" + strconv.FormatInt(im.UploadsToAbort, 10))
	env.Quiet("requests_stopped=" + strconv.FormatInt(im.RequestsStopped, 10))
	env.Quiet("restart_required=" + strings.Join(im.RestartRequired, ","))
	return env.JSON(out)
}

// settingsChange is a change of the settings to save: the patch, the new
// values in text form of the settings that are not secret (for the
// confirmation of server.public_url), --apply-to-existing and -y.
type settingsChange struct {
	patch       services.SettingsPatch
	after       map[string]string
	applyIPMode bool
	yes         bool
}

// saveSettings saves ch against the settings read first (an auxiliary
// request in the remote mode), with their revision in If-Match so that a
// change saved by someone else in between fails. A change of
// server.public_url is warned about and confirmed first (-y, or a question
// on the terminal). It prints the changed settings ("No changes; nothing
// was saved." when nothing changed) and the ones that need a restart; -q
// prints KEY=VALUE of each setting given and --json the saved settings.
func saveSettings(env *Env, b Backend, ch settingsChange) error {
	ctx := context.Background()
	before, err := b.GetSettings(client.Auxiliary(ctx))
	if err != nil {
		return err
	}
	if next, ok := ch.after[settings.ServerPublicURL]; ok {
		if err := confirmURLChange(env, ch.yes, settingText(settings.ServerPublicURL, before.Values[settings.ServerPublicURL]), next); err != nil {
			return err
		}
	}
	out, err := b.UpdateSettings(ctx, ch.patch, ch.applyIPMode, services.ETag(before.Revision))
	if err != nil {
		return err
	}
	keys := make([]string, len(ch.patch.Values))
	for i, in := range ch.patch.Values {
		keys[i] = in.Key
		env.Quiet(in.Key + "=" + settingText(in.Key, out.Values[in.Key]))
	}
	if out.Revision == before.Revision {
		env.Text("No changes; nothing was saved.")
		return printSettingsJSON(env, out, settingKeys(out.Values))
	}
	env.Text("Saved the settings.")
	env.Text("Changes:")
	var restart []string
	for _, k := range keys {
		old, next := settingText(k, before.Values[k]), settingText(k, out.Values[k])
		d, known := settings.Lookup(k)
		switch {
		case known && d.Secret():
			env.Text("  %s: (changed)", k)
		case old != next:
			env.Text("  %s: %s -> %s", k, displayValue(old), displayValue(next))
		default:
			continue
		}
		if known && d.Apply == settings.ApplyRestart {
			restart = append(restart, k)
		}
	}
	if len(restart) > 0 {
		env.Text("Restart required for: %s (stop the server and start it again)", strings.Join(restart, ", "))
	}
	return printSettingsJSON(env, out, settingKeys(out.Values))
}

// confirmURLChange warns about a change of server.public_url from before
// to next (both compared in their saved form; a value that does not
// normalize is left to the server to reject) and asks for confirmation
// unless yes. Without a terminal the change needs -y.
func confirmURLChange(env *Env, yes bool, before, next string) error {
	norm, err := settings.NormalizeValue(settings.ServerPublicURL, next)
	if err != nil || before == "" || norm == before {
		return nil
	}
	warnPublicURLChange(before, norm)
	return env.confirm(yes, "Save the new public URL?")
}

// SettingsResetCmd sets settings back to their defaults.
type SettingsResetCmd struct {
	Keys   []string    `arg:"" placeholder:"KEY" help:"Settings to set back to their defaults"`
	Yes    bool        `short:"y" help:"Do not ask for confirmation of a change of server.public_url"`
	Reauth ReauthFlags `embed:""`
}

func (c *SettingsResetCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run saves the defaults of the keys at once, like settings set.
func (c *SettingsResetCmd) Run(env *Env) error {
	var patch services.SettingsPatch
	after := map[string]string{}
	for i, k := range c.Keys {
		if slices.Contains(c.Keys[:i], k) {
			return argumentErrorf("%s is given more than once", k)
		}
		patch.Values = append(patch.Values, services.SettingReset(k))
		if d, known := settings.Lookup(k); known && !d.Secret() {
			after[k] = d.Default
		}
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	return saveSettings(env, b, settingsChange{patch: patch, after: after, yes: c.Yes})
}

// SettingsSchemaCmd shows the definitions of the settings.
type SettingsSchemaCmd struct{}

// Run prints the table of the definitions (KEY, TYPE, DEFAULT, RANGE,
// REQUIRED, RESTART); -q prints the keys and --json the schema.
func (c *SettingsSchemaCmd) Run(env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	s, err := b.SettingsSchema(context.Background())
	if err != nil {
		return err
	}
	rows := [][]string{{"KEY", "TYPE", "DEFAULT", "RANGE", "REQUIRED", "RESTART"}}
	for _, d := range s.Items {
		required := "optional"
		switch {
		case d.Required:
			required = "required"
		case d.RequiredWhen != "":
			required = "required when " + d.RequiredWhen
		}
		restart := "no"
		if d.RestartRequired {
			restart = "yes"
		}
		rows = append(rows, []string{d.Key, d.Type, displayValue(settingText(d.Key, d.Default)), rangeText(d), required, restart})
		env.Quiet(d.Key)
	}
	env.Table(rows)
	return env.JSONAt(s, time.UTC)
}

// rangeText renders the range of the setting d: min-max for a number (a
// bytes value with its unit when exact, and its step), the length of a
// string in characters and of a secret in bytes, the choices of an enum,
// or "-".
func rangeText(d services.SettingDefinition) string {
	num := func(p *int64) string {
		if d.Type == string(settings.KindBytes) {
			return bytesText(*p)
		}
		return strconv.FormatInt(*p, 10)
	}
	unit := "characters"
	if d.Secret {
		unit = "bytes"
	}
	switch {
	case len(d.Enum) > 0:
		return strings.Join(d.Enum, "|")
	case d.Minimum != nil && d.Maximum != nil:
		s := num(d.Minimum) + "-" + num(d.Maximum)
		if d.Step != nil {
			s += ", multiple of " + num(d.Step)
		}
		return s
	case d.MaxLength != nil:
		minLength := int64(0)
		if d.MinLength != nil {
			minLength = *d.MinLength
		}
		return strconv.FormatInt(minLength, 10) + "-" + strconv.FormatInt(*d.MaxLength, 10) + " " + unit
	}
	return "-"
}

// bytesText renders n bytes with the largest of KiB, MiB, GiB and TiB that
// divides it, the form settings set takes.
func bytesText(n int64) string {
	for _, u := range []struct {
		name string
		size uint64
	}{{"TiB", settings.TiB}, {"GiB", settings.GiB}, {"MiB", settings.MiB}, {"KiB", settings.KiB}} {
		if n > 0 && uint64(n)%u.size == 0 {
			return strconv.FormatUint(uint64(n)/u.size, 10) + u.name
		}
	}
	return strconv.FormatInt(n, 10)
}

// SettingsTestMailCmd sends a test mail.
type SettingsTestMailCmd struct {
	To     *string     `placeholder:"ADDRESS" help:"Recipient (default in the remote mode: your own address; required in the local mode)"`
	Reauth ReauthFlags `embed:""`
}

func (c *SettingsTestMailCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run sends the test mail with the saved SMTP settings and prints the
// result: that the SMTP server accepted it, or the step that failed with
// the reply code and the message of the server, which ends with ExitExec.
// -q prints ok or failed and --json the result.
func (c *SettingsTestMailCmd) Run(env *Env) error {
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	to := ""
	switch {
	case c.To != nil:
		to = *c.To
	case b.Mode() == ModeLocal:
		return argumentErrorf("%s", localTestMailMessage)
	}
	res, err := b.SendTestMail(context.Background(), to)
	if err != nil {
		return err
	}
	if res.OK {
		recipient := to
		if recipient == "" {
			recipient = "your address"
		}
		env.Text("The SMTP server accepted the test mail to %s.", recipient)
		env.Quiet("ok")
		return env.JSON(res)
	}
	step, code, message := "-", "-", "-"
	if res.FailedStep != nil {
		step = *res.FailedStep
	}
	if res.SMTPCode != nil {
		code = strconv.FormatInt(*res.SMTPCode, 10)
	}
	if res.Message != nil && *res.Message != "" {
		message = *res.Message
	}
	env.Text("The test mail was not sent.")
	env.Pairs([][2]string{{"Failed step", step}, {"SMTP reply code", code}, {"Message", message}})
	env.Quiet("failed")
	if err := env.JSON(res); err != nil {
		return err
	}
	return modules.NewExitErrorf(modules.ExitExec, "the test mail failed at the step %s", step)
}

// SettingsLogoCmd groups the commands on the logo of the site.
type SettingsLogoCmd struct {
	Set    SettingsLogoSetCmd    `cmd:"" help:"Set the logo of the site from a PNG or WebP file of up to 512 KiB"`
	Delete SettingsLogoDeleteCmd `cmd:"" help:"Remove the logo of the site; the site name is shown in its place"`
}

// SettingsLogoSetCmd sets the logo.
type SettingsLogoSetCmd struct {
	File   string      `arg:"" placeholder:"FILE" help:"PNG (.png) or WebP (.webp) file of up to 512 KiB"`
	Reauth ReauthFlags `embed:""`
}

func (c *SettingsLogoSetCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// readLogo reads the logo file at path and checks it as the server does:
// a .png or .webp name, at most modules.MaxLogoBytes and an image of its
// type (modules.InspectLogo). A file that cannot be read is ExitFileIO and
// any other failure ExitArgument.
func readLogo(path string) ([]byte, modules.LogoImage, error) {
	ct, ok := modules.LogoTypeByExtension(path)
	if !ok {
		return nil, modules.LogoImage{}, argumentErrorf("the logo must be a .png or .webp file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, modules.LogoImage{}, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, modules.MaxLogoBytes+1))
	if err != nil {
		return nil, modules.LogoImage{}, modules.NewExitErrorf(modules.ExitFileIO, "cannot read %s: %v", path, err)
	}
	if len(data) > modules.MaxLogoBytes {
		return nil, modules.LogoImage{}, argumentErrorf("the logo is larger than 512 KiB: %s", path)
	}
	img, err := modules.InspectLogo(data, ct)
	if errors.Is(err, modules.ErrLogoFormat) {
		return nil, modules.LogoImage{}, argumentErrorf("%v: %s", err, path)
	}
	return data, img, err
}

// Run checks the file and stores it as the logo; -q prints set and --json
// the media type, the size in pixels and the bytes.
func (c *SettingsLogoSetCmd) Run(env *Env) error {
	data, img, err := readLogo(c.File)
	if err != nil {
		return err
	}
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	if err := b.PutLogo(context.Background(), img.ContentType, data); err != nil {
		return err
	}
	env.Text("Set the logo of the site (%s, %dx%d pixels, %s).", img.ContentType, img.Width, img.Height, formatBytes(uint64(len(data))))
	env.Quiet("set")
	return env.JSON(map[string]any{"content_type": img.ContentType, "width": img.Width, "height": img.Height, "bytes": len(data)})
}

// SettingsLogoDeleteCmd removes the logo.
type SettingsLogoDeleteCmd struct {
	Reauth ReauthFlags `embed:""`
}

func (c *SettingsLogoDeleteCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run removes the logo; -q prints deleted and --json {"deleted": true}.
func (c *SettingsLogoDeleteCmd) Run(env *Env) error {
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	if err := b.DeleteLogo(context.Background()); err != nil {
		return err
	}
	env.Text("Removed the logo of the site; the site name is shown in its place.")
	env.Quiet("deleted")
	return env.JSON(map[string]bool{"deleted": true})
}
