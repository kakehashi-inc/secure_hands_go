# SecureHands

[English](README.md)

## 1. システム概要

SecureHands は、ファイルを安全に受け渡すための、自分で運用するサーバーです。サーバー、コマンドラインのインターフェース（CLI）、Web 画面を 1 つの実行ファイルにまとめ、データ（SQLite の DB と鍵ファイル）はホストの 1 つのデータディレクトリに置きます。

主な機能は次のとおりです。

- `secure_hands setup` は、データディレクトリに新しいインストールと最初の管理者を作ります。公開 URL、公開のしかた、管理者のログイン ID とパスワードを質問し、すべての答えを引数で渡すこともできます。
- `secure_hands service start` は、Web 画面、API、ヘルスチェックの `/healthz` を 1 つのポートで配信します。HTTP か、証明書を指定すれば HTTPS（HTTP/2）で待ち受け、`https://example.org/share` のようなサブパスの下でも動きます。
- `service stop`、`service status`、`service reload` は、データディレクトリのローカルのソケットだけを通して動作中のサーバーに接続し、ネットワークは使いません。
- `user`、`group`、`apikey`、`system` のコマンドで、ユーザー、グループ、API キーを管理できます。サーバーのホストでデータディレクトリを直接使うほか、`--remote` を付けると、`secure_hands remote login` で保存した API キーで、ほかのホストから API を通して操作します。`me` のコマンドは、その API キーの持ち主のアカウントを扱います。
- ファイルはデータディレクトリか S3 互換ストレージに保存します。既定では、サーバーがアップロードごとに別の鍵で暗号化し、その鍵を `secret.key` で守ります。暗号化しないアップロードを許すか、暗号化を必須にするかは、サイトの暗号化の方針で決めます。Web 画面で、ユーザーはファイルをドラッグ＆ドロップ、選択、貼り付けでアップロードし（アップロードごとに期限とダウンロードの回数を指定）、自分、グループ、共用のどれかに置き、一覧を絞り込み・並べ替え・編集し、ダウンロードページ、直接のダウンロードのリンク、画像と動画のホットリンク、QR コードで共有できます。リンクを知っている人は、ダウンロードページから（パスワードがあれば入力して）ファイルをダウンロードできます。`file` のコマンドで、同じ操作をサーバーのホストで、または `--remote` を付けて行えます。未完了のアップロードを表示・取り消す `upload` のコマンドには `--remote` が必要です。
- 受け取り用リンクでは、URL を知っている人が、アカウントなしで（アクセスパスワードがあれば入力して）ファイルを送れます。作成を許されたユーザーは、題名、メモ、期限、受け付けるファイルの数と 1 ファイルの大きさの上限、所有者（自分、所属グループ、共用）と、受信ファイルを扱えるメンバーを決めます。受信ファイルは送信したファイルとは別に、リンクをまたいで、またはリンクごとに一覧でき、送った人は同じブラウザから名前とコメントの変更、ダウンロード、削除ができます。`request` のコマンドで、リンクと受信ファイルをサーバーのホストで、または `--remote` を付けて扱え、`file upload --to-request` と `request my-files` で、アカウントなしにリンクへファイルを送り、送ったファイルを扱えます。
- エンドツーエンド暗号化（E2E）: ファイルとその名前を、送る前にブラウザで（`--remote` を付けた CLI でも）暗号化でき、サーバーは中身を読めません。鍵はリンクの `#k=` の後ろにあってサーバーには送られず、リンクを知っている人はダウンロードページで復号します。ユーザーは、端末の外に出ないパスフレーズと回復キーで守る E2E 鍵を作れば、自分のファイルのリンクを別の端末でも表示し直せます。グループの鍵で、グループの所属者全員がグループの E2E のファイルを開けます。E2E の受け取り用リンクで受け取ったファイル（名前とコメントを含む）は、その所有者、メンバー、管理者、グループが開けます。E2E には HTTPS（またはローカルホスト）の公開 URL が必要です。守れない範囲は `Documents/システム仕様.md` にあります。
- `storage` のコマンドで、保存先の一覧、接続の確認、新しいアップロードの保存先の変更、S3 のアクセスキーと options の変更、サーバーを止めずに行う保存先の間のファイルの移動とサーバー側暗号化の無い既存のファイルの暗号化、何も残っていない保存先の削除を行えます。`key rotate` はサーバーを止めた状態で `secret.key` を新しい鍵に切り替えます。`maintenance verify` は DB、`secret.key`、保存した実体の整合を調べ、`maintenance backup` はサーバーを止めずに DB をコピーします。
- ほかのファイル共有システムのファイルは、`scripts/` 配下の移行スクリプト（リリースの zip には含まれない。手順は `Documents/` の移行手順書）で取り込め、取り込んだファイルの旧 URL は新しいページへ転送されます。
- 管理者は、サイトのすべての設定（上限、セキュリティ、ログの保持、メールの送信、サイト名、ログイン画面のお知らせ、フッターのリンク、ロゴなど）を、Web 画面の設定、API、`settings` のコマンドのどれからでも変えられます。CLI でしか変えられない設定はありません。状態の画面（`stats show`）でサーバーの状態を確かめ、ログの画面（`log`）で監査ログとアクセスログの一覧・絞り込み・出力、30 日より前の記録の削除、本人から求められた記録の検索・出力・匿名化・削除を行えます。
- 設定で SMTP サーバーを指定すると、パスワードの再設定のリンク、メールアドレスの変更の確認コード、パスワードとメールアドレスの変更の通知、2 段階認証の無効化とリセットとコードの誤りによるログインの停止の通知、テスト送信のメールを送ります。送るときだけ接続し、接続、待ち行列、常駐の処理を持ちません。
- サーバーは種類ごと・日ごとのログのファイルを自分で書き、待機中は裏で処理をしません。
- Web 画面で、ユーザーはログインし、パスワード、表示名、言語、タイムゾーン、テーマを変え、新しいアドレスに届く確認コードでメールアドレスを変え（メールを送れるとき）、忘れたパスワードをメールで再設定し（管理者が許したとき）、ほかのブラウザのセッションを終わらせ、自分の API キーを管理できます。管理者はユーザーとグループを管理できます。開いている画面は、変更があると自動で更新されます。
- 認証アプリ（TOTP）と 1 回だけ使える回復コードによる 2 段階認証で、ログインを守れます。管理者は、2 段階認証を管理者か全員に求めることができ、両方を失った人の 2 段階認証を Web 画面か `user reset-2fa` でリセットできます。
- Web 画面は OS のライト / ダークの設定（個人設定でテーマを選んだときはそのテーマ）に従い、15 言語で表示できます（日本語と英語以外は機械翻訳で、その旨を表示します）。

