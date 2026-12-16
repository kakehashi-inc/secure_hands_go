package models

import (
	"context"
	"fmt"
	"slices"
	"strconv"
)

// FileRequest is one row of file_requests: a link through which anyone who
// knows the URL can upload files. The owner is a user (OwnerUserID), a group
// (OwnerGroupID) or the shared area (both nil).
type FileRequest struct {
	ID                  int64
	RequestToken        string // 26 characters of [a-z2-7]
	OwnerUserID         *int64
	OwnerGroupID        *int64
	SharedByUserID      *int64
	CreatedByUserID     *int64 // nil when created by the CLI in local mode
	E2ERekeySuggestedAt *int64
	Title               string
	Note                string
	PasswordHash        *string
	PasswordVersion     int64
	ServerEncryption    bool
	E2E                 bool
	ExpiresAt           *int64
	MaxFiles            *int64
	MaxFileBytes        *int64
	RowVersion          int64
	CreatedAt           int64
	UpdatedAt           int64
	DeletedAt           *int64
	DeletedByUserID     *int64
}

const fileRequestColumns = `id, request_token, owner_user_id, owner_group_id, shared_by_user_id,
	created_by_user_id, e2e_rekey_suggested_at, title, note, password_hash, password_version,
	server_encryption, e2e, expires_at, max_files, max_file_bytes, row_version, created_at,
	updated_at, deleted_at, deleted_by_user_id`

func scanFileRequest(r rowScanner) (FileRequest, error) {
	var f FileRequest
	err := r.Scan(&f.ID, &f.RequestToken, &f.OwnerUserID, &f.OwnerGroupID, &f.SharedByUserID,
		&f.CreatedByUserID, &f.E2ERekeySuggestedAt, &f.Title, &f.Note, &f.PasswordHash,
		&f.PasswordVersion, &f.ServerEncryption, &f.E2E, &f.ExpiresAt, &f.MaxFiles, &f.MaxFileBytes,
		&f.RowVersion, &f.CreatedAt, &f.UpdatedAt, &f.DeletedAt, &f.DeletedByUserID)
	return f, err
}

// InsertFileRequest adds f and sets f.ID and f.RowVersion.
func InsertFileRequest(ctx context.Context, q Querier, f *FileRequest) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO file_requests (request_token, owner_user_id, owner_group_id, shared_by_user_id,
		     created_by_user_id, e2e_rekey_suggested_at, title, note, password_hash, password_version,
		     server_encryption, e2e, expires_at, max_files, max_file_bytes, created_at, updated_at,
		     deleted_at, deleted_by_user_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.RequestToken, f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID, f.CreatedByUserID,
		f.E2ERekeySuggestedAt, f.Title, f.Note, f.PasswordHash, f.PasswordVersion,
		f.ServerEncryption, f.E2E, f.ExpiresAt, f.MaxFiles, f.MaxFileBytes, f.CreatedAt, f.UpdatedAt,
		f.DeletedAt, f.DeletedByUserID)
	if err != nil {
		return err
	}
	f.ID, f.RowVersion = id, 1
	return nil
}

// GetFileRequest returns the link with id, or sql.ErrNoRows.
func GetFileRequest(ctx context.Context, q Querier, id int64) (FileRequest, error) {
	return scanFileRequest(q.QueryRowContext(ctx,
		`SELECT `+fileRequestColumns+` FROM file_requests WHERE id = ?`, id))
}

// GetFileRequestByToken returns the link with the token, or sql.ErrNoRows.
func GetFileRequestByToken(ctx context.Context, q Querier, token string) (FileRequest, error) {
	return scanFileRequest(q.QueryRowContext(ctx,
		`SELECT `+fileRequestColumns+` FROM file_requests WHERE request_token = ?`, token))
}

// DeleteFileRequest removes the link with id together with its members and
// keys. Files and uploads that still point to the link make it fail.
func DeleteFileRequest(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM file_requests WHERE id = ?`, id)
	return err
}

// OwnsFileRequest reports whether the user, or a group the user belongs to,
// owns a link that is not deleted.
func OwnsFileRequest(ctx context.Context, q Querier, userID int64) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM file_requests
		                 WHERE deleted_at IS NULL
		                   AND (owner_user_id = ?1
		                        OR owner_group_id IN (SELECT group_id FROM group_members WHERE user_id = ?1)))`,
		userID).Scan(&ok)
	return ok, err
}

