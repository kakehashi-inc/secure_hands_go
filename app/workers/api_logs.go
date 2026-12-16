package workers

import (
	"log/slog"
	"net/http"
	"strings"

	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// logQuery reads the conditions of a list or an export of the log of kind
// from q: from and to, event (comma-separated), ip, file_id and
// file_request_id, and for the audit log result, actor_user_id,
// actor_email, target_type and target_id.
func logQuery(q *queryParams, kind string) services.LogQuery {
	lq := services.LogQuery{
		From: q.timestamp("from"), To: q.timestamp("to"), IP: q.str("ip"),
		FileID: q.id("file_id"), FileRequestID: q.id("file_request_id"),
	}
	if e := q.str("event"); e != "" {
		lq.Events = strings.Split(e, ",")
	}
	if kind == services.LogKindAudit {
		lq.Result, lq.ActorUserID, lq.ActorEmail = q.str("result"), q.id("actor_user_id"), q.str("actor_email")
		lq.TargetType, lq.TargetID = q.str("target_type"), q.id("target_id")
	}
	return lq
}

// logPageQuery reads the conditions and the page of a log list from q.
func logPageQuery(q *queryParams, kind string) services.LogPageQuery {
	return services.LogPageQuery{
		LogQuery: logQuery(q, kind), Limit: int(q.integer("limit", services.DefaultPageLimit)),
		Cursor: q.str("cursor"), WithTotal: q.boolean("with_total", false),
	}
}

// handleListAuditLogs serves GET /api/v1/logs/audit.
func (c *core) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	query := logPageQuery(q, services.LogKindAudit)
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.logs.ListAudit(r.Context(), actorOf(r), query)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleListAccessLogs serves GET /api/v1/logs/access.
func (c *core) handleListAccessLogs(w http.ResponseWriter, r *http.Request) {
	q := newQueryParams(r)
	query := logPageQuery(q, services.LogKindAccess)
	if err := q.err(); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.logs.ListAccess(r.Context(), actorOf(r), query)
	writeResult(w, r, http.StatusOK, out, err)
}

// logExportHandler returns the handler of GET /api/v1/logs/<kind>/export:
// the rows as an attachment in the format of the query, written as they
// are read. A failure after the first byte ends the response early.
func (c *core) logExportHandler(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := newQueryParams(r)
		format, query := q.str("format"), logQuery(q, kind)
		if err := q.err(); err != nil {
			writeServiceError(w, r, err)
			return
		}
		if format == "" {
			writeServiceError(w, r, services.Invalid(services.Field("format", services.RuleRequired)))
			return
		}
		export, err := c.logs.Export(r.Context(), actorOf(r), kind, format, query)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", export.ContentType())
		h.Set("Content-Disposition", security.ContentDisposition("attachment", export.FileName()))
		w.WriteHeader(http.StatusOK)
		if err := export.WriteTo(r.Context(), w); err != nil && r.Context().Err() == nil {
			slog.Warn("failed to write the log export", "kind", kind, "error", err)
		}
	}
}

// logPurgeHandler returns the handler of DELETE /api/v1/logs/<kind>.
func (c *core) logPurgeHandler(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := newQueryParams(r)
		before := q.timestamp("before")
		if err := q.err(); err != nil {
			writeServiceError(w, r, err)
			return
		}
		if before == nil {
			writeServiceError(w, r, services.Invalid(services.Field("before", services.RuleRequired)))
			return
		}
		out, err := c.logs.Purge(r.Context(), actorOf(r), kind, *before)
		writeResult(w, r, http.StatusOK, out, err)
	}
}

// handleAnonymizeAccessLogs serves POST /api/v1/logs/access/anonymize.
func (c *core) handleAnonymizeAccessLogs(w http.ResponseWriter, r *http.Request) {
	var in services.PrivacyRequest
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.logs.AnonymizeAccess(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}

// handleDeleteAccessLogs serves POST /api/v1/logs/access/delete.
func (c *core) handleDeleteAccessLogs(w http.ResponseWriter, r *http.Request) {
	var in services.PrivacyRequest
	if err := decodeBody(r, &in); err != nil {
		writeServiceError(w, r, err)
		return
	}
	out, err := c.logs.DeleteAccess(r.Context(), actorOf(r), in)
	writeResult(w, r, http.StatusOK, out, err)
}
