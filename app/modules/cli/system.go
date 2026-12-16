package cli

import (
	"context"
	"os"
	"strconv"

	"secure_hands/app/modules"
)

// SystemCmd groups the commands on the server itself.
type SystemCmd struct {
	Info      SystemInfoCmd      `cmd:"" help:"Show the version of the server and of its API (in the local mode, of this executable)"`
	Config    SystemConfigCmd    `cmd:"" help:"Show the site values that the screens read: site name, upload limits, the values of new file request links, encryption and the available features"`
	Openapi   SystemOpenAPICmd   `cmd:"" name:"openapi" help:"Print the description of the API (OpenAPI)"`
	Timezones SystemTimezonesCmd `cmd:"" help:"List the time zone names that the settings and the accounts accept"`
}

// SystemInfoCmd shows the version of the server.
type SystemInfoCmd struct{}

// Run prints the versions.
func (c *SystemInfoCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	info, err := b.SystemInfo(ctx)
	if err != nil {
		return err
	}
	env.Pairs([][2]string{{"Version", info.Version}, {"API version", strconv.Itoa(info.APIVersion)}})
	env.Quiet(info.Version)
	return env.JSON(info)
}

// SystemConfigCmd shows the site values of GET /system/config.
type SystemConfigCmd struct{}

// Run prints the site values; -q prints the site name.
func (c *SystemConfigCmd) Run(env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	cfg, err := b.SystemConfig(context.Background())
	if err != nil {
		return err
	}
	links := make([]string, 0, len(cfg.FooterLinks))
	for _, l := range cfg.FooterLinks {
		links = append(links, l.Label+" <"+l.URL+">")
	}
	lim := cfg.Limits
	env.Pairs([][2]string{
		{"Site name", cfg.SiteName},
		{"Logo URL", ptrOrDash(cfg.LogoURL)},
		{"Privacy policy URL", ptrOrDash(cfg.PrivacyPolicyURL)},
		{"Footer links", joinOrDash(links)},
		{"Login notice", valueOrDash(cfg.LoginNotice)},
		{"Max file size", formatBytes(uint64(lim.MaxFileBytes))},
		{"Max files per upload", strconv.FormatInt(lim.MaxFilesPerUpload, 10)},
		{"Max expiry days", limitText(lim.MaxExpiryDays)},
		{"Max downloads", limitText(lim.MaxDownloads)},
		{"Allow no expiry", onOff(lim.AllowNoExpiry)},
		{"Allow unlimited downloads", onOff(lim.AllowUnlimitedDownloads)},
		{"Chunk size", formatBytes(uint64(lim.ChunkSize))},
		{"Parallel chunks", strconv.FormatInt(lim.Parallel, 10)},
		{"Server-side encryption", cfg.Encryption.Server},
		{"End-to-end encryption", cfg.Encryption.E2E},
		{"E2E in-memory limit", formatBytes(uint64(cfg.Encryption.E2EBlobMaxBytes))},
		{"File requests", onOff(cfg.Features.Requests)},
		{"Request default expiry days", daysOrNever(cfg.Requests.DefaultExpiryDays)},
		{"Request allow no expiry", onOff(cfg.Requests.AllowNoExpiry)},
		{"Request max files", strconv.FormatInt(cfg.Requests.MaxFiles, 10)},
		{"Request max file size", formatBytes(uint64(cfg.Requests.MaxFileBytes))},
		{"Request password required", onOff(cfg.Requests.RequirePassword)},
		{"Hotlinks", onOff(cfg.Features.Hotlinks)},
		{"Service Worker downloads", onOff(cfg.Features.ServiceWorkerDownloads)},
		{"Mail", onOff(cfg.MailAvailable)},
		{"Password reset", onOff(cfg.PasswordResetAvailable)},
	})
	env.Quiet(cfg.SiteName)
	return env.JSON(cfg)
}

// ptrOrDash returns *s, or "-" when s is nil or empty.
func ptrOrDash(s *string) string {
	if s == nil {
		return "-"
	}
	return valueOrDash(*s)
}

// limitText renders a limit where 0 is no limit.
func limitText(n int64) string {
	if n == 0 {
		return "no limit"
	}
	return strconv.FormatInt(n, 10)
}

// daysOrNever renders a number of days where 0 is no expiry.
func daysOrNever(n int64) string {
	if n == 0 {
		return "never"
	}
	return strconv.FormatInt(n, 10)
}

// SystemOpenAPICmd prints the description of the API.
type SystemOpenAPICmd struct {
	Output *string `short:"o" placeholder:"FILE" help:"Write the description to FILE instead of the standard output"`
}

// Run writes the description, the same document as GET
// /api/v1/openapi.json, to the standard output or to --output.
func (c *SystemOpenAPICmd) Run(env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	doc, err := b.OpenAPI(context.Background())
	if err != nil {
		return err
	}
	if c.Output == nil {
		_, err := env.Stdout.Write(doc)
		return err
	}
	if err := os.WriteFile(*c.Output, doc, 0o644); err != nil {
		return modules.NewExitErrorf(modules.ExitFileIO, "cannot write %s: %v", *c.Output, err)
	}
	env.Text("Wrote the API description to %s.", *c.Output)
	env.Quiet(*c.Output)
	return env.JSON(map[string]string{"path": *c.Output})
}

// SystemTimezonesCmd lists the time zone names.
type SystemTimezonesCmd struct{}

// Run prints one name per line, and with --json the names with the version
// of the time zone data.
func (c *SystemTimezonesCmd) Run(env *Env) error {
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	tz, err := b.ListTimezones(context.Background())
	if err != nil {
		return err
	}
	for _, name := range tz.Items {
		env.Text("%s", name)
		env.Quiet(name)
	}
	return env.JSON(tz)
}
