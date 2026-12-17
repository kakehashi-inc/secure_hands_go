# コマンドリファレンス - SecureHands

`secure_hands` のコマンドの一覧です。`secure_hands <コマンド> --help` でも、同じ引数とオプションを英語で表示できます。

## 基本

```bash
secure_hands <コマンド> [引数] [オプション]
```

多くのコマンドは、次の 2 つのモードのどちらかで動きます。

- **ローカルモード**（既定）: データディレクトリを直接操作します。サーバーのホストで、サーバーを動かすユーザーとして実行します。
- **リモートモード**（`--remote`）: API キーを使い、サーバーの API を通して操作します。`remote login` でサイトとキーを一度保存するか、毎回 `--server` と `--api-key-file` を指定します。

片方のモードだけで使えるコマンドとオプションには、その旨を書いています。`<山括弧>` の引数は必須、`[角括弧]` の引数は省略できます。`[flags]` はオプションのことです。パスワードやキーはファイルの 1 行目に書いて渡し、`-` を指定すると標準入力から読みます。

```bash
secure_hands remote login https://files.example.org
secure_hands --remote file upload ./report.pdf --expires-in 14d --downloads 5
```

### 共通のオプション

すべてのコマンドで使えます。

| オプション | 説明 |
| --- | --- |
| `-h, --help` | ヘルプを表示する |
| `--data-dir=DIR` | データディレクトリ（既定: 実行ファイルの隣の data。`go run` では必須） |
| `-q, --quiet` | 結果だけを出力する |
| `--json` | 結果、警告、エラーを JSON で出力する |
| `--remote` | サーバーの API を通してコマンドを実行する。相手は `remote login` で保存したサイトか、`--server` と `--api-key-file` で指定したサイト |
| `--server=URL` | リモートモードのサーバーの公開 URL（`--remote` と `--api-key-file` と一緒に使う） |
| `--api-key-file=FILE\|-` | API キーを 1 行目に書いたファイル（- は標準入力） |
| `--ca-file=FILE` | システムの認証局に加えて信頼する認証局の PEM ファイル |
| `--allow-http` | ループバック以外のホストへの平文の HTTP を許す。API キーとパスワードが暗号化されずに流れる |

### 終了コード

| コード | 意味 |
| --- | --- |
| 0 | 正常終了 |
| 1 | そのほかのエラー |
| 2 | 引数の誤りや不足、対象が無い、今の状態ではできない操作、確認の取り消し |
| 3 | 設定、データディレクトリ、鍵ファイル、データベース、ロックの誤り。リモートモードのサイトが保存されていない |
| 4 | 認証の失敗、権限の不足 |
| 5 | サーバーのエラー、サーバーが動いていない、接続できない |
| 6 | ファイルやディレクトリを読み書きできない |
| 7 | 時間切れ |
| 80 | 未知のコマンドやオプション、オプションの値の型の誤り |

## 目次

