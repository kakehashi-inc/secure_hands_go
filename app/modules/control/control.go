// Package control implements the control channel between the CLI and a
// running server: HTTP/1.1 over the AF_UNIX socket control.sock in the data
// directory, authenticated with a bearer token derived from secret.key.
package control

import (
	"crypto/subtle"
	"encoding/base64"

	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/i18n"
)

// Paths of the control channel. Every other method and path is a JSON 404.
const (
	PathStatus   = "/status"   // GET
	PathReload   = "/reload"   // POST
	PathShutdown = "/shutdown" // POST
	PathUnblock  = "/unblock"  // POST
)

// TokenPrefix starts every control token.
const TokenPrefix = "shc_"

// Unblock kinds accepted by PathUnblock.
const (
	UnblockEmail = "email"
	UnblockIP    = "ip"
)

// Token returns the control token of the keyring: TokenPrefix followed by the
// base64url (no padding, 43 characters) of the key derived from the current
// generation for the purpose "control-token".
func Token(k *encryption.Keyring) (string, error) {
	key, err := k.Derive(encryption.PurposeControlToken)
	if err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(key), nil
}

// Authorized reports whether the Authorization header value is
// "Bearer <token>", comparing in constant time.
func Authorized(header, token string) bool {
	return subtle.ConstantTimeCompare([]byte(header), []byte("Bearer "+token)) == 1
}

// Status is the response of GET /status. Times are UTC and to the second;
// null when absent.
type Status struct {
	Status                 string         `json:"status"`
	Version                string         `json:"version"`
	PID                    int            `json:"pid"`
	StartedAt              i18n.UTCTime   `json:"started_at"`
	UptimeSeconds          int64          `json:"uptime_seconds"`
	Listen                 string         `json:"listen"`
	PublicURL              string         `json:"public_url"`
	TLS                    bool           `json:"tls"`
	DataDir                string         `json:"data_dir"`
	SchemaVersion          int64          `json:"schema_version"`
	SSEConnections         int            `json:"sse_connections"`
	ActiveTransfers        int            `json:"active_transfers"`
	Goroutines             int            `json:"goroutines"`
	MemoryTotalBytes       uint64         `json:"memory_total_bytes"`
	MemoryHeapObjectsBytes uint64         `json:"memory_heap_objects_bytes"`
	NextTimerAt            *i18n.UTCTime  `json:"next_timer_at"`
	Mail                   MailStatus     `json:"mail"`
	LogFiles               LogFilesStatus `json:"log_files"`
}

// MailStatus reports the mail sending counters since the server started.
type MailStatus struct {
	Configured       bool          `json:"configured"`
	Sent             int64         `json:"sent"`
	Failed           int64         `json:"failed"`
	LastFailureAt    *i18n.UTCTime `json:"last_failure_at"`
	LastFailureStage *string       `json:"last_failure_stage"`
}

// LogFilesStatus reports the write state of each kind of log file since the
// server started.
type LogFilesStatus struct {
	App    LogFileStatus `json:"app"`
	Error  LogFileStatus `json:"error"`
	Auth   LogFileStatus `json:"auth"`
	Access LogFileStatus `json:"access"`
	Audit  LogFileStatus `json:"audit"`
}

// LogFileStatus counts the lines dropped because the log file could not be
// written, and the time of the last failure.
type LogFileStatus struct {
	Dropped       int64         `json:"dropped"`
	LastFailureAt *i18n.UTCTime `json:"last_failure_at"`
}

// ReloadResult is the response of POST /reload: the parts that were reloaded
// and the saved server.* setting keys that take effect only after a restart.
type ReloadResult struct {
	Reloaded        []string `json:"reloaded"`
	RestartRequired []string `json:"restart_required"`
}

// ShutdownResult is the response of POST /shutdown.
type ShutdownResult struct {
	Status string `json:"status"`
}

// UnblockRequest is the body of POST /unblock.
type UnblockRequest struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// UnblockResult is the response of POST /unblock.
type UnblockResult struct {
	Cleared int `json:"cleared"`
}

// ErrorBody is the JSON body of every error response.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail describes an error with a stable code and a message.
type ErrorDetail struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Params  map[string]any `json:"params"`
}
