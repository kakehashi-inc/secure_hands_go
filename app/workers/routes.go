package workers

import (
	"net/http"
	"strings"

	"secure_hands/app/models"
	"secure_hands/app/modules/services"
)

// route is one entry of the route table.
type route struct {
	// pattern is the ServeMux pattern "METHOD /path" without the base path.
	// A GET pattern also serves HEAD.
	pattern string
	handler http.HandlerFunc
	// auth is the authentication the route requires: the x-sh-auth of its
	// operation in Documents/openapi.json for the API routes, authNone for
	// the others.
	auth     authKind
	body     bodyRule
	deadline deadlineRule
	// states are the states other than active (of the session, or of the
	// user of an API key) in which a request may reach the route.
	states stateSet
	// reauth is how an API key request carries the re-authentication of
	// the route: the x-sh-reauth of its operation.
	reauth reauthMode
	// scopes are the API key scopes of the route, any one of which is
	// enough: the x-sh-scope of its operation. Routes without scopes take
	// any key.
	scopes []string
	// passive marks a route whose requests do not count as a use of the
	// session: its last use and idle deadline stay as they are.
	passive bool
}

// authKind is the authentication a route requires.
type authKind int

const (
	// authNone: a route outside the API. An API route that leaves auth at
	// this value is refused like one that requires authentication.
	authNone authKind = iota
	// authPublic: no authentication (x-sh-auth public).
	authPublic
	// authSession: the session cookie only (x-sh-auth session).
	authSession
	// authAny: the session cookie or an API key (x-sh-auth any).
	authAny
)

// stateSet is a set of the states other than active of a request.
type stateSet uint8

const (
	// stateMFAPending: a session waiting for its second factor.
	stateMFAPending stateSet = 1 << iota
	// statePasswordChange: a user who must change the password.
	statePasswordChange
	// stateTOTPEnrollment: a user who must enable two-factor
	// authentication.
	stateTOTPEnrollment
)

// has reports whether the set holds every state of t.
func (s stateSet) has(t stateSet) bool {
	return s&t == t
}

// reauthMode is how an API key request re-authenticates for a critical
// operation.
type reauthMode int

const (
	// reauthNone: the route is not a critical operation for API keys; the
	// X-SH-Reauth header is refused.
	reauthNone reauthMode = iota
	// reauthBody: the member reauth of the JSON body (x-sh-reauth body);
	// the X-SH-Reauth header is refused.
	reauthBody
	// reauthHeader: the X-SH-Reauth header (x-sh-reauth header).
	reauthHeader
)

// The scope lists of the route table.
var (
	scopesMeRead     = []string{models.ScopeMeRead}
	scopesMeWrite    = []string{models.ScopeMeWrite}
	scopesUsersRead  = []string{models.ScopeUsersRead}
	scopesUsersWrite = []string{models.ScopeUsersWrite}
	scopesLookup     = []string{models.ScopeRequestsWrite, models.ScopeFilesRead}
	scopesKeysRead   = []string{models.ScopeAPIKeysRead}
	scopesKeysWrite  = []string{models.ScopeAPIKeysWrite}
	scopesFilesRead  = []string{models.ScopeFilesRead}
	scopesFilesWrite = []string{models.ScopeFilesWrite}
	scopesFilesDel   = []string{models.ScopeFilesDelete}
	scopesBulk       = []string{models.ScopeFilesDelete, models.ScopeFilesWrite}
	scopesReqRead    = []string{models.ScopeRequestsRead}
	scopesReqWrite   = []string{models.ScopeRequestsWrite}
	scopesSetRead    = []string{models.ScopeSettingsRead}
	scopesSetWrite   = []string{models.ScopeSettingsWrite}
	scopesLogsRead   = []string{models.ScopeLogsRead}
	scopesLogsWrite  = []string{models.ScopeLogsWrite}
)

