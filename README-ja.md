# SecureHands

[English](README.md)

## 1. システム概要

SecureHands は、メールに添付できない大きなファイルや、人に見られたくないファイルを、安全に受け渡すためのサーバーです。自社や自宅のサーバーに置いて使うので、ファイルを外部のサービスに預けずに済みます。

相手に必要なのはブラウザだけです。アカウントの登録もアプリのインストールも要りません。

### できること

**ファイルを送る**

- ドラッグ＆ドロップでアップロードし、リンクか QR コードを相手に伝えるだけで渡せます。
- リンクには、期限、ダウンロードできる回数、パスワードを付けられます。
- 画像と動画は、Web ページなどに直接貼れるリンクも作れます。

**ファイルを受け取る**

- 「受け取り用リンク」を作って伝えると、相手はそのページからファイルを送れます。
- 受け付ける期限、ファイルの数、大きさを決められます。

**安全に保つ**

- ファイルは暗号化して保存します。
- エンドツーエンド暗号化を選ぶと、ファイルは送る人のブラウザで暗号化され、サーバーからも中身を読めません。
- 認証アプリを使う 2 段階認証で、ログインを守れます。

**チームで使う**

- ユーザーとグループを作り、ファイルや受け取り用リンクをグループや全員で共有できます。
- だれがいつ何をしたかを、ログで確かめられます。
- 画面は日本語、英語など 15 言語で表示でき、ライトとダークのテーマを選べます（日本語と英語以外は機械翻訳です）。

### 動作環境

| 使う人 | 必要なもの |
| --- | --- |
| ファイルを送る人、受け取る人 | Chrome、Edge、Firefox、Safari の最新版か、その 1 つ前の版（スマートフォンとタブレットも可） |
| サーバーを用意する人 | Linux、macOS 13 以降、Windows 10（1903）以降のどれか。Intel / AMD（amd64）と ARM（arm64）に対応 |

データベースなどのソフトウェアを別に用意する必要はありません。

### はじめかた

まず手元のパソコンで試す手順です。

1. [配布ページ](https://github.com/kakehashi-inc/secure_hands_go/releases)から、お使いの OS に合う zip を入手して展開します。
2. 展開したフォルダーでターミナルを開き、初期設定を行います。

   ```bash
   ./secure_hands setup
   ```

   質問には次のように答えます。ここに無い質問は、Enter キーだけで進めて構いません。

   | 質問 | 答え |
   | --- | --- |
   | Public URL（サイトの URL） | `http://localhost:9680` |
   | Exposure（公開のしかた） | `proxy`（このパソコンからだけ開ける状態になります） |
   | Administrator login ID（管理者のログイン ID） | ご自分のメールアドレス |
   | Administrator password（管理者のパスワード） | 好きなパスワード（確認のため 2 回） |

3. サーバーを起動します。

   ```bash
   ./secure_hands service start
   ```

4. ブラウザで http://localhost:9680 を開き、決めたログイン ID とパスワードでログインします。

止めるときは、起動したターミナルで Ctrl+C を押します。Windows では `./secure_hands` の代わりに `.\secure_hands.exe` と入力します。

### 使い方

- **ファイルを送る**: 「ファイル」の画面にファイルをドラッグ＆ドロップし、期限や回数を決めてアップロードします。できたリンクを相手に伝えます。
- **ファイルを受け取る**: 「受け取り用リンク」でリンクを作り、相手に伝えます。届いたファイルは「ファイル」の画面の「受信」に並びます。
- **使う人を増やす**: 管理者のメニューの「ユーザー」と「グループ」で追加します。
- **サイトの設定を変える**: 管理者のメニューの「設定」で、サイト名、ロゴ、容量の上限、メールの送信などを変えられます。

同じ操作はコマンドでもできます。`./secure_hands --help` で一覧を表示します。

### ほかの人に公開する前に

- **HTTPS で公開してください。** HTTP のままでは、パスワードやファイルが暗号化されずに送られます。エンドツーエンド暗号化も HTTPS でだけ使えます。
- **`secret.key` をバックアップしてください。** 実行ファイルの隣の `data` フォルダーにできる鍵のファイルです。なくすと、保存したファイルを元に戻せません。ほかのデータとは別の場所に保管します。
- **IP アドレスの記録を利用者に知らせてください。** 不正な利用を調べるため、アクセスした人の IP アドレスを記録します。記録のしかたと残す日数は「設定」で変えられます。

### くわしい説明

- [セットアップ手順](Documents/setup-guide-ja.md)
- [コマンドリファレンス](Documents/command-reference-ja.md)
- [API リファレンス](Documents/api-reference-ja.md)

### ライセンス

[Apache License 2.0](LICENSE) で公開しています。同梱するソフトウェアのライセンスは [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt) にあります。

## 2. 開発者向けリファレンス

### アイコン生成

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

モジュールの最新化

```bash
go get -u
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

依存パッケージのインストール

```bash
cd frontend
yarn install
```

ビルド（`frontend/dist`に出力。Goの`go:embed`が参照するため、`go build`や`go vet`の前に必要）

```bash
cd frontend
yarn build
```

型チェック

```bash
cd frontend
yarn lint
```

整形（`src`配下）

```bash
cd frontend
yarn format
```

Material Iconsフォントの配置（`node_modules`から`src/assets/fonts`へコピー）

```bash
cd frontend
yarn setup:fonts
```

### 起動

```bash
go run . --data-dir ./data service start
```

http://localhost:9680 でWeb画面が開きます。実行時データ（DBファイルなど）は`--data-dir`の場所に作成されます。

### Lintとテスト

```bash
make lint
make test
```

### ビルドやリリース方法

ビルド（事前に`cd frontend && yarn build`が必要）

```bash
go build
```

リリース

```bash
make
```
