package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/control"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
	"secure_hands/app/modules/settings"
)

// maxUnblockValueBytes caps the value of POST /unblock (the longest email
// address is 254 bytes).
const maxUnblockValueBytes = 254

// controlHandler builds the handler of the control socket. Every request
// needs "Authorization: Bearer <control token>" (401 otherwise); only the four
// control routes are served and everything else is a JSON 404. Control
// requests are not written to any access log.
func (c *core) controlHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !control.Authorized(r.Header.Get("Authorization"), c.controlToken) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid control token")
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == control.PathStatus:
			c.handleControlStatus(w, r)
		case r.Method == http.MethodPost && r.URL.Path == control.PathReload:
			c.handleControlReload(w, r)
		case r.Method == http.MethodPost && r.URL.Path == control.PathShutdown:
			c.handleControlShutdown(w, r)
		case r.Method == http.MethodPost && r.URL.Path == control.PathUnblock:
			c.handleControlUnblock(w, r)
		default:
			writeError(w, http.StatusNotFound, "not_found", "not found")
		}
	})
}

// handleControlStatus answers GET /status with the state of the server.
func (c *core) handleControlStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, c.status())
}

// status collects the values of GET /status. The public URL is the one saved
// when the server started, since server.* settings take effect only after a
// restart. Parts that the server does not run report their idle values (no
// connections, nothing sent, nothing dropped, no timer).
func (c *core) status() control.Status {
	now := time.Now()
	total, heap := modules.MemoryBytes()
	return control.Status{
		Status:                 "running",
		Version:                modules.AppVersion,
		PID:                    os.Getpid(),
		StartedAt:              i18n.NewUTCTime(c.startTime),
		UptimeSeconds:          int64(now.Sub(c.startTime) / time.Second),
		Listen:                 c.listen,
		PublicURL:              c.startSettings[settings.ServerPublicURL],
		TLS:                    c.cert != nil,
		DataDir:                c.dataDir,
		SchemaVersion:          c.schemaVersion,
		SSEConnections:         c.eventStreams(),
		Goroutines:             runtime.NumGoroutine(),
		MemoryTotalBytes:       total,
		MemoryHeapObjectsBytes: heap,
		NextTimerAt:            c.nextTimerAt(),
		Mail:                   c.mailStatus(),
		LogFiles:               c.logFilesStatus(),
	}
}

// mailStatus returns whether SMTP is set up and the deliveries since the
// start.
func (c *core) mailStatus() control.MailStatus {
	if c.mailer == nil {
		return control.MailStatus{}
	}
	st := control.MailStatus{Configured: services.MailAvailable(c.settings.Snapshot(context.Background()))}
	m := c.mailer.Counters()
	st.Sent, st.Failed, st.LastFailureAt = m.Sent, m.Failed, i18n.OptionalUTCTime(m.LastFailureAt)
	if m.LastFailureStep != "" {
		st.LastFailureStage = &m.LastFailureStep
	}
	return st
}

// eventStreams returns the number of open event streams.
func (c *core) eventStreams() int {
	if c.events == nil {
		return 0
	}
	return c.events.Streams()
}

// nextTimerAt returns the computed next deadline of the expiry timer, or nil
// when it has none.
func (c *core) nextTimerAt() *i18n.UTCTime {
	if c.expiry == nil {
		return nil
	}
	at, ok := c.expiry.NextAt()
	if !ok {
		return nil
	}
	return i18n.OptionalUTCTime(at)
}

// logFilesStatus returns the write state of each kind of log file.
func (c *core) logFilesStatus() control.LogFilesStatus {
	stat := func(kind modules.LogKind) control.LogFileStatus {
		s := c.logFiles.Stats(kind)
		return control.LogFileStatus{Dropped: s.Dropped, LastFailureAt: i18n.OptionalUTCTime(s.LastFailureAt)}
	}
	return control.LogFilesStatus{
		App:    stat(modules.LogApp),
		Error:  stat(modules.LogError),
		Auth:   stat(modules.LogAuth),
		Access: stat(modules.LogAccess),
		Audit:  stat(modules.LogAudit),
	}
}

// handleControlReload answers POST /reload: it runs every reloader in order
// and reports the saved server.* settings that differ from the values read at
// start, which take effect only after a restart.
func (c *core) handleControlReload(w http.ResponseWriter, _ *http.Request) {
	result, err := c.reload()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// reload runs every reloader, also after one of them fails, and computes
// restart_required. The failures are returned together.
func (c *core) reload() (*control.ReloadResult, error) {
	reloaded := []string{}
	var errs []error
	for _, r := range c.reloaders {
		if err := r.fn(); err != nil {
			errs = append(errs, fmt.Errorf("failed to reload %s: %w", r.name, err))
			continue
		}
		reloaded = append(reloaded, r.name)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	current, err := serverSettings(c.db)
	if err != nil {
		return nil, fmt.Errorf("failed to read settings: %w", err)
	}
	return &control.ReloadResult{Reloaded: reloaded, RestartRequired: changedKeys(c.startSettings, current)}, nil
}

// handleControlShutdown answers POST /shutdown with 202 and starts the
// shutdown once the response is written.
func (c *core) handleControlShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusAccepted, control.ShutdownResult{Status: "stopping"})
	c.requestStop()
}

// handleControlUnblock answers POST /unblock: it validates the JSON body
// {kind:"email"|"ip", value} and clears the matching rate-limit records.
func (c *core) handleControlUnblock(w http.ResponseWriter, r *http.Request) {
	req, err := decodeUnblock(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	cleared := 0
	if c.unblock != nil {
		cleared = c.unblock(req.Kind, req.Value)
	}
	writeJSON(w, http.StatusOK, control.UnblockResult{Cleared: cleared})
}

// decodeUnblock reads and validates the body of POST /unblock. An IP value
// must be one IPv4 or IPv6 address; an email value must contain "@".
func decodeUnblock(w http.ResponseWriter, r *http.Request) (*control.UnblockRequest, error) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return nil, errors.New("the body must be application/json")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, modules.ControlMaxBodyBytes))
	dec.DisallowUnknownFields()
	var req control.UnblockRequest
	if err := dec.Decode(&req); err != nil {
		return nil, errors.New("the body is not a valid unblock request")
	}
	if dec.More() {
		return nil, errors.New("the body has more than one JSON value")
	}
	req.Value = strings.TrimSpace(req.Value)
	if req.Value == "" || len(req.Value) > maxUnblockValueBytes {
		return nil, errors.New("value must be 1 to 254 bytes")
	}
	switch req.Kind {
	case control.UnblockIP:
		addr, err := netip.ParseAddr(req.Value)
		if err != nil {
			return nil, errors.New("value is not an IP address")
		}
		req.Value = addr.String()
	case control.UnblockEmail:
		if !strings.Contains(req.Value, "@") {
			return nil, errors.New("value is not an email address")
		}
	default:
		return nil, errors.New(`kind must be "email" or "ip"`)
	}
	return &req, nil
}
