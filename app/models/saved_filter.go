package models

import "context"

// SavedFilter is one row of saved_filters: a named list filter of a user.
type SavedFilter struct {
	ID           int64
	UserID       int64
	Name         string
	Query        string // normalized, percent-encoded ASCII query string
	VocabVersion int64
	RowVersion   int64
	CreatedAt    int64
	UpdatedAt    int64
}

// InsertSavedFilter adds f and sets f.ID and f.RowVersion. A zero
// VocabVersion takes the column default.
func InsertSavedFilter(ctx context.Context, q Querier, f *SavedFilter) error {
	if f.VocabVersion == 0 {
		f.VocabVersion = 1
	}
	id, err := insertRow(ctx, q,
		`INSERT INTO saved_filters (user_id, name, query, vocab_version, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`, f.UserID, f.Name, f.Query, f.VocabVersion, f.CreatedAt, f.UpdatedAt)
	if err != nil {
		return err
	}
	f.ID, f.RowVersion = id, 1
	return nil
}

// ListSavedFilters returns the filters of the user ordered by name and id.
func ListSavedFilters(ctx context.Context, q Querier, userID int64) ([]SavedFilter, error) {
	return queryRows(ctx, q, func(r rowScanner) (SavedFilter, error) {
		var f SavedFilter
		err := r.Scan(&f.ID, &f.UserID, &f.Name, &f.Query, &f.VocabVersion, &f.RowVersion,
			&f.CreatedAt, &f.UpdatedAt)
		return f, err
	}, `SELECT id, user_id, name, query, vocab_version, row_version, created_at, updated_at
	      FROM saved_filters WHERE user_id = ? ORDER BY name, id`, userID)
}

// DeleteSavedFilter removes the filter with id.
func DeleteSavedFilter(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM saved_filters WHERE id = ?`, id)
	return err
}

// DeleteUserSavedFilters removes every filter of the user.
func DeleteUserSavedFilters(ctx context.Context, q Querier, userID int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM saved_filters WHERE user_id = ?`, userID)
	return err
}

// GetSavedFilter returns the filter with id, or sql.ErrNoRows.
func GetSavedFilter(ctx context.Context, q Querier, id int64) (SavedFilter, error) {
	var f SavedFilter
	err := q.QueryRowContext(ctx,
		`SELECT id, user_id, name, query, vocab_version, row_version, created_at, updated_at
		   FROM saved_filters WHERE id = ?`, id).
		Scan(&f.ID, &f.UserID, &f.Name, &f.Query, &f.VocabVersion, &f.RowVersion, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

// CountUserSavedFilters returns the number of filters of the user.
func CountUserSavedFilters(ctx context.Context, q Querier, userID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM saved_filters WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// UpdateSavedFilter writes the name, the query and the vocabulary version
// of f at updatedAt when the row is still at f.RowVersion, then advances
// f.RowVersion. It reports whether the row was written.
func UpdateSavedFilter(ctx context.Context, q Querier, f *SavedFilter, updatedAt int64) (bool, error) {
	n, err := execAffected(ctx, q,
		`UPDATE saved_filters SET name = ?, query = ?, vocab_version = ?, updated_at = ?,
		     row_version = row_version + 1
		  WHERE id = ? AND row_version = ?`, f.Name, f.Query, f.VocabVersion, updatedAt, f.ID, f.RowVersion)
	if err != nil || n == 0 {
		return false, err
	}
	f.RowVersion++
	f.UpdatedAt = updatedAt
	return true, nil
}