- [セットアップ](#セットアップ)
- [サーバー](#サーバー)
- [リモートモード](#リモートモード)
- [パスワードの再設定](#パスワードの再設定)
- [システムの情報](#システムの情報)
- [設定](#設定)
- [状態と統計](#状態と統計)
- [ログ](#ログ)
- [ユーザー](#ユーザー)
- [グループ](#グループ)
- [API キー](#api-キー)
- [ファイル](#ファイル)
- [受け取り用リンク](#受け取り用リンク)
- [未完了のアップロード](#未完了のアップロード)
- [自分のアカウント](#自分のアカウント)
- [取り込んだ旧 URL のリンク](#取り込んだ旧-url-のリンク)
- [保存先](#保存先)
- [鍵ファイル](#鍵ファイル)
- [保守](#保守)
- [版](#版)
- [ライセンス](#ライセンス)

## セットアップ

### `setup`

データディレクトリを準備する。サーバーが止まっていれば設定も変えられる（ローカルモードだけ）。

```text
secure_hands setup [flags]
```

| オプション | 説明 |
| --- | --- |
| `--public-url=URL` | サイトの公開 URL。http か https で、ポートとパスも付けられる |
| `--exposure=direct\|proxy` | サーバーへの届き方。direct（サーバーが直接公開する）か proxy（リバースプロキシの後ろに置く） |
| `--listen=ADDR` | 待受のアドレス。IPv4 か IPv6（既定: direct は 0.0.0.0、proxy は 127.0.0.1） |
| `--port=N` | 待受のポート（既定: 8080） |
| `--tls-cert=FILE` | HTTPS に使う TLS 証明書のファイル（PEM）。`--tls-key` と一緒に指定する。direct だけ。空にすると使わない |
| `--tls-key=FILE` | TLS の秘密鍵のファイル（PEM）。`--tls-cert` と一緒に指定する。direct だけ。空にすると使わない |
| `--trusted-proxy=CIDR,...` | X-Forwarded-For を信頼するリバースプロキシ。IP アドレスか CIDR を、繰り返すかカンマで区切る。proxy だけ（既定: 127.0.0.1/32,::1/128） |
| `--site-name=NAME` | サイト名 |
| `--default-language=CODE` | 新しいユーザーの既定の言語（既定: OS のロケール。分からなければ ja） |
| `--default-timezone=ZONE` | 新しいユーザーの既定のタイムゾーン。例: Asia/Tokyo、UTC（既定: OS の値。分からなければ Asia/Tokyo） |
| `--server-encryption=POLICY` | サーバー側暗号化の方針。disabled、optional_off、optional_on、required のどれか |
| `--e2e=POLICY` | エンドツーエンド暗号化の方針。disabled、optional_off、optional_on、required のどれか（公開 URL が HTTPS でないときは disabled だけ） |
| `--storage=local\|s3` | 新しいアップロードの保存先。local（データディレクトリの blobs）か s3（S3 互換ストレージ） |
| `--s3-endpoint=URL` | S3 サービスのエンドポイント。https の URL（http には `--s3-allow-http` が必要）。空なら AWS |
| `--s3-region=REGION` | バケットのリージョン（`--storage s3` では必須） |
| `--s3-bucket=BUCKET` | バケット（`--storage s3` では必須） |
| `--s3-prefix=PREFIX` | バケットの中で使うオブジェクトキーの接頭辞 |
| `--[no-]s3-path-style` | path-style の URL を使う（既定: `--s3-endpoint` があれば使い、AWS では使わない） |
| `--s3-access-key-id=ID` | アクセスキー ID。`--s3-secret-file` と一緒に指定する。両方省くと AWS の標準の資格情報を使う |
| `--s3-secret-file=FILE\|-` | シークレットアクセスキーを 1 行目に書いたファイル（- は標準入力） |
| `--s3-allow-http` | http のエンドポイントを許す（ストレージとの通信は暗号化されない） |
| `--s3-ca-file=FILE` | システムの認証局に加えて信頼する CA 証明書の PEM ファイル |
| `--s3-delivery=proxy\|redirect` | ダウンロードの配信方法。proxy（サーバーを経由。既定）か redirect（一部のダウンロードで署名付き URL を使う） |
| `--s3-checksum=when_required\|when_supported` | 要求のチェックサム。when_required（既定）か when_supported |
| `--skip-check` | 接続を確認せずに S3 の保存先を保存する（警告が出る） |
| `--admin-email=EMAIL` | 作成する管理者のログイン ID（メールアドレス）。`--admin-password-file` と一緒に指定する |
| `--admin-display-name=NAME` | 管理者の表示名（既定: メールアドレスの @ より前） |
| `--admin-password-file=FILE\|-` | 管理者のパスワードを 1 行目に書いたファイル（- は標準入力） |
| `--admin-language=CODE` | 管理者の言語（既定: サイトの既定の言語） |
| `--admin-timezone=ZONE` | 管理者のタイムゾーン（既定: サイトの既定のタイムゾーン） |
| `--no-admin` | 管理者を作らない（質問なしの新規セットアップでは、これか `--admin-email` が必要） |
| `--set=KEY=VALUE` | そのほかの設定（秘密の設定を除く）。繰り返せる |
| `-y, --yes` | 確認を求めずに公開 URL を変える |

## サーバー

### `service start`

サーバーをフォアグラウンドで起動する。

```text
secure_hands service start [flags]
```

| オプション | 説明 |
| --- | --- |
| `--listen=ADDR` | この起動だけの待受アドレス。IPv4 か IPv6（既定: 保存した設定、無ければ 127.0.0.1） |
| `--port=N` | この起動だけの待受ポート（既定: 保存した設定、無ければ 8080） |

### `service stop`

動いているサーバーを止める。

```text
secure_hands service stop
```

### `service status`

動いているサーバーの状態を表示する。

```text
secure_hands service status
```

### `service reload`

動いているサーバーに設定を読み直させる。

```text
secure_hands service reload
```

### `service unblock-ip`

動いているサーバーが数えた、ある IP アドレスのログイン失敗の記録を消す。

```text
secure_hands service unblock-ip <address>
```

| 引数 | 説明 |
| --- | --- |
| `<address>` | IPv4 か IPv6 のアドレス。IPv6 はその /64 のネットワークとして扱う |

## リモートモード

### `remote login`

`--remote` で使うサイトと API キーを確かめて保存する。API キーは `--api-key-file FILE|-` で渡すか端末で入力する。認証局は `--ca-file` で指定し、ループバック以外のホストに平文の HTTP でつなぐときは `--allow-http` を付ける。日時を自分のタイムゾーンで扱うのは、API キーに me:read のスコープがあるときだけで、無ければ UTC になる。

```text
secure_hands remote login <url>
```

| 引数 | 説明 |
| --- | --- |
| `<url>` | サイトの公開 URL。例: https://files.example.com |

### `remote logout`

保存したサイトと API キーを消す。

```text
secure_hands remote logout
```

### `remote status`

保存したサイトを表示し、接続を確かめる。

```text
secure_hands remote status
```

## パスワードの再設定

### `password-reset request`

パスワードの再設定のメールを自分のログイン ID に送るよう、サイトに頼む。

```text
secure_hands password-reset request <url> <email>
```

| 引数 | 説明 |
| --- | --- |
| `<url>` | サイトの公開 URL |
| `<email>` | 自分のログイン ID（メールアドレス） |

### `password-reset complete`

パスワードの再設定のメールに書かれたリンクで、新しいパスワードを設定する。リンクは期限までパスワードと同じ働きをするため、引数では受け取らず、`--url-file` から読むか端末で尋ねる。完了すると、このアカウントのすべてのセッションがログアウトされる。

```text
secure_hands password-reset complete [flags]
```

| オプション | 説明 |
| --- | --- |
| `--url-file=FILE\|-` | 再設定のメールのリンクを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--password-file=FILE\|-` | 新しいパスワードを 1 行目に書いたファイル（既定: 端末で 2 回尋ねる） |
| `--totp-code=CODE` | 2 段階認証のコード。2 段階認証を使うアカウントで必要（既定: 端末で尋ねる） |
| `--recovery-code-file=FILE\|-` | 2 段階認証の回復コードを書いたファイル。`--totp-code` の代わりに使う |

## システムの情報

### `system info`

サーバーと API の版を表示する（ローカルモードでは、この実行ファイルの版）。

```text
secure_hands system info
```

### `system config`

画面が使うサイトの値を表示する。サイト名、アップロードの上限、新しい受け取り用リンクの値、暗号化、使える機能。

```text
secure_hands system config
```

### `system openapi`

API の定義（OpenAPI）を出力する。

```text
secure_hands system openapi [flags]
```

| オプション | 説明 |
| --- | --- |
| `-o, --output=FILE` | 標準出力の代わりに FILE へ書き出す |

### `system timezones`

設定とアカウントで使えるタイムゾーンの名前を一覧にする。

```text
secure_hands system timezones
```

## 設定

### `settings list`

設定と値を一覧にする（秘密の設定は、設定済みかどうかだけを示す）。`--category` の値は general、branding、uploads、hotlink、requests、encryption、security、logs、mail、storage。storage にはキーが無いので、`storage status` を使う。

```text
secure_hands settings list [flags]
```

| オプション | 説明 |
| --- | --- |
| `--category=C` | 設定画面の 1 つの区分にある設定だけ |

### `settings get`

1 つの設定の値を表示する。

```text
secure_hands settings get <key>
```

| 引数 | 説明 |
| --- | --- |
| `<key>` | 設定のキー。例: site.name |

### `settings set`

設定を変える。すべての変更をまとめて確かめ、一度に保存する。秘密の設定（`smtp.password` など）は KEY=VALUE の形では指定せず、`--secret-file KEY=PATH` で渡すか、KEY だけを書いて端末で入力する。すべての設定は `settings schema` で表示できる。

```text
secure_hands settings set [<values> ...] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `[<values> ...]` | 設定と新しい値。秘密の設定は KEY だけを書き、値は端末で入力する |

| オプション | 説明 |
| --- | --- |
| `--secret-file=KEY=PATH` | 秘密の設定の値を PATH の 1 行目から読む（- は標準入力）。繰り返せる |
| `--dry-run` | 保存するとすぐに起きること（消える受信ファイル、中止されるアップロード、止まるリンク、必要な再起動）を表示し、何も保存しない |
| `--apply-to-existing` | `logs.ip_mode` と一緒に使う。記録済みの IP アドレスにも新しい方式を適用する |
| `-y, --yes` | `server.public_url` の変更の確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

メールの送信（SMTP）の設定は次のとおりです。

| キー | 必須 | 既定値 |
| --- | --- | --- |
| `smtp.host` | 必須 | なし（空ならメールを送らない） |
| `smtp.port` | 必須 | 0（`smtp.security` に応じて 25、587、465） |
| `smtp.security` | 必須 | starttls |
| `smtp.from_address` | 必須 | なし |
| `smtp.auth` | 任意 | false |
| `smtp.auth_method` | 任意 | auto |
| `smtp.username` | `smtp.auth=true` のとき必須 | なし |
| `smtp.password` | `smtp.auth=true` のとき必須 | 未設定 |
| `smtp.tls_verify` | 任意 | true |
| `smtp.ca_file` | 任意 | なし |
| `smtp.from_name` | 任意 | なし（空なら `site.name`） |
| `smtp.reply_to` | 任意 | なし |
| `smtp.envelope_from` | 任意 | なし（空なら `smtp.from_address`） |
| `smtp.helo_name` | 任意 | なし（空なら `server.public_url` のホスト） |
| `smtp.timeout_seconds` | 任意 | 10 |

### `settings reset`

設定を既定値に戻す。

```text
secure_hands settings reset <keys> ... [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<keys> ...` | 既定値に戻す設定 |

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | `server.public_url` の変更の確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `settings schema`

すべての設定の型、既定値、範囲、必須の条件を表示する。

```text
secure_hands settings schema
```

### `settings test-mail`

保存済みの SMTP の設定でテストメールを送る。

```text
secure_hands settings test-mail [flags]
```

| オプション | 説明 |
| --- | --- |
| `--to=ADDRESS` | 宛先（リモートモードの既定は自分のアドレス。ローカルモードでは必須） |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `settings logo set`

サイトのロゴを設定する。512 KiB までの PNG か WebP。

```text
secure_hands settings logo set <file> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<file>` | 512 KiB までの PNG（.png）か WebP（.webp）のファイル |

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `settings logo delete`

サイトのロゴを消す。代わりにサイト名が表示される。

```text
secure_hands settings logo delete [flags]
```

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

## 状態と統計

### `stats show`

サーバーの状態を表示する。版、メモリ、ディスク、保存先、件数、メール、ログファイル、転送、警告。

```text
secure_hands stats show
```

### `stats usage`

ある期間のダウンロードとアップロードを、日ごとか時間ごとに表示する。統計は数分ごとに保存するので、直近の数分は含まれないことがある。転送の無かった日と時間は表に出ない。

```text
secure_hands stats usage --from=DATE --to=DATE --granularity=day|hour
```

| オプション | 説明 |
| --- | --- |
| `--from=DATE` | 期間の始まり（含む）。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | 期間の終わり。`--from` から 400 日以内。RFC 3339（含まない）、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の終わりまで）のどれか |
| `--granularity=day\|hour` | 日ごとか時間ごとに数える。タイムゾーンはコマンドのもの |

## ログ

### `log list`

監査ログかアクセスログを新しい順に一覧にする。

```text
secure_hands log list --kind=audit|access [flags]
```

| オプション | 説明 |
| --- | --- |
| `--kind=audit\|access` | 一覧にするログ |
| `--from=DATE` | DATE 以降の行だけ。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | DATE 以前の行だけ。RFC 3339、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の 23:59:59 まで）のどれか |
| `--event=EVENT,...` | このイベント（監査ログでは操作）だけ。繰り返すかカンマで区切る |
| `--ip=IP\|CIDR` | この IP アドレスかネットワークの行だけ。切り詰めて記録したアドレスも、重なれば一致する |
| `--file=ID` | この ID のファイルの行だけ |
| `--request=ID` | この ID の受け取り用リンクの行だけ |
| `--result=success\|failure` | 成功だけ、または失敗だけ（監査ログだけ） |
| `--actor=USER` | このユーザーの操作だけ。メールアドレスか ID（監査ログだけ） |
| `--target-type=TYPE` | この種類の対象への操作だけ。例: file、user、settings（監査ログだけ） |
| `--target-id=ID` | この ID の対象への操作だけ（監査ログだけ） |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |

### `log export`

監査ログかアクセスログを CSV か JSON で書き出す。

```text
secure_hands log export --kind=audit|access --format=csv|json --output=FILE [flags]
```

| オプション | 説明 |
| --- | --- |
| `--kind=audit\|access` | 書き出すログ |
| `--from=DATE` | DATE 以降の行だけ。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | DATE 以前の行だけ。RFC 3339、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の 23:59:59 まで）のどれか |
| `--event=EVENT,...` | このイベント（監査ログでは操作）だけ。繰り返すかカンマで区切る |
| `--ip=IP\|CIDR` | この IP アドレスかネットワークの行だけ。切り詰めて記録したアドレスも、重なれば一致する |
| `--file=ID` | この ID のファイルの行だけ |
| `--request=ID` | この ID の受け取り用リンクの行だけ |
| `--result=success\|failure` | 成功だけ、または失敗だけ（監査ログだけ） |
| `--actor=USER` | このユーザーの操作だけ。メールアドレスか ID（監査ログだけ） |
| `--target-type=TYPE` | この種類の対象への操作だけ。例: file、user、settings（監査ログだけ） |
| `--target-id=ID` | この ID の対象への操作だけ（監査ログだけ） |
| `--format=csv\|json` | csv（表計算ソフト向けの BOM 付き UTF-8）か json |
| `-o, --output=FILE` | 書き込むファイル。既存のディレクトリなら、その中に `<kind>-logs-YYYYMMDD-HHmmss.<format>` を作る |
| `--force` | 既存のファイルを置き換える |

### `log purge`

ある時刻より前のログの行を消す。30 日以上前の時刻だけを指定できる。

```text
secure_hands log purge --kind=audit|access --before=DATE [flags]
```

| オプション | 説明 |
| --- | --- |
| `--kind=audit\|access` | 行を消すログ |
| `--before=DATE` | この時刻より前（含まない）の行を消す。30 日以上前の時刻。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00）のどれか |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `log access search`

本人からの請求に当たるアクセスの記録を一覧にする。

```text
secure_hands log access search --from=DATE --to=DATE [flags]
```

| オプション | 説明 |
| --- | --- |
| `--from=DATE` | 期間の始まり（含む）。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | 期間の終わり（含む）。RFC 3339、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の 23:59:59 まで）のどれか |
| `--ip=IP\|CIDR` | 本人の IP アドレスかネットワーク。切り詰めて記録したアドレスも、重なれば一致する |
| `--file=ID` | 本人が使ったファイルの ID |
| `--request=ID` | 本人が使った受け取り用リンクの ID |
| `--event=EVENT,...` | アクセスログのこのイベントだけ。繰り返すかカンマで区切る |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |

### `log access export`

本人からの請求に当たるアクセスの記録を CSV か JSON で書き出す。

```text
secure_hands log access export --from=DATE --to=DATE --format=csv|json --output=FILE [flags]
```

| オプション | 説明 |
| --- | --- |
| `--from=DATE` | 期間の始まり（含む）。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | 期間の終わり（含む）。RFC 3339、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の 23:59:59 まで）のどれか |
| `--ip=IP\|CIDR` | 本人の IP アドレスかネットワーク。切り詰めて記録したアドレスも、重なれば一致する |
| `--file=ID` | 本人が使ったファイルの ID |
| `--request=ID` | 本人が使った受け取り用リンクの ID |
| `--event=EVENT,...` | アクセスログのこのイベントだけ。繰り返すかカンマで区切る |
| `--format=csv\|json` | csv（表計算ソフト向けの BOM 付き UTF-8）か json |
| `-o, --output=FILE` | 書き込むファイル。既存のディレクトリなら、その中に `<kind>-logs-YYYYMMDD-HHmmss.<format>` を作る |
| `--force` | 既存のファイルを置き換える |

### `log access anonymize`

当たったアクセスの記録の IP アドレスを消すか切り詰める。`--ip` を付けると、監査ログとアップロードの記録も対象にする。

```text
secure_hands log access anonymize --from=DATE --to=DATE [flags]
```

| オプション | 説明 |
| --- | --- |
| `--from=DATE` | 期間の始まり（含む）。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | 期間の終わり（含む）。RFC 3339、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の 23:59:59 まで）のどれか |
| `--ip=IP\|CIDR` | 本人の IP アドレスかネットワーク。切り詰めて記録したアドレスも、重なれば一致する |
| `--file=ID` | 本人が使ったファイルの ID |
| `--request=ID` | 本人が使った受け取り用リンクの ID |
| `--event=EVENT,...` | アクセスログのこのイベントだけ。繰り返すかカンマで区切る |
| `--ip-mode=none\|truncated` | none は IP アドレスとユーザーエージェントを消す。truncated は完全なアドレスを切り詰める（IPv4 は /24、IPv6 は /48） |
| `--dry-run` | 当たる記録を数えるだけにする |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `log access delete`

当たったアクセスの記録を削除する。`--ip` を付けると、監査ログとアップロードの記録のアドレスを消すか切り詰める。

```text
secure_hands log access delete --from=DATE --to=DATE [flags]
```

| オプション | 説明 |
| --- | --- |
| `--from=DATE` | 期間の始まり（含む）。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の 00:00:00 から）のどれか |
| `--to=DATE` | 期間の終わり（含む）。RFC 3339、YYYY-MM-DDTHH:MM（その分の終わりまで）、YYYY-MM-DD（その日の 23:59:59 まで）のどれか |
| `--ip=IP\|CIDR` | 本人の IP アドレスかネットワーク。切り詰めて記録したアドレスも、重なれば一致する |
| `--file=ID` | 本人が使ったファイルの ID |
| `--request=ID` | 本人が使った受け取り用リンクの ID |
| `--event=EVENT,...` | アクセスログのこのイベントだけ。繰り返すかカンマで区切る |
| `--ip-mode=none\|truncated` | 監査ログとアップロードの記録のアドレスの扱い。none はユーザーエージェントとともに消し、truncated は切り詰める（IPv4 は /24、IPv6 は /48） |
| `--dry-run` | 当たる記録を数えるだけにする |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

## ユーザー

### `user list`

ユーザーを一覧にする。

```text
secure_hands user list [flags]
```

| オプション | 説明 |
| --- | --- |
| `--deleted` | 削除済みのユーザーだけ |
| `--q=TEXT` | メールアドレスか表示名に TEXT を含むユーザーだけ |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |

### `user show`

ユーザーを、グループ、実効権限、使用量とともに表示する。

```text
secure_hands user show <user>
```

| 引数 | 説明 |
| --- | --- |
| `<user>` | ユーザーのメールアドレスか ID |

### `user lookup`

有効なユーザーをメールアドレスで探す。

```text
secure_hands user lookup <email>
```

| 引数 | 説明 |
| --- | --- |
| `<email>` | ユーザーのメールアドレス |

### `user create`

ユーザーを作成する。

```text
secure_hands user create <email> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<email>` | 新しいユーザーのメールアドレス（ログイン ID） |

| オプション | 説明 |
| --- | --- |
| `--display-name=NAME` | 表示名（既定: メールアドレスの @ より前） |
| `--role=admin\|user` | 役割（既定: user） |
| `--language=CODE` | 言語（既定: サイトの既定） |
| `--timezone=ZONE` | タイムゾーン（既定: サイトの既定） |
| `--password-file=FILE\|-` | 新しいパスワードを 1 行目に書いたファイル（- は標準入力） |
| `--generate-password` | パスワードを自動で作って表示する |
| `--[no-]must-change-password` | 最初のログインで新しいパスワードを求める（既定: 求める） |
| `--quota=SIZE\|default\|unlimited` | 使える容量。10GiB のような大きさ、default（サイトの設定）、unlimited（無制限）のどれか |
| `--grant=P,...` | 直接付ける権限。繰り返すかカンマで区切る（既定: 設定 `users.default_permissions`）。`--role admin` とは一緒に使えない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `user update`

ユーザーのメールアドレス、表示名、役割、言語、タイムゾーン、使える容量を変える。

```text
secure_hands user update <user> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<user>` | ユーザーのメールアドレスか ID |

| オプション | 説明 |
| --- | --- |
| `--email=ADDRESS` | 新しいメールアドレス（ログイン ID）。確認のメールを送らずに変える |
| `--display-name=NAME` | 新しい表示名 |
| `--role=admin\|user` | 新しい役割 |
| `--language=CODE` | 新しい言語 |
| `--timezone=ZONE` | 新しいタイムゾーン |
| `--quota=SIZE\|default\|unlimited` | 使える容量。10GiB のような大きさ、default（サイトの設定）、unlimited（無制限）のどれか |
| `--accept-e2e-loss` | エンドツーエンド暗号化した受信ファイルが読めなくなることを承諾する（`--role user` のとき） |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `user perm`

ユーザーに直接付けた権限を足す、外す、または表示する。

```text
secure_hands user perm <user> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<user>` | ユーザーのメールアドレスか ID |

| オプション | 説明 |
| --- | --- |
| `--grant=P,...` | 足す権限。繰り返すかカンマで区切る |
| `--revoke=P,...` | 外す権限。繰り返すかカンマで区切る |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `user reissue-password`

ユーザーに新しいパスワードを設定する。ユーザーは次のログインで変更する。

```text
secure_hands user reissue-password <user> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<user>` | ユーザーのメールアドレスか ID |

| オプション | 説明 |
| --- | --- |
| `--password-file=FILE\|-` | 新しいパスワードを 1 行目に書いたファイル（- は標準入力） |
| `--generate-password` | パスワードを自動で作って表示する |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `user sessions`

ユーザーのブラウザのセッションを一覧にする。

```text
secure_hands user sessions <user>
```

| 引数 | 説明 |
| --- | --- |
| `<user>` | ユーザーのメールアドレスか ID |

### `user revoke-sessions`

ユーザーのブラウザのセッションを消す。`--all` ですべてのユーザーを対象にする（ローカルモードだけ）。

```text
secure_hands user revoke-sessions [<user>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `[<user>]` | ユーザーのメールアドレスか ID |

| オプション | 説明 |
| --- | --- |
| `--all` | すべてのユーザーのセッションを消す（ローカルモードだけ） |
| `-y, --yes` | 確認を求めない |

### `user reset-2fa`

ユーザーの 2 段階認証を解除する。`--all` ですべてのユーザーを対象にする（ローカルモードだけ）。

```text
secure_hands user reset-2fa [<user>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `[<user>]` | ユーザーのメールアドレスか ID |

| オプション | 説明 |
| --- | --- |
| `--all` | すべてのユーザーの 2 段階認証を解除する（ローカルモードだけ） |
| `-y, --yes` | 確認を求めない（`--all`） |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `user unlock`

動いているサーバーが数えた、あるメールアドレスのログイン失敗の記録を消す（ローカルモードだけ）。

```text
secure_hands user unlock <email>
```

| 引数 | 説明 |
| --- | --- |
| `<email>` | メールアドレス。登録が無くてもよい |

### `user delete`

ユーザーを削除する。

```text
secure_hands user delete <user> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<user>` | ユーザーのメールアドレスか ID |

| オプション | 説明 |
| --- | --- |
| `--files=delete\|move-to-shared\|transfer` | ユーザーのファイルと受け取り用リンクの扱い（どれかを所有しているときは必須） |
| `--to-user=USER` | ファイルとリンクを引き継ぐユーザー（`--files transfer`）。ローカルモードでは、受信ファイルを引き継ぐユーザーも兼ねる |
| `--to-group=GROUP` | ファイルとリンクを引き継ぐグループ（`--files transfer`） |
| `--received=delete\|move` | 削除するリンクで受け取ったファイルの扱い |
| `--accept-e2e-loss` | エンドツーエンド暗号化した受信ファイルが読めなくなることを承諾する |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `user anonymize`

削除済みのユーザーを匿名化する。メールアドレスと表示名、監査ログにあるこのユーザーのアドレスを消す。対象は削除済みのユーザーだけで、元に戻せない。メールアドレスは `deleted-<ID>@anonymized.invalid` になり、監査ログの行は `deleted-<ID>` と表示され、IP アドレスとユーザーエージェントは残らない。セッションと API キーも消える。削除済みのユーザーのメールアドレスは別のユーザーが使っていることがあるため、ID だけで指定する。

```text
secure_hands user anonymize <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | 削除済みのユーザーの ID（`user list --deleted` で分かる） |

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

## グループ

### `group list`

グループを一覧にする。

```text
secure_hands group list [flags]
```

| オプション | 説明 |
| --- | --- |
| `--deleted` | 削除済みのグループだけ |
| `--q=TEXT` | 名前に TEXT を含むグループだけ |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |

### `group show`

グループを、エンドツーエンド暗号化の鍵の状態とともに表示する。

```text
secure_hands group show <group>
```

| 引数 | 説明 |
| --- | --- |
| `<group>` | グループの名前か ID |

### `group lookup`

有効なグループを名前で探す。

```text
secure_hands group lookup <name>
```

| 引数 | 説明 |
| --- | --- |
| `<name>` | グループの名前 |

### `group create`

グループを作成する。

```text
secure_hands group create <name> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<name>` | 新しいグループの名前 |

| オプション | 説明 |
| --- | --- |
| `--description=TEXT` | グループの説明 |
| `--grant=P,...` | グループの権限。繰り返すかカンマで区切る |
| `--member=USER,...` | 所属者（メールアドレスか ID）。繰り返すかカンマで区切る |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `group update`

グループの名前か説明を変える。

```text
secure_hands group update <group> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<group>` | グループの名前か ID |

| オプション | 説明 |
| --- | --- |
| `--name=NAME` | 新しい名前 |
| `--description=TEXT` | 新しい説明（空にすると消える） |

### `group perm`

グループの権限を足す、外す、または表示する。

```text
secure_hands group perm <group> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<group>` | グループの名前か ID |

| オプション | 説明 |
| --- | --- |
| `--grant=P,...` | 足す権限。繰り返すかカンマで区切る |
| `--revoke=P,...` | 外す権限。繰り返すかカンマで区切る |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `group members`

グループの所属者を足す、外す、または一覧にする。

```text
secure_hands group members <group> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<group>` | グループの名前か ID |

| オプション | 説明 |
| --- | --- |
| `--add=USER,...` | 足すユーザー（メールアドレスか ID）。繰り返すかカンマで区切る |
| `--remove=USER,...` | 外すユーザー（メールアドレスか ID）。繰り返すかカンマで区切る |
| `--accept-e2e-loss` | 外すことで、誰にも読めないエンドツーエンド暗号化のファイルが残ることを承諾する |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `group delete`

グループを削除する。

```text
secure_hands group delete <group> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<group>` | グループの名前か ID |

| オプション | 説明 |
| --- | --- |
| `--items=delete\|move-to-shared\|transfer` | グループのファイルと受け取り用リンクの扱い（どれかを所有しているときは必須） |
| `--to-user=USER` | ファイルとリンクを引き継ぐユーザー（`--items transfer`）。ローカルモードでは、受信ファイルを引き継ぐユーザーも兼ねる |
| `--to-group=GROUP` | ファイルとリンクを引き継ぐグループ（`--items transfer`） |
| `--received=delete\|move` | 削除するリンクで受け取ったファイルの扱い |
| `--accept-e2e-loss` | エンドツーエンド暗号化した受信ファイルが読めなくなることを承諾する |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

## API キー

### `apikey list`

API キーを一覧にする。

```text
secure_hands apikey list [flags]
```

| オプション | 説明 |
| --- | --- |
| `--user=USER` | このユーザーのキーを一覧にする（管理者だけ。メールアドレスか ID） |
| `--all` | すべてのユーザーのキーを一覧にする（管理者だけ） |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |

### `apikey create`

API キーを作成し、一度だけ表示する。

```text
secure_hands apikey create <name> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<name>` | 新しいキーの名前 |

| オプション | 説明 |
| --- | --- |
| `--scope=S,...` | キーのスコープ。繰り返すかカンマで区切る（1 つ以上） |
| `--expires-in=Nd` | 有効な日数。例: 90d（既定: 設定 `security.api_key_default_days`） |
| `--user=USER` | キーの所有者にする有効なユーザー（ローカルモードだけ。そこでは必須） |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `apikey get`

API キーを、キーの値を除いて表示する。

```text
secure_hands apikey get <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | API キーの ID |

### `apikey show`

API キーの値をすべて表示する（ローカルモードだけ）。

```text
secure_hands apikey show <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | API キーの ID |

### `apikey rename`

API キーの名前を変える。

```text
secure_hands apikey rename <id> <name>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | API キーの ID |
| `<name>` | 新しい名前 |

### `apikey scopes`

API キーのスコープを減らす（増やすには新しいキーを作る）。

```text
secure_hands apikey scopes --remove=S,... <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | API キーの ID |

| オプション | 説明 |
| --- | --- |
| `--remove=S,...` | 外すスコープ。繰り返すかカンマで区切る |

### `apikey expire`

API キーの期限を早める。

```text
secure_hands apikey expire --expires-at=T --expires-in=D <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | API キーの ID |

| オプション | 説明 |
| --- | --- |
| `--expires-at=T` | 新しい期限。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の終わり）のどれか。時差を書かなければ、表示する日時と同じタイムゾーン |
| `--expires-in=D` | 今からの有効期間。整数の後に d（日）、h（時間）、m（分）を付ける |

### `apikey revoke`

API キーを失効させる。ユーザーのすべてのキー、またはすべてのキーも対象にできる（この 2 つはローカルモードだけ）。

```text
secure_hands apikey revoke [<id>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `[<id>]` | API キーの ID |

| オプション | 説明 |
| --- | --- |
| `--all` | 使用中のすべてのキーを失効させる（ローカルモードだけ） |
| `--user=USER` | このユーザーの使用中のすべてのキーを失効させる（ローカルモードだけ。メールアドレスか ID） |
| `-y, --yes` | 確認を求めない（`--all` と `--user`） |

### `apikey delete`

API キーを削除する。

```text
secure_hands apikey delete <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | API キーの ID |

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | 確認を求めない |

## ファイル

### `file list`

ファイルを一覧にする。

```text
secure_hands file list [flags]
```

| オプション | 説明 |
| --- | --- |
| `--q=TEXT` | 名前に含まれる語 |
| `--scope=all\|mine\|group\|shared\|others` | 対象のファイル。見えるものすべて（既定）、自分のもの、自分のグループのもの、共用のもの、他人のもの |
| `--owner-group=GROUP` | このグループのファイルだけ。名前か ID |
| `--owner=USER` | このユーザーのファイルだけ。メールアドレスか ID |
| `--uploaded-by=USER` | このユーザーがアップロードしたファイルだけ。メールアドレスか ID |
| `--[no-]has-expiry` | 有効期限のある（または無い）ファイルだけ |
| `--expires-within-days=N` | N 日以内に期限が切れるファイルだけ |
| `--[no-]has-password` | パスワードのある（または無い）ファイルだけ |
| `--[no-]has-download-limit` | ダウンロード回数の上限のある（または無い）ファイルだけ |
| `--[no-]has-hotlink` | ホットリンクのある（または無い）ファイルだけ |
| `--remaining-lte=N` | 残りのダウンロード回数が N 以下のファイルだけ |
| `--[no-]downloaded` | 1 回以上ダウンロードされた（または一度もされていない）ファイルだけ |
| `--[no-]inactive` | 長い間ダウンロードされていないファイルだけ（または、そうでないもの） |
| `--encryption=LIST,...` | この暗号化のファイルだけ。none、server、e2e、both（繰り返すかカンマで区切る） |
| `--type=LIST,...` | この種類のファイルだけ。image、video、audio、document、archive、other（繰り返すかカンマで区切る） |
| `--size-min=SIZE` | この大きさ以上のファイルだけ。例: 10MiB |
| `--size-max=SIZE` | この大きさ以下のファイルだけ |
| `--uploaded-from=DATE` | この日以降にアップロードしたファイルだけ（YYYY-MM-DD） |
| `--uploaded-to=DATE` | この日以前にアップロードしたファイルだけ（YYYY-MM-DD） |
| `--sort=KEY` | 並べ替えの項目。uploaded（既定）、expires、name、size、downloads のどれか |
| `--order=asc\|desc` | 並び順（既定: uploaded と downloads は desc、ほかは asc） |
| `--filter=NAME` | 保存した条件から始める（リモートモードだけ）。ほかの引数はその条件を変える |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |
| `--e2e-names` | エンドツーエンド暗号化のファイルの名前とコメントを自分の鍵で開き、その名前も `--q` の検索の対象にする（リモートモードだけ） |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file show`

ファイルを表示する。

```text
secure_hands file show <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | ファイルの ID |

| オプション | 説明 |
| --- | --- |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file upload`

ファイルを送る。フォルダーは飛ばす。

```text
secure_hands file upload <path> ... [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<path> ...` | 送るファイル。- は標準入力（`--name` が必要）。ディレクトリは飛ばす |

| オプション | 説明 |
| --- | --- |
| `--owner=USER` | 新しいファイルの所有者。メールアドレスか ID（ローカルモードだけ） |
| `--shared` | 新しいファイルを共用にする |
| `--owner-group=GROUP` | 新しいファイルを所有するグループ。名前か ID |
| `--name=NAME` | ファイルの名前（1 つのファイルだけ。標準入力では必須） |
| `--expires-in=D` | この時間の後に期限切れにする。整数の後に d、h、m を付ける。例: 14d |
| `--expires-at=T` | この時刻に期限切れにする。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の終わり）のどれか。時差を書かなければ、表示する日時と同じタイムゾーン |
| `--no-expiry` | 期限を付けない |
| `--downloads=N` | ダウンロードできる回数 |
| `--unlimited` | ダウンロードの回数を制限しない |
| `--password-file=FILE\|-` | ダウンロードパスワードを 1 行目に書いたファイル |
| `--[no-]server-encryption` | ファイルをサーバー側で暗号化する、またはしない（既定: サイトの方針） |
| `--parallel=N` | 同時に送るチャンクの数。1〜4（既定: 設定 `upload.parallel`） |
| `--e2e` | この端末でファイルをエンドツーエンド暗号化する。鍵の付いたリンクは最後に表示する（リモートモードだけ） |
| `--no-owner-copy` | `--e2e` と一緒に使う。所有者のためのファイルの鍵を残さない。リンクは二度と表示できない |
| `--url-out=PATH` | `--e2e` と一緒に使う。鍵の付いたリンクを、標準出力の代わりにこのファイルへ書く（自分だけが読める） |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |
| `--to-request=URL` | この受け取り用リンクに送る。URL を知っている人として送るので、`--remote` も API キーも要らない。所有者、期限、暗号化はリンクが決める |
| `--request-password-file=FILE\|-` | リンクのアクセスパスワードを 1 行目に書いたファイル。`--to-request` と一緒に使う（既定: 端末で尋ねる） |
| `--comment=TEXT` | 送るすべてのファイルに付けるコメント。`--to-request` と一緒に使う |
| `--comment-file=FILE\|-` | 送るすべてのファイルに付けるコメントを書いたファイル。`--to-request` と一緒に使う |
| `--uploader-token-file=PATH` | 送った人を示すトークンを保存するファイル。`--to-request` と一緒に使う。無ければ作り（自分だけが読める）、`request my-files` で使う |

### `file download`

ファイルを ID かダウンロードのリンクで指定してダウンロードする。

```text
secure_hands file download [<target>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `[<target>]` | ファイルの ID（ローカルモードとリモートモード）か、ダウンロードのリンク（ページのリンクか直接のリンク）。鍵の付いたリンク（#k=）は `--url-file` か端末で渡す |

| オプション | 説明 |
| --- | --- |
| `--url-file=FILE\|-` | ダウンロードのリンクを 1 行目に書いたファイル（ID も URL も無いときの既定: 端末で尋ねる） |
| `-o, --output=PATH` | ファイルの書き込み先。パスか既存のディレクトリ（既定: 現在のディレクトリに元の名前で書く） |
| `--password-file=FILE\|-` | ダウンロードパスワードを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--force` | 既存のファイルを置き換える |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file edit`

ファイルの名前、期限、ダウンロード回数の上限、パスワードを変える。

```text
secure_hands file edit <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | ファイルの ID |

| オプション | 説明 |
| --- | --- |
| `--name=NAME` | 新しい名前（エンドツーエンド暗号化のファイルはリモートモードだけ。この端末で暗号化する） |
| `--expires-in=D` | この時間の後に期限切れにする。整数の後に d、h、m を付ける。例: 14d |
| `--expires-at=T` | この時刻に期限切れにする。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の終わり）のどれか。時差を書かなければ、表示する日時と同じタイムゾーン |
| `--no-expiry` | 期限を付けない |
| `--downloads=N` | ダウンロードできる回数 |
| `--unlimited` | ダウンロードの回数を制限しない |
| `--password-file=FILE\|-` | 新しいダウンロードパスワードを 1 行目に書いたファイル |
| `--no-password` | ダウンロードパスワードを外す |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file replace`

ファイルの内容を置き換える。ダウンロードのリンクは変わらない。

```text
secure_hands file replace <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | 置き換えるファイルの ID |

| オプション | 説明 |
| --- | --- |
| `--with-file=PATH` | 手元のこのファイルを新しくアップロードして置き換える |
| `--with-id=ID2` | ほかのファイルの内容で置き換える |
| `--name=NAME` | 置き換えた後の名前（既定: 新しい内容の名前） |
| `--[no-]server-encryption` | 新しい内容をサーバー側で暗号化する、またはしない（`--with-file` と一緒に使う。既定: サイトの方針） |
| `--parallel=N` | `--with-file` で同時に送るチャンクの数。1〜4（既定: 設定 `upload.parallel`） |
| `--e2e` | 新しい内容をこの端末でエンドツーエンド暗号化する（リモートモードだけ）。エンドツーエンド暗号化済みのファイルは、この引数が無くても鍵とリンクを保つ |
| `--no-e2e` | エンドツーエンド暗号化のファイルを平文の内容で置き換える。鍵の無いリンクでも読めるようになる（リモートモードだけ） |
| `--new-key` | 新しいファイルの鍵で新しい内容をエンドツーエンド暗号化する。リンクの #k= より後が変わる（リモートモードだけ） |
| `-y, --yes` | 確認を求めない |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file duplicate`

ファイルを複製する。新しいファイルには別のリンクが付く。

```text
secure_hands file duplicate <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | 複製するファイルの ID |

| オプション | 説明 |
| --- | --- |
| `--owner=USER` | 新しいファイルの所有者。メールアドレスか ID（ローカルモードだけ） |
| `--shared` | 新しいファイルを共用にする |
| `--owner-group=GROUP` | 新しいファイルを所有するグループ。名前か ID |
| `--expires-in=D` | この時間の後に期限切れにする。整数の後に d、h、m を付ける。例: 14d |
| `--expires-at=T` | この時刻に期限切れにする。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の終わり）のどれか。時差を書かなければ、表示する日時と同じタイムゾーン |
| `--no-expiry` | 期限を付けない |
| `--downloads=N` | ダウンロードできる回数 |
| `--unlimited` | ダウンロードの回数を制限しない |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file delete`

ファイルを削除する。猶予期間のうちは元に戻せる。

```text
secure_hands file delete <id> ... [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | ファイルの ID |

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | 確認を求めない |

### `file restore`

猶予期間のうちに、削除したファイルを元に戻す。

```text
secure_hands file restore <id> ...
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | ファイルの ID |

### `file move-to-shared`

ファイルを共用へ移す。

```text
secure_hands file move-to-shared <id> ...
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | ファイルの ID |

### `file set-owner`

ファイルの所有者をユーザーかグループに変える。

```text
secure_hands file set-owner <id> ... [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | ファイルの ID。`--owner-group` が無ければ、最後に新しい所有者（メールアドレスか ID）を書く |

| オプション | 説明 |
| --- | --- |
| `--owner-group=GROUP` | ファイルをこのグループのものにする。名前か ID |
| `--accept-e2e-loss` | 新しい所有者の側で誰も開けないとき、リンクの無いエンドツーエンド暗号化の受信ファイルが読めなくなることを承諾する |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file hotlink create`

画像か動画のホットリンクを作って表示する（既にあれば同じもの）。

```text
secure_hands file hotlink create <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | ファイルの ID |

### `file hotlink delete`

ファイルのホットリンクを消す。

```text
secure_hands file hotlink delete <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | ファイルの ID |

### `file regenerate-links`

ファイルのリンクを新しくする。古いリンクは使えなくなる。

```text
secure_hands file regenerate-links <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | ファイルの ID |

| オプション | 説明 |
| --- | --- |
| `--share` | ダウンロードのリンクを新しくする（どちらも指定しないときの既定） |
| `--hotlink` | ホットリンクを新しくする（ホットリンクのあるファイルだけ） |

### `file reissue-links`

ユーザー、グループ、共用、またはすべてのファイルのリンクを新しくする（ローカルモードだけ）。

```text
secure_hands file reissue-links [flags]
```

| オプション | 説明 |
| --- | --- |
| `--all` | すべてのファイル |
| `--shared` | 共用のファイル |
| `--user=USER` | このユーザーが所有するファイル（ユーザーのグループのものは除く）。メールアドレスか ID |
| `--group=GROUP` | このグループが所有するファイル。名前か ID |
| `-y, --yes` | 確認を求めない |

### `file url`

ファイルのリンクを表示する。1 つのファイルなら QR コードも書き出せる。

```text
secure_hands file url <id> ... [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | ファイルの ID。この順にリンクを表示する |

| オプション | 説明 |
| --- | --- |
| `--kind=page\|direct\|hotlink` | 表示するリンク。ダウンロードページ（既定）、直接ダウンロードリンク、ホットリンク |
| `--url-out=PATH` | 標準出力の代わりに、所有者だけが読めるこのファイルへリンクを書く |
| `--qr` | リンクの QR コードも SVG で `-o` に書く（ID は 1 つだけ） |
| `-o, --output=FILE.svg` | QR コードのファイル（`--qr` と一緒に使う） |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `file zip`

ファイルを 1 つの ZIP にまとめてダウンロードする。

```text
secure_hands file zip --output=FILE <id> ... [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | ファイルの ID。エンドツーエンド暗号化のファイルは含めない |

| オプション | 説明 |
| --- | --- |
| `-o, --output=FILE` | ZIP の書き込み先 |
| `--force` | 既存のファイルを置き換える |

## 受け取り用リンク

### `request list`

受け取り用リンクを一覧にする。

```text
secure_hands request list [flags]
```

| オプション | 説明 |
| --- | --- |
| `--scope=all\|mine\|group\|member\|shared\|others` | 対象のリンク。見えるものすべて（既定）、自分のもの、自分のグループのもの、自分がメンバーのもの、共用のもの、他人のもの |
| `--owner-group=GROUP` | このグループのリンクだけ。名前か ID |
| `--rekey-suggested` | E2E 鍵を作り直したほうがよいリンクだけ |
| `--sort=KEY` | 並べ替えの項目。created（既定）、expires、title のどれか |
| `--order=asc\|desc` | 並び順（既定: created は desc、ほかは asc） |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |

### `request show`

受け取り用リンクを表示する。

```text
secure_hands request show <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

### `request create`

受け取り用リンクを作成する。URL を知っている人は誰でもファイルを送れる。

```text
secure_hands request create <title> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<title>` | リンクのページに出す題名（1〜200 文字） |

| オプション | 説明 |
| --- | --- |
| `--note=TEXT` | リンクのページに出す説明（2000 文字まで） |
| `--expires-in=D` | この時間の後に期限切れにする。整数の後に d、h、m を付ける。例: 14d |
| `--expires-at=T` | この時刻に期限切れにする。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の終わり）のどれか。時差を書かなければ、表示する日時と同じタイムゾーン |
| `--no-expiry` | 期限を付けない |
| `--max-files=N` | リンクが受け付けるファイルの数の上限（既定: 設定 `requests.max_files`） |
| `--unlimited-files` | ファイルの数を制限しない（管理者だけ） |
| `--max-file-size=SIZE` | リンクが受け付けるファイルの大きさの上限。例: 2GiB（既定: 設定 `requests.max_file_bytes`） |
| `--unlimited-file-size` | サイトの上限の大きさまで受け付ける（管理者だけ） |
| `--[no-]server-encryption` | 受け取ったファイルをサーバー側で暗号化する、またはしない（既定: サイトの方針） |
| `--[no-]e2e` | ファイルをエンドツーエンド暗号化で受け取る、または受け取らない（エンドツーエンド暗号化には `--remote` が必要） |
| `--password-file=FILE\|-` | リンクのアクセスパスワードを 1 行目に書いたファイル |
| `--owner=USER` | 新しいリンクの所有者。メールアドレスか ID（ローカルモードだけ） |
| `--shared` | 新しいリンクを共用にする |
| `--owner-group=GROUP` | 新しいリンクを所有するグループ。名前か ID |
| `--member=USER,...` | リンクのメンバー（メールアドレスか ID）。繰り返すかカンマで区切る |
| `--member-group=GROUP,...` | 所属者をリンクのメンバーにするグループ（名前か ID）。繰り返せる |

### `request edit`

リンクの題名、説明、期限、上限、暗号化、アクセスパスワードを変える。

```text
secure_hands request edit <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--title=TITLE` | 新しい題名 |
| `--note=TEXT` | 新しい説明（空にすると消える） |
| `--expires-in=D` | この時間の後に期限切れにする。整数の後に d、h、m を付ける。例: 14d |
| `--expires-at=T` | この時刻に期限切れにする。RFC 3339、YYYY-MM-DDTHH:MM、YYYY-MM-DD（その日の終わり）のどれか。時差を書かなければ、表示する日時と同じタイムゾーン |
| `--no-expiry` | 期限を付けない |
| `--max-files=N` | リンクが受け付けるファイルの数の上限（既定: 設定 `requests.max_files`） |
| `--unlimited-files` | ファイルの数を制限しない（管理者だけ） |
| `--max-file-size=SIZE` | リンクが受け付けるファイルの大きさの上限。例: 2GiB（既定: 設定 `requests.max_file_bytes`） |
| `--unlimited-file-size` | サイトの上限の大きさまで受け付ける（管理者だけ） |
| `--[no-]server-encryption` | これから受け取るファイルをサーバー側で暗号化する、またはしない |
| `--[no-]e2e` | これからファイルをエンドツーエンド暗号化で受け取る、または受け取らない（エンドツーエンド暗号化には `--remote` が必要） |
| `--password-file=FILE\|-` | 新しいアクセスパスワードを 1 行目に書いたファイル。進行中のアップロードは続く |
| `--no-password` | アクセスパスワードを外す |

### `request delete`

リンクを削除する。猶予期間のうちは元に戻せる。

```text
secure_hands request delete <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--received=delete\|move` | リンクで受け取ったファイルの扱い（受信ファイルがあるときは必須）。一緒に削除するか、リンクの無い受信ファイルとして自分（ローカルモードでは `--to-user` のユーザー）に移す |
| `--to-user=USER` | `--received move` で受信ファイルを引き継ぐユーザー（ローカルモードだけ。そこでは必須） |
| `--accept-e2e-loss` | 引き継ぐユーザーが読めないエンドツーエンド暗号化のファイルが、移した後に読めなくなることを承諾する |
| `-y, --yes` | 確認を求めない |

### `request restore`

猶予期間のうちに、削除したリンクを元に戻す。

```text
secure_hands request restore <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

### `request url`

リンクの URL を表示する。

```text
secure_hands request url <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

### `request regenerate-link`

リンクの URL を新しくする。古い URL は使えなくなる。

```text
secure_hands request regenerate-link <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

### `request reissue-links`

ユーザー、グループ、共用、またはすべてのリンクの URL を新しくする（ローカルモードだけ）。

```text
secure_hands request reissue-links [flags]
```

| オプション | 説明 |
| --- | --- |
| `--all` | すべてのリンク |
| `--shared` | 共用のリンク |
| `--user=USER` | このユーザーが所有するリンク（ユーザーのグループのものは除く）。メールアドレスか ID |
| `--group=GROUP` | このグループが所有するリンク。名前か ID |
| `-y, --yes` | 確認を求めない |

### `request files`

リンクで受け取ったファイルを一覧にする。

```text
secure_hands request files <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--q=TEXT` | 名前に含まれる語 |
| `--encryption=LIST,...` | この暗号化のファイルだけ。none、server、e2e、both（繰り返すかカンマで区切る） |
| `--type=LIST,...` | この種類のファイルだけ。image、video、audio、document、archive、other（繰り返すかカンマで区切る） |
| `--size-min=SIZE` | この大きさ以上のファイルだけ。例: 10MiB |
| `--size-max=SIZE` | この大きさ以下のファイルだけ |
| `--uploaded-from=DATE` | この日以降に受け取ったファイルだけ（YYYY-MM-DD） |
| `--uploaded-to=DATE` | この日以前に受け取ったファイルだけ（YYYY-MM-DD） |
| `--sort=KEY` | 並べ替えの項目。uploaded（受け取った時刻。既定）、name、size のどれか |
| `--order=asc\|desc` | 並び順（既定: uploaded は desc、ほかは asc） |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |
| `--e2e-names` | エンドツーエンド暗号化のファイルの名前とコメントを自分の鍵で開き、その名前も `--q` の検索の対象にする（リモートモードだけ） |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `request received`

リンクをまたいで受信ファイルを一覧にする。リンクが削除されたものも含む。

```text
secure_hands request received [flags]
```

| オプション | 説明 |
| --- | --- |
| `--request=ID` | このリンクで受け取ったファイルだけ |
| `--unlinked` | リンクの無い受信ファイルだけ（リンクの削除のときに残したもの） |
| `--owner-group=GROUP` | このグループの受信ファイルだけ（グループのリンクのものか、リンクの無いもの）。名前か ID |
| `--q=TEXT` | 名前に含まれる語 |
| `--encryption=LIST,...` | この暗号化のファイルだけ。none、server、e2e、both（繰り返すかカンマで区切る） |
| `--type=LIST,...` | この種類のファイルだけ。image、video、audio、document、archive、other（繰り返すかカンマで区切る） |
| `--size-min=SIZE` | この大きさ以上のファイルだけ。例: 10MiB |
| `--size-max=SIZE` | この大きさ以下のファイルだけ |
| `--uploaded-from=DATE` | この日以降に受け取ったファイルだけ（YYYY-MM-DD） |
| `--uploaded-to=DATE` | この日以前に受け取ったファイルだけ（YYYY-MM-DD） |
| `--sort=KEY` | 並べ替えの項目。uploaded（受け取った時刻。既定）、name、size のどれか |
| `--order=asc\|desc` | 並び順（既定: uploaded は desc、ほかは asc） |
| `--limit=N` | 1 ページの件数。1〜200（既定: 50） |
| `--cursor=C` | 前のページが表示した次のカーソルの続きから始める |
| `--with-total` | 件数も表示する |
| `--all-pages` | すべてのページを取得して 1 つの一覧にする |
| `--e2e-names` | エンドツーエンド暗号化のファイルの名前とコメントを自分の鍵で開き、その名前も `--q` の検索の対象にする（リモートモードだけ） |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `request zip`

リンクの受信ファイルを 1 つの ZIP にまとめてダウンロードする。

```text
secure_hands request zip --output=FILE <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--file=FILE_ID,...` | リンクのこの受信ファイルだけ（既定: すべて）。繰り返すかカンマで区切る |
| `-o, --output=FILE` | ZIP の書き込み先 |
| `--force` | 既存のファイルを置き換える |

### `request members`

リンクのメンバー（ユーザーとグループ）を足す、外す、または一覧にする。

```text
secure_hands request members <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--add=USER,...` | 足すユーザー（メールアドレスか ID）。繰り返すかカンマで区切る |
| `--remove=USER,...` | 外すユーザー（メールアドレスか ID）。繰り返すかカンマで区切る |
| `--add-group=GROUP,...` | 足すグループ（名前か ID）。繰り返せる。所属者がリンクのメンバーになる |
| `--remove-group=GROUP,...` | 外すグループ（名前か ID）。繰り返せる |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `request recipients`

リンクの E2E 鍵を受け取る人と、既に持っているかどうかを一覧にする。

```text
secure_hands request recipients <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

### `request share-keys`

リンクの E2E 鍵を、待っている人に配る（リモートモードだけ）。

```text
secure_hands request share-keys <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `request rekey`

リンクの E2E 鍵を新しく作る。それまでに受け取ったファイルの鍵は変わらない（リモートモードだけ）。

```text
secure_hands request rekey <id> ...
```

| 引数 | 説明 |
| --- | --- |
| `<id> ...` | リンクの ID |

### `request move-to-shared`

リンクを共用へ移す。

```text
secure_hands request move-to-shared <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |

| オプション | 説明 |
| --- | --- |
| `--accept-e2e-loss` | リンクのエンドツーエンド暗号化のファイルを、この後は誰も読めなくなることを承諾する |

### `request set-owner`

リンクの所有者をユーザーかグループに変える。

```text
secure_hands request set-owner <id> [<user>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | リンクの ID |
| `[<user>]` | 新しい所有者。メールアドレスか ID（または `--owner-group` を使う） |

| オプション | 説明 |
| --- | --- |
| `--owner-group=GROUP` | リンクをこのグループのものにする。名前か ID |
| `--accept-e2e-loss` | リンクのエンドツーエンド暗号化のファイルを、この後は誰も読めなくなることを承諾する |

### `request my-files`

自分がリンクに送ったファイルの一覧、ダウンロード、名前の変更、コメント、削除、復元を行う（`--remote` も API キーも要らない）。

```text
secure_hands request my-files --uploader-token-file=PATH <action> <url> [<id>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<action>` | 行う操作。ファイルの一覧（list）、または指定した ID のファイルのダウンロード、編集、削除、復元 |
| `<url>` | 受け取り用リンクの URL |
| `[<id>]` | ファイルの ID（一覧で分かる）。list 以外の操作で必要 |

| オプション | 説明 |
| --- | --- |
| `--uploader-token-file=PATH` | `file upload --to-request` が `--uploader-token-file` で書いたファイル |
| `--request-password-file=FILE\|-` | リンクのアクセスパスワードを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `-o, --output=PATH` | download の書き込み先。パスか既存のディレクトリ（既定: 現在のディレクトリに元の名前で書く） |
| `--force` | download で既存のファイルを置き換える |
| `--name=NAME` | edit で付ける新しい名前 |
| `--comment=TEXT` | edit で付ける新しいコメント（空にすると消える） |
| `--comment-file=FILE\|-` | edit で付ける新しいコメントを書いたファイル |
| `-y, --yes` | delete の確認を求めない |

## 未完了のアップロード

### `upload list`

自分の未完了のアップロードを一覧にする（リモートモードだけ）。

```text
secure_hands upload list
```

### `upload show`

未完了のアップロードを表示する（リモートモードだけ）。

```text
secure_hands upload show <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | アップロードの ID（`upload list` で分かる） |

### `upload abort`

未完了のアップロードを取り消す。ほかの端末で止まったものにも使える（リモートモードだけ）。

```text
secure_hands upload abort <id>
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | アップロードの ID（`upload list` で分かる） |

## 自分のアカウント

### `me show`

自分のアカウントを、グループ、実効権限、使用量とともに表示する。

```text
secure_hands me show
```

### `me update`

自分の表示名、言語、タイムゾーン、テーマ、一覧の表示を変える。`--chips` の値（6 個まで）は has_expiry、has_password、has_download_limit、expires_within_7d、e2e、server_encrypted、has_hotlink、not_downloaded、images。

```text
secure_hands me update [flags]
```

| オプション | 説明 |
| --- | --- |
| `--display-name=NAME` | 新しい表示名 |
| `--language=CODE` | 新しい言語 |
| `--timezone=ZONE` | 新しいタイムゾーン |
| `--theme=auto\|light\|dark` | 新しいテーマ |
| `--chips=LIST` | ファイルの一覧に出す絞り込みのボタン。カンマで区切る（空なら既定のもの。使える名前は上のとおり） |
| `--[no-]shortcuts` | ファイルの一覧のキーボードショートカットを有効か無効にする |

### `me password`

自分のパスワードを変える。

```text
secure_hands me password [flags]
```

| オプション | 説明 |
| --- | --- |
| `--current-password-file=FILE\|-` | 今のパスワードを 1 行目に書いたファイル（既定: 端末で尋ねる）。再認証も兼ねる |
| `--password-file=FILE\|-` | 新しいパスワードを 1 行目に書いたファイル（既定: 端末で 2 回尋ねる） |
| `--totp-code=CODE` | 2 段階認証のコード。再認証に使う |

### `me email change`

自分のメールアドレスの変更を申し込む。確認コードが新しいアドレスに届く。

```text
secure_hands me email change <address> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<address>` | 新しいメールアドレス |

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `me email verify`

新しいアドレスに届いたコードで、メールアドレスの変更を確定する。

```text
secure_hands me email verify [flags]
```

| オプション | 説明 |
| --- | --- |
| `--code=CODE` | 新しいアドレスに届いたメールの確認コード（既定: 端末で尋ねる） |

### `me email cancel`

確認待ちのメールアドレスの変更を取り消す。

```text
secure_hands me email cancel
```

### `me groups`

自分のグループを一覧にする。

```text
secure_hands me groups
```

### `me group-key`

グループの E2E 鍵を表示する。`--rekey` で新しい世代の鍵を作る。

```text
secure_hands me group-key <group> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<group>` | グループの名前か ID |

| オプション | 説明 |
| --- | --- |
| `--rekey` | 新しい世代の鍵を作り、E2E 鍵のあるすべての所属者に配る |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `me share-keys`

自分が持っているグループとリンクの E2E 鍵を、待っている所属者と受け取る人に配る。

```text
secure_hands me share-keys [flags]
```

| オプション | 説明 |
| --- | --- |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |

### `me e2e status`

自分の E2E 鍵を表示する。

```text
secure_hands me e2e status
```

### `me e2e init`

自分の E2E 鍵を作る。回復キーは一度だけ表示する。

```text
secure_hands me e2e init [flags]
```

| オプション | 説明 |
| --- | --- |
| `--passphrase-file=FILE\|-` | 新しいパスフレーズを 1 行目に書いたファイル（既定: 端末で 2 回尋ねる） |
| `--recovery-key-out=PATH` | 標準出力の代わりに、回復キーをこのファイルへ書く（自分だけが読める） |

### `me e2e change-passphrase`

自分の E2E 鍵のパスフレーズを変える。

```text
secure_hands me e2e change-passphrase [flags]
```

| オプション | 説明 |
| --- | --- |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |
| `--new-passphrase-file=FILE\|-` | 新しいパスフレーズを 1 行目に書いたファイル（既定: 端末で 2 回尋ねる） |

### `me e2e rotate-recovery-key`

新しい回復キーを発行する。前の回復キーは使えなくなる。

```text
secure_hands me e2e rotate-recovery-key [flags]
```

| オプション | 説明 |
| --- | --- |
| `--passphrase-file=FILE\|-` | 自分の E2E 鍵のパスフレーズを 1 行目に書いたファイル（既定: 端末で尋ねる） |
| `--recovery-key-file=FILE\|-` | 自分の E2E 鍵の回復キーを書いたファイル。パスフレーズの代わりに使う |
| `--recovery-key-out=PATH` | 標準出力の代わりに、新しい回復キーをこのファイルへ書く（自分だけが読める） |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `me e2e reset`

自分の E2E 鍵を破棄する。その鍵だけで開けたものは失われる。

```text
secure_hands me e2e reset [flags]
```

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | 確認を求めない |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `me sessions list`

自分のブラウザのセッションを一覧にする。

```text
secure_hands me sessions list
```

### `me sessions revoke`

ブラウザのセッションを 1 つ消す。`--all` ですべて消す（API キーは有効なまま）。

```text
secure_hands me sessions revoke [<id>] [flags]
```

| 引数 | 説明 |
| --- | --- |
| `[<id>]` | セッションの ID |

| オプション | 説明 |
| --- | --- |
| `--all` | 自分のアカウントのブラウザのセッションをすべて消す |
| `-y, --yes` | 確認を求めない |

### `me filters list`

ファイルの一覧の保存した条件を一覧にする。

```text
secure_hands me filters list
```

### `me filters save`

ファイルの一覧の条件を名前を付けて保存する（`file list --filter NAME` で使う）。

```text
secure_hands me filters save <name> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<name>` | 保存する条件の名前 |

| オプション | 説明 |
| --- | --- |
| `--q=TEXT` | 名前に含まれる語 |
| `--scope=all\|mine\|group\|shared\|others` | 対象のファイル。見えるものすべて（既定）、自分のもの、自分のグループのもの、共用のもの、他人のもの |
| `--owner-group=GROUP` | このグループのファイルだけ。名前か ID |
| `--owner=USER` | このユーザーのファイルだけ。メールアドレスか ID |
| `--uploaded-by=USER` | このユーザーがアップロードしたファイルだけ。メールアドレスか ID |
| `--[no-]has-expiry` | 有効期限のある（または無い）ファイルだけ |
| `--expires-within-days=N` | N 日以内に期限が切れるファイルだけ |
| `--[no-]has-password` | パスワードのある（または無い）ファイルだけ |
| `--[no-]has-download-limit` | ダウンロード回数の上限のある（または無い）ファイルだけ |
| `--[no-]has-hotlink` | ホットリンクのある（または無い）ファイルだけ |
| `--remaining-lte=N` | 残りのダウンロード回数が N 以下のファイルだけ |
| `--[no-]downloaded` | 1 回以上ダウンロードされた（または一度もされていない）ファイルだけ |
| `--[no-]inactive` | 長い間ダウンロードされていないファイルだけ（または、そうでないもの） |
| `--encryption=LIST,...` | この暗号化のファイルだけ。none、server、e2e、both（繰り返すかカンマで区切る） |
| `--type=LIST,...` | この種類のファイルだけ。image、video、audio、document、archive、other（繰り返すかカンマで区切る） |
| `--size-min=SIZE` | この大きさ以上のファイルだけ。例: 10MiB |
| `--size-max=SIZE` | この大きさ以下のファイルだけ |
| `--uploaded-from=DATE` | この日以降にアップロードしたファイルだけ（YYYY-MM-DD） |
| `--uploaded-to=DATE` | この日以前にアップロードしたファイルだけ（YYYY-MM-DD） |
| `--sort=KEY` | 並べ替えの項目。uploaded（既定）、expires、name、size、downloads のどれか |
| `--order=asc\|desc` | 並び順（既定: uploaded と downloads は desc、ほかは asc） |

### `me filters rename`

保存した条件の名前を変える。

```text
secure_hands me filters rename <filter> <name>
```

| 引数 | 説明 |
| --- | --- |
| `<filter>` | 保存した条件の名前か ID |
| `<name>` | 新しい名前 |

### `me filters delete`

保存した条件を削除する。

```text
secure_hands me filters delete <filter> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<filter>` | 保存した条件の名前か ID |

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | 確認を求めない |

### `me 2fa enable`

2 段階認証を有効にする。認証アプリにアカウントを追加し、アプリのコードを入力する。

```text
secure_hands me 2fa enable [flags]
```

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | 再認証に使う自分のパスワードのファイル（既定: 端末で尋ねる） |

### `me 2fa disable`

2 段階認証を解除する。サイトの方針で必須になっているときは解除できない。

```text
secure_hands me 2fa disable [flags]
```

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `me 2fa recovery-codes`

回復コードを新しいものに置き換える。

```text
secure_hands me 2fa recovery-codes [flags]
```

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

## 取り込んだ旧 URL のリンク

### `compat status`

取り込んだ旧 URL のリンクを転送しているかどうかを表示する（ローカルモードでは件数も表示する）。

```text
secure_hands compat status
```

### `compat enable`

取り込んだ旧 URL のリンクを、ファイルのページへ転送する（設定 `compat.enabled`）。

```text
secure_hands compat enable [flags]
```

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `compat disable`

取り込んだ旧 URL のリンクの転送をやめる。その URL は 404 になる。

```text
secure_hands compat disable [flags]
```

| オプション | 説明 |
| --- | --- |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `compat links`

取り込んだ旧 URL のリンクと、その転送先のファイルを一覧にする（ローカルモードだけ）。

```text
secure_hands compat links [flags]
```

| オプション | 説明 |
| --- | --- |
| `--kind=download\|hotlink` | この種類のリンクだけ |
| `--show-ids` | 旧 ID を省略せずに表示する（どれもファイルを開けるので、出力を共有しないこと） |

## 保存先

### `storage status`

保存先を、置いてあるファイルの数と大きさとともに一覧にする。

```text
secure_hands storage status
```

### `storage test`

何も保存せずに、保存先への接続を確かめる。

```text
secure_hands storage test [flags]
```

| オプション | 説明 |
| --- | --- |
| `--storage=local\|s3` | 新しいアップロードの保存先。local（データディレクトリの blobs）か s3（S3 互換ストレージ） |
| `--s3-endpoint=URL` | S3 サービスのエンドポイント。https の URL（http には `--s3-allow-http` が必要）。空なら AWS |
| `--s3-region=REGION` | バケットのリージョン（`--storage s3` では必須） |
| `--s3-bucket=BUCKET` | バケット（`--storage s3` では必須） |
| `--s3-prefix=PREFIX` | バケットの中で使うオブジェクトキーの接頭辞 |
| `--[no-]s3-path-style` | path-style の URL を使う（既定: `--s3-endpoint` があれば使い、AWS では使わない） |
| `--s3-access-key-id=ID` | アクセスキー ID。`--s3-secret-file` と一緒に指定する。両方省くと AWS の標準の資格情報を使う |
| `--s3-secret-file=FILE\|-` | シークレットアクセスキーを 1 行目に書いたファイル（- は標準入力） |
| `--s3-allow-http` | http のエンドポイントを許す（ストレージとの通信は暗号化されない） |
| `--s3-ca-file=FILE` | システムの認証局に加えて信頼する CA 証明書の PEM ファイル |
| `--s3-delivery=proxy\|redirect` | ダウンロードの配信方法。proxy（サーバーを経由。既定）か redirect（一部のダウンロードで署名付き URL を使う） |
| `--s3-checksum=when_required\|when_supported` | 要求のチェックサム。when_required（既定）か when_supported |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `storage set`

新しいアップロードの保存先を変える（S3 は先に接続を確かめる）。

```text
secure_hands storage set [flags]
```

| オプション | 説明 |
| --- | --- |
| `--storage=local\|s3` | 新しいアップロードの保存先。local（データディレクトリの blobs）か s3（S3 互換ストレージ） |
| `--s3-endpoint=URL` | S3 サービスのエンドポイント。https の URL（http には `--s3-allow-http` が必要）。空なら AWS |
| `--s3-region=REGION` | バケットのリージョン（`--storage s3` では必須） |
| `--s3-bucket=BUCKET` | バケット（`--storage s3` では必須） |
| `--s3-prefix=PREFIX` | バケットの中で使うオブジェクトキーの接頭辞 |
| `--[no-]s3-path-style` | path-style の URL を使う（既定: `--s3-endpoint` があれば使い、AWS では使わない） |
| `--s3-access-key-id=ID` | アクセスキー ID。`--s3-secret-file` と一緒に指定する。両方省くと AWS の標準の資格情報を使う |
| `--s3-secret-file=FILE\|-` | シークレットアクセスキーを 1 行目に書いたファイル（- は標準入力） |
| `--s3-allow-http` | http のエンドポイントを許す（ストレージとの通信は暗号化されない） |
| `--s3-ca-file=FILE` | システムの認証局に加えて信頼する CA 証明書の PEM ファイル |
| `--s3-delivery=proxy\|redirect` | ダウンロードの配信方法。proxy（サーバーを経由。既定）か redirect（一部のダウンロードで署名付き URL を使う） |
| `--s3-checksum=when_required\|when_supported` | 要求のチェックサム。when_required（既定）か when_supported |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |
| `--name=NAME` | 新しい S3 の保存先の名前（既定: `s3-<ID>`） |

### `storage update`

S3 の保存先のアクセスキーか設定を変える（先に接続を確かめる）。

```text
secure_hands storage update <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | 保存先の ID（`storage status` で分かる） |

| オプション | 説明 |
| --- | --- |
| `--s3-region=REGION` | バケットのリージョン |
| `--[no-]s3-path-style` | path-style の URL を使う |
| `--s3-access-key-id=ID` | アクセスキー ID |
| `--s3-secret-file=FILE\|-` | シークレットアクセスキーを 1 行目に書いたファイル（- は標準入力） |
| `--s3-standard-credentials` | アクセスキー ID とシークレットを消し、AWS の標準の資格情報を使う |
| `--s3-ca-file=FILE` | システムの認証局に加えて信頼する CA 証明書の PEM ファイル（空にすると使わない） |
| `--s3-delivery=proxy\|redirect` | ダウンロードの配信方法。proxy（サーバーを経由）か redirect（一部のダウンロードで署名付き URL を使う） |
| `--s3-checksum=when_required\|when_supported` | 要求のチェックサム |
| `--reauth-password-file=FILE\|-` | API キーの所有者のパスワードのファイル。リモートモードでの再認証に使う（既定: 端末で尋ねる） |
| `--totp-code=CODE` | API キーの所有者の 2 段階認証のコード。リモートモードでの再認証に使う |

### `storage encrypt-existing`

サーバー側暗号化をしていない保存済みのファイルを暗号化する（ローカルモードだけ）。

```text
secure_hands storage encrypt-existing [flags]
```

| オプション | 説明 |
| --- | --- |
| `--dry-run` | 暗号化する対象のファイルを数えるだけにする |

### `storage move`

保存済みのファイルを別の保存先へ移す。サーバーが動いていてもよい（ローカルモードだけ）。

```text
secure_hands storage move [flags]
```

| オプション | 説明 |
| --- | --- |
| `--to=ID` | 移す先の保存先の ID（既定: 新しいアップロードの保存先） |
| `--from=ID` | 移す元の保存先の ID（既定: 移す先を除くすべての保存先） |
| `--dry-run` | 移す対象のファイルを数えるだけにする |

### `storage delete`

何も置いていない保存先を削除する（ローカルモードだけ）。

```text
secure_hands storage delete <id> [flags]
```

| 引数 | 説明 |
| --- | --- |
| `<id>` | 保存先の ID（`storage status` で分かる） |

| オプション | 説明 |
| --- | --- |
| `-y, --yes` | 確認を求めない |

## 鍵ファイル

### `key rotate`

`secret.key` に新しい世代の鍵を足し、保存してある鍵と秘密をその鍵で暗号化し直す（サーバーを止めて使う。ローカルモードだけ）。

```text
secure_hands key rotate
```

## 保守

### `maintenance verify`

データベース、`secret.key`、保存先を互いに照らし合わせて調べる（ローカルモードだけ）。

```text
secure_hands maintenance verify [flags]
```

| オプション | 説明 |
| --- | --- |
| `--fix` | どこからも参照されていない実体と一時ファイルを消し、残っている S3 のマルチパートアップロードを中止し、検索用のファイル名を保存し直す |
| `--content` | 保存してあるすべての実体を読み、ダイジェストと比べる |

### `maintenance backup`

データベースをバックアップする。サーバーが動いていてもよい（ローカルモードだけ）。

```text
secure_hands maintenance backup [flags]
```

| オプション | 説明 |
| --- | --- |
| `-o, --output=PATH` | 作るファイル、またはその置き場所のディレクトリ（既定: データディレクトリの backups） |

## 版

### `version`

この実行ファイルの版を表示する（サーバーの版は `system info` で表示する）。

```text
secure_hands version [flags]
```

## ライセンス

### `licenses`

ライセンスの本文を表示する。

```text
secure_hands licenses [flags]
```

| オプション | 説明 |
| --- | --- |
| `--file=NAME` | 1 つの本文だけを出力する。license、notice、third-party のどれか |
