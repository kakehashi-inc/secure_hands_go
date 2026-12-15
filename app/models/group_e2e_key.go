package models

import "context"

// GroupE2EKey is one row of group_e2e_keys: one generation of the end-to-end
// encryption key of a group. A group has at most one active generation; each
// generation keeps the previous one's private key wrapped with its own public
// key.
type GroupE2EKey struct {
	ID                 int64
	GroupID            int64
	PublicKey          []byte // 65 bytes, uncompressed P-256 point
	PrevKeyID          *int64
	PrevPrivateWrapped []byte // 126 bytes; nil when PrevKeyID is nil
	CreatedByUserID    int64
	CreatedAt          int64
	RetiredAt          *int64
}

const groupE2EKeyColumns = `id, group_id, public_key, prev_key_id, prev_private_wrapped,
	created_by_user_id, created_at, retired_at`

func scanGroupE2EKey(r rowScanner) (GroupE2EKey, error) {
	var k GroupE2EKey
	err := r.Scan(&k.ID, &k.GroupID, &k.PublicKey, &k.PrevKeyID, &k.PrevPrivateWrapped,
		&k.CreatedByUserID, &k.CreatedAt, &k.RetiredAt)
	return k, err
}

// InsertGroupE2EKey adds k and sets k.ID. Deleted groups and a previous
// generation of another group are refused.
func InsertGroupE2EKey(ctx context.Context, q Querier, k *GroupE2EKey) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO group_e2e_keys (group_id, public_key, prev_key_id, prev_private_wrapped,
		     created_by_user_id, created_at, retired_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		k.GroupID, k.PublicKey, k.PrevKeyID, k.PrevPrivateWrapped, k.CreatedByUserID, k.CreatedAt, k.RetiredAt)
	if err != nil {
		return err
	}
	k.ID = id
	return nil
}

// GetGroupE2EKey returns the generation with id, or sql.ErrNoRows.
func GetGroupE2EKey(ctx context.Context, q Querier, id int64) (GroupE2EKey, error) {
	return scanGroupE2EKey(q.QueryRowContext(ctx,
		`SELECT `+groupE2EKeyColumns+` FROM group_e2e_keys WHERE id = ?`, id))
}

// GetActiveGroupE2EKey returns the active generation of the group, or
// sql.ErrNoRows.
func GetActiveGroupE2EKey(ctx context.Context, q Querier, groupID int64) (GroupE2EKey, error) {
	return scanGroupE2EKey(q.QueryRowContext(ctx,
		`SELECT `+groupE2EKeyColumns+` FROM group_e2e_keys WHERE group_id = ? AND retired_at IS NULL`, groupID))
}

// ListGroupE2EKeys returns every generation of the group ordered by id.
func ListGroupE2EKeys(ctx context.Context, q Querier, groupID int64) ([]GroupE2EKey, error) {
	return queryRows(ctx, q, scanGroupE2EKey,
		`SELECT `+groupE2EKeyColumns+` FROM group_e2e_keys WHERE group_id = ? ORDER BY id`, groupID)
}

// RetireGroupE2EKey marks the generation with id as retired at at.
func RetireGroupE2EKey(ctx context.Context, q Querier, id, at int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE group_e2e_keys SET retired_at = ? WHERE id = ? AND retired_at IS NULL`, at, id)
	return err
}

// DeleteDeletedGroupE2EKeys removes every generation of the group in one
// statement, only when the group is deleted and no file and no upload
// session points to any of its generations; otherwise it removes nothing.
func DeleteDeletedGroupE2EKeys(ctx context.Context, q Querier, groupID int64) error {
	_, err := q.ExecContext(ctx,
		`DELETE FROM group_e2e_keys
		  WHERE group_id = ?1
		    AND EXISTS (SELECT 1 FROM groups WHERE id = ?1 AND deleted_at IS NOT NULL)
		    AND NOT EXISTS (SELECT 1 FROM files
		                     WHERE e2e_group_key_id IN (SELECT id FROM group_e2e_keys WHERE group_id = ?1))
		    AND NOT EXISTS (SELECT 1 FROM upload_sessions
		                     WHERE e2e_group_key_id IN (SELECT id FROM group_e2e_keys WHERE group_id = ?1))`,
		groupID)
	return err
}
