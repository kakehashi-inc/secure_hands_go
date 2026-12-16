package workers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// handleGetSettings serves GET /api/v1/settings with the revision as the
// ETag.
func (c *core) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	out, err := c.admin.Get(r.Context(), actorOf(r))
	if err == nil {
		setETag(w, out.Revision)
	}
	writeResult(w, r, http.StatusOK, out, err)
}

// handleUpdateSettings serves PATCH /api/v1/settings: the saved settings
// with the new revision as the ETag, or with dry_run=true the impacts of
// the change.
func (c *core) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	dryRun, applyIPMode := q.flag("dry_run"), q.flag("apply_ip_mode_to_existing")
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	var in services.SettingsPatch
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	if dryRun {
		out, err := c.admin.Preview(r.Context(), actorOf(r), in, applyIPMode, ifMatch(r))
		writeResult(w, r, http.StatusOK, out, err)
		return
	}
	out, err := c.admin.Update(r.Context(), actorOf(r), in, applyIPMode, ifMatch(r))
	if err == nil {
		setETag(w, out.Revision)
	}
	writeResult(w, r, http.StatusOK, out, err)
}

// handleGetSettingsSchema serves GET /api/v1/settings/schema.
func (c *core) handleGetSettingsSchema(w http.ResponseWriter, r *http.Request) {
	out, err := c.admin.Schema(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleSendTestMail serves POST /api/v1/system/mail/test.
func (c *core) handleSendTestMail(w http.ResponseWriter, r *http.Request) {
	var in services.MailTestInput
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.admin.SendTestMail(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handlePutLogo serves PUT /api/v1/settings/logo: the body is the PNG or
// WebP image of its Content-Type, read up to one byte over
// modules.MaxLogoBytes so that a larger body is payload_too_large.
func (c *core) handlePutLogo(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, modules.MaxLogoBytes+1))
	if err != nil {
		writeServiceError(w, r, services.BadRequest("failed to read the request body"))
		return
	}
	if len(data) > modules.MaxLogoBytes {
		writeServiceError(w, r, services.LogoTooLarge())
		return
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	writeNoContent(w, r, c.admin.PutLogo(r.Context(), actorOf(r), ct, data))
}

// handleDeleteLogo serves DELETE /api/v1/settings/logo.
func (c *core) handleDeleteLogo(w http.ResponseWriter, r *http.Request) {
	writeNoContent(w, r, c.admin.DeleteLogo(r.Context(), actorOf(r)))
}

// handleBranding serves GET /branding/{name}: the logo of the site when
// name is its current file name (services.LogoName), read from the
// database on each request; a 404 otherwise.
func (c *core) handleBranding(w http.ResponseWriter, r *http.Request) {
	logo, err := services.LogoByName(r.Context(), c.db, r.PathValue("name"))
	if err != nil {
		if !errors.Is(err, services.ErrNotFound) {
			slog.Error("failed to read the logo", "error", err)
		}
		c.notFound(w, r)
		return
	}
	h := w.Header()
	c.site.applyHeaders(h, headersLogo)
	h.Set("Content-Type", logo.ContentType)
	h.Set("Content-Length", strconv.Itoa(len(logo.Data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(logo.Data)
	}
}

// logoURL returns the URL path of the logo under the base path, or nil
// while none is set or when it cannot be read.
func (c *core) logoURL(ctx context.Context) *string {
	u, err := services.LogoURL(ctx, c.db, c.site.basePath)
	if err != nil {
		slog.Warn("failed to read the logo", "error", err)
		return nil
	}
	return u
}

// handleGetStatus serves GET /api/v1/system/status.
func (c *core) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	out, err := c.statusPage.Collect(r.Context(), actorOf(r))
	writeResult(w, r, http.StatusOK, out, err)
}

// handleGetStats serves GET /api/v1/system/stats.
func (c *core) handleGetStats(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	query := services.StatsQuery{From: q.timestamp("from"), To: q.timestamp("to"), Granularity: q.str("granularity")}
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.statusPage.Stats(r.Context(), actorOf(r), query)
	writeResult(w, r, http.StatusOK, out, err)
}

// settingsSaved makes the saved settings current at once, which notifies
// settings.changed, and has the expiry timer compute its next deadline
// under them.
func (c *core) settingsSaved() {
	if err := c.settings.Reload(context.Background()); err != nil {
		slog.Warn("failed to reload the settings", "error", err)
	}
	if c.expiry != nil {
		c.expiry.Recompute()
	}
}

// restartPending returns the saved server.* settings that differ from those
// read at start; nil when they cannot be read.
func (c *core) restartPending() []string {
	current, err := serverSettings(c.db)
	if err != nil {
		slog.Warn("failed to read settings", "error", err)
		return nil
	}
	return changedKeys(c.startSettings, current)
}
