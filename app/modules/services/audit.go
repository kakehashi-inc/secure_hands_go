package services

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"maps"
	"os/user"
	"slices"
	"sync"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
)

// Target types of audit_logs.target_type.
const (
	TargetUser    = "user"
	TargetSession = "session"
	TargetGroup   = "group"
	TargetAPIKey  = "api_key"
)

// Audit actions of the accounts.
const (
	ActionLogin               = "auth.login"
	ActionLoginFailed         = "auth.login_failed"
	ActionReauth              = "auth.reauth"
	ActionReauthFailed        = "auth.reauth_failed"
	ActionLogout              = "auth.logout"
	ActionAccountLocked       = "auth.account_locked"
	ActionTOTPFailed          = "auth.totp_failed"
	ActionRecoveryCodeUsed    = "auth.recovery_code_used"
	ActionPasswordResetAsk    = "auth.password_reset_request"
	ActionPasswordReset       = "auth.password_reset"
	ActionSessionRevoke       = "session.revoke"
	ActionPasswordChange      = "user.password_change"
	ActionEmailChange         = "user.email_change"
	ActionUserCreate          = "user.create"
	ActionUserUpdate          = "user.update"
	ActionUserRoleChange      = "user.role_change"
	ActionUserPermissions     = "user.permissions_change"
	ActionUserPasswordReissue = "user.password_reissue"
	ActionUserDelete          = "user.delete"
	ActionUserAnonymize       = "user.anonymize"
	ActionTOTPEnable          = "user.totp_enable"
	ActionTOTPDisable         = "user.totp_disable"
	ActionRecoveryCodesRenew  = "user.recovery_codes_regenerate"
	ActionUserTOTPReset       = "user.totp_reset"
)

// Audit actions of the groups.
const (
	ActionGroupCreate       = "group.create"
	ActionGroupUpdate       = "group.update"
	ActionGroupDelete       = "group.delete"
	ActionGroupMemberAdd    = "group.member_add"
	ActionGroupMemberRemove = "group.member_remove"
	ActionGroupPermissions  = "group.permissions_change"
	ActionGroupE2EKeyCreate = "group.e2e_key_create"
	ActionGroupE2EKeyShare  = "group.e2e_key_share"
)

// Audit actions of the own end-to-end encryption key (target the user).
const (
	ActionE2EKeyCreate           = "e2e_key.create"
	ActionE2EKeyPassphraseChange = "e2e_key.passphrase_change"
	ActionE2EKeyRecoveryRotate   = "e2e_key.recovery_key_rotate"
	ActionE2EKeyReset            = "e2e_key.reset"
)

// Audit actions of the API keys.
const (
	ActionAPIKeyCreate   = "api_key.create"
	ActionAPIKeyUpdate   = "api_key.update"
	ActionAPIKeyRevoke   = "api_key.revoke"
	ActionAPIKeyDelete   = "api_key.delete"
	ActionAPIKeyShowFull = "api_key.show_full"
)

// Values of details.reason of session.revoke.
const (
	RevokeSelf           = "self"
	RevokeAdmin          = "admin"
	RevokePasswordChange = "password_change"
	RevokePasswordReset  = "password_reset"
	RevokeUserDeleted    = "user_deleted"
	RevokeTOTPChange     = "totp_change"
)

// Details of the rows: the user a change concerns, and for the CLI in local
// mode the OS user that ran the command (unknown when it cannot be found)
// and the mode.
const (
	detailUserID  = "user_id"
	detailOSUser  = "os_user"
	detailMode    = "mode"
	localMode     = "local"
	unknownOSUser = "unknown"
)

// Limits of the audit rows.
const (
	// auditUserAgentRunes caps the recorded User-Agent.
	auditUserAgentRunes = 256
	// MaxAuditDetailsBytes caps the JSON of details.
	MaxAuditDetailsBytes = 8192
)

// AuditEvent is one audited operation. The details name people and
// resources by internal id only, never by email address or name.
type AuditEvent struct {
	Action string
	// TargetType and TargetID name the resource; "" has none, and a
	// TargetID of 0 names the kind of resource only (such as settings).
	TargetType string
	TargetID   int64
	// Failure records the result failure instead of success.
	Failure bool
	Details map[string]any
}

// Audit records audit events: a row of audit_logs written in the
// transaction of the operation and, once it committed, a JSON line in the
// audit log file. The IP and the User-Agent follow logs.ip_mode. Once the
// transaction committed, it also publishes the change notifications of the
// recorded changes and of the others that the transaction queued
// (auditBatch.notify).
type Audit struct {
	snapshot func(context.Context) *settings.Snapshot
	files    *modules.LogFiles
	now      func() time.Time
	// Events, when set, receives the change notifications.
	Events *Events
}