### 動作環境

ブラウザ: 主要ブラウザの最新の 2 版です。

| ブラウザ | 対応する版 |
| --- | --- |
| Chrome、Edge、Firefox（デスクトップ） | 最新の版と、その 1 つ前の版 |
| Safari（macOS） | 最新のメジャー版と、その 1 つ前のメジャー版 |
| iOS・iPadOS の Safari と、WebKit を使うほかのブラウザ | 最新のメジャー版と、その 1 つ前のメジャー版 |
| Android の Chrome | 最新の版と、その 1 つ前の版 |

Web 画面は Trusted Types（Chrome と Edge は 83、Firefox は 148、Safari は 26.0 以降）、`light-dark()`、Web Crypto、Service Worker、Web Locks を前提にしています。これ以外のブラウザと古い版、iOS・iPadOS で WebKit 以外のエンジンを使うブラウザは動作保証外です。利用は止めず、Web 画面を動かせないブラウザには最新のブラウザで開くよう案内を出します。

OS（サーバーと CLI。amd64 と arm64）:

| OS | 最低の版 |
| --- | --- |
| Linux | カーネル 3.2 |
| macOS | 13 Ventura |
| Windows | Windows 10 の 1903。Windows Server は、AF_UNIX のソケットと OS の ICU を同じく使える版 |

インストーラーとサービスの定義はありません。`secure_hands service start` を前面で動かし、常駐のさせ方はホスティングする人が選びます。Docker のイメージは用意していません。

### 実行

```bash
secure_hands setup
secure_hands service start
```

