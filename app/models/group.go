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
