package models

import "context"

// Group is one row of groups. Rows are never physically deleted; a deleted
// group keeps its row with deleted_at set.
type Group struct {
	ID                  int64
	Name                string // NFC
	NameFold            string // NFKC and lower case, used for comparison
	Description         string
	E2ERekeySuggestedAt *int64
	RowVersion          int64
	CreatedAt           int64
	UpdatedAt           int64
	DeletedAt           *int64
}

const groupColumns = `id, name, name_fold, description, e2e_rekey_suggested_at, row_version,
	created_at, updated_at, deleted_at`

func scanGroup(r rowScanner) (Group, error) {
	var g Group
	err := r.Scan(&g.ID, &g.Name, &g.NameFold, &g.Description, &g.E2ERekeySuggestedAt,
		&g.RowVersion, &g.CreatedAt, &g.UpdatedAt, &g.DeletedAt)
	return g, err
}

// InsertGroup adds g and sets g.ID and g.RowVersion.
func InsertGroup(ctx context.Context, q Querier, g *Group) error {
	id, err := insertRow(ctx, q,
		`INSERT INTO groups (name, name_fold, description, e2e_rekey_suggested_at,
		     created_at, updated_at, deleted_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		g.Name, g.NameFold, g.Description, g.E2ERekeySuggestedAt, g.CreatedAt, g.UpdatedAt, g.DeletedAt)
	if err != nil {
		return err
	}
	g.ID, g.RowVersion = id, 1
	return nil
}

// GetGroup returns the group with id, deleted or not, or sql.ErrNoRows.
func GetGroup(ctx context.Context, q Querier, id int64) (Group, error) {
	return scanGroup(q.QueryRowContext(ctx, `SELECT `+groupColumns+` FROM groups WHERE id = ?`, id))
}

// GetActiveGroupByNameFold returns the group that is not deleted and has
// nameFold, or sql.ErrNoRows.
func GetActiveGroupByNameFold(ctx context.Context, q Querier, nameFold string) (Group, error) {
	return scanGroup(q.QueryRowContext(ctx,
		`SELECT `+groupColumns+` FROM groups WHERE name_fold = ? AND deleted_at IS NULL`, nameFold))
}

// ListActiveGroups returns the groups that are not deleted, ordered by
// name_fold and id.
func ListActiveGroups(ctx context.Context, q Querier) ([]Group, error) {
	return queryRows(ctx, q, scanGroup,
		`SELECT `+groupColumns+` FROM groups WHERE deleted_at IS NULL ORDER BY name_fold, id`)
}

// MarkGroupDeleted sets deleted_at of the group to at. The schema triggers
// refuse while the group owns files or links outside the deletion grace
// period or open uploads, and otherwise remove its members, permissions,
// link memberships and link key shares and retire its active key.
func MarkGroupDeleted(ctx context.Context, q Querier, id, at int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE groups SET deleted_at = ?, updated_at = ?, row_version = row_version + 1
		 WHERE id = ? AND deleted_at IS NULL`, at, at, id)
	return err
}

