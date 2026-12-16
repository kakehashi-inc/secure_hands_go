package cli

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// Values of the log commands.
const (
	// logCellLength is how many characters of a user agent and of the
	// details of an audit row a table shows.
	logCellLength = 60
	// auditOnlyMessage is the error of a condition of the audit log given
	// with --kind access.
	auditOnlyMessage = "--result, --actor, --target-type and --target-id apply to --kind audit only"
	// privacyTargetMessage is the error of a privacy command without the
	// person to look for.
	privacyTargetMessage = "give at least one of --ip, --file and --request"
)

// LogCmd groups the commands on the audit log and the access log.
type LogCmd struct {
	List   LogListCmd   `cmd:"" help:"List the audit log or the access log, the newest first"`
	Export LogExportCmd `cmd:"" help:"Export the audit log or the access log as CSV or JSON"`
	Purge  LogPurgeCmd  `cmd:"" help:"Delete the rows of a log before a time at least 30 days ago"`
	Access LogAccessCmd `cmd:"" help:"Answer the request of a person about the access records of an IP address, a file or a link"`
}

// shorten returns the first n characters of s, with an ellipsis (U+2026)
// when s is longer.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "\u2026"
	}
	return s
}

// parsePeriodTime reads a date-time argument of one end of a period: RFC
// 3339 with an offset as it is; YYYY-MM-DDTHH:MM and YYYY-MM-DD as the
// start of that minute or that day in loc, moved forward by minuteEnd or
// dayEnd. A time of loc is read by wallTime.
func parsePeriodTime(flag, s string, loc *time.Location, minuteEnd, dayEnd time.Duration) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02T15:04", s); err == nil {
		return wallTime(t.Add(minuteEnd), loc), nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return wallTime(t.Add(dayEnd), loc), nil
	}
	return time.Time{}, argumentErrorf("invalid %s %q: give RFC 3339 (2026-12-31T23:59:00+09:00), YYYY-MM-DD or YYYY-MM-DDTHH:MM", flag, s)
}

// The moves of parsePeriodTime: the start of a period starts with its
// minute or day, and its inclusive end ends with it.
const (
	minuteLast = 59 * time.Second
	dayLast    = 24*time.Hour - time.Second
)

// positiveID returns the value of the ID argument flag, which must be 1 or
// more, or 0 when absent.
func positiveID(flag string, v *int64) (int64, error) {
	if v == nil {
		return 0, nil
	}
	if *v < 1 {
		return 0, argumentErrorf("invalid %s %d: give a positive ID", flag, *v)
	}
	return *v, nil
}

// LogFilterFlags are the conditions of a list or an export of either log.
type LogFilterFlags struct {
	From    *string  `placeholder:"DATE" help:"Only rows at or after DATE: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day)"`
	To      *string  `placeholder:"DATE" help:"Only rows at or before DATE: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day)"`
	Event   []string `placeholder:"EVENT" help:"Only these events (the actions of the audit log); repeatable or comma-separated"`
	IP      *string  `name:"ip" placeholder:"IP|CIDR" help:"Only rows of this IP address or network; rows recorded with a shortened address that overlaps it match too"`
	File    *int64   `placeholder:"ID" help:"Only rows of the file with this ID"`
	Request *int64   `placeholder:"ID" help:"Only rows of the file request link with this ID"`
}

// AuditFilterFlags are the conditions of the audit log only.
type AuditFilterFlags struct {
	Result     *string `placeholder:"success|failure" enum:"success,failure" help:"Only successes or only failures (audit log only)"`
	Actor      *string `placeholder:"USER" help:"Only the operations of this user, by email address or ID (audit log only)"`
	TargetType *string `name:"target-type" placeholder:"TYPE" help:"Only operations on targets of this type, such as file, user or settings (audit log only)"`
	TargetID   *int64  `name:"target-id" placeholder:"ID" help:"Only operations on the target with this ID (audit log only)"`
}

