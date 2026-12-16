package cli

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// adminBackend is the part of a Backend that runs the operations of the
// administrators on the settings, the logo, the logs, the status of the
// server and the anonymization of deleted users.
type adminBackend interface {
	GetSettings(ctx context.Context) (services.SettingsValues, error)
	SettingsSchema(ctx context.Context) (services.SettingsSchema, error)
	// UpdateSettings saves in; ifMatch, when not empty, is the ETag of the
	// revision the change was made against.
	UpdateSettings(ctx context.Context, in services.SettingsPatch, applyIPMode bool, ifMatch string) (services.SettingsValues, error)
	PreviewSettings(ctx context.Context, in services.SettingsPatch, applyIPMode bool) (services.SettingsImpacts, error)
	// SendTestMail sends the test mail to to ("" for the address of the
	// key owner).
	SendTestMail(ctx context.Context, to string) (services.MailTestResult, error)
	PutLogo(ctx context.Context, contentType string, data []byte) error
	DeleteLogo(ctx context.Context) error

	ServerStatus(ctx context.Context) (serverStatus, error)
	Stats(ctx context.Context, q services.StatsQuery) (services.Stats, error)

	ListAuditLogs(ctx context.Context, q services.LogPageQuery) (services.AuditLogPage, error)
	ListAccessLogs(ctx context.Context, q services.LogPageQuery) (services.AccessLogPage, error)
	// ExportLogs starts the export of the log of kind in format; the
	// caller writes it and closes it.
	ExportLogs(ctx context.Context, kind, format string, q services.LogQuery) (logExport, error)
	PurgeLogs(ctx context.Context, kind string, before time.Time) (services.PurgeResult, error)
	AnonymizeAccessLogs(ctx context.Context, in services.PrivacyRequest) (services.PrivacyResult, error)
	DeleteAccessLogs(ctx context.Context, in services.PrivacyRequest) (services.PrivacyResult, error)

	AnonymizeUser(ctx context.Context, id int64) (services.AdminUserDetail, error)
}

// serverStatus is the status page with the state of the server process:
// Running is false when the local mode finds no running server, whose
// start, memory, mail counters and log files are then unknown.
type serverStatus struct {
	services.SystemStatus
	Running bool
}

// logExport is an export of a log to write: the name of its file and its
// content.
type logExport interface {
	// Name returns the name of the export file.
	Name() string
	// WriteTo writes the content to w.
	WriteTo(ctx context.Context, w io.Writer) error
	// Close releases the export.
	Close()
}

// settingsOps returns the settings operations of the local backend.
func (b *LocalBackend) settingsOps() *services.Settings {
	return services.NewSettings(b.users, b.keyring)
}

func (b *LocalBackend) GetSettings(ctx context.Context) (services.SettingsValues, error) {
	return b.settingsOps().Get(ctx, b.actor)
}

func (b *LocalBackend) SettingsSchema(ctx context.Context) (services.SettingsSchema, error) {
	return b.settingsOps().Schema(ctx, b.actor)
}

func (b *LocalBackend) UpdateSettings(ctx context.Context, in services.SettingsPatch, applyIPMode bool, ifMatch string) (services.SettingsValues, error) {
	out, err := b.settingsOps().Update(ctx, b.actor, in, applyIPMode, ifMatch)
	return out, b.wrote(err)
}

func (b *LocalBackend) PreviewSettings(ctx context.Context, in services.SettingsPatch, applyIPMode bool) (services.SettingsImpacts, error) {
	return b.settingsOps().Preview(ctx, b.actor, in, applyIPMode, "")
}

// SendTestMail sends the test mail with the saved SMTP settings, which the
// local mode reads when it opens the data directory.
func (b *LocalBackend) SendTestMail(ctx context.Context, to string) (services.MailTestResult, error) {
	if b.users.Mailer == nil {
		snapshot := func(context.Context) *settings.Snapshot { return b.snap }
		b.users.Mailer = services.NewMailer(snapshot, b.keyring, b.snap.String(settings.ServerPublicURL))
	}
	var in services.MailTestInput
	if to != "" {
		in.To = services.Value(to)
	}
	return b.settingsOps().SendTestMail(ctx, b.actor, in)
}

func (b *LocalBackend) PutLogo(ctx context.Context, contentType string, data []byte) error {
	return b.wrote(b.settingsOps().PutLogo(ctx, b.actor, contentType, data))
}

func (b *LocalBackend) DeleteLogo(ctx context.Context) error {
	return b.wrote(b.settingsOps().DeleteLogo(ctx, b.actor))
}

