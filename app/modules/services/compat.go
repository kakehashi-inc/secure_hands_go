package services

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
)

// Audit actions of the forwarding of imported links. ActionLegacyLinksImport
// is the row of an import of files with their legacy links (cli_local, no
// target); its details are the counts files, blobs, bytes_copied, hotlinks
// and hotlink_tokens, and skipped (the files left out, by reason).
const (
	ActionCompatEnable      = "compat.enable"
	ActionCompatDisable     = "compat.disable"
	ActionLegacyLinksImport = "legacy_links.import"
)

// compatSaveAttempts bounds the attempts to save compat.enabled when other
// settings change at the same time.
const compatSaveAttempts = 3

// Compat runs the operations on the forwarding of imported links
// (legacy_links): its state, switching it on and off (compat.enabled), and
// the list of the links.
type Compat struct {
	db    *sql.DB
	audit *Audit
}

// NewCompat returns the operations on the imported links of the users'
// database.
func NewCompat(users *Users) *Compat {
	return &Compat{db: users.db, audit: users.audit}
}

// CompatStatus is whether the imported links are forwarded and, with
// Links, how many links there are.
type CompatStatus struct {
	Enabled bool              `json:"enabled"`
	Links   *CompatLinkCounts `json:"links,omitzero"`
}

// CompatLinkCounts are the numbers of the imported download links and
// hotlinks, and of those that no longer point to a file.
type CompatLinkCounts struct {
	Download int64 `json:"download"`
	Hotlink  int64 `json:"hotlink"`
	Detached int64 `json:"detached"`
}

// Status returns the state of the forwarding with the numbers of the
// links. Admins only.
func (c *Compat) Status(ctx context.Context, actor *Actor) (CompatStatus, error) {
	if err := RequireAdmin(actor); err != nil {
		return CompatStatus{}, err
	}
	snap, err := settings.Load(ctx, c.db)
	if err != nil {
		return CompatStatus{}, err
	}
	counts, err := models.CountLegacyLinks(ctx, c.db)
	if err != nil {
		return CompatStatus{}, err
	}
	download, hotlink := counts[models.LegacyLinkDownload], counts[models.LegacyLinkHotlink]
	return CompatStatus{Enabled: snap.Bool(settings.CompatEnabled), Links: &CompatLinkCounts{
		Download: download.Total, Hotlink: hotlink.Total, Detached: download.Detached + hotlink.Detached,
	}}, nil
}

// SetEnabled saves compat.enabled as enabled and returns the status and
// whether the value changed. A change is audited (compat.enable or
// compat.disable) in the transaction that saves it; saving the current
// value changes and records nothing. Admins only.
func (c *Compat) SetEnabled(ctx context.Context, actor *Actor, enabled bool) (CompatStatus, bool, error) {
	if err := RequireAdmin(actor); err != nil {
		return CompatStatus{}, false, err
	}
	action := ActionCompatDisable
	if enabled {
		action = ActionCompatEnable
	}
	change := []settings.Change{{Key: settings.CompatEnabled, Value: strconv.FormatBool(enabled)}}
	var err error
	changed := false
	for range compatSaveAttempts {
		err = c.audit.inTx(ctx, c.db, func(tx *sql.Tx, audit *auditBatch) error {
			base, err := settings.Read(ctx, tx)
			if err != nil {
				return err
			}
			plan, err := settings.Prepare(base, change, nil)
			if changed = err == nil && plan.Changed(); !changed {
				return err
			}
			if _, err := plan.Write(ctx, tx); err != nil {
				return err
			}
			return audit.add(ctx, tx, actor, AuditEvent{Action: action})
		})
		if !errors.Is(err, settings.ErrConcurrentChange) {
			break
		}
	}
	if err != nil {
		return CompatStatus{}, false, err
	}
	out, err := c.Status(ctx, actor)
	return out, changed, err
}

// CompatLink is an imported link: its kind (download or hotlink), its ID,
// the file it points to (null once the file is removed or its link was
// issued again) and when it was imported.
type CompatLink struct {
	Kind       string       `json:"kind"`
	LegacyID   string       `json:"legacy_id"`
	FileID     *int64       `json:"file_id"`
	ImportedAt i18n.UTCTime `json:"imported_at"`
}

// CompatLinks is the list of the imported links.
type CompatLinks struct {
	Items []CompatLink `json:"items"`
}

// Links returns the imported links of kind (models.LegacyLinkDownload or
// models.LegacyLinkHotlink; "" for both), ordered by kind and ID. Admins
// only.
func (c *Compat) Links(ctx context.Context, actor *Actor, kind string) (CompatLinks, error) {
	if err := RequireAdmin(actor); err != nil {
		return CompatLinks{}, err
	}
	rows, err := models.ListLegacyLinks(ctx, c.db, kind)
	if err != nil {
		return CompatLinks{}, err
	}
	out := CompatLinks{Items: make([]CompatLink, len(rows))}
	for i, l := range rows {
		out.Items[i] = CompatLink{Kind: l.Kind, LegacyID: l.LegacyID, FileID: l.FileID, ImportedAt: utcTime(l.ImportedAt)}
	}
	return out, nil
}
