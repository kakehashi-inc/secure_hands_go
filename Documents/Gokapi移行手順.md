# Gokapi 移行手順 - SecureHands

Gokapi で公開していたファイルを SecureHands に移し、配った URL（旧 URL）をそのまま使えるようにする手順です。移行には `scripts/migrate_gokapi/migrate.py` を使います。

- 対応する移行元: Gokapi v2.2.4（タグ v2.2.4、コミット 9a4b289）。判定は版番号ではなく、config.json の `ConfigVersion` が 22、SQLite の DB の `user_version` が 14 であることで行います。
  - これより古い版のデータは、先に Gokapi を v2.2.4 に更新し、一度起動して正常に停止してから移します。
  - `ConfigVersion` が 23 以上か `user_version` が 15 以上のデータ（v2.2.4 より新しい版）には対応していません。
- 置き場所: このスクリプトは、AGENTS.md の「`scripts` のサブディレクトリには、配布物に含めない運用者用のスクリプトを恒久的に置く」という規則で `scripts/migrate_gokapi/` に置いています。リリースの zip には含まれません。リポジトリから取り出し、移行先のホストへ運んで手で実行します。
- SecureHands は Gokapi のプロジェクトとは提携していません。Gokapi の開発者がこのスクリプトや手順を作ったり確かめたりしたものではありません。
- スクリプトの性質
  - 移行元（Gokapi の config.json、DB、実体）には一切書き込みません。DB は読み取り専用で開き、実体はコピーするだけで、移行元の側に一時ファイルも作りません。読み取り専用でマウントしたデータも使えます。
  - 実行中にネットワークの通信を行いません。
  - 移行だけを行います（データの書き出しや取り込みの機能はありません）。
  - 既定では何も書き込まず、判別した場所、移行するファイル、移行しない理由、問題点を表示するだけです。`--apply` を付けたときだけ書き込みます。

## 1. 移すものと移さないもの

- 移すもの: Gokapi で公開ダウンロードできるファイル（実体、名前、期限、残りの回数、ダウンロードの回数、パスワード）と、その旧ダウンロード URL と旧ホットリンク URL の転送。
- 移したファイルは、所有者の無い共用のファイルになります。所有者を変えられるのは admin だけです。
- 移さないもの: 期限切れや残りの回数が 0 のファイル、削除待ちのファイル、受け取り用リンク（Gokapi のファイルリクエスト）で受信したファイル、E2E のファイル、S3 に置いたファイル、実体の無いファイル。Gokapi のユーザー、API キー、設定、ログも移しません。
- 中止の要因になるもの: Gokapi のサーバー側暗号化を使ったファイル（ほかの理由で移さないものを除く）。スクリプトは中身を読めないので、Gokapi で消すか、ダウンロードして SecureHands にアップロードし直してから実行します。
- 1 つの SecureHands のデータディレクトリに移せるのは、1 つの Gokapi のデータだけです（パスワードの照合に使う値が 1 つのため）。

## 2. 実行環境の準備

### 2.1 Python

- Python 3.11 以上と、その sqlite3 モジュールが使う SQLite 3.34.0 以上が要ります（満たさなければ終了コード 2）。版は `python3 -c "import sys, sqlite3; print(sys.version, sqlite3.sqlite_version)"`（Windows は `py -3 -c ...`）で確かめます。
- 入れ方の例
  - RHEL 9 系: `sudo dnf install python3.11`（または `python3.12`）。以下の `python3` は `python3.11` に読み替えます。
  - Ubuntu 22.04: 標準の Python は 3.10 なので、python.org の配布物か、deadsnakes PPA の `python3.11` と `python3.11-venv` を入れます。
  - Windows と macOS: python.org の配布物を入れます。Windows では `py -3` で起動できます。
- OS は限定しません。上の Python と、依存の wheel が動けば Linux、macOS、Windows のどれでも使えます。

### 2.2 venv と依存

- 依存は `cryptography`、`cffi`、`pycparser` だけで、`requirements.txt` に版とすべての wheel のハッシュを固定しています。ライセンスは Apache-2.0 OR BSD-3-Clause（cryptography）、MIT-0（cffi）、BSD-3-Clause（pycparser）です（審査の記録は 11 節）。
- ネットワークにつながるホストでは、`scripts/migrate_gokapi/` で次を実行します。

```sh
# Linux と macOS
python3 -m venv .venv
.venv/bin/pip install --require-hashes --only-binary=:all: -r requirements.txt
```

```bat
rem Windows
py -3 -m venv .venv
.venv\Scripts\pip install --require-hashes --only-binary=:all: -r requirements.txt
```