// ServerStatus collects the status page from the database and the data
// directory. The start, the memory, the mail counters and the log files
// come from the running server (GET /status of the control socket), with
// the warning of the dropped log lines; without a running server they are
// unknown.
func (b *LocalBackend) ServerStatus(ctx context.Context) (serverStatus, error) {
	store, err := b.storageOps()
	if err != nil {
		return serverStatus{}, err
	}
	var st *control.Status
	if b.status != nil {
		if st, err = b.status(ctx); err != nil {
			return serverStatus{}, err
		}
	}
	started := time.Now()
	if st != nil {
		started = st.StartedAt.Time()
	}
	page := services.NewStatusPage(b.users, store, b.dataDir, b.snap.String(settings.ServerPublicURL), started)
	out, err := page.Collect(ctx, b.actor)
	if err != nil || st == nil {
		return serverStatus{SystemStatus: out}, err
	}
	out.Server.UptimeSeconds = st.UptimeSeconds
	out.Memory = services.StatusMemory{TotalBytes: st.MemoryTotalBytes, HeapObjectsBytes: st.MemoryHeapObjectsBytes}
	out.Mail.Sent, out.Mail.Failed = st.Mail.Sent, st.Mail.Failed
	out.Mail.LastFailureAt, out.Mail.LastFailureStep = st.Mail.LastFailureAt, st.Mail.LastFailureStage
	file := func(l control.LogFileStatus) services.StatusLogFile {
		return services.StatusLogFile{Dropped: l.Dropped, LastFailureAt: l.LastFailureAt}
	}
	out.LogFiles = services.StatusLogFiles{
		App: file(st.LogFiles.App), Error: file(st.LogFiles.Error), Auth: file(st.LogFiles.Auth),
		Access: file(st.LogFiles.Access), Audit: file(st.LogFiles.Audit),
	}
	if kinds := droppedKinds(out.LogFiles); len(kinds) > 0 {
		out.Warnings = append(out.Warnings, services.StatusWarning{
			Code: services.WarningLogWriteFailed, Params: map[string]any{"kinds": kinds},
		})
	}
	return serverStatus{SystemStatus: out, Running: true}, nil
}

// droppedKinds returns the kinds of log files of l that dropped lines, in
// the order of modules.LogKinds.
func droppedKinds(l services.StatusLogFiles) []string {
	dropped := map[modules.LogKind]int64{
		modules.LogApp: l.App.Dropped, modules.LogError: l.Error.Dropped, modules.LogAuth: l.Auth.Dropped,
		modules.LogAccess: l.Access.Dropped, modules.LogAudit: l.Audit.Dropped,
	}
	var kinds []string
	for _, k := range modules.LogKinds {
		if dropped[k] > 0 {
			kinds = append(kinds, k.String())
		}
	}
	return kinds
}

// runningServerStatus returns the status of the server that runs on the
// data directory (GET /status of the control socket), or nil when no
// server runs. A server that holds the lock but does not answer is an
// ExitError.
func runningServerStatus(ctx context.Context) (*control.Status, error) {
	c, err := newControlClient(modules.ControlRequestTimeout)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, modules.ControlRequestTimeout)
	defer cancel()
	st, err := c.Status(ctx)
	if err == nil {
		return st, nil
	}
	running, rerr := serverRunning(err)
	switch {
	case rerr != nil:
		return nil, rerr
	case !running:
		return nil, nil
	}
	return nil, controlError(err)
}

func (b *LocalBackend) Stats(ctx context.Context, q services.StatsQuery) (services.Stats, error) {
	store, err := b.storageOps()
	if err != nil {
		return services.Stats{}, err
	}
	return services.NewStatusPage(b.users, store, b.dataDir, b.snap.String(settings.ServerPublicURL), time.Now()).Stats(ctx, b.actor, q)
}

func (b *LocalBackend) ListAuditLogs(ctx context.Context, q services.LogPageQuery) (services.AuditLogPage, error) {
	return services.NewLogs(b.users).ListAudit(ctx, b.actor, q)
}

func (b *LocalBackend) ListAccessLogs(ctx context.Context, q services.LogPageQuery) (services.AccessLogPage, error) {
	return services.NewLogs(b.users).ListAccess(ctx, b.actor, q)
}

func (b *LocalBackend) ExportLogs(ctx context.Context, kind, format string, q services.LogQuery) (logExport, error) {
	e, err := services.NewLogs(b.users).Export(ctx, b.actor, kind, format, q)
	if err != nil {
		return nil, err
	}
	return localExport{e}, nil
}

// localExport is the export of the local mode.
type localExport struct{ e *services.LogExport }

func (x localExport) Name() string { return x.e.FileName() }

func (x localExport) WriteTo(ctx context.Context, w io.Writer) error { return x.e.WriteTo(ctx, w) }

func (x localExport) Close() {}

func (b *LocalBackend) PurgeLogs(ctx context.Context, kind string, before time.Time) (services.PurgeResult, error) {
	out, err := services.NewLogs(b.users).Purge(ctx, b.actor, kind, before)
	return out, b.wrote(err)
}

