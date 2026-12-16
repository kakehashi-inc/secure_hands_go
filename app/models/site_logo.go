package models

import "context"

// SiteLogo is the row of site_logo. The table has no row while no logo is set.
type SiteLogo struct {
	ContentType     string // image/png or image/webp
	Data            []byte
	SHA256          string
	Width           int64
	Height          int64
	UpdatedByUserID *int64
	UpdatedAt       int64
}

// GetSiteLogo returns the logo, or sql.ErrNoRows when none is set.
func GetSiteLogo(ctx context.Context, q Querier) (SiteLogo, error) {
	var l SiteLogo
	err := q.QueryRowContext(ctx,
		`SELECT content_type, data, sha256, width, height, updated_by_user_id, updated_at
		   FROM site_logo WHERE id = 1`).
		Scan(&l.ContentType, &l.Data, &l.SHA256, &l.Width, &l.Height, &l.UpdatedByUserID, &l.UpdatedAt)
	return l, err
}

// PutSiteLogo stores l as the logo, replacing the current one.
func PutSiteLogo(ctx context.Context, q Querier, l SiteLogo) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO site_logo (id, content_type, data, sha256, width, height, updated_by_user_id, updated_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET
		     content_type = excluded.content_type, data = excluded.data, sha256 = excluded.sha256,
		     width = excluded.width, height = excluded.height,
		     updated_by_user_id = excluded.updated_by_user_id, updated_at = excluded.updated_at`,
		l.ContentType, l.Data, l.SHA256, l.Width, l.Height, l.UpdatedByUserID, l.UpdatedAt)
	return err
}

// DeleteSiteLogo removes the logo; no logo is not an error.
func DeleteSiteLogo(ctx context.Context, q Querier) error {
	_, err := q.ExecContext(ctx, `DELETE FROM site_logo WHERE id = 1`)
	return err
}

// SiteLogoVersion is the content type and the SHA-256 of the logo, the
// columns that name its URL.
type SiteLogoVersion struct {
	ContentType string
	SHA256      string
}

// GetSiteLogoVersion returns the content type and the SHA-256 of the logo,
// or sql.ErrNoRows when none is set.
func GetSiteLogoVersion(ctx context.Context, q Querier) (SiteLogoVersion, error) {
	var v SiteLogoVersion
	err := q.QueryRowContext(ctx, `SELECT content_type, sha256 FROM site_logo WHERE id = 1`).Scan(&v.ContentType, &v.SHA256)
	return v, err
}