- ネットワークにつながらないホストには、別のホストで wheel を入手して持ち込みます。
  1. 移行先と同じ OS、CPU、Python の版のホストで `pip download --require-hashes --only-binary=:all: -r requirements.txt -d wheels` を実行します。違うホストで入手するときは、移行先に合わせて `--platform`（例 `manylinux_2_28_x86_64`、`win_amd64`、`macosx_11_0_arm64`）、`--python-version`（例 `3.11`）、`--implementation cp` を足します。
  2. `scripts/migrate_gokapi/` と `wheels/` を移行先のホストにコピーします。
  3. 移行先で venv を作り、`.venv/bin/pip install --require-hashes --only-binary=:all: --no-index --find-links wheels -r requirements.txt`（Windows は `.venv\Scripts\pip ...`）で入れます。ハッシュが合わない wheel は入りません。
- venv と wheel は移行が済んだら消してかまいません。SecureHands の動作には要りません。

### 2.3 実行するユーザー

- SecureHands を動かすユーザー（データディレクトリの所有者）で実行します。違うユーザーなら終了コード 3 で止まります。
  - Linux と macOS: `sudo -u <ユーザー> .venv/bin/python migrate.py ...` など。
  - Windows: そのユーザーでログオンするか、`runas /user:<ユーザー> "<venv のパス>\Scripts\python.exe <スクリプトのパス>\migrate.py ..."` を使います。
- Gokapi のデータのコピーは、このユーザーの所有にして、ほかのユーザーが読めないようにします（3 節）。config.json には `SaltFiles` などの秘密が、DB にはファイルのパスワードのハッシュ（SHA-1）と、それだけでファイルを開ける旧 ID が入っています。全員が読める権限（`chmod -R a+r` など）にはしないでください。

## 3. データを運ぶ手順

1. Gokapi を正常に停止します（`docker compose stop`、`docker stop <コンテナ>`、サービスの停止、前面で動かしているなら Ctrl+C）。停止の途中で強制終了すると、DB の `-wal` ファイルに書き込みが残ります。
2. config.json と、データディレクトリ全体（DB と、SHA1 の名前の実体）を SecureHands のホストへコピーします。Gokapi の作業ディレクトリごとコピーすると、場所の自動判別（4 節）がそのまま使えます。
   - コピー先は、先に SecureHands を動かすユーザーの所有で、そのユーザーだけが使えるディレクトリとして作ります。
     - Linux と macOS: `sudo install -d -m 0700 -o <ユーザー> /srv/gokapi-copy`。コピーの後に `sudo chown -R <ユーザー> /srv/gokapi-copy` と `sudo chmod -R go-rwx /srv/gokapi-copy` で、中身もそのユーザーだけのものにします。
     - Windows: SecureHands のデータディレクトリと同じ ACL（そのユーザー、SYSTEM、Administrators だけ）にします。`icacls D:\gokapi-copy /inheritance:r /grant:r "<ユーザー>:(OI)(CI)F" "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F"`
   - ホストの間は、通信を暗号化する方法で運びます。暗号化しない SMB、FTP、HTTP では運ばないでください。
     - Linux と macOS: SSH を使います。`rsync -a -e ssh <Gokapi のホスト>:/opt/gokapi/ /srv/gokapi-copy/` か `scp -rp <Gokapi のホスト>:/opt/gokapi/. /srv/gokapi-copy/`
     - Windows のホストから: 暗号化を求める SMB 3 の共有（共有の側で `Set-SmbShare -Name gokapi-copy -EncryptData $true`）にコピーします。`robocopy C:\gokapi \\<SecureHands のホスト>\gokapi-copy /E`。Windows の OpenSSH の `scp` も使えます。
   - 同じホストなら、コピーせずに読み取り専用でマウントしたものや、元の場所をそのまま指定してもかまいません。
3. DB の `-wal` ファイル（`gokapi.sqlite-wal` など）が無いか、大きさが 0 であることを確かめます（`ls -l`、Windows は `dir`）。大きさが 0 でなければ、Gokapi を起動してもう一度正常に停止し、コピーし直します。
4. SecureHands を停止し（`secure_hands service stop`）、`--apply` を付けずに実行して、表示を確かめます。SecureHands は setup が済んでいる必要があります。

```sh
.venv/bin/python migrate.py --gokapi /srv/gokapi-copy --data-dir /var/lib/secure_hands
```

```bat
.venv\Scripts\python migrate.py --gokapi D:\gokapi-copy --data-dir D:\secure_hands\data
```