// HasRequestAccess reports whether the user has a link to work with: a link
// that is not deleted owned by the user or a group of the user, or of which
// the user is a member directly or through a group, or a received file
// without a link that is not deleted, owned by the user or a group of the
// user.
func HasRequestAccess(ctx context.Context, q Querier, userID int64) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`WITH my_groups AS (SELECT group_id FROM group_members WHERE user_id = ?1)
		 SELECT EXISTS (SELECT 1 FROM file_requests
		                 WHERE deleted_at IS NULL
		                   AND (owner_user_id = ?1 OR owner_group_id IN (SELECT group_id FROM my_groups)))
		     OR EXISTS (SELECT 1 FROM file_request_members m JOIN file_requests r ON r.id = m.file_request_id
		                 WHERE m.user_id = ?1 AND r.deleted_at IS NULL)
		     OR EXISTS (SELECT 1 FROM file_request_member_groups mg JOIN file_requests r ON r.id = mg.file_request_id
		                 WHERE mg.group_id IN (SELECT group_id FROM my_groups) AND r.deleted_at IS NULL)
		     OR EXISTS (SELECT 1 FROM files
		                 WHERE received = 1 AND file_request_id IS NULL AND deleted_at IS NULL
		                   AND (owner_user_id = ?1 OR owner_group_id IN (SELECT group_id FROM my_groups)))`,
		userID).Scan(&ok)
	return ok, err
}

// CountGroupsFileRequests returns, for each of the groups groupIDs that owns
// any, the number of links the group owns that are not deleted.
func CountGroupsFileRequests(ctx context.Context, q Querier, groupIDs []int64) (map[int64]int64, error) {
	if len(groupIDs) == 0 {
		return map[int64]int64{}, nil
	}
	return queryCounts(ctx, q,
		`SELECT owner_group_id, count(*) FROM file_requests
		  WHERE owner_group_id IN (SELECT value FROM json_each(?)) AND deleted_at IS NULL
		  GROUP BY owner_group_id`, int64sJSON(groupIDs))
}

// SuggestRekeyOfGroupRecipientLinks sets e2e_rekey_suggested_at to at on
// every link whose key, in any generation, is wrapped for the group, and
// returns how many links it changed.
func SuggestRekeyOfGroupRecipientLinks(ctx context.Context, q Querier, groupID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE file_requests SET e2e_rekey_suggested_at = ?
		  WHERE id IN (SELECT k.file_request_id FROM file_request_key_shares s
		                 JOIN file_request_keys k ON k.id = s.file_request_key_id
		                WHERE s.group_id = ? AND k.file_request_id IS NOT NULL)`, at, groupID)
}

// SuggestRekeyOfUserRecipientLinks sets e2e_rekey_suggested_at to at on
// every link whose key, in any generation, is wrapped for the user, and
// returns how many links it changed.
func SuggestRekeyOfUserRecipientLinks(ctx context.Context, q Querier, userID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE file_requests SET e2e_rekey_suggested_at = ?
		  WHERE id IN (SELECT k.file_request_id FROM file_request_key_shares s
		                 JOIN file_request_keys k ON k.id = s.file_request_key_id
		                WHERE s.user_id = ? AND k.file_request_id IS NOT NULL)`, at, userID)
}

// SuggestRekeyOfNonRecipientLinks sets e2e_rekey_suggested_at to at on the
// links whose key is wrapped for the user while the user neither owns the
// link nor is its member, and returns how many links it changed.
func SuggestRekeyOfNonRecipientLinks(ctx context.Context, q Querier, userID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE file_requests SET e2e_rekey_suggested_at = ?2 WHERE id IN (`+nonRecipientLinksSQL+`)`, userID, at)
}

// CountDeletedGroupFileRequests returns the number of the links that are not
// deleted and whose owner is a deleted group.
func CountDeletedGroupFileRequests(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_requests r JOIN groups g ON g.id = r.owner_group_id
		  WHERE r.deleted_at IS NULL AND g.deleted_at IS NOT NULL`).Scan(&n)
	return n, err
}