- データディレクトリの既定は、実行ファイルの隣の `data/` です。`--data-dir` でほかの場所を指定できます。ローカルのファイルシステムに置いてください。
- データディレクトリと `secret.key` は、SecureHands を動かすユーザーだけが使える状態にします。Linux と macOS ではディレクトリを 0700、鍵ファイルを 0600 にし、Windows では ACL でそのユーザー、SYSTEM、Administrators だけに限定します。緩い場合、サーバーとコマンドは起動せず、直すためのコマンドを表示します。自動では直しません。
- `secret.key` はインストールの鍵を持ちます。DB とは別の場所にバックアップしてください。鍵ファイルが無いと DB は使えず、暗号化したファイルと API キーも復元できません。既存のインストールのために新しい鍵を作ることはありません。
- サイトは HTTPS で公開してください（SecureHands に証明書を指定するか、リバースプロキシを使います）。平文の HTTP では、パスワードと Cookie が暗号化されずに送られ、HSTS も使えません。この場合、サーバーは起動時に警告を出します。
- ほかのホストからサイトを管理するときは、Web 画面で API キーを作り、`secure_hands remote login <公開 URL> --api-key-file <ファイル>` で保存して、`user`、`group`、`apikey`、`me`、`system`、`file`、`request`、`upload`、`storage`、`settings`、`stats`、`log`、`compat` のコマンドに `--remote` を付けます。受け取り用リンクへのファイルの送信（`file upload --to-request`）、送ったファイルの操作（`request my-files`）、忘れたパスワードの再設定（`password-reset`）には、`--remote` も API キーも要りません。
- アップロードは、既定で 8 MiB（`upload.chunk_bytes`。64 MiB まで）のチャンクに分けて送ります。サーバーの前にリバースプロキシを置くときは、要求の本文を少なくとも 1 チャンクの大きさまで受け付けるようにしてください。nginx と Apache の設定は `Documents/運用手順.md` にあります。
- 運用の手順（入手した zip の確かめ方と macOS の quarantine と Windows の `Unblock-File`、直接公開、nginx と Apache の例を含むリバースプロキシ、起動と停止、ほかのホストからの CLI、ログインの締め出しと fail2ban、バックアップ、記録の保持、鍵の切り替え、更新と切り戻し、S3 互換ストレージと保存先の間の移動、サーバー側暗号化、受け取り用リンク、エンドツーエンド暗号化、取り込んだリンクの転送、メールの送信（SMTP）と SPF・DKIM・DMARC、本人からの記録の請求、2 段階認証、セッションと API キーの一斉の失効とリンクの作り直しを含むインシデントへの対応）は `Documents/運用手順.md` にあります。

### プライバシーと法令

SecureHands は IP アドレスを記録します。既定では完全なアドレスを記録して 90 日で消し、ログの行は 365 日残します。記録の方式（完全、丸める、記録しない）と期間は設定で変えられ、ログのファイルには別の保持期間があります。認証のログ（`logs/auth/auth.log`。fail2ban などのツールが読む）には、記録の方式にかかわらず常にクライアントの完全な IP アドレスを書き、`logs.auth_file_days`（既定 90 日）のあいだ残します。管理者は、IP アドレス、ファイル、リンクで本人の記録を探して出力・匿名化・削除でき、削除したユーザーを匿名化できます。これらは DB の記録だけを変え、ログのファイルとバックアップは変えません。SecureHands のサイトを運用する人は、IP アドレスとメールアドレスの記録、保持の期間、本人からの請求への対応が、そのサイトに適用される法令に合っているかを確かめてください。

### セキュリティ

脆弱性は [SECURITY.md](SECURITY.md) のとおりに報告してください（GitHub の非公開の脆弱性報告だけを受け付けます）。

### ライセンス

SecureHands のライセンスは Apache License, Version 2.0 です（[LICENSE](LICENSE)。[NOTICE](NOTICE) も参照）。リリースに含まれる第三者のソフトウェアのライセンスは [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt) にあります。リリースの zip にはこの 3 つのファイルが入っており、`secure_hands licenses` で表示でき、サーバーは `<公開 URL>/legal/LICENSE.txt`、`/legal/NOTICE.txt`、`/legal/THIRD_PARTY_LICENSES.txt` で配信します。すべての画面の下部の「ライセンス」から開く `<公開 URL>/legal` には、著作権者、ライセンス、リリースに含まれる第三者のソフトウェアとそのライセンスを表示します。

### 貢献

貢献は Developer Certificate of Origin（DCO、https://developercertificate.org/ ）で受け付けます。すべてのコミットに sign-off（`git commit -s`）を付けてください。名前とメールアドレスの `Signed-off-by:` の行が付きます。貢献者のライセンス契約（CLA）はありません。

## 2. 開発者向けリファレンス

### アイコン生成

アイコンはプロジェクトのテンプレートのものをそのまま使います。`go test`（`dist_test.go`の`TestAppIconsMatchTemplate`）がSHA-256を確かめるので、アイコンを作り直したときはテストの値も更新します。

