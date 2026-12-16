package models

import (
	"context"
	"net/netip"
)

// Actor types of audit_logs.actor_type.
const (
	ActorUser      = "user"
	ActorAPIKey    = "api_key"
	ActorCLILocal  = "cli_local"
	ActorSystem    = "system"
	ActorAnonymous = "anonymous"
)

// Results of audit_logs.result.
const (
	ResultSuccess = "success"
	ResultFailure = "failure"
)

// AuditLog is one row of audit_logs: one administrative operation.
type AuditLog struct {
	ID           int64
	OccurredAt   int64
	ActorType    string
	ActorUserID  *int64
	ActorName    *string // the e-mail address of the actor when recorded
	APIKeyID     *int64
	APIKeyPrefix *string
	Action       string
	TargetType   *string
	TargetID     *int64
	Result       string
	IP           *string
	UserAgent    *string
	Details      string // JSON object
}

// InsertAuditLog adds l and sets l.ID. An empty Details is stored as "{}".
func InsertAuditLog(ctx context.Context, q Querier, l *AuditLog) error {
	if l.Details == "" {
		l.Details = "{}"
	}
	id, err := insertRow(ctx, q,
		`INSERT INTO audit_logs (occurred_at, actor_type, actor_user_id, actor_name, api_key_id,
		     api_key_prefix, action, target_type, target_id, result, ip, user_agent, details)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.OccurredAt, l.ActorType, l.ActorUserID, l.ActorName, l.APIKeyID, l.APIKeyPrefix, l.Action,
		l.TargetType, l.TargetID, l.Result, l.IP, l.UserAgent, l.Details)
	if err != nil {
		return err
	}
	l.ID = id
	return nil
}

// ListAuditLogs returns at most limit rows, the newest first.
func ListAuditLogs(ctx context.Context, q Querier, limit int) ([]AuditLog, error) {
	return QueryAuditLogs(ctx, q, AuditLogFilter{}, nil, limit)
}

// AuditLogFilter selects rows of audit_logs; a zero field selects every
// row. From and To bound occurred_at, both included. FileID and
// FileRequestID select the rows whose target is that file or link.
type AuditLogFilter struct {
	From, To      *int64
	Actions       []string
	IP            *netip.Prefix
	FileID        int64
	FileRequestID int64
	Result        string
	ActorUserID   int64
	TargetType    string
	TargetID      int64
}

// where returns the conditions of f.
func (f AuditLogFilter) where() sqlWhere {
	var w sqlWhere
	w.add("1 = 1")
	logPeriod(&w, f.From, f.To)
	if len(f.Actions) > 0 {
		w.add("action IN (SELECT value FROM json_each(?))", stringsJSON(f.Actions))
	}
	if f.IP != nil {
		w.addIPCondition("ip", *f.IP)
	}
	if f.FileID != 0 {
		w.add("target_type = 'file' AND target_id = ?", f.FileID)
	}
	if f.FileRequestID != 0 {
		w.add("target_type = 'file_request' AND target_id = ?", f.FileRequestID)
	}
	if f.Result != "" {
		w.add("result = ?", f.Result)
	}
	if f.ActorUserID != 0 {
		w.add("actor_user_id = ?", f.ActorUserID)
	}
	if f.TargetType != "" {
		w.add("target_type = ?", f.TargetType)
	}
	if f.TargetID != 0 {
		w.add("target_id = ?", f.TargetID)
	}
	return w
}

// auditLogColumns are the columns that scanAuditLog reads.
const auditLogColumns = `id, occurred_at, actor_type, actor_user_id, actor_name, api_key_id, api_key_prefix,
	action, target_type, target_id, result, ip, user_agent, details`

// scanAuditLog reads one row of auditLogColumns.
func scanAuditLog(r rowScanner) (AuditLog, error) {
	var l AuditLog
	err := r.Scan(&l.ID, &l.OccurredAt, &l.ActorType, &l.ActorUserID, &l.ActorName, &l.APIKeyID,
		&l.APIKeyPrefix, &l.Action, &l.TargetType, &l.TargetID, &l.Result, &l.IP, &l.UserAgent, &l.Details)
	return l, err
}

// QueryAuditLogs returns at most limit rows that f selects, the newest
// first (by occurred_at, then id), after the row at after when it is not
// nil.
func QueryAuditLogs(ctx context.Context, q Querier, f AuditLogFilter, after *LogPosition, limit int) ([]AuditLog, error) {
	w := f.where()
	after.addTo(&w)
	return queryRows(ctx, q, scanAuditLog,
		`SELECT `+auditLogColumns+` FROM audit_logs WHERE `+w.String()+
			` ORDER BY occurred_at DESC, id DESC LIMIT ?`, append(w.args, limit)...)
}

// CountAuditLogs returns the number of rows that f selects.
func CountAuditLogs(ctx context.Context, q Querier, f AuditLogFilter) (int64, error) {
	w := f.where()
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE `+w.String(), w.args...).Scan(&n)
	return n, err
}