// UpdateFileRequest writes the changeable columns of f (token, owner, rekey
// mark, title, note, password, encryption, limits and deletion) at
// updatedAt when the row is still at f.RowVersion, and then advances
// f.RowVersion. It reports whether the row was written.
func UpdateFileRequest(ctx context.Context, q Querier, f *FileRequest, updatedAt int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE file_requests SET request_token = ?, owner_user_id = ?, owner_group_id = ?, shared_by_user_id = ?,
		     e2e_rekey_suggested_at = ?, title = ?, note = ?, password_hash = ?, password_version = ?,
		     server_encryption = ?, e2e = ?, expires_at = ?, max_files = ?, max_file_bytes = ?,
		     deleted_at = ?, deleted_by_user_id = ?, updated_at = ?, row_version = row_version + 1
		  WHERE id = ? AND row_version = ?`,
		f.RequestToken, f.OwnerUserID, f.OwnerGroupID, f.SharedByUserID, f.E2ERekeySuggestedAt, f.Title, f.Note,
		f.PasswordHash, f.PasswordVersion, f.ServerEncryption, f.E2E, f.ExpiresAt, f.MaxFiles, f.MaxFileBytes,
		f.DeletedAt, f.DeletedByUserID, updatedAt, f.ID, f.RowVersion)
	if err != nil || n == 0 {
		return false, err
	}
	f.RowVersion++
	f.UpdatedAt = updatedAt
	return true, nil
}

// IsFileRequestMember reports whether the user, directly or through one of
// groupIDs, is a member of the link.
func IsFileRequestMember(ctx context.Context, q Querier, fileRequestID, userID int64, groupIDs []int64) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM file_request_members WHERE file_request_id = ?1 AND user_id = ?2)
		     OR EXISTS (SELECT 1 FROM file_request_member_groups
		                 WHERE file_request_id = ?1 AND group_id IN (SELECT value FROM json_each(?3)))`,
		fileRequestID, userID, int64sJSON(groupIDs)).Scan(&ok)
	return ok, err
}

// CountFileRequestMemberRows returns the number of members of the link:
// its users and its groups together.
func CountFileRequestMemberRows(ctx context.Context, q Querier, fileRequestID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx,
		`SELECT (SELECT count(*) FROM file_request_members WHERE file_request_id = ?1)
		      + (SELECT count(*) FROM file_request_member_groups WHERE file_request_id = ?1)`,
		fileRequestID).Scan(&n)
	return n, err
}

// OldestDeletedFileRequestAt returns the earliest deleted_at of the links
// in their grace period, or nil when there are none.
func OldestDeletedFileRequestAt(ctx context.Context, q Querier) (*int64, error) {
	return oldestAt(ctx, q,
		`SELECT deleted_at FROM file_requests WHERE deleted_at IS NOT NULL ORDER BY deleted_at LIMIT 1`)
}

// ListDeletedFileRequests returns at most limit links deleted at or before
// cutoff, the earliest first.
func ListDeletedFileRequests(ctx context.Context, q Querier, cutoff int64, limit int) ([]FileRequest, error) {
	return queryRows(ctx, q, scanFileRequest,
		`SELECT `+fileRequestColumns+` FROM file_requests
		  WHERE deleted_at IS NOT NULL AND deleted_at <= ? ORDER BY deleted_at LIMIT ?`, cutoff, limit)
}

// ListFileRequestsByIDs returns the links with ids, in no particular order.
func ListFileRequestsByIDs(ctx context.Context, q Querier, ids []int64) ([]FileRequest, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanFileRequest,
		`SELECT `+fileRequestColumns+` FROM file_requests WHERE id IN (SELECT value FROM json_each(?))`,
		int64sJSON(ids))
}

// ItemOwner names the owner of links and files: a user (UserID) or
// a group (GroupID).
type ItemOwner struct {
	UserID  int64
	GroupID int64
}

// column returns the owner column of f and its value.
func (o ItemOwner) column() (string, int64) {
	if o.GroupID != 0 {
		return "owner_group_id", o.GroupID
	}
	return "owner_user_id", o.UserID
}

// ListOwnedFileRequestIDs returns the ids of the links of the owner that
// are not deleted.
func ListOwnedFileRequestIDs(ctx context.Context, q Querier, owner ItemOwner) ([]int64, error) {
	col, id := owner.column()
	return queryIDs(ctx, q, `SELECT id FROM file_requests WHERE `+col+` = ? AND deleted_at IS NULL ORDER BY id`, id)
}

// DeleteOwnedFileRequests sets deleted_at to at and deleted_by_user_id to
// by on the links of the owner that are not deleted, and returns how many
// it changed.
func DeleteOwnedFileRequests(ctx context.Context, q Querier, owner ItemOwner, by *int64, at int64) (int64, error) {
	col, id := owner.column()
	return execAffected(ctx, q,
		`UPDATE file_requests SET deleted_at = ?1, deleted_by_user_id = ?2, updated_at = ?1,
		        row_version = row_version + 1
		  WHERE `+col+` = ?3 AND deleted_at IS NULL`, at, by, id)
}