```bash
convert frontend/public/icons/app-icon-org.png -define icon:auto-resize=256,128,96,64,48,32,24,16 frontend/public/favicon.ico

convert frontend/public/icons/app-icon-org.png -resize 72x72   frontend/public/icons/icon-72x72.png
convert frontend/public/icons/app-icon-org.png -resize 96x96   frontend/public/icons/icon-96x96.png
convert frontend/public/icons/app-icon-org.png -resize 128x128 frontend/public/icons/icon-128x128.png
convert frontend/public/icons/app-icon-org.png -resize 144x144 frontend/public/icons/icon-144x144.png
convert frontend/public/icons/app-icon-org.png -resize 152x152 frontend/public/icons/icon-152x152.png
convert frontend/public/icons/app-icon-org.png -resize 192x192 frontend/public/icons/icon-192x192.png
convert frontend/public/icons/app-icon-org.png -resize 384x384 frontend/public/icons/icon-384x384.png
convert frontend/public/icons/app-icon-org.png -resize 512x512 frontend/public/icons/icon-512x512.png
convert frontend/public/icons/app-icon-org.png -resize 180x180 frontend/public/icons/apple-touch-icon.png
```

### Go 操作コマンド

デバッグモジュールの追加・更新

```bash
go install github.com/go-delve/delve/cmd/dlv@latest
```

モジュールの追加

```bash
go get <package-name>
```

モジュールの追加・ビルド

```bash
go install <package-name>
```

モジュールファイルの作成

```bash
go mod init <module-name>
```

モジュールのダウンロード（モジュール名を省略するとgo.modの全て）

```bash
go mod download <module-name>
```

モジュールの最適化（ソースとgo.modの双方向での一致）

```bash
go mod tidy
```

モジュールの最新化（go.mod の直接の依存ごとに `go get` を実行し、最後に整理する。`go get -u` は使わない）

```bash
go get <module>@latest
go mod tidy
```

Go バージョンの更新

```bash
go mod tidy --go=1.27.4
```

キャッシュのクリア

```bash
go clean --cache --testcache
```

### フロントエンド操作コマンド

依存パッケージのインストール（`yarn.lock`のとおりに入れる。依存を変えるときは`--immutable`を外す）

```bash
cd frontend
yarn install --immutable
```

ビルド（`frontend/dist`に出力。Goの`go:embed`が参照するため、`go build`や`go vet`の前に必要。ライセンスの表示の入力の`frontend/.license-report.json`も書く）

```bash
cd frontend
yarn build
```

型チェックとESLint

```bash
cd frontend
yarn lint
```

単体テスト（Vitest）

```bash
cd frontend
yarn test
```

整形（`src`、`e2e`、`plugins`、設定ファイル、`public`のスクリプト）

```bash
cd frontend
yarn format
```

Material Iconsフォントの配置（`node_modules`から`src/assets/fonts`へコピー）

```bash
cd frontend
yarn setup:fonts
```

開発用のサーバー（http://127.0.0.1:5173 。APIなどの要求は`127.0.0.1:8080`で動かしたサーバーへ中継する）

```bash
cd frontend
yarn dev
```

### 起動

```bash
go run . --data-dir ./data setup
go run . --data-dir ./data service start
```

http://localhost:8080 でWeb画面とAPIが開きます。`service stop` / `status` / `reload`は、どのOSでもデータディレクトリの`control.sock`（AF_UNIXのソケット）に接続します。実行時データ（DBファイルなど）は、リリース版の既定では実行ファイルと同じ場所の`data/`に作成されます。サーバーのログのファイルは、データディレクトリの`logs/<種類>/`に日ごとに書かれます。`go run`では`--data-dir`が必須です（省略すると終了コード2で止まります）。

最初のリリース（v0.1.0）のタグを付けるまでは`app/migrations/0001_init.sql`を直接書き換えます。0001が変わったらDBを消し、`setup`からやり直してください。

```bash
rm -rf ./data
go run . --data-dir ./data setup
```

### Lintとテスト

```bash
make lint
make test
```