func (b *LocalBackend) AnonymizeAccessLogs(ctx context.Context, in services.PrivacyRequest) (services.PrivacyResult, error) {
	out, err := services.NewLogs(b.users).AnonymizeAccess(ctx, b.actor, in)
	if in.DryRun {
		return out, err
	}
	return out, b.wrote(err)
}

func (b *LocalBackend) DeleteAccessLogs(ctx context.Context, in services.PrivacyRequest) (services.PrivacyResult, error) {
	out, err := services.NewLogs(b.users).DeleteAccess(ctx, b.actor, in)
	if in.DryRun {
		return out, err
	}
	return out, b.wrote(err)
}

func (b *LocalBackend) AnonymizeUser(ctx context.Context, id int64) (services.AdminUserDetail, error) {
	out, err := b.users.AnonymizeUser(ctx, b.actor, id)
	return out, b.wrote(err)
}

// remoteSettingsValues is the answer of GET and PATCH /settings as the
// remote mode reads it: each value kept as its JSON text.
type remoteSettingsValues struct {
	Revision int64                     `json:"revision"`
	Values   map[string]jsontext.Value `json:"values"`
}

// values returns v as the answer of the services, whose values are the
// JSON texts.
func (v remoteSettingsValues) values() services.SettingsValues {
	out := services.SettingsValues{Revision: v.Revision, Values: services.SettingValues{}}
	for k, raw := range v.Values {
		out.Values[k] = raw
	}
	return out
}

func (b *RemoteBackend) GetSettings(ctx context.Context) (services.SettingsValues, error) {
	var out remoteSettingsValues
	err := b.get(ctx, "/settings", nil, &out)
	return out.values(), err
}

func (b *RemoteBackend) SettingsSchema(ctx context.Context) (services.SettingsSchema, error) {
	var out services.SettingsSchema
	err := b.get(ctx, "/settings/schema", nil, &out)
	return out, err
}

// settingsQuery returns the query of PATCH /settings.
func settingsQuery(dryRun, applyIPMode bool) url.Values {
	q := url.Values{}
	if dryRun {
		q.Set("dry_run", "true")
	}
	if applyIPMode {
		q.Set("apply_ip_mode_to_existing", "true")
	}
	return q
}

func (b *RemoteBackend) UpdateSettings(ctx context.Context, in services.SettingsPatch, applyIPMode bool, ifMatch string) (services.SettingsValues, error) {
	var out remoteSettingsValues
	req := client.Request{Method: http.MethodPatch, Path: "/settings", Query: settingsQuery(false, applyIPMode), Body: &in, IfMatch: ifMatch}
	_, err := b.critical(ctx, req, func(r *services.Reauth) { in.Reauth = r }, &out)
	return out.values(), err
}

func (b *RemoteBackend) PreviewSettings(ctx context.Context, in services.SettingsPatch, applyIPMode bool) (services.SettingsImpacts, error) {
	var out services.SettingsImpacts
	_, err := b.do(ctx, client.Request{Method: http.MethodPatch, Path: "/settings", Query: settingsQuery(true, applyIPMode), Body: &in}, &out)
	return out, err
}

func (b *RemoteBackend) SendTestMail(ctx context.Context, to string) (services.MailTestResult, error) {
	var in services.MailTestInput
	if to != "" {
		in.To = services.Value(to)
	}
	var out services.MailTestResult
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: "/system/mail/test", Body: &in},
		func(r *services.Reauth) { in.Reauth = r }, &out)
	return out, err
}

func (b *RemoteBackend) PutLogo(ctx context.Context, contentType string, data []byte) error {
	req := client.Request{
		Method: http.MethodPut, Path: "/settings/logo", Raw: bytes.NewReader(data), RawLength: int64(len(data)),
		Header: http.Header{"Content-Type": {contentType}},
	}
	_, err := b.critical(ctx, req, nil, nil)
	return err
}

func (b *RemoteBackend) DeleteLogo(ctx context.Context) error {
	_, err := b.critical(ctx, client.Request{Method: http.MethodDelete, Path: "/settings/logo"}, nil, nil)
	return err
}

// ServerStatus returns the status page of the server (GET /system/status).
func (b *RemoteBackend) ServerStatus(ctx context.Context) (serverStatus, error) {
	var out services.SystemStatus
	err := b.get(ctx, "/system/status", nil, &out)
	return serverStatus{SystemStatus: out, Running: true}, err
}

func (b *RemoteBackend) Stats(ctx context.Context, q services.StatsQuery) (services.Stats, error) {
	query := url.Values{"granularity": {q.Granularity}}
	if q.From != nil {
		query.Set("from", i18n.NewUTCTime(*q.From).String())
	}
	if q.To != nil {
		query.Set("to", i18n.NewUTCTime(*q.To).String())
	}
	var out services.Stats
	err := b.get(ctx, "/system/stats", query, &out)
	return out, err
}