// ListUsersGroups returns, for each of the users userIDs, the groups the
// user belongs to, ordered by name_fold and id.
func ListUsersGroups(ctx context.Context, q Querier, userIDs []int64) (map[int64][]Group, error) {
	out := map[int64][]Group{}
	if len(userIDs) == 0 {
		return out, nil
	}
	rows, err := q.QueryContext(ctx,
		`SELECT gm.user_id, `+prefixColumns("g.", groupColumns)+`
		   FROM group_members gm JOIN groups g ON g.id = gm.group_id
		  WHERE gm.user_id IN (SELECT value FROM json_each(?))
		  ORDER BY g.name_fold, g.id`, int64sJSON(userIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var userID int64
		var g Group
		if err := rows.Scan(&userID, &g.ID, &g.Name, &g.NameFold, &g.Description, &g.E2ERekeySuggestedAt,
			&g.RowVersion, &g.CreatedAt, &g.UpdatedAt, &g.DeletedAt); err != nil {
			return nil, err
		}
		out[userID] = append(out[userID], g)
	}
	return out, rows.Err()
}

// GroupFilter selects the groups of ListGroups and CountGroups.
type GroupFilter struct {
	// Deleted selects the deleted groups only; otherwise only the groups
	// that are not deleted.
	Deleted bool
	// Contains, when not empty, keeps the groups whose name_fold contains
	// it; it must be folded as name_fold is.
	Contains string
}

// where returns the WHERE clause of f and its arguments.
func (f GroupFilter) where() (string, []any) {
	clause := `deleted_at IS NULL`
	if f.Deleted {
		clause = `deleted_at IS NOT NULL`
	}
	if f.Contains == "" {
		return clause, nil
	}
	return clause + ` AND instr(name_fold, ?) > 0`, []any{f.Contains}
}

// ListGroups returns at most limit groups selected by f, ordered by
// name_fold and id, that come after the group with afterName and afterID
// in that order; afterID 0 starts at the first group.
func ListGroups(ctx context.Context, q Querier, f GroupFilter, afterName string, afterID int64, limit int) ([]Group, error) {
	clause, args := f.where()
	if afterID > 0 {
		clause += ` AND (name_fold > ? OR (name_fold = ? AND id > ?))`
		args = append(args, afterName, afterName, afterID)
	}
	args = append(args, limit)
	return queryRows(ctx, q, scanGroup,
		`SELECT `+groupColumns+` FROM groups WHERE `+clause+` ORDER BY name_fold, id LIMIT ?`, args...)
}

// CountGroups returns the number of groups selected by f.
func CountGroups(ctx context.Context, q Querier, f GroupFilter) (int64, error) {
	clause, args := f.where()
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM groups WHERE `+clause, args...).Scan(&n)
	return n, err
}

// SaveGroup writes name, name_fold and description of the group g that is
// not deleted, adds 1 to row_version and sets updated_at to at. It reports
// false, changing nothing, when the row is deleted or its row_version is no
// longer g.RowVersion; on success g.RowVersion and g.UpdatedAt hold the new
// values.
func SaveGroup(ctx context.Context, q Querier, g *Group, at int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE groups SET name = ?, name_fold = ?, description = ?, updated_at = ?, row_version = row_version + 1
		 WHERE id = ? AND row_version = ? AND deleted_at IS NULL`,
		g.Name, g.NameFold, g.Description, at, g.ID, g.RowVersion)
	if err != nil || n != 1 {
		return false, err
	}
	g.RowVersion++
	g.UpdatedAt = at
	return true, nil
}

// SuggestRekeyOfMemberGroups sets e2e_rekey_suggested_at to at on the groups
// whose key the user holds a share of, only the group with groupID when it
// is not 0, and returns how many groups it changed.
func SuggestRekeyOfMemberGroups(ctx context.Context, q Querier, userID, groupID, at int64) (int64, error) {
	return execAffected(ctx, q,
		`UPDATE groups SET e2e_rekey_suggested_at = ?1
		  WHERE id IN (SELECT k.group_id FROM group_e2e_key_shares s
		                 JOIN group_e2e_keys k ON k.id = s.group_e2e_key_id
		                WHERE s.user_id = ?2 AND (?3 = 0 OR k.group_id = ?3))`, at, userID, groupID)
}

// ListGroupsByIDs returns the groups with ids, deleted ones included, in no
// particular order.
func ListGroupsByIDs(ctx context.Context, q Querier, ids []int64) ([]Group, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return queryRows(ctx, q, scanGroup,
		`SELECT `+groupColumns+` FROM groups WHERE id IN (SELECT value FROM json_each(?))`, int64sJSON(ids))
}

// SetGroupRekeySuggestion writes at (nil to clear it) to
// e2e_rekey_suggested_at of the group.
func SetGroupRekeySuggestion(ctx context.Context, q Querier, groupID int64, at *int64) error {
	_, err := q.ExecContext(ctx, `UPDATE groups SET e2e_rekey_suggested_at = ? WHERE id = ?`, at, groupID)
	return err
}

// CountActiveGroups returns the number of groups that are not deleted.
func CountActiveGroups(ctx context.Context, q Querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM groups WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}
