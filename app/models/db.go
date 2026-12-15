// Package models holds one file per database table: the row structure and
// the basic reads and writes of the table. This file holds the parts shared
// by every table.
package models

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Querier is the part of *sql.DB, *sql.Tx and *sql.Conn that the model
// functions use, so that the same function runs inside or outside a
// transaction.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// rowScanner is *sql.Row or *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// Reasons given by the schema triggers when they reject a statement.
const (
	ReasonSystemStateUndeletable    = "system_state_undeletable"
	ReasonUserUndeletable           = "user_undeletable"
	ReasonLastActiveAdmin           = "last_active_admin"
	ReasonUserDeletionFinal         = "user_deletion_final"
	ReasonUserAnonymizationFinal    = "user_anonymization_final"
	ReasonUserDeleted               = "user_deleted"
	ReasonViewRequiredByManage      = "view_required_by_manage"
	ReasonRowKeyImmutable           = "row_key_immutable"
	ReasonGroupUndeletable          = "group_undeletable"
	ReasonGroupDeletionFinal        = "group_deletion_final"
	ReasonGroupInUse                = "group_in_use"
	ReasonGroupDeleted              = "group_deleted"
	ReasonGroupKeyMismatch          = "group_key_mismatch"
	ReasonGroupKeyRetired           = "group_key_retired"
	ReasonNotGroupMember            = "not_group_member"
	ReasonOwnerCannotBeMember       = "owner_cannot_be_member"
	ReasonStorageBackendImmutable   = "storage_backend_immutable"
	ReasonStorageBackendUndeletable = "storage_backend_undeletable"
	ReasonBlobReferenced            = "blob_referenced"
	ReasonSizeMismatch              = "size_mismatch"
)

// foreignKeyFailure is the message SQLite gives for a foreign key failure.
const foreignKeyFailure = "FOREIGN KEY constraint failed"

// triggerReasons lists every reason a schema trigger gives.
var triggerReasons = []string{
	ReasonSystemStateUndeletable, ReasonUserUndeletable, ReasonLastActiveAdmin,
	ReasonUserDeletionFinal, ReasonUserAnonymizationFinal, ReasonUserDeleted,
	ReasonViewRequiredByManage, ReasonRowKeyImmutable, ReasonGroupUndeletable,
	ReasonGroupDeletionFinal, ReasonGroupInUse, ReasonGroupDeleted,
	ReasonGroupKeyMismatch, ReasonGroupKeyRetired, ReasonNotGroupMember,
	ReasonOwnerCannotBeMember, ReasonStorageBackendImmutable,
	ReasonStorageBackendUndeletable, ReasonBlobReferenced, ReasonSizeMismatch,
}

// TriggerReason returns the reason a schema trigger gave for rejecting the
// statement that returned err, or "" when err is not such a rejection.
func TriggerReason(err error) string {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_CONSTRAINT_TRIGGER {
		return ""
	}
	msg := sqliteErr.Error()
	for _, reason := range triggerReasons {
		if strings.Contains(msg, ": "+reason+" (") {
			return reason
		}
	}
	return ""
}

// ErrWriteBusy is the failure of a write that did not get its turn among
// the writes of its connection pool within the busy timeout.
var ErrWriteBusy = errors.New("database is locked: no turn to write within the busy timeout")

// IsBusy reports whether err is ErrWriteBusy, or SQLITE_BUSY or one of its
// extended codes: the database stayed locked by another connection for the
// busy timeout.
func IsBusy(err error) bool {
	return errors.Is(err, ErrWriteBusy) || sqliteCode(err)&0xff == sqlite3.SQLITE_BUSY
}

// IsCheckViolation reports whether err is the failure of a CHECK constraint.
func IsCheckViolation(err error) bool {
	return sqliteCode(err) == sqlite3.SQLITE_CONSTRAINT_CHECK
}

// IsUniqueViolation reports whether err is the failure of a UNIQUE or
// PRIMARY KEY constraint.
func IsUniqueViolation(err error) bool {
	code := sqliteCode(err)
	return code == sqlite3.SQLITE_CONSTRAINT_UNIQUE || code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
}