// NewAudit returns the recorder of audit events under the settings returned
// by snapshot; nil files write no file.
func NewAudit(snapshot func(context.Context) *settings.Snapshot, files *modules.LogFiles) *Audit {
	return &Audit{snapshot: snapshot, files: files, now: time.Now}
}

// auditBatch collects the rows that one transaction recorded and the change
// notifications to publish once it committed.
type auditBatch struct {
	a      *Audit
	rows   []models.AuditLog
	events []Event
	// ipMode, when set, replaces logs.ip_mode of the snapshot for the rows
	// added after it was set: the transaction saves that mode.
	ipMode string
}

// add inserts the row of event e by actor (nil for the system) through q
// and queues the change notifications of e. An actor without a user and not
// local is anonymous.
func (b *auditBatch) add(ctx context.Context, q models.Querier, actor *Actor, e AuditEvent) error {
	row, err := b.a.row(ctx, actor, e, b.ipMode)
	if err != nil {
		return err
	}
	if err := models.InsertAuditLog(ctx, q, &row); err != nil {
		return err
	}
	b.rows = append(b.rows, row)
	b.notify(auditNotifications(e)...)
	return nil
}

// notify queues events to be published once the transaction committed. An
// event of the kind and the id of a queued one is merged into it.
func (b *auditBatch) notify(events ...Event) {
	for _, e := range events {
		i := slices.IndexFunc(b.events, func(q Event) bool { return q.Kind == e.Kind && q.ID == e.ID })
		if i < 0 {
			b.events = append(b.events, Event{Kind: e.Kind, ID: e.ID})
			i = len(b.events) - 1
		}
		b.events[i].merge(e)
	}
}

// done appends the collected rows to the audit log file and publishes the
// queued notifications.
func (b *auditBatch) done(ctx context.Context) {
	for _, row := range b.rows {
		b.a.writeFile(row)
	}
	b.a.Events.Publish(ctx, b.events...)
}

// inTx runs fn in a write transaction of db (BEGIN IMMEDIATE) with a batch
// of audit rows and, once the transaction committed, writes the rows to the
// audit log file and publishes the notifications of the batch.
func (a *Audit) inTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx, audit *auditBatch) error) error {
	batch := &auditBatch{a: a}
	if err := inTx(ctx, db, func(tx *sql.Tx) error { return fn(tx, batch) }); err != nil {
		return err
	}
	batch.done(ctx)
	return nil
}

// Notify publishes events at once, for changes made outside a transaction
// of the audit.
func (a *Audit) Notify(ctx context.Context, events ...Event) {
	a.Events.Publish(ctx, events...)
}

// auditNotifications returns the change notifications of the audited
// change e: session.revoked for an ended session, user.changed and
// me.changed for a changed user (a reset password and a change of
// two-factor authentication included), me.changed for a changed end-to-end
// key and for new or used recovery codes, group.changed for a changed group
// or group key (with the member added or removed) and also resync for a
// deleted group, and api_key.changed for a changed key (with its owner).
// Other actions notify nothing.
func auditNotifications(e AuditEvent) []Event {
	switch e.Action {
	case ActionLogout, ActionSessionRevoke:
		return []Event{{Kind: EventSessionRevoked, Sessions: []int64{e.TargetID}}}
	case ActionUserCreate, ActionUserUpdate, ActionUserRoleChange, ActionUserPermissions, ActionUserPasswordReissue,
		ActionUserDelete, ActionUserAnonymize, ActionEmailChange, ActionPasswordChange, ActionPasswordReset,
		ActionTOTPEnable, ActionTOTPDisable, ActionUserTOTPReset:
		return []Event{{Kind: EventUserChanged, ID: e.TargetID}, {Kind: EventMeChanged, ID: e.TargetID}}
	case ActionE2EKeyCreate, ActionE2EKeyPassphraseChange, ActionE2EKeyRecoveryRotate, ActionE2EKeyReset,
		ActionRecoveryCodesRenew, ActionRecoveryCodeUsed:
		return []Event{{Kind: EventMeChanged, ID: e.TargetID}}
	case ActionGroupCreate, ActionGroupUpdate, ActionGroupPermissions, ActionGroupMemberAdd, ActionGroupMemberRemove,
		ActionGroupE2EKeyCreate, ActionGroupE2EKeyShare:
		return []Event{{Kind: EventGroupChanged, ID: e.TargetID, Users: detailUsers(e)}}
	case ActionGroupDelete:
		return []Event{{Kind: EventGroupChanged, ID: e.TargetID}, {Kind: EventResync}}
	case ActionAPIKeyCreate, ActionAPIKeyUpdate, ActionAPIKeyRevoke, ActionAPIKeyDelete:
		return []Event{{Kind: EventAPIKeyChanged, ID: e.TargetID, Users: detailUsers(e)}}
	}
	return nil
}