5. 問題が無ければ、`--apply` を付けて同じように実行します。最初に DB のバックアップ（`<データディレクトリ>/backups/pre-import-<日時>-v<版>.db`。新しい 3 つを残す）を作ってから書き込みます。移すファイルが 1 つも無ければ（すべて移行済みか対象外）、`--apply` でもバックアップを作らず、DB に何も書かずに `nothing to migrate` で終わります（中断した移行が残した `tmp/import-*` の片付けだけを行います）。
6. SecureHands を起動し、旧 URL のホスト名とパスが SecureHands に届くように、DNS かリバースプロキシを切り替えます（5 節）。
7. 移したファイルを開けることを確かめるまで、Gokapi のデータは消さないでおきます。
8. 確かめが済んだら、SecureHands のホストに運んだコピーを消します（`rm -rf /srv/gokapi-copy`、Windows は `rmdir /s /q D:\gokapi-copy`）。SSD やコピーオンライトのファイルシステムでは上書きで消す方法が効かないので、ディスクの暗号化と併せて扱います。pre-import のバックアップにも取り込んだデータ（パスワードのハッシュと旧 ID）が入るので、データディレクトリと同じく扱い、要らなくなったら消します。

- 再実行: 移したファイルは旧 ID で記録しているので、もう一度実行しても重複しません。移した後に SecureHands で消したファイルも戻りません。途中で止まったときや、Gokapi に新しいファイルが増えたときは、同じ手順でもう一度実行します。

## 4. 場所の判別

- `--gokapi PATH` には、Gokapi を起動していたときの作業ディレクトリ（バイナリならその場所、Docker ならコンテナの `/app` に当たるホストのディレクトリ）を渡します。Gokapi は相対パスを作業ディレクトリから解決するためです。
- 判別の順
  1. 明示した引数（`--gokapi-config FILE`、`--gokapi-data DIR`、`--gokapi-db FILE`）を最優先にします。`--gokapi` と組み合わせられます。`--gokapi` を省くときは、`--gokapi-config` と `--gokapi-data` の両方が要ります。
  2. `<PATH>/config/config.json` があれば通常の配置です。データディレクトリは config.json の `DataDir`（絶対パスはそのまま、相対パスは PATH から）、空なら `<PATH>/data` です。
  3. 無ければ `<PATH>/gokapi-config/config.json` と `<PATH>/gokapi-data/` の配置（docker-compose の配置）です。config.json のパスをコンテナの中のパス（作業ディレクトリは `/app`）として読み、`/app/data/...` を `<PATH>/gokapi-data/...` に、`/app/config/...` を `<PATH>/gokapi-config/...` に置き換えます。それ以外の場所を指していれば、判別できないとして止まります（終了コード 2）。
- DB: `--gokapi-db` → config.json の `DatabaseUrl`（`sqlite://` の後のパス。`--gokapi-data` を指定したときは、そのディレクトリの中の同じ名前のファイル）→ `DatabaseUrl` が空なら `<データディレクトリ>/gokapi.sqlite`。`DatabaseUrl` が `redis://` なら Redis は対象外として止まります。
- `~` と環境変数は展開しません。シンボリックリンクはたどります。
- 結果は最初に表示します。各パスの後ろの括弧は決めた元です（`argument` 引数、`config DataDir`、`config DatabaseUrl`、`default` 既定の場所）。見つからないときは、その項目のパス、決めた元、問題（`not found`、`not a directory`、`permission denied`）を出すので、明示の引数で指定し直します。
- 明示の引数を使う場合: 環境変数（`GOKAPI_CONFIG_DIR`、`GOKAPI_CONFIG_FILE`）や起動の引数（`--config-dir`、`--config`）で config の場所を変えていたとき、Docker で `/app/config` と `/app/data` を上の配置と違う場所にマウントしていたとき、別のホストから一部だけ運んだとき。
- Docker の例（`docker run -v /srv/gk/cfg:/app/config -v /srv/gk/files:/app/data ...` で動かしていた場合）

```sh
.venv/bin/python migrate.py \
  --gokapi-config /srv/gk/cfg/config.json \
  --gokapi-data /srv/gk/files \
  --data-dir /var/lib/secure_hands
```

- SecureHands のデータディレクトリと Gokapi のディレクトリは、互いを含んではいけません（終了コード 2）。

## 5. 旧 URL を SecureHands に届ける

- SecureHands は、次の旧 URL のパスを、取り込んだファイルの新しいリンクへ 302 で転送します（公開 URL にサブパスがあれば、その下のパス）。転送は `secure_hands compat enable` と `compat disable` で切り替えられ、`--apply` で移したときに有効になります。
  - ダウンロードのページ: `/d?id=<ID>`、`/d/<ID>`、`/d/<ID>/<名前>`
  - 直接のダウンロード: `/downloadFile?id=<ID>`、`/dh/<ID>`、`/dh/<ID>/<名前>`
  - ホットリンク: `/h/<ID>`、`/hotlink/<ID>`
