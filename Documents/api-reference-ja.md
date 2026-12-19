# API リファレンス - SecureHands

SecureHands のサーバーの JSON API です。プログラムで読める定義（OpenAPI 3.1）は、サーバーの `/api/v1/openapi.json` と `secure_hands system openapi` で取得できます。

## 基本

### URL

以下のパスは `<公開 URL>/api/v1` からの相対です。公開 URL が `https://files.example.org` なら、`GET /files` は `https://files.example.org/api/v1/files` です。

### 認証

プログラムからは API キーを使います。「API キー」の画面か `secure_hands apikey create` で作り、`Authorization` ヘッダーで送ります。

```bash
curl -H "Authorization: Bearer shk_..." https://files.example.org/api/v1/files
```

- API キーでできることは、キーのスコープと、所有者の今の役割と権限の両方で許された範囲です。必要なスコープは操作ごとに書いています。複数あるときは、どれか 1 つで足ります。
- 画面は、`POST /auth/login` が設定するセッションの Cookie を使います。セッションで状態を変える要求には、セッションの `csrf_token` を `X-CSRF-Token` ヘッダーで付けます。

| スコープ | できること |
| --- | --- |
| `files:read`、`files:write`、`files:delete` | ファイルの閲覧、アップロードと変更、削除 |
| `requests:read`、`requests:write` | 受け取り用リンクの閲覧、作成と変更 |
| `api_keys:read`、`api_keys:write` | API キーの閲覧、作成と変更 |
| `me:read`、`me:write` | 自分のアカウントの閲覧、変更 |
| `logs:read`、`logs:write` | ログの閲覧、削除と匿名化 |
| `users:read`、`users:write` | ユーザーとグループの閲覧、変更 |
| `settings:read`、`settings:write` | 設定と保存先の閲覧、変更 |

### 再認証

重要な操作では、ユーザーのパスワードをもう一度確かめます。対象の操作には「再認証」と書いています。

- API キーでは、パスワードと、2 段階認証が有効ならそのコードを、要求のたびに送ります。本文の `reauth` フィールドか `X-SH-Reauth` ヘッダーを使います。
- セッションでは、先に `POST /auth/reauth` を呼びます。10 分間有効です。

### 要求と応答

- JSON の本文は `application/json` で、1 MiB までです。未知のフィールドと重複したキーはエラーになります。
- ID は整数です（アップロードの ID を除く）。時刻は `2026-12-14T00:00:00Z` のような RFC 3339 の UTC です。
- `PATCH` では、省いたフィールドは変わりません。消せるフィールドは `null` で消えます。
- 1 つのリソースの応答には `ETag` が付きます。`PATCH` と `DELETE` で `If-Match` に付けて送ると、ほかの人が先に変えていないことを確かめられます。
- 新しいリソースを作った 201 の応答には、その URL が `Location` に付きます。

### ページ送り

ページに分かれる一覧は、`items` と `next_cursor` を返します。`next_cursor` を `cursor` に渡すと次のページになり、最後のページでは `null` です。`limit` は 1〜200（既定 50）で、`with_total=true` を付けると `total` も返します。

### エラー

エラーは次の形です。判定には `code` と `params` を使います。`message` は人が読むための文です。

```json
{"error": {"code": "not_found", "message": "...", "params": {}}}
```

| ステータス | コード | 意味 |
| --- | --- | --- |
| 400 | `bad_request`, `validation_failed`, `invalid_cursor`, `digest_mismatch`, `policy_violation`, `too_many_chunks`, `verification_failed` | 要求の誤り |
| 401 | `unauthenticated`, `login_failed`, `totp_failed`, `password_required`, `password_incorrect` | 認証されていない（API キーでは `params.reason` が `invalid`、`revoked`、`expired` のどれか） |
| 403 | `forbidden`, `insufficient_scope`, `csrf_failed`, `cross_origin_rejected`, `reauth_required`, `reauth_failed`, `password_change_required`, `totp_enrollment_required`, `session_required`, `upload_revoked` | 権限やスコープの不足、または再認証が必要 |
| 404 | `not_found`, `upload_not_found` | 無いか、見る権限が無い。その URL の操作が無いときは `params.reason` が `no_route` |
| 405 | `method_not_allowed` | その URL で使えないメソッド |
| 409 | `state_conflict`, `last_admin`, `email_taken`, `group_name_taken`, `upload_incomplete`, `request_full` | 今の状態ではできない |
| 410 | `upload_expired` | アップロードの期限切れ |
| 412 | `precondition_failed` | `If-Match` が今の ETag と違う |
| 413 | `payload_too_large`, `quota_exceeded` | 大きすぎるか、容量の上限を超える |
| 415 | `unsupported_media_type` | 本文の形式が違う |
| 416 | `range_not_satisfiable` | 範囲の指定が正しくない |
| 429 | `rate_limited`, `concurrency_limited` | 回数の制限（`Retry-After` が付く）か同時の数の制限（付かない） |
| 500 | `internal_error` | サーバーのエラー |
| 503 | `server_busy`, `storage_unavailable`, `mail_unavailable` | 混雑（`Retry-After` が付く）、または保存先かメールを使えない |
| 507 | `insufficient_storage` | サーバーの空き容量の不足 |

### ファイルをアップロードする

`POST /files` は、1 回の要求でファイルをアップロードします。名前、期限、ダウンロード回数の上限は、JSON をパディングの無い base64url にして `X-SH-Upload-Options` ヘッダーで渡します。

```bash
OPTIONS=$(printf '%s' '{"name":"report.pdf","expires_in":604800,"downloads_remaining":5}' \
  | base64 | tr -d '\n=' | tr '+/' '-_')
curl -X POST -T report.pdf \
  -H "Authorization: Bearer shk_..." \
  -H "Content-Type: application/octet-stream" \
  -H "X-SH-Upload-Options: $OPTIONS" \
  https://files.example.org/api/v1/files
```

大きなファイルはチャンクに分けて送ります。`POST /uploads` で始め、`PUT /uploads/{id}/chunks/{index}` で 1 つずつ送り、`POST /uploads/{id}/complete` で完了します。

## 目次