// TransferOwnedFileRequests gives the links of the owner that are not
// deleted to the user toUserID or the group toGroupID (0 for neither, the
// shared area, recording sharedBy as the user who moved them there) at at,
// and returns how many it changed. The schema triggers refuse a new owner
// that is still a member of one of them.
func TransferOwnedFileRequests(ctx context.Context, q Querier, owner ItemOwner, toUserID, toGroupID int64,
	sharedBy *int64, at int64) (int64, error) {
	col, id := owner.column()
	return execAffected(ctx, q,
		`UPDATE file_requests SET owner_user_id = nullif(?1, 0), owner_group_id = nullif(?2, 0),
		        shared_by_user_id = CASE WHEN ?1 = 0 AND ?2 = 0 THEN ?3 END, updated_at = ?4,
		        row_version = row_version + 1
		  WHERE `+col+` = ?5 AND deleted_at IS NULL`, toUserID, toGroupID, sharedBy, at, id)
}

// Scopes of the link list.
const (
	FileRequestScopeAll    = "all"
	FileRequestScopeMine   = "mine"
	FileRequestScopeGroup  = "group"
	FileRequestScopeMember = "member"
	FileRequestScopeShared = "shared"
	FileRequestScopeOthers = "others"
)

// Sort keys of the link list.
const (
	FileRequestSortCreated = "created"
	FileRequestSortExpires = "expires"
	FileRequestSortTitle   = "title"
)

// FileRequestFilter is the condition of a link list. Viewer is who lists
// them, as for the sent files: the own links, the links of the viewer's
// groups, the links the viewer is a member of and the shared links the
// viewer moved there are always seen; SharedView and OthersView add the
// shared links and the links of others, and Unrestricted sees every link.
// The scope narrows what the viewer sees.
type FileRequestFilter struct {
	Viewer         FileViewer
	Scope          string
	OwnerGroupID   int64
	RekeySuggested bool
}

// memberSQL is the condition of the links whose member is the user ?1
// directly or through one of the groups of the JSON array ?2.
const memberSQL = `(id IN (SELECT file_request_id FROM file_request_members WHERE user_id = ?)
	OR id IN (SELECT file_request_id FROM file_request_member_groups WHERE group_id IN ` + viewerGroupsSQL + `))`

// where returns the conditions of f, and false when no link can match.
func (f FileRequestFilter) where() (sqlWhere, bool) {
	var w sqlWhere
	w.add(`deleted_at IS NULL`)
	v := f.Viewer
	groups := int64sJSON(v.GroupIDs)
	if !v.Unrestricted {
		cond := `owner_user_id = ? OR owner_group_id IN ` + viewerGroupsSQL + ` OR shared_by_user_id = ? OR ` + memberSQL
		args := []any{v.UserID, groups, v.UserID, v.UserID, groups}
		if v.SharedView {
			cond += ` OR (` + sharedFileSQL + `)`
		}
		if v.OthersView {
			others, oargs := othersSQL(v)
			cond += ` OR ` + others
			args = append(args, oargs...)
		}
		w.add(`(`+cond+`)`, args...)
	}
	switch f.Scope {
	case FileRequestScopeMine:
		w.add(`owner_user_id = ?`, v.UserID)
	case FileRequestScopeGroup:
		switch {
		case f.OwnerGroupID != 0:
			// The owner group condition below selects the group.
		case len(v.GroupIDs) == 0:
			return w, false
		default:
			w.add(`owner_group_id IN `+viewerGroupsSQL, groups)
		}
	case FileRequestScopeMember:
		w.add(memberSQL, v.UserID, groups)
	case FileRequestScopeShared:
		w.add(sharedFileSQL)
	case FileRequestScopeOthers:
		cond, args := othersSQL(v)
		w.add(cond, args...)
	}
	if f.OwnerGroupID != 0 {
		w.add(`owner_group_id = ?`, f.OwnerGroupID)
	}
	if f.RekeySuggested {
		w.add(`e2e_rekey_suggested_at IS NOT NULL`)
	}
	return w, true
}

// fileRequestSortColumns maps each sort key of the link list to the column
// it orders by.
var fileRequestSortColumns = map[string]string{
	FileRequestSortCreated: "created_at", FileRequestSortExpires: "expires_at",
	FileRequestSortTitle: "title COLLATE NOCASE",
}