- Gokapi と同じホスト名で SecureHands を公開 URL のルート（サブパス無し）で動かすなら、DNS かリバースプロキシの転送先を SecureHands に切り替えるだけです。
- ホスト名やサブパスが変わるときは、旧ホストのリバースプロキシで上のパスを SecureHands の公開 URL の下へ転送します。例は、旧ホストが `files.example.org`、SecureHands の公開 URL が `https://example.org/share` の場合です（TLS の設定は省略）。
- nginx の例（`$request_uri` はクエリを含む）

```nginx
server {
    server_name files.example.org;
    location ~ ^/(d|dh|h|hotlink|downloadFile)(/|$) {
        return 302 https://example.org/share$request_uri;
    }
    location / {
        return 404;
    }
}
```

- Apache の例（mod_rewrite。クエリはそのまま付く）

```apache
<VirtualHost *:443>
    ServerName files.example.org
    RewriteEngine On
    RewriteRule "^/((d|dh|h|hotlink|downloadFile)(/.*)?)$" "https://example.org/share/$1" [R=302,L]
    RewriteRule "^" "-" [R=404,L]
</VirtualHost>
```

- 転送できない旧 URL（移さなかったファイル、消したファイル、作り直さなかったホットリンクなど）は、どれも同じ 404 になります。

## 6. 事前の確認と中止

`--apply` の有無にかかわらず、次の順に確かめ、最初の問題で止まります。止まったときは何も書き込みません。

| 確認 | 止まるとき | 終了コード |
| --- | --- | --- |
| 引数と環境 | 引数が足りない、Python が 3.11 未満、SQLite が 3.34.0 未満、cryptography が無い | 2 |
| 場所 | 判別できない（4 節）、SecureHands と Gokapi のディレクトリが互いを含む | 2 |
| 場所 | config.json を読めないか解釈できない、sqlite 以外、DB かデータディレクトリが無い | 3 |
| 実行するユーザー | SecureHands のデータディレクトリの所有者と違う | 3 |
| SecureHands の停止 | `secure_hands.lock` を取れない（`SecureHands is running`）。取れたのに `control.sock` が残っていれば WARN を出して続ける | 3 |
| SecureHands の正常な停止（`--apply` 無しの実行だけ） | DB の `secure_hands.db-wal` が空でない（SecureHands が正常に停止しなかった）。`--apply` 無しの実行は DB を変えずに読む（SQLite の immutable）ため、`-wal` の中身を読めず、読もうとすると共有メモリのファイル（`-shm`）を書いてしまうので止まる。SecureHands を起動して正常に停止（`secure_hands service start` の後に `service stop`）してから実行し直す。`--apply` を付けた実行は、SQLite の通常の手順で `-wal` を反映してから進む | 3 |
| SecureHands の setup | DB、setup の完了、公開 URL、`secret.key` との照合のどれかが無いか合わない | 3 |
| SecureHands の DB の版 | スクリプトが対応する版でない、書き込む列が無い | 3 |
| Gokapi のデータ | `ConfigVersion` が 22 でない、`user_version` が 14 でない、空でない `-wal` がある、表や列が無い | 3 |
| ファイル | サーバー側暗号化のファイルか、`Encryption` を読めないファイルがあり、ほかの理由で対象外にならない | 3 |
| パスワード | パスワード付きのファイルを移すのに `SaltFiles` が 20 バイト未満、または SecureHands に別の値が登録済み | 3 |
| 空き容量 | 空きが「コピーする実体の合計 ＋ SecureHands の DB の大きさ（バックアップの分）＋ `upload.min_free_bytes`（既定 1 GiB）」より少ない | 3 |

- ロックは終わるまで持ち続けるので、移行の途中で SecureHands が起動することもありません。
- 書き込みの途中の失敗: DB への書き込みに失敗したときは巻き戻し、コピーした実体を消して終了コード 5 です。実体のコピーやバックアップの作成に失敗したときは、同じく後片付けをして終了コード 6 です。どちらも DB は変わっていません。

## 7. ファイルとホットリンクの扱い

### 7.1 ファイルの分類

上から順に当てはめ、最初に当たった扱いにします。

