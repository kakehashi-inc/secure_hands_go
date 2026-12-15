package models

import "context"

// Kinds of legacy_links.kind.
const (
	LegacyLinkDownload = "download"
	LegacyLinkHotlink  = "hotlink"
)

// LegacyLink is one row of legacy_links: an imported link ID that still leads
// to a file. FileID becomes nil when the file is removed.
type LegacyLink struct {
	Kind       string
	LegacyID   string // case-sensitive, 1 to 128 characters of [A-Za-z0-9._~-]
	FileID     *int64
	ImportedAt int64
}

// InsertLegacyLink adds l.
func InsertLegacyLink(ctx context.Context, q Querier, l LegacyLink) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO legacy_links (kind, legacy_id, file_id, imported_at) VALUES (?, ?, ?, ?)`,
		l.Kind, l.LegacyID, l.FileID, l.ImportedAt)
	return err
}

// GetLegacyLink returns the link of kind with legacyID, or sql.ErrNoRows.
func GetLegacyLink(ctx context.Context, q Querier, kind, legacyID string) (LegacyLink, error) {
	var l LegacyLink
	err := q.QueryRowContext(ctx,
		`SELECT kind, legacy_id, file_id, imported_at FROM legacy_links WHERE kind = ? AND legacy_id = ?`,
		kind, legacyID).Scan(&l.Kind, &l.LegacyID, &l.FileID, &l.ImportedAt)
	return l, err
}

// ClearLegacyLinks detaches the imported links of kind from the file with
// id.
func ClearLegacyLinks(ctx context.Context, q Querier, fileID int64, kind string) error {
	_, err := q.ExecContext(ctx, `UPDATE legacy_links SET file_id = NULL WHERE file_id = ? AND kind = ?`, fileID, kind)
	return err
}