- [ログイン](#ログイン)
- [自分のアカウント](#自分のアカウント)
- [ファイル](#ファイル)
- [受信ファイル](#受信ファイル)
- [アップロード](#アップロード)
- [受け取り用リンク](#受け取り用リンク)
- [検索](#検索)
- [ユーザー](#ユーザー)
- [グループ](#グループ)
- [API キー](#api-キー)
- [設定と保存先](#設定と保存先)
- [システム](#システム)
- [ログ](#ログ)
- [変更の通知](#変更の通知)
- [公開のページ](#公開のページ)
- [データ型](#データ型)

## ログイン

ログイン、ログアウト、再認証、パスワードの再設定。

### POST /auth/login

**ログイン ID とパスワードでログインする**

セッションの Cookie を設定します。メールアドレスの形でないログイン ID や登録の無いログイン ID もダミーのハッシュと照合し、パスワードの誤りと同じ 401 `login_failed` を返します。

- 認証: 不要
- 要求の本文: [LoginInput](#logininput)
- 応答: 200 [LoginResult](#loginresult)
- エラー: 400、401、413、415、429、503

### GET /auth/password-reset

**パスワードの再設定を使えるかどうかを返す**

available が true になるのは、`security.password_reset_enabled` が有効で、SMTP が設定されているときだけです。

- 認証: 不要
- 応答: 200 [PasswordResetAvailability](#passwordresetavailability)
- エラー: 429、503

### POST /auth/password-reset

**パスワードの再設定のメールを頼む**

ログイン ID の登録の有無にかかわらず、すぐに 204 を返し、メールはその後で送ります。1 時間に同じ IP から 10 回、または同じアドレスに 3 回を超えると 429 `rate_limited` です。パスワードの再設定を使えないときは 403 forbidden（reason `feature_disabled`）です。

- 認証: 不要
- 要求の本文: [PasswordResetRequest](#passwordresetrequest)
- 応答: 204 本文なし
- エラー: 400、403、413、415、429、503

### POST /auth/password-reset/check

**再設定のトークンを、使わずに確かめる**

トークンは使用済みになりません。形の誤り、登録の無いもの、期限切れはすべて 404 `not_found` で、IP ごとの不明なトークンの制限に数えます。パスワードの再設定を使えないときは 403 forbidden（reason `feature_disabled`）です。

- 認証: 不要
- 要求の本文: [PasswordResetToken](#passwordresettoken)
- 応答: 200 [PasswordResetCheck](#passwordresetcheck)
- エラー: 400、403、404、413、415、429、503

### POST /auth/password-reset/complete

**再設定のトークンで新しいパスワードを設定する**

正しくないもの、期限切れ、使用済みのトークンはすべて 404 `not_found` です。要求の処理中に期限が切れた場合も同じです。同じトークンで 2 つの要求が来ても、成功するのは 1 つだけです。2 段階認証のコードが無いか誤っていれば 401 `totp_failed` です。1 つのトークンで確かめるコードは、同時に届いた場合も含めて 5 回までです。5 回目の誤りでトークンが消え、それを超えたコードは確かめずに 404 `not_found` を返します。完了するとユーザーのすべてのセッションが失効し、ログインした状態にはなりません。パスワードの再設定を使えないときは 403 forbidden（reason `feature_disabled`）です。完了前の再設定は、パスワードの変更か再発行、またはメールアドレスの変更で無効になります。

- 認証: 不要
- 要求の本文: [PasswordResetComplete](#passwordresetcomplete)
- 応答: 204 本文なし
- エラー: 400、401、403、404、413、415、429、503

### POST /auth/totp

**2 段階認証のコードでログインを完了する**

ログアウトを除き、`mfa_pending` のセッションが呼べるのはこの操作だけです。1 つのセッションで確かめるコードは、同時に届いた場合も含めて 5 回までです。誤ったコードは 401 `totp_failed`、5 回目の誤りでセッションが終わって 401 unauthenticated になり、それを超えたコードは確かめずに 401 unauthenticated を返します。

- 認証: セッションだけ
- 要求の本文: [TotpInput](#totpinput)
- 応答: 200 [LoginResult](#loginresult)
- エラー: 400、401、403、413、415、503

### POST /auth/reauth

**重要な操作のためにセッションを再認証する**

回復コードは使えません。失敗は 403 `reauth_failed` で、ログインの制限に数えます。

- 認証: セッションだけ
- 要求の本文: [ReauthInput](#reauthinput)
- 応答: 204 本文なし
- エラー: 400、401、403、413、415、503

### POST /auth/logout

**ログアウトする**

- 認証: セッションだけ
- 応答: 204 本文なし
- エラー: 401、403、503

## 自分のアカウント

自分のアカウント、個人設定、セッション、E2E 鍵、保存した条件。

### GET /me

**自分のアカウントを取得する**

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [Me](#me)
- エラー: 401、403、503

### PATCH /me

**自分の個人設定を変更する**

本文に `list_preferences` があるときは `If-Match` が必須です。監査ログに残るのは表示名の変更だけです（`user.update`）。

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [MeUpdate](#meupdate)
- 応答: 200 [Me](#me)
- エラー: 400、401、403、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### POST /me/email-change

**新しいメールアドレスに確認コードを送る**

SMTP が無ければ 403 forbidden（reason `feature_disabled`）です。同じユーザーへのコードのメールが 60 秒に 1 通、または 1 時間に 5 通を超えると 429 `rate_limited` です。409 `email_taken` で終わった要求も 1 通と数えます。アドレスが使用中なら 409 `email_taken`、コードを送れなければ 503 `mail_unavailable` です。

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [EmailChangeInput](#emailchangeinput)
- 応答: 200 [EmailChangePending](#emailchangepending)
- エラー: 400、401、403、409、413、415、429、503

### DELETE /me/email-change

**確認待ちのメールアドレスの変更を取り消す**

- 認証: セッションか API キー（スコープ `me:write`）
- 応答: 204 本文なし
- エラー: 401、403、503

### POST /me/email-change/verify

**コードで新しいメールアドレスを確定する**

コードが誤っていれば 400 `verification_failed`（`params.remaining_attempts`）、期限切れなら 409 `state_conflict`（reason `verification_expired`）、アドレスが使用中なら 409 `email_taken` です。

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [EmailChangeVerify](#emailchangeverify)
- 応答: 200 [Me](#me)
- エラー: 400、401、403、409、413、415、503

### GET /me/groups

**自分のグループを一覧にする**

管理者以外には、所属者を {id, `display_name`, deleted?} で返します。

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [MyGroupList](#mygrouplist)
- エラー: 401、403、503

### GET /me/groups/{id}/e2e-keys

**自分のグループの鍵の世代を取得する**

グループの所属者だけが使えます。それ以外は、管理者も含めて 403 forbidden（reason `not_group_member`）です。

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [GroupKeyring](#groupkeyring)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /me/groups/{id}/e2e-keys

**自分のグループに新しい世代の鍵を登録する**

グループに現在の世代が無いとき、`prev_group_key_id` が現在の世代のとき、現在の世代を持つ所属者がいないときだけ受け付けます。それ以外は 409 `state_conflict`（reason `group_key_changed`）です。ラップに古いユーザーの鍵を使っていれば 409 `state_conflict`（reason `e2e_key_changed`）です。

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [GroupKeyCreate](#groupkeycreate)
- 応答: 201 [GroupKeyGeneration](#groupkeygeneration)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /me/groups/{id}/e2e-key-shares

**現在のグループの鍵のラップを所属者に登録する**

現在の世代を持つ所属者だけが使えます。鍵が変わっていれば 409 `state_conflict`（reason `e2e_key_changed` か `group_key_changed`）です。

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [GroupKeySharesInput](#groupkeysharesinput)
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /me/password

**自分のパスワードを変更する**

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [PasswordChange](#passwordchange)
- 応答: 204 本文なし
- エラー: 400、401、403、413、415、503

### POST /me/totp/setup

**2 段階認証の登録を始める**

登録が必須のユーザーの API キーでも使えます。

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [ReauthOnly](#reauthonly)
- 応答: 200 [TotpSetup](#totpsetup)
- エラー: 400、401、403、413、415、503

### POST /me/totp/enable

**2 段階認証の登録を完了する**

回復コードを一度だけ返します。

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [TotpEnable](#totpenable)
- 応答: 200 [RecoveryCodes](#recoverycodes)
- エラー: 400、401、403、413、415、503

### POST /me/totp/disable

**2 段階認証を解除する**

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [ReauthOnly](#reauthonly)
- 応答: 204 本文なし
- エラー: 400、401、403、413、415、503

### POST /me/totp/recovery-codes

**回復コードを新しいものに置き換える**

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [ReauthOnly](#reauthonly)
- 応答: 200 [RecoveryCodes](#recoverycodes)
- エラー: 400、401、403、413、415、503

### GET /me/sessions

**自分のブラウザのセッションを一覧にする**

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [SessionList](#sessionlist)
- エラー: 401、403、503

### DELETE /me/sessions

**自分のブラウザのセッションをすべて失効させる**

今のセッションも含みます。API キーは有効なままです。

- 認証: セッションか API キー（スコープ `me:write`）
- 応答: 204 本文なし
- エラー: 401、403、503

### DELETE /me/sessions/{id}

**自分のブラウザのセッションを 1 つ失効させる**

- 認証: セッションか API キー（スコープ `me:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /me/sessions/revoke-others

**今のセッションを除くすべてのセッションを失効させる**

- 認証: セッションだけ
- 応答: 204 本文なし
- エラー: 401、403、503

### GET /me/e2e-key

**自分の E2E 鍵を取得する**

E2E 鍵が無ければ null を返します。

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [UserE2EKey](#usere2ekey) か null
- エラー: 401、403、503

### PUT /me/e2e-key

**自分の E2E 鍵を作る**

既に鍵があれば 409 `state_conflict` です。HTTPS でないサイトでは 409 `state_conflict`（reason `e2e_requires_https`）です。

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [UserE2EKeyCreate](#usere2ekeycreate)
- 応答: 201 [UserE2EKey](#usere2ekey)
- エラー: 400、401、403、409、413、415、503

### PATCH /me/e2e-key

**パスフレーズか回復キーを変更する**

新しい回復キー（`umk_by_recovery`）は重要な操作で、パスフレーズの変更は重要な操作ではありません。version が現在のものでなければ 409 `state_conflict`（reason `e2e_key_version_mismatch`）です。

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [UserE2EKeyUpdate](#usere2ekeyupdate)
- 応答: 200 [UserE2EKey](#usere2ekey)
- エラー: 400、401、403、404、409、413、415、503

### DELETE /me/e2e-key

**自分の E2E 鍵を破棄する**

- 認証: セッションか API キー（スコープ `me:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### GET /me/e2e-key/pending-shares

**鍵を待っている人を一覧にする**

自分が鍵を開けて、受け取りを待つ人がいる受け取り用リンク（`requests:read` も必要。無ければ空）、待っている所属者のいるグループ、鍵の無いグループ、鍵を持つ所属者のいないグループを返します。1 ページは 100 件です。

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [PendingShares](#pendingshares)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |

### GET /me/saved-filters

**保存した条件を一覧にする**

名前、ID の順に並びます。

- 認証: セッションか API キー（スコープ `me:read`）
- 応答: 200 [SavedFilterList](#savedfilterlist)
- エラー: 401、403、503

### POST /me/saved-filters

**条件を保存する**

ユーザーごとに 50 件までです（超えると 400 `validation_failed`、field `saved_filters`、rule `out_of_range`）。

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [SavedFilterCreate](#savedfiltercreate)
- 応答: 201 [SavedFilter](#savedfilter)
- エラー: 400、401、403、413、415、503

### PATCH /me/saved-filters/{id}

**保存した条件の名前か内容を変更する**

- 認証: セッションか API キー（スコープ `me:write`）
- 要求の本文: [SavedFilterUpdate](#savedfilterupdate)
- 応答: 200 [SavedFilter](#savedfilter)
- エラー: 400、401、403、404、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### DELETE /me/saved-filters/{id}

**保存した条件を削除する**

- 認証: セッションか API キー（スコープ `me:write`）
- 応答: 204 本文なし
- エラー: 400、401、403、404、412、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

## ファイル

自分に見えるファイル。受信ファイルは、受信ファイルの操作と ID の指定でだけ扱えます。

### GET /files

**ファイルを一覧にする（受信ファイルを除く）**

`scope=shared` には `shared.view`、`scope=others` には `others.view` の権限が必要です。ほかのユーザーの所有者やアップロードした人で絞り込むにも `others.view` が必要です。

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 [FilePage](#filepage)
- エラー: 400、401、403、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `scope` | クエリ | string |  | `all`、`mine`、`group`、`shared`、`others`。 |
| `q` | クエリ | string |  | 200 文字まで。検索する語。E2E ファイルには一致しない。 |
| `has_expiry` | クエリ | boolean |  |  |
| `expires_within_days` | クエリ | integer |  | 1〜365。 |
| `has_password` | クエリ | boolean |  |  |
| `has_download_limit` | クエリ | boolean |  |  |
| `has_hotlink` | クエリ | boolean |  |  |
| `remaining_lte` | クエリ | integer |  | 1〜1,000,000。 |
| `downloaded` | クエリ | boolean |  |  |
| `encryption` | クエリ | string |  | none、server、e2e、both をカンマで区切る。 |
| `owner_user_id` | クエリ | integer |  |  |
| `owner_email` | クエリ | [Email](#email) |  |  |
| `owner_group_id` | クエリ | integer |  | このグループが所有するファイル。 |
| `uploaded_by_user_id` | クエリ | integer |  |  |
| `uploaded_by_email` | クエリ | [Email](#email) |  |  |
| `type` | クエリ | string |  | image、video、audio、document、archive、other をカンマで区切る。 |
| `size_min` | クエリ | integer |  |  |
| `size_max` | クエリ | integer |  |  |
| `uploaded_from` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `uploaded_to` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `inactive` | クエリ | boolean |  | true: 期限切れか回数を使い切り、削除を待っているもの。 |
| `sort` | クエリ | string |  | `uploaded`、`expires`、`name`、`size`、`downloads`。既定の並び順は、uploaded、size、downloads が desc、name、expires が asc。同じ値は ID の desc。expires では期限の無いファイルが、name では E2E ファイルが最後に来る。 |
| `order` | クエリ | [Order](#order) |  | 省くと、並べ替えの項目の既定の順。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /files

**1 回の要求でファイルをアップロードする**

E2E では使えません（E2E が必須なら 400 `policy_violation`）。ファイルの大きさの上限まで送れます。プロキシの制限を超える大きなファイルには /uploads を使います。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: `application/octet-stream`
- 応答: 201 [File](#file)
- エラー: 400、401、403、409、413、415、503、507

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `X-SH-Upload-Options` | ヘッダー | string | 必須 | 8,192 文字まで。[UploadOptions](#uploadoptions) の JSON を、パディングの無い base64url にしたもの。8 KiB まで。 |

### GET /files/e2e-index

**一覧のファイルの E2E の索引を取得する**

`GET /files` と同じクエリ（q と cursor を除く）を受け取り、当てはまる E2E ファイルの新しい順の 5,000 件を返します。クライアントが名前を復号するために使います。

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 [E2EIndex](#e2eindex)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `scope` | クエリ | string |  | `all`、`mine`、`group`、`shared`、`others`。 |
| `has_expiry` | クエリ | boolean |  |  |
| `expires_within_days` | クエリ | integer |  | 1〜365。 |
| `has_password` | クエリ | boolean |  |  |
| `has_download_limit` | クエリ | boolean |  |  |
| `has_hotlink` | クエリ | boolean |  |  |
| `remaining_lte` | クエリ | integer |  | 1〜1,000,000。 |
| `downloaded` | クエリ | boolean |  |  |
| `encryption` | クエリ | string |  | none、server、e2e、both をカンマで区切る。 |
| `owner_user_id` | クエリ | integer |  |  |
| `owner_email` | クエリ | [Email](#email) |  |  |
| `uploaded_by_user_id` | クエリ | integer |  |  |
| `uploaded_by_email` | クエリ | [Email](#email) |  |  |
| `type` | クエリ | string |  | image、video、audio、document、archive、other をカンマで区切る。 |
| `size_min` | クエリ | integer |  |  |
| `size_max` | クエリ | integer |  |  |
| `uploaded_from` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `uploaded_to` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `inactive` | クエリ | boolean |  | true: 期限切れか回数を使い切り、削除を待っているもの。 |
| `sort` | クエリ | string |  | `uploaded`、`expires`、`name`、`size`、`downloads`。既定の並び順は、uploaded、size、downloads が desc、name、expires が asc。同じ値は ID の desc。expires では期限の無いファイルが、name では E2E ファイルが最後に来る。 |
| `order` | クエリ | [Order](#order) |  | 省くと、並べ替えの項目の既定の順。 |

### GET /files/{id}

**ファイルを取得する**

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 [File](#file)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PATCH /files/{id}

**ファイルを編集する**

E2E ファイルでは name の代わりに `e2e_meta` を使います。暗号化はアップロードのときに決まり、変えられません。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: [FileUpdate](#fileupdate)
- 応答: 200 [File](#file)
- エラー: 400、401、403、404、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### DELETE /files/{id}

**ファイルを削除する（猶予期間のうちは元に戻せる）**

- 認証: セッションか API キー（スコープ `files:delete`）
- 応答: 204 本文なし
- エラー: 400、401、403、404、412、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### POST /files/{id}/hotlink

**ファイルのホットリンクを作る**

既にあればその URL を返します。作れないファイルでは 409 `state_conflict`（reason `hotlink_not_allowed`、`params.cause`）です。

- 認証: セッションか API キー（スコープ `files:write`）
- 応答: 200 [Hotlink](#hotlink)
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### DELETE /files/{id}/hotlink

**ファイルのホットリンクを削除する**

- 認証: セッションか API キー（スコープ `files:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/{id}/restore

**削除したファイルを元に戻す**

元に戻せなければ 409 `state_conflict`（reason `parent_deleted` か `owner_deleted`）です。受信ファイルで、リンクが既に上限の数のファイルを持っていれば 409 `request_full` です。

- 認証: セッションか API キー（スコープ `files:delete`）
- 応答: 200 [File](#file)
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/{id}/duplicate

**ファイルを複製する**

受信ファイルは所有者と管理者だけが複製できます。E2E の受信ファイルは複製できません（400 `validation_failed`、field id、rule `not_allowed`）。E2E ファイルには e2e が必要です（無ければ 409 `state_conflict`、reason `e2e_key_required`）。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: [FileDuplicate](#fileduplicate)
- 応答: 201 [File](#file)
- エラー: 400、401、403、404、409、413、415、503、507

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/{id}/regenerate-links

**ファイルの URL を新しくする**

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: [RegenerateLinks](#regeneratelinks)
- 応答: 200 [File](#file)
- エラー: 400、401、403、404、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/{id}/move-to-shared

**ファイルを共用へ移す**

`shared.manage` の権限が必要です。他人のファイルには `others.manage` も必要です。受信ファイルは共用にできません。

- 認証: セッションか API キー（スコープ `files:write`）
- 応答: 200 [File](#file)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/{id}/transfer

**ファイルの所有者を変更する**

できるのは、自分のファイルを自分のグループへ、自分のグループの間で、共用へ移した本人が共用から自分へ、の 3 つです。管理者は制限なくできます。グループに所属していなければ 403 forbidden（reason `not_group_member`）、鍵が変わったか復号できなくなるファイルがあれば 409 `state_conflict`（reason `e2e_key_changed` か `e2e_loss_not_accepted`）です。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: [FileTransfer](#filetransfer)
- 応答: 200 [File](#file)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/{id}/replace

**内容を自分のほかのファイルで置き換える**

URL、期限、ダウンロード回数の上限、ダウンロードの回数、パスワードは変わりません。名前は、name を指定しなければ置き換え元の名前になります。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: [FileReplace](#filereplace)
- 応答: 200 [File](#file)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### GET /files/{id}/content

**ファイルの内容をダウンロードする**

Range を 1 つ指定できます。ダウンロードの回数には数えません。E2E ファイルは暗号文のまま返します。

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 `application/octet-stream`、206 `application/octet-stream`
- エラー: 401、403、404、416、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `Range` | ヘッダー | string |  | 1 つのバイト範囲。 |

### GET /files/{id}/preview

**所有者向けにファイルをプレビューする**

- 認証: セッションだけ
- 応答: 200 `application/octet-stream`
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /files/archive

**複数のファイルの ZIP を準備する**

1〜1,000 個のファイルを指定できます。

- 認証: セッションか API キー（スコープ `files:read`）
- 要求の本文: [ArchiveRequest](#archiverequest)
- 応答: 201 [ArchiveTicket](#archiveticket)
- エラー: 400、401、403、413、415、429、503

### GET /files/archive/{ticket}/content

**準備した ZIP をダウンロードする**

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 `application/zip`
- エラー: 401、403、404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `ticket` | パス | string | 必須 | ZIP を準備する要求が返したチケット。 |

### POST /files/bulk

**1,000 個までのファイルを削除する、元に戻す、または共用へ移す**

必要なスコープは action で変わります（delete と restore は `files:delete`、`move_to_shared` は `files:write`）。結果はファイルごとに返します。

- 認証: セッションか API キー（スコープ `files:delete` か `files:write`）
- 要求の本文: [BulkAction](#bulkaction)
- 応答: 200 [BulkResult](#bulkresult)
- エラー: 400、401、403、413、415、503

## 受信ファイル

受け取り用リンクで受け取ったファイル。

### GET /received-files

**リンクをまたいで受信ファイルを一覧にする**

自分が使えるリンク（所有者、メンバー、管理者）の受信ファイルと、自分か自分のグループが所有するリンクの無い受信ファイルを返します（他人のものには `others.view` か管理者の役割が必要）。

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [FilePage](#filepage)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `file_request_id` | クエリ | integer |  |  |
| `unlinked` | クエリ | `true` |  |  |
| `owner_group_id` | クエリ | integer |  |  |
| `q` | クエリ | string |  | 200 文字まで。検索する語。E2E ファイルには一致しない。 |
| `encryption` | クエリ | string |  | none、server、e2e、both をカンマで区切る。 |
| `type` | クエリ | string |  | image、video、audio、document、archive、other をカンマで区切る。 |
| `size_min` | クエリ | integer |  |  |
| `size_max` | クエリ | integer |  |  |
| `uploaded_from` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `uploaded_to` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `sort` | クエリ | string |  | `uploaded`、`name`、`size`。既定の並び順は、uploaded、size が desc、name が asc。同じ値は ID の desc。 |
| `order` | クエリ | [Order](#order) |  | 省くと、並べ替えの項目の既定の順。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### GET /received-files/e2e-index

**一覧の受信ファイルの E2E の索引を取得する**

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [E2EIndex](#e2eindex)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `file_request_id` | クエリ | integer |  |  |
| `unlinked` | クエリ | `true` |  |  |
| `owner_group_id` | クエリ | integer |  |  |
| `encryption` | クエリ | string |  | none、server、e2e、both をカンマで区切る。 |
| `type` | クエリ | string |  | image、video、audio、document、archive、other をカンマで区切る。 |
| `size_min` | クエリ | integer |  |  |
| `size_max` | クエリ | integer |  |  |
| `uploaded_from` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `uploaded_to` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `sort` | クエリ | string |  | `uploaded`、`name`、`size`。既定の並び順は、uploaded、size が desc、name が asc。同じ値は ID の desc。 |
| `order` | クエリ | [Order](#order) |  | 省くと、並べ替えの項目の既定の順。 |

### GET /received-files/{id}/request-key

**リンクの無い受信ファイルの、切り離したリンクの鍵を取得する**

エンベロープが切り離したリンクの鍵を使う E2E の受信ファイルだけが対象です。ほかのファイルは 404 `not_found` です。

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [DetachedRequestKeyList](#detachedrequestkeylist)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

## アップロード

ログインしたユーザーの、チャンクに分けたアップロード。

### GET /uploads

**自分の未完了のアップロードを一覧にする**

状態が open か completing のものを返します。

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 [UploadSessionList](#uploadsessionlist)
- エラー: 401、403、503

### POST /uploads

**チャンクに分けたアップロードを始める**

`server_encryption` が方針に反すれば 400 `policy_violation` です。`shared.manage` の権限が無く shared を指定すると 403 forbidden、所属していないグループを指定すると 403 forbidden（reason `not_group_member`）です。グループの鍵が変わっていれば 409 `state_conflict`（reason `group_key_changed`）です。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: [UploadCreate](#uploadcreate)
- 応答: 201 [UploadCreated](#uploadcreated)
- エラー: 400、401、403、409、413、415、429、503、507

### GET /uploads/{id}

**アップロードの状態を取得する**

- 認証: セッションか API キー（スコープ `files:read`）
- 応答: 200 [UploadSession](#uploadsession)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |

### DELETE /uploads/{id}

**アップロードを中止する**

ページを再読み込みしたり閉じたりしたときも、keepalive で送られます。

- 認証: セッションか API キー（スコープ `files:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、409、410、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |

### PUT /uploads/{id}/chunks/{index}

**チャンクを 1 つ送る**

`Content-Length` は正確でなければなりません。受け取り済みのチャンクを同じ内容で送り直すと 204 です。受け取りの途中なら 409 `state_conflict`（reason `chunk_in_progress`、`Retry-After`: 1）、内容が違えば 409 `state_conflict`（reason `chunk_conflict`）です。

- 認証: セッションか API キー（スコープ `files:write`）
- 要求の本文: `application/octet-stream`
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、410、413、415、503、507

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |
| `index` | パス | integer | 必須 | 0 から始まるチャンクの番号。 |
| `Content-Digest` | ヘッダー | string |  | 本文の sha-256（省略できる）。違っていれば 400 `digest_mismatch`。 |

### POST /uploads/{id}/complete

**アップロードを完了する**

新しいファイルなら 201、完了済みなら同じファイルを 200 で返します。チャンクが足りなければ 409 `upload_incomplete`（`params.missing_chunks`）です。

- 認証: セッションか API キー（スコープ `files:write`）
- 応答: 201 [File](#file)、200 [File](#file)
- エラー: 401、403、404、409、410、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |

## 受け取り用リンク

受け取り用リンクと、そのメンバーと鍵。

### GET /file-requests

**受け取り用リンクを一覧にする**

`scope=shared` には `shared.view`、`scope=others` には `others.view` の権限が必要です。

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [FileRequestPage](#filerequestpage)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `scope` | クエリ | string |  | `all`、`mine`、`group`、`member`、`shared`、`others`。 |
| `owner_group_id` | クエリ | integer |  |  |
| `rekey_suggested` | クエリ | `true` |  |  |
| `sort` | クエリ | string |  | `created`、`expires`、`title`。既定の並び順は、created が desc、expires、title が asc。同じ値は ID の desc。expires では期限の無いリンクが最後に来る。 |
| `order` | クエリ | [Order](#order) |  | 省くと、並べ替えの項目の既定の順。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /file-requests

**受け取り用リンクを作成する**

`requests.create` の権限が必要です。共用のリンクには `shared.manage` も、グループのリンクにはそのグループへの所属も必要です（管理者はどのグループでも可）。条件に反すれば 409 `state_conflict`（reason `owner_cannot_be_member`、`e2e_key_required`、`e2e_key_changed`、`group_key_changed` のどれか）です。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [FileRequestCreate](#filerequestcreate)
- 応答: 201 [FileRequest](#filerequest)
- エラー: 400、401、403、409、413、415、429、503

### GET /file-requests/{id}

**受け取り用リンクを取得する**

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [FileRequest](#filerequest)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PATCH /file-requests/{id}

**受け取り用リンクを編集する**

所有者、メンバー、管理者が使えます。共用のリンクには `shared.manage`、他人のリンクには `others.manage` の権限で使えます。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [FileRequestUpdate](#filerequestupdate)
- 応答: 200 [FileRequest](#filerequest)
- エラー: 400、401、403、404、409、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### DELETE /file-requests/{id}

**受け取り用リンクを削除する**

所有者と管理者が使えます（共用のリンクは管理者だけ）。`received=move` を付けると、受信ファイルを自分に移します。

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、412、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `received` | クエリ | string |  | `delete`、`move`。削除するリンクの受信ファイルの扱い。受信ファイルがあれば必須。 |
| `accept_e2e_loss` | クエリ | `true` |  | 操作によって誰も復号できない暗号化ファイルが残るときに必要（無ければ 409 `state_conflict`、reason `e2e_loss_not_accepted`）。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### POST /file-requests/{id}/restore

**削除した受け取り用リンクを元に戻す**

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 200 [FileRequest](#filerequest)
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /file-requests/{id}/regenerate-link

**受け取り用リンクの URL を新しくする**

所有者と管理者が使えます。共用のリンクには `shared.manage`、他人のリンクには `others.manage` の権限で使えます。メンバーは 403 forbidden です。

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 200 [FileRequest](#filerequest)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /file-requests/{id}/move-to-shared

**受け取り用リンクを共用へ移す**

復号できなくなるファイルがあれば 409 `state_conflict` です（reason は、管理者以外では `last_key_holder`、管理者では `e2e_loss_not_accepted`）。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [MoveToShared](#movetoshared)
- 応答: 200 [FileRequest](#filerequest)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /file-requests/{id}/transfer

**受け取り用リンクの所有者を変更する**

新しい所有者がメンバーなら、同時にメンバーから外れます。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [FileRequestTransfer](#filerequesttransfer)
- 応答: 200 [FileRequest](#filerequest)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### GET /file-requests/{id}/members

**受け取り用リンクのメンバーを一覧にする**

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [FileRequestMembers](#filerequestmembers)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /file-requests/{id}/members

**ユーザーを ID かメールアドレスでメンバーに加える**

所有者と管理者が使えます（共用のリンクは管理者だけ）。ユーザーとグループを合わせて 50 までです。所有者を加えようとすると 409 `state_conflict`（reason `owner_cannot_be_member`）です。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [UserSelector](#userselector)
- 応答: 200 [MemberUser](#memberuser)
- エラー: 400、401、403、404、409、413、415、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PUT /file-requests/{id}/members/{user_id}

**ユーザーを ID でメンバーに加える**

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `user_id` | パス | integer | 必須 | ユーザーの ID。 |

### DELETE /file-requests/{id}/members/{user_id}

**メンバーのユーザーを外す**

外すと復号できる人がいなくなるときは 409 `state_conflict`（reason `last_key_holder`）です。

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `user_id` | パス | integer | 必須 | ユーザーの ID。 |

### PUT /file-requests/{id}/member-groups/{group_id}

**グループをメンバーに加える**

自分のグループか、`GET /groups/lookup` で見つけたグループを加えられます（管理者はどのグループでも可）。

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `group_id` | パス | integer | 必須 | グループの ID。 |

### DELETE /file-requests/{id}/member-groups/{group_id}

**メンバーのグループを外す**

- 認証: セッションか API キー（スコープ `requests:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `group_id` | パス | integer | 必須 | グループの ID。 |

### GET /file-requests/{id}/keys

**自分のためのリンクの鍵のラップを取得する**

自分と自分のグループのためのラップを返します（グループのものにはグループの鍵の世代が付く）。

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [RequestKeyWrapList](#requestkeywraplist)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /file-requests/{id}/keys

**E2E の受け取り用リンクの鍵を新しくする**

所有者と管理者が使えます。鍵が変わっていれば 409 `state_conflict`（reason `e2e_key_changed` か `group_key_changed`）です。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [RequestKeyRotate](#requestkeyrotate)
- 応答: 200 [FileRequest](#filerequest)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### GET /file-requests/{id}/key-recipients

**リンクの鍵を受け取る人を一覧にする**

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [KeyRecipientList](#keyrecipientlist)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /file-requests/{id}/key-shares

**リンクの鍵のラップを登録する**

その世代の鍵を開ける人だけが、今の受け取る人のためだけに登録できます。鍵が変わっていれば 409 `state_conflict`（reason `e2e_key_changed` か `group_key_changed`）です。

- 認証: セッションか API キー（スコープ `requests:write`）
- 要求の本文: [KeySharesInput](#keysharesinput)
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### GET /file-requests/{id}/files

**受け取り用リンクの受信ファイルを一覧にする**

所有者、メンバー、管理者が使えます。`shared.*` か `others.*` の権限でリンクの行だけが見える人は 403 forbidden です。

- 認証: セッションか API キー（スコープ `requests:read`）
- 応答: 200 [FilePage](#filepage)
- エラー: 400、401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `q` | クエリ | string |  | 200 文字まで。検索する語。E2E ファイルには一致しない。 |
| `encryption` | クエリ | string |  | none、server、e2e、both をカンマで区切る。 |
| `type` | クエリ | string |  | image、video、audio、document、archive、other をカンマで区切る。 |
| `size_min` | クエリ | integer |  |  |
| `size_max` | クエリ | integer |  |  |
| `uploaded_from` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `uploaded_to` | クエリ | string |  | 自分のタイムゾーンの YYYY-MM-DD か、RFC 3339。 |
| `sort` | クエリ | string |  | `uploaded`、`name`、`size`。既定の並び順は、uploaded、size が desc、name が asc。同じ値は ID の desc。 |
| `order` | クエリ | [Order](#order) |  | 省くと、並べ替えの項目の既定の順。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /file-requests/{id}/archive

**リンクの受信ファイルの ZIP を準備する**

`file_ids` を省くとすべての受信ファイルが対象です。`GET /files/archive/{ticket}/content` でダウンロードします。

- 認証: セッションか API キー（スコープ `files:read`）
- 要求の本文: [RequestArchiveRequest](#requestarchiverequest)
- 応答: 201 [ArchiveTicket](#archiveticket)
- エラー: 400、401、403、404、413、415、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

## 検索

ユーザーとグループの完全一致の検索。

### GET /users/lookup

**メールアドレスの完全一致でユーザーを探す**

管理者と、`requests.create`、`shared.view`、`others.view` のどれかの権限、自分かグループのリンク、所属するグループのどれかがあるユーザーが使えます。メールアドレスからユーザーを探すほかの操作と合わせて、ユーザーごとに 1 分間に 30 回までです。

- 認証: セッションか API キー（スコープ `requests:write` か `files:read`）
- 応答: 200 [UserLookup](#userlookup)
- エラー: 400、401、403、404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `email` | クエリ | string | 必須 | 254 文字まで。 |

### GET /groups/lookup

**名前の完全一致でグループを探す**

管理者と、`requests.create`、`shared.view`、`others.view` のどれかの権限、自分かグループのリンク、所属するグループのどれかがあるユーザーが使えます。メールアドレスからユーザーを探すほかの操作と合わせて、ユーザーごとに 1 分間に 30 回までです。

- 認証: セッションか API キー（スコープ `requests:write` か `files:read`）
- 応答: 200 [GroupLookup](#grouplookup)
- エラー: 400、401、403、404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `name` | クエリ | string | 必須 | 64 文字まで。 |

## ユーザー

ユーザーの管理（管理者）。

### GET /users

**ユーザーを一覧にする**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:read`）
- 応答: 200 [AdminUserPage](#adminuserpage)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `deleted` | クエリ | boolean |  | true: 削除済みのユーザーだけ。 |
| `q` | クエリ | string |  | 254 文字まで。メールアドレスと表示名の部分一致。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /users

**ユーザーを作成する**

管理者だけが使えます。確認のメールは送りません。アドレスが使用中なら 409 `email_taken` です。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [UserCreate](#usercreate)
- 応答: 201 [UserCreated](#usercreated)
- エラー: 400、401、403、409、413、415、503

### GET /users/{id}

**ユーザーを取得する**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:read`）
- 応答: 200 [AdminUserDetail](#adminuserdetail)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PATCH /users/{id}

**ユーザーを変更する**

管理者だけが使えます。email か role を変えるときは reauth が必要です。自分のメールアドレスは変えられません（403 forbidden、reason `self_service_required`）。ほかに 409 `email_taken`、409 `last_admin`、409 `state_conflict`（reason `e2e_loss_not_accepted`）を返します。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [UserUpdate](#userupdate)
- 応答: 200 [AdminUserDetail](#adminuserdetail)
- エラー: 400、401、403、404、409、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### DELETE /users/{id}

**ユーザーを削除する（記録は残る）**

管理者だけが使えます。ユーザーがファイルかリンクを所有していれば files が必須です。自分は削除できません（403 forbidden、reason `cannot_delete_self`）。最後の管理者なら 409 `last_admin` です。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、412、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `files` | クエリ | string |  | `delete`、`move_to_shared`、`transfer`。 |
| `to_user_id` | クエリ | integer |  |  |
| `to_user_email` | クエリ | [Email](#email) |  |  |
| `to_group_id` | クエリ | integer |  |  |
| `received` | クエリ | string |  | `delete`、`move`。削除するリンクの受信ファイルの扱い。受信ファイルがあれば必須。 |
| `accept_e2e_loss` | クエリ | `true` |  | 操作によって誰も復号できない暗号化ファイルが残るときに必要（無ければ 409 `state_conflict`、reason `e2e_loss_not_accepted`）。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### POST /users/{id}/anonymize

**削除済みのユーザーを匿名化する**

管理者だけが使えます。対象は削除済みのユーザーだけです（それ以外は 409 `state_conflict`、reason `user_not_deleted`）。元に戻せません。匿名化済みのユーザーはそのまま返します。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 200 [AdminUserDetail](#adminuserdetail)
- エラー: 400、401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### PUT /users/{id}/permissions

**ユーザーの権限を置き換える**

管理者だけが使えます。管理者のユーザーには使えません（400 `validation_failed`、field permissions、rule `not_allowed`）。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [PermissionsInput](#permissionsinput)
- 応答: 200 [Permissions](#permissions)
- エラー: 400、401、403、404、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /users/{id}/password-reissue

**ユーザーに新しいパスワードを設定する**

管理者だけが使えます。ユーザーのセッションを失効させ、完了前のパスワードの再設定を消します。自分のアカウントには使えません（403 forbidden、reason `self_service_required`）。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [PasswordReissue](#passwordreissue)
- 応答: 200 [GeneratedPassword](#generatedpassword)
- エラー: 400、401、403、404、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### POST /users/{id}/totp-reset

**ユーザーの 2 段階認証を解除する**

管理者だけが使えます。自分のアカウントには使えません（403 forbidden、reason `self_service_required`）。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### GET /users/{id}/sessions

**ユーザーのセッションを一覧にする**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:read`）
- 応答: 200 [SessionList](#sessionlist)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### DELETE /users/{id}/sessions

**ユーザーのセッションをすべて失効させる**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:write`）
- 応答: 204 本文なし
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

## グループ

グループの管理（管理者）。

### GET /groups

**グループを一覧にする**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:read`）
- 応答: 200 [GroupPage](#grouppage)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `deleted` | クエリ | boolean |  | true: 削除済みのグループだけ。 |
| `q` | クエリ | string |  | 64 文字まで。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /groups

**グループを作成する**

管理者だけが使えます。名前が使用中なら 409 `group_name_taken` です。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [GroupCreate](#groupcreate)
- 応答: 201 [GroupDetail](#groupdetail)
- エラー: 400、401、403、409、413、415、503

### GET /groups/{id}

**グループを取得する**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:read`）
- 応答: 200 [GroupDetail](#groupdetail)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PATCH /groups/{id}

**グループの名前か説明を変更する**

管理者だけが使えます。名前が使用中なら 409 `group_name_taken` です。

- 認証: セッションか API キー（スコープ `users:write`）
- 要求の本文: [GroupUpdate](#groupupdate)
- 応答: 200 [GroupDetail](#groupdetail)
- エラー: 400、401、403、404、409、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### DELETE /groups/{id}

**グループを削除する**

管理者だけが使えます。グループがファイルかリンクを所有していれば items が必須です。条件に反すれば 409 `state_conflict`（reason `upload_finalizing` と `Retry-After`: 2、または `e2e_loss_not_accepted`）です。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、412、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `items` | クエリ | string |  | `delete`、`move_to_shared`、`transfer`。 |
| `to_user_id` | クエリ | integer |  |  |
| `to_user_email` | クエリ | [Email](#email) |  |  |
| `to_group_id` | クエリ | integer |  |  |
| `received` | クエリ | string |  | `delete`、`move`。削除するリンクの受信ファイルの扱い。受信ファイルがあれば必須。 |
| `accept_e2e_loss` | クエリ | `true` |  | 操作によって誰も復号できない暗号化ファイルが残るときに必要（無ければ 409 `state_conflict`、reason `e2e_loss_not_accepted`）。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### PUT /groups/{id}/permissions

**グループの権限を置き換える**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [PermissionsInput](#permissionsinput)
- 応答: 200 [Permissions](#permissions)
- エラー: 400、401、403、404、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### GET /groups/{id}/members

**グループの所属者を一覧にする**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:read`）
- 応答: 200 [GroupMemberPage](#groupmemberpage)
- エラー: 400、401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /groups/{id}/members

**所属者を ID かメールアドレスで加える**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [GroupMemberAdd](#groupmemberadd)
- 応答: 200 [GroupMember](#groupmember)
- エラー: 400、401、403、404、409、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PUT /groups/{id}/members/{user_id}

**所属者を ID で加える**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `user_id` | パス | integer | 必須 | ユーザーの ID。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### DELETE /groups/{id}/members/{user_id}

**所属者を外す**

管理者だけが使えます。復号できなくなるファイルがあれば 409 `state_conflict`（reason `e2e_loss_not_accepted`）です。

- 認証: セッションか API キー（スコープ `users:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、404、409、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `user_id` | パス | integer | 必須 | ユーザーの ID。 |
| `accept_e2e_loss` | クエリ | `true` |  | 操作によって誰も復号できない暗号化ファイルが残るときに必要（無ければ 409 `state_conflict`、reason `e2e_loss_not_accepted`）。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

## API キー

API キー。

### GET /api-keys

**API キーを一覧にする**

自分のキーを返します。管理者は `user_id`、`user_email`、`all=true` のどれかを指定できます。

- 認証: セッションか API キー（スコープ `api_keys:read`）
- 応答: 200 [ApiKeyPage](#apikeypage)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `user_id` | クエリ | integer |  |  |
| `user_email` | クエリ | [Email](#email) |  |  |
| `all` | クエリ | `true` |  |  |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### POST /api-keys

**自分の API キーを作成する**

`api_keys.create` の権限が必要です。API キーを使って作るキーは、スコープも期限も元のキーを超えられません（スコープを超えると 403 `insufficient_scope`）。

- 認証: セッションか API キー（スコープ `api_keys:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [ApiKeyCreate](#apikeycreate)
- 応答: 201 [ApiKeyCreated](#apikeycreated)
- エラー: 400、401、403、413、415、503

### GET /api-keys/{id}

**API キーを取得する**

- 認証: セッションか API キー（スコープ `api_keys:read`）
- 応答: 200 [ApiKey](#apikey)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

### PATCH /api-keys/{id}

**名前を変える、スコープを減らす、または期限を早める**

キーでできることを広げる変更は 400 `validation_failed` です。管理者も他人のキーは変えられません。

- 認証: セッションか API キー（スコープ `api_keys:write`）
- 要求の本文: [ApiKeyUpdate](#apikeyupdate)
- 応答: 200 [ApiKey](#apikey)
- エラー: 400、401、403、404、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### DELETE /api-keys/{id}

**API キーを削除する**

- 認証: セッションか API キー（スコープ `api_keys:write`）
- 応答: 204 本文なし
- エラー: 400、401、403、404、412、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### POST /api-keys/{id}/revoke

**API キーを失効させる**

- 認証: セッションか API キー（スコープ `api_keys:write`）
- 応答: 200 [ApiKey](#apikey)
- エラー: 401、403、404、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

## 設定と保存先

設定、ロゴ、テストメール、保存先（管理者）。

### GET /settings

**すべての設定を取得する**

管理者だけが使えます。ETag は設定のリビジョンです。

- 認証: セッションか API キー（スコープ `settings:read`）
- 応答: 200 [Settings](#settings)
- エラー: 401、403、503

### PATCH /settings

**設定を変更する**

管理者だけが使えます。値は `settings set` と同じ形の文字列でも指定できます。`dry_run=true` は何も保存せず、reauth も要らず、[SettingsImpacts](#settingsimpacts) を返します。`apply_ip_mode_to_existing=true` は `logs.ip_mode` と一緒のときだけ受け付けます。公開 URL が HTTPS でないときに `encryption.e2e_policy` を disabled 以外にすると 409 `state_conflict`（reason `e2e_requires_https`）です。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [SettingsPatch](#settingspatch)
- 応答: 200 [Settings](#settings) か [SettingsImpacts](#settingsimpacts)。保存した設定。`dry_run=true` なら影響。
- エラー: 400、401、403、409、412、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `dry_run` | クエリ | `true` |  |  |
| `apply_ip_mode_to_existing` | クエリ | `true` |  |  |
| `If-Match` | ヘッダー | string |  | リソースの ETag。違っていれば 412 `precondition_failed`。無ければ確かめない。 |

### GET /settings/schema

**設定の定義を取得する**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `settings:read`）
- 応答: 200 [SettingsSchema](#settingsschema)
- エラー: 401、403、503

### PUT /settings/logo

**ロゴを設定する**

管理者だけが使えます。512 KiB までの PNG か WebP で、縦横はそれぞれ 1〜4096 ピクセル、形式は `Content-Type` と一致していなければなりません（違えば 400 `validation_failed`、field logo、rule `invalid_format`）。ロゴは `<ベースパス>/branding/logo-<SHA-256 の先頭 16 桁>.<png|webp>` で配信します。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 要求の本文: `image/png` か `image/webp`
- 応答: 204 本文なし
- エラー: 400、401、403、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### DELETE /settings/logo

**ロゴを消す**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 204 本文なし
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### POST /system/mail/test

**保存済みの SMTP の設定でテストメールを送る**

管理者だけが使えます。to を省くと自分に送ります。送信に失敗しても 200 で、ok が false になり、失敗した手順、SMTP の応答コード、応答の文を返します。SMTP が無ければ 403 forbidden（reason `feature_disabled`）、ユーザーごとに 1 時間に 10 通を超えると 429 `rate_limited` です。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [MailTest](#mailtest)
- 応答: 200 [MailTestResult](#mailtestresult)
- エラー: 400、401、403、413、415、429、503

### GET /system/storage

**保存先を一覧にする**

管理者だけが使えます。

- 認証: セッションか API キー（スコープ `settings:read`）
- 応答: 200 [StorageBackends](#storagebackends)
- エラー: 401、403、503

### PUT /system/storage

**新しいアップロードの保存先を変更する**

管理者だけが使えます。保存の前に接続を確かめ、失敗すれば何も保存せずに 503 `storage_unavailable` と `params.steps`（[StorageTestResult](#storagetestresult) の手順）を返します。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [StorageTarget](#storagetarget)
- 応答: 200 [StorageBackend](#storagebackend)
- エラー: 400、401、403、413、415、503

### POST /system/storage/test

**保存先への接続を確かめる**

管理者だけが使えます。何も保存しません。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [StorageTarget](#storagetarget)
- 応答: 200 [StorageTestResult](#storagetestresult)
- エラー: 400、401、403、413、415、503

### PATCH /system/storage/{id}

**保存先の設定かシークレットを変更する**

管理者だけが使えます。保存の前に接続を確かめ、失敗すれば何も保存せずに 503 `storage_unavailable` と `params.steps`（[StorageTestResult](#storagetestresult) の手順）を返します。

- 認証: セッションか API キー（スコープ `settings:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [StorageUpdate](#storageupdate)
- 応答: 200 [StorageBackend](#storagebackend)
- エラー: 400、401、403、404、413、415、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | integer | 必須 | 内部の ID。 |

## システム

版、サイトの値、タイムゾーン、統計、状態。

### GET /system/stats

**転送の統計を取得する**

管理者だけが使えます。区切りは自分のタイムゾーンに合わせます。期間は 400 日までです。

- 認証: セッションか API キー（スコープ `settings:read`）
- 応答: 200 [Stats](#stats)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `from` | クエリ | [UTCTime](#utctime) | 必須 |  |
| `to` | クエリ | [UTCTime](#utctime) | 必須 |  |
| `granularity` | クエリ | string | 必須 | `day`、`hour`。 |

### GET /system/status

**サーバーの状態を取得する**

管理者だけが使えます。要求のたびに集計します。

- 認証: セッションか API キー（スコープ `settings:read`）
- 応答: 200 [SystemStatus](#systemstatus)
- エラー: 401、403、503

### GET /system/info

**版を取得する**

セッションでも API キーでも使え、スコープは要りません。

- 認証: セッションか API キー（スコープは不要）
- 応答: 200 [SystemInfo](#systeminfo)
- エラー: 401、403、503

### GET /system/config

**画面が使うサイトの値を取得する**

セッションでも API キーでも使え、スコープは要りません。

- 認証: セッションか API キー（スコープは不要）
- 応答: 200 [SystemConfig](#systemconfig)
- エラー: 401、403、503

### GET /system/timezones

**IANA のタイムゾーンを一覧にする**

セッションでも API キーでも使え、スコープは要りません。

- 認証: セッションか API キー（スコープは不要）
- 応答: 200 [Timezones](#timezones)
- エラー: 401、403、503

### GET /openapi.json

**この API の定義を取得する**

セッションでも API キーでも使え、スコープは要りません。

- 認証: セッションか API キー（スコープは不要）
- 応答: 200 [OpenAPIDocument](#openapidocument)
- エラー: 401、403、503

## ログ

監査ログとアクセスログ。

### GET /logs/audit

**監査ログを一覧にする**

管理者と `logs.view` の権限のあるユーザーが使えます。新しい順に並びます。

- 認証: セッションか API キー（スコープ `logs:read`）
- 応答: 200 [AuditLogPage](#auditlogpage)
- エラー: 400、401、403、404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `from` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `to` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `event` | クエリ | string |  | イベント名をカンマで区切る（監査ログでは action）。 |
| `ip` | クエリ | string |  | 省略しない IP アドレスか CIDR。 |
| `file_id` | クエリ | integer |  |  |
| `file_request_id` | クエリ | integer |  |  |
| `result` | クエリ | string |  | `success`、`failure`。 |
| `actor_user_id` | クエリ | integer |  |  |
| `actor_email` | クエリ | [Email](#email) |  |  |
| `target_type` | クエリ | string |  |  |
| `target_id` | クエリ | integer |  |  |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### DELETE /logs/audit

**ある時刻より前の監査ログを削除する**

管理者だけが使えます。before は 30 日以上前でなければなりません（違えば 400 `validation_failed`、field before、rule `out_of_range`、limit 30）。

- 認証: セッションか API キー（スコープ `logs:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 200 [LogPurgeResult](#logpurgeresult)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `before` | クエリ | [UTCTime](#utctime) | 必須 | この時刻を含まない。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### GET /logs/audit/export

**監査ログを書き出す**

管理者と `logs.view` の権限のあるユーザーが使えます。

- 認証: セッションか API キー（スコープ `logs:read`）
- 応答: 200 `text/csv` か `application/json`。100,000 行までの記録です（超えると 400 `validation_failed`、field from、rule `out_of_range`、limit 100000）。CSV は BOM 付きの UTF-8 で、改行は CRLF、先頭の行は列名、値はすべて引用符で囲みます。=、+、-、@、タブ、CR で始まる値の先頭には引用符（'）を付けます。
- エラー: 400、401、403、404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `format` | クエリ | string | 必須 | `csv`、`json`。 |
| `from` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `to` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `event` | クエリ | string |  | イベント名をカンマで区切る（監査ログでは action）。 |
| `ip` | クエリ | string |  | 省略しない IP アドレスか CIDR。 |
| `file_id` | クエリ | integer |  |  |
| `file_request_id` | クエリ | integer |  |  |
| `result` | クエリ | string |  | `success`、`failure`。 |
| `actor_user_id` | クエリ | integer |  |  |
| `actor_email` | クエリ | [Email](#email) |  |  |
| `target_type` | クエリ | string |  |  |
| `target_id` | クエリ | integer |  |  |

### GET /logs/access

**アクセスログを一覧にする**

管理者と `logs.view` の権限のあるユーザーが使えます。新しい順に並びます。

- 認証: セッションか API キー（スコープ `logs:read`）
- 応答: 200 [AccessLogPage](#accesslogpage)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `from` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `to` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `event` | クエリ | string |  | イベント名をカンマで区切る（監査ログでは action）。 |
| `ip` | クエリ | string |  | 省略しない IP アドレスか CIDR。 |
| `file_id` | クエリ | integer |  |  |
| `file_request_id` | クエリ | integer |  |  |
| `limit` | クエリ | integer |  | 1〜200。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |
| `with_total` | クエリ | boolean |  | total を加える（同じ条件の件数を数える）。 |

### DELETE /logs/access

**ある時刻より前のアクセスログを削除する**

管理者だけが使えます。before は 30 日以上前でなければなりません（違えば 400 `validation_failed`、field before、rule `out_of_range`、limit 30）。

- 認証: セッションか API キー（スコープ `logs:write`）
- 再認証: `X-SH-Reauth` ヘッダー
- 応答: 200 [LogPurgeResult](#logpurgeresult)
- エラー: 400、401、403、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `before` | クエリ | [UTCTime](#utctime) | 必須 | この時刻を含まない。 |
| `X-SH-Reauth` | ヘッダー | string |  | 2,048 文字まで。API キーで使う {password, `totp_code`?} の JSON を、パディングの無い base64url にしたもの。2 KiB まで。セッションでは送れず（400 `bad_request`）、`POST /auth/reauth` を使う。 |

### GET /logs/access/export

**アクセスログを書き出す**

管理者と `logs.view` の権限のあるユーザーが使えます。

- 認証: セッションか API キー（スコープ `logs:read`）
- 応答: 200 `text/csv` か `application/json`。100,000 行までの記録です（超えると 400 `validation_failed`、field from、rule `out_of_range`、limit 100000）。CSV は BOM 付きの UTF-8 で、改行は CRLF、先頭の行は列名、値はすべて引用符で囲みます。=、+、-、@、タブ、CR で始まる値の先頭には引用符（'）を付けます。
- エラー: 400、401、403、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `format` | クエリ | string | 必須 | `csv`、`json`。 |
| `from` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `to` | クエリ | [UTCTime](#utctime) |  | この時刻を含む。 |
| `event` | クエリ | string |  | イベント名をカンマで区切る（監査ログでは action）。 |
| `ip` | クエリ | string |  | 省略しない IP アドレスか CIDR。 |
| `file_id` | クエリ | integer |  |  |
| `file_request_id` | クエリ | integer |  |  |

### POST /logs/access/anonymize

**本人からの請求に応じてログの記録を匿名化する**

管理者だけが使えます。ip を指定すると、当てはまるアップロードと監査ログの記録も匿名化します。

- 認証: セッションか API キー（スコープ `logs:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [PrivacyRequest](#privacyrequest)
- 応答: 200 [PrivacyResult](#privacyresult)
- エラー: 400、401、403、413、415、503

### POST /logs/access/delete

**本人からの請求に応じてログの記録を削除する**

管理者だけが使えます。当てはまるアクセスログを削除し、当てはまるアップロードと監査ログの記録を匿名化します。

- 認証: セッションか API キー（スコープ `logs:write`）
- 再認証: 本文の `reauth`
- 要求の本文: [PrivacyRequest](#privacyrequest)
- 応答: 200 [PrivacyResult](#privacyresult)
- エラー: 400、401、403、413、415、503

## 変更の通知

画面のための Server-Sent Events。

### GET /events

**変更の通知を受け取る（Server-Sent Events）**

どのメッセージにも [Event](#event)にあるイベント名が付きます。ユーザーごとの上限を超えると 429 `concurrency_limited`（kind events）、サーバーの上限を超えると 503 `server_busy` です。

- 認証: セッションだけ
- 応答: 200 `text/event-stream`
- エラー: 401、403、429、503

## 公開のページ

ダウンロードページ、アップロードページ、そのアップロード。ログインは要りません。

### GET /public/shares/{token}

**ダウンロードページの値を取得する**

使えないトークンは、理由にかかわらず 404 `not_found` です。

- 認証: 不要
- 応答: 200 [PublicShareLocked](#publicsharelocked) か [PublicShare](#publicshare)
- エラー: 404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | ダウンロードページの URL のトークン。 |
| `X-SH-Unlock` | ヘッダー | string |  | 開いたことを示す Cookie の無いクライアントが使う `unlock_token`。 |

### POST /public/shares/{token}/unlock

**パスワード付きのダウンロードを開く**

開いたことを示す Cookie を設定し、`X-SH-Unlock` に使う同じ値も返します。パスワードが誤っていれば 401 `password_incorrect` です。

- 認証: 不要
- 要求の本文: [UnlockInput](#unlockinput)
- 応答: 200 [ShareUnlocked](#shareunlocked)
- エラー: 400、401、404、413、415、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | ダウンロードページの URL のトークン。 |

### GET /public/requests/{token}

**アップロードページの値を取得する**

上限の数に達したリンクは、そのリンクにファイルを送った人のトークンがあるときだけ 200 を返します。

- 認証: 不要
- 応答: 200 [PublicRequestLocked](#publicrequestlocked) か [PublicRequest](#publicrequest)
- エラー: 404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `X-SH-Acceptance-Token` | ヘッダー | string |  | `POST /public/requests/{token}/unlock` で得た受付のトークン。アクセスパスワードのあるリンクでは、このヘッダーかリンクの受付の Cookie（sh_accept_\<f>。unlock が設定する）のどちらかが必要で、両方あればヘッダーが優先される。ヘッダーが無く、Cookie のトークンが無効（期限切れ、ほかのリンクのもの、アクセスパスワードの変更より前のもの）なら、応答でその Cookie を消す。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |

### POST /public/requests/{token}/unlock

**アクセスパスワードで受け取り用リンクを開く**

リンクの受付の Cookie（sh_accept_\<f>。HttpOnly、SameSite=Strict、Path は \<ベースパス>/、HTTPS では Secure、`expires_at` まで有効）を設定し、`X-SH-Acceptance-Token` に使う同じ値も返します。パスワードが誤っていれば 401 `password_incorrect` です。

- 認証: 不要
- 要求の本文: [UnlockInput](#unlockinput)
- 応答: 200 [RequestUnlocked](#requestunlocked)
- エラー: 400、401、404、413、415、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |

### POST /public/requests/{token}/uploads

**受け取り用リンクへのアップロードを始める**

送った人を示すトークンが無ければ作ります（Cookie か `X-SH-Uploader`）。上限の数に達したリンクは 404 `not_found` ですが、そのリンクにファイルを送った人のトークンがあれば 409 `request_full` です。

- 認証: 不要
- 要求の本文: [PublicUploadCreate](#publicuploadcreate)
- 応答: 201 [UploadCreated](#uploadcreated)（更新した受付のトークンを `X-SH-Acceptance-Token` で返す）
- エラー: 400、404、409、413、415、429、503、507

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `X-SH-Acceptance-Token` | ヘッダー | string |  | `POST /public/requests/{token}/unlock` で得た受付のトークン。アクセスパスワードのあるリンクでは、このヘッダーかリンクの受付の Cookie（sh_accept_\<f>。unlock が設定する）のどちらかが必要で、両方あればヘッダーが優先される。ヘッダーが無く、Cookie のトークンが無効（期限切れ、ほかのリンクのもの、アクセスパスワードの変更より前のもの）なら、応答でその Cookie を消す。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |

### GET /public/requests/{token}/my-files

**自分がリンクに送ったファイルを一覧にする**

- 認証: 不要
- 応答: 200 [MyFiles](#myfiles)
- エラー: 400、404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `X-SH-Acceptance-Token` | ヘッダー | string |  | `POST /public/requests/{token}/unlock` で得た受付のトークン。アクセスパスワードのあるリンクでは、このヘッダーかリンクの受付の Cookie（sh_accept_\<f>。unlock が設定する）のどちらかが必要で、両方あればヘッダーが優先される。ヘッダーが無く、Cookie のトークンが無効（期限切れ、ほかのリンクのもの、アクセスパスワードの変更より前のもの）なら、応答でその Cookie を消す。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |
| `cursor` | クエリ | string |  | 前のページの `next_cursor`。中身に意味は無い。 |

### GET /public/requests/{token}/my-files/{id}/content

**自分が送ったファイルをダウンロードする**

受付のトークンは要りません。

- 認証: 不要
- 応答: 200 `application/octet-stream`、206 `application/octet-stream`
- エラー: 404、416、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |
| `Range` | ヘッダー | string |  | 1 つのバイト範囲。 |

### PATCH /public/requests/{token}/my-files/{id}

**自分が送ったファイルの名前かコメントを変える**

- 認証: 不要
- 要求の本文: [MyFileUpdate](#myfileupdate)
- 応答: 200 [MyFile](#myfile)
- エラー: 400、404、412、413、415、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `X-SH-Acceptance-Token` | ヘッダー | string |  | `POST /public/requests/{token}/unlock` で得た受付のトークン。アクセスパスワードのあるリンクでは、このヘッダーかリンクの受付の Cookie（sh_accept_\<f>。unlock が設定する）のどちらかが必要で、両方あればヘッダーが優先される。ヘッダーが無く、Cookie のトークンが無効（期限切れ、ほかのリンクのもの、アクセスパスワードの変更より前のもの）なら、応答でその Cookie を消す。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |
| `If-Match` | ヘッダー | string | 必須 | リソースの ETag。必須（無ければ 400 `validation_failed`、field `If-Match`、rule required）。 |

### DELETE /public/requests/{token}/my-files/{id}

**自分が送ったファイルを削除する**

30 秒以内なら元に戻せます。

- 認証: 不要
- 応答: 204 本文なし
- エラー: 404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `X-SH-Acceptance-Token` | ヘッダー | string |  | `POST /public/requests/{token}/unlock` で得た受付のトークン。アクセスパスワードのあるリンクでは、このヘッダーかリンクの受付の Cookie（sh_accept_\<f>。unlock が設定する）のどちらかが必要で、両方あればヘッダーが優先される。ヘッダーが無く、Cookie のトークンが無効（期限切れ、ほかのリンクのもの、アクセスパスワードの変更より前のもの）なら、応答でその Cookie を消す。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |

### POST /public/requests/{token}/my-files/{id}/restore

**自分が削除したファイルを元に戻す**

自分が削除したファイルだけが対象です（それ以外は 404 `not_found`）。リンクが既に上限の数のファイルを持っていれば 409 `request_full` です。

- 認証: 不要
- 応答: 200 [MyFile](#myfile)
- エラー: 404、409、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `token` | パス | string | 必須 | アップロードページの URL のトークン。 |
| `id` | パス | integer | 必須 | 内部の ID。 |
| `X-SH-Acceptance-Token` | ヘッダー | string |  | `POST /public/requests/{token}/unlock` で得た受付のトークン。アクセスパスワードのあるリンクでは、このヘッダーかリンクの受付の Cookie（sh_accept_\<f>。unlock が設定する）のどちらかが必要で、両方あればヘッダーが優先される。ヘッダーが無く、Cookie のトークンが無効（期限切れ、ほかのリンクのもの、アクセスパスワードの変更より前のもの）なら、応答でその Cookie を消す。 |
| `X-SH-Uploader` | ヘッダー | string |  | 送った人を示す Cookie の無いクライアントが使うトークン。 |

### GET /public/uploads/{id}

**受け取り用リンクへのアップロードの状態を取得する**

- 認証: 不要
- 応答: 200 [UploadSession](#uploadsession)
- エラー: 404、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |
| `X-SH-Upload-Token` | ヘッダー | string | 必須 | 受け取り用リンクへのアップロードを始めたときに得た `upload_token`。 |

### DELETE /public/uploads/{id}

**受け取り用リンクへのアップロードを中止する**

- 認証: 不要
- 応答: 204 本文なし
- エラー: 403、404、409、410、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |
| `X-SH-Upload-Token` | ヘッダー | string | 必須 | 受け取り用リンクへのアップロードを始めたときに得た `upload_token`。 |

### PUT /public/uploads/{id}/chunks/{index}

**受け取り用リンクへのアップロードのチャンクを 1 つ送る**

- 認証: 不要
- 要求の本文: `application/octet-stream`
- 応答: 204 本文なし
- エラー: 400、403、404、409、410、413、415、429、503、507

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |
| `index` | パス | integer | 必須 | 0 から始まるチャンクの番号。 |
| `X-SH-Upload-Token` | ヘッダー | string | 必須 | 受け取り用リンクへのアップロードを始めたときに得た `upload_token`。 |
| `Content-Digest` | ヘッダー | string |  | 本文の sha-256（省略できる）。違っていれば 400 `digest_mismatch`。 |

### POST /public/uploads/{id}/complete

**受け取り用リンクへのアップロードを完了する**

- 認証: 不要
- 応答: 201 [MyFile](#myfile)、200 [MyFile](#myfile)
- エラー: 403、404、409、410、429、503

| パラメーター | 場所 | 型 | 必須 | 説明 |
| --- | --- | --- | --- | --- |
| `id` | パス | string | 必須 | アップロードの公開 ID。形が違えば 404 `upload_not_found`。 |
| `X-SH-Upload-Token` | ヘッダー | string | 必須 | 受け取り用リンクへのアップロードを始めたときに得た `upload_token`。 |

## データ型

要求と応答の本文の JSON です。「必須」の無いフィールドは、省けるか、応答に現れないことがあります。

### UTCTime

秒までの RFC 3339 の UTC の時刻。例: 2026-12-14T00:00:00Z。要求では、時差の付いた RFC 3339 の時刻も受け付ける。

型: string。

### Base64URL

パディングの無い base64url で表したバイト列。

型: string。

### Email

メールアドレス。ログイン ID を兼ねる。サーバーは正規化してから比べる。

型: string。3〜254 文字。

### Permission

型: string。値: `shared.view`、`shared.manage`、`others.view`、`others.manage`、`requests.create`、`api_keys.create`、`logs.view`。

### Scope

型: string。値: `files:read`、`files:write`、`files:delete`、`requests:read`、`requests:write`、`api_keys:read`、`api_keys:write`、`me:read`、`me:write`、`logs:read`、`logs:write`、`users:read`、`users:write`、`settings:read`、`settings:write`。

### Role

型: string。値: `admin`、`user`。

### Theme

型: string。値: `auto`、`light`、`dark`。

### Language

型: string。値: `ja`、`en`、`zh-Hans`、`zh-Hant`、`ko`、`vi`、`fil`、`ne`、`id`、`my`、`pt-BR`、`es`、`th`、`de`、`fr`。

### Timezone

IANA のタイムゾーンの名前。

型: string。1〜64 文字。

### OwnerKind

user か group: `owner_user` か `owner_group` が所有する。shared: 所有者がいない。request: リンクに従う受信ファイル。

型: string。値: `user`、`group`、`shared`、`request`。

### Order

型: string。値: `asc`、`desc`。

### ChipId

型: string。値: `has_expiry`、`has_password`、`has_download_limit`、`expires_within_7d`、`e2e`、`server_encrypted`、`has_hotlink`、`not_downloaded`、`images`。

### E2EStatus

ready: 現在の世代のラップを持つ。`awaiting_share`: E2E 鍵はあるが、ラップがまだ無い。`no_e2e_key`: ユーザーに E2E 鍵が無い。`no_group_key`: グループに現在の世代の鍵が無い。

型: string。値: `ready`、`awaiting_share`、`no_e2e_key`、`no_group_key`。

### ErrorCode

エラーコード。

型: string。値: `bad_request`、`validation_failed`、`invalid_cursor`、`digest_mismatch`、`policy_violation`、`too_many_chunks`、`verification_failed`、`unauthenticated`、`login_failed`、`totp_failed`、`password_required`、`password_incorrect`、`forbidden`、`insufficient_scope`、`csrf_failed`、`cross_origin_rejected`、`reauth_required`、`reauth_failed`、`password_change_required`、`totp_enrollment_required`、`session_required`、`upload_revoked`、`not_found`、`upload_not_found`、`method_not_allowed`、`state_conflict`、`last_admin`、`email_taken`、`group_name_taken`、`upload_incomplete`、`request_full`、`upload_expired`、`precondition_failed`、`payload_too_large`、`quota_exceeded`、`unsupported_media_type`、`range_not_satisfiable`、`rate_limited`、`concurrency_limited`、`internal_error`、`server_busy`、`storage_unavailable`、`mail_unavailable`、`insufficient_storage`。

### ErrorReason

`params.reason`。forbidden では `e2e_key_unavailable`、`feature_disabled`、`cannot_delete_self`、`not_group_member`、`self_service_required`、`totp_required`。`state_conflict` では `chunk_in_progress` から `totp_not_enabled` まで。unauthenticated（API キーだけ）では invalid、revoked、expired。`not_found` では `no_route`（そのパスの操作が無い。サーバーがクライアントより古い）。

型: string。値: `e2e_key_unavailable`、`feature_disabled`、`cannot_delete_self`、`not_group_member`、`self_service_required`、`totp_required`、`chunk_in_progress`、`chunk_conflict`、`upload_finalizing`、`upload_target_changed`、`e2e_key_required`、`e2e_key_changed`、`e2e_key_version_mismatch`、`last_key_holder`、`request_key_changed`、`group_key_changed`、`owner_cannot_be_member`、`e2e_requires_https`、`e2e_loss_not_accepted`、`parent_deleted`、`owner_deleted`、`verification_expired`、`hotlink_not_allowed`、`user_not_deleted`、`totp_enabled`、`totp_not_enabled`、`invalid`、`revoked`、`expired`、`no_route`。

### ValidationRule

型: string。値: `required`、`too_short`、`too_long`、`out_of_range`、`invalid_format`、`not_nullable`、`not_allowed`。

### ValidationError

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `field` | string | 必須 | フィールド名、クエリ名、またはヘッダー名（`If-Match`）。 |
| `rule` | [ValidationRule](#validationrule) | 必須 |  |
| `limit` | integer |  | 満たさなかった限度。規則に限度があるときだけ。 |

### PolicyName

型: string。値: `e2e_required`、`e2e_unavailable`、`server_encryption_required`、`server_encryption_unavailable`、`password_required`、`unlimited_not_allowed`。

### ErrorParams

メッセージに使う値。どの応答にも params があり、値の無いコードでは {}。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `reason` | [ErrorReason](#errorreason) |  |  |
| `errors` | [ValidationError](#validationerror) の配列 |  | `validation_failed`: 誤りのあるフィールド。 |
| `policy` | [PolicyName](#policyname) |  |  |
| `scope` | [Scope](#scope) |  | `insufficient_scope`: 足りないスコープ。 |
| `limit` | integer |  | `payload_too_large`、`quota_exceeded`、`concurrency_limited`: 上限。 |
| `used` | integer |  | `quota_exceeded`: 使用中のバイト数。 |
| `retry_after` | integer |  | `rate_limited`: 制限が終わるまでの秒数（切り上げ）。 |
| `kind` | string |  | `events`、`archive`、`uploads`、`downloads`。`concurrency_limited`: 上限の種類。 |
| `missing_chunks` | integer |  | `upload_incomplete`: 足りないチャンクの数。 |
| `remaining_attempts` | integer |  | `verification_failed`: コードを入力できる残りの回数。 |
| `cause` | string |  | `state_conflict`（reason `hotlink_not_allowed`）: ホットリンクを作れない理由。 |
| `files` | integer |  | `e2e_loss_not_accepted`、`last_key_holder`: 復号できなくなるファイル。 |
| `received_files` | integer |  | `e2e_loss_not_accepted`、`last_key_holder`: 復号できなくなる受信ファイル。 |
| `file_ids` | integer の配列 |  | `POST /files/archive` の `not_found`: 存在しないか見えないファイル。 |

### Error

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `error` | object | 必須 |  |
| `error.code` | [ErrorCode](#errorcode) | 必須 |  |
| `error.message` | string | 必須 | ログと CLI のための英語のメッセージ。画面では code と `params.reason` から文を作る。 |
| `error.params` | [ErrorParams](#errorparams) | 必須 |  |

### Warning

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `code` | string | 必須 | `filter_param_ignored`。 |
| `params` | object | 必須 |  |
| `params.names` | string の配列 |  |  |

### Reauth

重要な操作のための再認証。API キーは重要な操作のたびに送る。セッションは代わりに `POST /auth/reauth` を使い、これを送らない。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password` | string | 必須 | 1〜1,024 文字。 |
| `totp_code` | string |  | 2 段階認証が有効なときに必須。 |

### UserRef

ユーザー。email は、管理者と本人にだけ返す。deleted と anonymized は、true のときだけ現れる。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) か null |  | 管理者と本人にだけ返す。匿名化した後は null。 |
| `display_name` | string | 必須 |  |
| `deleted` | `true` |  |  |
| `anonymized` | `true` |  |  |

### GroupRef

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 |  |
| `deleted` | `true` |  |  |

### UserLookup

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) | 必須 |  |
| `display_name` | string | 必須 |  |

### GroupLookup

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 |  |

### QuotaBreakdown

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `own_files` | integer | 必須 | バイト数。 |
| `group_uploads` | integer | 必須 | バイト数。 |
| `shared_uploads` | integer | 必須 | バイト数。 |
| `open_uploads` | integer | 必須 | バイト数。 |

### Quota

要求のたびに計算し、キャッシュしない。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `limit_bytes` | integer か null | 必須 | 実際に適用される上限。null は無制限。 |
| `used_bytes` | integer | 必須 | バイト数。 |
| `breakdown` | [QuotaBreakdown](#quotabreakdown) | 必須 |  |

### UploadLastValues

最後のアップロードの値。アップロードの画面だけが初期値に使う。最初のアップロードまではキーが無い。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `expiry` | integer（60 以上） か string（`none`、`custom`） |  | 秒数、none（期限なし）、custom（日付を選んだ。日付は残さない）のどれか。 |
| `downloads` | integer か `"unlimited"` |  |  |
| `password_enabled` | boolean |  |  |
| `shared` | boolean |  |  |
| `owner_group_id` | integer か null |  |  |
| `server_encryption` | boolean |  |  |
| `e2e` | boolean |  |  |

### ListPreferences

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `chips` | [ChipId](#chipid) の配列 |  | 6 件まで。無ければ既定の 4 つ。 |
| `shortcuts_enabled` | boolean |  | 無ければ true。 |

### MeGroup

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 |  |

### Me

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) | 必須 |  |
| `display_name` | string | 必須 |  |
| `role` | [Role](#role) | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 | ユーザーに直接付けた権限。管理者では空。 |
| `group_permissions` | object の配列 | 必須 | ユーザーの各グループから得る権限。管理者では空。 |
| `group_permissions[].group_id` | integer | 必須 |  |
| `group_permissions[].permissions` | [Permission](#permission) の配列 | 必須 |  |
| `effective_permissions` | [Permission](#permission) の配列 | 必須 | 直接の権限と、すべてのグループの権限を合わせたもの。管理者では 7 つすべて。 |
| `groups` | [MeGroup](#megroup) の配列 | 必須 |  |
| `has_request_access` | boolean | 必須 | リンクを（直接かグループを通じて）所有しているか、リンクのメンバーか、リンクの無い受信ファイルを所有している。 |
| `language` | [Language](#language) | 必須 |  |
| `timezone` | [Timezone](#timezone) | 必須 |  |
| `theme` | [Theme](#theme) | 必須 |  |
| `totp_enabled` | boolean | 必須 |  |
| `totp_required` | boolean | 必須 | `security.totp_policy` により、このユーザーは 2 段階認証が必須。 |
| `recovery_codes_remaining` | integer | 必須 | 未使用の回復コードの数。2 段階認証が無ければ 0。 |
| `must_change_password` | boolean | 必須 |  |
| `upload_last_values` | [UploadLastValues](#uploadlastvalues) | 必須 |  |
| `list_preferences` | [ListPreferences](#listpreferences) | 必須 |  |
| `pending_email` | [Email](#email) か null | 必須 |  |
| `pending_email_expires_at` | [UTCTime](#utctime) か null | 必須 |  |
| `quota` | [Quota](#quota) | 必須 |  |
| `csrf_token` | string |  | セッションだけ。`X-CSRF-Token` ヘッダーの値。 |

### MeUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `display_name` | string |  | 1〜100 文字。 |
| `language` | [Language](#language) |  |  |
| `timezone` | [Timezone](#timezone) |  |  |
| `theme` | [Theme](#theme) |  |  |
| `list_preferences` | [ListPreferences](#listpreferences) |  | 値全体を置き換える。省いたキーは既定に戻る。`If-Match` が必須。 |

### LoginState

型: string。値: `active`、`mfa_pending`、`totp_enrollment_required`、`password_change_required`。

### LoginResult

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `state` | [LoginState](#loginstate) | 必須 |  |
| `csrf_token` | string | 必須 | このセッションの `X-CSRF-Token` ヘッダーの値。 |

### Session

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `last_seen_at` | [UTCTime](#utctime) | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 | 無操作の期限と絶対の期限のうち、早いほう。 |
| `ip` | string か null | 必須 |  |
| `user_agent` | string か null | 必須 |  |
| `current` | boolean | 必須 | 要求に使ったセッションだけ true。 |

### SavedFilter

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | 1〜100 文字。 |
| `query` | string | 必須 | 4,096 文字まで。`GET /files` の正規化したクエリ文字列。 |
| `vocab_version` | integer | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |
| `etag` | string | 必須 | `If-Match` に使う値。 |

### SavedFilterCreate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string | 必須 | 1〜100 文字。 |
| `query` | string | 必須 | 4,096 文字まで。 |

### SavedFilterUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string |  | 1〜100 文字。 |
| `query` | string |  | 4,096 文字まで。 |

### UserE2EKey

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `user_key_id` | integer | 必須 |  |
| `version` | integer | 必須 |  |
| `passphrase_kdf` | string | 必須 | 2〜1,024 文字。クライアントが書いた、パスフレーズの鍵導出のパラメーター。 |
| `umk_by_passphrase` | [Base64URL](#base64url) | 必須 |  |
| `umk_by_recovery` | [Base64URL](#base64url) | 必須 |  |
| `ecdh_private_wrapped` | [Base64URL](#base64url) | 必須 |  |
| `ecdh_public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `fingerprint` | string | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |

### UserE2EKeyCreate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `passphrase_kdf` | string | 必須 | 2〜1,024 文字。 |
| `umk_by_passphrase` | [Base64URL](#base64url) | 必須 |  |
| `umk_by_recovery` | [Base64URL](#base64url) | 必須 |  |
| `ecdh_private_wrapped` | [Base64URL](#base64url) | 必須 |  |
| `ecdh_public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |

### UserE2EKeyUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `version` | integer | 必須 | クライアントが読んだ鍵の版。違う版なら 409 `state_conflict`（reason `e2e_key_version_mismatch`）。 |
| `passphrase_kdf` | string |  | 2〜1,024 文字。 |
| `umk_by_passphrase` | [Base64URL](#base64url) |  | 新しいパスフレーズ。`passphrase_kdf` と `umk_by_passphrase` を一緒に送る。 |
| `umk_by_recovery` | [Base64URL](#base64url) |  | 新しい回復キー。重要な操作なので、API キーは reauth も送る。 |
| `reauth` | [Reauth](#reauth) |  |  |

### GroupE2EKey

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `group_key_id` | integer | 必須 |  |
| `public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `fingerprint` | string | 必須 | 公開鍵の SHA-256 の先頭 20 桁の 16 進を、4 桁ずつ空白で区切ったもの。 |

### UserKeyShare

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `user_id` | integer | 必須 |  |
| `user_key_id` | integer | 必須 |  |
| `wrapped_private_key` | string | 必須 | 126 バイト。パディングの無い base64url。 |

### GroupKeyShare

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `group_id` | integer | 必須 |  |
| `group_key_id` | integer | 必須 |  |
| `wrapped_private_key` | string | 必須 | 126 バイト。パディングの無い base64url。 |

### KeyShare

秘密鍵を、1 人のユーザー（現在の E2E 鍵）か 1 つのグループ（グループの鍵の現在の世代）のためにラップしたもの。

型: [UserKeyShare](#userkeyshare) か [GroupKeyShare](#groupkeyshare)。

### RequestE2EKeyInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `shares` | [KeyShare](#keyshare) の配列 | 必須 | 1 件以上。今の受け取る人のためのラップ。自分が受け取る人なら、自分が開けるものを含める。 |

### GroupKeyGeneration

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `group_key_id` | integer | 必須 |  |
| `public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `fingerprint` | string | 必須 |  |
| `prev_group_key_id` | integer か null | 必須 |  |
| `prev_private_wrapped` | string か null | 必須 | 126 バイト。パディングの無い base64url。 |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `retired_at` | [UTCTime](#utctime) か null | 必須 |  |

### GroupKeyMemberStatus

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `display_name` | string | 必須 |  |
| `user_key_id` | integer か null | 必須 |  |
| `ecdh_public_key` | string か null | 必須 | 65 バイト。パディングの無い base64url。 |
| `e2e_status` | [E2EStatus](#e2estatus) | 必須 |  |

### GroupKeyring

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `group_id` | integer | 必須 |  |
| `generations` | [GroupKeyGeneration](#groupkeygeneration) の配列 | 必須 | 新しい順。`retired_at` の無い最初のものが現在の世代。 |
| `my_share` | object か null | 必須 |  |
| `my_share.group_key_id` | integer | 必須 |  |
| `my_share.user_key_id` | integer | 必須 |  |
| `my_share.wrapped_private_key` | string | 必須 | 126 バイト。パディングの無い base64url。 |
| `members` | [GroupKeyMemberStatus](#groupkeymemberstatus) の配列 | 必須 |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) か null | 必須 |  |

### GroupKeyCreate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `prev_group_key_id` | integer |  | 現在の世代。最初の世代のときと、現在の世代を持つ所属者がいないときは省く。 |
| `prev_private_wrapped` | string |  | `prev_group_key_id` の秘密鍵を、新しい公開鍵でラップしたもの。 |
| `shares` | [UserKeyShare](#userkeyshare) の配列 | 必須 | 1 件以上。E2E 鍵のある所属者のためのラップ。自分のものを含む。 |

### GroupKeySharesInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `group_key_id` | integer | 必須 |  |
| `shares` | [UserKeyShare](#userkeyshare) の配列 | 必須 | 1 件以上。 |

### PendingRequestShares

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `file_request_id` | integer | 必須 |  |
| `title` | string | 必須 |  |
| `request_key_id` | integer | 必須 |  |
| `users` | object の配列 | 必須 |  |
| `users[].user_id` | integer | 必須 |  |
| `users[].user_key_id` | integer | 必須 |  |
| `users[].ecdh_public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `groups` | object の配列 | 必須 |  |
| `groups[].group_id` | integer | 必須 |  |
| `groups[].group_key_id` | integer | 必須 |  |
| `groups[].public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |

### PendingGroupShares

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `group_id` | integer | 必須 |  |
| `name` | string | 必須 |  |
| `group_key_id` | integer | 必須 |  |
| `users` | object の配列 | 必須 |  |
| `users[].user_id` | integer | 必須 |  |
| `users[].user_key_id` | integer | 必須 |  |
| `users[].ecdh_public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |

### PendingShares

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `requests` | [PendingRequestShares](#pendingrequestshares) の配列 | 必須 | `requests:read` が無ければ空。 |
| `groups` | [PendingGroupShares](#pendinggroupshares) の配列 | 必須 |  |
| `groups_without_key` | [GroupRef](#groupref) の配列 | 必須 | 自分のグループのうち、現在の世代の鍵が無いもの。 |
| `groups_without_holders` | [GroupRef](#groupref) の配列 | 必須 | 現在の世代の鍵を持つ所属者がいないグループ。 |
| `next_cursor` | string か null | 必須 |  |

### E2EEnvelope

ファイルの鍵の、所有者のためのエンベロープ。`wrapped_key` と、`user_key_id`（61 バイト）、`group_key_id`、`request_key_id`（どちらも 126 バイト）のどれか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `wrapped_key` | [Base64URL](#base64url) | 必須 |  |
| `user_key_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `request_key_id` | integer |  |  |

### E2EIndexEntry

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `sort_value` | string か integer か null | 必須 | 要求の並べ替えの項目の値。 |
| `e2e_header` | string | 必須 | 64 バイト。パディングの無い base64url。 |
| `e2e_meta` | string | 必須 | 1069 バイト。パディングの無い base64url。 |
| `envelope` | [E2EEnvelope](#e2eenvelope) か null | 必須 |  |

### E2EIndex

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [E2EIndexEntry](#e2eindexentry) の配列 | 必須 | 5,000 件まで。 |
| `truncated` | boolean | 必須 | 当てはまるファイルが 5,000 件を超え、新しい順の 5,000 件だけを返した。 |

### DetachedRequestKey

切り離したリンクの鍵を、自分（`user_id`）か自分のグループ（`group_id` と `group_key_id`）のためにラップしたもの。リンクの鍵の公開鍵が付く。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `request_key_id` | integer | 必須 |  |
| `public_key` | string | 必須 | リンクの鍵の公開鍵。65 バイト。パディングの無い base64url。 |
| `user_id` | integer |  |  |
| `group_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `wrapped_private_key` | string | 必須 | 126 バイト。パディングの無い base64url。 |

### RequestKeyWrap

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `request_key_id` | integer | 必須 |  |
| `public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `retired_at` | [UTCTime](#utctime) か null | 必須 |  |
| `user_id` | integer |  |  |
| `user_key_id` | integer |  |  |
| `group_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `wrapped_private_key` | string | 必須 | 126 バイト。パディングの無い base64url。 |

### KeyRecipient

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `kind` | string | 必須 | `user`、`group`。 |
| `user` | [UserRef](#userref) |  |  |
| `group` | [GroupRef](#groupref) |  |  |
| `source` | string | 必須 | `owner`、`owner_group`、`member`、`member_group`、`admin`。リンクの鍵を受け取る理由。 |
| `e2e_status` | [E2EStatus](#e2estatus) | 必須 |  |

### FileType

型: string。値: `image`、`video`、`audio`、`document`、`archive`、`other`。

### File

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | E2E ファイルでは空で、名前は `e2e_meta` にある。 |
| `size` | integer | 必須 | バイト数。 |
| `content_type` | string | 必須 |  |
| `type_category` | [FileType](#filetype) | 必須 |  |
| `owner_kind` | [OwnerKind](#ownerkind) | 必須 |  |
| `owner_user` | [UserRef](#userref) か null | 必須 |  |
| `owner_group` | [GroupRef](#groupref) か null | 必須 |  |
| `uploaded_by_user` | [UserRef](#userref) か null | 必須 |  |
| `shared_by_user` | [UserRef](#userref) か null | 必須 |  |
| `received` | boolean | 必須 |  |
| `file_request_id` | integer か null | 必須 |  |
| `file_request_title` | string か null | 必須 |  |
| `comment` | string か null | 必須 | 受信ファイルだけ。E2E では空。コメントを読めない人には null。 |
| `e2e_comment` | [Base64URL](#base64url) か null | 必須 | E2E の受信ファイルだけ。コメントのエンベロープ（4,141 バイト）。 |
| `server_encryption` | boolean | 必須 |  |
| `e2e` | boolean | 必須 |  |
| `e2e_header` | string か null | 必須 | 64 バイト。パディングの無い base64url。 |
| `e2e_meta` | string か null | 必須 | 1069 バイト。パディングの無い base64url。 |
| `e2e_envelope` | [E2EEnvelope](#e2eenvelope) か null | 必須 |  |
| `e2e_envelope_kind` | string か null | 必須 | `user`、`group`、`request`。E2E ファイルの所有者のためのエンベロープを包む鍵の種類。ユーザーの鍵、所有するグループの鍵の世代、リンクの鍵のどれか。自分が使えないために `e2e_envelope` が null のときも返す。所有者のためのエンベロープが無いファイル（リンクを一度だけ表示したもの）と、E2E でないファイルでは null。 |
| `has_password` | boolean | 必須 |  |
| `expires_at` | [UTCTime](#utctime) か null | 必須 |  |
| `downloads_remaining` | integer か null | 必須 |  |
| `download_count` | integer | 必須 |  |
| `share_url` | string か null | 必須 | ダウンロードページ /s/{token}。受信ファイルでは null。E2E ファイルの #k= はクライアントが付ける。 |
| `direct_url` | string か null | 必須 | 直接のダウンロード /dl/{token}。受信ファイルと E2E ファイルでは null。 |
| `hotlink_url` | string か null | 必須 |  |
| `purge_at` | [UTCTime](#utctime) か null | 必須 | 期限か回数の上限を変えないかぎり、ファイルが消える時刻。期限で消えるときは、期限とアップロードの遅いほうの 6 時間後。回数で消えるときは、上限を使い切ったダウンロードの 6 時間後。両方なら遅いほう。期限が無く、ダウンロードの回数が残っていれば null。 |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |

### FilePage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [File](#file) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  | `with_total=true` のときだけ。 |
| `warnings` | [Warning](#warning) の配列 |  |  |

### FileUpdate

省くと変わらない。null にすると、`expires_at`（期限なし）、`downloads_remaining`（無制限）、password を消す。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string |  | 1〜255 文字。 |
| `e2e_meta` | string |  | E2E ファイルだけ。新しい名前を入れたメタデータのエンベロープ（1,069 バイト）。 |
| `expires_at` | [UTCTime](#utctime) か null |  |  |
| `expires_in` | integer |  | 60 以上。 |
| `downloads_remaining` | integer か null |  |  |
| `password` | string か null |  | 1〜1,024 文字。 |

### FileDuplicate

指定したフィールドは複製元の値に優先する。複製元に期限か回数が残っていないとき（受信ファイル、期限切れ、使い切り）は、期限と回数が必須。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `name` | string |  | 1〜255 文字。 |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | 60 以上。完了してからの秒数。 |
| `no_expiry` | `true` |  |  |
| `downloads_remaining` | integer |  |  |
| `unlimited_downloads` | `true` |  |  |
| `password` | string |  | 1〜1,024 文字。 |
| `e2e` | object |  | E2E ファイル: 複製の所有者のためのエンベロープ（グループの所有なら 126 バイトの `group_key_id`、それ以外は 61 バイトの `user_key_id`）。 |
| `e2e.wrapped_key` | [Base64URL](#base64url) | 必須 |  |
| `e2e.user_key_id` | integer |  |  |
| `e2e.group_key_id` | integer |  |  |

### FileReplace

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `source_file_id` | integer | 必須 |  |
| `name` | string |  | 1〜255 文字。 |

### FileTransfer

`owner_user_id`、`owner_email`、`owner_group_id` のどれか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `owner_user_id` | integer |  |  |
| `owner_email` | [Email](#email) |  |  |
| `owner_group_id` | integer |  |  |
| `e2e_rewrap` | [E2EEnvelope](#e2eenvelope) |  |  |
| `accept_e2e_loss` | boolean |  |  |

### BulkAction

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `action` | string | 必須 | `delete`、`restore`、`move_to_shared`。 |
| `file_ids` | integer の配列 | 必須 | 1〜1,000 件。 |

### BulkResult

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `results` | object の配列 | 必須 |  |
| `results[].id` | integer | 必須 |  |
| `results[].ok` | boolean | 必須 |  |
| `results[].error` | [Error](#error) |  |  |

### ArchiveRequest

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `file_ids` | integer の配列 | 必須 | 1〜1,000 件。 |

### RequestArchiveRequest

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `file_ids` | integer の配列 |  | 1〜1,000 件。 |

### ArchiveTicket

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `ticket` | string | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |
| `files` | integer | 必須 |  |
| `size` | integer | 必須 | バイト数。 |

### Hotlink

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `hotlink_url` | string | 必須 |  |

### RegenerateLinks

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `share` | boolean |  | 既定は true。 |
| `hotlink` | boolean |  | 既定は false。 |

### UploadOptions

`POST /files` の `X-SH-Upload-Options`。`expires_at`、`expires_in`、`no_expiry` のどれか 1 つと、`downloads_remaining`、`unlimited_downloads` のどちらか 1 つが必須。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string | 必須 | 1〜255 文字。 |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | 60 以上。完了してからの秒数。 |
| `no_expiry` | `true` |  |  |
| `downloads_remaining` | integer |  |  |
| `unlimited_downloads` | `true` |  |  |
| `password` | string |  | 1〜1,024 文字。 |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `server_encryption` | boolean |  |  |

### UploadE2E

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `header` | string | 必須 | 64 バイト。パディングの無い base64url。 |
| `meta` | string | 必須 | 1069 バイト。パディングの無い base64url。 |
| `wrapped_key` | [Base64URL](#base64url) |  | 61 バイトか 126 バイト。 |
| `user_key_id` | integer |  |  |
| `group_key_id` | integer |  |  |
| `request_key_id` | integer |  |  |
| `comment` | string |  | 受け取り用リンクへのアップロードだけ（そこでは必須）。コメントのエンベロープ。4,141 バイト。 |

### UploadCreate

`expires_at`、`expires_in`、`no_expiry` のどれか 1 つと、`downloads_remaining`、`unlimited_downloads` のどちらか 1 つが必須。`replace_file_id` を使うときは、どれも指定しない。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string | 必須 | 255 文字まで。E2E では空。 |
| `size` | integer | 必須 | バイト数。 |
| `content_type` | string |  | 3〜255 文字。 |
| `e2e` | [UploadE2E](#uploade2e) |  |  |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | 60 以上。完了してからの秒数。 |
| `no_expiry` | `true` |  |  |
| `downloads_remaining` | integer |  |  |
| `unlimited_downloads` | `true` |  |  |
| `password` | string |  | 1〜1,024 文字。 |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `replace_file_id` | integer |  |  |
| `server_encryption` | boolean |  |  |

### PublicUploadCreate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string | 必須 | 255 文字まで。E2E では空。 |
| `size` | integer | 必須 | バイト数。 |
| `content_type` | string |  | 3〜255 文字。 |
| `e2e` | [UploadE2E](#uploade2e) |  |  |
| `comment` | string |  | 1,000 文字まで。E2E でないリンクだけ。 |

### UploadCreated

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | string | 必須 | アップロードの公開 ID。 |
| `upload_token` | string |  | 受け取り用リンクへのアップロードだけ。`X-SH-Upload-Token` の値。 |
| `chunk_size` | integer | 必須 | チャンクごとの平文のバイト数。 |
| `chunk_body_size` | integer | 必須 | 最後を除くチャンクの本文のバイト数。 |
| `chunk_count` | integer | 必須 |  |
| `upload_expires_at` | [UTCTime](#utctime) | 必須 |  |

### UploadStatus

型: string。値: `open`、`completing`、`completed`、`aborted`、`expired`、`failed`。

### UploadSession

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | string | 必須 |  |
| `status` | [UploadStatus](#uploadstatus) | 必須 |  |
| `error_code` | [ErrorCode](#errorcode) か null | 必須 |  |
| `name` | string | 必須 |  |
| `size` | integer | 必須 | バイト数。 |
| `chunk_count` | integer | 必須 |  |
| `received_chunks` | integer の配列 | 必須 |  |
| `file_id` | integer か null | 必須 | 完了した後のファイル。 |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `upload_expires_at` | [UTCTime](#utctime) | 必須 |  |

### FileRequestStatus

型: string。値: `accepting`、`stopped`、`expired`。

### FileRequest

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `title` | string | 必須 |  |
| `note` | string | 必須 |  |
| `url` | string | 必須 | アップロードページ /r/{token}。 |
| `owner_kind` | string | 必須 | `user`、`group`、`shared`。 |
| `owner_user` | [UserRef](#userref) か null | 必須 |  |
| `owner_group` | [GroupRef](#groupref) か null | 必須 |  |
| `created_by_user` | [UserRef](#userref) か null | 必須 |  |
| `shared_by_user` | [UserRef](#userref) か null | 必須 |  |
| `is_member` | boolean | 必須 | 自分が直接かグループを通じてメンバーである。 |
| `has_password` | boolean | 必須 |  |
| `server_encryption` | boolean | 必須 |  |
| `e2e` | boolean | 必須 |  |
| `e2e_key` | object か null | 必須 |  |
| `e2e_key.request_key_id` | integer | 必須 |  |
| `e2e_key.public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `e2e_key.fingerprint` | string | 必須 |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) か null | 必須 |  |
| `expires_at` | [UTCTime](#utctime) か null | 必須 |  |
| `max_files` | integer か null | 必須 |  |
| `max_file_bytes` | integer か null | 必須 |  |
| `received_count` | integer | 必須 |  |
| `status` | [FileRequestStatus](#filerequeststatus) | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |

### FileRequestPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [FileRequest](#filerequest) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### FileRequestCreate

`expires_at`、`expires_in`、`no_expiry` は 1 つまで（無ければ `requests.default_expiry_days`）。メンバーは、ユーザーとグループを合わせて 50 まで。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `title` | string | 必須 | 1〜200 文字。 |
| `note` | string |  | 2,000 文字まで。 |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | 60 以上。 |
| `no_expiry` | `true` |  |  |
| `max_files` | integer |  |  |
| `unlimited_files` | `true` |  |  |
| `max_file_bytes` | integer |  |  |
| `unlimited_file_bytes` | `true` |  |  |
| `server_encryption` | boolean |  |  |
| `e2e` | boolean |  |  |
| `e2e_key` | [RequestE2EKeyInput](#requeste2ekeyinput) |  |  |
| `password` | string |  | 1〜1,024 文字。 |
| `shared` | boolean |  |  |
| `owner_group_id` | integer |  |  |
| `member_user_ids` | integer の配列 |  |  |
| `member_emails` | [Email](#email) の配列 |  |  |
| `member_group_ids` | integer の配列 |  |  |

### FileRequestUpdate

省くと変わらない。null にすると、`expires_at`（期限なし）、`max_files` と `max_file_bytes`（無制限。管理者だけ）、password を消す。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `title` | string |  | 1〜200 文字。 |
| `note` | string |  | 2,000 文字まで。 |
| `expires_at` | [UTCTime](#utctime) か null |  |  |
| `expires_in` | integer |  | 60 以上。 |
| `max_files` | integer か null |  |  |
| `max_file_bytes` | integer か null |  |  |
| `server_encryption` | boolean |  |  |
| `e2e` | boolean |  |  |
| `e2e_key` | [RequestE2EKeyInput](#requeste2ekeyinput) |  |  |
| `password` | string か null |  | 1〜1,024 文字。 |

### FileRequestTransfer

`owner_user_id`、`owner_email`、`owner_group_id` のどれか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `owner_user_id` | integer |  |  |
| `owner_email` | [Email](#email) |  |  |
| `owner_group_id` | integer |  |  |
| `accept_e2e_loss` | boolean |  |  |

### MoveToShared

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `accept_e2e_loss` | boolean |  |  |

### MemberUser

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) |  | 管理者にだけ返す。 |
| `display_name` | string | 必須 |  |
| `deleted` | `true` |  |  |

### MemberGroup

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 |  |
| `member_count` | integer | 必須 |  |
| `deleted` | `true` |  |  |

### FileRequestMembers

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `users` | [MemberUser](#memberuser) の配列 | 必須 |  |
| `groups` | [MemberGroup](#membergroup) の配列 | 必須 |  |

### UserSelector

`user_id` と email のどちらか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `user_id` | integer |  |  |
| `email` | [Email](#email) |  |  |

### KeySharesInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `request_key_id` | integer | 必須 |  |
| `shares` | [KeyShare](#keyshare) の配列 | 必須 | 1 件以上。 |

### RequestKeyRotate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `e2e_key` | [RequestE2EKeyInput](#requeste2ekeyinput) | 必須 |  |

### AdminUser

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) か null | 必須 |  |
| `display_name` | string | 必須 |  |
| `role` | [Role](#role) | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `groups` | [GroupRef](#groupref) の配列 | 必須 |  |
| `totp_enabled` | boolean | 必須 |  |
| `must_change_password` | boolean | 必須 |  |
| `quota_bytes` | integer か null | 必須 | 保存した値。null は設定に従い、0 は無制限。 |
| `file_count` | integer | 必須 |  |
| `last_login_at` | [UTCTime](#utctime) か null | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |
| `anonymized` | boolean | 必須 |  |

### AdminUserDetail

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) か null | 必須 |  |
| `display_name` | string | 必須 |  |
| `role` | [Role](#role) | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `groups` | [GroupRef](#groupref) の配列 | 必須 |  |
| `totp_enabled` | boolean | 必須 |  |
| `must_change_password` | boolean | 必須 |  |
| `quota_bytes` | integer か null | 必須 | 保存した値。null は設定に従い、0 は無制限。 |
| `file_count` | integer | 必須 |  |
| `last_login_at` | [UTCTime](#utctime) か null | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |
| `anonymized` | boolean | 必須 |  |
| `language` | [Language](#language) | 必須 |  |
| `timezone` | [Timezone](#timezone) | 必須 |  |
| `group_permissions` | object の配列 | 必須 |  |
| `group_permissions[].group_id` | integer | 必須 |  |
| `group_permissions[].permissions` | [Permission](#permission) の配列 | 必須 |  |
| `effective_permissions` | [Permission](#permission) の配列 | 必須 |  |
| `quota` | [Quota](#quota) | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |

### AdminUserPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [AdminUser](#adminuser) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### UserCreate

password と `generate_password` のどちらか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `email` | [Email](#email) | 必須 |  |
| `display_name` | string |  | 1〜100 文字。 |
| `role` | [Role](#role) |  |  |
| `language` | [Language](#language) |  |  |
| `timezone` | [Timezone](#timezone) |  |  |
| `password` | string |  | 1〜1,024 文字。 |
| `generate_password` | `true` |  |  |
| `must_change_password` | boolean |  | 既定は true。 |
| `quota_bytes` | integer |  | 0 は無制限。省くと設定に従う。 |
| `permissions` | [Permission](#permission) の配列 |  | 省くと `users.default_permissions`。役割が admin なら指定できない。 |
| `reauth` | [Reauth](#reauth) |  |  |

### UserCreated

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) か null | 必須 |  |
| `display_name` | string | 必須 |  |
| `role` | [Role](#role) | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `groups` | [GroupRef](#groupref) の配列 | 必須 |  |
| `totp_enabled` | boolean | 必須 |  |
| `must_change_password` | boolean | 必須 |  |
| `quota_bytes` | integer か null | 必須 | 保存した値。null は設定に従い、0 は無制限。 |
| `file_count` | integer | 必須 |  |
| `last_login_at` | [UTCTime](#utctime) か null | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |
| `anonymized` | boolean | 必須 |  |
| `language` | [Language](#language) | 必須 |  |
| `timezone` | [Timezone](#timezone) | 必須 |  |
| `group_permissions` | object の配列 | 必須 |  |
| `group_permissions[].group_id` | integer | 必須 |  |
| `group_permissions[].permissions` | [Permission](#permission) の配列 | 必須 |  |
| `effective_permissions` | [Permission](#permission) の配列 | 必須 |  |
| `quota` | [Quota](#quota) | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |
| `password` | string |  | `generate_password` のときだけ。 |

### UserUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `email` | [Email](#email) |  |  |
| `display_name` | string |  | 1〜100 文字。 |
| `role` | [Role](#role) |  |  |
| `language` | [Language](#language) |  |  |
| `timezone` | [Timezone](#timezone) |  |  |
| `quota_bytes` | integer か null |  | null は設定に従い、0 は無制限。 |
| `accept_e2e_loss` | boolean |  | 役割を admin から user に変えるときだけ。 |
| `reauth` | [Reauth](#reauth) |  |  |

### PermissionsInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `reauth` | [Reauth](#reauth) |  |  |

### Permissions

正規化する。管理の権限は、同じ範囲の閲覧の権限を含む。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |

### PasswordReissue

password と `generate_password` のどちらか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password` | string |  | 1〜1,024 文字。 |
| `generate_password` | `true` |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### GeneratedPassword

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password` | string |  |  |

### Group

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | 1〜64 文字。 |
| `description` | string | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `member_count` | integer | 必須 |  |
| `file_count` | integer | 必須 |  |
| `request_count` | integer | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |

### GroupDetail

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | 1〜64 文字。 |
| `description` | string | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `member_count` | integer | 必須 |  |
| `file_count` | integer | 必須 |  |
| `request_count` | integer | 必須 |  |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |
| `total_size` | integer | 必須 | バイト数。 |
| `e2e_key` | [GroupE2EKey](#groupe2ekey) か null | 必須 |  |
| `e2e_key_holders` | integer | 必須 |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) か null | 必須 |  |
| `updated_at` | [UTCTime](#utctime) | 必須 |  |

### GroupPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [Group](#group) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### GroupCreate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string | 必須 | 1〜64 文字。 |
| `description` | string |  | 500 文字まで。 |
| `permissions` | [Permission](#permission) の配列 |  |  |
| `member_user_ids` | integer の配列 |  | 1,000 件まで。有効なユーザー。`member_emails` と重なるユーザーは 1 人と数える。 |
| `member_emails` | [Email](#email) の配列 |  | 1,000 件まで。 |
| `reauth` | [Reauth](#reauth) |  |  |

### GroupUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string |  | 1〜64 文字。 |
| `description` | string |  | 500 文字まで。 |

### GroupMember

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `email` | [Email](#email) か null | 必須 |  |
| `display_name` | string | 必須 |  |
| `deleted` | `true` |  |  |
| `added_at` | [UTCTime](#utctime) | 必須 |  |
| `e2e_status` | [E2EStatus](#e2estatus) | 必須 |  |

### GroupMemberPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [GroupMember](#groupmember) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### GroupMemberAdd

`user_id` と email のどちらか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `user_id` | integer |  |  |
| `email` | [Email](#email) |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### MyGroup

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 |  |
| `description` | string | 必須 |  |
| `permissions` | [Permission](#permission) の配列 | 必須 |  |
| `members` | [MemberUser](#memberuser) の配列 | 必須 |  |
| `e2e_key` | [GroupE2EKey](#groupe2ekey) か null | 必須 |  |
| `e2e_key_holders` | integer | 必須 |  |
| `e2e_rekey_suggested_at` | [UTCTime](#utctime) か null | 必須 |  |

### ApiKeyStatus

型: string。値: `active`、`revoked`、`expired`。

### ApiKey

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | 1〜100 文字。 |
| `key_prefix` | string | 必須 | shk_ と最初の 8 文字。 |
| `scopes` | [Scope](#scope) の配列 | 必須 |  |
| `status` | [ApiKeyStatus](#apikeystatus) | 必須 |  |
| `user` | [UserRef](#userref) | 必須 |  |
| `created_via` | string | 必須 | `web`、`api`、`cli`。 |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |
| `last_used_at` | [UTCTime](#utctime) か null | 必須 |  |
| `revoked_at` | [UTCTime](#utctime) か null | 必須 |  |

### ApiKeyCreated

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | 1〜100 文字。 |
| `key_prefix` | string | 必須 | shk_ と最初の 8 文字。 |
| `scopes` | [Scope](#scope) の配列 | 必須 |  |
| `status` | [ApiKeyStatus](#apikeystatus) | 必須 |  |
| `user` | [UserRef](#userref) | 必須 |  |
| `created_via` | string | 必須 | `web`、`api`、`cli`。 |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |
| `last_used_at` | [UTCTime](#utctime) か null | 必須 |  |
| `revoked_at` | [UTCTime](#utctime) か null | 必須 |  |
| `key` | string | 必須 | キーの値のすべて。ここでだけ返す。 |

### ApiKeyPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [ApiKey](#apikey) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### ApiKeyCreate

`expires_at` と `expires_in` は 1 つまで。省くと `security.api_key_default_days`。`security.api_key_max_days` と、要求に使ったキーの期限は超えられない。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string | 必須 | 1〜100 文字。 |
| `scopes` | [Scope](#scope) の配列 | 必須 | 1 件以上。 |
| `expires_at` | [UTCTime](#utctime) |  |  |
| `expires_in` | integer |  | 86,400 以上。秒数。 |
| `reauth` | [Reauth](#reauth) |  |  |

### ApiKeyUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string |  | 1〜100 文字。 |
| `scopes` | [Scope](#scope) の配列 |  | 1 件以上。今のスコープの一部。 |
| `expires_at` | [UTCTime](#utctime) |  | 今の期限以前。 |

### SettingValue

設定の型に合う値。秘密の設定は {set: boolean} で返る。

型: string か integer か boolean か array か object か null。

### Settings

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `revision` | integer | 必須 |  |
| `values` | object | 必須 |  |

### SettingsPatch

設定のキーと新しい値。null で既定値に戻す。すべてのキーをまとめて確かめ、1 つのトランザクションで保存する。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `reauth` | [Reauth](#reauth) |  |  |

### SettingsImpacts

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `impacts` | object | 必須 |  |
| `impacts.received_files_to_delete` | integer | 必須 |  |
| `impacts.uploads_to_abort` | integer | 必須 |  |
| `impacts.requests_stopped` | integer | 必須 |  |
| `impacts.restart_required` | string の配列 | 必須 | 変えたキーのうち、再起動の後で有効になるもの。 |

### SettingDefinition

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `key` | string | 必須 |  |
| `category` | string | 必須 | `general`、`branding`、`uploads`、`hotlink`、`requests`、`encryption`、`logs`、`security`、`mail`、`storage`。 |
| `type` | string | 必須 | `bool`、`int`、`bytes`、`enum`、`string`、`url`、`ip`、`host`、`email`、`path`、`cidr_list`、`json`、`secret`。値の種類。bool: 真偽値。int、bytes: 整数（bytes はバイト数。変更では KiB、MiB、GiB、TiB を付けた文字列でもよい）。`cidr_list`: CIDR の配列。json: JSON の値。secret: 値は返らず、{set: boolean} になる。ほかは文字列。 |
| `default` | [SettingValue](#settingvalue) | 必須 |  |
| `minimum` | integer |  |  |
| `maximum` | integer |  |  |
| `step` | integer |  | bytes の値は step の倍数でなければならない。 |
| `min_length` | integer |  | 文字列の最小の文字数。secret ではバイト数。 |
| `max_length` | integer |  | 文字列の最大の文字数。secret ではバイト数。 |
| `enum` | string の配列 |  |  |
| `required` | boolean | 必須 |  |
| `required_when` | string |  | 設定が必須になる条件。例: `smtp.auth=true`。 |
| `restart_required` | boolean | 必須 |  |
| `secret` | boolean | 必須 |  |

### SettingsSchema

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [SettingDefinition](#settingdefinition) の配列 | 必須 |  |

### MailTest

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `to` | [Email](#email) |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### MailTestResult

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `ok` | boolean | 必須 |  |
| `failed_step` | string |  | `connect`、`tls`、`ehlo`、`auth`、`mail_from`、`rcpt_to`、`data`。 |
| `smtp_code` | integer |  |  |
| `message` | string |  |  |

### StorageLocation

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `endpoint` | string |  |  |
| `allow_http` | boolean |  |  |
| `bucket` | string |  |  |
| `prefix` | string |  |  |

### StorageOptions

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `region` | string |  |  |
| `path_style` | boolean |  |  |
| `access_key_id` | string |  |  |
| `ca_file` | string |  |  |
| `delivery` | string |  | `proxy`、`redirect`。 |
| `checksum` | string |  | `when_required`、`when_supported`。 |

### StorageBackend

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `kind` | string | 必須 | `local`、`s3`。 |
| `name` | string | 必須 |  |
| `is_upload_target` | boolean | 必須 |  |
| `location` | [StorageLocation](#storagelocation) | 必須 |  |
| `options` | [StorageOptions](#storageoptions) | 必須 |  |
| `secret_set` | boolean | 必須 |  |
| `blob_count` | integer | 必須 |  |
| `stored_bytes` | integer | 必須 | バイト数。 |

### StorageBackends

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [StorageBackend](#storagebackend) の配列 | 必須 |  |

### StorageTarget

`backend_id` か、新しい保存先のフィールドを付けた kind のどちらか。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `backend_id` | integer |  | アップロードの保存先にする既存の保存先。 |
| `kind` | string |  | `local`、`s3`。 |
| `name` | string |  | 1〜64 文字。 |
| `location` | [StorageLocation](#storagelocation) |  |  |
| `options` | [StorageOptions](#storageoptions) |  |  |
| `secret` | string |  | シークレットアクセスキー。応答では返らない。 |
| `reauth` | [Reauth](#reauth) |  |  |

### StorageUpdate

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `options` | [StorageOptions](#storageoptions) |  |  |
| `secret` | string か null |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### StorageTestResult

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `ok` | boolean | 必須 |  |
| `steps` | object の配列 | 必須 |  |
| `steps[].step` | string | 必須 |  |
| `steps[].ok` | boolean | 必須 |  |
| `steps[].message` | string |  |  |

### SystemInfo

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `version` | string | 必須 |  |
| `api_version` | `1` | 必須 |  |

### SystemConfig

画面が使うサイトの値。画面は `settings.changed` を受けると読み直す。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `site_name` | string | 必須 |  |
| `logo_url` | string か null | 必須 | ロゴの URL のパス（\<ベースパス>/branding/logo-\<版>.\<png\|webp>）。ロゴが無ければ null。 |
| `privacy_policy_url` | string か null | 必須 |  |
| `footer_links` | object の配列 | 必須 |  |
| `footer_links[].label` | string | 必須 |  |
| `footer_links[].url` | string | 必須 |  |
| `login_notice` | string | 必須 |  |
| `limits` | object | 必須 |  |
| `limits.max_file_bytes` | integer | 必須 |  |
| `limits.max_files_per_upload` | integer | 必須 | 一度のドロップか選択で加えられるファイルの数。 |
| `limits.max_expiry_days` | integer | 必須 | 0 は無制限。 |
| `limits.max_downloads` | integer | 必須 | 0 は無制限。 |
| `limits.allow_no_expiry` | boolean | 必須 |  |
| `limits.allow_unlimited_downloads` | boolean | 必須 |  |
| `limits.chunk_size` | integer | 必須 |  |
| `limits.parallel` | integer | 必須 | 1〜4。1 つのアップロードで同時に送るチャンクの数（`upload.parallel`）。 |
| `requests` | object | 必須 | 新しい受け取り用リンクの値。 |
| `requests.default_expiry_days` | integer | 必須 | 0〜3,650。期限を選ばないときに付く期限（`requests.default_expiry_days`）。0 は期限なし。 |
| `requests.allow_no_expiry` | boolean | 必須 | 期限の無いリンクを作れる（`requests.allow_no_expiry`）。 |
| `requests.max_files` | integer | 必須 | ファイルの数を選ばないときの値で、管理者以外が選べる上限でもある（`requests.max_files`）。 |
| `requests.max_file_bytes` | integer | 必須 | ファイルの大きさを選ばないときの値で、管理者以外が選べる上限でもある（`requests.max_file_bytes`）。 |
| `requests.require_password` | boolean | 必須 | どのリンクにもアクセスパスワードが必要（`requests.require_password`）。 |
| `encryption` | object | 必須 |  |
| `encryption.server` | string | 必須 | `unavailable`、`optional_off`、`optional_on`、`required`。 |
| `encryption.e2e` | string | 必須 | `unavailable`、`optional`、`required`。`encryption.e2e_policy` が disabled か、公開 URL が http なら unavailable。 |
| `encryption.e2e_blob_max_bytes` | integer | 必須 |  |
| `features` | object | 必須 |  |
| `features.requests` | boolean | 必須 |  |
| `features.hotlinks` | boolean | 必須 |  |
| `features.e2e_available` | boolean | 必須 |  |
| `features.service_worker_downloads` | boolean | 必須 |  |
| `mail_available` | boolean | 必須 | SMTP が設定されている（`smtp.host` がある）。 |
| `password_reset_available` | boolean | 必須 | メールを送れて、`security.password_reset_enabled` が有効。 |

### Timezones

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `tzdata_version` | string | 必須 |  |
| `items` | [Timezone](#timezone) の配列 | 必須 |  |

### StatsBucket

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `start` | [UTCTime](#utctime) | 必須 |  |
| `downloads` | integer | 必須 |  |
| `bytes_sent` | integer | 必須 | バイト数。 |
| `uploads` | integer | 必須 |  |
| `bytes_received` | integer | 必須 | バイト数。 |
| `request_uploads` | integer | 必須 |  |

### StatsTotals

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `downloads` | integer | 必須 |  |
| `bytes_sent` | integer | 必須 | バイト数。 |
| `uploads` | integer | 必須 |  |
| `bytes_received` | integer | 必須 | バイト数。 |
| `request_uploads` | integer | 必須 |  |

### Stats

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `granularity` | string | 必須 | `day`、`hour`。 |
| `timezone` | [Timezone](#timezone) | 必須 |  |
| `buckets` | [StatsBucket](#statsbucket) の配列 | 必須 | 値が 0 でない区切りだけ。 |
| `period_total` | [StatsTotals](#statstotals) | 必須 |  |
| `all_time_total` | [StatsTotals](#statstotals) | 必須 |  |
| `collecting_since` | [UTCTime](#utctime) か null | 必須 |  |

### SystemStatus

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `collected_at` | [UTCTime](#utctime) | 必須 |  |
| `server` | object | 必須 |  |
| `server.version` | string | 必須 |  |
| `server.go_version` | string | 必須 |  |
| `server.sqlite_version` | string | 必須 |  |
| `server.os` | string | 必須 |  |
| `server.arch` | string | 必須 |  |
| `server.started_at` | [UTCTime](#utctime) | 必須 |  |
| `server.uptime_seconds` | integer | 必須 |  |
| `memory` | object | 必須 |  |
| `memory.total_bytes` | integer | 必須 | バイト数。 |
| `memory.heap_objects_bytes` | integer | 必須 | バイト数。 |
| `disk` | object | 必須 |  |
| `disk.free_bytes` | integer | 必須 | バイト数。 |
| `disk.total_bytes` | integer | 必須 | バイト数。 |
| `disk.db_bytes` | integer | 必須 | バイト数。 |
| `disk.min_free_bytes` | integer | 必須 | バイト数。 |
| `storage` | [StorageBackend](#storagebackend) の配列 | 必須 |  |
| `counts` | object | 必須 |  |
| `counts.users` | integer | 必須 |  |
| `counts.groups` | integer | 必須 |  |
| `counts.user_files` | integer | 必須 |  |
| `counts.group_files` | integer | 必須 |  |
| `counts.shared_files` | integer | 必須 |  |
| `counts.received_files` | integer | 必須 |  |
| `counts.total_file_bytes` | integer | 必須 | バイト数。 |
| `counts.requests_accepting` | integer | 必須 |  |
| `counts.requests_stopped` | integer | 必須 |  |
| `counts.plain_blobs` | integer | 必須 |  |
| `counts.garbage` | integer | 必須 |  |
| `counts.garbage_failing` | integer | 必須 |  |
| `mail` | object | 必須 |  |
| `mail.configured` | boolean | 必須 |  |
| `mail.sent` | integer | 必須 |  |
| `mail.failed` | integer | 必須 |  |
| `mail.last_failure_at` | [UTCTime](#utctime) か null | 必須 |  |
| `mail.last_failure_step` | string か null | 必須 |  |
| `log_files` | object | 必須 | 種類ごとの値。app、error、auth、access、audit。 |
| `transfer` | object | 必須 |  |
| `transfer.all_time` | [StatsTotals](#statstotals) | 必須 |  |
| `transfer.last_30_days` | [StatsBucket](#statsbucket) の配列 | 必須 |  |
| `warnings` | object の配列 | 必須 |  |
| `warnings[].code` | string | 必須 | `low_disk`、`plain_blobs`、`restart_pending`、`garbage_failing`、`requests_stopped_by_policy`、`no_active_admin`、`public_url_not_https`、`log_write_failed`。 |
| `warnings[].params` | object |  |  |

### AuditLogEntry

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `occurred_at` | [UTCTime](#utctime) | 必須 |  |
| `actor_type` | string | 必須 | `user`、`api_key`、`cli_local`、`system`、`anonymous`。 |
| `actor_user_id` | integer か null | 必須 |  |
| `actor_name` | string か null | 必須 |  |
| `actor_deleted` | boolean | 必須 |  |
| `api_key_id` | integer か null | 必須 |  |
| `api_key_prefix` | string か null | 必須 |  |
| `action` | string | 必須 |  |
| `target_type` | string か null | 必須 |  |
| `target_id` | integer か null | 必須 |  |
| `result` | string | 必須 | `success`、`failure`。 |
| `ip` | string か null | 必須 |  |
| `user_agent` | string か null | 必須 |  |
| `details` | object | 必須 |  |

### AccessLogEntry

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `occurred_at` | [UTCTime](#utctime) | 必須 |  |
| `event` | string | 必須 |  |
| `file_id` | integer か null | 必須 |  |
| `file_request_id` | integer か null | 必須 |  |
| `file_name` | string か null | 必須 |  |
| `request_title` | string か null | 必須 |  |
| `ip` | string か null | 必須 |  |
| `user_agent` | string か null | 必須 |  |

### AuditLogPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [AuditLogEntry](#auditlogentry) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### AccessLogPage

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [AccessLogEntry](#accesslogentry) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |
| `total` | integer |  |  |

### AuditLogExportRow

監査ログの書き出しの 1 行。CSV の列が要素になる。actor は記録した `actor_name` で、ユーザーの無い行では `actor_type`（ローカルモードの CLI では `cli_local` (\<OS のユーザー>)）。`api_key` はキーの先頭部分。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `time` | string | 必須 | 自分のタイムゾーンの、数字の時差を付けた秒までの RFC 3339。 |
| `actor_type` | string | 必須 | `user`、`api_key`、`cli_local`、`system`、`anonymous`。 |
| `actor` | string | 必須 |  |
| `actor_deleted` | boolean | 必須 |  |
| `api_key` | string か null | 必須 |  |
| `action` | string | 必須 |  |
| `result` | string | 必須 | `success`、`failure`。 |
| `target_type` | string か null | 必須 |  |
| `target_id` | integer か null | 必須 |  |
| `ip` | string か null | 必須 |  |
| `user_agent` | string か null | 必須 |  |

### AccessLogExportRow

アクセスログの書き出しの 1 行。CSV の列が要素になる。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `time` | string | 必須 | 自分のタイムゾーンの、数字の時差を付けた秒までの RFC 3339。 |
| `event` | string | 必須 |  |
| `file_id` | integer か null | 必須 |  |
| `file_name` | string か null | 必須 |  |
| `file_request_id` | integer か null | 必須 |  |
| `request_title` | string か null | 必須 |  |
| `ip` | string か null | 必須 |  |
| `user_agent` | string か null | 必須 |  |

### LogPurgeResult

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `deleted` | integer | 必須 |  |

### PrivacyRequest

ip、`file_id`、`file_request_id` の 1 つ以上。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `from` | [UTCTime](#utctime) | 必須 |  |
| `to` | [UTCTime](#utctime) | 必須 |  |
| `ip` | string |  | 省略しない IP アドレスか CIDR。 |
| `file_id` | integer |  |  |
| `file_request_id` | integer |  |  |
| `events` | string の配列 |  |  |
| `ip_mode` | string |  | `none`、`truncated`。 |
| `dry_run` | boolean |  |  |
| `reauth` | [Reauth](#reauth) |  |  |

### PrivacyResult

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `matched` | object | 必須 |  |
| `matched.access_logs` | integer | 必須 |  |
| `matched.audit_logs` | integer | 必須 |  |
| `matched.upload_sessions` | integer | 必須 |  |

### PublicShareLocked

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password_required` | `true` | 必須 |  |

### PublicShare

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password_required` | `false` | 必須 |  |
| `name` | string | 必須 | E2E ファイルでは空。 |
| `size` | integer | 必須 | バイト数。 |
| `content_type` | string | 必須 |  |
| `expires_at` | [UTCTime](#utctime) か null | 必須 |  |
| `downloads_remaining` | integer か null | 必須 |  |
| `e2e` | boolean | 必須 |  |
| `e2e_header` | string か null | 必須 | 64 バイト。パディングの無い base64url。 |
| `e2e_meta` | string か null | 必須 | 1069 バイト。パディングの無い base64url。 |
| `download_url` | string | 必須 | /dl/{token}。 |
| `e2e_blob_max_bytes` | integer | 必須 | Blob で保存するブラウザがダウンロードできる E2E ファイルの最大のバイト数（設定 `e2e.blob_fallback_max_bytes`）。 |

### PublicRequestLocked

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password_required` | `true` | 必須 |  |
| `site_name` | string | 必須 |  |
| `title` | string | 必須 |  |

### PublicRequest

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password_required` | `false` | 必須 |  |
| `site_name` | string | 必須 |  |
| `title` | string | 必須 |  |
| `owner_name` | string | 必須 | 所有者の表示名、所有するグループの名前、共用のリンクではサイト名。 |
| `note` | string | 必須 |  |
| `expires_at` | [UTCTime](#utctime) か null | 必須 |  |
| `remaining_files` | integer か null | 必須 |  |
| `max_file_bytes` | integer | 必須 |  |
| `server_encryption` | boolean | 必須 |  |
| `e2e` | boolean | 必須 |  |
| `e2e_key` | object か null | 必須 |  |
| `e2e_key.request_key_id` | integer | 必須 |  |
| `e2e_key.public_key` | string | 必須 | 65 バイト。パディングの無い base64url。 |
| `has_my_files` | boolean | 必須 | 自分のトークンが、リンクの 1 つ以上のファイルと一致する。 |
| `e2e_blob_max_bytes` | integer | 必須 | Blob で保存するブラウザがダウンロードできる E2E ファイルの最大のバイト数（設定 `e2e.blob_fallback_max_bytes`）。 |

### UnlockInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password` | string | 必須 | 1〜1,024 文字。 |

### ShareUnlocked

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `unlock_token` | string | 必須 | `X-SH-Unlock` の値。 |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |

### RequestUnlocked

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `acceptance_token` | string | 必須 | `X-SH-Acceptance-Token` の値。リンクの受付の Cookie にも設定する。 |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |

### MyFile

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `id` | integer | 必須 |  |
| `name` | string | 必須 | E2E では空。 |
| `size` | integer | 必須 | バイト数。 |
| `created_at` | [UTCTime](#utctime) | 必須 |  |
| `comment` | string | 必須 |  |
| `deleted_at` | [UTCTime](#utctime) か null | 必須 |  |
| `etag` | string | 必須 | `If-Match` に使う値。 |
| `e2e_header` | string か null | 必須 | 64 バイト。パディングの無い base64url。 |
| `e2e_meta` | string か null | 必須 | 1069 バイト。パディングの無い base64url。 |
| `e2e_comment` | string か null | 必須 | 4141 バイト。パディングの無い base64url。 |

### MyFiles

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [MyFile](#myfile) の配列 | 必須 |  |
| `next_cursor` | string か null | 必須 |  |

### MyFileUpdate

リンクが E2E かどうかに応じて、name か `e2e_meta` と、comment か `e2e_comment`。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `name` | string |  | 1〜255 文字。 |
| `e2e_meta` | string |  | 1069 バイト。パディングの無い base64url。 |
| `comment` | string |  | 1,000 文字まで。 |
| `e2e_comment` | string |  | 4141 バイト。パディングの無い base64url。 |

### LoginInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `email` | string | 必須 | 254 文字まで。 |
| `password` | string | 必須 | 1〜1,024 文字。 |
| `remember` | boolean |  | ブラウザを閉じてもログインを保つ。指定しなければ、Cookie はブラウザを閉じると消え、セッションは使わない状態が最長 12 時間続くと切れる。既定値: `false`。 |

### TotpInput

code と `recovery_code` のどちらか 1 つ。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `code` | string |  |  |
| `recovery_code` | string |  | 64 文字まで。 |

### ReauthInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `password` | string | 必須 | 1〜1,024 文字。 |
| `totp_code` | string |  |  |

### PasswordResetAvailability

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `available` | boolean | 必須 |  |

### PasswordResetRequest

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `email` | string | 必須 | 254 文字まで。 |

### PasswordResetToken

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `token` | string | 必須 |  |

### PasswordResetCheck

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `totp_required` | boolean | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |

### PasswordResetComplete

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `token` | string | 必須 |  |
| `password` | string | 必須 | 1〜1,024 文字。 |
| `totp_code` | string |  |  |
| `recovery_code` | string |  | 64 文字まで。 |

### EmailChangeInput

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `email` | [Email](#email) | 必須 |  |
| `reauth` | [Reauth](#reauth) |  |  |

### EmailChangePending

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `pending_email` | [Email](#email) | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |

### EmailChangeVerify

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `code` | string | 必須 | 32 文字まで。6 桁の数字。空白とハイフンは無視する。 |

### PasswordChange

`current_password` はセッションの再認証を兼ねる。API キーは reauth も送る。

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `current_password` | string | 必須 | 1〜1,024 文字。 |
| `new_password` | string | 必須 | 1〜1,024 文字。 |
| `reauth` | [Reauth](#reauth) |  |  |

### ReauthOnly

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `reauth` | [Reauth](#reauth) |  |  |

### TotpSetup

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `secret` | string | 必須 | 32 文字の Base32。 |
| `otpauth_uri` | string | 必須 |  |
| `expires_at` | [UTCTime](#utctime) | 必須 |  |

### TotpEnable

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `code` | string | 必須 |  |
| `reauth` | [Reauth](#reauth) |  |  |

### RecoveryCodes

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `recovery_codes` | string の配列 | 必須 | 10〜10 件。 |

### Event

型: string。値: `file.changed`、`request.changed`、`user.changed`、`group.changed`、`api_key.changed`、`me.changed`、`settings.changed`、`session.revoked`、`resync`。

### OpenAPIDocument

この文書。

型: object。

### SessionList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [Session](#session) の配列 | 必須 |  |

### SavedFilterList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [SavedFilter](#savedfilter) の配列 | 必須 |  |

### MyGroupList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [MyGroup](#mygroup) の配列 | 必須 |  |

### UploadSessionList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [UploadSession](#uploadsession) の配列 | 必須 |  |

### DetachedRequestKeyList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [DetachedRequestKey](#detachedrequestkey) の配列 | 必須 |  |

### RequestKeyWrapList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [RequestKeyWrap](#requestkeywrap) の配列 | 必須 |  |

### KeyRecipientList

| フィールド | 型 | 必須 | 説明 |
| --- | --- | --- | --- |
| `items` | [KeyRecipient](#keyrecipient) の配列 | 必須 |  |