| 扱い | 条件 | 表示の理由 |
| --- | --- | --- |
| 移行済み | 同じ旧 ID が登録済み | `already migrated` |
| 対象外 | 行の値の型が合わない | `unreadable row` |
| 対象外 | 受け取り用リンクで受信したファイル | `received through a file request` |
| 対象外 | 削除待ち | `pending deletion` |
| 対象外 | 期限切れか、残りの回数が 0 | `expired` |
| 対象外 | S3 に置いたファイル | `stored in S3` |
| 中止 | `Encryption` を読めない | `unreadable Encryption value` |
| 対象外 | E2E のファイル | `end-to-end encrypted` |
| 対象外 | 旧 ID が SecureHands の規則（1〜128 文字の `A-Z a-z 0-9 - . _ ~`。`.` と `..` を除く）に合わない | `legacy ID out of supported format` |
| 対象外 | パスワードが 40 桁の 16 進でない | `unknown password format` |
| 対象外 | 実体が無い（シンボリックリンクと Windows の再解析ポイントも含む） | `stored file missing` |
| 中止 | サーバー側暗号化 | `server-side encrypted` |
| 対象外 | 実体の大きさが `SizeBytes` と違う | `size does not match SizeBytes` |
| 移す | 上のどれにも当たらない | - |

### 7.2 書き込む値

