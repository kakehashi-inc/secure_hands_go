package models

import (
	"context"
	"net/netip"
)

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
	return QueryAccessLogs(ctx, q, AccessLogFilter{}, nil, limit)
}

// AccessLogFilter selects rows of access_logs; a zero field selects every
// row. From and To bound occurred_at, both included.
type AccessLogFilter struct {
	From, To      *int64
	Events        []string
	IP            *netip.Prefix
	FileID        int64
	FileRequestID int64
}

// where returns the conditions of f.
func (f AccessLogFilter) where() sqlWhere {
	var w sqlWhere
	w.add("1 = 1")
	logPeriod(&w, f.From, f.To)
	if len(f.Events) > 0 {
		w.add("event IN (SELECT value FROM json_each(?))", stringsJSON(f.Events))
	}
	if f.IP != nil {
		w.addIPCondition("ip", *f.IP)
	}
	if f.FileID != 0 {
		w.add("file_id = ?", f.FileID)
	}
	if f.FileRequestID != 0 {
		w.add("file_request_id = ?", f.FileRequestID)
	}
	return w
}

// accessLogColumns are the columns that scanAccessLog reads.
const accessLogColumns = `id, occurred_at, event, file_id, file_request_id, file_name, request_title, ip, user_agent`

// scanAccessLog reads one row of accessLogColumns.
func scanAccessLog(r rowScanner) (AccessLog, error) {
	var l AccessLog
	err := r.Scan(&l.ID, &l.OccurredAt, &l.Event, &l.FileID, &l.FileRequestID, &l.FileName,
		&l.RequestTitle, &l.IP, &l.UserAgent)
	return l, err
}

// QueryAccessLogs returns at most limit rows that f selects, the newest
// first (by occurred_at, then id), after the row at after when it is not
// nil.
func QueryAccessLogs(ctx context.Context, q Querier, f AccessLogFilter, after *LogPosition, limit int) ([]AccessLog, error) {
	w := f.where()
	after.addTo(&w)
	return queryRows(ctx, q, scanAccessLog,
		`SELECT `+accessLogColumns+` FROM access_logs WHERE `+w.String()+
			` ORDER BY occurred_at DESC, id DESC LIMIT ?`, append(w.args, limit)...)
}

// CountAccessLogs returns the number of rows that f selects.
func CountAccessLogs(ctx context.Context, q Querier, f AccessLogFilter) (int64, error) {
	w := f.where()
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM access_logs WHERE `+w.String(), w.args...).Scan(&n)
	return n, err
}

// CountAccessLogIPs returns the number of rows that f selects that have an
// IP and, with onlyFull, an IP that is a full address.
func CountAccessLogIPs(ctx context.Context, q Querier, f AccessLogFilter, onlyFull bool) (int64, error) {
	w := f.where()
	addIPPresence(&w, "ip", onlyFull)
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM access_logs WHERE `+w.String(), w.args...).Scan(&n)
	return n, err
}

// AnonymizeAccessLogIPs removes the IP and the User-Agent of the rows that
// f selects (truncate false), or replaces their full IPs by the truncated
// network (truncate true), and returns how many rows it changed.
func AnonymizeAccessLogIPs(ctx context.Context, q Querier, f AccessLogFilter, truncate bool) (int64, error) {
	w := f.where()
	addIPPresence(&w, "ip", truncate)
	set := "ip = NULL, user_agent = NULL"
	if truncate {
		set = "ip = sh_ip_truncate(ip)"
	}
	return execAffected(ctx, q, `UPDATE access_logs SET `+set+` WHERE `+w.String(), w.args...)
}

// DeleteMatchingAccessLogs deletes the rows that f selects and returns how
// many it deleted.
func DeleteMatchingAccessLogs(ctx context.Context, q Querier, f AccessLogFilter) (int64, error) {
	w := f.where()
	return execAffected(ctx, q, `DELETE FROM access_logs WHERE `+w.String(), w.args...)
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
