package models

import "context"

// Events of access_logs.event.
const (
	EventFileDownload           = "file.download"
	EventFileDownloadRedirected = "file.download_redirected"
	EventFileUnlockFailed       = "file.unlock_failed"
	EventRequestUnlockFailed    = "request.unlock_failed"
	EventRequestUploadCompleted = "request.upload_completed"
)

// AccessLog is one row of access_logs: one event of the public routes.
type AccessLog struct {
	ID            int64
	OccurredAt    int64
	Event         string
	FileID        *int64
	FileRequestID *int64
	FileName      *string // nil for end-to-end encrypted files
	RequestTitle  *string
	IP            *string
	UserAgent     *string
}

// InsertAccessLog adds l and sets l.ID.
func InsertAccessLog(ctx context.Context, q Querier, l *AccessLog) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO access_logs (occurred_at, event, file_id, file_request_id, file_name,
		     request_title, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		l.OccurredAt, l.Event, l.FileID, l.FileRequestID, l.FileName, l.RequestTitle, l.IP, l.UserAgent)
	if err != nil {
		return err
	}
	l.ID = id
	return nil
}

// ListAccessLogs returns at most limit rows, the newest first.
func ListAccessLogs(ctx context.Context, q Querier, limit int) ([]AccessLog, error) {
	return queryRows(ctx, q, func(r rowScanner) (AccessLog, error) {
		var l AccessLog
		err := r.Scan(&l.ID, &l.OccurredAt, &l.Event, &l.FileID, &l.FileRequestID, &l.FileName,
			&l.RequestTitle, &l.IP, &l.UserAgent)
		return l, err
	}, `SELECT id, occurred_at, event, file_id, file_request_id, file_name, request_title, ip, user_agent
	      FROM access_logs ORDER BY occurred_at DESC, id DESC LIMIT ?`, limit)
}

// OldestAccessLogAt returns the earliest occurred_at of access_logs, or nil
// when the table is empty.
func OldestAccessLogAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q, `SELECT occurred_at FROM access_logs ORDER BY occurred_at LIMIT 1`)
}

// OldestAccessLogIPAt returns the earliest occurred_at of the access_logs
// rows that have an IP, or nil when there are none.
func OldestAccessLogIPAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT occurred_at FROM access_logs WHERE ip IS NOT NULL ORDER BY occurred_at LIMIT 1`)
}

// ClearAccessLogIPs sets ip and user_agent to NULL on at most limit rows,
// the oldest first, that have an IP and occurred at or before cutoff, and
// returns how many rows it changed.
func ClearAccessLogIPs(ctx context.Context, q Querier, cutoff int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE access_logs SET ip = NULL, user_agent = NULL
		  WHERE id IN (SELECT id FROM access_logs
		                WHERE ip IS NOT NULL AND occurred_at <= ? ORDER BY occurred_at LIMIT ?)`,
		cutoff, limit)
}

// DeleteAccessLogs deletes at most limit rows, the oldest first, that
// occurred at or before cutoff, and returns how many rows it deleted.
func DeleteAccessLogs(ctx context.Context, q Querier, cutoff int64, limit int) (int64, error) {
	return execAffected(ctx, q,
		`DELETE FROM access_logs
		  WHERE id IN (SELECT id FROM access_logs WHERE occurred_at <= ? ORDER BY occurred_at LIMIT ?)`,
		cutoff, limit)
}