- 名前: SecureHands のファイル名の規則（制御文字、双方向の制御文字、見えない区切り文字の除去、NFC への正規化、`/` と `\` の置き換え、前後の空白と末尾の `.` の除去、Windows の予約名、255 バイトの上限）で整えます。名前が変わった件数を表示します。
- 種類（content_type）: 実体の先頭 512 バイトの判定と拡張子から、アップロードと同じ規則で決めます。
- 期限: 無期限なら無し。それ以外は Gokapi の期限の 1 秒後（Gokapi は期限の秒まで有効で、SecureHands は期限の時刻より前だけ有効なため）。
- 残りの回数: 無制限なら無し。それ以外は Gokapi の残りの回数。
- ダウンロードの回数: Gokapi の回数（負の値は 0 にして件数を表示）。
- アップロードの日時: Gokapi のアップロードの日時。0 以下か移行の時刻より後なら移行の時刻にして件数を表示します。
- パスワード: Gokapi のパスワードのハッシュを、SecureHands の旧形式のハッシュに包んで登録します。受け取った人は同じパスワードで開けます（初めて開いたときに SecureHands の形式に置き換わります）。Gokapi の `SaltFiles` は SecureHands の設定に暗号化して保存します。
- 共有のリンク: 新しいトークンを作ります。旧ダウンロード URL はこのリンクへ転送します。
- 実体: SecureHands のローカルの保存先（`<データディレクトリ>/blobs/`）に、平文のまま新しい名前でコピーします。同じ内容の行は 1 回の実行の中で 1 つの実体を共有します。
- 監査のログに `legacy_links.import` を 1 行（移したファイル、実体、コピーしたバイト数、ホットリンク、作ったホットリンクのトークン、理由ごとの対象外の件数）を残します。

### 7.3 ホットリンク

- Gokapi のホットリンクは、SecureHands のホットリンクの条件を満たすものだけ作り直し、旧ホットリンク URL をそこへ転送します。条件を満たさないものは作らず、旧 URL は 404 になります。
- 作り直さない理由（表示の理由）
  - ファイルを移さない（`file not migrated`）
  - 旧 ID が規則に合わない（`legacy ID out of supported format`）
  - パスワード付き（`password protected`）
  - ホットリンクにできない形式（`unsupported format`。拡張子ごとの件数を表示する）。SecureHands のホットリンクは PNG、JPEG、GIF、WebP、BMP、ICO、AVIF の画像と MP4、WebM の動画だけです。
  - 拡張子は対象の形式だが、中身の判定と合わない（`content does not match the extension`）
  - 回数の制限がある動画（`video with a download limit`）
- 動画のホットリンクは、サイトの設定で動画を許可していなくても作ります。配信できるかは、要求のたびにサイトの設定で決まります。
- Gokapi の `FileMetaData.HotlinkId` と `Hotlinks` の表が食い違う行は、件数を WARN で出し、`Hotlinks` の表を使います。
- 作り直さなかったホットリンクを使い続けたいときは、ホットリンクにできる形式（PNG など）に変換し、パスワードや回数の制限を外してアップロードし直し、新しいホットリンクを配り直します。

## 8. データ対応表

確認した版: v2.2.4（9a4b289）

Gokapi の DB と config.json のうち、スクリプトが読むものだけを載せます。表に無い列とキーは読みません。

### 8.1 FileMetaData の表（ファイル 1 つに 1 行）

| 列 | 型 | 意味 | 空や 0 のときの扱い | 移す先 |
| --- | --- | --- | --- | --- |
| `Id` | テキスト | ダウンロードの ID（旧ダウンロード URL の ID） | テキストでなければ `unreadable row` | legacy_links（download）の legacy_id。大文字と小文字を変えない |
| `Name` | テキスト | アップロードしたときのファイル名 | 空なら `file`。UTF-8 でないバイトは 1 バイトごとに U+FFFD | files.name（7.2 で整える）、name_fold |
| `SHA1` | テキスト | 実体の SHA-1（16 進 40 桁の小文字）。実体のファイル名でもある | 40 桁の 16 進でなければ `stored file missing` | 実体を読む場所 `<DataDir>/<SHA1>`。SecureHands の DB には書かない |
| `ExpireAt` | 整数 | 期限（UNIX 秒）。この秒まで有効 | `UnlimitedTime` が 1 なら見ない | files.expires_at = `ExpireAt` + 1 |
| `SizeBytes` | 整数 | 実体の大きさ（バイト） | 実体の大きさと違えば `size does not match SizeBytes` | 照合だけ（files.size_bytes は実体の実際の大きさ） |
| `DownloadsRemaining` | 整数 | 残りのダウンロードの回数 | `UnlimitedDownloads` が 1 でなく 1 未満なら `expired` | files.downloads_remaining |
| `DownloadCount` | 整数 | ダウンロードされた回数 | 負なら 0 | files.download_count |
| `PasswordHash` | テキスト | パスワードのハッシュ。パスワードの後ろに `SaltFiles` をつないだ文字列の SHA-1 の 16 進 40 桁（小文字） | 空ならパスワード無し。40 桁の 16 進でなければ `unknown password format` | files.password_hash（旧形式で包む） |
| `HotlinkId` | テキスト | ホットリンクの ID | 照合だけに使う（7.3） | - |
| `AwsBucket` | テキスト | 実体を置いた S3 のバケット | 空ならローカルの実体。空でなければ `stored in S3` | - |
| `Encryption` | バイト列 | 暗号化の情報（Go の encoding/gob で符号化した構造体。8.3） | 空や読めない値は中止の要因 | - |
| `UnlimitedDownloads` | 整数 | 1 なら回数の制限が無い | 1 以外は制限あり | 1 なら files.downloads_remaining を NULL |
| `UnlimitedTime` | 整数 | 1 なら期限が無い | 1 以外は期限あり | 1 なら files.expires_at を NULL |
| `UploadDate` | 整数 | アップロードの日時（UNIX 秒） | 0 以下か移行の時刻より後なら移行の時刻 | files.created_at |
| `PendingDeletion` | 整数 | 0 以外なら削除待ち | 0 以外は `pending deletion` | - |
| `UploadRequestId` | テキスト | 受け取り用リンク（ファイルリクエスト）で受信したファイルなら、そのリンクの ID | 空でなければ `received through a file request` | - |

- 整数の列に整数でない値、`Id` にテキストでない値がある行は、`unreadable row` として対象外にします。
- 表に無い列（`Size`、`ContentType`、`UserId` など）は読みません。種類は実体から決め直し、移したファイルには所有者を付けません。

### 8.2 Hotlinks の表（ホットリンク 1 つに 1 行）

| 列 | 型 | 意味 | 空や 0 のときの扱い | 移す先 |
| --- | --- | --- | --- | --- |
| `Id` | テキスト | ホットリンクの ID（旧ホットリンク URL の ID） | 規則に合わなければ作り直さない | legacy_links（hotlink）の legacy_id |
| `FileId` | テキスト | ホットリンクのファイル（`FileMetaData.Id`） | 移すファイルに当たらなければ作り直さない | 作り直したファイルの files.hotlink_token |

### 8.3 Encryption の値（encoding/gob の構造体）

| フィールド | 型 | 意味 | 扱い |
| --- | --- | --- | --- |
| `IsEncrypted` | bool | 実体を暗号化している | 真で `IsEndToEndEncrypted` が偽ならサーバー側暗号化として中止の要因 |
| `IsEndToEndEncrypted` | bool | E2E で暗号化している | 真なら `end-to-end encrypted` |
| `DecryptionKey` | バイト列 | サーバー側暗号化の鍵 | 読まない |
| `Nonce` | バイト列 | サーバー側暗号化の nonce | 読まない |

- 値の無いフィールドは偽として扱います。値の型の定義がこの 4 つ以外のフィールドを持つとき（そのフィールドに値が無くても）、表と違う型のフィールドを持つとき、値の後ろに余分なデータがあるときは、読めない値として中止の要因にします。

### 8.4 config.json

| キー | 型 | 意味 | 空のときの扱い |
| --- | --- | --- | --- |
| `ConfigVersion` | 数 | config の版 | 22 でなければ中止 |
| `DataDir` | 文字列 | データディレクトリ（相対パスは作業ディレクトリから） | `data`（docker-compose の配置は `/app/data`） |
| `DatabaseUrl` | 文字列 | DB の場所。SQLite は `sqlite://<パス>` | `<データディレクトリ>/gokapi.sqlite`。`redis://` は対象外 |
| `Authentication.SaltFiles` | 文字列 | ファイルのパスワードのハッシュに加える値 | パスワード付きのファイルを移すときだけ使う。20 バイト未満なら中止（Gokapi は起動のたびに作り直すため、その値で作ったハッシュは無い） |

