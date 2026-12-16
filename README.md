# SecureHands

[日本語](README-ja.md)

## 1. System overview

SecureHands is a self-hosted server for exchanging files securely. The server, the command line interface (CLI) and the web interface are one executable, and the data (an SQLite database and a key file) stays in one data directory on the host.

Features:

- `secure_hands setup` creates an installation in the data directory and its first administrator, asking for the public URL, how the server is reached and the administrator's login, or taking every answer from arguments.
- `secure_hands service start` serves the web interface, the API and the `/healthz` health check on one port, over HTTP or, with a certificate, over HTTPS (HTTP/2), also under a sub-path such as `https://example.org/share`.
- `service stop`, `service status` and `service reload` reach the running server only through a local socket in the data directory, never over the network.
- The `user`, `group`, `apikey` and `system` commands manage users, groups and API keys, either directly on the data directory of the server's host or, with `--remote`, from another machine through the API with an API key saved by `secure_hands remote login`. The `me` commands manage the account of that API key.
- Files are stored in the data directory or in an S3-compatible storage. By default the server encrypts each upload with its own key, protected by `secret.key`; the site's encryption policy decides whether an upload may go without this encryption or must use it. In the web interface, users upload files by drag and drop, by choosing them or by pasting, with an expiry and a download limit for each upload, keep them personally, for a group or in the shared area, filter, sort and edit the list, and share a download page, a direct download link, a hotlink for images and videos, or a QR code. Anyone with the link downloads the file from the download page, after entering its password when it has one. The `file` commands do the same from the command line, on the server's host or with `--remote`; the `upload` commands, which show and cancel your unfinished uploads, need `--remote`.
- File request links let anyone who knows the link send files without an account, after entering its access password when it has one. Users allowed to create them choose a title, a note, an expiry, how many files the link accepts and how large each may be, the owner (themselves, one of their groups or the shared area) and members who may handle the received files. Received files are listed apart from the files you send, across links or per link, and the person who sent them can rename, comment on, download and delete them from the same browser. The `request` commands manage the links and their received files on the server's host or with `--remote`, and `file upload --to-request` and `request my-files` send and handle files through a link without an account.
- End-to-end encryption (E2E): files and their names can be encrypted in the browser, or by the CLI with `--remote`, before they are sent, so that the server cannot read them. The key travels in the link after `#k=` and is never sent to the server; anyone with the link decrypts the file in the download page. Each user can create an E2E key, protected by a passphrase and a recovery key that never leave the device, to show the links of their files again on another device. Group keys let every member of a group open the E2E files of the group, and the files received through an E2E file request link (names and comments included) can be opened by its owner, members, administrators and groups. E2E needs a public URL served over HTTPS (or on the local host); what it cannot protect is described in `Documents/システム仕様.md`.
- The `storage` commands list the storages, check one and choose where new uploads go, change the access key or options of an S3 storage, move stored files from one storage to another and encrypt files stored without server-side encryption while the server runs, and delete storages that hold nothing. `key rotate` switches `secret.key` to a new key while the server is stopped. `maintenance verify` checks the database, `secret.key` and the stored files against each other, and `maintenance backup` copies the database while the server runs.
- Files of another file sharing system can be imported with a migration script in `scripts/` (not part of the release archives; the migration guide is in `Documents/`), and the old links of the imported files then redirect to their new pages.
- Administrators change every setting of the site (limits, security, log retention, the mail server, the site name, the sign-in notice, the footer links and a logo, among others) in the settings pages of the web interface, through the API or with the `settings` command; no setting can be changed by the command line only. The status page (`stats show`) shows the state of the server, and the logs page (`log`) lists, filters and exports the audit and access logs, deletes records older than 30 days, and finds, exports, anonymizes or deletes the records of a person who asks for them.
- With an SMTP server set in the settings, the server sends password reset links, the verification codes of email address changes, notices of changed passwords and addresses, of two-factor authentication turned off or reset and of sign-ins stopped after wrong codes, and test emails. It connects only to send and keeps no connection, queue or background worker.
- The server writes its own log files per kind and per day, and does no background work while idle.
- In the web interface, users sign in, change their password, display name, language, time zone and theme, change their email address with a code sent to the new address (when a mail server is set), reset a forgotten password by email (when the administrators allow it), end their other browser sessions and manage their API keys, and administrators manage users and groups. Open pages update by themselves when something changes.
- Two-factor authentication with an authenticator app (TOTP) and one-time recovery codes protects the sign-in; administrators can require it of administrators or of everyone, and reset it for a user who lost both, in the web interface or with `user reset-2fa`.
- The web interface follows the light or dark appearance of the operating system (or the theme chosen in the personal settings) and is available in 15 languages (languages other than Japanese and English are machine translated and say so).