// IsForeignKeyViolation reports whether err is the failure of a foreign key
// constraint. SQLite reports an ON DELETE RESTRICT failure with the trigger
// result code, so that code counts when the message names a foreign key.
func IsForeignKeyViolation(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() {
	case sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY:
		return true
	case sqlite3.SQLITE_CONSTRAINT_TRIGGER:
		return strings.Contains(sqliteErr.Error(), foreignKeyFailure)
	}
	return false
}

// sqliteCode returns the extended SQLite result code carried by err, or 0.
func sqliteCode(err error) int {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code()
	}
	return 0
}

// queryRows runs query and returns every row converted by scan.
func queryRows[T any](ctx context.Context, q Querier, scan func(rowScanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// queryIDs runs a statement that returns one integer column per row and
// collects the values.
func queryIDs(ctx context.Context, q Querier, query string, args ...any) ([]int64, error) {
	return queryRows(ctx, q, func(r rowScanner) (int64, error) {
		var id int64
		err := r.Scan(&id)
		return id, err
	}, query, args...)
}

// queryCounts runs a statement that returns an id and a number per row and
// collects them by id.
func queryCounts(ctx context.Context, q Querier, query string, args ...any) (map[int64]int64, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// insertRow runs an INSERT statement and returns the rowid of the new row.
func insertRow(ctx context.Context, q Querier, query string, args ...any) (int64, error) {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// execAffected runs a statement and returns the number of rows it changed.
func execAffected(ctx context.Context, q Querier, query string, args ...any) (int64, error) {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// oldestAt runs query, which selects at most one integer, and returns it, or
// nil when there is no row.
func oldestAt(ctx context.Context, q Querier, query string) (*int64, error) {
	var v int64
	err := q.QueryRowContext(ctx, query).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// scanInt64 scans a single integer column.
func scanInt64(r rowScanner) (int64, error) {
	var v int64
	err := r.Scan(&v)
	return v, err
}

// prefixColumns returns the comma-separated column list columns with each
// name qualified by prefix (such as "g.").
func prefixColumns(prefix, columns string) string {
	names := strings.Split(columns, ",")
	for i, name := range names {
		names[i] = prefix + strings.TrimSpace(name)
	}
	return strings.Join(names, ", ")
}

// int64sJSON returns ids as a JSON array, the argument of json_each in
// statements that take a list of ids.
func int64sJSON(ids []int64) string {
	b := make([]byte, 0, 2+len(ids)*8)
	b = append(b, '[')
	for i, id := range ids {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, id, 10)
	}
	return string(append(b, ']'))
}

// scanString scans a single TEXT column.
func scanString(r rowScanner) (string, error) {
	var v string
	err := r.Scan(&v)
	return v, err
}

// scanBytes scans a single BLOB column.
func scanBytes(r rowScanner) ([]byte, error) {
	var v []byte
	err := r.Scan(&v)
	return v, err
}

// SealedValue is an encrypted value of one row: the id of the row and the
// value (generation, nonce, ciphertext and tag).
type SealedValue struct {
	ID    int64
	Value []byte
}

func scanSealedValue(r rowScanner) (SealedValue, error) {
	var v SealedValue
	err := r.Scan(&v.ID, &v.Value)
	return v, err
}

// stringsJSON returns values as a JSON array, for json_each.
func stringsJSON(values []string) string {
	if values == nil {
		values = []string{}
	}
	b, _ := json.Marshal(values)
	return string(b)
}

// IntegrityCheck runs PRAGMA integrity_check and returns its lines: "ok"
// alone when the database is intact.
func IntegrityCheck(ctx context.Context, q Querier) ([]string, error) {
	return queryRows(ctx, q, scanString, `PRAGMA integrity_check`)
}

// ForeignKeyViolation is a row whose foreign key names no row: the table
// and the rowid of the row, and the table it refers to.
type ForeignKeyViolation struct {
	Table  string
	RowID  *int64
	Parent string
}

// ForeignKeyCheck runs PRAGMA foreign_key_check and returns the rows whose
// foreign keys name no row.
func ForeignKeyCheck(ctx context.Context, q Querier) ([]ForeignKeyViolation, error) {
	return queryRows(ctx, q, func(r rowScanner) (ForeignKeyViolation, error) {
		var v ForeignKeyViolation
		var fkid int64
		err := r.Scan(&v.Table, &v.RowID, &v.Parent, &fkid)
		return v, err
	}, `PRAGMA foreign_key_check`)
}