### 8.5 DB と実体のファイル

- DB は SQLite で、WAL で運用されます。正常に停止すると `-wal` は無くなるか空になります。`user_version` は 14 です。
- 実体は `<DataDir>/<SHA1>` の名前の通常のファイルで、ファイルの中身そのものです（サーバー側暗号化を使ったものを除く）。同じ内容のファイルは 1 つの実体を共有します。

## 9. 出力と終了コード

- 結果と状態は stdout、エラーと警告は stderr に出します。ログの行は `YYYY-MM-DD HH:MM:SS LEVEL message` で、文言は英語です。
- 既定の表示: 判別した場所、SecureHands のデータディレクトリ、ファイルごとの扱い（`migrate`、`done`、`skip`、`STOP`）、ホットリンクごとの扱い（`recreate`、`done`、`skip`）、件数の要約、移行の後に行う手順（`Next steps`）、最後に `Result:` の行。
- `-q`: 成功したときに結果の 1 行だけを出します（INFO のログは出さない）。
- `--json`: 場所、ファイル、ホットリンク、要約、手順、警告、結果、エラー、終了コードを 1 つの JSON で stdout に出します（INFO のログは出さず、警告とエラーは stderr にも JSON の行で出す）。
- 旧 ID は URL そのものがファイルを開く権限になるので、既定では先頭の数文字（最大 4 文字で ID の半分まで）の後を `…` にして伏せます。`--show-ids` で全体を出します。画面の共有や記録に残すときは付けないでください。

| 終了コード | 意味 |
| --- | --- |
| 0 | 正常（`--apply` 無しで表示だけ行った場合と、移すものが無い場合を含む） |
| 2 | 引数か環境の不備（場所を判別できないときを含む） |
| 3 | 前提が成り立たないか、中止の要因がある（空き容量の不足を含む） |
| 5 | 書き込みに失敗して巻き戻した（DB は変わっていない） |
| 6 | ファイルの読み書きに失敗して巻き戻した（バックアップを作れなかったときを含む。DB は変わっていない） |

## 10. 移行の後に行うこと

- 短い旧 ID: 10 文字未満の旧ダウンロード ID があれば、件数と最短の長さを WARN で出します。短い ID は総当たりで当てられやすいので、新しいリンク（ファイルの共有のリンク）を配り直し、旧 URL が要らなくなったら `secure_hands compat disable` で転送を止めます。`secure_hands compat links` で取り込んだリンクを、`compat status` で件数を確かめられます。
- S3 で運用している場合: 移したファイルは、新規アップロードの保存先が S3 でも、常にローカルの保存先に置きます（ローカルに空き容量が要ります）。移行の後に `secure_hands storage move` を実行して S3 へ移します。サーバーの稼働中に実行でき、止めても続きから処理します。
- サーバー側暗号化のポリシーが `optional_on`（既定）か `required` の場合: 移したファイルは平文で入るので、移行の直後に `secure_hands storage encrypt-existing` を実行します（必須の手順です）。サーバーの稼働中に実行でき、止めても続きから処理します。
- この 2 つは、必要なときに `Next steps` に表示します。
- 異常終了の後: コピーの途中の一時ディレクトリ（`tmp/import-*`）は次の実行が消します。DB に記録されなかった実体は `secure_hands maintenance verify` が報告し、`--fix` で消せます。
- 名前の比べる形（name_fold）は Python の Unicode のデータで計算します。Python と SecureHands で Unicode の版が違うと、片方の版にしか無い文字を含む名前だけ結果が違うことがあります。`secure_hands maintenance verify --fix` が計算し直します。

## 11. スクリプトの保守

- 構成: `migrate.py`（本体。標準ライブラリと cryptography だけを使う）、`requirements.txt`（実行の依存）、`requirements-dev.txt`（それに ruff を足した開発の依存）、`pyproject.toml`（ruff の設定）、`tests/`。
- テストと lint（`scripts/migrate_gokapi/` で実行）