### Supported environment

Browsers: the latest two versions of the major browsers.

| Browser | Supported versions |
| --- | --- |
| Chrome, Edge, Firefox (desktop) | the latest version and the one before it |
| Safari (macOS) | the latest major version and the one before it |
| Safari and other WebKit browsers on iOS and iPadOS | the latest major version and the one before it |
| Chrome on Android | the latest version and the one before it |

The web interface relies on Trusted Types (Chrome and Edge 83, Firefox 148, Safari 26.0 or later), `light-dark()`, Web Crypto, Service Worker and Web Locks. Other browsers and older versions, and browsers on iOS and iPadOS that use an engine other than WebKit, are not supported; they are not blocked, and a browser that cannot run the web interface shows a message asking for a current browser.

Operating systems (server and CLI, amd64 and arm64):

| OS | Minimum version |
| --- | --- |
| Linux | kernel 3.2 |
| macOS | 13 Ventura |
| Windows | Windows 10 version 1903, and Windows Server versions that also provide AF_UNIX sockets and the system ICU |

There is no installer and no service definition: run `secure_hands service start` in the foreground with the process manager of your choice. Docker images are not provided.

### Running

```bash
secure_hands setup
secure_hands service start
```

- The data directory defaults to `data/` next to the executable; `--data-dir` selects another one. It must be on a local file system.
- The data directory and `secret.key` must be accessible only to the user that runs SecureHands. On Linux and macOS the directory must have mode 0700 and the key file 0600; on Windows their ACL must grant access only to that user, SYSTEM and Administrators. When the permissions are looser, the server and the commands refuse to start and print the command that fixes them; nothing is changed automatically.
- `secret.key` holds the keys of the installation. Back it up separately from the database: a database cannot be used without its key file, encrypted files and API keys cannot be recovered without it, and a new key is never created for an existing installation.
- Serve the site over HTTPS, either with a certificate in SecureHands or behind a reverse proxy. Over plain HTTP, passwords and cookies are sent unencrypted and HSTS is off; the server prints a warning at start.
- To manage the site from another machine, create an API key in the web interface, save it with `secure_hands remote login <public URL> --api-key-file <file>`, and add `--remote` to the `user`, `group`, `apikey`, `me`, `system`, `file`, `request`, `upload`, `storage`, `settings`, `stats`, `log` and `compat` commands. Sending files to a file request link (`file upload --to-request`), handling the files you sent (`request my-files`) and resetting a forgotten password (`password-reset`) need neither `--remote` nor an API key.
- Uploads are sent in chunks of 8 MiB by default (`upload.chunk_bytes`, up to 64 MiB). A reverse proxy in front of the server must accept request bodies of at least one chunk; `Documents/運用手順.md` shows the settings for nginx and Apache.
- Operating procedures (verifying a downloaded archive, including the macOS quarantine and `Unblock-File` on Windows, direct exposure, reverse proxies with nginx and Apache examples, start and stop, the command line from another machine, sign-in lockouts and fail2ban, backups, log retention, key rotation, updates and rollback, S3 storages and moving files between storages, server-side encryption, file request links, end-to-end encryption, the redirects of imported links, sending email (SMTP) with SPF, DKIM and DMARC, requests from people about their records, two-factor authentication, incident response with the commands that revoke sessions and API keys and reissue links all at once) are in `Documents/運用手順.md`.

