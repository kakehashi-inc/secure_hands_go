package services

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/mail"
	"secure_hands/app/modules/settings"
)

// Audit actions of the logs.
const (
	ActionLogsExport    = "logs.export"
	ActionLogsDelete    = "logs.delete"
	ActionLogsAnonymize = "logs.anonymize"
)

// Kinds of the log tables and formats of their exports.
const (
	LogKindAudit  = "audit"
	LogKindAccess = "access"
	LogFormatCSV  = "csv"
	LogFormatJSON = "json"
)

// Limits of the log operations.
const (
	// MaxLogExportRows is the most rows one export writes.
	MaxLogExportRows = 100000
	// MinLogPurgeDays is how many days before now the bound of a deletion
	// by date must be at least.
	MinLogPurgeDays = 30
	// MaxLogEvents is the most event names of one condition.
	MaxLogEvents = 50
	// maxLogEventLength is the longest event name.
	maxLogEventLength = 64
	// logExportPage is how many rows an export reads at a time.
	logExportPage = 1000
	// logSortKey is the sort key of the cursors of the log lists.
	logSortKey = "occurred_at"
)

// Values of the privacy operations.
const (
	// ipFilterSet stands for the IP condition in the audit details, which
	// never hold the IP itself.
	ipFilterSet = "ip filter: set"
	// privacyAnonymize and privacyDelete are details.operation of
	// logs.anonymize.
	privacyAnonymize = "anonymize"
	privacyDelete    = "delete"
	privacyExisting  = "apply_ip_mode"
)

// logTargetTypes are the values of audit_logs.target_type.
var logTargetTypes = []string{
	"file", "file_request", TargetUser, TargetGroup, TargetAPIKey, TargetSession,
	"settings", "system", "log", "storage_backend", "blob",
}

// Logs runs the operations on the audit log and the access log: lists,
// exports, deletion by date and the requests of the people concerned
// (search, anonymization and deletion of their rows).
type Logs struct {
	db    *sql.DB
	users *Users
	audit *Audit
	now   func() time.Time
}

// NewLogs returns the log operations over the account operations users.
func NewLogs(users *Users) *Logs {
	return &Logs{db: users.db, users: users, audit: users.audit, now: time.Now}
}

// canViewLogs reports whether the actor may list and export the logs: an
// administrator or a user with logs.view.
func canViewLogs(actor *Actor) bool {
	return actor.IsAdmin() || actor.Has(models.PermissionLogsView)
}

// LogQuery is the conditions of a log list or export. From and To bound the
// time of the rows, both included; Events are event names (the actions of
// the audit log); IP is a full IP or a CIDR prefix, which also matches the
// rows recorded with a truncated network that overlaps it. Result,
// ActorUserID, ActorEmail, TargetType and TargetID apply to the audit log
// only.
type LogQuery struct {
	From, To      *time.Time
	Events        []string
	IP            string
	FileID        int64
	FileRequestID int64
	Result        string
	ActorUserID   int64
	ActorEmail    string
	TargetType    string
	TargetID      int64
}

// LogPageQuery is a LogQuery with the page of a list.
type LogPageQuery struct {
	LogQuery
	Limit     int
	Cursor    string
	WithTotal bool
}

// logFilter is a checked LogQuery.
type logFilter struct {
	from, to      *int64
	events        []string
	ip            *netip.Prefix
	fileID        int64
	fileRequestID int64
	result        string
	actorUserID   int64
	targetType    string
	targetID      int64
}

// ParseIPFilter reads a full IPv4 or IPv6 address or a CIDR prefix of
// either, as the prefix of the matching addresses (masked; an IPv4-mapped
// IPv6 address is read as IPv4).
func ParseIPFilter(s string) (netip.Prefix, bool) {
	if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, false
	}
	if a := p.Addr(); a.Is4In6() {
		if p.Bits() < 96 {
			return netip.Prefix{}, false
		}
		p = netip.PrefixFrom(a.Unmap(), p.Bits()-96)
	}
	return p.Masked(), true
}

// validEventName reports whether s can be an event name: 1 to
// maxLogEventLength characters of a-z, 0-9, "_" and ".".
func validEventName(s string) bool {
	if s == "" || len(s) > maxLogEventLength {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.')
	})
}

// unixPtr returns t as UNIX seconds, or nil.
func unixPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}