```sh
python3 -m venv .venv
.venv/bin/pip install --require-hashes --only-binary=:all: -r requirements-dev.txt
.venv/bin/python -m unittest discover
.venv/bin/ruff check .
.venv/bin/ruff format --check .
```

- リポジトリのルートの `make lint` と `make test` も、同じ ruff の検査とテストを実行します（venv があればその Python と ruff、無ければ PATH の `python3` と `ruff`。`python3` には `requirements.txt` のパッケージが要ります）。PATH の道具は requirements の版とハッシュに縛られないので、CI など固定した版で確かめる場では、上の手順で venv を作ってから `make lint PY_VENV_ONLY=1` と `make test PY_VENV_ONLY=1` を実行します（venv が無ければ失敗します）。
- 依存のライセンスの審査の記録は、SecureHands のほかの依存と同じ `tools/licensegen/approved.json` にあります（ecosystem `pypi`。`cryptography`、`cffi`、`pycparser` は scope `script`、`ruff` は scope `build`。審査した版を `version` に記録）。`make lint` のライセンスの検査が、requirements の各パッケージに同じ版のエントリがあり、禁止のライセンスでないことを確かめます。
- テストは毎回、テストの中で合成のデータを作ります。Gokapi の DB は、8 節の表に載せた列だけを持つ自前の最小の表（`tests/support.py` の `SOURCE_DDL`）に `user_version` 14 を付けて作り、config.json も 8.4 節のキーだけを持たせます。SecureHands の DB は、結合テストのほかはリポジトリの `app/migrations` の SQL から作ります（Go のビルドは要りません）。
- 結合テスト（`tests/test_server_integration.py`）は、リポジトリから `go build` で SecureHands を一時ディレクトリにビルドし、`setup --no-admin` で作ったデータディレクトリへ合成の Gokapi から `--apply` で移行してから `service start` で起動し、旧 URL の 302 と転送先、旧形式のパスワードでの解錠とダウンロードと Argon2id への置き換え、回数の制限、`compat disable` と `compat enable`、見つからない旧 URL の 404 がそろうこと、サーバーの稼働中に移行が止まること、スクリプトのロックを持つ間にサーバーが起動しないことを確かめます。`go` が PATH に無いときと `frontend/dist` が無いとき（`make frontend` で作る）は skip します。Gokapi を動かして作った DB や実データはコミットしません。Gokapi の CREATE 文や SQL 文は写しません。
- SecureHands の Go の実装と同じ結果になることを、共通のテストベクタ（`testdata/sanitize_vectors.json`、`testdata/token_vectors.json`、`testdata/legacy_password_vectors.json`）で確かめます。
- `tests/test_repository_naming.py` は、Gokapi の名前が `scripts/migrate_gokapi/` とこの手順書の外に無いことを確かめます（リポジトリが追跡しているファイルと、無視されていない追跡前のファイルの、内容とパス名）。
- `Encryption` のテスト値の作り直し: `tests/gobfixture/main.go` は 8.3 節のフィールド名だけを持つ自前の型と、拒む型（余分なフィールドを持つ型、`DecryptionKey` が bool の型）を Go の encoding/gob で符号化し、16 進の JSON を出します。リポジトリのルートで `go run scripts/migrate_gokapi/tests/gobfixture/main.go` を実行し、8.3 節の型の値の出力を `tests/support.py` の `GOB_TYPE_HEX`（型の定義の部分。どの値も同じ）と `GOB_HEX`（値ごとの続き）に、拒む型の値の出力を `GOB_INVALID_HEX`（型の定義を含む全体）に写します。
- 依存の版を上げるとき: `requirements.txt` と `requirements-dev.txt` の版と、PyPI に公開されているすべての wheel の `--hash=sha256:` を書き換え、新しい venv で `pip install --require-hashes --only-binary=:all:` が通ることと、テストと lint が通ることを確かめます。新しい版の wheel のライセンス（メタデータの `License-Expression` とライセンスのファイル）を読み直し、`tools/licensegen/approved.json` のエントリの `license`、`version`、`reviewed` を直します（直さなければ `make lint` が失敗します）。
- 対応する Gokapi の版を変えるとき: 先に、その版のタグで確かめた事実でこの手順書の 8 節を書き直し（冒頭の確認した版も変える）、それに合わせてスクリプトの `SOURCE_CONFIG_VERSION`、`SOURCE_USER_VERSION`、読む列とテストの表を直します。
- SecureHands の DB の版が上がるとき: スクリプトが書く表と列（`TARGET_COLUMNS`）を確かめ、変わらなければ対応する版の集合（`SUPPORTED_SCHEMA_VERSIONS`）に新しい版を足します。