### Privacy and legal

SecureHands records IP addresses: by default the full address, cleared after 90 days, while log records are kept for 365 days. The mode (full, truncated or none) and the periods are settings, and log files have retention periods of their own. The authentication log (`logs/auth/auth.log`, used by tools such as fail2ban) always records the full client IP address regardless of the recording mode, and is kept for `logs.auth_file_days` (default 90 days). Administrators can find, export, anonymize or delete the records of a person by IP address, file or link, and anonymize deleted users; these change the database only, not the log files or backups. Whoever runs a SecureHands site must check that the recording of IP addresses and e-mail addresses, the retention periods, and the handling of requests from the people concerned comply with the laws that apply to that site.

### Security

Report vulnerabilities as described in [SECURITY.md](SECURITY.md) (GitHub private vulnerability reporting only).

### License

SecureHands is licensed under the Apache License, Version 2.0 ([LICENSE](LICENSE)); see also [NOTICE](NOTICE). The licenses of the third-party software in the release are in [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt). Every release archive contains these three files, `secure_hands licenses` prints them, and the server serves them at `<public URL>/legal/LICENSE.txt`, `/legal/NOTICE.txt` and `/legal/THIRD_PARTY_LICENSES.txt`. The Licenses link at the bottom of every page opens `<public URL>/legal`, which shows the copyright holder, the license and every third-party component of the release with its license.

### Contributing