// routes is the route table of the public listener: every route of the web
// interface, the API, the public pages and the embedded files. Patterns
// under /api/ go to the API ServeMux and the others to the page ServeMux.
func (c *core) routes() []route {
	return []route{
		{pattern: "GET /healthz", handler: c.handleHealthz},
		{pattern: "GET /robots.txt", handler: c.handleRobots},
		{pattern: "GET /manifest.webmanifest", handler: c.handleManifest},
		{pattern: "GET /legal/LICENSE.txt", handler: c.handleLegal, deadline: deadlineProgress},
		{pattern: "GET /legal/NOTICE.txt", handler: c.handleLegal, deadline: deadlineProgress},
		{pattern: "GET /legal/THIRD_PARTY_LICENSES.txt", handler: c.handleLegal, deadline: deadlineProgress},
		{pattern: "GET /favicon.ico", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /assets/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /icons/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /boot/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /_sw/", handler: c.handleStatic, deadline: deadlineProgress},
		{pattern: "GET /branding/{name}", handler: c.handleBranding},
		{pattern: "GET /api/v1/openapi.json", handler: c.handleOpenAPI, auth: authAny, deadline: deadlineProgress},
		{pattern: "POST /api/v1/auth/login", handler: c.handleLogin, auth: authPublic, body: bodyJSON},
		{pattern: "GET /api/v1/auth/password-reset", handler: c.handlePasswordResetAvailability, auth: authPublic},
		{pattern: "POST /api/v1/auth/password-reset", handler: c.handleRequestPasswordReset, auth: authPublic, body: bodyJSON},
		{pattern: "POST /api/v1/auth/password-reset/check", handler: c.handleCheckPasswordReset, auth: authPublic,
			body: bodyJSON},
		{pattern: "POST /api/v1/auth/password-reset/complete", handler: c.handleCompletePasswordReset, auth: authPublic,
			body: bodyJSON},
		{pattern: "POST /api/v1/auth/totp", handler: c.handleVerifyTOTP, auth: authSession, body: bodyJSON, states: stateMFAPending},
		{pattern: "POST /api/v1/auth/reauth", handler: c.handleReauth, auth: authSession, body: bodyJSON, states: stateTOTPEnrollment},
		{pattern: "POST /api/v1/auth/logout", handler: c.handleLogout, auth: authSession,
			states: stateMFAPending | statePasswordChange | stateTOTPEnrollment},
		{pattern: "GET /api/v1/me", handler: c.handleGetMe, auth: authAny, scopes: scopesMeRead,
			states: statePasswordChange | stateTOTPEnrollment},
		{pattern: "PATCH /api/v1/me", handler: c.handleUpdateMe, auth: authAny, body: bodyJSON, scopes: scopesMeWrite},
		{pattern: "POST /api/v1/me/email-change", handler: c.handleRequestEmailChange, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/me/email-change/verify", handler: c.handleVerifyEmailChange, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite},
		{pattern: "DELETE /api/v1/me/email-change", handler: c.handleCancelEmailChange, auth: authAny, scopes: scopesMeWrite},
		{pattern: "POST /api/v1/me/password", handler: c.handleChangeMyPassword, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite, reauth: reauthBody, states: statePasswordChange},
		{pattern: "POST /api/v1/me/totp/setup", handler: c.handleStartTOTPSetup, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite, reauth: reauthBody, states: stateTOTPEnrollment},
		{pattern: "POST /api/v1/me/totp/enable", handler: c.handleEnableTOTP, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite, reauth: reauthBody, states: stateTOTPEnrollment},
		{pattern: "POST /api/v1/me/totp/disable", handler: c.handleDisableTOTP, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/me/totp/recovery-codes", handler: c.handleRegenerateRecoveryCodes, auth: authAny,
			body: bodyJSON, scopes: scopesMeWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/me/sessions", handler: c.handleListMySessions, auth: authAny, scopes: scopesMeRead},
		{pattern: "DELETE /api/v1/me/sessions", handler: c.handleRevokeMySessions, auth: authAny, scopes: scopesMeWrite},
		{pattern: "DELETE /api/v1/me/sessions/{id}", handler: c.handleRevokeMySession, auth: authAny, scopes: scopesMeWrite},
		{pattern: "POST /api/v1/me/sessions/revoke-others", handler: c.handleRevokeOtherSessions, auth: authSession},
		{pattern: "GET /api/v1/me/groups", handler: c.handleListMyGroups, auth: authAny, scopes: scopesMeRead},
		{pattern: "GET /api/v1/me/groups/{id}/e2e-keys", handler: c.handleGetMyGroupKeys, auth: authAny,
			scopes: scopesMeRead},
		{pattern: "POST /api/v1/me/groups/{id}/e2e-keys", handler: c.handleCreateMyGroupKey, auth: authAny,
			body: bodyJSON, scopes: scopesMeWrite},
		{pattern: "POST /api/v1/me/groups/{id}/e2e-key-shares", handler: c.handleShareMyGroupKey, auth: authAny,
			body: bodyJSON, scopes: scopesMeWrite},
		{pattern: "GET /api/v1/me/e2e-key", handler: c.handleGetMyE2EKey, auth: authAny, scopes: scopesMeRead},
		{pattern: "PUT /api/v1/me/e2e-key", handler: c.handleCreateMyE2EKey, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite},
		{pattern: "PATCH /api/v1/me/e2e-key", handler: c.handleUpdateMyE2EKey, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite, reauth: reauthBody},
		{pattern: "DELETE /api/v1/me/e2e-key", handler: c.handleResetMyE2EKey, auth: authAny, scopes: scopesMeWrite,
			reauth: reauthHeader},
		{pattern: "GET /api/v1/me/e2e-key/pending-shares", handler: c.handleListPendingShares, auth: authAny,
			scopes: scopesMeRead},
		{pattern: "GET /api/v1/users/lookup", handler: c.handleLookupUser, auth: authAny, scopes: scopesLookup},
		{pattern: "GET /api/v1/users", handler: c.handleListUsers, auth: authAny, scopes: scopesUsersRead},
		{pattern: "POST /api/v1/users", handler: c.handleCreateUser, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/users/{id}", handler: c.handleGetUser, auth: authAny, scopes: scopesUsersRead},
		{pattern: "PATCH /api/v1/users/{id}", handler: c.handleUpdateUser, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "DELETE /api/v1/users/{id}", handler: c.handleDeleteUser, auth: authAny,
			scopes: scopesUsersWrite, reauth: reauthHeader},
		{pattern: "PUT /api/v1/users/{id}/permissions", handler: c.handleSetUserPermissions, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/users/{id}/password-reissue", handler: c.handleReissuePassword, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/users/{id}/totp-reset", handler: c.handleResetUserTOTP, auth: authAny,
			scopes: scopesUsersWrite, reauth: reauthHeader},
		{pattern: "GET /api/v1/users/{id}/sessions", handler: c.handleListUserSessions, auth: authAny, scopes: scopesUsersRead},
		{pattern: "DELETE /api/v1/users/{id}/sessions", handler: c.handleRevokeUserSessions, auth: authAny,
			scopes: scopesUsersWrite},
		{pattern: "POST /api/v1/users/{id}/anonymize", handler: c.handleAnonymizeUser, auth: authAny,
			scopes: scopesUsersWrite, reauth: reauthHeader},
		{pattern: "GET /api/v1/groups/lookup", handler: c.handleLookupGroup, auth: authAny, scopes: scopesLookup},
		{pattern: "GET /api/v1/groups", handler: c.handleListGroups, auth: authAny, scopes: scopesUsersRead},
		{pattern: "POST /api/v1/groups", handler: c.handleCreateGroup, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/groups/{id}", handler: c.handleGetGroup, auth: authAny, scopes: scopesUsersRead},
		{pattern: "PATCH /api/v1/groups/{id}", handler: c.handleUpdateGroup, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite},
		{pattern: "DELETE /api/v1/groups/{id}", handler: c.handleDeleteGroup, auth: authAny,
			scopes: scopesUsersWrite, reauth: reauthHeader},
		{pattern: "PUT /api/v1/groups/{id}/permissions", handler: c.handleSetGroupPermissions, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/groups/{id}/members", handler: c.handleListGroupMembers, auth: authAny, scopes: scopesUsersRead},
		{pattern: "POST /api/v1/groups/{id}/members", handler: c.handleAddGroupMember, auth: authAny, body: bodyJSON,
			scopes: scopesUsersWrite, reauth: reauthBody},
		{pattern: "PUT /api/v1/groups/{id}/members/{user_id}", handler: c.handlePutGroupMember, auth: authAny,
			scopes: scopesUsersWrite, reauth: reauthHeader},
		{pattern: "DELETE /api/v1/groups/{id}/members/{user_id}", handler: c.handleRemoveGroupMember, auth: authAny,
			scopes: scopesUsersWrite, reauth: reauthHeader},
		{pattern: "GET /api/v1/api-keys", handler: c.handleListAPIKeys, auth: authAny, scopes: scopesKeysRead},
		{pattern: "POST /api/v1/api-keys", handler: c.handleCreateAPIKey, auth: authAny, body: bodyJSON,
			scopes: scopesKeysWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/api-keys/{id}", handler: c.handleGetAPIKey, auth: authAny, scopes: scopesKeysRead},
		{pattern: "PATCH /api/v1/api-keys/{id}", handler: c.handleUpdateAPIKey, auth: authAny, body: bodyJSON,
			scopes: scopesKeysWrite},
		{pattern: "DELETE /api/v1/api-keys/{id}", handler: c.handleDeleteAPIKey, auth: authAny, scopes: scopesKeysWrite},
		{pattern: "POST /api/v1/api-keys/{id}/revoke", handler: c.handleRevokeAPIKey, auth: authAny, scopes: scopesKeysWrite},
		{pattern: "GET /api/v1/events", handler: c.handleEvents, auth: authSession, deadline: deadlineProgress, passive: true},
		{pattern: "GET /api/v1/system/info", handler: c.handleSystemInfo, auth: authAny},
		{pattern: "GET /api/v1/system/config", handler: c.handleSystemConfig, auth: authAny},
		{pattern: "GET /api/v1/system/timezones", handler: c.handleListTimezones, auth: authAny},
		{pattern: "GET /api/v1/system/storage", handler: c.handleListStorage, auth: authAny, scopes: scopesSetRead},
		{pattern: "PUT /api/v1/system/storage", handler: c.handleSetStorageTarget, auth: authAny, body: bodyJSON,
			deadline: deadlineCompletion, scopes: scopesSetWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/system/storage/test", handler: c.handleTestStorage, auth: authAny, body: bodyJSON,
			deadline: deadlineCompletion, scopes: scopesSetWrite, reauth: reauthBody},
		{pattern: "PATCH /api/v1/system/storage/{id}", handler: c.handleUpdateStorage, auth: authAny, body: bodyJSON,
			deadline: deadlineCompletion, scopes: scopesSetWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/system/mail/test", handler: c.handleSendTestMail, auth: authAny, body: bodyJSON,
			scopes: scopesSetWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/system/status", handler: c.handleGetStatus, auth: authAny, scopes: scopesSetRead},
		{pattern: "GET /api/v1/system/stats", handler: c.handleGetStats, auth: authAny, scopes: scopesSetRead},
		{pattern: "GET /api/v1/settings", handler: c.handleGetSettings, auth: authAny, scopes: scopesSetRead},
		{pattern: "PATCH /api/v1/settings", handler: c.handleUpdateSettings, auth: authAny, body: bodyJSON,
			scopes: scopesSetWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/settings/schema", handler: c.handleGetSettingsSchema, auth: authAny, scopes: scopesSetRead},
		{pattern: "PUT /api/v1/settings/logo", handler: c.handlePutLogo, auth: authAny, body: bodyImage,
			scopes: scopesSetWrite, reauth: reauthHeader},
		{pattern: "DELETE /api/v1/settings/logo", handler: c.handleDeleteLogo, auth: authAny, scopes: scopesSetWrite,
			reauth: reauthHeader},
		{pattern: "GET /api/v1/logs/audit", handler: c.handleListAuditLogs, auth: authAny, scopes: scopesLogsRead},
		{pattern: "DELETE /api/v1/logs/audit", handler: c.logPurgeHandler(services.LogKindAudit), auth: authAny,
			scopes: scopesLogsWrite, reauth: reauthHeader},
		{pattern: "GET /api/v1/logs/audit/export", handler: c.logExportHandler(services.LogKindAudit), auth: authAny,
			deadline: deadlineProgress, scopes: scopesLogsRead},
		{pattern: "GET /api/v1/logs/access", handler: c.handleListAccessLogs, auth: authAny, scopes: scopesLogsRead},
		{pattern: "DELETE /api/v1/logs/access", handler: c.logPurgeHandler(services.LogKindAccess), auth: authAny,
			scopes: scopesLogsWrite, reauth: reauthHeader},
		{pattern: "GET /api/v1/logs/access/export", handler: c.logExportHandler(services.LogKindAccess), auth: authAny,
			deadline: deadlineProgress, scopes: scopesLogsRead},
		{pattern: "POST /api/v1/logs/access/anonymize", handler: c.handleAnonymizeAccessLogs, auth: authAny,
			body: bodyJSON, scopes: scopesLogsWrite, reauth: reauthBody},
		{pattern: "POST /api/v1/logs/access/delete", handler: c.handleDeleteAccessLogs, auth: authAny,
			body: bodyJSON, scopes: scopesLogsWrite, reauth: reauthBody},
		{pattern: "GET /api/v1/files", handler: c.handleListFiles, auth: authAny, scopes: scopesFilesRead},
		{pattern: "GET /api/v1/files/e2e-index", handler: c.handleGetFileE2EIndex, auth: authAny,
			scopes: scopesFilesRead},
		{pattern: "POST /api/v1/files", handler: c.handleUploadFile, auth: authAny, body: bodyOctet,
			deadline: deadlineProgress, scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/files/bulk", handler: c.handleBulkFiles, auth: authAny, body: bodyJSON, scopes: scopesBulk},
		{pattern: "POST /api/v1/files/archive", handler: c.handleCreateArchive, auth: authAny, body: bodyJSON,
			scopes: scopesFilesRead},
		{pattern: "GET /api/v1/files/archive/{ticket}/content", handler: c.handleDownloadArchive, auth: authAny,
			deadline: deadlineProgress, scopes: scopesFilesRead},
		{pattern: "GET /api/v1/files/{id}", handler: c.handleGetFile, auth: authAny, scopes: scopesFilesRead},
		{pattern: "PATCH /api/v1/files/{id}", handler: c.handleUpdateFile, auth: authAny, body: bodyJSON,
			scopes: scopesFilesWrite},
		{pattern: "DELETE /api/v1/files/{id}", handler: c.handleDeleteFile, auth: authAny, scopes: scopesFilesDel},
		{pattern: "POST /api/v1/files/{id}/restore", handler: c.handleRestoreFile, auth: authAny, scopes: scopesFilesDel},
		{pattern: "POST /api/v1/files/{id}/duplicate", handler: c.handleDuplicateFile, auth: authAny, body: bodyJSON,
			scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/files/{id}/replace", handler: c.handleReplaceFile, auth: authAny, body: bodyJSON,
			scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/files/{id}/transfer", handler: c.handleTransferFile, auth: authAny, body: bodyJSON,
			scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/files/{id}/move-to-shared", handler: c.handleMoveToShared, auth: authAny,
			scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/files/{id}/regenerate-links", handler: c.handleRegenerateLinks, auth: authAny,
			body: bodyJSON, scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/files/{id}/hotlink", handler: c.handleCreateHotlink, auth: authAny, scopes: scopesFilesWrite},
		{pattern: "DELETE /api/v1/files/{id}/hotlink", handler: c.handleDeleteHotlink, auth: authAny, scopes: scopesFilesWrite},
		{pattern: "GET /api/v1/files/{id}/content", handler: c.handleDownloadFile, auth: authAny,
			deadline: deadlineProgress, scopes: scopesFilesRead},
		{pattern: "GET /api/v1/files/{id}/preview", handler: c.handlePreviewFile, auth: authSession,
			deadline: deadlineProgress},
		{pattern: "GET /api/v1/uploads", handler: c.handleListUploads, auth: authAny, scopes: scopesFilesRead},
		{pattern: "POST /api/v1/uploads", handler: c.handleCreateUpload, auth: authAny, body: bodyJSON,
			scopes: scopesFilesWrite},
		{pattern: "GET /api/v1/uploads/{id}", handler: c.handleGetUpload, auth: authAny, scopes: scopesFilesRead},
		{pattern: "DELETE /api/v1/uploads/{id}", handler: c.handleAbortUpload, auth: authAny, scopes: scopesFilesWrite},
		{pattern: "PUT /api/v1/uploads/{id}/chunks/{index}", handler: c.handlePutChunk, auth: authAny, body: bodyOctet,
			deadline: deadlineProgress, scopes: scopesFilesWrite},
		{pattern: "POST /api/v1/uploads/{id}/complete", handler: c.handleCompleteUpload, auth: authAny,
			deadline: deadlineCompletion, scopes: scopesFilesWrite},
		{pattern: "GET /api/v1/received-files", handler: c.handleListReceivedFiles, auth: authAny, scopes: scopesReqRead},
		{pattern: "GET /api/v1/received-files/e2e-index", handler: c.handleGetReceivedE2EIndex, auth: authAny,
			scopes: scopesReqRead},
		{pattern: "GET /api/v1/received-files/{id}/request-key", handler: c.handleGetDetachedRequestKey,
			auth: authAny, scopes: scopesReqRead},
		{pattern: "GET /api/v1/file-requests", handler: c.handleListFileRequests, auth: authAny, scopes: scopesReqRead},
		{pattern: "POST /api/v1/file-requests", handler: c.handleCreateFileRequest, auth: authAny, body: bodyJSON,
			scopes: scopesReqWrite},
		{pattern: "GET /api/v1/file-requests/{id}", handler: c.handleGetFileRequest, auth: authAny, scopes: scopesReqRead},
		{pattern: "PATCH /api/v1/file-requests/{id}", handler: c.handleUpdateFileRequest, auth: authAny, body: bodyJSON,
			scopes: scopesReqWrite},
		{pattern: "DELETE /api/v1/file-requests/{id}", handler: c.handleDeleteFileRequest, auth: authAny,
			scopes: scopesReqWrite},
		{pattern: "POST /api/v1/file-requests/{id}/restore", handler: c.handleRestoreFileRequest, auth: authAny,
			scopes: scopesReqWrite},
		{pattern: "POST /api/v1/file-requests/{id}/regenerate-link", handler: c.handleRegenerateFileRequestLink,
			auth: authAny, scopes: scopesReqWrite},
		{pattern: "POST /api/v1/file-requests/{id}/move-to-shared", handler: c.handleMoveFileRequestToShared,
			auth: authAny, body: bodyJSON, scopes: scopesReqWrite},
		{pattern: "POST /api/v1/file-requests/{id}/transfer", handler: c.handleTransferFileRequest, auth: authAny,
			body: bodyJSON, scopes: scopesReqWrite},
		{pattern: "GET /api/v1/file-requests/{id}/members", handler: c.handleListFileRequestMembers, auth: authAny,
			scopes: scopesReqRead},
		{pattern: "POST /api/v1/file-requests/{id}/members", handler: c.handleAddFileRequestMember, auth: authAny,
			body: bodyJSON, scopes: scopesReqWrite},
		{pattern: "PUT /api/v1/file-requests/{id}/members/{user_id}", handler: c.handlePutFileRequestMember,
			auth: authAny, scopes: scopesReqWrite},
		{pattern: "DELETE /api/v1/file-requests/{id}/members/{user_id}", handler: c.handleRemoveFileRequestMember,
			auth: authAny, scopes: scopesReqWrite},
		{pattern: "PUT /api/v1/file-requests/{id}/member-groups/{group_id}", handler: c.handlePutFileRequestMemberGroup,
			auth: authAny, scopes: scopesReqWrite},
		{pattern: "DELETE /api/v1/file-requests/{id}/member-groups/{group_id}",
			handler: c.handleRemoveFileRequestMemberGroup, auth: authAny, scopes: scopesReqWrite},
		{pattern: "GET /api/v1/file-requests/{id}/files", handler: c.handleListFileRequestFiles, auth: authAny,
			scopes: scopesReqRead},
		{pattern: "GET /api/v1/file-requests/{id}/keys", handler: c.handleGetFileRequestKeys, auth: authAny,
			scopes: scopesReqRead},
		{pattern: "POST /api/v1/file-requests/{id}/keys", handler: c.handleRotateFileRequestKey, auth: authAny,
			body: bodyJSON, scopes: scopesReqWrite},
		{pattern: "GET /api/v1/file-requests/{id}/key-recipients", handler: c.handleListFileRequestKeyRecipients,
			auth: authAny, scopes: scopesReqRead},
		{pattern: "POST /api/v1/file-requests/{id}/key-shares", handler: c.handleShareFileRequestKey, auth: authAny,
			body: bodyJSON, scopes: scopesReqWrite},
		{pattern: "POST /api/v1/file-requests/{id}/archive", handler: c.handleCreateFileRequestArchive, auth: authAny,
			body: bodyJSON, scopes: scopesFilesRead},
		{pattern: "GET /api/v1/me/saved-filters", handler: c.handleListSavedFilters, auth: authAny, scopes: scopesMeRead},
		{pattern: "POST /api/v1/me/saved-filters", handler: c.handleCreateSavedFilter, auth: authAny, body: bodyJSON,
			scopes: scopesMeWrite},
		{pattern: "PATCH /api/v1/me/saved-filters/{id}", handler: c.handleUpdateSavedFilter, auth: authAny,
			body: bodyJSON, scopes: scopesMeWrite},
		{pattern: "DELETE /api/v1/me/saved-filters/{id}", handler: c.handleDeleteSavedFilter, auth: authAny,
			scopes: scopesMeWrite},
		{pattern: "GET /api/v1/public/shares/{token}", handler: c.handleGetPublicShare, auth: authPublic},
		{pattern: "POST /api/v1/public/shares/{token}/unlock", handler: c.handleUnlockPublicShare, auth: authPublic,
			body: bodyJSON},
		{pattern: "GET /api/v1/public/requests/{token}", handler: c.handleGetPublicRequest, auth: authPublic},
		{pattern: "POST /api/v1/public/requests/{token}/unlock", handler: c.handleUnlockPublicRequest, auth: authPublic,
			body: bodyJSON},
		{pattern: "POST /api/v1/public/requests/{token}/uploads", handler: c.handleCreatePublicUpload, auth: authPublic,
			body: bodyJSON},
		{pattern: "GET /api/v1/public/requests/{token}/my-files", handler: c.handleListMyFiles, auth: authPublic},
		{pattern: "GET /api/v1/public/requests/{token}/my-files/{id}/content", handler: c.handleDownloadMyFile,
			auth: authPublic, deadline: deadlineProgress},
		{pattern: "PATCH /api/v1/public/requests/{token}/my-files/{id}", handler: c.handleUpdateMyFile, auth: authPublic,
			body: bodyJSON},
		{pattern: "DELETE /api/v1/public/requests/{token}/my-files/{id}", handler: c.handleDeleteMyFile,
			auth: authPublic},
		{pattern: "POST /api/v1/public/requests/{token}/my-files/{id}/restore", handler: c.handleRestoreMyFile,
			auth: authPublic},
		{pattern: "GET /api/v1/public/uploads/{id}", handler: c.handleGetPublicUpload, auth: authPublic},
		{pattern: "DELETE /api/v1/public/uploads/{id}", handler: c.handleAbortPublicUpload, auth: authPublic},
		{pattern: "PUT /api/v1/public/uploads/{id}/chunks/{index}", handler: c.handlePutPublicChunk, auth: authPublic,
			body: bodyOctet, deadline: deadlineProgress},
		{pattern: "POST /api/v1/public/uploads/{id}/complete", handler: c.handleCompletePublicUpload, auth: authPublic,
			deadline: deadlineCompletion},
		{pattern: "GET /s/{token}", handler: c.handleSharePage, deadline: deadlineProgress},
		{pattern: "GET /r/{token}", handler: c.handleRequestPage, deadline: deadlineProgress},
		{pattern: "GET /dl/{token}", handler: c.handleDirectDownload, deadline: deadlineProgress},
		{pattern: "GET /i/{token}", handler: c.handleHotlink, deadline: deadlineProgress},
		{pattern: "GET /d", handler: c.legacyQueryHandler(services.LegacyToPage)},
		{pattern: "GET /d/{id}", handler: c.legacyPathHandler(services.LegacyToPage)},
		{pattern: "GET /d/{id}/{name...}", handler: c.legacyPathHandler(services.LegacyToPage)},
		{pattern: "GET /d/", handler: c.handleLegacyOther},
		{pattern: "GET /downloadFile", handler: c.legacyQueryHandler(services.LegacyToDownload)},
		{pattern: "GET /downloadFile/", handler: c.handleLegacyOther},
		{pattern: "GET /dh", handler: c.handleLegacyOther},
		{pattern: "GET /dh/{id}", handler: c.legacyPathHandler(services.LegacyToDownload)},
		{pattern: "GET /dh/{id}/{name...}", handler: c.legacyPathHandler(services.LegacyToDownload)},
		{pattern: "GET /dh/", handler: c.handleLegacyOther},
		{pattern: "GET /h", handler: c.handleLegacyOther},
		{pattern: "GET /h/{id}", handler: c.legacyPathHandler(services.LegacyToHotlink)},
		{pattern: "GET /h/{id}/{$}", handler: c.legacyPathHandler(services.LegacyToHotlink)},
		{pattern: "GET /h/", handler: c.handleLegacyOther},
		{pattern: "GET /hotlink", handler: c.handleLegacyOther},
		{pattern: "GET /hotlink/{id}", handler: c.legacyPathHandler(services.LegacyToHotlink)},
		{pattern: "GET /hotlink/{id}/{$}", handler: c.legacyPathHandler(services.LegacyToHotlink)},
		{pattern: "GET /hotlink/", handler: c.handleLegacyOther},
		{pattern: "GET /{$}", handler: c.handleIndex, deadline: deadlineProgress},
		{pattern: "GET /", handler: c.handleFallback, deadline: deadlineProgress},
	}
}

// isAPIPattern reports whether the path of a route pattern is under /api/.
func isAPIPattern(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return strings.HasPrefix(path, "/api/")
}

// webHandler returns the handler of the public listener for the route table.
func (c *core) webHandler() http.Handler {
	return c.buildHandler(c.routes())
}

// buildHandler builds the handler of the public listener for routes. After
// the base path is removed, /api and the paths under /api/ go to the API
// ServeMux and every other path to the page ServeMux.
func (c *core) buildHandler(routes []route) http.Handler {
	pages, api := http.NewServeMux(), http.NewServeMux()
	for _, rt := range routes {
		mux := pages
		if isAPIPattern(rt.pattern) {
			mux = api
		}
		mux.Handle(rt.pattern, c.wrapRoute(rt))
	}
	apiHandler := serveAPI(api)
	dispatch := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/api" || strings.HasPrefix(p, "/api/"):
			apiHandler.ServeHTTP(w, r)
		case strings.HasPrefix(p, "/"):
			pages.ServeHTTP(w, r)
		default:
			// "OPTIONS *" and other request targets that are not a path.
			http.NotFound(w, r)
		}
	})
	return c.outer(c.site.stripBasePath(dispatch))
}

// serveAPI serves the API ServeMux. A request that no API route matches is
// answered with the JSON 404 not_found with params.reason no_route, or with
// the JSON 405 method_not_allowed and the Allow header when routes of other
// methods match the path.
func serveAPI(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordOf(r).api = true
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		probe := &statusRecorder{header: http.Header{}}
		h.ServeHTTP(probe, r)
		if probe.status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", probe.header.Get("Allow"))
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		writeServiceError(w, r, services.NoRoute())
	})
}

// statusRecorder is a ResponseWriter that keeps the status and the header
// and discards the body.
type statusRecorder struct {
	header http.Header
	status int
}

func (s *statusRecorder) Header() http.Header { return s.header }

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return len(b), nil
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
}
