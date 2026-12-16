package services

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"

	"secure_hands/app/models"
	"secure_hands/app/modules/settings"
)

// LegacyTarget is the route that a forwarded imported link leads to.
type LegacyTarget int

const (
	// LegacyToPage: the download page /s/{share_token} of the file of a
	// download link.
	LegacyToPage LegacyTarget = iota
	// LegacyToDownload: the direct download /dl/{share_token} of the file
	// of a download link.
	LegacyToDownload
	// LegacyToHotlink: the hotlink /i/{hotlink_token} of the file of a
	// hotlink.
	LegacyToHotlink
)

// kind returns the legacy_links.kind that target looks up.
func (t LegacyTarget) kind() string {
	if t == LegacyToHotlink {
		return models.LegacyLinkHotlink
	}
	return models.LegacyLinkDownload
}

// ResolveLegacyLink returns the absolute URL, under the public URL, that the
// imported link with id forwards to on target. It is rate_limited while the
// IP is blocked for unknown tokens. Every other request that does not
// forward is ErrNotFound and counts as an unknown token of the IP: the
// forwarding is disabled (compat.enabled), id does not have the form of a
// legacy ID (checked without reading the database), no link of the kind
// has id (compared exactly), the link no longer points to a file, the file
// is deleted, or it has no token for target. The expiry, the downloads
// left and the password of the file are left to the route forwarded to.
func (s *Files) ResolveLegacyLink(ctx context.Context, target LegacyTarget, id string, ip netip.Addr) (string, error) {
	if err := s.checkMisses(ip); err != nil {
		return "", err
	}
	location, err := s.legacyLocation(ctx, target, id)
	if err != nil {
		return "", err
	}
	if location == "" {
		s.missed(ip)
		return "", ErrNotFound
	}
	return location, nil
}

// legacyLocation returns the URL that the imported link with id forwards to
// on target, or "" when it does not forward (see ResolveLegacyLink).
func (s *Files) legacyLocation(ctx context.Context, target LegacyTarget, id string) (string, error) {
	if !s.snapshot(ctx).Bool(settings.CompatEnabled) || !models.ValidLegacyID(id) {
		return "", nil
	}
	link, err := models.GetLegacyLink(ctx, s.db, target.kind(), id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && link.FileID == nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	f, err := models.GetFile(ctx, s.db, *link.FileID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && f.DeletedAt != nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	base := s.publicURL(ctx)
	switch {
	case target == LegacyToHotlink:
		return hotlinkURL(base, &f), nil
	case f.ShareToken == nil:
		return "", nil
	case target == LegacyToDownload:
		return base + "/dl/" + *f.ShareToken, nil
	default:
		return base + "/s/" + *f.ShareToken, nil
	}
}