// CountAuditLogIPs returns the number of rows that f selects that have an
// IP and, with onlyFull, an IP that is a full address.
func CountAuditLogIPs(ctx context.Context, q Querier, f AuditLogFilter, onlyFull bool) (int64, error) {
	w := f.where()
	addIPPresence(&w, "ip", onlyFull)
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE `+w.String(), w.args...).Scan(&n)
	return n, err
}

// AnonymizeAuditLogIPs removes the IP and the User-Agent of the rows that f
// selects (truncate false), or replaces their full IPs by the truncated
// network (truncate true), and returns how many rows it changed.
func AnonymizeAuditLogIPs(ctx context.Context, q Querier, f AuditLogFilter, truncate bool) (int64, error) {
	w := f.where()
	addIPPresence(&w, "ip", truncate)
	set := "ip = NULL, user_agent = NULL"
	if truncate {
		set = "ip = sh_ip_truncate(ip)"
	}
	return execAffected(ctx, q, `UPDATE audit_logs SET `+set+` WHERE `+w.String(), w.args...)
}

// AnonymizeAuditLogsOfUser sets actor_name to "deleted-<id>" on the rows of
// the actor userID and removes the IP and the User-Agent of those rows and
// of the rows of anonymous actors that target the user userID (such as
// failed logins and password reset requests for the user).
func AnonymizeAuditLogsOfUser(ctx context.Context, q Querier, userID int64) error {
	if _, err := q.ExecContext(ctx,
		`UPDATE audit_logs SET actor_name = 'deleted-' || actor_user_id, ip = NULL, user_agent = NULL
		  WHERE actor_user_id = ?`, userID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx,
		`UPDATE audit_logs SET ip = NULL, user_agent = NULL
		  WHERE target_type = 'user' AND target_id = ? AND actor_type = 'anonymous' AND ip IS NOT NULL`, userID)
	return err
}

// OldestAuditLogAt returns the earliest occurred_at of audit_logs, or nil
// when the table is empty.
func OldestAuditLogAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT occurred_at FROM audit_logs ORDER BY occurred_at LIMIT 1`)
}

// OldestAuditLogIPAt returns the earliest occurred_at of the audit_logs rows
// that have an IP, or nil when there are none.
func OldestAuditLogIPAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT occurred_at FROM audit_logs WHERE ip IS NOT NULL ORDER BY occurred_at LIMIT 1`)
}

// ClearAuditLogIPs sets ip and user_agent to NULL on at most limit rows, the
// oldest first, that have an IP and occurred at or before cutoff, and returns
// how many rows it changed.
func ClearAuditLogIPs(ctx context.Context, q Querier, cutoff int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE audit_logs SET ip = NULL, user_agent = NULL
		  WHERE id IN (SELECT id FROM audit_logs
		                WHERE ip IS NOT NULL AND occurred_at <= ? ORDER BY occurred_at LIMIT ?)`,
		cutoff, limit)
}

// DeleteAuditLogs deletes at most limit rows, the oldest first, that occurred
// at or before cutoff, and returns how many rows it deleted.
func DeleteAuditLogs(ctx context.Context, q Querier, cutoff int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM audit_logs
		  WHERE id IN (SELECT id FROM audit_logs WHERE occurred_at <= ? ORDER BY occurred_at LIMIT ?)`,
		cutoff, limit)
}
