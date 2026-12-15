// Package models holds one file per database table: the row structure and
// the basic reads and writes of the table. This file holds the parts shared
// by every table.
package models

import (
	"context"
	"database/sql"
	"errors"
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

// scanBytes scans a single BLOB column.
func scanBytes(r rowScanner) ([]byte, error) {
	var v []byte
	err := r.Scan(&v)
	return v, err
}
