# セットアップ手順 - SecureHands

SecureHands のサーバーを用意し、起動してログインするまでの手順です。

## 1. 用意するもの

- **OS**: Linux、macOS 13 以降、Windows 10（1903）以降のどれか。Intel / AMD（amd64）か ARM（arm64）。
- **メモリ**: 1 GiB 以上を勧めます。
- **ディスク**: ローカルのディスク。データは NFS などのネットワークドライブには置けません。
- **公開 URL**: 利用者がブラウザで開く URL。例: `https://files.example.org`
- **HTTPS の証明書**: サーバーを直接公開するときは、証明書と秘密鍵のファイル（PEM）を用意します。リバースプロキシを使うときは、プロキシに設定します。

データベースなどのソフトウェアは要りません。

## 2. 実行ファイルを置く

1. [配布ページ](https://github.com/kakehashi-inc/secure_hands_go/releases)から、OS に合う `secure_hands_<版>_<os>_<arch>.zip` と `SHA256SUMS` を入手します。
2. zip が壊れていないことを確かめます。表示された値が、`SHA256SUMS` の同じファイル名の行と一致すれば問題ありません。

   | OS | コマンド |
   | --- | --- |
   | Linux | `sha256sum <zip のファイル>` |
   | macOS | `shasum -a 256 <zip のファイル>` |
   | Windows（PowerShell） | `Get-FileHash -Algorithm SHA256 <zip のファイル>` |

3. サーバーを動かすユーザーが書き込めるフォルダーに展開します。データは、実行ファイルの隣の `data` フォルダーに保存されます。

macOS と Windows では、ブラウザで入手した実行ファイルの起動が止められることがあります。その場合は、展開したフォルダーで次のコマンドを実行します。

- macOS: `xattr -d com.apple.quarantine secure_hands`
- Windows（PowerShell）: `Unblock-File .\secure_hands.exe`

以下の例は Linux と macOS のものです。Windows では `./secure_hands` を `.\secure_hands.exe` に読み替えてください。

## 3. 初期設定をする

サーバーを動かすユーザーで実行します。

```bash
./secure_hands setup
```

質問に順に答えます。`[ ]` の中は既定値で、Enter キーだけで選べます。

| 質問 | 答え |
| --- | --- |
| Public URL | 公開 URL |
| Exposure | 公開のしかた。リバースプロキシの後ろに置くなら `proxy`、サーバーを直接公開するなら `direct` |
| Listen address / Port | 待ち受けるアドレスとポート。既定は、`proxy` が `127.0.0.1`、`direct` が `0.0.0.0` で、ポートはどちらも `8080` |
| Trusted proxies | リバースプロキシのアドレス（`proxy` のときだけ）。プロキシが同じサーバーにあれば既定のまま |
| TLS certificate / key | 証明書と秘密鍵のファイル（`direct` のときだけ） |
| Site name | 画面に出すサイトの名前 |
| Default language / time zone | 新しいユーザーの言語とタイムゾーン |
| Storage of new uploads | ファイルの保存先。`local`（このサーバー）か `s3`（S3 互換ストレージ） |
| Server-side encryption policy | サーバー側暗号化の方針 |
| End-to-end encryption policy | エンドツーエンド暗号化の方針（公開 URL が HTTPS のときだけ） |
| Create the first administrator? | 最初の管理者を作るか。続けて、メールアドレス（ログイン ID）、表示名、パスワード、言語、タイムゾーンに答える |

暗号化の方針は、`disabled`（使わない）、`optional_off`（選べる。既定はオフ）、`optional_on`（選べる。既定はオン）、`required`（必ず使う）から選びます。

### 質問に答えずに設定する

すべての答えはオプションでも渡せます。パスワードは、1 行目に書いたファイルで渡します。このファイルは、終わったら消してください。

リバースプロキシの後ろに置く場合:

```bash
./secure_hands setup --public-url https://files.example.org --exposure proxy \
  --admin-email admin@example.org --admin-password-file ./admin-password.txt
```

サーバーを直接公開する場合:

```bash
./secure_hands setup --public-url https://files.example.org:8443 --exposure direct --port 8443 \
  --tls-cert ./fullchain.pem --tls-key ./privkey.pem \
  --admin-email admin@example.org --admin-password-file ./admin-password.txt
```

すべてのオプションは[コマンドリファレンス](command-reference-ja.md#セットアップ)にあります。

### データの置き場所

データを別の場所に置くときは、`setup` にも、その後のどのコマンドにも、同じ `--data-dir <フォルダー>` を付けます。

`setup` を終えると、データのフォルダーに `secret.key` ができます。**このファイルをすぐにバックアップし、ほかのデータとは別の場所に保管してください。** なくすと、暗号化したファイルなどを元に戻せません。

## 4. リバースプロキシを設定する

公開のしかたに `proxy` を選んだときだけ必要です。プロキシを次のように設定します。

- HTTPS で受け、`http://127.0.0.1:8080`（待ち受けるアドレスとポート）へ転送する。
- URL のパスを書き換えずに転送する。
- `Host` ヘッダーを元のまま渡し、接続元の IP アドレスを `X-Forwarded-For` ヘッダーに付ける。
- 64 MiB までの要求の本文を受け付ける。
- 応答を 130 秒より長く待つ。
- `<公開 URL>/api/v1/events` の応答を溜めずに流す。画面の更新の通知に使います。

## 5. 起動する

```bash
./secure_hands service start
```

サーバーはこのターミナルで動き続けます。別のターミナルで `./secure_hands service status` を実行すると、状態を確かめられます。

ブラウザで公開 URL を開き、管理者のログイン ID とパスワードでログインできれば、セットアップは完了です。

止めるときは、起動したターミナルで Ctrl+C を押すか、別のターミナルで `./secure_hands service stop` を実行します。

### 常に動かす

systemd や supervisor などから起動して、常に動かすこともできます。実行するコマンドは `secure_hands service start` で、フォアグラウンドで動きます。終了の合図は SIGTERM で、進行中の処理を終えてから止まるため、停止を待つ時間は 40 秒以上にしてください。

## 6. 設定を変える

サイトの名前、容量の上限、メールの送信などは、起動した後に管理者のメニューの「設定」で変えられます。

公開 URL、待ち受けるアドレスとポート、証明書などを変えるときは、サーバーを止めてから `./secure_hands setup` をもう一度実行し、起動し直します。
