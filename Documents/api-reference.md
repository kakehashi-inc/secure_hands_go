# API reference - SecureHands

The JSON API of a SecureHands server. The server also gives the machine-readable description (OpenAPI 3.1) at `/api/v1/openapi.json`, and `secure_hands system openapi` prints it.

## Basics

### URL

The paths below are relative to `<public URL>/api/v1`. For a site at `https://files.example.org`, `GET /files` is `https://files.example.org/api/v1/files`.

### Authentication

Programs use an API key. Create one on the **API keys** screen or with `secure_hands apikey create`, and send it in the `Authorization` header.

```bash
curl -H "Authorization: Bearer shk_..." https://files.example.org/api/v1/files
```

- An API key can do what its scopes allow, within the current role and permissions of its owner. Each operation names the scope it needs. When it names several, any one of them is enough.
- The screens use the session cookie that `POST /auth/login` sets. With a session, requests that change state also send the `X-CSRF-Token` header with the `csrf_token` of the session.

| Scope | Allows |
| --- | --- |
| `files:read`, `files:write`, `files:delete` | Read, upload and change, and delete files |
| `requests:read`, `requests:write` | Read, and create and change file request links |
| `api_keys:read`, `api_keys:write` | Read, and create and change API keys |
| `me:read`, `me:write` | Read, and change your account |
| `logs:read`, `logs:write` | Read, and delete and anonymize logs |
| `users:read`, `users:write` | Read, and change users and groups |
| `settings:read`, `settings:write` | Read, and change settings and storage |

### Re-authentication

Important operations ask for the password of the user again. They are marked with "Re-authentication" below.

- API keys send the password, and the two-factor code when two-factor authentication is on, with every such request: in the `reauth` field of the body, or in the `X-SH-Reauth` header.
- Sessions call `POST /auth/reauth` first. It is valid for ten minutes.

### Requests and responses

- JSON bodies are `application/json`, up to 1 MiB. Unknown fields and duplicate keys are errors.
- IDs are integers, except the IDs of uploads. Times are UTC in RFC 3339, such as `2026-12-14T00:00:00Z`.
- With `PATCH`, an omitted field does not change, and `null` clears a field that can be cleared.
- Responses for a single resource carry an `ETag`. Send it in `If-Match` with `PATCH` or `DELETE` to make sure that nobody changed the resource in the meantime.
- Responses with status 201 for a new resource carry its URL in `Location`.

### Paging

Lists that page return `items` and `next_cursor`. Pass `next_cursor` as `cursor` to get the next page; it is `null` on the last page. `limit` is 1 to 200 (default 50), and `with_total=true` adds `total`.

### Errors

Errors have this form. Decide by `code` and `params`; `message` is for people.

```json
{"error": {"code": "not_found", "message": "...", "params": {}}}
```

| Status | Codes | Meaning |
| --- | --- | --- |
| 400 | `bad_request`, `validation_failed`, `invalid_cursor`, `digest_mismatch`, `policy_violation`, `too_many_chunks`, `verification_failed` | The request is wrong |
| 401 | `unauthenticated`, `login_failed`, `totp_failed`, `password_required`, `password_incorrect` | Not authenticated (for API keys `params.reason` is `invalid`, `revoked` or `expired`) |
| 403 | `forbidden`, `insufficient_scope`, `csrf_failed`, `cross_origin_rejected`, `reauth_required`, `reauth_failed`, `password_change_required`, `totp_enrollment_required`, `session_required`, `upload_revoked` | A permission or scope is missing, or re-authentication is required |
| 404 | `not_found`, `upload_not_found` | Does not exist, or the caller may not see it. `params.reason` is `no_route` when no operation has the URL |
| 405 | `method_not_allowed` | The URL does not accept the method |
| 409 | `state_conflict`, `last_admin`, `email_taken`, `group_name_taken`, `upload_incomplete`, `request_full` | Not possible in the current state |
| 410 | `upload_expired` | The upload has expired |
| 412 | `precondition_failed` | `If-Match` differs from the current ETag |
| 413 | `payload_too_large`, `quota_exceeded` | Too large, or over the storage limit |
| 415 | `unsupported_media_type` | The body has an unsupported type |
| 416 | `range_not_satisfiable` | The requested range is not valid |
| 429 | `rate_limited`, `concurrency_limited` | Too many requests (with `Retry-After`) or too many at once (without) |
| 500 | `internal_error` | Error of the server |
| 503 | `server_busy`, `storage_unavailable`, `mail_unavailable` | Busy (with `Retry-After`), or the storage or the mail server is unavailable |
| 507 | `insufficient_storage` | The server is out of disk space |

### Uploading a file

`POST /files` uploads a file in one request. Give the name, the expiration and the download limit as JSON in base64url without padding in the `X-SH-Upload-Options` header.

```bash
OPTIONS=$(printf '%s' '{"name":"report.pdf","expires_in":604800,"downloads_remaining":5}' \
  | base64 | tr -d '\n=' | tr '+/' '-_')
curl -X POST -T report.pdf \
  -H "Authorization: Bearer shk_..." \
  -H "Content-Type: application/octet-stream" \
  -H "X-SH-Upload-Options: $OPTIONS" \
  https://files.example.org/api/v1/files
```

Send a large file in chunks: start with `POST /uploads`, send each chunk with `PUT /uploads/{id}/chunks/{index}`, and finish with `POST /uploads/{id}/complete`.

## Contents

