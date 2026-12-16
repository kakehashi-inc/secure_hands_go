package models

import "context"

// Kinds of legacy_links.kind.
const (
	LegacyLinkDownload = "download"
	LegacyLinkHotlink  = "hotlink"
)

// MaxLegacyIDLength is the longest legacy ID.
const MaxLegacyIDLength = 128

// LegacyLink is one row of legacy_links: an imported link ID that still leads
// to a file. FileID becomes nil when the file is removed.
type LegacyLink struct {
	Kind       string
	LegacyID   string // case-sensitive, 1 to 128 characters of [A-Za-z0-9._~-]
	FileID     *int64
	ImportedAt int64
}

// ValidLegacyID reports whether id has the form that the CHECK constraint of
// legacy_links.legacy_id accepts: 1 to MaxLegacyIDLength characters of A-Z,
// a-z, 0-9, "-", ".", "_" and "~", other than "." and "..".
func ValidLegacyID(id string) bool {
	if id == "" || len(id) > MaxLegacyIDLength || id == "." || id == ".." {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-', c == '.', c == '_', c == '~':
		default:
			return false
		}
	}
	return true
}

const legacyLinkColumns = `kind, legacy_id, file_id, imported_at`

func scanLegacyLink(r rowScanner) (LegacyLink, error) {
	var l LegacyLink
	err := r.Scan(&l.Kind, &l.LegacyID, &l.FileID, &l.ImportedAt)
	return l, err
}

// InsertLegacyLink adds l.
func InsertLegacyLink(ctx context.Context, q Querier, l LegacyLink) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO legacy_links (kind, legacy_id, file_id, imported_at) VALUES (?, ?, ?, ?)`,
		l.Kind, l.LegacyID, l.FileID, l.ImportedAt)
	return err
}

// GetLegacyLink returns the link of kind with legacyID, compared exactly
// (case-sensitive), or sql.ErrNoRows.
func GetLegacyLink(ctx context.Context, q Querier, kind, legacyID string) (LegacyLink, error) {
	return scanLegacyLink(q.QueryRowContext(ctx,
		`SELECT `+legacyLinkColumns+` FROM legacy_links WHERE kind = ? AND legacy_id = ?`, kind, legacyID))
}

// ListLegacyLinks returns the links of kind ("" for both kinds), ordered by
// kind and ID.
func ListLegacyLinks(ctx context.Context, q Querier, kind string) ([]LegacyLink, error) {
	if kind == "" {
		return queryRows(ctx, q, scanLegacyLink,
			`SELECT `+legacyLinkColumns+` FROM legacy_links ORDER BY kind, legacy_id`)
	}
	return queryRows(ctx, q, scanLegacyLink,
		`SELECT `+legacyLinkColumns+` FROM legacy_links WHERE kind = ? ORDER BY legacy_id`, kind)
}

// LegacyLinkCount is the number of links of one kind and how many of them
// no longer point to a file.
type LegacyLinkCount struct {
	Total    int64
	Detached int64
}

// CountLegacyLinks returns the counts of the links by kind; a kind without
// links is absent.
func CountLegacyLinks(ctx context.Context, q Querier) (map[string]LegacyLinkCount, error) {
	type row struct {
		kind string
		n    LegacyLinkCount
	}
	rows, err := queryRows(ctx, q, func(r rowScanner) (row, error) {
		var x row
		err := r.Scan(&x.kind, &x.n.Total, &x.n.Detached)
		return x, err
	}, `SELECT kind, COUNT(*), COUNT(*) - COUNT(file_id) FROM legacy_links GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]LegacyLinkCount, len(rows))
	for _, x := range rows {
		out[x.kind] = x.n
	}
	return out, nil
}

// ClearLegacyLinks detaches the imported links of kind from the file with
// id.
func ClearLegacyLinks(ctx context.Context, q Querier, fileID int64, kind string) error {
	_, err := q.ExecContext(ctx, `UPDATE legacy_links SET file_id = NULL WHERE file_id = ? AND kind = ?`, fileID, kind)
	return err
}
