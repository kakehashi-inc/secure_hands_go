package cli

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

func TestSettingsSetInputs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cmd     SettingsSetCmd
		want    []settingInput
		wantErr string
	}{
		{"values in order", SettingsSetCmd{Values: []string{"site.name=Files, Inc.", "smtp.host="}},
			[]settingInput{{key: "site.name", value: "Files, Inc."}, {key: "smtp.host"}}, ""},
		{"a setting that is not secret in --secret-file",
			SettingsSetCmd{Values: []string{settings.SMTPPassword}, SecretFile: []string{"storage.none=x"}}, nil,
			"--secret-file takes only secret settings; give storage.none as KEY=VALUE"},
		{"secret from a file", SettingsSetCmd{SecretFile: []string{settings.SMTPPassword + "=/run/pw=1"}},
			[]settingInput{{key: settings.SMTPPassword, secret: true, file: "/run/pw=1"}}, ""},
		{"secret as an argument", SettingsSetCmd{Values: []string{"site.name=x", settings.SMTPPassword + "=hunter2"}}, nil, secretArgumentMessage},
		{"key without a value", SettingsSetCmd{Values: []string{"site.name"}}, nil, "site.name needs a value: give site.name=VALUE"},
		{"empty key", SettingsSetCmd{Values: []string{"=x"}}, nil, `invalid argument "=x": expected KEY=VALUE`},
		{"twice", SettingsSetCmd{Values: []string{settings.SMTPPassword}, SecretFile: []string{settings.SMTPPassword + "=f"}}, nil,
			settings.SMTPPassword + " is given more than once"},
		{"bad secret file", SettingsSetCmd{SecretFile: []string{settings.SMTPPassword}}, nil, `invalid --secret-file "smtp.password": expected KEY=PATH`},
		{"nothing", SettingsSetCmd{}, nil, noSettingsMessage},
		{"apply to existing without the mode", SettingsSetCmd{Values: []string{"site.name=x"}, ApplyToExisting: true}, nil, applyToExistingOnly},
		{"apply to existing", SettingsSetCmd{Values: []string{settings.LogsIPMode + "=none"}, ApplyToExisting: true},
			[]settingInput{{key: settings.LogsIPMode, value: "none"}}, ""},
	} {
		got, err := tc.cmd.inputs()
		if tc.wantErr != "" {
			if modules.ExitCodeOf(err) != modules.ExitArgument || err.Error() != tc.wantErr {
				t.Errorf("%s: err = %v, want %q", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil || len(got) != len(tc.want) {
			t.Errorf("%s: %+v, %v", tc.name, got, err)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: input %d = %+v, want %+v", tc.name, i, got[i], tc.want[i])
			}
		}
	}
}

func TestReadSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(path, []byte(" pass word \r\nnext\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, _, _ := newEnv(modules.OutputText)
	env.Terminal = false
	inputs := []settingInput{{key: "site.name", value: "x"}, {key: settings.SMTPPassword, secret: true, file: path}}
	if err := readSecrets(env, inputs); err != nil || inputs[1].value != " pass word " || inputs[0].value != "x" {
		t.Errorf("readSecrets = %+v, %v", inputs, err)
	}
	inputs = []settingInput{{key: settings.SMTPPassword, secret: true}}
	if err := readSecrets(env, inputs); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("a secret without a file or a terminal = %v", err)
	}
	asked := 0
	env.Terminal = true
	env.ReadSecret = func(string) (string, error) { asked++; return "typed secret", nil }
	inputs = []settingInput{{key: settings.SMTPPassword, secret: true}}
	if err := readSecrets(env, inputs); err != nil || inputs[0].value != "typed secret" || asked != 2 {
		t.Errorf("a secret on the terminal = %+v, %v, asked %d times", inputs, err, asked)
	}
}

func TestSettingText(t *testing.T) {
	for _, tc := range []struct {
		key  string
		v    any
		want string
	}{
		{"site.name", "Files", "Files"},
		{"site.name", jsontext.Value(`"Files"`), "Files"},
		{settings.SMTPPassword, services.SecretState{Set: true}, "set"},
		{settings.SMTPPassword, jsontext.Value(`{"set": false}`), "not set"},
		{settings.ServerTrustedProxies, []string{"10.0.0.0/8", "192.0.2.1/32"}, "10.0.0.0/8,192.0.2.1/32"},
		{settings.SMTPPort, jsontext.Value(` 587 `), "587"},
		{settings.CompatEnabled, true, "true"},
		{"unknown.key", jsontext.Value(`{ "a": [1, 2] }`), `{"a":[1,2]}`},
	} {
		if got := settingText(tc.key, tc.v); got != tc.want {
			t.Errorf("settingText(%s, %v) = %q, want %q", tc.key, tc.v, got, tc.want)
		}
	}
}

func TestSettingKeys(t *testing.T) {
	got := settingKeys(services.SettingValues{"zz.other": 1, settings.SMTPHost: "", "site.name": "", "aa.other": 2})
	if strings.Join(got, " ") != "site.name smtp.host aa.other zz.other" {
		t.Errorf("settingKeys = %v", got)
	}
}

func TestRangeText(t *testing.T) {
	p := func(n int64) *int64 { return &n }
	for _, tc := range []struct {
		d    services.SettingDefinition
		want string
	}{
		{services.SettingDefinition{Type: "int", Minimum: p(1), Maximum: p(65535)}, "1-65535"},
		{services.SettingDefinition{Type: string(settings.KindBytes), Minimum: p(1 << 20), Maximum: p(1 << 40), Step: p(1 << 20)},
			"1MiB-1TiB, multiple of 1MiB"},
		{services.SettingDefinition{Type: string(settings.KindBytes), Minimum: p(0), Maximum: p(1500)}, "0-1500"},
		{services.SettingDefinition{Type: "string", MaxLength: p(100)}, "0-100 characters"},
		{services.SettingDefinition{Type: "secret", Secret: true, MinLength: p(1), MaxLength: p(256)}, "1-256 bytes"},
		{services.SettingDefinition{Type: "enum", Enum: []string{"none", "starttls", "tls"}}, "none|starttls|tls"},
		{services.SettingDefinition{Type: "bool"}, "-"},
	} {
		if got := rangeText(tc.d); got != tc.want {
			t.Errorf("rangeText(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestSettingsSetHelp(t *testing.T) {
	help := (&SettingsSetCmd{}).Help()
	for _, want := range []string{
		"--secret-file KEY=PATH",
		settings.SMTPHost + "  ",
		"empty: no mail is sent",
		"required when " + settings.SMTPAuth + "=true",
		"optional",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("settings set help lacks %q:\n%s", want, help)
		}
	}
	if strings.Contains(help, settings.ServerPublicURL) && strings.Contains(help, "server.listen") {
		t.Errorf("settings set help lists settings outside the mail section:\n%s", help)
	}
}

func TestReadLogo(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, tc := range []struct {
		name string
		path string
		code int
	}{
		{"wrong extension", write("logo.gif", []byte("GIF89a")), modules.ExitArgument},
		{"not an image", write("logo.png", []byte("not a png")), modules.ExitArgument},
		{"too large", write("big.webp", make([]byte, modules.MaxLogoBytes+1)), modules.ExitArgument},
		{"missing", filepath.Join(dir, "none.png"), modules.ExitFileIO},
	} {
		if _, _, err := readLogo(tc.path); modules.ExitCodeOf(err) != tc.code {
			t.Errorf("%s: readLogo = %v, want exit code %d", tc.name, err, tc.code)
		}
	}
}