`make lint`は`go vet`をLinux、Windows、macOS向けに実行し、続けてstaticcheck、govulncheck、modernc.org/libcの版の検査、ライセンスの検査（`go run ./tools/licensegen -check`）、ビルドした画面のURLの検査、`yarn lint`、`yarn npm audit`、`scripts/`のサブディレクトリにあるPythonのスクリプトの`ruff check`と`ruff format --check`を実行します。staticcheckとgovulncheckは、Makefileに書いた版を`go run`で、go.modのtoolchainでビルドして動かします。`make lint`にはproxy.golang.org、vuln.go.dev、npmのレジストリへの接続が必要です。`make test`は`go test ./...`、`yarn test`、それらのPythonのスクリプトのunittestのテストを実行します。Pythonとruffはスクリプトごとにそのディレクトリのvenv（`.venv`）にあればそれを使い（作り方はそのディレクトリで`python3 -m venv .venv`の後に`.venv/bin/pip install --require-hashes --only-binary=:all: -r requirements-dev.txt`）、無ければPATHの`python3`と`ruff`を使います。そのときの`python3`には`requirements.txt`のパッケージが必要です。requirementsの版とハッシュに従うのはvenvだけなので、CIなど、その版で確かめる場では先にvenvを作り、`make lint PY_VENV_ONLY=1`と`make test PY_VENV_ONLY=1`を実行します（venvが無ければ失敗します）。移行スクリプトのテストは、`go build`でサーバーをビルドして動かします。

ライセンスの検査は、リリース・テスト・フロントエンドのビルド・`scripts/`のPythonのスクリプトの依存に`tools/licensegen/approved.json`の審査済みのエントリ（Pythonのパッケージはrequirementsで固定した版のもの）が無いとき、許可していないライセンスを使うとき、ライセンスのファイルが変わったとき、依存のNOTICEが`NOTICE`に転記されていないとき、リリースのどの依存のNOTICEにも当たらない第三者の文が`NOTICE`にあるとき、`THIRD_PARTY_LICENSES.txt`が古いときに失敗します。依存を足したり更新したりしたら、次の手順で直します。

```bash
make licenses                                    # エントリが無い依存を表示して失敗する
go run ./tools/licensegen -print-entry <名前>     # ライセンスのファイルのハッシュ入りのエントリを表示する
# ライセンスを読んで確かめ、エントリを tools/licensegen/approved.json に加える
# （依存に NOTICE があれば、その原文を NOTICE の第三者の表示の前置きの段落の後に加える。
# Documents/システム仕様.md の 8.2）。その後:
make licenses                                    # THIRD_PARTY_LICENSES.txt を書き直す
```

`approved.json`、`NOTICE`、`THIRD_PARTY_LICENSES.txt`は同じコミットに入れます。

画面のE2Eテスト（Playwright）は、サーバーと`tools/smtpsink`をビルドし、サーバーをルート（メールをsmtpsinkに送り、パスワードの再設定を使える）、サブパス（`/share`。メールの送信なし）、パスワードの再設定を無効にしたルート（メールをsmtpsinkに送る）の3つの一時のインストールで起動して、Chromium、Firefox、WebKitで実行し、主な流れ（アップロード、ダウンロードページ、受け取り用リンクのページ）はPixel 7とiPhone 15の端末設定でも実行します。最初にブラウザを入れておきます。

```bash
cd frontend && yarn playwright install --with-deps
make e2e
```

Google Chromeでも実行するときは、`SECURE_HANDS_E2E_CHROME`に実行ファイルのパスを指定します（例 `SECURE_HANDS_E2E_CHROME=/opt/google/chrome/chrome make e2e`）。

1つの作業ツリーで同時に実行できる画面のE2Eテストは1つだけです。実行中にもう1つの`make e2e`を始めると、案内を出して止まります。サーバーはポート18080、18081、18082を使うので、2つの作業ツリーの画面のE2Eテストを同じマシンで同時に実行しないでください。

待機テスト（Linuxのみ、約13分）は、管理者を作り、メールを`tools/smtpsink`に送るようにしてサーバーを起動し、管理者でログインし、ファイルをアップロードし、そのダウンロードページを開いてダウンロードし、変更の通知を張って閉じ、テスト送信をし、ログアウトした後、10分間待機させ、CPU時間・ディスクへの書き込み・起床の回数・goroutineの数・次の期限と、SMTPへの接続が無いことを確かめます。サーバーの処理を足したり変えたりしたときと、リリースの前に実行します。

```bash
make idle-test
```

DBの負荷テスト（約1分）は、1つのプロセスで、混み合ったサーバーのDBの処理（100並列のチャンクのアップロード、100並列のダウンロード、10本の変更の通知、期限タイマー、ローカルモードのCLIの代わりの別の接続からの50件の書き込み）を60秒間続けます。`SQLITE_BUSY`かほかのDBのエラーが1件でもあれば失敗にし、待ち時間を出力します。DBの接続、トランザクション、索引を変えたときと、リリースの前に実行します。