- [Sign-in](#sign-in)
- [Your account](#your-account)
- [Files](#files)
- [Received files](#received-files)
- [Uploads](#uploads)
- [File request links](#file-request-links)
- [Lookups](#lookups)
- [Users](#users)
- [Groups](#groups)
- [API keys](#api-keys)
- [Settings and storage](#settings-and-storage)
- [System](#system)
- [Logs](#logs)
- [Change notifications](#change-notifications)
- [Public pages](#public-pages)
- [Data types](#data-types)

## Sign-in

Sign-in, sign-out, re-authentication and password reset.

### POST /auth/login

**Sign in with the login ID and password**

Sets the session cookie. A login ID that is not an email address or not registered is checked against a dummy hash and answered 401 `login_failed` like a wrong password.

- Authentication: not required
- Request body: [LoginInput](#logininput)
- Response: 200 [LoginResult](#loginresult)
- Errors: 400, 401, 413, 415, 429, 503

### GET /auth/password-reset

**Tell whether password reset is available**

available is true only when `security.password_reset_enabled` is on and SMTP is configured.

- Authentication: not required
- Response: 200 [PasswordResetAvailability](#passwordresetavailability)
- Errors: 429, 503

### POST /auth/password-reset

**Request a password reset email**

Answers 204 at once whether or not the login ID is registered; the mail is sent afterwards. 429 `rate_limited` after 10 requests from the IP or 3 for the address within an hour. 403 forbidden (reason `feature_disabled`) when password reset is unavailable.

- Authentication: not required
- Request body: [PasswordResetRequest](#passwordresetrequest)
- Response: 204 no content
- Errors: 400, 403, 413, 415, 429, 503

### POST /auth/password-reset/check

**Check a password reset token without using it**

Does not use the token. Malformed, unknown and expired tokens are all 404 `not_found` and count against the limit of unknown tokens of the IP. 403 forbidden (reason `feature_disabled`) when password reset is unavailable.

- Authentication: not required
- Request body: [PasswordResetToken](#passwordresettoken)
- Response: 200 [PasswordResetCheck](#passwordresetcheck)
- Errors: 400, 403, 404, 413, 415, 429, 503

### POST /auth/password-reset/complete

**Set a new password with a reset token**

Invalid, expired and used tokens are all 404 `not_found`, also a token that expires while the request runs; of two completions with the same token only one succeeds. A missing or wrong two-factor code is 401 `totp_failed`. A token checks at most five two-factor codes, also when they arrive at once: the fifth wrong code removes the token, and a code beyond the fifth is 404 `not_found` without a check. Every session of the user is revoked and nobody is signed in. 403 forbidden (reason `feature_disabled`) when password reset is unavailable. A pending reset ends when the password is changed or reissued or the email address changes.

- Authentication: not required
- Request body: [PasswordResetComplete](#passwordresetcomplete)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 413, 415, 429, 503

### POST /auth/totp

**Complete sign-in with a two-factor code**

The only route a `mfa_pending` session may call besides logout. A session checks at most five codes, also when they arrive at once: a wrong code is 401 `totp_failed`, the fifth wrong code ends the session with 401 unauthenticated, and a code beyond the fifth is 401 unauthenticated without a check.

- Authentication: session only
- Request body: [TotpInput](#totpinput)
- Response: 200 [LoginResult](#loginresult)
- Errors: 400, 401, 403, 413, 415, 503

### POST /auth/reauth

**Re-authenticate the session for important operations**

Recovery codes are not accepted. Failures are 403 `reauth_failed` and count toward the login limit.

- Authentication: session only
- Request body: [ReauthInput](#reauthinput)
- Response: 204 no content
- Errors: 400, 401, 403, 413, 415, 503

### POST /auth/logout

**Sign out**

- Authentication: session only
- Response: 204 no content
- Errors: 401, 403, 503

## Your account

The caller's account, preferences, sessions, E2E keys and saved filters.

### GET /me

**Get the caller's account**

- Authentication: session or API key (scope `me:read`)
- Response: 200 [Me](#me)
- Errors: 401, 403, 503

### PATCH /me

**Update the caller's preferences**

`If-Match` is required when the body has `list_preferences`. Only a display name change is audited (`user.update`).

- Authentication: session or API key (scope `me:write`)
- Request body: [MeUpdate](#meupdate)
- Response: 200 [Me](#me)
- Errors: 400, 401, 403, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### POST /me/email-change

**Send a confirmation code to a new email address**

403 forbidden (reason `feature_disabled`) without SMTP. 429 `rate_limited` after one code mail within 60 seconds or five within an hour for the user; a request answered with 409 `email_taken` also counts as a code mail. 409 `email_taken`. 503 `mail_unavailable` when the code cannot be sent.

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [EmailChangeInput](#emailchangeinput)
- Response: 200 [EmailChangePending](#emailchangepending)
- Errors: 400, 401, 403, 409, 413, 415, 429, 503

### DELETE /me/email-change

**Cancel the pending email change**

- Authentication: session or API key (scope `me:write`)
- Response: 204 no content
- Errors: 401, 403, 503

### POST /me/email-change/verify

**Confirm the new email address with the code**

400 `verification_failed` (`params.remaining_attempts`). 409 `state_conflict` (reason `verification_expired`). 409 `email_taken`.

- Authentication: session or API key (scope `me:write`)
- Request body: [EmailChangeVerify](#emailchangeverify)
- Response: 200 [Me](#me)
- Errors: 400, 401, 403, 409, 413, 415, 503

### GET /me/groups

**List the caller's groups**

Members are {id, `display_name`, deleted?} for callers other than admins.

- Authentication: session or API key (scope `me:read`)
- Response: 200 [MyGroupList](#mygrouplist)
- Errors: 401, 403, 503

### GET /me/groups/{id}/e2e-keys

**Get the key generations of a group of the caller**

Members of the group only; others, admins included, get 403 forbidden (reason `not_group_member`).

- Authentication: session or API key (scope `me:read`)
- Response: 200 [GroupKeyring](#groupkeyring)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /me/groups/{id}/e2e-keys

**Register a new key generation for a group of the caller**

Accepted only when the group has no current generation, when `prev_group_key_id` is the current generation, or when no member holds the current generation; otherwise 409 `state_conflict` (reason `group_key_changed`). 409 `e2e_key_changed` when a wrap uses an outdated user key.

- Authentication: session or API key (scope `me:write`)
- Request body: [GroupKeyCreate](#groupkeycreate)
- Response: 201 [GroupKeyGeneration](#groupkeygeneration)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /me/groups/{id}/e2e-key-shares

**Register wraps of the current group key for members**

Only members that hold the current generation. 409 `state_conflict` (reason `e2e_key_changed` or `group_key_changed`).

- Authentication: session or API key (scope `me:write`)
- Request body: [GroupKeySharesInput](#groupkeysharesinput)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /me/password

**Change the caller's password**

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [PasswordChange](#passwordchange)
- Response: 204 no content
- Errors: 400, 401, 403, 413, 415, 503

### POST /me/totp/setup

**Start two-factor enrollment**

Allowed for API keys of users who must enroll.

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [ReauthOnly](#reauthonly)
- Response: 200 [TotpSetup](#totpsetup)
- Errors: 400, 401, 403, 413, 415, 503

### POST /me/totp/enable

**Finish two-factor enrollment**

Returns the recovery codes once.

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [TotpEnable](#totpenable)
- Response: 200 [RecoveryCodes](#recoverycodes)
- Errors: 400, 401, 403, 413, 415, 503

### POST /me/totp/disable

**Turn off two-factor authentication**

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [ReauthOnly](#reauthonly)
- Response: 204 no content
- Errors: 400, 401, 403, 413, 415, 503

### POST /me/totp/recovery-codes

**Replace the recovery codes**

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [ReauthOnly](#reauthonly)
- Response: 200 [RecoveryCodes](#recoverycodes)
- Errors: 400, 401, 403, 413, 415, 503

### GET /me/sessions

**List the caller's browser sessions**

- Authentication: session or API key (scope `me:read`)
- Response: 200 [SessionList](#sessionlist)
- Errors: 401, 403, 503

### DELETE /me/sessions

**Revoke every browser session of the caller**

Includes the current session. API keys stay valid.

- Authentication: session or API key (scope `me:write`)
- Response: 204 no content
- Errors: 401, 403, 503

### DELETE /me/sessions/{id}

**Revoke one browser session of the caller**

- Authentication: session or API key (scope `me:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /me/sessions/revoke-others

**Revoke every session but the current one**

- Authentication: session only
- Response: 204 no content
- Errors: 401, 403, 503

### GET /me/e2e-key

**Get the caller's E2E key**

null when the caller has no E2E key.

- Authentication: session or API key (scope `me:read`)
- Response: 200 [UserE2EKey](#usere2ekey) or null
- Errors: 401, 403, 503

### PUT /me/e2e-key

**Create the caller's E2E key**

409 `state_conflict` when the caller already has one. 409 `state_conflict` (reason `e2e_requires_https`) on a site without https.

- Authentication: session or API key (scope `me:write`)
- Request body: [UserE2EKeyCreate](#usere2ekeycreate)
- Response: 201 [UserE2EKey](#usere2ekey)
- Errors: 400, 401, 403, 409, 413, 415, 503

### PATCH /me/e2e-key

**Change the passphrase or the recovery key**

A new recovery key (`umk_by_recovery`) is an important operation; a passphrase change is not. 409 `state_conflict` (reason `e2e_key_version_mismatch`) when version is not the current one.

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `reauth` in the body
- Request body: [UserE2EKeyUpdate](#usere2ekeyupdate)
- Response: 200 [UserE2EKey](#usere2ekey)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

### DELETE /me/e2e-key

**Discard the caller's E2E key**

- Authentication: session or API key (scope `me:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### GET /me/e2e-key/pending-shares

**List recipients waiting for key wraps**

Links whose key the caller can unwrap and that have waiting recipients (requires `requests:read` as well; empty without it), groups with waiting members, groups without a key, and groups whose key no member holds. 100 entries per page.

- Authentication: session or API key (scope `me:read`)
- Response: 200 [PendingShares](#pendingshares)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |

### GET /me/saved-filters

**List the caller's saved filters**

Ordered by name, then id.

- Authentication: session or API key (scope `me:read`)
- Response: 200 [SavedFilterList](#savedfilterlist)
- Errors: 401, 403, 503

### POST /me/saved-filters

**Save a filter**

Up to 50 per user (400 `validation_failed` field `saved_filters` rule `out_of_range`).

- Authentication: session or API key (scope `me:write`)
- Request body: [SavedFilterCreate](#savedfiltercreate)
- Response: 201 [SavedFilter](#savedfilter)
- Errors: 400, 401, 403, 413, 415, 503

### PATCH /me/saved-filters/{id}

**Rename or change a saved filter**

- Authentication: session or API key (scope `me:write`)
- Request body: [SavedFilterUpdate](#savedfilterupdate)
- Response: 200 [SavedFilter](#savedfilter)
- Errors: 400, 401, 403, 404, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### DELETE /me/saved-filters/{id}

**Delete a saved filter**

- Authentication: session or API key (scope `me:write`)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 412, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

## Files

Files the caller can see; received files appear only through received-files and their IDs.

### GET /files

**List files (received files excluded)**

`scope=shared` needs `shared.view` and `scope=others` needs `others.view`. Owner and uploader filters for other users need `others.view`.

- Authentication: session or API key (scope `files:read`)
- Response: 200 [FilePage](#filepage)
- Errors: 400, 401, 403, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `scope` | query | string |  | `all`, `mine`, `group`, `shared`, `others`. |
| `q` | query | string |  | Up to 200 characters. Keyword; never matches E2E files. |
| `has_expiry` | query | boolean |  |  |
| `expires_within_days` | query | integer |  | 1 to 365. |
| `has_password` | query | boolean |  |  |
| `has_download_limit` | query | boolean |  |  |
| `has_hotlink` | query | boolean |  |  |
| `remaining_lte` | query | integer |  | 1 to 1,000,000. |
| `downloaded` | query | boolean |  |  |
| `encryption` | query | string |  | Comma-separated none, server, e2e, both. |
| `owner_user_id` | query | integer |  |  |
| `owner_email` | query | [Email](#email) |  |  |
| `owner_group_id` | query | integer |  | Files owned by this group. |
| `uploaded_by_user_id` | query | integer |  |  |
| `uploaded_by_email` | query | [Email](#email) |  |  |
| `type` | query | string |  | Comma-separated image, video, audio, document, archive, other. |
| `size_min` | query | integer |  |  |
| `size_max` | query | integer |  |  |
| `uploaded_from` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `uploaded_to` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `inactive` | query | boolean |  | true: expired or used up, waiting for deletion. |
| `sort` | query | string |  | `uploaded`, `expires`, `name`, `size`, `downloads`. Default order: uploaded, size, downloads desc; name, expires asc. Ties: id desc. expires puts files without expiry last; name puts E2E files last. |
| `order` | query | [Order](#order) |  | Omitted: the default order of the sort key. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /files

**Upload a file in one request**

Not for E2E (400 `policy_violation` when E2E is required). Up to the file size limit; larger files that a proxy limits use /uploads.

- Authentication: session or API key (scope `files:write`)
- Request body: `application/octet-stream`
- Response: 201 [File](#file)
- Errors: 400, 401, 403, 409, 413, 415, 503, 507

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `X-SH-Upload-Options` | header | string | Yes | Up to 8,192 characters. [UploadOptions](#uploadoptions) as JSON in base64url without padding, up to 8 KiB. |

### GET /files/e2e-index

**Get the E2E index of the listed files**

Takes the query of `GET /files` except q and cursor; returns the newest 5,000 matching E2E files for the client to decrypt names.

- Authentication: session or API key (scope `files:read`)
- Response: 200 [E2EIndex](#e2eindex)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `scope` | query | string |  | `all`, `mine`, `group`, `shared`, `others`. |
| `has_expiry` | query | boolean |  |  |
| `expires_within_days` | query | integer |  | 1 to 365. |
| `has_password` | query | boolean |  |  |
| `has_download_limit` | query | boolean |  |  |
| `has_hotlink` | query | boolean |  |  |
| `remaining_lte` | query | integer |  | 1 to 1,000,000. |
| `downloaded` | query | boolean |  |  |
| `encryption` | query | string |  | Comma-separated none, server, e2e, both. |
| `owner_user_id` | query | integer |  |  |
| `owner_email` | query | [Email](#email) |  |  |
| `uploaded_by_user_id` | query | integer |  |  |
| `uploaded_by_email` | query | [Email](#email) |  |  |
| `type` | query | string |  | Comma-separated image, video, audio, document, archive, other. |
| `size_min` | query | integer |  |  |
| `size_max` | query | integer |  |  |
| `uploaded_from` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `uploaded_to` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `inactive` | query | boolean |  | true: expired or used up, waiting for deletion. |
| `sort` | query | string |  | `uploaded`, `expires`, `name`, `size`, `downloads`. Default order: uploaded, size, downloads desc; name, expires asc. Ties: id desc. expires puts files without expiry last; name puts E2E files last. |
| `order` | query | [Order](#order) |  | Omitted: the default order of the sort key. |

### GET /files/{id}

**Get a file**

- Authentication: session or API key (scope `files:read`)
- Response: 200 [File](#file)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PATCH /files/{id}

**Edit a file**

E2E files take `e2e_meta` instead of name. Encryption is fixed at upload.

- Authentication: session or API key (scope `files:write`)
- Request body: [FileUpdate](#fileupdate)
- Response: 200 [File](#file)
- Errors: 400, 401, 403, 404, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### DELETE /files/{id}

**Delete a file (restorable for the grace period)**

- Authentication: session or API key (scope `files:delete`)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 412, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### POST /files/{id}/hotlink

**Create the hotlink of a file**

Returns the existing URL when there is one. 409 `state_conflict` (reason `hotlink_not_allowed`, `params.cause`) for files that cannot have one.

- Authentication: session or API key (scope `files:write`)
- Response: 200 [Hotlink](#hotlink)
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### DELETE /files/{id}/hotlink

**Delete the hotlink of a file**

- Authentication: session or API key (scope `files:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/{id}/restore

**Restore a deleted file**

409 `state_conflict` (reason `parent_deleted` or `owner_deleted`), or 409 `request_full` for a received file whose link already holds as many files as it accepts.

- Authentication: session or API key (scope `files:delete`)
- Response: 200 [File](#file)
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/{id}/duplicate

**Copy a file**

Received files: owner and admin only. E2E received files cannot be copied (400 `validation_failed` field id rule `not_allowed`). E2E files need e2e (409 `state_conflict` reason `e2e_key_required`).

- Authentication: session or API key (scope `files:write`)
- Request body: [FileDuplicate](#fileduplicate)
- Response: 201 [File](#file)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503, 507

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/{id}/regenerate-links

**Replace the URLs of a file**

- Authentication: session or API key (scope `files:write`)
- Request body: [RegenerateLinks](#regeneratelinks)
- Response: 200 [File](#file)
- Errors: 400, 401, 403, 404, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/{id}/move-to-shared

**Move a file to shared**

Needs `shared.manage`, and `others.manage` as well for files of others. Received files cannot be shared.

- Authentication: session or API key (scope `files:write`)
- Response: 200 [File](#file)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/{id}/transfer

**Change the owner of a file**

Allowed moves: own file to a group of the caller; between two groups of the caller; from shared back to the caller by the person who moved it there; any by admins. 403 forbidden (reason `not_group_member`). 409 `state_conflict` (reason `e2e_key_changed` or `e2e_loss_not_accepted`).

- Authentication: session or API key (scope `files:write`)
- Request body: [FileTransfer](#filetransfer)
- Response: 200 [File](#file)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/{id}/replace

**Replace the content with another file of the caller**

The URL, expiry, download limit, download count and password stay; the name becomes that of the source unless name is given.

- Authentication: session or API key (scope `files:write`)
- Request body: [FileReplace](#filereplace)
- Response: 200 [File](#file)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### GET /files/{id}/content

**Download the content of a file**

Supports a single Range. Does not use up downloads. E2E files are ciphertext.

- Authentication: session or API key (scope `files:read`)
- Response: 200 `application/octet-stream`; 206 `application/octet-stream`
- Errors: 401, 403, 404, 416, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `Range` | header | string |  | Single byte range. |

### GET /files/{id}/preview

**Preview a file for its owner**

- Authentication: session only
- Response: 200 `application/octet-stream`
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /files/archive

**Prepare a ZIP of files**

1 to 1,000 files.

- Authentication: session or API key (scope `files:read`)
- Request body: [ArchiveRequest](#archiverequest)
- Response: 201 [ArchiveTicket](#archiveticket)
- Errors: 400, 401, 403, 413, 415, 429, 503

### GET /files/archive/{ticket}/content

**Download a prepared ZIP**

- Authentication: session or API key (scope `files:read`)
- Response: 200 `application/zip`
- Errors: 401, 403, 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `ticket` | path | string | Yes | Ticket from the archive request. |

### POST /files/bulk

**Delete, restore or move to shared up to 1,000 files**

The scope depends on action (x-sh-scope-detail). Results are per file.

- Authentication: session or API key (scope `files:delete` or `files:write`)
- Request body: [BulkAction](#bulkaction)
- Response: 200 [BulkResult](#bulkresult)
- Errors: 400, 401, 403, 413, 415, 503

## Received files

Files received through file request links.

### GET /received-files

**List received files across links**

Received files of links the caller can access (owner, member, admin) and received files without a link owned by the caller or a group of the caller (`others.view` or admin for others').

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [FilePage](#filepage)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `file_request_id` | query | integer |  |  |
| `unlinked` | query | `true` |  |  |
| `owner_group_id` | query | integer |  |  |
| `q` | query | string |  | Up to 200 characters. Keyword; never matches E2E files. |
| `encryption` | query | string |  | Comma-separated none, server, e2e, both. |
| `type` | query | string |  | Comma-separated image, video, audio, document, archive, other. |
| `size_min` | query | integer |  |  |
| `size_max` | query | integer |  |  |
| `uploaded_from` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `uploaded_to` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `sort` | query | string |  | `uploaded`, `name`, `size`. Default order: uploaded, size desc; name asc. Ties: id desc. |
| `order` | query | [Order](#order) |  | Omitted: the default order of the sort key. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### GET /received-files/e2e-index

**Get the E2E index of the listed received files**

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [E2EIndex](#e2eindex)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `file_request_id` | query | integer |  |  |
| `unlinked` | query | `true` |  |  |
| `owner_group_id` | query | integer |  |  |
| `encryption` | query | string |  | Comma-separated none, server, e2e, both. |
| `type` | query | string |  | Comma-separated image, video, audio, document, archive, other. |
| `size_min` | query | integer |  |  |
| `size_max` | query | integer |  |  |
| `uploaded_from` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `uploaded_to` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `sort` | query | string |  | `uploaded`, `name`, `size`. Default order: uploaded, size desc; name asc. Ties: id desc. |
| `order` | query | [Order](#order) |  | Omitted: the default order of the sort key. |

### GET /received-files/{id}/request-key

**Get the detached link key of a received file without a link**

Only for E2E received files whose envelope uses a detached link key; other files are 404 `not_found`.

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [DetachedRequestKeyList](#detachedrequestkeylist)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

## Uploads

Chunked uploads of signed-in users.

### GET /uploads

**List the caller's open upload sessions**

Sessions in status open or completing.

- Authentication: session or API key (scope `files:read`)
- Response: 200 [UploadSessionList](#uploadsessionlist)
- Errors: 401, 403, 503

### POST /uploads

**Start a chunked upload**

400 `policy_violation` for `server_encryption` against the policy. 403 forbidden for shared without `shared.manage`, and with reason `not_group_member` for a group of others. 409 `state_conflict` (reason `group_key_changed`).

- Authentication: session or API key (scope `files:write`)
- Request body: [UploadCreate](#uploadcreate)
- Response: 201 [UploadCreated](#uploadcreated)
- Errors: 400, 401, 403, 409, 413, 415, 429, 503, 507

### GET /uploads/{id}

**Get an upload session**

- Authentication: session or API key (scope `files:read`)
- Response: 200 [UploadSession](#uploadsession)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |

### DELETE /uploads/{id}

**Abort an upload session**

Also sent with keepalive when a page is reloaded or closed.

- Authentication: session or API key (scope `files:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 409, 410, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |

### PUT /uploads/{id}/chunks/{index}

**Send one chunk**

`Content-Length` must be exact. Sending a received chunk again with the same content is 204. 409 `state_conflict` (reason `chunk_in_progress` with `Retry-After`: 1, or `chunk_conflict`).

- Authentication: session or API key (scope `files:write`)
- Request body: `application/octet-stream`
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 410, 413, 415, 503, 507

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |
| `index` | path | integer | Yes | Chunk number from 0. |
| `Content-Digest` | header | string |  | Optional sha-256 of the body; 400 `digest_mismatch` when it differs. |

### POST /uploads/{id}/complete

**Finish an upload**

201 with the new file; 200 with the same file when already completed. 409 `upload_incomplete` (`params.missing_chunks`).

- Authentication: session or API key (scope `files:write`)
- Response: 201 [File](#file); 200 [File](#file)
- Errors: 401, 403, 404, 409, 410, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |

## File request links

File request links, their members and keys.

### GET /file-requests

**List file request links**

`scope=shared` needs `shared.view` and `scope=others` needs `others.view`.

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [FileRequestPage](#filerequestpage)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `scope` | query | string |  | `all`, `mine`, `group`, `member`, `shared`, `others`. |
| `owner_group_id` | query | integer |  |  |
| `rekey_suggested` | query | `true` |  |  |
| `sort` | query | string |  | `created`, `expires`, `title`. Default order: created desc; expires, title asc. Ties: id desc. expires puts links without expiry last. |
| `order` | query | [Order](#order) |  | Omitted: the default order of the sort key. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /file-requests

**Create a file request link**

Needs `requests.create`; shared links also `shared.manage`; group links membership of the group (admins: any group). 409 `state_conflict` (reason `owner_cannot_be_member`, `e2e_key_required`, `e2e_key_changed` or `group_key_changed`).

- Authentication: session or API key (scope `requests:write`)
- Request body: [FileRequestCreate](#filerequestcreate)
- Response: 201 [FileRequest](#filerequest)
- Errors: 400, 401, 403, 409, 413, 415, 429, 503

### GET /file-requests/{id}

**Get a file request link**

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [FileRequest](#filerequest)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PATCH /file-requests/{id}

**Edit a file request link**

Owner, members and admins; `shared.manage` for shared links and `others.manage` for links of others.

- Authentication: session or API key (scope `requests:write`)
- Request body: [FileRequestUpdate](#filerequestupdate)
- Response: 200 [FileRequest](#filerequest)
- Errors: 400, 401, 403, 404, 409, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### DELETE /file-requests/{id}

**Delete a file request link**

Owner and admins (admins only for shared links). `received=move` moves the received files to the caller.

- Authentication: session or API key (scope `requests:write`)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 412, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `received` | query | string |  | `delete`, `move`. What to do with received files of deleted links; required when there are any. |
| `accept_e2e_loss` | query | `true` |  | Required when the operation leaves encrypted files that no one can decrypt (409 `state_conflict` reason `e2e_loss_not_accepted`). |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### POST /file-requests/{id}/restore

**Restore a deleted file request link**

- Authentication: session or API key (scope `requests:write`)
- Response: 200 [FileRequest](#filerequest)
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /file-requests/{id}/regenerate-link

**Replace the URL of a file request link**

Owner and admins; `shared.manage` for shared links and `others.manage` for links of others. Members get 403 forbidden.

- Authentication: session or API key (scope `requests:write`)
- Response: 200 [FileRequest](#filerequest)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /file-requests/{id}/move-to-shared

**Move a file request link to shared**

409 `state_conflict` (reason `last_key_holder` for non-admins, `e2e_loss_not_accepted` for admins).

- Authentication: session or API key (scope `requests:write`)
- Request body: [MoveToShared](#movetoshared)
- Response: 200 [FileRequest](#filerequest)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /file-requests/{id}/transfer

**Change the owner of a file request link**

A target that is a member stops being a member in the same transaction.

- Authentication: session or API key (scope `requests:write`)
- Request body: [FileRequestTransfer](#filerequesttransfer)
- Response: 200 [FileRequest](#filerequest)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### GET /file-requests/{id}/members

**List the members of a file request link**

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [FileRequestMembers](#filerequestmembers)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /file-requests/{id}/members

**Add a user as a member by ID or email**

Owner and admins (admins only for shared links). Up to 50 users and groups. 409 `state_conflict` (reason `owner_cannot_be_member`).

- Authentication: session or API key (scope `requests:write`)
- Request body: [UserSelector](#userselector)
- Response: 200 [MemberUser](#memberuser)
- Errors: 400, 401, 403, 404, 409, 413, 415, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PUT /file-requests/{id}/members/{user_id}

**Add a user as a member by ID**

- Authentication: session or API key (scope `requests:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `user_id` | path | integer | Yes | User ID. |

### DELETE /file-requests/{id}/members/{user_id}

**Remove a user member**

409 `state_conflict` (reason `last_key_holder`).

- Authentication: session or API key (scope `requests:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `user_id` | path | integer | Yes | User ID. |

### PUT /file-requests/{id}/member-groups/{group_id}

**Add a group as a member**

Groups of the caller, or groups found by `GET /groups/lookup` (admins: any group).

- Authentication: session or API key (scope `requests:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `group_id` | path | integer | Yes | Group ID. |

### DELETE /file-requests/{id}/member-groups/{group_id}

**Remove a group member**

- Authentication: session or API key (scope `requests:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `group_id` | path | integer | Yes | Group ID. |

### GET /file-requests/{id}/keys

**Get the wraps of the link keys for the caller**

Wraps for the caller and for groups of the caller (with the group key generation).

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [RequestKeyWrapList](#requestkeywraplist)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /file-requests/{id}/keys

**Replace the key of an E2E file request link**

Owner and admins. 409 `state_conflict` (reason `e2e_key_changed` or `group_key_changed`).

- Authentication: session or API key (scope `requests:write`)
- Request body: [RequestKeyRotate](#requestkeyrotate)
- Response: 200 [FileRequest](#filerequest)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### GET /file-requests/{id}/key-recipients

**List the recipients of the link key**

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [KeyRecipientList](#keyrecipientlist)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /file-requests/{id}/key-shares

**Register wraps of the link key**

Only callers who can unwrap the generation, and only for current recipients. 409 `state_conflict` (reason `e2e_key_changed` or `group_key_changed`).

- Authentication: session or API key (scope `requests:write`)
- Request body: [KeySharesInput](#keysharesinput)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### GET /file-requests/{id}/files

**List the received files of a file request link**

Owner, members and admins. Callers who see only the link row through `shared.*` or `others.*` get 403 forbidden.

- Authentication: session or API key (scope `requests:read`)
- Response: 200 [FilePage](#filepage)
- Errors: 400, 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `q` | query | string |  | Up to 200 characters. Keyword; never matches E2E files. |
| `encryption` | query | string |  | Comma-separated none, server, e2e, both. |
| `type` | query | string |  | Comma-separated image, video, audio, document, archive, other. |
| `size_min` | query | integer |  |  |
| `size_max` | query | integer |  |  |
| `uploaded_from` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `uploaded_to` | query | string |  | YYYY-MM-DD in the caller's time zone, or RFC 3339. |
| `sort` | query | string |  | `uploaded`, `name`, `size`. Default order: uploaded, size desc; name asc. Ties: id desc. |
| `order` | query | [Order](#order) |  | Omitted: the default order of the sort key. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /file-requests/{id}/archive

**Prepare a ZIP of received files of a link**

All received files when `file_ids` is omitted. Download with `GET /files/archive/{ticket}/content`.

- Authentication: session or API key (scope `files:read`)
- Request body: [RequestArchiveRequest](#requestarchiverequest)
- Response: 201 [ArchiveTicket](#archiveticket)
- Errors: 400, 401, 403, 404, 413, 415, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

## Lookups

Exact lookups of users and groups.

### GET /users/lookup

**Find a user by exact email address**

Callable by admins and by users with `requests.create`, `shared.view` or `others.view`, an own or group link, or a group. Shares a limit of 30 per minute per user with email resolution in other routes.

- Authentication: session or API key (scope `requests:write` or `files:read`)
- Response: 200 [UserLookup](#userlookup)
- Errors: 400, 401, 403, 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email` | query | string | Yes | Up to 254 characters. |

### GET /groups/lookup

**Find a group by exact name**

Callable by admins and by users with `requests.create`, `shared.view` or `others.view`, an own or group link, or a group. Shares a limit of 30 per minute per user with email resolution in other routes.

- Authentication: session or API key (scope `requests:write` or `files:read`)
- Response: 200 [GroupLookup](#grouplookup)
- Errors: 400, 401, 403, 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `name` | query | string | Yes | Up to 64 characters. |

## Users

User management (admins).

### GET /users

**List users**

Admins only.

- Authentication: session or API key (scope `users:read`)
- Response: 200 [AdminUserPage](#adminuserpage)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `deleted` | query | boolean |  | true: deleted users only. |
| `q` | query | string |  | Up to 254 characters. Partial match of email and display name. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /users

**Create a user**

Admins only. No confirmation email is sent. 409 `email_taken`.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [UserCreate](#usercreate)
- Response: 201 [UserCreated](#usercreated)
- Errors: 400, 401, 403, 409, 413, 415, 503

### GET /users/{id}

**Get a user**

Admins only.

- Authentication: session or API key (scope `users:read`)
- Response: 200 [AdminUserDetail](#adminuserdetail)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PATCH /users/{id}

**Update a user**

Admins only. reauth is required when email or role changes. Own email: 403 forbidden (reason `self_service_required`). 409 `email_taken`, `last_admin`, `state_conflict` (reason `e2e_loss_not_accepted`).

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [UserUpdate](#userupdate)
- Response: 200 [AdminUserDetail](#adminuserdetail)
- Errors: 400, 401, 403, 404, 409, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### DELETE /users/{id}

**Delete a user (soft)**

Admins only. files is required when the user owns files or links. 403 forbidden (reason `cannot_delete_self`). 409 `last_admin`.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 412, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `files` | query | string |  | `delete`, `move_to_shared`, `transfer`. |
| `to_user_id` | query | integer |  |  |
| `to_user_email` | query | [Email](#email) |  |  |
| `to_group_id` | query | integer |  |  |
| `received` | query | string |  | `delete`, `move`. What to do with received files of deleted links; required when there are any. |
| `accept_e2e_loss` | query | `true` |  | Required when the operation leaves encrypted files that no one can decrypt (409 `state_conflict` reason `e2e_loss_not_accepted`). |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### POST /users/{id}/anonymize

**Anonymize a deleted user**

Admins only. Only for a deleted user (409 `state_conflict` `user_not_deleted` otherwise). Cannot be undone; a user already anonymized is returned unchanged.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 200 [AdminUserDetail](#adminuserdetail)
- Errors: 400, 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### PUT /users/{id}/permissions

**Replace the permissions of a user**

Admins only. Not for admins (400 `validation_failed` field permissions rule `not_allowed`).

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [PermissionsInput](#permissionsinput)
- Response: 200 [Permissions](#permissions)
- Errors: 400, 401, 403, 404, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /users/{id}/password-reissue

**Set a new password for a user**

Admins only. Revokes the user's sessions and removes the pending password reset of the user. Own account: 403 forbidden (reason `self_service_required`).

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [PasswordReissue](#passwordreissue)
- Response: 200 [GeneratedPassword](#generatedpassword)
- Errors: 400, 401, 403, 404, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### POST /users/{id}/totp-reset

**Turn off two-factor authentication of a user**

Admins only. Own account: 403 forbidden (reason `self_service_required`).

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### GET /users/{id}/sessions

**List the sessions of a user**

Admins only.

- Authentication: session or API key (scope `users:read`)
- Response: 200 [SessionList](#sessionlist)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### DELETE /users/{id}/sessions

**Revoke every session of a user**

Admins only.

- Authentication: session or API key (scope `users:write`)
- Response: 204 no content
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

## Groups

Group management (admins).

### GET /groups

**List groups**

Admins only.

- Authentication: session or API key (scope `users:read`)
- Response: 200 [GroupPage](#grouppage)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `deleted` | query | boolean |  | true: deleted groups only. |
| `q` | query | string |  | Up to 64 characters. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /groups

**Create a group**

Admins only. 409 `group_name_taken`.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [GroupCreate](#groupcreate)
- Response: 201 [GroupDetail](#groupdetail)
- Errors: 400, 401, 403, 409, 413, 415, 503

### GET /groups/{id}

**Get a group**

Admins only.

- Authentication: session or API key (scope `users:read`)
- Response: 200 [GroupDetail](#groupdetail)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PATCH /groups/{id}

**Rename or describe a group**

Admins only. 409 `group_name_taken`.

- Authentication: session or API key (scope `users:write`)
- Request body: [GroupUpdate](#groupupdate)
- Response: 200 [GroupDetail](#groupdetail)
- Errors: 400, 401, 403, 404, 409, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### DELETE /groups/{id}

**Delete a group**

Admins only. items is required when the group owns files or links. 409 `state_conflict` (reason `upload_finalizing` with `Retry-After`: 2, or `e2e_loss_not_accepted`).

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 412, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `items` | query | string |  | `delete`, `move_to_shared`, `transfer`. |
| `to_user_id` | query | integer |  |  |
| `to_user_email` | query | [Email](#email) |  |  |
| `to_group_id` | query | integer |  |  |
| `received` | query | string |  | `delete`, `move`. What to do with received files of deleted links; required when there are any. |
| `accept_e2e_loss` | query | `true` |  | Required when the operation leaves encrypted files that no one can decrypt (409 `state_conflict` reason `e2e_loss_not_accepted`). |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### PUT /groups/{id}/permissions

**Replace the permissions of a group**

Admins only.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [PermissionsInput](#permissionsinput)
- Response: 200 [Permissions](#permissions)
- Errors: 400, 401, 403, 404, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### GET /groups/{id}/members

**List the members of a group**

Admins only.

- Authentication: session or API key (scope `users:read`)
- Response: 200 [GroupMemberPage](#groupmemberpage)
- Errors: 400, 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /groups/{id}/members

**Add a member by ID or email**

Admins only.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `reauth` in the body
- Request body: [GroupMemberAdd](#groupmemberadd)
- Response: 200 [GroupMember](#groupmember)
- Errors: 400, 401, 403, 404, 409, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PUT /groups/{id}/members/{user_id}

**Add a member by ID**

Admins only.

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `user_id` | path | integer | Yes | User ID. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### DELETE /groups/{id}/members/{user_id}

**Remove a member**

Admins only. 409 `state_conflict` (reason `e2e_loss_not_accepted`).

- Authentication: session or API key (scope `users:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 404, 409, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `user_id` | path | integer | Yes | User ID. |
| `accept_e2e_loss` | query | `true` |  | Required when the operation leaves encrypted files that no one can decrypt (409 `state_conflict` reason `e2e_loss_not_accepted`). |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

## API keys

API keys.

### GET /api-keys

**List API keys**

The caller's keys. Admins may pass `user_id`, `user_email` or `all=true`.

- Authentication: session or API key (scope `api_keys:read`)
- Response: 200 [ApiKeyPage](#apikeypage)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `user_id` | query | integer |  |  |
| `user_email` | query | [Email](#email) |  |  |
| `all` | query | `true` |  |  |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### POST /api-keys

**Create an API key for the caller**

Needs `api_keys.create`. A key created with a key gets at most its scopes (403 `insufficient_scope`) and expiry.

- Authentication: session or API key (scope `api_keys:write`)
- Re-authentication: `reauth` in the body
- Request body: [ApiKeyCreate](#apikeycreate)
- Response: 201 [ApiKeyCreated](#apikeycreated)
- Errors: 400, 401, 403, 413, 415, 503

### GET /api-keys/{id}

**Get an API key**

- Authentication: session or API key (scope `api_keys:read`)
- Response: 200 [ApiKey](#apikey)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

### PATCH /api-keys/{id}

**Rename, narrow the scopes or shorten the expiry**

Changes that widen the key are 400 `validation_failed`. Admins cannot change keys of others.

- Authentication: session or API key (scope `api_keys:write`)
- Request body: [ApiKeyUpdate](#apikeyupdate)
- Response: 200 [ApiKey](#apikey)
- Errors: 400, 401, 403, 404, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### DELETE /api-keys/{id}

**Delete an API key**

- Authentication: session or API key (scope `api_keys:write`)
- Response: 204 no content
- Errors: 400, 401, 403, 404, 412, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### POST /api-keys/{id}/revoke

**Revoke an API key**

- Authentication: session or API key (scope `api_keys:write`)
- Response: 200 [ApiKey](#apikey)
- Errors: 401, 403, 404, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

## Settings and storage

Settings, logo, mail test and storage (admins).

### GET /settings

**Get every setting**

Admins only. The ETag is the settings revision.

- Authentication: session or API key (scope `settings:read`)
- Response: 200 [Settings](#settings)
- Errors: 401, 403, 503

### PATCH /settings

**Change settings**

Admins only. Values may also be given as strings in the form of `settings set`. `dry_run=true` saves nothing, needs no reauth and returns [SettingsImpacts](#settingsimpacts). `apply_ip_mode_to_existing=true` is accepted only with `logs.ip_mode`. Changing `encryption.e2e_policy` to anything but disabled while the public URL is not HTTPS is 409 `state_conflict` `e2e_requires_https`.

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `reauth` in the body
- Request body: [SettingsPatch](#settingspatch)
- Response: 200 [Settings](#settings) or [SettingsImpacts](#settingsimpacts) The saved settings, or the impacts with `dry_run=true`.
- Errors: 400, 401, 403, 409, 412, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `dry_run` | query | `true` |  |  |
| `apply_ip_mode_to_existing` | query | `true` |  |  |
| `If-Match` | header | string |  | ETag of the resource. 412 `precondition_failed` when it differs; not checked when absent. |

### GET /settings/schema

**Get the setting definitions**

Admins only.

- Authentication: session or API key (scope `settings:read`)
- Response: 200 [SettingsSchema](#settingsschema)
- Errors: 401, 403, 503

### PUT /settings/logo

**Set the logo**

Admins only. PNG or WebP up to 512 KiB and 1 to 4096 pixels on each side, matching its `Content-Type` (400 `validation_failed` field logo rule `invalid_format` otherwise). The logo is served at \<base path>/branding/logo-\<first 16 hex characters of its SHA-256>.\<png|webp>.

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `X-SH-Reauth` header
- Request body: `image/png` or `image/webp`
- Response: 204 no content
- Errors: 400, 401, 403, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### DELETE /settings/logo

**Remove the logo**

Admins only.

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 204 no content
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### POST /system/mail/test

**Send a test email with the saved SMTP settings**

Admins only. Sends with the saved SMTP settings; to defaults to the caller. A failed delivery is 200 with ok false, the failed step, the SMTP reply code and the reply text. 403 forbidden (reason `feature_disabled`) without SMTP. 429 `rate_limited` after 10 test mails of the user within an hour.

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `reauth` in the body
- Request body: [MailTest](#mailtest)
- Response: 200 [MailTestResult](#mailtestresult)
- Errors: 400, 401, 403, 413, 415, 429, 503

### GET /system/storage

**List the storage backends**

Admins only.

- Authentication: session or API key (scope `settings:read`)
- Response: 200 [StorageBackends](#storagebackends)
- Errors: 401, 403, 503

### PUT /system/storage

**Change the storage for new uploads**

Admins only. Checks the connection before saving; a failed check saves nothing and answers 503 `storage_unavailable` with `params.steps` (the steps of [StorageTestResult](#storagetestresult)).

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `reauth` in the body
- Request body: [StorageTarget](#storagetarget)
- Response: 200 [StorageBackend](#storagebackend)
- Errors: 400, 401, 403, 413, 415, 503

### POST /system/storage/test

**Check the connection to a storage backend**

Admins only. Saves nothing.

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `reauth` in the body
- Request body: [StorageTarget](#storagetarget)
- Response: 200 [StorageTestResult](#storagetestresult)
- Errors: 400, 401, 403, 413, 415, 503

### PATCH /system/storage/{id}

**Change the options or secret of a storage backend**

Admins only. Checks the connection before saving; a failed check saves nothing and answers 503 `storage_unavailable` with `params.steps` (the steps of [StorageTestResult](#storagetestresult)).

- Authentication: session or API key (scope `settings:write`)
- Re-authentication: `reauth` in the body
- Request body: [StorageUpdate](#storageupdate)
- Response: 200 [StorageBackend](#storagebackend)
- Errors: 400, 401, 403, 404, 413, 415, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | integer | Yes | Internal ID. |

## System

Version, site values, time zones, statistics and status.

### GET /system/stats

**Get transfer statistics**

Admins only. Buckets follow the caller's time zone. Up to 400 days.

- Authentication: session or API key (scope `settings:read`)
- Response: 200 [Stats](#stats)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `from` | query | [UTCTime](#utctime) | Yes |  |
| `to` | query | [UTCTime](#utctime) | Yes |  |
| `granularity` | query | string | Yes | `day`, `hour`. |

### GET /system/status

**Get the status page**

Admins only. Collected on each request.

- Authentication: session or API key (scope `settings:read`)
- Response: 200 [SystemStatus](#systemstatus)
- Errors: 401, 403, 503

### GET /system/info

**Get the version**

Any session or API key; no scope is required.

- Authentication: session or API key (no scope needed)
- Response: 200 [SystemInfo](#systeminfo)
- Errors: 401, 403, 503

### GET /system/config

**Get the site values for the screens**

Any session or API key; no scope is required.

- Authentication: session or API key (no scope needed)
- Response: 200 [SystemConfig](#systemconfig)
- Errors: 401, 403, 503

### GET /system/timezones

**List the IANA time zones**

Any session or API key; no scope is required.

- Authentication: session or API key (no scope needed)
- Response: 200 [Timezones](#timezones)
- Errors: 401, 403, 503

### GET /openapi.json

**Get this API description**

Any session or API key; no scope is required.

- Authentication: session or API key (no scope needed)
- Response: 200 [OpenAPIDocument](#openapidocument)
- Errors: 401, 403, 503

## Logs

Audit and access logs.

### GET /logs/audit

**List audit log entries**

Admins and users with `logs.view`. Newest first.

- Authentication: session or API key (scope `logs:read`)
- Response: 200 [AuditLogPage](#auditlogpage)
- Errors: 400, 401, 403, 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `from` | query | [UTCTime](#utctime) |  | Inclusive. |
| `to` | query | [UTCTime](#utctime) |  | Inclusive. |
| `event` | query | string |  | Comma-separated event names (audit: action). |
| `ip` | query | string |  | Full IP or CIDR. |
| `file_id` | query | integer |  |  |
| `file_request_id` | query | integer |  |  |
| `result` | query | string |  | `success`, `failure`. |
| `actor_user_id` | query | integer |  |  |
| `actor_email` | query | [Email](#email) |  |  |
| `target_type` | query | string |  |  |
| `target_id` | query | integer |  |  |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### DELETE /logs/audit

**Delete audit log entries before a time**

Admins only. before must be at least 30 days ago (400 `validation_failed` field before rule `out_of_range` limit 30).

- Authentication: session or API key (scope `logs:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 200 [LogPurgeResult](#logpurgeresult)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `before` | query | [UTCTime](#utctime) | Yes | Exclusive. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### GET /logs/audit/export

**Export audit log entries**

Admins and users with `logs.view`.

- Authentication: session or API key (scope `logs:read`)
- Response: 200 `text/csv` or `application/json` The rows, at most 100000 (more is 400 `validation_failed`, field from, rule `out_of_range`, limit 100000). CSV is UTF-8 with a BOM, CRLF line ends, the column names first and every value quoted; a value starting with =, +, -, @, a tab or a CR gets a leading quote character.
- Errors: 400, 401, 403, 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `format` | query | string | Yes | `csv`, `json`. |
| `from` | query | [UTCTime](#utctime) |  | Inclusive. |
| `to` | query | [UTCTime](#utctime) |  | Inclusive. |
| `event` | query | string |  | Comma-separated event names (audit: action). |
| `ip` | query | string |  | Full IP or CIDR. |
| `file_id` | query | integer |  |  |
| `file_request_id` | query | integer |  |  |
| `result` | query | string |  | `success`, `failure`. |
| `actor_user_id` | query | integer |  |  |
| `actor_email` | query | [Email](#email) |  |  |
| `target_type` | query | string |  |  |
| `target_id` | query | integer |  |  |

### GET /logs/access

**List access log entries**

Admins and users with `logs.view`. Newest first.

- Authentication: session or API key (scope `logs:read`)
- Response: 200 [AccessLogPage](#accesslogpage)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `from` | query | [UTCTime](#utctime) |  | Inclusive. |
| `to` | query | [UTCTime](#utctime) |  | Inclusive. |
| `event` | query | string |  | Comma-separated event names (audit: action). |
| `ip` | query | string |  | Full IP or CIDR. |
| `file_id` | query | integer |  |  |
| `file_request_id` | query | integer |  |  |
| `limit` | query | integer |  | 1 to 200. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |
| `with_total` | query | boolean |  | Adds total (a COUNT of the same conditions). |

### DELETE /logs/access

**Delete access log entries before a time**

Admins only. before must be at least 30 days ago (400 `validation_failed` field before rule `out_of_range` limit 30).

- Authentication: session or API key (scope `logs:write`)
- Re-authentication: `X-SH-Reauth` header
- Response: 200 [LogPurgeResult](#logpurgeresult)
- Errors: 400, 401, 403, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `before` | query | [UTCTime](#utctime) | Yes | Exclusive. |
| `X-SH-Reauth` | header | string |  | Up to 2,048 characters. API keys: {password, `totp_code`?} as JSON in base64url without padding, up to 2 KiB. Sessions must not send it (400 `bad_request`); they use `POST /auth/reauth`. |

### GET /logs/access/export

**Export access log entries**

Admins and users with `logs.view`.

- Authentication: session or API key (scope `logs:read`)
- Response: 200 `text/csv` or `application/json` The rows, at most 100000 (more is 400 `validation_failed`, field from, rule `out_of_range`, limit 100000). CSV is UTF-8 with a BOM, CRLF line ends, the column names first and every value quoted; a value starting with =, +, -, @, a tab or a CR gets a leading quote character.
- Errors: 400, 401, 403, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `format` | query | string | Yes | `csv`, `json`. |
| `from` | query | [UTCTime](#utctime) |  | Inclusive. |
| `to` | query | [UTCTime](#utctime) |  | Inclusive. |
| `event` | query | string |  | Comma-separated event names (audit: action). |
| `ip` | query | string |  | Full IP or CIDR. |
| `file_id` | query | integer |  |  |
| `file_request_id` | query | integer |  |  |

### POST /logs/access/anonymize

**Anonymize log records on request of a person**

Admins only. With ip, also anonymizes matching upload sessions and audit log entries.

- Authentication: session or API key (scope `logs:write`)
- Re-authentication: `reauth` in the body
- Request body: [PrivacyRequest](#privacyrequest)
- Response: 200 [PrivacyResult](#privacyresult)
- Errors: 400, 401, 403, 413, 415, 503

### POST /logs/access/delete

**Delete log records on request of a person**

Admins only. Deletes matching access log entries and anonymizes matching upload sessions and audit log entries.

- Authentication: session or API key (scope `logs:write`)
- Re-authentication: `reauth` in the body
- Request body: [PrivacyRequest](#privacyrequest)
- Response: 200 [PrivacyResult](#privacyresult)
- Errors: 400, 401, 403, 413, 415, 503

## Change notifications

Server-sent events for the screens.

### GET /events

**Receive change notifications (server-sent events)**

Every message has an event name of [Event](#event). 429 `concurrency_limited` (kind events) per user; 503 `server_busy` above the server limit.

- Authentication: session only
- Response: 200 `text/event-stream`
- Errors: 401, 403, 429, 503

## Public pages

Download pages, upload pages and their uploads; no sign-in.

### GET /public/shares/{token}

**Get the download page values**

Unavailable tokens are 404 `not_found` whatever the reason.

- Authentication: not required
- Response: 200 [PublicShareLocked](#publicsharelocked) or [PublicShare](#publicshare)
- Errors: 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the download page URL. |
| `X-SH-Unlock` | header | string |  | `unlock_token` for clients without the unlock cookie. |

### POST /public/shares/{token}/unlock

**Unlock a password-protected download**

Sets the unlock cookie and returns the same value for `X-SH-Unlock`. 401 `password_incorrect`.

- Authentication: not required
- Request body: [UnlockInput](#unlockinput)
- Response: 200 [ShareUnlocked](#shareunlocked)
- Errors: 400, 401, 404, 413, 415, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the download page URL. |

### GET /public/requests/{token}

**Get the upload page values**

A full link answers 200 only to uploaders whose token matches a file of the link.

- Authentication: not required
- Response: 200 [PublicRequestLocked](#publicrequestlocked) or [PublicRequest](#publicrequest)
- Errors: 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `X-SH-Acceptance-Token` | header | string |  | Acceptance token from `POST /public/requests/{token}/unlock`. Links with an access password need it here or in the acceptance cookie of the link (sh_accept_\<f>, set by the unlock); this header wins over the cookie. Without this header, an acceptance cookie that holds a token that is not valid (expired, of another link, or issued before the access password changed) is deleted in the response. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |

### POST /public/requests/{token}/unlock

**Unlock a file request link with its access password**

Sets the acceptance cookie of the link (sh_accept_\<f>: HttpOnly, SameSite=Strict, Path=\<base path>/, Secure on https, kept until `expires_at`) and returns the same value for `X-SH-Acceptance-Token`. 401 `password_incorrect`.

- Authentication: not required
- Request body: [UnlockInput](#unlockinput)
- Response: 200 [RequestUnlocked](#requestunlocked)
- Errors: 400, 401, 404, 413, 415, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |

### POST /public/requests/{token}/uploads

**Start an upload to a file request link**

Creates the uploader token (cookie, or `X-SH-Uploader`) when absent. A full link is 404 `not_found`, or 409 `request_full` for uploaders whose token matches a file of the link.

- Authentication: not required
- Request body: [PublicUploadCreate](#publicuploadcreate)
- Response: 201 [UploadCreated](#uploadcreated) (with a renewed acceptance token in `X-SH-Acceptance-Token`)
- Errors: 400, 404, 409, 413, 415, 429, 503, 507

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `X-SH-Acceptance-Token` | header | string |  | Acceptance token from `POST /public/requests/{token}/unlock`. Links with an access password need it here or in the acceptance cookie of the link (sh_accept_\<f>, set by the unlock); this header wins over the cookie. Without this header, an acceptance cookie that holds a token that is not valid (expired, of another link, or issued before the access password changed) is deleted in the response. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |

### GET /public/requests/{token}/my-files

**List the files the caller sent to a link**

- Authentication: not required
- Response: 200 [MyFiles](#myfiles)
- Errors: 400, 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `X-SH-Acceptance-Token` | header | string |  | Acceptance token from `POST /public/requests/{token}/unlock`. Links with an access password need it here or in the acceptance cookie of the link (sh_accept_\<f>, set by the unlock); this header wins over the cookie. Without this header, an acceptance cookie that holds a token that is not valid (expired, of another link, or issued before the access password changed) is deleted in the response. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |
| `cursor` | query | string |  | `next_cursor` of the previous page. Opaque. |

### GET /public/requests/{token}/my-files/{id}/content

**Download a file the caller sent**

No acceptance token is needed.

- Authentication: not required
- Response: 200 `application/octet-stream`; 206 `application/octet-stream`
- Errors: 404, 416, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `id` | path | integer | Yes | Internal ID. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |
| `Range` | header | string |  | Single byte range. |

### PATCH /public/requests/{token}/my-files/{id}

**Rename or comment a file the caller sent**

- Authentication: not required
- Request body: [MyFileUpdate](#myfileupdate)
- Response: 200 [MyFile](#myfile)
- Errors: 400, 404, 412, 413, 415, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `id` | path | integer | Yes | Internal ID. |
| `X-SH-Acceptance-Token` | header | string |  | Acceptance token from `POST /public/requests/{token}/unlock`. Links with an access password need it here or in the acceptance cookie of the link (sh_accept_\<f>, set by the unlock); this header wins over the cookie. Without this header, an acceptance cookie that holds a token that is not valid (expired, of another link, or issued before the access password changed) is deleted in the response. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |
| `If-Match` | header | string | Yes | ETag of the resource; required (400 `validation_failed` field `If-Match` rule required). |

### DELETE /public/requests/{token}/my-files/{id}

**Delete a file the caller sent**

Restorable for 30 seconds.

- Authentication: not required
- Response: 204 no content
- Errors: 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `id` | path | integer | Yes | Internal ID. |
| `X-SH-Acceptance-Token` | header | string |  | Acceptance token from `POST /public/requests/{token}/unlock`. Links with an access password need it here or in the acceptance cookie of the link (sh_accept_\<f>, set by the unlock); this header wins over the cookie. Without this header, an acceptance cookie that holds a token that is not valid (expired, of another link, or issued before the access password changed) is deleted in the response. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |

### POST /public/requests/{token}/my-files/{id}/restore

**Restore a file the caller deleted**

Only a file that the caller deleted (404 `not_found` otherwise); 409 `request_full` while the link already holds as many files as it accepts.

- Authentication: not required
- Response: 200 [MyFile](#myfile)
- Errors: 404, 409, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `token` | path | string | Yes | Token of the upload page URL. |
| `id` | path | integer | Yes | Internal ID. |
| `X-SH-Acceptance-Token` | header | string |  | Acceptance token from `POST /public/requests/{token}/unlock`. Links with an access password need it here or in the acceptance cookie of the link (sh_accept_\<f>, set by the unlock); this header wins over the cookie. Without this header, an acceptance cookie that holds a token that is not valid (expired, of another link, or issued before the access password changed) is deleted in the response. |
| `X-SH-Uploader` | header | string |  | Uploader token for clients without the uploader cookie. |

### GET /public/uploads/{id}

**Get a public upload session**

- Authentication: not required
- Response: 200 [UploadSession](#uploadsession)
- Errors: 404, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |
| `X-SH-Upload-Token` | header | string | Yes | `upload_token` from the creation of the public upload session. |

### DELETE /public/uploads/{id}

**Abort a public upload session**

- Authentication: not required
- Response: 204 no content
- Errors: 403, 404, 409, 410, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |
| `X-SH-Upload-Token` | header | string | Yes | `upload_token` from the creation of the public upload session. |

### PUT /public/uploads/{id}/chunks/{index}

**Send one chunk of a public upload**

- Authentication: not required
- Request body: `application/octet-stream`
- Response: 204 no content
- Errors: 400, 403, 404, 409, 410, 413, 415, 429, 503, 507

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |
| `index` | path | integer | Yes | Chunk number from 0. |
| `X-SH-Upload-Token` | header | string | Yes | `upload_token` from the creation of the public upload session. |
| `Content-Digest` | header | string |  | Optional sha-256 of the body; 400 `digest_mismatch` when it differs. |

### POST /public/uploads/{id}/complete

**Finish a public upload**

- Authentication: not required
- Response: 201 [MyFile](#myfile); 200 [MyFile](#myfile)
- Errors: 403, 404, 409, 410, 429, 503

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `id` | path | string | Yes | Public ID of the upload session. Another format is 404 `upload_not_found`. |
| `X-SH-Upload-Token` | header | string | Yes | `upload_token` from the creation of the public upload session. |

## Data types

JSON bodies of the requests and the responses. A field without "Yes" under Required can be absent.

### UTCTime

UTC time in RFC 3339 to the second, e.g. 2026-12-14T00:00:00Z. Request fields accept any RFC 3339 time with an offset.

Type: string.

### Base64URL

Bytes in base64url without padding.

Type: string.

### Email

Email address; it is the login ID. The server normalizes it before comparing.

Type: string. 3 to 254 characters.

### Permission

Type: string. Values: `shared.view`, `shared.manage`, `others.view`, `others.manage`, `requests.create`, `api_keys.create`, `logs.view`.

### Scope

Type: string. Values: `files:read`, `files:write`, `files:delete`, `requests:read`, `requests:write`, `api_keys:read`, `api_keys:write`, `me:read`, `me:write`, `logs:read`, `logs:write`, `users:read`, `users:write`, `settings:read`, `settings:write`.

### Role

Type: string. Values: `admin`, `user`.

### Theme

Type: string. Values: `auto`, `light`, `dark`.

### Language

Type: string. Values: `ja`, `en`, `zh-Hans`, `zh-Hant`, `ko`, `vi`, `fil`, `ne`, `id`, `my`, `pt-BR`, `es`, `th`, `de`, `fr`.

### Timezone

IANA time zone name.

Type: string. 1 to 64 characters.

### OwnerKind

user or group: owned by `owner_user` or `owner_group`. shared: no owner. request: a received file that follows its link.

Type: string. Values: `user`, `group`, `shared`, `request`.

### Order

Type: string. Values: `asc`, `desc`.

### ChipId

Type: string. Values: `has_expiry`, `has_password`, `has_download_limit`, `expires_within_7d`, `e2e`, `server_encrypted`, `has_hotlink`, `not_downloaded`, `images`.

### E2EStatus

ready: holds the wrap of the current generation. `awaiting_share`: has an E2E key but no wrap yet. `no_e2e_key`: the user has no E2E key. `no_group_key`: the group has no current key generation.

Type: string. Values: `ready`, `awaiting_share`, `no_e2e_key`, `no_group_key`.

### ErrorCode

The error codes. Each status code uses only the codes listed for it in the API description.

Type: string. Values: `bad_request`, `validation_failed`, `invalid_cursor`, `digest_mismatch`, `policy_violation`, `too_many_chunks`, `verification_failed`, `unauthenticated`, `login_failed`, `totp_failed`, `password_required`, `password_incorrect`, `forbidden`, `insufficient_scope`, `csrf_failed`, `cross_origin_rejected`, `reauth_required`, `reauth_failed`, `password_change_required`, `totp_enrollment_required`, `session_required`, `upload_revoked`, `not_found`, `upload_not_found`, `method_not_allowed`, `state_conflict`, `last_admin`, `email_taken`, `group_name_taken`, `upload_incomplete`, `request_full`, `upload_expired`, `precondition_failed`, `payload_too_large`, `quota_exceeded`, `unsupported_media_type`, `range_not_satisfiable`, `rate_limited`, `concurrency_limited`, `internal_error`, `server_busy`, `storage_unavailable`, `mail_unavailable`, `insufficient_storage`.

### ErrorReason

`params.reason`. forbidden: `e2e_key_unavailable`, `feature_disabled`, `cannot_delete_self`, `not_group_member`, `self_service_required`, `totp_required`. `state_conflict`: `chunk_in_progress` through `totp_not_enabled`. unauthenticated (API keys only): invalid, revoked, expired. `not_found`: `no_route` (no operation has the path of the request; the server is older than the client).

Type: string. Values: `e2e_key_unavailable`, `feature_disabled`, `cannot_delete_self`, `not_group_member`, `self_service_required`, `totp_required`, `chunk_in_progress`, `chunk_conflict`, `upload_finalizing`, `upload_target_changed`, `e2e_key_required`, `e2e_key_changed`, `e2e_key_version_mismatch`, `last_key_holder`, `request_key_changed`, `group_key_changed`, `owner_cannot_be_member`, `e2e_requires_https`, `e2e_loss_not_accepted`, `parent_deleted`, `owner_deleted`, `verification_expired`, `hotlink_not_allowed`, `user_not_deleted`, `totp_enabled`, `totp_not_enabled`, `invalid`, `revoked`, `expired`, `no_route`.

### ValidationRule

Type: string. Values: `required`, `too_short`, `too_long`, `out_of_range`, `invalid_format`, `not_nullable`, `not_allowed`.

### ValidationError

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `field` | string | Yes | Field name, query name, or header name (`If-Match`). |
| `rule` | [ValidationRule](#validationrule) | Yes |  |
| `limit` | integer |  | The bound that was not met, when the rule has one. |

### PolicyName

Type: string. Values: `e2e_required`, `e2e_unavailable`, `server_encryption_required`, `server_encryption_unavailable`, `password_required`, `unlimited_not_allowed`.

### ErrorParams

Values for the message. Every response has params; it is {} when the code has no values.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `reason` | [ErrorReason](#errorreason) |  |  |
| `errors` | array of [ValidationError](#validationerror) |  | `validation_failed`: the fields that failed. |
| `policy` | [PolicyName](#policyname) |  |  |
| `scope` | [Scope](#scope) |  | `insufficient_scope`: the missing scope. |
| `limit` | integer |  | `payload_too_large`, `quota_exceeded`, `concurrency_limited`: the limit. |
| `used` | integer |  | `quota_exceeded`: bytes in use. |
| `retry_after` | integer |  | `rate_limited`: seconds until the window ends, rounded up. |
| `kind` | string |  | `events`, `archive`, `uploads`, `downloads`. `concurrency_limited`: the kind of limit. |
| `missing_chunks` | integer |  | `upload_incomplete`: the number of chunks still missing. |
| `remaining_attempts` | integer |  | `verification_failed`: attempts left for the code. |
| `cause` | string |  | `state_conflict` with reason `hotlink_not_allowed`: why the file cannot have a hotlink. |
| `files` | integer |  | `e2e_loss_not_accepted`, `last_key_holder`: files that could no longer be decrypted. |
| `received_files` | integer |  | `e2e_loss_not_accepted`, `last_key_holder`: received files that could no longer be decrypted. |
| `file_ids` | array of integer |  | `not_found` of `POST /files/archive`: the files that do not exist or are not visible. |

### Error

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `error` | object | Yes |  |
| `error.code` | [ErrorCode](#errorcode) | Yes |  |
| `error.message` | string | Yes | English message for logs and the CLI. Screens translate code and `params.reason` instead. |
| `error.params` | [ErrorParams](#errorparams) | Yes |  |

### Warning

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string | Yes | `filter_param_ignored`. |
| `params` | object | Yes |  |
| `params.names` | array of string |  |  |

### Reauth

Re-authentication for an important operation. API keys must send it with every important operation; sessions re-authenticate with `POST /auth/reauth` instead and must not send it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password` | string | Yes | 1 to 1,024 characters. |
| `totp_code` | string |  | Required when two-factor authentication is enabled. |

### UserRef

A user. email is omitted for callers other than admins unless the user is the caller. deleted and anonymized appear only when true.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) or null |  | Only for admin callers and when the reference is the caller; null after anonymization. |
| `display_name` | string | Yes |  |
| `deleted` | `true` |  |  |
| `anonymized` | `true` |  |  |

### GroupRef

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes |  |
| `deleted` | `true` |  |  |

### UserLookup

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) | Yes |  |
| `display_name` | string | Yes |  |

### GroupLookup

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes |  |

### QuotaBreakdown

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `own_files` | integer | Yes | Size in bytes. |
| `group_uploads` | integer | Yes | Size in bytes. |
| `shared_uploads` | integer | Yes | Size in bytes. |
| `open_uploads` | integer | Yes | Size in bytes. |

### Quota

Computed on every request; never cached.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `limit_bytes` | integer or null | Yes | Effective limit; null is unlimited. |
| `used_bytes` | integer | Yes | Size in bytes. |
| `breakdown` | [QuotaBreakdown](#quotabreakdown) | Yes |  |

### UploadLastValues

The values of the last upload; only the upload screen uses them as initial values. Keys are absent until the first upload.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `expiry` | integer (at least 60) or string (`none`, `custom`) |  | Seconds, none (no expiry), or custom (a date was chosen; it is not kept). |
| `downloads` | integer or `"unlimited"` |  |  |
| `password_enabled` | boolean |  |  |
| `shared` | boolean |  |  |
| `owner_group_id` | integer or null |  |  |
| `server_encryption` | boolean |  |  |
| `e2e` | boolean |  |  |

### ListPreferences

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `chips` | array of [ChipId](#chipid) |  | Up to 6 items. Absent: the four default chips. |
| `shortcuts_enabled` | boolean |  | Absent: true. |

### MeGroup

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes |  |

### Me

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) | Yes |  |
| `display_name` | string | Yes |  |
| `role` | [Role](#role) | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes | Granted to the user directly. Empty for admins. |
| `group_permissions` | array of object | Yes | Granted through each group of the user. Empty for admins. |
| `group_permissions[].group_id` | integer | Yes |  |
| `group_permissions[].permissions` | array of [Permission](#permission) | Yes |  |
| `effective_permissions` | array of [Permission](#permission) | Yes | Direct permissions and those of every group of the user; all seven for admins. |
| `groups` | array of [MeGroup](#megroup) | Yes |  |
| `has_request_access` | boolean | Yes | The user owns a link (directly or through a group), is a member of one, or owns a received file without a link. |
| `language` | [Language](#language) | Yes |  |
| `timezone` | [Timezone](#timezone) | Yes |  |
| `theme` | [Theme](#theme) | Yes |  |
| `totp_enabled` | boolean | Yes |  |
| `totp_required` | boolean | Yes | `security.totp_policy` requires two-factor authentication of the user. |
| `recovery_codes_remaining` | integer | Yes | Unused recovery codes; 0 without two-factor authentication. |
| `must_change_password` | boolean | Yes |  |
| `upload_last_values` | [UploadLastValues](#uploadlastvalues) | Yes |  |
| `list_preferences` | [ListPreferences](#listpreferences) | Yes |  |
| `pending_email` | [Email](#email) or null | Yes |  |
| `pending_email_expires_at` | [UTCTime](#utctime) or null | Yes |  |
| `quota` | [Quota](#quota) | Yes |  |
| `csrf_token` | string |  | Only for sessions: the value of the `X-CSRF-Token` header. |

### MeUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `display_name` | string |  | 1 to 100 characters. |
| `language` | [Language](#language) |  |  |
| `timezone` | [Timezone](#timezone) |  |  |
| `theme` | [Theme](#theme) |  |  |
| `list_preferences` | [ListPreferences](#listpreferences) |  | Replaces the whole value; omitted keys return to their defaults. Requires `If-Match`. |

### LoginState

Type: string. Values: `active`, `mfa_pending`, `totp_enrollment_required`, `password_change_required`.

### LoginResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `state` | [LoginState](#loginstate) | Yes |  |
| `csrf_token` | string | Yes | The value of the `X-CSRF-Token` header for this session. |

### Session

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `last_seen_at` | [UTCTime](#utctime) | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes | The earlier of the idle and the absolute expiry. |
| `ip` | string or null | Yes |  |
| `user_agent` | string or null | Yes |  |
| `current` | boolean | Yes | True only for the session that made the request. |

### SavedFilter

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | 1 to 100 characters. |
| `query` | string | Yes | Up to 4,096 characters. Normalized query string of `GET /files`. |
| `vocab_version` | integer | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |
| `etag` | string | Yes | Value for `If-Match`. |

### SavedFilterCreate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | 1 to 100 characters. |
| `query` | string | Yes | Up to 4,096 characters. |

### SavedFilterUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  | 1 to 100 characters. |
| `query` | string |  | Up to 4,096 characters. |

### UserE2EKey

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `user_key_id` | integer | Yes |  |
| `version` | integer | Yes |  |
| `passphrase_kdf` | string | Yes | 2 to 1,024 characters. Key derivation parameters of the passphrase as the client wrote them. |
| `umk_by_passphrase` | [Base64URL](#base64url) | Yes |  |
| `umk_by_recovery` | [Base64URL](#base64url) | Yes |  |
| `ecdh_private_wrapped` | [Base64URL](#base64url) | Yes |  |
| `ecdh_public_key` | string | Yes | 65 bytes, base64url without padding. |
| `fingerprint` | string | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |

### UserE2EKeyCreate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `passphrase_kdf` | string | Yes | 2 to 1,024 characters. |
| `umk_by_passphrase` | [Base64URL](#base64url) | Yes |  |
| `umk_by_recovery` | [Base64URL](#base64url) | Yes |  |
| `ecdh_private_wrapped` | [Base64URL](#base64url) | Yes |  |
| `ecdh_public_key` | string | Yes | 65 bytes, base64url without padding. |

### UserE2EKeyUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | Yes | The version of the key that the client read; another version is 409 `state_conflict` (reason `e2e_key_version_mismatch`). |
| `passphrase_kdf` | string |  | 2 to 1,024 characters. |
| `umk_by_passphrase` | [Base64URL](#base64url) |  | New passphrase: `passphrase_kdf` and `umk_by_passphrase` together. |
| `umk_by_recovery` | [Base64URL](#base64url) |  | New recovery key. An important operation: API keys must send reauth. |
| `reauth` | [Reauth](#reauth) |  |  |

### GroupE2EKey

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `group_key_id` | integer | Yes |  |
| `public_key` | string | Yes | 65 bytes, base64url without padding. |
| `fingerprint` | string | Yes | The first 20 hex digits of the SHA-256 of the public key, in groups of 4 separated by spaces. |

### UserKeyShare

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `user_id` | integer | Yes |  |
| `user_key_id` | integer | Yes |  |
| `wrapped_private_key` | string | Yes | 126 bytes, base64url without padding. |

### GroupKeyShare

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `group_id` | integer | Yes |  |
| `group_key_id` | integer | Yes |  |
| `wrapped_private_key` | string | Yes | 126 bytes, base64url without padding. |

### KeyShare

A wrap of a private key for one user (with the user's current E2E key) or one group (with the current generation of the group key).

Type: [UserKeyShare](#userkeyshare) or [GroupKeyShare](#groupkeyshare).

### RequestE2EKeyInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `public_key` | string | Yes | 65 bytes, base64url without padding. |
| `shares` | array of [KeyShare](#keyshare) | Yes | At least 1 item. Wraps for the recipients at this point; must include one the caller can unwrap when the caller is a recipient. |

### GroupKeyGeneration

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `group_key_id` | integer | Yes |  |
| `public_key` | string | Yes | 65 bytes, base64url without padding. |
| `fingerprint` | string | Yes |  |
| `prev_group_key_id` | integer or null | Yes |  |
| `prev_private_wrapped` | string or null | Yes | 126 bytes, base64url without padding. |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `retired_at` | [UTCTime](#utctime) or null | Yes |  |

### GroupKeyMemberStatus

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `display_name` | string | Yes |  |
| `user_key_id` | integer or null | Yes |  |
| `ecdh_public_key` | string or null | Yes | 65 bytes, base64url without padding. |
| `e2e_status` | [E2EStatus](#e2estatus) | Yes |  |

### GroupKeyring

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `group_id` | integer | Yes |  |
| `generations` | array of [GroupKeyGeneration](#groupkeygeneration) | Yes | Newest first; the first one without `retired_at` is current. |
| `my_share` | object or null | Yes |  |
| `my_share.group_key_id` | integer | Yes |  |
| `my_share.user_key_id` | integer | Yes |  |
| `my_share.wrapped_private_key` | string | Yes | 126 bytes, base64url without padding. |
| `members` | array of [GroupKeyMemberStatus](#groupkeymemberstatus) | Yes |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) or null | Yes |  |

### GroupKeyCreate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `public_key` | string | Yes | 65 bytes, base64url without padding. |
| `prev_group_key_id` | integer |  | The current generation; omitted for the first generation and when no member holds the current one. |
| `prev_private_wrapped` | string |  | The private key of `prev_group_key_id` wrapped with the new public key. |
| `shares` | array of [UserKeyShare](#userkeyshare) | Yes | At least 1 item. Wraps for the members with an E2E key; includes the caller. |

### GroupKeySharesInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `group_key_id` | integer | Yes |  |
| `shares` | array of [UserKeyShare](#userkeyshare) | Yes | At least 1 item. |

### PendingRequestShares

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `file_request_id` | integer | Yes |  |
| `title` | string | Yes |  |
| `request_key_id` | integer | Yes |  |
| `users` | array of object | Yes |  |
| `users[].user_id` | integer | Yes |  |
| `users[].user_key_id` | integer | Yes |  |
| `users[].ecdh_public_key` | string | Yes | 65 bytes, base64url without padding. |
| `groups` | array of object | Yes |  |
| `groups[].group_id` | integer | Yes |  |
| `groups[].group_key_id` | integer | Yes |  |
| `groups[].public_key` | string | Yes | 65 bytes, base64url without padding. |

### PendingGroupShares

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `group_id` | integer | Yes |  |
| `name` | string | Yes |  |
| `group_key_id` | integer | Yes |  |
| `users` | array of object | Yes |  |
| `users[].user_id` | integer | Yes |  |
| `users[].user_key_id` | integer | Yes |  |
| `users[].ecdh_public_key` | string | Yes | 65 bytes, base64url without padding. |

### PendingShares

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `requests` | array of [PendingRequestShares](#pendingrequestshares) | Yes | Empty without `requests:read`. |
| `groups` | array of [PendingGroupShares](#pendinggroupshares) | Yes |  |
| `groups_without_key` | array of [GroupRef](#groupref) | Yes | Groups of the caller that have no current generation. |
| `groups_without_holders` | array of [GroupRef](#groupref) | Yes | Groups whose current generation no member holds. |
| `next_cursor` | string or null | Yes |  |

### E2EEnvelope

The owner envelope of a file key: `wrapped_key` with exactly one of `user_key_id` (61 bytes), `group_key_id` or `request_key_id` (126 bytes).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `wrapped_key` | [Base64URL](#base64url) | Yes |  |
| `user_key_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `request_key_id` | integer |  |  |

### E2EIndexEntry

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `sort_value` | string or integer or null | Yes | Value of the sort key of the request. |
| `e2e_header` | string | Yes | 64 bytes, base64url without padding. |
| `e2e_meta` | string | Yes | 1069 bytes, base64url without padding. |
| `envelope` | [E2EEnvelope](#e2eenvelope) or null | Yes |  |

### E2EIndex

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [E2EIndexEntry](#e2eindexentry) | Yes | Up to 5,000 items. |
| `truncated` | boolean | Yes | More than 5,000 files matched; the newest 5,000 are returned. |

### DetachedRequestKey

A wrap of the detached link key for the caller (`user_id`) or for a group of the caller (`group_id` with `group_key_id`), with the public key of the link key.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `request_key_id` | integer | Yes |  |
| `public_key` | string | Yes | The public key of the link key, 65 bytes, base64url without padding. |
| `user_id` | integer |  |  |
| `group_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `wrapped_private_key` | string | Yes | 126 bytes, base64url without padding. |

### RequestKeyWrap

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `request_key_id` | integer | Yes |  |
| `public_key` | string | Yes | 65 bytes, base64url without padding. |
| `retired_at` | [UTCTime](#utctime) or null | Yes |  |
| `user_id` | integer |  |  |
| `user_key_id` | integer |  |  |
| `group_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `wrapped_private_key` | string | Yes | 126 bytes, base64url without padding. |

### KeyRecipient

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `kind` | string | Yes | `user`, `group`. |
| `user` | [UserRef](#userref) |  |  |
| `group` | [GroupRef](#groupref) |  |  |
| `source` | string | Yes | `owner`, `owner_group`, `member`, `member_group`, `admin`. Why the recipient receives the link key. |
| `e2e_status` | [E2EStatus](#e2estatus) | Yes |  |

### FileType

Type: string. Values: `image`, `video`, `audio`, `document`, `archive`, `other`.

### File

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | Empty for E2E files; the name is in `e2e_meta`. |
| `size` | integer | Yes | Size in bytes. |
| `content_type` | string | Yes |  |
| `type_category` | [FileType](#filetype) | Yes |  |
| `owner_kind` | [OwnerKind](#ownerkind) | Yes |  |
| `owner_user` | [UserRef](#userref) or null | Yes |  |
| `owner_group` | [GroupRef](#groupref) or null | Yes |  |
| `uploaded_by_user` | [UserRef](#userref) or null | Yes |  |
| `shared_by_user` | [UserRef](#userref) or null | Yes |  |
| `received` | boolean | Yes |  |
| `file_request_id` | integer or null | Yes |  |
| `file_request_title` | string or null | Yes |  |
| `comment` | string or null | Yes | Received files only; empty for E2E. null when the caller may not read comments. |
| `e2e_comment` | [Base64URL](#base64url) or null | Yes | E2E received files only: the comment envelope (4,141 bytes). |
| `server_encryption` | boolean | Yes |  |
| `e2e` | boolean | Yes |  |
| `e2e_header` | string or null | Yes | 64 bytes, base64url without padding. |
| `e2e_meta` | string or null | Yes | 1069 bytes, base64url without padding. |
| `e2e_envelope` | [E2EEnvelope](#e2eenvelope) or null | Yes |  |
| `e2e_envelope_kind` | string or null | Yes | `user`, `group`, `request`. The key that the owner envelope of an end-to-end encrypted file is wrapped with: the user key of a user, a generation of the key of its owner group, or the key of a link. Given also when `e2e_envelope` is null because the caller cannot use the envelope; null for a file without an owner envelope (its link was shown once) and for a file without end-to-end encryption. |
| `has_password` | boolean | Yes |  |
| `expires_at` | [UTCTime](#utctime) or null | Yes |  |
| `downloads_remaining` | integer or null | Yes |  |
| `download_count` | integer | Yes |  |
| `share_url` | string or null | Yes | Download page /s/{token}; null for received files. E2E files need #k= added by the client. |
| `direct_url` | string or null | Yes | Direct download /dl/{token}; null for received files and E2E files. |
| `hotlink_url` | string or null | Yes |  |
| `purge_at` | [UTCTime](#utctime) or null | Yes | When the file is removed unless its expiry or download limit changes: 6 hours after the later of its expiry and its upload, 6 hours after the download that used up its limit, or the later of the two when both apply. null while the file has no expiry and downloads left. |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |

### FilePage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [File](#file) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  | Only with `with_total=true`. |
| `warnings` | array of [Warning](#warning) |  |  |

### FileUpdate

Omitted: unchanged. null clears `expires_at` (no expiry), `downloads_remaining` (unlimited) and password.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  | 1 to 255 characters. |
| `e2e_meta` | string |  | E2E files only: metadata envelope with the new name (1,069 bytes). |
| `expires_at` | [UTCTime](#utctime) or null |  |  |
| `expires_in` | integer |  | At least 60. |
| `downloads_remaining` | integer or null |  |  |
| `password` | string or null |  | 1 to 1,024 characters. |

### FileDuplicate

Fields override those of the source. Expiry and download count are required when the source has none left (received, expired, used up).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `name` | string |  | 1 to 255 characters. |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | At least 60. Seconds from completion. |
| `no_expiry` | `true` |  |  |
| `downloads_remaining` | integer |  |  |
| `unlimited_downloads` | `true` |  |  |
| `password` | string |  | 1 to 1,024 characters. |
| `e2e` | object |  | E2E files: the owner envelope of the copy (`group_key_id` with 126 bytes for a group owner, `user_key_id` with 61 bytes otherwise). |
| `e2e.wrapped_key` | [Base64URL](#base64url) | Yes |  |
| `e2e.user_key_id` | integer |  |  |
| `e2e.group_key_id` | integer |  |  |

### FileReplace

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `source_file_id` | integer | Yes |  |
| `name` | string |  | 1 to 255 characters. |

### FileTransfer

Exactly one of `owner_user_id`, `owner_email` and `owner_group_id`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `owner_user_id` | integer |  |  |
| `owner_email` | [Email](#email) |  |  |
| `owner_group_id` | integer |  |  |
| `e2e_rewrap` | [E2EEnvelope](#e2eenvelope) |  |  |
| `accept_e2e_loss` | boolean |  |  |

### BulkAction

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `action` | string | Yes | `delete`, `restore`, `move_to_shared`. |
| `file_ids` | array of integer | Yes | 1 to 1,000 items. |

### BulkResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `results` | array of object | Yes |  |
| `results[].id` | integer | Yes |  |
| `results[].ok` | boolean | Yes |  |
| `results[].error` | [Error](#error) |  |  |

### ArchiveRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `file_ids` | array of integer | Yes | 1 to 1,000 items. |

### RequestArchiveRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `file_ids` | array of integer |  | 1 to 1,000 items. |

### ArchiveTicket

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `ticket` | string | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes |  |
| `files` | integer | Yes |  |
| `size` | integer | Yes | Size in bytes. |

### Hotlink

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `hotlink_url` | string | Yes |  |

### RegenerateLinks

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `share` | boolean |  | Default true. |
| `hotlink` | boolean |  | Default false. |

### UploadOptions

`X-SH-Upload-Options` of `POST /files`. Exactly one of `expires_at`, `expires_in` and `no_expiry`, and exactly one of `downloads_remaining` and `unlimited_downloads`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | 1 to 255 characters. |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | At least 60. Seconds from completion. |
| `no_expiry` | `true` |  |  |
| `downloads_remaining` | integer |  |  |
| `unlimited_downloads` | `true` |  |  |
| `password` | string |  | 1 to 1,024 characters. |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `server_encryption` | boolean |  |  |

### UploadE2E

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `header` | string | Yes | 64 bytes, base64url without padding. |
| `meta` | string | Yes | 1069 bytes, base64url without padding. |
| `wrapped_key` | [Base64URL](#base64url) |  | 61 or 126 bytes. |
| `user_key_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `request_key_id` | integer |  |  |
| `comment` | string |  | Public uploads only (required there): the comment envelope, 4,141 bytes. |

### UploadCreate

Exactly one of `expires_at`, `expires_in` and `no_expiry`, and exactly one of `downloads_remaining` and `unlimited_downloads`, except with `replace_file_id`, which takes neither.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | Up to 255 characters. Empty for E2E. |
| `size` | integer | Yes | Size in bytes. |
| `content_type` | string |  | 3 to 255 characters. |
| `e2e` | [UploadE2E](#uploade2e) |  |  |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | At least 60. Seconds from completion. |
| `no_expiry` | `true` |  |  |
| `downloads_remaining` | integer |  |  |
| `unlimited_downloads` | `true` |  |  |
| `password` | string |  | 1 to 1,024 characters. |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `replace_file_id` | integer |  |  |
| `server_encryption` | boolean |  |  |

### PublicUploadCreate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | Up to 255 characters. Empty for E2E. |
| `size` | integer | Yes | Size in bytes. |
| `content_type` | string |  | 3 to 255 characters. |
| `e2e` | [UploadE2E](#uploade2e) |  |  |
| `comment` | string |  | Up to 1,000 characters. Links without E2E only. |

### UploadCreated

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string | Yes | Public ID of the upload session. |
| `upload_token` | string |  | Public uploads only: the value of `X-SH-Upload-Token`. |
| `chunk_size` | integer | Yes | Plain bytes per chunk. |
| `chunk_body_size` | integer | Yes | Body bytes of every chunk but the last. |
| `chunk_count` | integer | Yes |  |
| `upload_expires_at` | [UTCTime](#utctime) | Yes |  |

### UploadStatus

Type: string. Values: `open`, `completing`, `completed`, `aborted`, `expired`, `failed`.

### UploadSession

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string | Yes |  |
| `status` | [UploadStatus](#uploadstatus) | Yes |  |
| `error_code` | [ErrorCode](#errorcode) or null | Yes |  |
| `name` | string | Yes |  |
| `size` | integer | Yes | Size in bytes. |
| `chunk_count` | integer | Yes |  |
| `received_chunks` | array of integer | Yes |  |
| `file_id` | integer or null | Yes | The file, once completed. |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `upload_expires_at` | [UTCTime](#utctime) | Yes |  |

### FileRequestStatus

Type: string. Values: `accepting`, `stopped`, `expired`.

### FileRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `title` | string | Yes |  |
| `note` | string | Yes |  |
| `url` | string | Yes | The upload page /r/{token}. |
| `owner_kind` | string | Yes | `user`, `group`, `shared`. |
| `owner_user` | [UserRef](#userref) or null | Yes |  |
| `owner_group` | [GroupRef](#groupref) or null | Yes |  |
| `created_by_user` | [UserRef](#userref) or null | Yes |  |
| `shared_by_user` | [UserRef](#userref) or null | Yes |  |
| `is_member` | boolean | Yes | The caller is a member, directly or through a group. |
| `has_password` | boolean | Yes |  |
| `server_encryption` | boolean | Yes |  |
| `e2e` | boolean | Yes |  |
| `e2e_key` | object or null | Yes |  |
| `e2e_key.request_key_id` | integer | Yes |  |
| `e2e_key.public_key` | string | Yes | 65 bytes, base64url without padding. |
| `e2e_key.fingerprint` | string | Yes |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) or null | Yes |  |
| `expires_at` | [UTCTime](#utctime) or null | Yes |  |
| `max_files` | integer or null | Yes |  |
| `max_file_bytes` | integer or null | Yes |  |
| `received_count` | integer | Yes |  |
| `status` | [FileRequestStatus](#filerequeststatus) | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |

### FileRequestPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [FileRequest](#filerequest) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### FileRequestCreate

At most one of `expires_at`, `expires_in` and `no_expiry` (none: `requests.default_expiry_days`). Members: up to 50 users and groups together.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `title` | string | Yes | 1 to 200 characters. |
| `note` | string |  | Up to 2,000 characters. |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | At least 60. |
| `no_expiry` | `true` |  |  |
| `max_files` | integer |  |  |
| `unlimited_files` | `true` |  |  |
| `max_file_bytes` | integer |  |  |
| `unlimited_file_bytes` | `true` |  |  |
| `server_encryption` | boolean |  |  |
| `e2e` | boolean |  |  |
| `e2e_key` | [RequestE2EKeyInput](#requeste2ekeyinput) |  |  |
| `password` | string |  | 1 to 1,024 characters. |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `member_user_ids` | array of integer |  |  |
| `member_emails` | array of [Email](#email) |  |  |
| `member_group_ids` | array of integer |  |  |

### FileRequestUpdate

Omitted: unchanged. null clears `expires_at` (no expiry), `max_files` and `max_file_bytes` (unlimited; admins only) and password.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `title` | string |  | 1 to 200 characters. |
| `note` | string |  | Up to 2,000 characters. |
| `expires_at` | [UTCTime](#utctime) or null |  |  |
| `expires_in` | integer |  | At least 60. |
| `max_files` | integer or null |  |  |
| `max_file_bytes` | integer or null |  |  |
| `server_encryption` | boolean |  |  |
| `e2e` | boolean |  |  |
| `e2e_key` | [RequestE2EKeyInput](#requeste2ekeyinput) |  |  |
| `password` | string or null |  | 1 to 1,024 characters. |

### FileRequestTransfer

Exactly one of `owner_user_id`, `owner_email` and `owner_group_id`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `owner_user_id` | integer |  |  |
| `owner_email` | [Email](#email) |  |  |
| `owner_group_id` | integer |  |  |
| `accept_e2e_loss` | boolean |  |  |

### MoveToShared

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `accept_e2e_loss` | boolean |  |  |

### MemberUser

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) |  | Admin callers only. |
| `display_name` | string | Yes |  |
| `deleted` | `true` |  |  |

### MemberGroup

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes |  |
| `member_count` | integer | Yes |  |
| `deleted` | `true` |  |  |

### FileRequestMembers

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `users` | array of [MemberUser](#memberuser) | Yes |  |
| `groups` | array of [MemberGroup](#membergroup) | Yes |  |

### UserSelector

Exactly one of `user_id` and email.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `user_id` | integer |  |  |
| `email` | [Email](#email) |  |  |

### KeySharesInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `request_key_id` | integer | Yes |  |
| `shares` | array of [KeyShare](#keyshare) | Yes | At least 1 item. |

### RequestKeyRotate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `e2e_key` | [RequestE2EKeyInput](#requeste2ekeyinput) | Yes |  |

### AdminUser

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) or null | Yes |  |
| `display_name` | string | Yes |  |
| `role` | [Role](#role) | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `groups` | array of [GroupRef](#groupref) | Yes |  |
| `totp_enabled` | boolean | Yes |  |
| `must_change_password` | boolean | Yes |  |
| `quota_bytes` | integer or null | Yes | Saved value: null follows the setting, 0 is unlimited. |
| `file_count` | integer | Yes |  |
| `last_login_at` | [UTCTime](#utctime) or null | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |
| `anonymized` | boolean | Yes |  |

### AdminUserDetail

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) or null | Yes |  |
| `display_name` | string | Yes |  |
| `role` | [Role](#role) | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `groups` | array of [GroupRef](#groupref) | Yes |  |
| `totp_enabled` | boolean | Yes |  |
| `must_change_password` | boolean | Yes |  |
| `quota_bytes` | integer or null | Yes | Saved value: null follows the setting, 0 is unlimited. |
| `file_count` | integer | Yes |  |
| `last_login_at` | [UTCTime](#utctime) or null | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |
| `anonymized` | boolean | Yes |  |
| `language` | [Language](#language) | Yes |  |
| `timezone` | [Timezone](#timezone) | Yes |  |
| `group_permissions` | array of object | Yes |  |
| `group_permissions[].group_id` | integer | Yes |  |
| `group_permissions[].permissions` | array of [Permission](#permission) | Yes |  |
| `effective_permissions` | array of [Permission](#permission) | Yes |  |
| `quota` | [Quota](#quota) | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |

### AdminUserPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [AdminUser](#adminuser) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### UserCreate

Exactly one of password and `generate_password`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | [Email](#email) | Yes |  |
| `display_name` | string |  | 1 to 100 characters. |
| `role` | [Role](#role) |  |  |
| `language` | [Language](#language) |  |  |
| `timezone` | [Timezone](#timezone) |  |  |
| `password` | string |  | 1 to 1,024 characters. |
| `generate_password` | `true` |  |  |
| `must_change_password` | boolean |  | Default true. |
| `quota_bytes` | integer |  | 0 is unlimited; omitted follows the setting. |
| `permissions` | array of [Permission](#permission) |  | Omitted: `users.default_permissions`. Not allowed with role admin. |
| `reauth` | [Reauth](#reauth) |  |  |

### UserCreated

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) or null | Yes |  |
| `display_name` | string | Yes |  |
| `role` | [Role](#role) | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `groups` | array of [GroupRef](#groupref) | Yes |  |
| `totp_enabled` | boolean | Yes |  |
| `must_change_password` | boolean | Yes |  |
| `quota_bytes` | integer or null | Yes | Saved value: null follows the setting, 0 is unlimited. |
| `file_count` | integer | Yes |  |
| `last_login_at` | [UTCTime](#utctime) or null | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |
| `anonymized` | boolean | Yes |  |
| `language` | [Language](#language) | Yes |  |
| `timezone` | [Timezone](#timezone) | Yes |  |
| `group_permissions` | array of object | Yes |  |
| `group_permissions[].group_id` | integer | Yes |  |
| `group_permissions[].permissions` | array of [Permission](#permission) | Yes |  |
| `effective_permissions` | array of [Permission](#permission) | Yes |  |
| `quota` | [Quota](#quota) | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |
| `password` | string |  | Only with `generate_password`. |

### UserUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | [Email](#email) |  |  |
| `display_name` | string |  | 1 to 100 characters. |
| `role` | [Role](#role) |  |  |
| `language` | [Language](#language) |  |  |
| `timezone` | [Timezone](#timezone) |  |  |
| `quota_bytes` | integer or null |  | null follows the setting, 0 is unlimited. |
| `accept_e2e_loss` | boolean |  | Only when role changes from admin to user. |
| `reauth` | [Reauth](#reauth) |  |  |

### PermissionsInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `reauth` | [Reauth](#reauth) |  |  |

### Permissions

Normalized: a manage permission implies the view permission of the same range.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `permissions` | array of [Permission](#permission) | Yes |  |

### PasswordReissue

Exactly one of password and `generate_password`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password` | string |  | 1 to 1,024 characters. |
| `generate_password` | `true` |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### GeneratedPassword

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password` | string |  |  |

### Group

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | 1 to 64 characters. |
| `description` | string | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `member_count` | integer | Yes |  |
| `file_count` | integer | Yes |  |
| `request_count` | integer | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |

### GroupDetail

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | 1 to 64 characters. |
| `description` | string | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `member_count` | integer | Yes |  |
| `file_count` | integer | Yes |  |
| `request_count` | integer | Yes |  |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |
| `total_size` | integer | Yes | Size in bytes. |
| `e2e_key` | [GroupE2EKey](#groupe2ekey) or null | Yes |  |
| `e2e_key_holders` | integer | Yes |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) or null | Yes |  |
| `updated_at` | [UTCTime](#utctime) | Yes |  |

### GroupPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [Group](#group) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### GroupCreate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | 1 to 64 characters. |
| `description` | string |  | Up to 500 characters. |
| `permissions` | array of [Permission](#permission) |  |  |
| `member_user_ids` | array of integer |  | Up to 1,000 items. Active users; with `member_emails`, a user named twice counts once. |
| `member_emails` | array of [Email](#email) |  | Up to 1,000 items. |
| `reauth` | [Reauth](#reauth) |  |  |

### GroupUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  | 1 to 64 characters. |
| `description` | string |  | Up to 500 characters. |

### GroupMember

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `email` | [Email](#email) or null | Yes |  |
| `display_name` | string | Yes |  |
| `deleted` | `true` |  |  |
| `added_at` | [UTCTime](#utctime) | Yes |  |
| `e2e_status` | [E2EStatus](#e2estatus) | Yes |  |

### GroupMemberPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [GroupMember](#groupmember) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### GroupMemberAdd

Exactly one of `user_id` and email.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `user_id` | integer |  |  |
| `email` | [Email](#email) |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### MyGroup

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes |  |
| `description` | string | Yes |  |
| `permissions` | array of [Permission](#permission) | Yes |  |
| `members` | array of [MemberUser](#memberuser) | Yes |  |
| `e2e_key` | [GroupE2EKey](#groupe2ekey) or null | Yes |  |
| `e2e_key_holders` | integer | Yes |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) or null | Yes |  |

### ApiKeyStatus

Type: string. Values: `active`, `revoked`, `expired`.

### ApiKey

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | 1 to 100 characters. |
| `key_prefix` | string | Yes | shk_ and the first 8 characters. |
| `scopes` | array of [Scope](#scope) | Yes |  |
| `status` | [ApiKeyStatus](#apikeystatus) | Yes |  |
| `user` | [UserRef](#userref) | Yes |  |
| `created_via` | string | Yes | `web`, `api`, `cli`. |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes |  |
| `last_used_at` | [UTCTime](#utctime) or null | Yes |  |
| `revoked_at` | [UTCTime](#utctime) or null | Yes |  |

### ApiKeyCreated

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | 1 to 100 characters. |
| `key_prefix` | string | Yes | shk_ and the first 8 characters. |
| `scopes` | array of [Scope](#scope) | Yes |  |
| `status` | [ApiKeyStatus](#apikeystatus) | Yes |  |
| `user` | [UserRef](#userref) | Yes |  |
| `created_via` | string | Yes | `web`, `api`, `cli`. |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes |  |
| `last_used_at` | [UTCTime](#utctime) or null | Yes |  |
| `revoked_at` | [UTCTime](#utctime) or null | Yes |  |
| `key` | string | Yes | The full key; returned only here. |

### ApiKeyPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [ApiKey](#apikey) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### ApiKeyCreate

At most one of `expires_at` and `expires_in`; omitted: `security.api_key_default_days`. Never beyond `security.api_key_max_days`, nor beyond the calling key.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | Yes | 1 to 100 characters. |
| `scopes` | array of [Scope](#scope) | Yes | At least 1 item. |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | At least 86,400. Seconds. |
| `reauth` | [Reauth](#reauth) |  |  |

### ApiKeyUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  | 1 to 100 characters. |
| `scopes` | array of [Scope](#scope) |  | At least 1 item. A subset of the current scopes. |
| `expires_at` | [UTCTime](#utctime) |  | Not later than the current expiry. |

### SettingValue

A value of the type of the setting. Secret settings are read as {set: boolean}.

Type: string or integer or boolean or array or object or null.

### Settings

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `revision` | integer | Yes |  |
| `values` | object | Yes |  |

### SettingsPatch

Setting keys to new values; null resets a key to its default. Every key is validated together and saved in one transaction.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `reauth` | [Reauth](#reauth) |  |  |

### SettingsImpacts

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `impacts` | object | Yes |  |
| `impacts.received_files_to_delete` | integer | Yes |  |
| `impacts.uploads_to_abort` | integer | Yes |  |
| `impacts.requests_stopped` | integer | Yes |  |
| `impacts.restart_required` | array of string | Yes | Changed keys that take effect after a restart. |

### SettingDefinition

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `key` | string | Yes |  |
| `category` | string | Yes | `general`, `branding`, `uploads`, `hotlink`, `requests`, `encryption`, `logs`, `security`, `mail`, `storage`. |
| `type` | string | Yes | `bool`, `int`, `bytes`, `enum`, `string`, `url`, `ip`, `host`, `email`, `path`, `cidr_list`, `json`, `secret`. Kind of the value. bool: boolean. int and bytes: integer (bytes is a size in bytes; a change may also be given as a string with a KiB, MiB, GiB or TiB suffix). `cidr_list`: array of CIDR prefixes. json: JSON value. secret: never returned, read as {set: boolean}. The other kinds are strings. |
| `default` | [SettingValue](#settingvalue) | Yes |  |
| `minimum` | integer |  |  |
| `maximum` | integer |  |  |
| `step` | integer |  | A bytes value must be a multiple of step. |
| `min_length` | integer |  | Shortest string in characters, or secret in bytes. |
| `max_length` | integer |  | Longest string in characters, or secret in bytes. |
| `enum` | array of string |  |  |
| `required` | boolean | Yes |  |
| `required_when` | string |  | Condition under which the setting is required, e.g. `smtp.auth=true`. |
| `restart_required` | boolean | Yes |  |
| `secret` | boolean | Yes |  |

### SettingsSchema

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [SettingDefinition](#settingdefinition) | Yes |  |

### MailTest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `to` | [Email](#email) |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### MailTestResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `ok` | boolean | Yes |  |
| `failed_step` | string |  | `connect`, `tls`, `ehlo`, `auth`, `mail_from`, `rcpt_to`, `data`. |
| `smtp_code` | integer |  |  |
| `message` | string |  |  |

### StorageLocation

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `endpoint` | string |  |  |
| `allow_http` | boolean |  |  |
| `bucket` | string |  |  |
| `prefix` | string |  |  |

### StorageOptions

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `region` | string |  |  |
| `path_style` | boolean |  |  |
| `access_key_id` | string |  |  |
| `ca_file` | string |  |  |
| `delivery` | string |  | `proxy`, `redirect`. |
| `checksum` | string |  | `when_required`, `when_supported`. |

### StorageBackend

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `kind` | string | Yes | `local`, `s3`. |
| `name` | string | Yes |  |
| `is_upload_target` | boolean | Yes |  |
| `location` | [StorageLocation](#storagelocation) | Yes |  |
| `options` | [StorageOptions](#storageoptions) | Yes |  |
| `secret_set` | boolean | Yes |  |
| `blob_count` | integer | Yes |  |
| `stored_bytes` | integer | Yes | Size in bytes. |

### StorageBackends

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [StorageBackend](#storagebackend) | Yes |  |

### StorageTarget

Either `backend_id`, or kind with the fields of a new row.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `backend_id` | integer |  | An existing row to become the upload target. |
| `kind` | string |  | `local`, `s3`. |
| `name` | string |  | 1 to 64 characters. |
| `location` | [StorageLocation](#storagelocation) |  |  |
| `options` | [StorageOptions](#storageoptions) |  |  |
| `secret` | string |  | Secret access key; never returned. |
| `reauth` | [Reauth](#reauth) |  |  |

### StorageUpdate

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `options` | [StorageOptions](#storageoptions) |  |  |
| `secret` | string or null |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### StorageTestResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `ok` | boolean | Yes |  |
| `steps` | array of object | Yes |  |
| `steps[].step` | string | Yes |  |
| `steps[].ok` | boolean | Yes |  |
| `steps[].message` | string |  |  |

### SystemInfo

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | string | Yes |  |
| `api_version` | `1` | Yes |  |

### SystemConfig

Site values for the screens. The screens read it again on `settings.changed`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `site_name` | string | Yes |  |
| `logo_url` | string or null | Yes | URL path of the logo (\<base path>/branding/logo-\<version>.\<png\|webp>); null while the site has no logo. |
| `privacy_policy_url` | string or null | Yes |  |
| `footer_links` | array of object | Yes |  |
| `footer_links[].label` | string | Yes |  |
| `footer_links[].url` | string | Yes |  |
| `login_notice` | string | Yes |  |
| `limits` | object | Yes |  |
| `limits.max_file_bytes` | integer | Yes |  |
| `limits.max_files_per_upload` | integer | Yes | How many files one drop or selection may add. |
| `limits.max_expiry_days` | integer | Yes | 0 is no limit. |
| `limits.max_downloads` | integer | Yes | 0 is no limit. |
| `limits.allow_no_expiry` | boolean | Yes |  |
| `limits.allow_unlimited_downloads` | boolean | Yes |  |
| `limits.chunk_size` | integer | Yes |  |
| `limits.parallel` | integer | Yes | 1 to 4. How many chunks an upload sends at once (`upload.parallel`). |
| `requests` | object | Yes | Values of new file request links. |
| `requests.default_expiry_days` | integer | Yes | 0 to 3,650. The expiry given when none is chosen (`requests.default_expiry_days`). 0 is no expiry. |
| `requests.allow_no_expiry` | boolean | Yes | A link may have no expiry (`requests.allow_no_expiry`). |
| `requests.max_files` | integer | Yes | The number of files given when none is chosen, and the most that users other than administrators may choose (`requests.max_files`). |
| `requests.max_file_bytes` | integer | Yes | The size per file given when none is chosen, and the most that users other than administrators may choose (`requests.max_file_bytes`). |
| `requests.require_password` | boolean | Yes | Every link needs an access password (`requests.require_password`). |
| `encryption` | object | Yes |  |
| `encryption.server` | string | Yes | `unavailable`, `optional_off`, `optional_on`, `required`. |
| `encryption.e2e` | string | Yes | `unavailable`, `optional`, `required`. unavailable when `encryption.e2e_policy` is disabled or the public URL is http. |
| `encryption.e2e_blob_max_bytes` | integer | Yes |  |
| `features` | object | Yes |  |
| `features.requests` | boolean | Yes |  |
| `features.hotlinks` | boolean | Yes |  |
| `features.e2e_available` | boolean | Yes |  |
| `features.service_worker_downloads` | boolean | Yes |  |
| `mail_available` | boolean | Yes | SMTP is configured (`smtp.host` is set). |
| `password_reset_available` | boolean | Yes | Mail is available and `security.password_reset_enabled` is on. |

### Timezones

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `tzdata_version` | string | Yes |  |
| `items` | array of [Timezone](#timezone) | Yes |  |

### StatsBucket

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `start` | [UTCTime](#utctime) | Yes |  |
| `downloads` | integer | Yes |  |
| `bytes_sent` | integer | Yes | Size in bytes. |
| `uploads` | integer | Yes |  |
| `bytes_received` | integer | Yes | Size in bytes. |
| `request_uploads` | integer | Yes |  |

### StatsTotals

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `downloads` | integer | Yes |  |
| `bytes_sent` | integer | Yes | Size in bytes. |
| `uploads` | integer | Yes |  |
| `bytes_received` | integer | Yes | Size in bytes. |
| `request_uploads` | integer | Yes |  |

### Stats

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `granularity` | string | Yes | `day`, `hour`. |
| `timezone` | [Timezone](#timezone) | Yes |  |
| `buckets` | array of [StatsBucket](#statsbucket) | Yes | Non-zero buckets only. |
| `period_total` | [StatsTotals](#statstotals) | Yes |  |
| `all_time_total` | [StatsTotals](#statstotals) | Yes |  |
| `collecting_since` | [UTCTime](#utctime) or null | Yes |  |

### SystemStatus

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `collected_at` | [UTCTime](#utctime) | Yes |  |
| `server` | object | Yes |  |
| `server.version` | string | Yes |  |
| `server.go_version` | string | Yes |  |
| `server.sqlite_version` | string | Yes |  |
| `server.os` | string | Yes |  |
| `server.arch` | string | Yes |  |
| `server.started_at` | [UTCTime](#utctime) | Yes |  |
| `server.uptime_seconds` | integer | Yes |  |
| `memory` | object | Yes |  |
| `memory.total_bytes` | integer | Yes | Size in bytes. |
| `memory.heap_objects_bytes` | integer | Yes | Size in bytes. |
| `disk` | object | Yes |  |
| `disk.free_bytes` | integer | Yes | Size in bytes. |
| `disk.total_bytes` | integer | Yes | Size in bytes. |
| `disk.db_bytes` | integer | Yes | Size in bytes. |
| `disk.min_free_bytes` | integer | Yes | Size in bytes. |
| `storage` | array of [StorageBackend](#storagebackend) | Yes |  |
| `counts` | object | Yes |  |
| `counts.users` | integer | Yes |  |
| `counts.groups` | integer | Yes |  |
| `counts.user_files` | integer | Yes |  |
| `counts.group_files` | integer | Yes |  |
| `counts.shared_files` | integer | Yes |  |
| `counts.received_files` | integer | Yes |  |
| `counts.total_file_bytes` | integer | Yes | Size in bytes. |
| `counts.requests_accepting` | integer | Yes |  |
| `counts.requests_stopped` | integer | Yes |  |
| `counts.plain_blobs` | integer | Yes |  |
| `counts.garbage` | integer | Yes |  |
| `counts.garbage_failing` | integer | Yes |  |
| `mail` | object | Yes |  |
| `mail.configured` | boolean | Yes |  |
| `mail.sent` | integer | Yes |  |
| `mail.failed` | integer | Yes |  |
| `mail.last_failure_at` | [UTCTime](#utctime) or null | Yes |  |
| `mail.last_failure_step` | string or null | Yes |  |
| `log_files` | object | Yes | By kind: app, error, auth, access, audit. |
| `transfer` | object | Yes |  |
| `transfer.all_time` | [StatsTotals](#statstotals) | Yes |  |
| `transfer.last_30_days` | array of [StatsBucket](#statsbucket) | Yes |  |
| `warnings` | array of object | Yes |  |
| `warnings[].code` | string | Yes | `low_disk`, `plain_blobs`, `restart_pending`, `garbage_failing`, `requests_stopped_by_policy`, `no_active_admin`, `public_url_not_https`, `log_write_failed`. |
| `warnings[].params` | object |  |  |

### AuditLogEntry

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `occurred_at` | [UTCTime](#utctime) | Yes |  |
| `actor_type` | string | Yes | `user`, `api_key`, `cli_local`, `system`, `anonymous`. |
| `actor_user_id` | integer or null | Yes |  |
| `actor_name` | string or null | Yes |  |
| `actor_deleted` | boolean | Yes |  |
| `api_key_id` | integer or null | Yes |  |
| `api_key_prefix` | string or null | Yes |  |
| `action` | string | Yes |  |
| `target_type` | string or null | Yes |  |
| `target_id` | integer or null | Yes |  |
| `result` | string | Yes | `success`, `failure`. |
| `ip` | string or null | Yes |  |
| `user_agent` | string or null | Yes |  |
| `details` | object | Yes |  |

### AccessLogEntry

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `occurred_at` | [UTCTime](#utctime) | Yes |  |
| `event` | string | Yes |  |
| `file_id` | integer or null | Yes |  |
| `file_request_id` | integer or null | Yes |  |
| `file_name` | string or null | Yes |  |
| `request_title` | string or null | Yes |  |
| `ip` | string or null | Yes |  |
| `user_agent` | string or null | Yes |  |

### AuditLogPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [AuditLogEntry](#auditlogentry) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### AccessLogPage

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [AccessLogEntry](#accesslogentry) | Yes |  |
| `next_cursor` | string or null | Yes |  |
| `total` | integer |  |  |

### AuditLogExportRow

A row of the audit log export: the CSV columns as members. actor is the recorded `actor_name`, or for rows without a user the `actor_type` (`cli_local` (\<os_user>) for the CLI in local mode). `api_key` is the key prefix.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `time` | string | Yes | RFC 3339 to the second in the time zone of the caller, with a numeric offset. |
| `actor_type` | string | Yes | `user`, `api_key`, `cli_local`, `system`, `anonymous`. |
| `actor` | string | Yes |  |
| `actor_deleted` | boolean | Yes |  |
| `api_key` | string or null | Yes |  |
| `action` | string | Yes |  |
| `result` | string | Yes | `success`, `failure`. |
| `target_type` | string or null | Yes |  |
| `target_id` | integer or null | Yes |  |
| `ip` | string or null | Yes |  |
| `user_agent` | string or null | Yes |  |

### AccessLogExportRow

A row of the access log export: the CSV columns as members.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `time` | string | Yes | RFC 3339 to the second in the time zone of the caller, with a numeric offset. |
| `event` | string | Yes |  |
| `file_id` | integer or null | Yes |  |
| `file_name` | string or null | Yes |  |
| `file_request_id` | integer or null | Yes |  |
| `request_title` | string or null | Yes |  |
| `ip` | string or null | Yes |  |
| `user_agent` | string or null | Yes |  |

### LogPurgeResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `deleted` | integer | Yes |  |

### PrivacyRequest

At least one of ip, `file_id` and `file_request_id`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `from` | [UTCTime](#utctime) | Yes |  |
| `to` | [UTCTime](#utctime) | Yes |  |
| `ip` | string |  | Full IP or CIDR. |
| `file_id` | integer |  |  |
| `file_request_id` | integer |  |  |
| `events` | array of string |  |  |
| `ip_mode` | string |  | `none`, `truncated`. |
| `dry_run` | boolean |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### PrivacyResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `matched` | object | Yes |  |
| `matched.access_logs` | integer | Yes |  |
| `matched.audit_logs` | integer | Yes |  |
| `matched.upload_sessions` | integer | Yes |  |

### PublicShareLocked

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password_required` | `true` | Yes |  |

### PublicShare

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password_required` | `false` | Yes |  |
| `name` | string | Yes | Empty for E2E files. |
| `size` | integer | Yes | Size in bytes. |
| `content_type` | string | Yes |  |
| `expires_at` | [UTCTime](#utctime) or null | Yes |  |
| `downloads_remaining` | integer or null | Yes |  |
| `e2e` | boolean | Yes |  |
| `e2e_header` | string or null | Yes | 64 bytes, base64url without padding. |
| `e2e_meta` | string or null | Yes | 1069 bytes, base64url without padding. |
| `download_url` | string | Yes | /dl/{token}. |
| `e2e_blob_max_bytes` | integer | Yes | The largest end-to-end file in bytes that a browser saving through a Blob may download (setting `e2e.blob_fallback_max_bytes`). |

### PublicRequestLocked

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password_required` | `true` | Yes |  |
| `site_name` | string | Yes |  |
| `title` | string | Yes |  |

### PublicRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password_required` | `false` | Yes |  |
| `site_name` | string | Yes |  |
| `title` | string | Yes |  |
| `owner_name` | string | Yes | The display name of the owner user, the name of the owner group, or the site name for a shared link. |
| `note` | string | Yes |  |
| `expires_at` | [UTCTime](#utctime) or null | Yes |  |
| `remaining_files` | integer or null | Yes |  |
| `max_file_bytes` | integer | Yes |  |
| `server_encryption` | boolean | Yes |  |
| `e2e` | boolean | Yes |  |
| `e2e_key` | object or null | Yes |  |
| `e2e_key.request_key_id` | integer | Yes |  |
| `e2e_key.public_key` | string | Yes | 65 bytes, base64url without padding. |
| `has_my_files` | boolean | Yes | The uploader token of the caller matches one or more files of the link. |
| `e2e_blob_max_bytes` | integer | Yes | The largest end-to-end file in bytes that a browser saving through a Blob may download (setting `e2e.blob_fallback_max_bytes`). |

### UnlockInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password` | string | Yes | 1 to 1,024 characters. |

### ShareUnlocked

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `unlock_token` | string | Yes | Value of `X-SH-Unlock`. |
| `expires_at` | [UTCTime](#utctime) | Yes |  |

### RequestUnlocked

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `acceptance_token` | string | Yes | Value of `X-SH-Acceptance-Token`, also set as the acceptance cookie of the link. |
| `expires_at` | [UTCTime](#utctime) | Yes |  |

### MyFile

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | Yes |  |
| `name` | string | Yes | Empty for E2E. |
| `size` | integer | Yes | Size in bytes. |
| `created_at` | [UTCTime](#utctime) | Yes |  |
| `comment` | string | Yes |  |
| `deleted_at` | [UTCTime](#utctime) or null | Yes |  |
| `etag` | string | Yes | Value for `If-Match`. |
| `e2e_header` | string or null | Yes | 64 bytes, base64url without padding. |
| `e2e_meta` | string or null | Yes | 1069 bytes, base64url without padding. |
| `e2e_comment` | string or null | Yes | 4141 bytes, base64url without padding. |

### MyFiles

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [MyFile](#myfile) | Yes |  |
| `next_cursor` | string or null | Yes |  |

### MyFileUpdate

name or `e2e_meta`, and comment or `e2e_comment`, by whether the link uses E2E.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  | 1 to 255 characters. |
| `e2e_meta` | string |  | 1069 bytes, base64url without padding. |
| `comment` | string |  | Up to 1,000 characters. |
| `e2e_comment` | string |  | 4141 bytes, base64url without padding. |

### LoginInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | Yes | Up to 254 characters. |
| `password` | string | Yes | 1 to 1,024 characters. |
| `remember` | boolean |  | Keep the login after the browser is closed. Without it the cookie lasts until the browser is closed, and the session ends after at most 12 hours without use. Default: `false`. |

### TotpInput

Exactly one of code and `recovery_code`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string |  |  |
| `recovery_code` | string |  | Up to 64 characters. |

### ReauthInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `password` | string | Yes | 1 to 1,024 characters. |
| `totp_code` | string |  |  |

### PasswordResetAvailability

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `available` | boolean | Yes |  |

### PasswordResetRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | Yes | Up to 254 characters. |

### PasswordResetToken

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `token` | string | Yes |  |

### PasswordResetCheck

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `totp_required` | boolean | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes |  |

### PasswordResetComplete

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `token` | string | Yes |  |
| `password` | string | Yes | 1 to 1,024 characters. |
| `totp_code` | string |  |  |
| `recovery_code` | string |  | Up to 64 characters. |

### EmailChangeInput

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | [Email](#email) | Yes |  |
| `reauth` | [Reauth](#reauth) |  |  |

### EmailChangePending

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `pending_email` | [Email](#email) | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes |  |

### EmailChangeVerify

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string | Yes | Up to 32 characters. Six digits; spaces and hyphens are ignored. |

### PasswordChange

`current_password` re-authenticates a session. API keys also send reauth.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `current_password` | string | Yes | 1 to 1,024 characters. |
| `new_password` | string | Yes | 1 to 1,024 characters. |
| `reauth` | [Reauth](#reauth) |  |  |

### ReauthOnly

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `reauth` | [Reauth](#reauth) |  |  |

### TotpSetup

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `secret` | string | Yes | Base32, 32 characters. |
| `otpauth_uri` | string | Yes |  |
| `expires_at` | [UTCTime](#utctime) | Yes |  |

### TotpEnable

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string | Yes |  |
| `reauth` | [Reauth](#reauth) |  |  |

### RecoveryCodes

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `recovery_codes` | array of string | Yes | 10 to 10 items. |

### Event

Type: string. Values: `file.changed`, `request.changed`, `user.changed`, `group.changed`, `api_key.changed`, `me.changed`, `settings.changed`, `session.revoked`, `resync`.

### OpenAPIDocument

This document.

Type: object.

### SessionList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [Session](#session) | Yes |  |

### SavedFilterList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [SavedFilter](#savedfilter) | Yes |  |

### MyGroupList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [MyGroup](#mygroup) | Yes |  |

### UploadSessionList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [UploadSession](#uploadsession) | Yes |  |

### DetachedRequestKeyList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [DetachedRequestKey](#detachedrequestkey) | Yes |  |

### RequestKeyWrapList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [RequestKeyWrap](#requestkeywrap) | Yes |  |

### KeyRecipientList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `items` | array of [KeyRecipient](#keyrecipient) | Yes |  |