// given reports whether a condition of the audit log is given.
func (f *AuditFilterFlags) given() bool {
	return f.Result != nil || f.Actor != nil || f.TargetType != nil || f.TargetID != nil
}

// logQuery returns the conditions of filter and, for the audit log, of
// audit, reading the times in the time zone that loc returns (asked only
// when a time is given). USER of --actor is not resolved: an address goes
// in actor_email and an ID in actor_user_id.
func logQuery(kind string, filter *LogFilterFlags, audit *AuditFilterFlags, loc func() (*time.Location, error)) (services.LogQuery, error) {
	var q services.LogQuery
	if kind == services.LogKindAccess && audit != nil && audit.given() {
		return q, argumentErrorf("%s", auditOnlyMessage)
	}
	if filter.From != nil || filter.To != nil {
		l, err := loc()
		if err != nil {
			return q, err
		}
		if filter.From != nil {
			t, err := parsePeriodTime("--from", *filter.From, l, 0, 0)
			if err != nil {
				return q, err
			}
			q.From = &t
		}
		if filter.To != nil {
			t, err := parsePeriodTime("--to", *filter.To, l, minuteLast, dayLast)
			if err != nil {
				return q, err
			}
			q.To = &t
		}
	}
	var err error
	q.Events = splitList(filter.Event)
	if filter.IP != nil {
		q.IP = *filter.IP
	}
	if q.FileID, err = positiveID("--file", filter.File); err != nil {
		return q, err
	}
	if q.FileRequestID, err = positiveID("--request", filter.Request); err != nil {
		return q, err
	}
	if audit == nil {
		return q, nil
	}
	if audit.Result != nil {
		q.Result = *audit.Result
	}
	if audit.Actor != nil {
		if q.ActorEmail, q.ActorUserID, err = parseUserArg(*audit.Actor); err != nil {
			return q, err
		}
	}
	if audit.TargetType != nil {
		q.TargetType = *audit.TargetType
	}
	q.TargetID, err = positiveID("--target-id", audit.TargetID)
	return q, err
}

// envLocation returns the function that gives the time zone of env.
func envLocation(ctx context.Context, env *Env) func() (*time.Location, error) {
	return func() (*time.Location, error) { return env.Location(ctx) }
}

// auditHeader and accessHeader are the headers of the tables of the logs.
var (
	auditHeader  = []string{"TIME", "EVENT", "ACTOR", "IP", "TARGET", "DETAILS"}
	accessHeader = []string{"TIME", "EVENT", "FILE", "REQUEST", "IP", "USER AGENT"}
)

// auditActor renders the actor of an audit row: the address recorded
// (deleted-<id> after an anonymization), after "(deleted) " when the user
// is deleted now; for a row without a user its actor type, with the OS
// user of the CLI in local mode as "cli_local (<os_user>)".
func auditActor(e services.AuditLogEntry) string {
	if e.ActorUserID != nil {
		name := "-"
		if e.ActorName != nil {
			name = *e.ActorName
		}
		if e.ActorDeleted {
			name = "(deleted) " + name
		}
		return name
	}
	if e.ActorType == models.ActorCLILocal {
		var d struct {
			OSUser string `json:"os_user"`
		}
		if json.Unmarshal(e.Details, &d) == nil && d.OSUser != "" {
			return e.ActorType + " (" + d.OSUser + ")"
		}
	}
	return e.ActorType
}

// auditRow renders an audit row: the event with " (failure)" for a
// failure, the target as "<type> <id>" and the details as compact JSON,
// shortened.
func auditRow(e services.AuditLogEntry, loc *time.Location) []string {
	event := e.Action
	if e.Result == models.ResultFailure {
		event += " (failure)"
	}
	target := "-"
	if e.TargetType != nil {
		target = *e.TargetType
		if e.TargetID != nil {
			target += " " + idText(*e.TargetID)
		}
	}
	details := "-"
	if v := e.Details.Clone(); len(v) > 0 && v.Compact() == nil && string(v) != "{}" && string(v) != "null" {
		details = shorten(string(v), logCellLength)
	}
	return []string{tableTime(&e.OccurredAt, loc), event, auditActor(e), optionalCell(e.IP), target, details}
}

