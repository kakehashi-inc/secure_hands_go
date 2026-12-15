package models

import "context"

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
	return queryRows(ctx, q, func(r rowScanner) (AuditLog, error) {
		var l AuditLog
		err := r.Scan(&l.ID, &l.OccurredAt, &l.ActorType, &l.ActorUserID, &l.ActorName, &l.APIKeyID,
			&l.APIKeyPrefix, &l.Action, &l.TargetType, &l.TargetID, &l.Result, &l.IP, &l.UserAgent,
			&l.Details)
		return l, err
	}, `SELECT id, occurred_at, actor_type, actor_user_id, actor_name, api_key_id, api_key_prefix,
	           action, target_type, target_id, result, ip, user_agent, details
	      FROM audit_logs ORDER BY occurred_at DESC, id DESC LIMIT ?`, limit)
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