// checkEvents adds the errors of the event names of the field field to
// errs and returns them without duplicates.
func checkEvents(events []string, field string, errs *[]FieldError) []string {
	if len(events) > MaxLogEvents {
		*errs = append(*errs, FieldLimit(field, RuleTooLong, MaxLogEvents))
		return nil
	}
	out := make([]string, 0, len(events))
	for _, e := range events {
		if !validEventName(e) {
			*errs = append(*errs, Field(field, RuleInvalidFormat))
			return nil
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// check validates q for the log of kind and resolves actor_email: a
// condition of the audit log on the access log is not_allowed, and
// actor_user_id and actor_email exclude each other. An address is resolved
// to the active user it names (404 not_found otherwise); a resolution by
// an actor other than an administrator, for an address other than the own,
// counts against the lookup limit.
func (s *Logs) check(ctx context.Context, actor *Actor, kind string, q LogQuery) (logFilter, error) {
	var errs []FieldError
	f := logFilter{
		from: unixPtr(q.From), to: unixPtr(q.To), fileID: q.FileID, fileRequestID: q.FileRequestID,
		result: q.Result, actorUserID: q.ActorUserID, targetType: q.TargetType, targetID: q.TargetID,
	}
	if f.from != nil && f.to != nil && *f.from > *f.to {
		errs = append(errs, Field("to", RuleOutOfRange))
	}
	f.events = checkEvents(q.Events, "event", &errs)
	if q.IP != "" {
		p, ok := ParseIPFilter(q.IP)
		if !ok {
			errs = append(errs, Field("ip", RuleInvalidFormat))
		}
		f.ip = &p
	}
	if kind == LogKindAccess {
		for _, m := range []presentMember{
			{"result", q.Result != ""}, {"actor_user_id", q.ActorUserID != 0}, {"actor_email", q.ActorEmail != ""},
			{"target_type", q.TargetType != ""}, {"target_id", q.TargetID != 0},
		} {
			if m.present {
				errs = append(errs, Field(m.name, RuleNotAllowed))
			}
		}
	}
	if q.Result != "" && q.Result != models.ResultSuccess && q.Result != models.ResultFailure {
		errs = append(errs, Field("result", RuleInvalidFormat))
	}
	if q.TargetType != "" && !slices.Contains(logTargetTypes, q.TargetType) {
		errs = append(errs, Field("target_type", RuleInvalidFormat))
	}
	errs = append(errs, exclusive(presentMember{"actor_user_id", q.ActorUserID != 0},
		presentMember{"actor_email", q.ActorEmail != ""})...)
	if len(errs) > 0 {
		return logFilter{}, Invalid(errs...)
	}
	if q.ActorEmail != "" {
		id, err := s.resolveActor(ctx, actor, q.ActorEmail)
		if err != nil {
			return logFilter{}, err
		}
		f.actorUserID = id
	}
	return f, nil
}

// resolveActor returns the id of the active user with the address email
// (ErrNotFound otherwise). Except for administrators and the own address,
// each call counts against the lookup limit of the actor.
func (s *Logs) resolveActor(ctx context.Context, actor *Actor, email string) (int64, error) {
	normalized, err := mail.NormalizeAddress(email)
	if err == nil && !actor.Local && normalized == actor.User.Email {
		return actor.User.ID, nil
	}
	if !actor.IsAdmin() {
		if err := s.users.limits.TakeLookup(actor.User.ID, 1); err != nil {
			return 0, err
		}
	}
	if normalized == "" {
		return 0, ErrNotFound
	}
	user, err := models.GetActiveUserByEmail(ctx, s.db, normalized)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return user.ID, err
}

// audit returns the conditions of f on audit_logs.
func (f logFilter) audit() models.AuditLogFilter {
	return models.AuditLogFilter{
		From: f.from, To: f.to, Actions: f.events, IP: f.ip, FileID: f.fileID, FileRequestID: f.fileRequestID,
		Result: f.result, ActorUserID: f.actorUserID, TargetType: f.targetType, TargetID: f.targetID,
	}
}

// access returns the conditions of f on access_logs.
func (f logFilter) access() models.AccessLogFilter {
	return models.AccessLogFilter{
		From: f.from, To: f.to, Events: f.events, IP: f.ip, FileID: f.fileID, FileRequestID: f.fileRequestID,
	}
}

// values returns the conditions of f as a query, for the cursors of the
// lists.
func (f logFilter) values(kind string) url.Values {
	v := url.Values{"kind": {kind}, "event": f.events}
	add := func(name string, n int64) {
		if n != 0 {
			v.Set(name, strconv.FormatInt(n, 10))
		}
	}
	if f.from != nil {
		v.Set("from", strconv.FormatInt(*f.from, 10))
	}
	if f.to != nil {
		v.Set("to", strconv.FormatInt(*f.to, 10))
	}
	if f.ip != nil {
		v.Set("ip", f.ip.String())
	}
	add("file_id", f.fileID)
	add("file_request_id", f.fileRequestID)
	add("actor_user_id", f.actorUserID)
	add("target_id", f.targetID)
	v.Set("result", f.result)
	v.Set("target_type", f.targetType)
	return v
}

// details returns the conditions of f for the audit details: the values of
// the conditions given, with the IP replaced by ipFilterSet.
func (f logFilter) details() map[string]any {
	d := map[string]any{}
	if f.from != nil {
		d["from"] = utcTime(*f.from).String()
	}
	if f.to != nil {
		d["to"] = utcTime(*f.to).String()
	}
	if len(f.events) > 0 {
		d["events"] = f.events
	}
	if f.ip != nil {
		d["ip"] = ipFilterSet
	}
	for name, n := range map[string]int64{
		"file_id": f.fileID, "file_request_id": f.fileRequestID, "actor_user_id": f.actorUserID, "target_id": f.targetID,
	} {
		if n != 0 {
			d[name] = n
		}
	}
	if f.result != "" {
		d["result"] = f.result
	}
	if f.targetType != "" {
		d["target_type"] = f.targetType
	}
	return d
}

// AuditLogEntry is a row of the audit log in the API. ActorDeleted tells
// whether the actor user is deleted now.
type AuditLogEntry struct {
	ID           int64          `json:"id"`
	OccurredAt   i18n.UTCTime   `json:"occurred_at"`
	ActorType    string         `json:"actor_type"`
	ActorUserID  *int64         `json:"actor_user_id"`
	ActorName    *string        `json:"actor_name"`
	ActorDeleted bool           `json:"actor_deleted"`
	APIKeyID     *int64         `json:"api_key_id"`
	APIKeyPrefix *string        `json:"api_key_prefix"`
	Action       string         `json:"action"`
	TargetType   *string        `json:"target_type"`
	TargetID     *int64         `json:"target_id"`
	Result       string         `json:"result"`
	IP           *string        `json:"ip"`
	UserAgent    *string        `json:"user_agent"`
	Details      jsontext.Value `json:"details"`
}

// AccessLogEntry is a row of the access log in the API.
type AccessLogEntry struct {
	ID            int64        `json:"id"`
	OccurredAt    i18n.UTCTime `json:"occurred_at"`
	Event         string       `json:"event"`
	FileID        *int64       `json:"file_id"`
	FileRequestID *int64       `json:"file_request_id"`
	FileName      *string      `json:"file_name"`
	RequestTitle  *string      `json:"request_title"`
	IP            *string      `json:"ip"`
	UserAgent     *string      `json:"user_agent"`
}

// AuditLogPage is a page of the audit log, the newest first.
type AuditLogPage struct {
	Items      []AuditLogEntry `json:"items"`
	NextCursor *string         `json:"next_cursor"`
	Total      *int64          `json:"total,omitzero"`
}

// AccessLogPage is a page of the access log, the newest first.
type AccessLogPage struct {
	Items      []AccessLogEntry `json:"items"`
	NextCursor *string          `json:"next_cursor"`
	Total      *int64           `json:"total,omitzero"`
}

// page checks the page of q and returns the position after which the page
// starts (nil for the first page).
func (f logFilter) page(kind string, q LogPageQuery) (*models.LogPosition, error) {
	var errs []FieldError
	checkPageLimit(q.Limit, &errs)
	if len(errs) > 0 {
		return nil, Invalid(errs...)
	}
	if q.Cursor == "" {
		return nil, nil
	}
	var at int64
	id, err := decodeCursor(q.Cursor, logSortKey, f.values(kind), &at)
	if err != nil {
		return nil, err
	}
	return &models.LogPosition{OccurredAt: at, ID: id}, nil
}

// nextCursor returns the cursor after the row at occurredAt and id.
func (f logFilter) nextCursor(kind string, occurredAt, id int64) (*string, error) {
	c, err := encodeCursor(logSortKey, occurredAt, id, f.values(kind))
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// deletedActors returns which of the actor users of rows are deleted.
func deletedActors(ctx context.Context, q models.Querier, rows []models.AuditLog) (map[int64]bool, error) {
	var ids []int64
	for _, l := range rows {
		if l.ActorUserID != nil && !slices.Contains(ids, *l.ActorUserID) {
			ids = append(ids, *l.ActorUserID)
		}
	}
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	users, err := models.ListUsersByIDs(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		out[u.ID] = u.DeletedAt != nil
	}
	return out, nil
}

// ListAudit returns a page of the audit log that q selects, the newest
// first. Administrators and users with logs.view.
func (s *Logs) ListAudit(ctx context.Context, actor *Actor, q LogPageQuery) (AuditLogPage, error) {
	if !canViewLogs(actor) {
		return AuditLogPage{}, ErrForbidden
	}
	f, err := s.check(ctx, actor, LogKindAudit, q.LogQuery)
	if err != nil {
		return AuditLogPage{}, err
	}
	after, err := f.page(LogKindAudit, q)
	if err != nil {
		return AuditLogPage{}, err
	}
	rows, err := models.QueryAuditLogs(ctx, s.db, f.audit(), after, q.Limit+1)
	if err != nil {
		return AuditLogPage{}, err
	}
	page := AuditLogPage{Items: []AuditLogEntry{}}
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
		last := rows[len(rows)-1]
		if page.NextCursor, err = f.nextCursor(LogKindAudit, last.OccurredAt, last.ID); err != nil {
			return AuditLogPage{}, err
		}
	}
	deleted, err := deletedActors(ctx, s.db, rows)
	if err != nil {
		return AuditLogPage{}, err
	}
	for _, l := range rows {
		page.Items = append(page.Items, auditEntry(l, deleted))
	}
	if q.WithTotal {
		total, err := models.CountAuditLogs(ctx, s.db, f.audit())
		if err != nil {
			return AuditLogPage{}, err
		}
		page.Total = &total
	}
	return page, nil
}

// auditEntry returns the API form of l; deleted tells which actor users
// are deleted.
func auditEntry(l models.AuditLog, deleted map[int64]bool) AuditLogEntry {
	return AuditLogEntry{
		ID: l.ID, OccurredAt: utcTime(l.OccurredAt), ActorType: l.ActorType, ActorUserID: l.ActorUserID,
		ActorName: l.ActorName, ActorDeleted: l.ActorUserID != nil && deleted[*l.ActorUserID],
		APIKeyID: l.APIKeyID, APIKeyPrefix: l.APIKeyPrefix, Action: l.Action, TargetType: l.TargetType,
		TargetID: l.TargetID, Result: l.Result, IP: l.IP, UserAgent: l.UserAgent, Details: jsontext.Value(l.Details),
	}
}

// ListAccess returns a page of the access log that q selects, the newest
// first. Administrators and users with logs.view.
func (s *Logs) ListAccess(ctx context.Context, actor *Actor, q LogPageQuery) (AccessLogPage, error) {
	if !canViewLogs(actor) {
		return AccessLogPage{}, ErrForbidden
	}
	f, err := s.check(ctx, actor, LogKindAccess, q.LogQuery)
	if err != nil {
		return AccessLogPage{}, err
	}
	after, err := f.page(LogKindAccess, q)
	if err != nil {
		return AccessLogPage{}, err
	}
	rows, err := models.QueryAccessLogs(ctx, s.db, f.access(), after, q.Limit+1)
	if err != nil {
		return AccessLogPage{}, err
	}
	page := AccessLogPage{Items: []AccessLogEntry{}}
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
		last := rows[len(rows)-1]
		if page.NextCursor, err = f.nextCursor(LogKindAccess, last.OccurredAt, last.ID); err != nil {
			return AccessLogPage{}, err
		}
	}
	for _, l := range rows {
		page.Items = append(page.Items, accessEntry(l))
	}
	if q.WithTotal {
		total, err := models.CountAccessLogs(ctx, s.db, f.access())
		if err != nil {
			return AccessLogPage{}, err
		}
		page.Total = &total
	}
	return page, nil
}

// accessEntry returns the API form of l.
func accessEntry(l models.AccessLog) AccessLogEntry {
	return AccessLogEntry{
		ID: l.ID, OccurredAt: utcTime(l.OccurredAt), Event: l.Event, FileID: l.FileID, FileRequestID: l.FileRequestID,
		FileName: l.FileName, RequestTitle: l.RequestTitle, IP: l.IP, UserAgent: l.UserAgent,
	}
}

// LogExport is a checked export of a log, ready to be written: its kind,
// format, conditions and number of rows, and the time zone of its times.
type LogExport struct {
	s      *Logs
	kind   string
	format string
	filter logFilter
	count  int64
	loc    *time.Location
	at     time.Time
}

// Export checks an export of the log of kind (LogKindAudit or
// LogKindAccess) in format (LogFormatCSV or LogFormatJSON) under q,
// counts its rows and records logs.export (kind, format, count and the
// conditions, the IP as ipFilterSet). More than MaxLogExportRows rows is
// validation_failed (field from, out_of_range, limit MaxLogExportRows).
// The times of the rows are written in the time zone of the actor.
// Administrators and users with logs.view.
func (s *Logs) Export(ctx context.Context, actor *Actor, kind, format string, q LogQuery) (*LogExport, error) {
	if !canViewLogs(actor) {
		return nil, ErrForbidden
	}
	var errs []FieldError
	if kind != LogKindAudit && kind != LogKindAccess {
		errs = append(errs, Field("kind", RuleInvalidFormat))
	}
	if format != LogFormatCSV && format != LogFormatJSON {
		errs = append(errs, Field("format", RuleInvalidFormat))
	}
	if len(errs) > 0 {
		return nil, Invalid(errs...)
	}
	f, err := s.check(ctx, actor, kind, q)
	if err != nil {
		return nil, err
	}
	var count int64
	if kind == LogKindAudit {
		count, err = models.CountAuditLogs(ctx, s.db, f.audit())
	} else {
		count, err = models.CountAccessLogs(ctx, s.db, f.access())
	}
	if err != nil {
		return nil, err
	}
	if count > MaxLogExportRows {
		return nil, Invalid(FieldLimit("from", RuleOutOfRange, MaxLogExportRows))
	}
	details := map[string]any{"kind": kind, "format": format, "count": count, "conditions": f.details()}
	if err := s.audit.Record(ctx, s.db, actor, AuditEvent{Action: ActionLogsExport, Details: details}); err != nil {
		return nil, err
	}
	return &LogExport{s: s, kind: kind, format: format, filter: f, count: count,
		loc: userLocation(&actor.User), at: s.now()}, nil
}

// ContentType returns the media type of the export.
func (e *LogExport) ContentType() string {
	if e.format == LogFormatCSV {
		return "text/csv; charset=utf-8"
	}
	return "application/json; charset=utf-8"
}

// FileName returns the name of the export file:
// <kind>-logs-YYYYMMDD-HHmmss.<format>, at the time of the export in its
// time zone.
func (e *LogExport) FileName() string {
	return e.kind + "-logs-" + i18n.FileStamp(e.at, e.loc) + "." + e.format
}

// auditExportColumns and accessExportColumns are the columns of the
// exports, in order.
var (
	auditExportColumns = []string{
		"time", "actor_type", "actor", "actor_deleted", "api_key", "action", "result", "target_type", "target_id",
		"ip", "user_agent",
	}
	accessExportColumns = []string{
		"time", "event", "file_id", "file_name", "file_request_id", "request_title", "ip", "user_agent",
	}
)

// exportValue is one value of an exported row: its CSV text and its JSON
// value (a string, a boolean, an integer, or nil for null).
type exportValue struct {
	text  string
	value any
}

// textValue returns the value of the string s.
func textValue(s string) exportValue { return exportValue{text: s, value: s} }

// optionalText returns the value of s, null (an empty CSV field) when nil.
func optionalText(s *string) exportValue {
	if s == nil {
		return exportValue{}
	}
	return textValue(*s)
}

// optionalInt returns the value of n, null (an empty CSV field) when nil.
func optionalInt(n *int64) exportValue {
	if n == nil {
		return exportValue{}
	}
	return exportValue{text: strconv.FormatInt(*n, 10), value: *n}
}

// boolValue returns the value of b.
func boolValue(b bool) exportValue {
	return exportValue{text: strconv.FormatBool(b), value: b}
}

// auditActor returns the actor of l as shown in the log screens and the
// exports: the recorded actor_name for a row of a user, otherwise the
// actor_type, for cli_local with the OS user of the details as
// "cli_local (<os_user>)".
func auditActor(l models.AuditLog) string {
	if l.ActorUserID != nil && l.ActorName != nil {
		return *l.ActorName
	}
	if l.ActorType == models.ActorCLILocal {
		var d struct {
			OSUser string `json:"os_user"`
		}
		if json.Unmarshal([]byte(l.Details), &d) == nil && d.OSUser != "" {
			return l.ActorType + " (" + d.OSUser + ")"
		}
	}
	return l.ActorType
}

// auditExportRow returns the values of l in the order of
// auditExportColumns.
func (e *LogExport) auditExportRow(l models.AuditLog, deleted map[int64]bool) []exportValue {
	return []exportValue{
		textValue(i18n.FormatRFC3339(time.Unix(l.OccurredAt, 0), e.loc)), textValue(l.ActorType), textValue(auditActor(l)),
		boolValue(l.ActorUserID != nil && deleted[*l.ActorUserID]), optionalText(l.APIKeyPrefix), textValue(l.Action),
		textValue(l.Result), optionalText(l.TargetType), optionalInt(l.TargetID), optionalText(l.IP),
		optionalText(l.UserAgent),
	}
}

// accessExportRow returns the values of l in the order of
// accessExportColumns.
func (e *LogExport) accessExportRow(l models.AccessLog) []exportValue {
	return []exportValue{
		textValue(i18n.FormatRFC3339(time.Unix(l.OccurredAt, 0), e.loc)), textValue(l.Event), optionalInt(l.FileID),
		optionalText(l.FileName), optionalInt(l.FileRequestID), optionalText(l.RequestTitle), optionalText(l.IP),
		optionalText(l.UserAgent),
	}
}

// WriteTo writes the export to w, reading the rows in pages of
// logExportPage, the newest first, and stopping after the counted number of
// rows. CSV is UTF-8 with a BOM and CRLF line ends, starts with the column
// names, and quotes every value ("" for a quote inside); a value that
// starts with =, +, -, @, a tab or a CR gets a leading '. JSON is an array
// of objects with the column names as members.
func (e *LogExport) WriteTo(ctx context.Context, w io.Writer) error {
	bw := bufio.NewWriter(w)
	out := &exportWriter{w: bw, csv: e.format == LogFormatCSV}
	columns := accessExportColumns
	if e.kind == LogKindAudit {
		columns = auditExportColumns
	}
	out.start(columns)
	var after *models.LogPosition
	written := int64(0)
	for written < e.count && out.err == nil {
		n := min(int64(logExportPage), e.count-written)
		var got int
		var err error
		if e.kind == LogKindAudit {
			got, after, err = e.auditPage(ctx, out, after, int(n))
		} else {
			got, after, err = e.accessPage(ctx, out, after, int(n))
		}
		if err != nil {
			return err
		}
		written += int64(got)
		if int64(got) < n {
			break
		}
	}
	out.end()
	if out.err != nil {
		return out.err
	}
	return bw.Flush()
}

// auditPage writes at most n rows of the audit log after the position
// after and returns how many it wrote and the position of the last one.
func (e *LogExport) auditPage(ctx context.Context, out *exportWriter, after *models.LogPosition, n int) (int, *models.LogPosition, error) {
	rows, err := models.QueryAuditLogs(ctx, e.s.db, e.filter.audit(), after, n)
	if err != nil || len(rows) == 0 {
		return 0, after, err
	}
	deleted, err := deletedActors(ctx, e.s.db, rows)
	if err != nil {
		return 0, after, err
	}
	for _, l := range rows {
		out.row(auditExportColumns, e.auditExportRow(l, deleted))
	}
	last := rows[len(rows)-1]
	return len(rows), &models.LogPosition{OccurredAt: last.OccurredAt, ID: last.ID}, nil
}

// accessPage writes at most n rows of the access log after the position
// after and returns how many it wrote and the position of the last one.
func (e *LogExport) accessPage(ctx context.Context, out *exportWriter, after *models.LogPosition, n int) (int, *models.LogPosition, error) {
	rows, err := models.QueryAccessLogs(ctx, e.s.db, e.filter.access(), after, n)
	if err != nil || len(rows) == 0 {
		return 0, after, err
	}
	for _, l := range rows {
		out.row(accessExportColumns, e.accessExportRow(l))
	}
	last := rows[len(rows)-1]
	return len(rows), &models.LogPosition{OccurredAt: last.OccurredAt, ID: last.ID}, nil
}

// exportWriter writes the rows of an export in CSV or JSON and keeps the
// first write error.
type exportWriter struct {
	w    *bufio.Writer
	csv  bool
	rows int
	err  error
}

// write writes s unless an earlier write failed.
func (x *exportWriter) write(s string) {
	if x.err == nil {
		_, x.err = x.w.WriteString(s)
	}
}

// start writes the beginning of the export: the BOM and the column names
// of CSV, or "[" of JSON.
func (x *exportWriter) start(columns []string) {
	if !x.csv {
		x.write("[")
		return
	}
	x.write("\ufeff")
	values := make([]exportValue, len(columns))
	for i, c := range columns {
		values[i] = textValue(c)
	}
	x.csvLine(values)
}

// end writes the end of the export: "]" and a line end of JSON.
func (x *exportWriter) end() {
	if !x.csv {
		x.write("]\n")
	}
}

// row writes one row of values under columns.
func (x *exportWriter) row(columns []string, values []exportValue) {
	if x.csv {
		x.csvLine(values)
		return
	}
	raw, err := jsonRow(columns, values)
	if err != nil && x.err == nil {
		x.err = err
	}
	if x.rows > 0 {
		x.write(",")
	}
	x.write(string(raw))
	x.rows++
}

// jsonRow returns values as one JSON object with the members columns in
// order.
func jsonRow(columns []string, values []exportValue) ([]byte, error) {
	var buf bytes.Buffer
	enc := jsontext.NewEncoder(&buf)
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	for i, c := range columns {
		if err := enc.WriteToken(jsontext.String(c)); err != nil {
			return nil, err
		}
		if err := json.MarshalEncode(enc, values[i].value); err != nil {
			return nil, err
		}
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// csvLine writes values as one CSV line.
func (x *exportWriter) csvLine(values []exportValue) {
	var b strings.Builder
	for i, v := range values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(csvField(v.text))
	}
	b.WriteString("\r\n")
	x.write(b.String())
}

// csvField returns s as one quoted CSV field: quotes doubled, and a leading
// ' added before =, +, -, @, a tab or a CR at the start so that spreadsheet
// programs do not read it as a formula.
func csvField(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		s = "'" + s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// PurgeResult is the answer of DELETE /logs/{kind}: the number of deleted
// rows.
type PurgeResult struct {
	Deleted int64 `json:"deleted"`
}

// Purge deletes the rows of the log of kind that occurred before before (a
// critical operation), which must be at least MinLogPurgeDays days before
// now (validation_failed, field before, out_of_range, limit
// MinLogPurgeDays). The rows are deleted in transactions of
// ExpiryBatchRows rows, then logs.delete (kind, before and count) is
// recorded and the WAL truncated. Admins only.
func (s *Logs) Purge(ctx context.Context, actor *Actor, kind string, before time.Time) (PurgeResult, error) {
	if err := RequireAdmin(actor); err != nil {
		return PurgeResult{}, err
	}
	var del func(context.Context, models.Querier, int64, int) (int64, error)
	switch kind {
	case LogKindAudit:
		del = models.DeleteAuditLogs
	case LogKindAccess:
		del = models.DeleteAccessLogs
	default:
		return PurgeResult{}, Invalid(Field("kind", RuleInvalidFormat))
	}
	cutoff := before.Unix()
	if cutoff > s.now().Unix()-MinLogPurgeDays*secondsPerDay {
		return PurgeResult{}, Invalid(FieldLimit("before", RuleOutOfRange, MinLogPurgeDays))
	}
	if err := s.users.requireReauth(ctx, actor, nil); err != nil {
		return PurgeResult{}, err
	}
	n, err := inBatches(ctx, s.db, func(tx *sql.Tx) (int64, error) {
		return del(ctx, tx, cutoff-1, ExpiryBatchRows)
	})
	if err != nil {
		return PurgeResult{}, err
	}
	details := map[string]any{"kind": kind, "before": utcTime(cutoff).String(), "count": n}
	if err := s.audit.Record(ctx, s.db, actor, AuditEvent{Action: ActionLogsDelete, Details: details}); err != nil {
		return PurgeResult{}, err
	}
	if n > 0 {
		truncateWAL(ctx, s.db, sleepCtx)
	}
	return PurgeResult{Deleted: n}, nil
}

// PrivacyRequest is the body of POST /logs/access/anonymize and
// /logs/access/delete: the period (both included), at least one of ip,
// file_id and file_request_id, the access log events, how the IPs are
// handled (ip_mode none or truncated, none when absent), dry_run, and the
// re-authentication of an API key.
type PrivacyRequest struct {
	From          *i18n.UTCTime `json:"from"`
	To            *i18n.UTCTime `json:"to"`
	IP            string        `json:"ip,omitzero"`
	FileID        int64         `json:"file_id,omitzero"`
	FileRequestID int64         `json:"file_request_id,omitzero"`
	Events        []string      `json:"events,omitzero"`
	IPMode        string        `json:"ip_mode,omitzero"`
	DryRun        bool          `json:"dry_run,omitzero"`
	Reauth        *Reauth       `json:"reauth,omitzero"`
}

// PrivacyMatched is the number of rows of each table that a privacy
// operation changes, or with dry_run would change.
type PrivacyMatched struct {
	AccessLogs     int64 `json:"access_logs"`
	AuditLogs      int64 `json:"audit_logs"`
	UploadSessions int64 `json:"upload_sessions"`
}

// PrivacyResult is the answer of the privacy operations.
type PrivacyResult struct {
	Matched PrivacyMatched `json:"matched"`
}

// privacyScope is a checked PrivacyRequest.
type privacyScope struct {
	filter   logFilter
	from, to int64
	truncate bool
	mode     string
}

// checkPrivacy validates in: from and to are required (to not before from),
// one of ip, file_id and file_request_id is required, ids are positive and
// ip_mode is none or truncated.
func checkPrivacy(in PrivacyRequest) (privacyScope, error) {
	var errs []FieldError
	if in.From == nil {
		errs = append(errs, Field("from", RuleRequired))
	}
	if in.To == nil {
		errs = append(errs, Field("to", RuleRequired))
	}
	sc := privacyScope{mode: in.IPMode}
	if in.From != nil && in.To != nil {
		sc.from, sc.to = in.From.Time().Unix(), in.To.Time().Unix()
		if sc.from > sc.to {
			errs = append(errs, Field("to", RuleOutOfRange))
		}
	}
	if in.IP == "" && in.FileID == 0 && in.FileRequestID == 0 {
		errs = append(errs, Field("ip", RuleRequired))
	}
	if in.FileID < 0 {
		errs = append(errs, Field("file_id", RuleInvalidFormat))
	}
	if in.FileRequestID < 0 {
		errs = append(errs, Field("file_request_id", RuleInvalidFormat))
	}
	switch in.IPMode {
	case "":
		sc.mode = settings.IPModeNone
	case settings.IPModeNone, settings.IPModeTruncated:
	default:
		errs = append(errs, Field("ip_mode", RuleInvalidFormat))
	}
	sc.truncate = sc.mode == settings.IPModeTruncated
	sc.filter = logFilter{from: &sc.from, to: &sc.to, fileID: in.FileID, fileRequestID: in.FileRequestID}
	sc.filter.events = checkEvents(in.Events, "events", &errs)
	if in.IP != "" {
		p, ok := ParseIPFilter(in.IP)
		if !ok {
			errs = append(errs, Field("ip", RuleInvalidFormat))
		}
		sc.filter.ip = &p
	}
	if len(errs) > 0 {
		return privacyScope{}, Invalid(errs...)
	}
	return sc, nil
}

// ipAudit returns the conditions on audit_logs of a privacy operation with
// an IP: the IP and the period.
func (sc privacyScope) ipAudit() models.AuditLogFilter {
	return models.AuditLogFilter{From: &sc.from, To: &sc.to, IP: sc.filter.ip}
}

// count returns the rows that the operation would change: the access_logs
// rows to delete (del) or whose IP changes, and with an IP the audit_logs
// and upload_sessions rows whose IP changes.
func (sc privacyScope) count(ctx context.Context, q models.Querier, del bool) (PrivacyMatched, error) {
	var m PrivacyMatched
	var err error
	if del {
		m.AccessLogs, err = models.CountAccessLogs(ctx, q, sc.filter.access())
	} else {
		m.AccessLogs, err = models.CountAccessLogIPs(ctx, q, sc.filter.access(), sc.truncate)
	}
	if err != nil || sc.filter.ip == nil {
		return m, err
	}
	if m.AuditLogs, err = models.CountAuditLogIPs(ctx, q, sc.ipAudit(), sc.truncate); err != nil {
		return m, err
	}
	m.UploadSessions, err = models.CountUploaderIPs(ctx, q, *sc.filter.ip, sc.from, sc.to, sc.truncate)
	return m, err
}

// apply runs the operation and returns the rows it changed: deletes the
// matching access_logs rows (del) or removes or truncates their IPs, and
// with an IP removes or truncates the IPs of the matching audit_logs rows
// (period by occurred_at) and upload_sessions rows (period by created_at).
func (sc privacyScope) apply(ctx context.Context, q models.Querier, del bool) (PrivacyMatched, error) {
	var m PrivacyMatched
	var err error
	if del {
		m.AccessLogs, err = models.DeleteMatchingAccessLogs(ctx, q, sc.filter.access())
	} else {
		m.AccessLogs, err = models.AnonymizeAccessLogIPs(ctx, q, sc.filter.access(), sc.truncate)
	}
	if err != nil || sc.filter.ip == nil {
		return m, err
	}
	if m.AuditLogs, err = models.AnonymizeAuditLogIPs(ctx, q, sc.ipAudit(), sc.truncate); err != nil {
		return m, err
	}
	m.UploadSessions, err = models.AnonymizeUploaderIPs(ctx, q, *sc.filter.ip, sc.from, sc.to, sc.truncate)
	return m, err
}

// AnonymizeAccess removes or truncates (ip_mode) the IPs and User-Agents of
// the access_logs rows that in selects and, with an IP, of the audit_logs
// and upload_sessions rows of the same IP and period (privacyOp).
func (s *Logs) AnonymizeAccess(ctx context.Context, actor *Actor, in PrivacyRequest) (PrivacyResult, error) {
	return s.privacyOp(ctx, actor, in, false)
}

// DeleteAccess deletes the access_logs rows that in selects and, with an
// IP, removes or truncates (ip_mode) the IPs of the audit_logs and
// upload_sessions rows of the same IP and period (privacyOp).
func (s *Logs) DeleteAccess(ctx context.Context, actor *Actor, in PrivacyRequest) (PrivacyResult, error) {
	return s.privacyOp(ctx, actor, in, true)
}

// privacyOp runs a privacy operation (a critical operation): with dry_run
// it only counts the rows, without re-authentication; otherwise it changes
// them in one transaction with logs.anonymize (operation, ip_mode, the
// conditions with the IP as ipFilterSet, and the counts), then truncates
// the WAL. Admins only.
func (s *Logs) privacyOp(ctx context.Context, actor *Actor, in PrivacyRequest, del bool) (PrivacyResult, error) {
	if err := RequireAdmin(actor); err != nil {
		return PrivacyResult{}, err
	}
	sc, err := checkPrivacy(in)
	if err != nil {
		return PrivacyResult{}, err
	}
	if in.DryRun {
		m, err := sc.count(ctx, s.db, del)
		return PrivacyResult{Matched: m}, err
	}
	if err := s.users.requireReauth(ctx, actor, in.Reauth); err != nil {
		return PrivacyResult{}, err
	}
	var m PrivacyMatched
	err = s.audit.inTx(ctx, s.db, func(tx *sql.Tx, audit *auditBatch) error {
		if err := requireAdminIn(ctx, tx, actor); err != nil {
			return err
		}
		if m, err = sc.apply(ctx, tx, del); err != nil {
			return err
		}
		op := privacyAnonymize
		if del {
			op = privacyDelete
		}
		return audit.add(ctx, tx, actor, AuditEvent{Action: ActionLogsAnonymize, Details: map[string]any{
			"operation": op, "ip_mode": sc.mode, "conditions": sc.filter.details(), "matched": m,
		}})
	})
	if err != nil {
		return PrivacyResult{}, err
	}
	if m.AccessLogs+m.AuditLogs+m.UploadSessions > 0 {
		truncateWAL(ctx, s.db, sleepCtx)
	}
	return PrivacyResult{Matched: m}, nil
}

// anonymizeExisting applies the IP mode mode to the IPs that the database
// holds: none removes the IPs and User-Agents of access_logs, audit_logs,
// sessions and upload_sessions, truncated replaces their full IPs by the
// truncated networks, and full changes nothing. The run is recorded as
// logs.anonymize (operation apply_ip_mode, ip_mode and the changed rows by
// table). It returns the number of changed rows.
func anonymizeExisting(ctx context.Context, tx *sql.Tx, audit *auditBatch, actor *Actor, mode string) (int64, error) {
	if mode != settings.IPModeNone && mode != settings.IPModeTruncated {
		return 0, nil
	}
	truncate := mode == settings.IPModeTruncated
	access, err := models.AnonymizeAccessLogIPs(ctx, tx, models.AccessLogFilter{}, truncate)
	if err != nil {
		return 0, err
	}
	audits, err := models.AnonymizeAuditLogIPs(ctx, tx, models.AuditLogFilter{}, truncate)
	if err != nil {
		return 0, err
	}
	sessions, err := models.AnonymizeSessionIPs(ctx, tx, truncate)
	if err != nil {
		return 0, err
	}
	uploads, err := models.AnonymizeAllUploaderIPs(ctx, tx, truncate)
	if err != nil {
		return 0, err
	}
	err = audit.add(ctx, tx, actor, AuditEvent{Action: ActionLogsAnonymize, Details: map[string]any{
		"operation": privacyExisting, "ip_mode": mode,
		"matched": map[string]int64{
			"access_logs": access, "audit_logs": audits, "sessions": sessions, "upload_sessions": uploads,
		},
	}})
	return access + audits + sessions + uploads, err
}