```bash
make db-load-test
```

性能の簡易測定は、リリースの前に、リリースの版で動かしたサイトを、管理者のAPIキー（スコープ`files:read`、`files:write`、`files:delete`、`settings:read`）でAPIから測ります。10 GiBのファイルのアップロードとダウンロードの速度、1 GiBのファイルの50本の同時ダウンロードの合計の速度、メモリの最大、10万件のファイルの一覧の1ページ目の応答時間です（最初の実行は足りない小さなファイルを足すのに約45分かかり、次の実行のために残します）。値の表を出し、値では失敗にしません。要求の失敗、5xxの応答、アップロードと違うダウンロード、同時ダウンロードの後にサーバーのgoroutineの数が戻らないときだけ、終了コード1で終わります。最後の確認のために、`--`の後にサーバーの`service status --json`を出すコマンドを渡します。値は環境と一緒に記録します。手順は`Documents/システム仕様.md`の9.4です。

```bash
go run ./tools/perfcheck -url https://files.example.org -api-key-file ./key.txt \
  -- ssh files.example.org secure_hands --data-dir /srv/secure_hands/data service status --json
```

S3の結合テストは、127.0.0.1でhttpとhttpsで起動した[versitygw](https://github.com/versity/versitygw)に対して、S3の保存のすべての操作、接続の確認、`maintenance verify`のS3の検査を、チェックサムの方式の両方（`when_required`と`when_supported`）で実行します。versitygwはモジュールの依存に入れません。`make test-s3`がMakefileに書いた版を`go install`で`.tools/`に入れてから（初回はproxy.golang.orgへの接続が必要です）、テストを実行します。S3の保存を変えたときに実行します。

```bash
make test-s3
```

ほかのS3のサービス（AWS S3、Cloudflare R2など）に対して同じ操作を実行するときは、サービスを引数で指定します。接頭辞は、ほかに何も使っていないものにします（テストは書いたものをその下から消します）。AWSでは`-s3-endpoint`を省きます。

```bash
go test -tags s3integration -count=1 ./app/modules/storage/ -run IntegrationService -v -args \
  -s3-endpoint=https://<アカウントID>.r2.cloudflarestorage.com -s3-region=auto \
  -s3-bucket=<バケット> -s3-prefix=<接頭辞> \
  -s3-access-key-id=<アクセスキーID> -s3-secret-file=<1行目にシークレットを書いたファイル>
```

### 開発用のツール

`tools/`には、標準ライブラリだけで書いた恒久的な開発用のツールを置きます。

- `tools/licensegen`: `THIRD_PARTY_LICENSES.txt`を書き、依存のライセンスを検査する（`make licenses`、`make lint`）
- `tools/checksums`: `release/SHA256SUMS`を書く（`make pack`）
- `tools/perfcheck`: リリースの前に、動いているサイトの性能をAPIで測る（上記の性能の簡易測定）
- `tools/tzlistgen`: IANAのtzdataの配布物からタイムゾーンの一覧を作る
- `tools/smtpsink`: 受けたメールをディレクトリに保存するローカルのSMTPサーバー（画面のE2Eテストと待機テストで使う）

### ビルドやリリース方法

ビルド（フロントエンドもビルドする。go.modの`toolchain`の行と同じGoの版が必要）

```bash
make
```

リリース（ライセンスを検査し、`NOTICE`に`<COPYRIGHT HOLDER>`が残っていれば失敗する。6つのバイナリを`-trimpath`と`CGO_ENABLED=0`でビルドし、OSとアーキテクチャごとに、実行ファイル、`LICENSE`、`NOTICE`、`THIRD_PARTY_LICENSES.txt`を入れたzipを`release/`に作り、`release/SHA256SUMS`も書く。LinuxとmacOSでは`zip`コマンドが必要）

```bash
make pack
```

版はMakefileの`VERSION`（SemVer）で、gitのタグは`v<版>`です。

各リリースの前に、`Documents/システム仕様.md`の9.5の確認（すべての自動のテスト、OS・リバースプロキシ・S3のサービス・ブラウザの手動の確認、アクセシビリティの手動の確認、第三者のコードとの類似性検査）を行います。最初の一般公開の前には、そこに挙げた著作権者の名義、商標の調査、法令への適合の確認も済ませます。1.0.0は、これらの確認がすべて済み、日本語と英語の文言がそろったときに付けます。