// logQueryValues returns the query parameters of the conditions q of a log
// list or export: the times in UTC and the events comma-separated.
func logQueryValues(q services.LogQuery) url.Values {
	v := url.Values{}
	if q.From != nil {
		v.Set("from", i18n.NewUTCTime(*q.From).String())
	}
	if q.To != nil {
		v.Set("to", i18n.NewUTCTime(*q.To).String())
	}
	if len(q.Events) > 0 {
		v.Set("event", strings.Join(q.Events, ","))
	}
	set := func(name, value string) {
		if value != "" {
			v.Set(name, value)
		}
	}
	id := func(name string, n int64) {
		if n != 0 {
			v.Set(name, strconv.FormatInt(n, 10))
		}
	}
	set("ip", q.IP)
	id("file_id", q.FileID)
	id("file_request_id", q.FileRequestID)
	set("result", q.Result)
	id("actor_user_id", q.ActorUserID)
	set("actor_email", q.ActorEmail)
	set("target_type", q.TargetType)
	id("target_id", q.TargetID)
	return v
}

// logPageValues returns the query parameters of a page of a log list.
func logPageValues(q services.LogPageQuery) url.Values {
	v := logQueryValues(q.LogQuery)
	for name, values := range pageQuery(q.Limit, q.Cursor, q.WithTotal) {
		v[name] = values
	}
	return v
}

func (b *RemoteBackend) ListAuditLogs(ctx context.Context, q services.LogPageQuery) (services.AuditLogPage, error) {
	var out services.AuditLogPage
	err := b.get(ctx, "/logs/audit", logPageValues(q), &out)
	return out, err
}

func (b *RemoteBackend) ListAccessLogs(ctx context.Context, q services.LogPageQuery) (services.AccessLogPage, error) {
	var out services.AccessLogPage
	err := b.get(ctx, "/logs/access", logPageValues(q), &out)
	return out, err
}

func (b *RemoteBackend) ExportLogs(ctx context.Context, kind, format string, q services.LogQuery) (logExport, error) {
	query := logQueryValues(q)
	query.Set("format", format)
	s, err := b.client.Stream(ctx, client.Request{Method: http.MethodGet, Path: "/logs/" + kind + "/export", Query: query})
	if err != nil {
		return nil, err
	}
	name := kind + "-logs." + format
	if _, params, err := mime.ParseMediaType(s.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		name = params["filename"]
	}
	return &remoteExport{s: s, name: name}, nil
}

// remoteExport is the export of the remote mode: the answer of the
// server, read as it arrives.
type remoteExport struct {
	s    *client.Stream
	name string
}

func (x *remoteExport) Name() string { return x.name }

func (x *remoteExport) WriteTo(_ context.Context, w io.Writer) error {
	_, err := io.Copy(w, x.s.Body)
	return err
}

func (x *remoteExport) Close() { _ = x.s.Body.Close() }

func (b *RemoteBackend) PurgeLogs(ctx context.Context, kind string, before time.Time) (services.PurgeResult, error) {
	var out services.PurgeResult
	_, err := b.critical(ctx, client.Request{
		Method: http.MethodDelete, Path: "/logs/" + kind, Query: url.Values{"before": {i18n.NewUTCTime(before).String()}},
	}, nil, &out)
	return out, err
}

// privacy sends the privacy operation at path: a dry run without the
// re-authentication, the operation itself with it in the body.
func (b *RemoteBackend) privacy(ctx context.Context, path string, in services.PrivacyRequest) (services.PrivacyResult, error) {
	var out services.PrivacyResult
	req := client.Request{Method: http.MethodPost, Path: path, Body: &in}
	if in.DryRun {
		_, err := b.do(ctx, req, &out)
		return out, err
	}
	_, err := b.critical(ctx, req, func(r *services.Reauth) { in.Reauth = r }, &out)
	return out, err
}

func (b *RemoteBackend) AnonymizeAccessLogs(ctx context.Context, in services.PrivacyRequest) (services.PrivacyResult, error) {
	return b.privacy(ctx, "/logs/access/anonymize", in)
}

func (b *RemoteBackend) DeleteAccessLogs(ctx context.Context, in services.PrivacyRequest) (services.PrivacyResult, error) {
	return b.privacy(ctx, "/logs/access/delete", in)
}

func (b *RemoteBackend) AnonymizeUser(ctx context.Context, id int64) (services.AdminUserDetail, error) {
	var out services.AdminUserDetail
	_, err := b.critical(ctx, client.Request{Method: http.MethodPost, Path: idPath("/users", id, "/anonymize")}, nil, &out)
	return out, err
}