// detailUsers returns the user named by details.user_id of e, if any.
func detailUsers(e AuditEvent) []int64 {
	if id, ok := e.Details[detailUserID].(int64); ok {
		return []int64{id}
	}
	return nil
}

// Record records events by actor in a transaction of their own.
func (a *Audit) Record(ctx context.Context, db *sql.DB, actor *Actor, events ...AuditEvent) error {
	return a.inTx(ctx, db, func(tx *sql.Tx, audit *auditBatch) error {
		for _, e := range events {
			if err := audit.add(ctx, tx, actor, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// row returns the audit_logs row of e by actor, recording the IP and the
// User-Agent by mode, or by logs.ip_mode of the snapshot when mode is "".
func (a *Audit) row(ctx context.Context, actor *Actor, e AuditEvent, mode string) (models.AuditLog, error) {
	if actor != nil && actor.Local {
		e.Details = localDetails(e.Details)
	}
	details := "{}"
	if len(e.Details) > 0 {
		raw, err := json.Marshal(e.Details, json.Deterministic(true))
		if err != nil {
			return models.AuditLog{}, err
		}
		if len(raw) > MaxAuditDetailsBytes {
			return models.AuditLog{}, fmt.Errorf("audit details of %s exceed %d bytes", e.Action, MaxAuditDetailsBytes)
		}
		details = string(raw)
	}
	row := models.AuditLog{
		OccurredAt: a.now().Unix(), ActorType: models.ActorSystem, Action: e.Action,
		Result: models.ResultSuccess, Details: details,
	}
	if e.Failure {
		row.Result = models.ResultFailure
	}
	if e.TargetType != "" {
		row.TargetType = &e.TargetType
		if e.TargetID != 0 {
			row.TargetID = &e.TargetID
		}
	}
	switch {
	case actor == nil:
		return row, nil
	case actor.Local:
		row.ActorType = models.ActorCLILocal
		return row, nil
	case actor.User.ID == 0:
		row.ActorType = models.ActorAnonymous
	case actor.APIKey != nil:
		row.ActorType = models.ActorAPIKey
		row.APIKeyID, row.APIKeyPrefix = &actor.APIKey.ID, &actor.APIKey.KeyPrefix
	default:
		row.ActorType = models.ActorUser
	}
	if actor.User.ID != 0 {
		row.ActorUserID, row.ActorName = &actor.User.ID, &actor.User.Email
	}
	if mode == "" {
		mode = a.snapshot(ctx).String(settings.LogsIPMode)
	}
	if row.IP = RecordedIP(actor.IP, mode); row.IP != nil {
		row.UserAgent = RecordedUserAgent(actor.UserAgent, mode, auditUserAgentRunes)
	}
	return row, nil
}

// localDetails returns details with the OS user that runs the CLI in local
// mode and the mode local added.
func localDetails(details map[string]any) map[string]any {
	out := maps.Clone(details)
	if out == nil {
		out = map[string]any{}
	}
	out[detailOSUser], out[detailMode] = osUserName(), localMode
	return out
}

// osUserName returns the name of the OS user that runs the process, or
// unknown.
var osUserName = sync.OnceValue(func() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return unknownOSUser
})

// auditLine is a line of the audit log file: the columns of the row without
// actor_name, with occurred_at in RFC 3339 in the time zone of the OS.
type auditLine struct {
	ID           int64          `json:"id"`
	OccurredAt   string         `json:"occurred_at"`
	ActorType    string         `json:"actor_type"`
	ActorUserID  *int64         `json:"actor_user_id"`
	APIKeyID     *int64         `json:"api_key_id"`
	APIKeyPrefix *string        `json:"api_key_prefix"`
	Action       string         `json:"action"`
	TargetType   *string        `json:"target_type"`
	TargetID     *int64         `json:"target_id"`
	Result       string         `json:"result"`
	IP           *string        `json:"ip"`
	UserAgent    *string        `json:"user_agent"`
	Details      jsontext.Value `json:"details"`
}

// writeFile appends row to the audit log file.
func (a *Audit) writeFile(row models.AuditLog) {
	if !a.files.Writes(modules.LogAudit) {
		return
	}
	line, err := json.Marshal(auditLine{
		ID: row.ID, OccurredAt: i18n.FormatRFC3339(time.Unix(row.OccurredAt, 0), time.Local),
		ActorType: row.ActorType, ActorUserID: row.ActorUserID, APIKeyID: row.APIKeyID,
		APIKeyPrefix: row.APIKeyPrefix, Action: row.Action, TargetType: row.TargetType,
		TargetID: row.TargetID, Result: row.Result, IP: row.IP, UserAgent: row.UserAgent,
		Details: jsontext.Value(row.Details),
	})
	if err != nil {
		slog.Warn("failed to write an audit log line", "action", row.Action, "error", err)
		return
	}
	a.files.Write(modules.LogAudit, append(line, '\n'))
}