Contributions are accepted under the Developer Certificate of Origin (DCO, https://developercertificate.org/): sign off every commit (`git commit -s`), which adds a `Signed-off-by:` line with your name and e-mail address. There is no contributor license agreement.

## 2. Developer reference

### Generating the icons

The icons are those of the project template, unchanged; `go test` (`TestAppIconsMatchTemplate` in `dist_test.go`) checks their SHA-256, so update its values together with new icons.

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

### Go commands

Add or update the debugger

```bash
go install github.com/go-delve/delve/cmd/dlv@latest
```

Add a module

```bash
go get <package-name>
```

Add and build a module

```bash
go install <package-name>
```

Create the module file

```bash
go mod init <module-name>
```

Download modules (without a module name, every module of go.mod)

```bash
go mod download <module-name>
```

Tidy the modules (make the sources and go.mod agree)

```bash
go mod tidy
```

Update the modules to their latest versions (run `go get` for each direct dependency of go.mod, then tidy; `go get -u` is not used)

```bash
go get <module>@latest
go mod tidy
```

Update the Go version

```bash
go mod tidy --go=1.27.4
```

Clear the caches

```bash
go clean --cache --testcache
```

### Frontend commands

Install the dependencies (exactly as `yarn.lock` says; leave out `--immutable` to change dependencies)

```bash
cd frontend
yarn install --immutable
```

Build (writes `frontend/dist`, which the Go `go:embed` needs before `go build` or `go vet`, and `frontend/.license-report.json`, the input of the license notices)

```bash
cd frontend
yarn build
```

Type check and ESLint

```bash
cd frontend
yarn lint
```

Unit tests (Vitest)

```bash
cd frontend
yarn test
```

Format (`src`, `e2e`, `plugins`, the configuration files and the scripts of `public`)

```bash
cd frontend
yarn format
```

Copy the Material Icons fonts (from `node_modules` to `src/assets/fonts`)

```bash
cd frontend
yarn setup:fonts
```

Development server (http://127.0.0.1:5173; API and other server requests go to a server running on `127.0.0.1:8080`)

```bash
cd frontend
yarn dev
```

### Starting

```bash
go run . --data-dir ./data setup
go run . --data-dir ./data service start
```

The web interface and the API open at http://localhost:8080. `service stop`, `status` and `reload` connect, on every OS, to the `control.sock` (an AF_UNIX socket) in the data directory. In a release build, the runtime data (the database and so on) is created in `data/` next to the executable by default. The server writes its log files per day to `logs/<kind>/` in the data directory. With `go run`, `--data-dir` is required (without it the command stops with exit code 2).

Until the first release (v0.1.0) is tagged, `app/migrations/0001_init.sql` is edited in place. When 0001 changes, delete the database and run `setup` again:

```bash
rm -rf ./data
go run . --data-dir ./data setup
```

### Lint and tests

```bash
make lint
make test
```

`make lint` runs `go vet` for Linux, Windows and macOS, then staticcheck, govulncheck, the check of the modernc.org/libc version, the license check (`go run ./tools/licensegen -check`), the check of absolute URLs in the built web interface, `yarn lint`, `yarn npm audit`, and `ruff check` and `ruff format --check` on the Python scripts in the subdirectories of `scripts/`. staticcheck and govulncheck run with `go run` at the versions in the Makefile, built with the toolchain of go.mod. `make lint` needs access to proxy.golang.org, vuln.go.dev and the npm registry. `make test` runs `go test ./...`, `yarn test` and the unittest tests of those Python scripts. For each of them, the Python and ruff of its `.venv` are used when it has one (`python3 -m venv .venv`, then `.venv/bin/pip install --require-hashes --only-binary=:all: -r requirements-dev.txt` in its directory), and otherwise `python3` and `ruff` from PATH; `python3` then needs the packages of its `requirements.txt`. Only the venv pins the versions and hashes of the requirements files, so CI and other checks that must use exactly those versions create the venv first and run `make lint PY_VENV_ONLY=1` and `make test PY_VENV_ONLY=1`, which fail without a venv. The tests of the migration script build the server with `go build` and run it.

The license check fails when a dependency of the release, the tests, the frontend build or the Python scripts in `scripts/` has no reviewed entry in `tools/licensegen/approved.json` (for a Python package, one for the version that its requirements file pins), uses a license that is not allowed, has license files that changed, or has a NOTICE that `NOTICE` does not reproduce, when `NOTICE` has third-party text that no NOTICE of the release accounts for, and when `THIRD_PARTY_LICENSES.txt` is out of date. After adding or updating a dependency:

```bash
make licenses                                    # shows the dependencies that lack an entry
go run ./tools/licensegen -print-entry <name>    # prints an entry with the hashes of its license files
# review the license, add the entry to tools/licensegen/approved.json
# (and the dependency's NOTICE to NOTICE, after the paragraph that
# introduces the third-party notices; see Documents/システム仕様.md 8.2), then:
make licenses                                    # rewrites THIRD_PARTY_LICENSES.txt
```

Commit `approved.json`, `NOTICE` and `THIRD_PARTY_LICENSES.txt` together.

The browser tests (Playwright) build the server and `tools/smtpsink`, start the server in three temporary installations, at the root (sending its mail to smtpsink, with password reset), under the sub-path `/share` (without a mail server) and at the root with password reset turned off (sending its mail to smtpsink), and run in Chromium, Firefox and WebKit, with the main flows (upload, download page and file request link page) also on the Pixel 7 and iPhone 15 device settings. Install the browsers first:

```bash
cd frontend && yarn playwright install --with-deps
make e2e
```

To include Google Chrome, set `SECURE_HANDS_E2E_CHROME` to its executable (for example `SECURE_HANDS_E2E_CHROME=/opt/google/chrome/chrome make e2e`).

Only one browser test run can use a working tree at a time: a second `make e2e` stops with a message while the first one runs. The servers use the ports 18080, 18081 and 18082, so do not run the browser tests of two working trees on one machine at the same time.

The idle test (Linux only, about 13 minutes) sets up a server with an administrator and its mail sent to `tools/smtpsink`, starts it, signs the administrator in, uploads a file, opens its download page and downloads it, opens and closes the event stream, sends a test email and signs out, then leaves it idle for 10 minutes and checks its CPU time, disk writes, wake-ups, goroutines, next deadline and that it opens no SMTP connection. Run it after adding or changing server work, and before a release.

```bash
make idle-test
```

The database load test (about 1 minute) runs in one process, for 60 seconds, the database work of a busy server: 100 parallel chunk uploads, 100 parallel downloads, 10 event streams, the expiry timer and 50 writes from a second connection standing for the command line in local mode. It fails on any `SQLITE_BUSY` or other database error and prints the waits. Run it after changing the database connection, the transactions or the indexes, and before a release.

```bash
make db-load-test
```

The performance check measures a running site built from the release before a release, through its API with an administrator's API key (scopes `files:read`, `files:write`, `files:delete` and `settings:read`): the upload and download speed of a 10 GiB file, the total speed of 50 parallel downloads of a 1 GiB file, the largest memory use, and the response time of the first page of the file list with 100,000 files (the first run uploads the missing small files, which takes about 45 minutes, and leaves them for the next run). It prints a table of the values, which pass or fail nothing, and exits with 1 only when a request fails, the server answers 5xx, a download differs from the upload, or the server's goroutines do not return after the parallel downloads. The arguments after `--` print `service status --json` of the server for that last check. Record the values with the environment; `Documents/システム仕様.md` 9.4 describes the procedure.

```bash
go run ./tools/perfcheck -url https://files.example.org -api-key-file ./key.txt \
  -- ssh files.example.org secure_hands --data-dir /srv/secure_hands/data service status --json
```

The S3 integration test runs every S3 operation of the storage, the connection check and the S3 checks of `maintenance verify` against [versitygw](https://github.com/versity/versitygw) started on 127.0.0.1 over http and https, with both checksum modes (`when_required` and `when_supported`). versitygw is not a module dependency: `make test-s3` installs the version in the Makefile into `.tools/` with `go install` (this needs access to proxy.golang.org once) and then runs the test. Run it after changing the S3 storage.

```bash
make test-s3
```

To run the same operations against another S3 service (AWS S3, Cloudflare R2 and others), give the service with flags. Use a prefix that nothing else uses: the test deletes what it writes below it. `-s3-endpoint` is left out for AWS.

```bash
go test -tags s3integration -count=1 ./app/modules/storage/ -run IntegrationService -v -args \
  -s3-endpoint=https://<account id>.r2.cloudflarestorage.com -s3-region=auto \
  -s3-bucket=<bucket> -s3-prefix=<prefix> \
  -s3-access-key-id=<access key ID> -s3-secret-file=<file with the secret on its first line>
```

### Developer tools

The `tools/` directory holds permanent developer tools written with the standard library only:

- `tools/licensegen`: writes `THIRD_PARTY_LICENSES.txt` and checks the licenses of the dependencies (`make licenses`, `make lint`).
- `tools/checksums`: writes `release/SHA256SUMS` (`make pack`).
- `tools/perfcheck`: measures a running site through its API before a release (the performance check above).
- `tools/tzlistgen`: generates the list of time zones from an IANA tzdata archive.
- `tools/smtpsink`: a local SMTP server that saves the messages it receives to a directory, for the browser tests and the idle test.

### Building and releasing

Build (also builds the frontend; requires the Go version of the `toolchain` line of go.mod)

```bash
make
```

Release (checks the licenses, fails while `NOTICE` still contains `<COPYRIGHT HOLDER>`, builds the six binaries with `-trimpath` and `CGO_ENABLED=0` and writes one zip per OS and architecture to `release/`, each with the executable, `LICENSE`, `NOTICE` and `THIRD_PARTY_LICENSES.txt`, plus `release/SHA256SUMS`; on Linux and macOS it needs the `zip` command)

```bash
make pack
```

The version is `VERSION` in the Makefile (SemVer); the git tag is `v<version>`.

Before each release, run the checks in `Documents/システム仕様.md` 9.5: every automated test, the manual checks on the operating systems, reverse proxies, S3 services and browsers, the manual accessibility checks and the similarity check against third-party code. Before the first public release, the copyright holder, the trademark search and the legal review listed there also have to be done. Version 1.0.0 is given when all of these checks pass and the Japanese and English texts are complete.
