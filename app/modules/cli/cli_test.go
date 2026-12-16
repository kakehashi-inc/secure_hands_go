package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"secure_hands/app/modules"

	"github.com/alecthomas/kong"
)

// newEnv returns an Env in mode writing to buffers.
func newEnv(mode modules.OutputMode) (*Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return NewEnv(mode, &out, &errb), &out, &errb
}

func TestVersion(t *testing.T) {
	modules.AppVersion = "1.2.3"
	for mode, want := range map[modules.OutputMode]string{
		modules.OutputText:  "1.2.3\n",
		modules.OutputQuiet: "1.2.3\n",
		modules.OutputJSON:  "{\n  \"version\": \"1.2.3\"\n}\n",
	} {
		env, out, errb := newEnv(mode)
		if err := (&VersionCmd{}).Run(env); err != nil {
			t.Fatal(err)
		}
		if out.String() != want || errb.Len() != 0 {
			t.Errorf("mode %v: stdout %q stderr %q, want stdout %q", mode, out, errb, want)
		}
	}
}

// parseLicenses parses args as the arguments of the licenses command.
func parseLicenses(t *testing.T, args ...string) (*LicensesCmd, error) {
	t.Helper()
	var c struct {
		Licenses LicensesCmd `cmd:""`
	}
	p, err := kong.New(&c, kong.Exit(func(int) { t.Fatal("kong exited") }))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Parse(append([]string{"licenses"}, args...))
	return &c.Licenses, err
}

func TestLicenses(t *testing.T) {
	t.Cleanup(func() { modules.LegalFS = nil })
	modules.LegalFS = nil
	env, _, _ := newEnv(modules.OutputText)
	if err := (&LicensesCmd{}).Run(env); modules.ExitCodeOf(err) != modules.ExitGeneral {
		t.Errorf("Run without texts = %v", err)
	}

	modules.LegalFS = fstest.MapFS{
		"LICENSE":                  {Data: []byte("license text\n")},
		"NOTICE":                   {Data: []byte("notice text")},
		"THIRD_PARTY_LICENSES.txt": {Data: []byte("third party\n")},
	}
	all, err := parseLicenses(t)
	if err != nil || all.File != "" {
		t.Fatalf("parse without --file = %+v, %v", all, err)
	}
	env, out, _ := newEnv(modules.OutputText)
	if err := all.Run(env); err != nil {
		t.Fatal(err)
	}
	if want := "license text\n\nnotice text\n\nthird party\n"; out.String() != want {
		t.Errorf("all texts = %q, want %q", out, want)
	}

	notice, err := parseLicenses(t, "--file", "notice")
	if err != nil {
		t.Fatal(err)
	}
	env, out, _ = newEnv(modules.OutputJSON)
	if err := notice.Run(env); err != nil {
		t.Fatal(err)
	}
	if want := "[\n  {\n    \"name\": \"NOTICE\",\n    \"content\": \"notice text\"\n  }\n]\n"; out.String() != want {
		t.Errorf("--file notice --json = %q, want %q", out, want)
	}

	if _, err := parseLicenses(t, "--file", "readme"); err == nil {
		t.Error("--file readme was accepted")
	}
}

func TestTable(t *testing.T) {
	env, out, _ := newEnv(modules.OutputText)
	env.Table([][]string{{"KEY", "VALUE"}, {"status", "running"}, {"pid", "42"}})
	want := "KEY     VALUE\nstatus  running\npid     42\n"
	if out.String() != want {
		t.Errorf("Table = %q, want %q", out, want)
	}
	env, out, _ = newEnv(modules.OutputText)
	env.Table([][]string{{"NAME", "STATUS"}, {"\u8acb\u6c42\u66f8.pdf", "-"}, {"cafe\u0301\u2026", "deleted"}})
	want = "NAME        STATUS\n\u8acb\u6c42\u66f8.pdf  -\ncafe\u0301\u2026       deleted\n"
	if out.String() != want {
		t.Errorf("Table of wide characters = %q, want %q", out, want)
	}
	for _, mode := range []modules.OutputMode{modules.OutputQuiet, modules.OutputJSON} {
		env, out, _ := newEnv(mode)
		env.Table([][]string{{"KEY"}, {"x"}})
		env.Text("text")
		if out.Len() != 0 {
			t.Errorf("mode %v printed %q", mode, out)
		}
	}
}

func TestEnvJSON(t *testing.T) {
	env, out, _ := newEnv(modules.OutputJSON)
	if err := env.JSON(map[string][]string{"next_steps": {"run x <email> & y"}}); err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"next_steps\": [\n    \"run x <email> & y\"\n  ]\n}\n"; out.String() != want {
		t.Errorf("JSON printed %q, want %q", out, want)
	}
	env, out, _ = newEnv(modules.OutputText)
	if err := env.JSON(1); err != nil || out.Len() != 0 {
		t.Errorf("JSON in the text mode printed %q, %v", out, err)
	}
}

func TestFormatUptimeAndBytes(t *testing.T) {
	for sec, want := range map[int64]string{
		0:      "0s",
		59:     "59s",
		61:     "1m 1s",
		3600:   "1h 0m 0s",
		93784:  "1d 2h 3m 4s",
		172800: "2d 0h 0m 0s",
	} {
		if got := formatUptime(sec); got != want {
			t.Errorf("formatUptime(%d) = %q, want %q", sec, got, want)
		}
	}
	for n, want := range map[uint64]string{
		0:       "0 B",
		1023:    "1023 B",
		1024:    "1.0 KiB",
		1536:    "1.5 KiB",
		5 << 20: "5.0 MiB",
		3 << 30: "3.0 GiB",
		2 << 50: "2048.0 TiB",
	} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestServiceCommandsNotSetUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := modules.SetDataDir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = modules.SetDataDir("") })
	for name, cmd := range map[string]interface{ Run(*Env) error }{
		"stop":       &ServiceStopCmd{},
		"status":     &ServiceStatusCmd{},
		"reload":     &ServiceReloadCmd{},
		"unblock-ip": &ServiceUnblockIPCmd{Address: "192.0.2.1"},
		"unlock":     &UserUnlockCmd{Email: "user@example.org"},
	} {
		env, out, _ := newEnv(modules.OutputText)
		err := cmd.Run(env)
		if modules.ExitCodeOf(err) != modules.ExitConfig || !strings.HasPrefix(err.Error(), "not set up") {
			t.Errorf("%s = %v, want not set up", name, err)
		}
		if out.Len() != 0 {
			t.Errorf("%s printed %q", name, out)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the data directory was created: %v", err)
	}
}

func TestServiceUnblockIPAddress(t *testing.T) {
	for _, bad := range []string{"", "example.org", "192.0.2.0/24", "fe80::1%eth0", "192.0.2.1, 192.0.2.2"} {
		env, out, _ := newEnv(modules.OutputText)
		err := (&ServiceUnblockIPCmd{Address: bad}).Run(env)
		if modules.ExitCodeOf(err) != modules.ExitArgument || !strings.HasPrefix(err.Error(), "invalid ADDRESS") {
			t.Errorf("%q = %v, want invalid ADDRESS", bad, err)
		}
		if out.Len() != 0 {
			t.Errorf("%q printed %q", bad, out)
		}
	}
}

func TestServiceStartFlags(t *testing.T) {
	bad := "localhost"
	if err := (&ServiceStartCmd{Listen: &bad}).Run(nil); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("--listen localhost = %v", err)
	}
	port := 0
	if err := (&ServiceStartCmd{Port: &port}).Run(nil); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("--port 0 = %v", err)
	}
}