// optionalCell renders s, "-" for nil or empty.
func optionalCell(s *string) string {
	if s == nil {
		return "-"
	}
	return valueOrDash(*s)
}

// namedID renders an ID with its name as "<id> (<name>)", "-" without an
// ID.
func namedID(id *int64, name *string) string {
	if id == nil {
		return "-"
	}
	if name == nil || *name == "" {
		return idText(*id)
	}
	return idText(*id) + " (" + *name + ")"
}

// accessRow renders an access row, the user agent shortened.
func accessRow(e services.AccessLogEntry, loc *time.Location) []string {
	ua := "-"
	if e.UserAgent != nil && *e.UserAgent != "" {
		ua = shorten(*e.UserAgent, logCellLength)
	}
	return []string{tableTime(&e.OccurredAt, loc), e.Event, namedID(e.FileID, e.FileName),
		namedID(e.FileRequestID, e.RequestTitle), optionalCell(e.IP), ua}
}

// printAccessLogs fetches and prints the pages of the access log that q
// selects.
func printAccessLogs(ctx context.Context, env *Env, b Backend, q services.LogQuery, flags PageFlags) error {
	p, err := fetchPages(flags, func(limit int, cursor string, total bool) (page[services.AccessLogEntry], error) {
		res, err := b.ListAccessLogs(ctx, services.LogPageQuery{LogQuery: q, Limit: limit, Cursor: cursor, WithTotal: total})
		return page[services.AccessLogEntry](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, accessHeader, accessRow, func(e services.AccessLogEntry) int64 { return e.ID })
}

// LogListCmd lists a log.
type LogListCmd struct {
	Kind   string           `required:"" placeholder:"audit|access" enum:"audit,access" help:"Which log to list"`
	Filter LogFilterFlags   `embed:""`
	Audit  AuditFilterFlags `embed:""`
	Page   PageFlags        `embed:""`
}

// Run prints the rows of the log that the conditions select, the newest
// first: TIME, EVENT, ACTOR, IP, TARGET and DETAILS for the audit log, and
// TIME, EVENT, FILE, REQUEST, IP and USER AGENT for the access log.
func (c *LogListCmd) Run(env *Env) error {
	ctx := context.Background()
	q, err := logQuery(c.Kind, &c.Filter, &c.Audit, envLocation(ctx, env))
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if c.Kind == services.LogKindAccess {
		return printAccessLogs(ctx, env, b, q, c.Page)
	}
	p, err := fetchPages(c.Page, func(limit int, cursor string, total bool) (page[services.AuditLogEntry], error) {
		res, err := b.ListAuditLogs(ctx, services.LogPageQuery{LogQuery: q, Limit: limit, Cursor: cursor, WithTotal: total})
		return page[services.AuditLogEntry](res), err
	})
	if err != nil {
		return err
	}
	return printPage(ctx, env, p, auditHeader, auditRow, func(e services.AuditLogEntry) int64 { return e.ID })
}

// ExportFlags are the format and the output file of an export.
type ExportFlags struct {
	Format string `required:"" placeholder:"csv|json" enum:"csv,json" help:"csv (UTF-8 with a BOM, for spreadsheets) or json"`
	Output string `short:"o" required:"" placeholder:"FILE" help:"File to write, or an existing directory to write <kind>-logs-YYYYMMDD-HHmmss.<format> in"`
	Force  bool   `help:"Replace an existing file"`
}

// exportLog writes the export of the log of kind under q to the output of
// flags, through a temporary file readable by its owner only, and prints
// the file written; -q prints its path and --json {kind, format, file,
// bytes}. An existing file without --force stops before the export starts.
func exportLog(ctx context.Context, env *Env, b Backend, kind string, q services.LogQuery, flags *ExportFlags) error {
	info, statErr := os.Stat(flags.Output)
	dir := statErr == nil && info.IsDir()
	if statErr == nil && !dir && !flags.Force {
		return argumentErrorf("%s already exists: pass --force to replace it", flags.Output)
	}
	e, err := b.ExportLogs(ctx, kind, flags.Format, q)
	if err != nil {
		return err
	}
	defer e.Close()
	path := flags.Output
	if dir {
		path = filepath.Join(flags.Output, filepath.Base(e.Name()))
	}
	out, err := createOutput(path, flags.Force)
	if err != nil {
		return err
	}
	if err := e.WriteTo(ctx, out); err != nil {
		out.discard()
		return err
	}
	if err := out.commit(); err != nil {
		return err
	}
	var size int64
	if st, err := os.Stat(path); err == nil {
		size = st.Size()
	}
	env.Text("Exported the %s log to %s (%s).", kind, path, formatBytes(uint64(size)))
	env.Quiet(path)
	return env.JSON(map[string]any{"kind": kind, "format": flags.Format, "file": path, "bytes": size})
}

// LogExportCmd exports a log.
type LogExportCmd struct {
	Kind   string           `required:"" placeholder:"audit|access" enum:"audit,access" help:"Which log to export"`
	Filter LogFilterFlags   `embed:""`
	Audit  AuditFilterFlags `embed:""`
	Export ExportFlags      `embed:""`
}

// Run exports the rows that the conditions select, at most 100,000.
func (c *LogExportCmd) Run(env *Env) error {
	ctx := context.Background()
	q, err := logQuery(c.Kind, &c.Filter, &c.Audit, envLocation(ctx, env))
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	return exportLog(ctx, env, b, c.Kind, q, &c.Export)
}

// LogPurgeCmd deletes the old rows of a log.
type LogPurgeCmd struct {
	Kind   string      `required:"" placeholder:"audit|access" enum:"audit,access" help:"Which log to delete from"`
	Before string      `required:"" placeholder:"DATE" help:"Delete the rows before this time (not included), at least 30 days ago: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (00:00:00 of that day)"`
	Yes    bool        `short:"y" help:"Do not ask for confirmation"`
	Reauth ReauthFlags `embed:""`
}

func (c *LogPurgeCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run checks that --before is at least services.MinLogPurgeDays days ago,
// asks for confirmation and deletes the rows; -q prints the number of rows
// deleted and --json {deleted}.
func (c *LogPurgeCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(&c.Reauth)
	if err != nil {
		return err
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	before, err := parsePeriodTime("--before", c.Before, loc, 0, 0)
	if err != nil {
		return err
	}
	if before.After(time.Now().Add(-services.MinLogPurgeDays * 24 * time.Hour)) {
		return argumentErrorf("--before must be at least %d days ago", services.MinLogPurgeDays)
	}
	question := "Delete the rows of the " + c.Kind + " log before " + i18n.FormatTableTime(before, loc) + "?"
	if err := env.confirm(c.Yes, question); err != nil {
		return err
	}
	res, err := b.PurgeLogs(ctx, c.Kind, before)
	if err != nil {
		return err
	}
	env.Text("Deleted %d rows of the %s log.", res.Deleted, c.Kind)
	env.Quiet(strconv.FormatInt(res.Deleted, 10))
	return env.JSON(res)
}

// LogAccessCmd groups the commands that answer the request of a person
// about the records of their IP address, file or link.
type LogAccessCmd struct {
	Search    LogAccessSearchCmd    `cmd:"" help:"List the access records that match the request"`
	Export    LogAccessExportCmd    `cmd:"" help:"Export the access records that match the request as CSV or JSON"`
	Anonymize LogAccessAnonymizeCmd `cmd:"" help:"Remove or shorten the IP addresses of the matching access records, and with --ip of the audit log and the uploads"`
	Delete    LogAccessDeleteCmd    `cmd:"" help:"Delete the matching access records, and with --ip remove or shorten the address in the audit log and the uploads"`
}

// PrivacyFlags are the conditions of a request of a person: the period
// and at least one of the IP address, the file and the link.
type PrivacyFlags struct {
	From    string   `required:"" placeholder:"DATE" help:"Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day)"`
	To      string   `required:"" placeholder:"DATE" help:"End of the period, included: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day)"`
	IP      *string  `name:"ip" placeholder:"IP|CIDR" help:"IP address or network of the person; rows recorded with a shortened address that overlaps it match too"`
	File    *int64   `placeholder:"ID" help:"ID of the file the person used"`
	Request *int64   `placeholder:"ID" help:"ID of the file request link the person used"`
	Event   []string `placeholder:"EVENT" help:"Only these events of the access log; repeatable or comma-separated"`
}

// query returns the conditions as those of a list of the access log.
func (f *PrivacyFlags) query(ctx context.Context, env *Env) (services.LogQuery, error) {
	if f.IP == nil && f.File == nil && f.Request == nil {
		return services.LogQuery{}, argumentErrorf("%s", privacyTargetMessage)
	}
	filter := LogFilterFlags{From: &f.From, To: &f.To, Event: f.Event, IP: f.IP, File: f.File, Request: f.Request}
	return logQuery(services.LogKindAccess, &filter, nil, envLocation(ctx, env))
}

// LogAccessSearchCmd lists the records of a request.
type LogAccessSearchCmd struct {
	Privacy PrivacyFlags `embed:""`
	Page    PageFlags    `embed:""`
}

// Run prints the matching rows of the access log like log list.
func (c *LogAccessSearchCmd) Run(env *Env) error {
	ctx := context.Background()
	q, err := c.Privacy.query(ctx, env)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	return printAccessLogs(ctx, env, b, q, c.Page)
}

// LogAccessExportCmd exports the records of a request.
type LogAccessExportCmd struct {
	Privacy PrivacyFlags `embed:""`
	Export  ExportFlags  `embed:""`
}

// Run exports the matching rows of the access log like log export.
func (c *LogAccessExportCmd) Run(env *Env) error {
	ctx := context.Background()
	q, err := c.Privacy.query(ctx, env)
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	return exportLog(ctx, env, b, services.LogKindAccess, q, &c.Export)
}

// LogAccessAnonymizeCmd anonymizes the records of a request.
type LogAccessAnonymizeCmd struct {
	Privacy PrivacyFlags `embed:""`
	IPMode  string       `name:"ip-mode" default:"none" placeholder:"none|truncated" enum:"none,truncated" help:"none removes the IP addresses with the user agents, truncated shortens the full addresses (IPv4 to /24, IPv6 to /48)"`
	DryRun  bool         `name:"dry-run" help:"Only count the matching records"`
	Yes     bool         `short:"y" help:"Do not ask for confirmation"`
	Reauth  ReauthFlags  `embed:""`
}

func (c *LogAccessAnonymizeCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run counts the matching records, asks for confirmation and anonymizes
// them (runPrivacy).
func (c *LogAccessAnonymizeCmd) Run(env *Env) error {
	return runPrivacy(env, privacyRun{flags: &c.Privacy, ipMode: c.IPMode, dryRun: c.DryRun, yes: c.Yes, reauth: &c.Reauth})
}

// LogAccessDeleteCmd deletes the records of a request.
type LogAccessDeleteCmd struct {
	Privacy PrivacyFlags `embed:""`
	IPMode  string       `name:"ip-mode" default:"none" placeholder:"none|truncated" enum:"none,truncated" help:"What happens to the address in the audit log and the uploads: none removes it with the user agent, truncated shortens it (IPv4 to /24, IPv6 to /48)"`
	DryRun  bool         `name:"dry-run" help:"Only count the matching records"`
	Yes     bool         `short:"y" help:"Do not ask for confirmation"`
	Reauth  ReauthFlags  `embed:""`
}

func (c *LogAccessDeleteCmd) stdinArgs() []*string {
	return []*string{c.Reauth.ReauthPasswordFile}
}

// Run counts the matching records, asks for confirmation and deletes them
// (runPrivacy).
func (c *LogAccessDeleteCmd) Run(env *Env) error {
	return runPrivacy(env, privacyRun{flags: &c.Privacy, ipMode: c.IPMode, dryRun: c.DryRun, yes: c.Yes, reauth: &c.Reauth, del: true})
}

// privacyRun is one anonymization (del false) or deletion of the records
// of a request.
type privacyRun struct {
	flags       *PrivacyFlags
	ipMode      string
	dryRun, yes bool
	reauth      *ReauthFlags
	del         bool
}

// privacyPairs returns the rows of the numbers of records m.
func privacyPairs(m services.PrivacyMatched) [][2]string {
	return [][2]string{
		{"Access log", strconv.FormatInt(m.AccessLogs, 10)},
		{"Audit log", strconv.FormatInt(m.AuditLogs, 10)},
		{"Uploads", strconv.FormatInt(m.UploadSessions, 10)},
	}
}

// quietPrivacy prints the numbers of records m with -q, one
// <table>=<number> per line.
func quietPrivacy(env *Env, m services.PrivacyMatched) {
	env.Quiet("access_logs=" + strconv.FormatInt(m.AccessLogs, 10))
	env.Quiet("audit_logs=" + strconv.FormatInt(m.AuditLogs, 10))
	env.Quiet("upload_sessions=" + strconv.FormatInt(m.UploadSessions, 10))
}

// runPrivacy counts the records that r matches (a dry run, without the
// re-authentication) and prints the numbers; then, unless --dry-run or
// nothing matches, asks for confirmation and runs the operation, printing
// the numbers of the records changed. -q prints the numbers and --json the
// answer {matched}.
func runPrivacy(env *Env, r privacyRun) error {
	ctx := context.Background()
	q, err := r.flags.query(ctx, env)
	if err != nil {
		return err
	}
	b, err := env.Backend(r.reauth)
	if err != nil {
		return err
	}
	in := services.PrivacyRequest{
		From: utcPtr(q.From), To: utcPtr(q.To), IP: q.IP, FileID: q.FileID, FileRequestID: q.FileRequestID,
		Events: q.Events, IPMode: r.ipMode, DryRun: true,
	}
	op, verb := b.AnonymizeAccessLogs, "Anonymize"
	if r.del {
		op, verb = b.DeleteAccessLogs, "Delete"
	}
	preview, err := op(ctx, in)
	if err != nil {
		return err
	}
	m := preview.Matched
	env.Text("Matching records:")
	env.Pairs(privacyPairs(m))
	if r.dryRun || m.AccessLogs+m.AuditLogs+m.UploadSessions == 0 {
		if r.dryRun {
			env.Text("Nothing was changed (--dry-run).")
		} else {
			env.Text("Nothing matches; nothing was changed.")
		}
		quietPrivacy(env, m)
		return env.JSON(preview)
	}
	if err := env.confirm(r.yes, verb+" these records?"); err != nil {
		return err
	}
	in.DryRun = false
	res, err := op(ctx, in)
	if err != nil {
		return err
	}
	env.Text("Changed records:")
	env.Pairs(privacyPairs(res.Matched))
	quietPrivacy(env, res.Matched)
	return env.JSON(res)
}

// utcPtr returns t as a date-time of the API, or nil.
func utcPtr(t *time.Time) *i18n.UTCTime {
	if t == nil {
		return nil
	}
	v := i18n.NewUTCTime(*t)
	return &v
}