// fileRequestPageQueries returns the statements of one page of the links
// that match where, in the order of page with ties in descending id order,
// as pageQueries does for the files: the expires order puts the links
// without an expiry last in both directions.
func fileRequestPageQueries(where sqlWhere, page FilePage) []sqlQuery {
	col := fileRequestSortColumns[page.Sort]
	if col == "" {
		col, page.Sort = "created_at", FileRequestSortCreated
	}
	dir, cmp := "ASC", ">"
	if page.Desc {
		dir, cmp = "DESC", "<"
	}
	limit := strconv.Itoa(page.Limit)
	build := func(cond, order string, after *FileCursor, byValue bool) sqlQuery {
		s := `SELECT ` + fileRequestColumns + ` FROM file_requests WHERE ` + where.String() + cond
		args := slices.Clone(where.args)
		if after != nil {
			if byValue {
				s += fmt.Sprintf(` AND %[1]s %[2]s= ? AND (%[1]s %[2]s ? OR id < ?)`, col, cmp)
				args = append(args, after.Value, after.Value, after.ID)
			} else {
				s += ` AND id < ?`
				args = append(args, after.ID)
			}
		}
		return sqlQuery{s + ` ORDER BY ` + order + ` LIMIT ` + limit, args}
	}
	if page.Sort != FileRequestSortExpires {
		return []sqlQuery{build("", col+" "+dir+", id DESC", page.After, true)}
	}
	if page.After != nil && page.After.Part == 1 {
		return []sqlQuery{build(` AND expires_at IS NULL`, "id DESC", page.After, false)}
	}
	return []sqlQuery{
		build(` AND expires_at IS NOT NULL`, col+" "+dir+", id DESC", page.After, true),
		build(` AND expires_at IS NULL`, "id DESC", nil, false),
	}
}

// ListFileRequests returns one page of the links that match f in the order
// of page.
func ListFileRequests(ctx context.Context, q Querier, f FileRequestFilter, page FilePage) ([]FileRequest, error) {
	where, ok := f.where()
	if !ok || page.Limit <= 0 {
		return nil, nil
	}
	var out []FileRequest
	for _, part := range fileRequestPageQueries(where, page) {
		rows, err := queryRows(ctx, q, scanFileRequest, part.sql, part.args...)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(out) >= page.Limit {
			return out[:page.Limit], nil
		}
	}
	return out, nil
}

// CountFileRequests returns the number of links that match f.
func CountFileRequests(ctx context.Context, q Querier, f FileRequestFilter) (int64, error) {
	where, ok := f.where()
	if !ok {
		return 0, nil
	}
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM file_requests WHERE `+where.String(), where.args...).Scan(&n)
	return n, err
}

// FileRequestCursorOf returns the cursor after r in the order sort.
func FileRequestCursorOf(r *FileRequest, sort string) FileCursor {
	c := FileCursor{ID: r.ID}
	switch sort {
	case FileRequestSortExpires:
		if r.ExpiresAt == nil {
			c.Part = 1
		} else {
			c.Value = *r.ExpiresAt
		}
	case FileRequestSortTitle:
		c.Value = r.Title
	default:
		c.Value = r.CreatedAt
	}
	return c
}

// ListMemberFileRequestIDs returns those of the links ids whose member is
// the user, directly or through one of groupIDs.
func ListMemberFileRequestIDs(ctx context.Context, q Querier, ids []int64, userID int64, groupIDs []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryIDs(ctx, q,
		`SELECT file_request_id FROM file_request_members
		  WHERE user_id = ?2 AND file_request_id IN (SELECT value FROM json_each(?1))
		 UNION
		 SELECT file_request_id FROM file_request_member_groups
		  WHERE group_id IN (SELECT value FROM json_each(?3)) AND file_request_id IN (SELECT value FROM json_each(?1))`,
		int64sJSON(ids), userID, int64sJSON(groupIDs))
}

// SetFileRequestRekeySuggestion writes at (nil to clear it) to
// e2e_rekey_suggested_at of the link without changing its row version.
func SetFileRequestRekeySuggestion(ctx context.Context, q Querier, id int64, at *int64) error {
	_, err := q.ExecContext(ctx, `UPDATE file_requests SET e2e_rekey_suggested_at = ? WHERE id = ?`, at, id)
	return err
}

// ListLiveFileRequests returns the links that are not deleted and have not
// expired at now, ordered by id.
func ListLiveFileRequests(ctx context.Context, q Querier, now int64) ([]FileRequest, error) {
	return queryRows(ctx, q, scanFileRequest,
		`SELECT `+fileRequestColumns+` FROM file_requests
		  WHERE deleted_at IS NULL AND (expires_at IS NULL OR expires_at > ?) ORDER BY id`, now)
}
