# Command reference - SecureHands

The commands of the `secure_hands` executable. `secure_hands <command> --help` shows the same arguments and options on the terminal.

## Basics

```bash
secure_hands <command> [arguments] [options]
```

Most commands run in one of two modes.

- **Local mode** (default): the command works directly on the data directory. Run it on the host of the server, as the user that runs the server.
- **Remote mode** (`--remote`): the command goes through the API of a server, with an API key. Save the site and the key once with `remote login`, or give `--server` and `--api-key-file` each time.

Commands and options that work in only one mode say so below. An argument in `<angle brackets>` is required, and one in `[square brackets]` is optional; `[flags]` stands for the options. Files for passwords and keys hold the value on their first line, and `-` reads it from the standard input.

```bash
secure_hands remote login https://files.example.org
secure_hands --remote file upload ./report.pdf --expires-in 14d --downloads 5
```

### Common options

Every command accepts these options.

| Option | Description |
| --- | --- |
| `-h, --help` | Show context-sensitive help. |
| `--data-dir=DIR` | Data directory (default: the data directory next to the executable; required with "go run") |
| `-q, --quiet` | Print only the result |
| `--json` | Print the result, warnings and errors as JSON |
| `--remote` | Run the command through the API of a server: the site saved by "remote login", or --server with --api-key-file |
| `--server=URL` | Public URL of the server of the remote mode (with --remote and --api-key-file) |
| `--api-key-file=FILE\|-` | File with the API key on its first line (- for the standard input) |
| `--ca-file=FILE` | PEM file of a certificate authority to trust besides those of the system |
| `--allow-http` | Accept plain HTTP to a host that is not a loopback address; the API key and passwords travel unencrypted |

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Normal termination |
| 1 | Other errors |
| 2 | An argument is wrong or missing, the target does not exist, the operation is not possible in the current state, or a confirmation was declined |
| 3 | Wrong settings, data directory, key file, database or lock, or no saved site for the remote mode |
| 4 | Authentication failed or a permission is missing |
| 5 | The server failed, is not running or cannot be reached |
| 6 | A file or directory cannot be read or written |
| 7 | The operation timed out |
| 80 | Unknown command or option, or an option value of the wrong type |

## Contents

- [Setup](#setup)
- [Server](#server)
- [Remote mode](#remote-mode)
- [Password reset](#password-reset)
- [System information](#system-information)
- [Settings](#settings)
- [Statistics and status](#statistics-and-status)
- [Logs](#logs)
- [Users](#users)
- [Groups](#groups)
- [API keys](#api-keys)
- [Files](#files)
- [File request links](#file-request-links)
- [Unfinished uploads](#unfinished-uploads)
- [Your account](#your-account)
- [Imported links](#imported-links)
- [Storage](#storage)
- [Keys](#keys)
- [Maintenance](#maintenance)
- [Version](#version)
- [Licenses](#licenses)

## Setup

### `setup`

Set up the data directory, or change its settings while the server is stopped (local mode only).

```text
secure_hands setup [flags]
```

| Option | Description |
| --- | --- |
| `--public-url=URL` | Public URL of the site: http or https, with an optional port and path |
| `--exposure=direct\|proxy` | How the server is reached: direct (it faces the network) or proxy (behind a reverse proxy) |
| `--listen=ADDR` | Listen address: an IPv4 or IPv6 address (default: 0.0.0.0 for direct, 127.0.0.1 for proxy) |
| `--port=N` | Listen port (default: 8080) |
| `--tls-cert=FILE` | TLS certificate file (PEM) for HTTPS, with --tls-key; direct only, empty for none |
| `--tls-key=FILE` | TLS private key file (PEM), with --tls-cert; direct only, empty for none |
| `--trusted-proxy=CIDR,...` | Reverse proxy whose X-Forwarded-For is used: an IP address or CIDR, repeated or comma-separated; proxy only (default: 127.0.0.1/32,::1/128) |
| `--site-name=NAME` | Site name |
| `--default-language=CODE` | Default language of new users (default: from the OS locale, or ja) |
| `--default-timezone=ZONE` | Default time zone of new users, such as Asia/Tokyo or UTC (default: from the OS, or Asia/Tokyo) |
| `--server-encryption=POLICY` | Server-side encryption policy: disabled, optional_off, optional_on or required |
| `--e2e=POLICY` | End-to-end encryption policy: disabled, optional_off, optional_on or required (only disabled can be chosen while the public URL is not HTTPS) |
| `--storage=local\|s3` | Storage of new uploads: local (the blobs directory of the data directory) or s3 (an S3 compatible service) |
| `--s3-endpoint=URL` | Endpoint of the S3 service: an https URL (http needs --s3-allow-http); empty for AWS |
| `--s3-region=REGION` | Region of the bucket (required with --storage s3) |
| `--s3-bucket=BUCKET` | Bucket (required with --storage s3) |
| `--s3-prefix=PREFIX` | Prefix of the object keys in the bucket |
| `--[no-]s3-path-style` | Use path-style URLs (default: on with --s3-endpoint, off for AWS) |
| `--s3-access-key-id=ID` | Access key ID, with --s3-secret-file; without both, the standard AWS credentials are used |
| `--s3-secret-file=FILE\|-` | File with the secret access key on its first line (- for the standard input) |
| `--s3-allow-http` | Allow an http endpoint (the traffic to the storage is not encrypted) |
| `--s3-ca-file=FILE` | PEM file of CA certificates trusted besides those of the system |
| `--s3-delivery=proxy\|redirect` | Delivery of downloads: proxy (through the server, default) or redirect (presigned URLs for some downloads) |
| `--s3-checksum=when_required\|when_supported` | Checksums of the requests: when_required (default) or when_supported |
| `--skip-check` | Save an S3 storage without the connection check (a warning is shown) |
| `--admin-email=EMAIL` | Login ID (email address) of an administrator to create, with --admin-password-file |
| `--admin-display-name=NAME` | Display name of the administrator (default: the part of the email address before @) |
| `--admin-password-file=FILE\|-` | File with the password of the administrator on its first line (- for the standard input) |
| `--admin-language=CODE` | Language of the administrator (default: the default language of the site) |
| `--admin-timezone=ZONE` | Time zone of the administrator (default: the default time zone of the site) |
| `--no-admin` | Create no administrator (without questions, a new installation needs this or --admin-email) |
| `--set=KEY=VALUE` | Any other setting that is not secret; repeatable |
| `-y, --yes` | Change the public URL without asking for confirmation |

## Server

### `service start`

Start the server in the foreground.

```text
secure_hands service start [flags]
```

| Option | Description |
| --- | --- |
| `--listen=ADDR` | Listen address for this run: an IPv4 or IPv6 address (default: saved setting or 127.0.0.1) |
| `--port=N` | Listen port for this run (default: saved setting or 8080) |

### `service stop`

Stop the running server.

```text
secure_hands service stop
```

### `service status`

Show the status of the running server.

```text
secure_hands service status
```

### `service reload`

Make the running server reload its settings.

```text
secure_hands service reload
```

### `service unblock-ip`

Clear the failed logins of an IP address in the running server.

```text
secure_hands service unblock-ip <address>
```

| Argument | Description |
| --- | --- |
| `<address>` | IPv4 or IPv6 address; an IPv6 address stands for its /64 network |

## Remote mode

### `remote login`

Check and save the site and the API key that --remote uses. Pass the API key with --api-key-file FILE|- or type it on the terminal, a certificate authority with --ca-file, and accept plain HTTP to a host that is not a loopback address with --allow-http. Dates are shown and read in your time zone only when the API key has the me:read scope; without it they are in UTC.

```text
secure_hands remote login <url>
```

| Argument | Description |
| --- | --- |
| `<url>` | Public URL of the site, such as https://files.example.com |

### `remote logout`

Remove the saved site and API key.

```text
secure_hands remote logout
```

### `remote status`

Show the saved site and check the connection.

```text
secure_hands remote status
```

## Password reset

### `password-reset request`

Ask a site to send a password reset email to your login ID.

```text
secure_hands password-reset request <url> <email>
```

| Argument | Description |
| --- | --- |
| `<url>` | Public URL of the site |
| `<email>` | Your login ID (email address) |

### `password-reset complete`

Set a new password with the link of a password reset email. The link works like a password until it expires, so it is read from --url-file or asked on the terminal, never taken as an argument. Completing the reset signs out every session of the account.

```text
secure_hands password-reset complete [flags]
```

| Option | Description |
| --- | --- |
| `--url-file=FILE\|-` | File with the link of the password reset email on its first line (default: ask on the terminal) |
| `--password-file=FILE\|-` | File with the new password on its first line (default: ask twice on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code, when your account uses two-factor authentication (default: ask on the terminal) |
| `--recovery-code-file=FILE\|-` | File with a recovery code of two-factor authentication, used instead of --totp-code |

## System information

### `system info`

Show the version of the server and of its API (in the local mode, of this executable).

```text
secure_hands system info
```

### `system config`

Show the site values that the screens read: site name, upload limits, the values of new file request links, encryption and the available features.

```text
secure_hands system config
```

### `system openapi`

Print the description of the API (OpenAPI).

```text
secure_hands system openapi [flags]
```

| Option | Description |
| --- | --- |
| `-o, --output=FILE` | Write the description to FILE instead of the standard output |

### `system timezones`

List the time zone names that the settings and the accounts accept.

```text
secure_hands system timezones
```

## Settings

### `settings list`

List the settings and their values (a secret setting shows only whether it is set). Sections of --category: general, branding, uploads, hotlink, requests, encryption, security, logs, mail, storage. The storage section has no keys; see storage status.

```text
secure_hands settings list [flags]
```

| Option | Description |
| --- | --- |
| `--category=C` | Only the settings of one section of the settings screen |

### `settings get`

Show the value of one setting.

```text
secure_hands settings get <key>
```

| Argument | Description |
| --- | --- |
| `<key>` | Key of the setting, such as site.name |

### `settings set`

Change settings: every change is checked together and saved at once. A secret setting (such as `smtp.password`) is never given as KEY=VALUE: give it with `--secret-file KEY=PATH`, or as KEY alone to type it on the terminal. `settings schema` shows every setting.

```text
secure_hands settings set [<values> ...] [flags]
```

| Argument | Description |
| --- | --- |
| `[<values> ...]` | A setting and its new value; a secret setting is given as KEY alone and typed on the terminal |

| Option | Description |
| --- | --- |
| `--secret-file=KEY=PATH` | Read the value of a secret setting from the first line of PATH (- for the standard input); repeatable |
| `--dry-run` | Show what saving would do at once (received files deleted, uploads aborted, links stopped, restarts needed) and save nothing |
| `--apply-to-existing` | With logs.ip_mode: also apply the new mode to the IP addresses already stored |
| `-y, --yes` | Do not ask for confirmation of a change of server.public_url |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

Settings for sending mail (SMTP):

| Key | Required | Default |
| --- | --- | --- |
| `smtp.host` | required | (none) (empty: no mail is sent) |
| `smtp.port` | required | 0 (0: 25, 587 or 465 by `smtp.security`) |
| `smtp.security` | required | starttls |
| `smtp.from_address` | required | (none) |
| `smtp.auth` | optional | false |
| `smtp.auth_method` | optional | auto |
| `smtp.username` | required when `smtp.auth=true` | (none) |
| `smtp.password` | required when `smtp.auth=true` | not set |
| `smtp.tls_verify` | optional | true |
| `smtp.ca_file` | optional | (none) |
| `smtp.from_name` | optional | (none) (empty: `site.name`) |
| `smtp.reply_to` | optional | (none) |
| `smtp.envelope_from` | optional | (none) (empty: `smtp.from_address`) |
| `smtp.helo_name` | optional | (none) (empty: host of `server.public_url`) |
| `smtp.timeout_seconds` | optional | 10 |

### `settings reset`

Set settings back to their defaults.

```text
secure_hands settings reset <keys> ... [flags]
```

| Argument | Description |
| --- | --- |
| `<keys> ...` | Settings to set back to their defaults |

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation of a change of server.public_url |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `settings schema`

Show the type, default, range and requirement of every setting.

```text
secure_hands settings schema
```

### `settings test-mail`

Send a test mail with the saved SMTP settings.

```text
secure_hands settings test-mail [flags]
```

| Option | Description |
| --- | --- |
| `--to=ADDRESS` | Recipient (default in the remote mode: your own address; required in the local mode) |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `settings logo set`

Set the logo of the site from a PNG or WebP file of up to 512 KiB.

```text
secure_hands settings logo set <file> [flags]
```

| Argument | Description |
| --- | --- |
| `<file>` | PNG (.png) or WebP (.webp) file of up to 512 KiB |

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `settings logo delete`

Remove the logo of the site; the site name is shown in its place.

```text
secure_hands settings logo delete [flags]
```

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

## Statistics and status

### `stats show`

Show the status of the server: version, memory, disk, storage, counts, mail, log files, transfers and warnings.

```text
secure_hands stats show
```

### `stats usage`

Show the downloads and the uploads of a period by day or by hour. The statistics are saved every few minutes, so the latest minutes may be missing. Days and hours without transfers are left out of the table.

```text
secure_hands stats usage --from=DATE --to=DATE --granularity=day|hour
```

| Option | Description |
| --- | --- |
| `--from=DATE` | Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | End of the period, at most 400 days after --from: RFC 3339 (not included), YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to the end of that day) |
| `--granularity=day\|hour` | Count by day or by hour, in the time zone of the command |

## Logs

### `log list`

List the audit log or the access log, the newest first.

```text
secure_hands log list --kind=audit|access [flags]
```

| Option | Description |
| --- | --- |
| `--kind=audit\|access` | Which log to list |
| `--from=DATE` | Only rows at or after DATE: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | Only rows at or before DATE: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day) |
| `--event=EVENT,...` | Only these events (the actions of the audit log); repeatable or comma-separated |
| `--ip=IP\|CIDR` | Only rows of this IP address or network; rows recorded with a shortened address that overlaps it match too |
| `--file=ID` | Only rows of the file with this ID |
| `--request=ID` | Only rows of the file request link with this ID |
| `--result=success\|failure` | Only successes or only failures (audit log only) |
| `--actor=USER` | Only the operations of this user, by email address or ID (audit log only) |
| `--target-type=TYPE` | Only operations on targets of this type, such as file, user or settings (audit log only) |
| `--target-id=ID` | Only operations on the target with this ID (audit log only) |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |

### `log export`

Export the audit log or the access log as CSV or JSON.

```text
secure_hands log export --kind=audit|access --format=csv|json --output=FILE [flags]
```

| Option | Description |
| --- | --- |
| `--kind=audit\|access` | Which log to export |
| `--from=DATE` | Only rows at or after DATE: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | Only rows at or before DATE: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day) |
| `--event=EVENT,...` | Only these events (the actions of the audit log); repeatable or comma-separated |
| `--ip=IP\|CIDR` | Only rows of this IP address or network; rows recorded with a shortened address that overlaps it match too |
| `--file=ID` | Only rows of the file with this ID |
| `--request=ID` | Only rows of the file request link with this ID |
| `--result=success\|failure` | Only successes or only failures (audit log only) |
| `--actor=USER` | Only the operations of this user, by email address or ID (audit log only) |
| `--target-type=TYPE` | Only operations on targets of this type, such as file, user or settings (audit log only) |
| `--target-id=ID` | Only operations on the target with this ID (audit log only) |
| `--format=csv\|json` | csv (UTF-8 with a BOM, for spreadsheets) or json |
| `-o, --output=FILE` | File to write, or an existing directory to write \<kind>-logs-YYYYMMDD-HHmmss.\<format> in |
| `--force` | Replace an existing file |

### `log purge`

Delete the rows of a log before a time at least 30 days ago.

```text
secure_hands log purge --kind=audit|access --before=DATE [flags]
```

| Option | Description |
| --- | --- |
| `--kind=audit\|access` | Which log to delete from |
| `--before=DATE` | Delete the rows before this time (not included), at least 30 days ago: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (00:00:00 of that day) |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `log access search`

List the access records that match the request.

```text
secure_hands log access search --from=DATE --to=DATE [flags]
```

| Option | Description |
| --- | --- |
| `--from=DATE` | Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | End of the period, included: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day) |
| `--ip=IP\|CIDR` | IP address or network of the person; rows recorded with a shortened address that overlaps it match too |
| `--file=ID` | ID of the file the person used |
| `--request=ID` | ID of the file request link the person used |
| `--event=EVENT,...` | Only these events of the access log; repeatable or comma-separated |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |

### `log access export`

Export the access records that match the request as CSV or JSON.

```text
secure_hands log access export --from=DATE --to=DATE --format=csv|json --output=FILE [flags]
```

| Option | Description |
| --- | --- |
| `--from=DATE` | Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | End of the period, included: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day) |
| `--ip=IP\|CIDR` | IP address or network of the person; rows recorded with a shortened address that overlaps it match too |
| `--file=ID` | ID of the file the person used |
| `--request=ID` | ID of the file request link the person used |
| `--event=EVENT,...` | Only these events of the access log; repeatable or comma-separated |
| `--format=csv\|json` | csv (UTF-8 with a BOM, for spreadsheets) or json |
| `-o, --output=FILE` | File to write, or an existing directory to write \<kind>-logs-YYYYMMDD-HHmmss.\<format> in |
| `--force` | Replace an existing file |

### `log access anonymize`

Remove or shorten the IP addresses of the matching access records, and with --ip of the audit log and the uploads.

```text
secure_hands log access anonymize --from=DATE --to=DATE [flags]
```

| Option | Description |
| --- | --- |
| `--from=DATE` | Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | End of the period, included: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day) |
| `--ip=IP\|CIDR` | IP address or network of the person; rows recorded with a shortened address that overlaps it match too |
| `--file=ID` | ID of the file the person used |
| `--request=ID` | ID of the file request link the person used |
| `--event=EVENT,...` | Only these events of the access log; repeatable or comma-separated |
| `--ip-mode=none\|truncated` | none removes the IP addresses with the user agents, truncated shortens the full addresses (IPv4 to /24, IPv6 to /48) |
| `--dry-run` | Only count the matching records |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `log access delete`

Delete the matching access records, and with --ip remove or shorten the address in the audit log and the uploads.

```text
secure_hands log access delete --from=DATE --to=DATE [flags]
```

| Option | Description |
| --- | --- |
| `--from=DATE` | Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day) |
| `--to=DATE` | End of the period, included: RFC 3339, YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to 23:59:59 of that day) |
| `--ip=IP\|CIDR` | IP address or network of the person; rows recorded with a shortened address that overlaps it match too |
| `--file=ID` | ID of the file the person used |
| `--request=ID` | ID of the file request link the person used |
| `--event=EVENT,...` | Only these events of the access log; repeatable or comma-separated |
| `--ip-mode=none\|truncated` | What happens to the address in the audit log and the uploads: none removes it with the user agent, truncated shortens it (IPv4 to /24, IPv6 to /48) |
| `--dry-run` | Only count the matching records |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

## Users

### `user list`

List the users.

```text
secure_hands user list [flags]
```

| Option | Description |
| --- | --- |
| `--deleted` | List the deleted users only |
| `--q=TEXT` | Only users whose email address or display name contains TEXT |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |

### `user show`

Show a user with the groups, the effective permissions and the storage use.

```text
secure_hands user show <user>
```

| Argument | Description |
| --- | --- |
| `<user>` | Email address or ID of the user |

### `user lookup`

Find an active user by email address.

```text
secure_hands user lookup <email>
```

| Argument | Description |
| --- | --- |
| `<email>` | Email address of the user |

### `user create`

Create a user.

```text
secure_hands user create <email> [flags]
```

| Argument | Description |
| --- | --- |
| `<email>` | Email address (login ID) of the new user |

| Option | Description |
| --- | --- |
| `--display-name=NAME` | Display name (default: the part of the email address before @) |
| `--role=admin\|user` | Role (default: user) |
| `--language=CODE` | Language (default: the site default) |
| `--timezone=ZONE` | Time zone (default: the site default) |
| `--password-file=FILE\|-` | File with the new password on its first line (- for the standard input) |
| `--generate-password` | Generate the password and print it |
| `--[no-]must-change-password` | Ask for a new password at the first login (default: yes) |
| `--quota=SIZE\|default\|unlimited` | Storage limit: a size such as 10GiB, default (the site setting) or unlimited |
| `--grant=P,...` | Direct permissions, repeated or comma-separated (default: the setting users.default_permissions); not with --role admin |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `user update`

Change the email address, display name, role, language, time zone or storage limit of a user.

```text
secure_hands user update <user> [flags]
```

| Argument | Description |
| --- | --- |
| `<user>` | Email address or ID of the user |

| Option | Description |
| --- | --- |
| `--email=ADDRESS` | New email address (login ID), changed without a confirmation email |
| `--display-name=NAME` | New display name |
| `--role=admin\|user` | New role |
| `--language=CODE` | New language |
| `--timezone=ZONE` | New time zone |
| `--quota=SIZE\|default\|unlimited` | Storage limit: a size such as 10GiB, default (the site setting) or unlimited |
| `--accept-e2e-loss` | Accept that end-to-end encrypted received files become unreadable (with --role user) |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `user perm`

Grant or revoke direct permissions of a user, or show them.

```text
secure_hands user perm <user> [flags]
```

| Argument | Description |
| --- | --- |
| `<user>` | Email address or ID of the user |

| Option | Description |
| --- | --- |
| `--grant=P,...` | Permissions to add, repeated or comma-separated |
| `--revoke=P,...` | Permissions to remove, repeated or comma-separated |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `user reissue-password`

Set a new password for a user, who must change it at the next login.

```text
secure_hands user reissue-password <user> [flags]
```

| Argument | Description |
| --- | --- |
| `<user>` | Email address or ID of the user |

| Option | Description |
| --- | --- |
| `--password-file=FILE\|-` | File with the new password on its first line (- for the standard input) |
| `--generate-password` | Generate the password and print it |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `user sessions`

List the browser sessions of a user.

```text
secure_hands user sessions <user>
```

| Argument | Description |
| --- | --- |
| `<user>` | Email address or ID of the user |

### `user revoke-sessions`

Remove the browser sessions of a user, or of every user (--all, local mode only).

```text
secure_hands user revoke-sessions [<user>] [flags]
```

| Argument | Description |
| --- | --- |
| `[<user>]` | Email address or ID of the user |

| Option | Description |
| --- | --- |
| `--all` | Remove the sessions of every user (local mode only) |
| `-y, --yes` | Do not ask for confirmation |

### `user reset-2fa`

Turn off two-factor authentication of a user, or of every user (--all, local mode only).

```text
secure_hands user reset-2fa [<user>] [flags]
```

| Argument | Description |
| --- | --- |
| `[<user>]` | Email address or ID of the user |

| Option | Description |
| --- | --- |
| `--all` | Turn it off for every user (local mode only) |
| `-y, --yes` | Do not ask for confirmation (--all) |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `user unlock`

Clear the failed logins of an email address in the running server (local mode only).

```text
secure_hands user unlock <email>
```

| Argument | Description |
| --- | --- |
| `<email>` | Email address, registered or not |

### `user delete`

Delete a user.

```text
secure_hands user delete <user> [flags]
```

| Argument | Description |
| --- | --- |
| `<user>` | Email address or ID of the user |

| Option | Description |
| --- | --- |
| `--files=delete\|move-to-shared\|transfer` | What to do with the files and links of the user (required when the user owns any) |
| `--to-user=USER` | User who receives the files and links (--files transfer); in the local mode also the user who receives the received files |
| `--to-group=GROUP` | Group that receives the files and links (--files transfer) |
| `--received=delete\|move` | What to do with the files received through the deleted links |
| `--accept-e2e-loss` | Accept that end-to-end encrypted received files become unreadable |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `user anonymize`

Make a deleted user anonymous: remove the address, the display name and the addresses in the audit log of the user. Only a deleted user can be anonymized, and it cannot be undone. The address becomes deleted-\<ID>@anonymized.invalid, the display name is removed, the audit rows of the user show deleted-\<ID> without the IP address and the user agent, and the sessions and API keys of the user are deleted. The user is given by ID only, because the address of a deleted user can belong to another user.

```text
secure_hands user anonymize <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the deleted user (user list --deleted) |

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

## Groups

### `group list`

List the groups.

```text
secure_hands group list [flags]
```

| Option | Description |
| --- | --- |
| `--deleted` | List the deleted groups only |
| `--q=TEXT` | Only groups whose name contains TEXT |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |

### `group show`

Show a group with the state of its end-to-end encryption key.

```text
secure_hands group show <group>
```

| Argument | Description |
| --- | --- |
| `<group>` | Name or ID of the group |

### `group lookup`

Find an active group by name.

```text
secure_hands group lookup <name>
```

| Argument | Description |
| --- | --- |
| `<name>` | Name of the group |

### `group create`

Create a group.

```text
secure_hands group create <name> [flags]
```

| Argument | Description |
| --- | --- |
| `<name>` | Name of the new group |

| Option | Description |
| --- | --- |
| `--description=TEXT` | Description of the group |
| `--grant=P,...` | Permissions of the group, repeated or comma-separated |
| `--member=USER,...` | Members (email address or ID), repeated or comma-separated |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `group update`

Change the name or the description of a group.

```text
secure_hands group update <group> [flags]
```

| Argument | Description |
| --- | --- |
| `<group>` | Name or ID of the group |

| Option | Description |
| --- | --- |
| `--name=NAME` | New name |
| `--description=TEXT` | New description (empty to clear) |

### `group perm`

Grant or revoke permissions of a group, or show them.

```text
secure_hands group perm <group> [flags]
```

| Argument | Description |
| --- | --- |
| `<group>` | Name or ID of the group |

| Option | Description |
| --- | --- |
| `--grant=P,...` | Permissions to add, repeated or comma-separated |
| `--revoke=P,...` | Permissions to remove, repeated or comma-separated |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `group members`

Add or remove members of a group, or list them.

```text
secure_hands group members <group> [flags]
```

| Argument | Description |
| --- | --- |
| `<group>` | Name or ID of the group |

| Option | Description |
| --- | --- |
| `--add=USER,...` | Users to add (email address or ID), repeated or comma-separated |
| `--remove=USER,...` | Users to remove (email address or ID), repeated or comma-separated |
| `--accept-e2e-loss` | Accept that the removal leaves end-to-end encrypted files that nobody can read |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `group delete`

Delete a group.

```text
secure_hands group delete <group> [flags]
```

| Argument | Description |
| --- | --- |
| `<group>` | Name or ID of the group |

| Option | Description |
| --- | --- |
| `--items=delete\|move-to-shared\|transfer` | What to do with the files and links of the group (required when it owns any) |
| `--to-user=USER` | User who receives the files and links (--items transfer); in the local mode also the user who receives the received files |
| `--to-group=GROUP` | Group that receives the files and links (--items transfer) |
| `--received=delete\|move` | What to do with the files received through the deleted links |
| `--accept-e2e-loss` | Accept that end-to-end encrypted received files become unreadable |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

## API keys

### `apikey list`

List the API keys.

```text
secure_hands apikey list [flags]
```

| Option | Description |
| --- | --- |
| `--user=USER` | List the keys of this user (administrators; email address or ID) |
| `--all` | List the keys of every user (administrators) |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |

### `apikey create`

Create an API key and print it once.

```text
secure_hands apikey create <name> [flags]
```

| Argument | Description |
| --- | --- |
| `<name>` | Name of the new key |

| Option | Description |
| --- | --- |
| `--scope=S,...` | Scopes of the key, repeated or comma-separated (at least one) |
| `--expires-in=Nd` | Lifetime in days, such as 90d (default: the setting security.api_key_default_days) |
| `--user=USER` | Owner of the key, an active user (local mode only, where it is required) |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `apikey get`

Show an API key without its full value.

```text
secure_hands apikey get <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the API key |

### `apikey show`

Print the full value of an API key (local mode only).

```text
secure_hands apikey show <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the API key |

### `apikey rename`

Rename an API key.

```text
secure_hands apikey rename <id> <name>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the API key |
| `<name>` | New name |

### `apikey scopes`

Remove scopes of an API key (to widen the scopes, create a new key).

```text
secure_hands apikey scopes --remove=S,... <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the API key |

| Option | Description |
| --- | --- |
| `--remove=S,...` | Scopes to remove, repeated or comma-separated |

### `apikey expire`

Bring the expiration of an API key forward.

```text
secure_hands apikey expire --expires-at=T --expires-in=D <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the API key |

| Option | Description |
| --- | --- |
| `--expires-at=T` | New expiration: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown |
| `--expires-in=D` | New lifetime from now: an integer followed by d (days), h (hours) or m (minutes) |

### `apikey revoke`

Revoke an API key, the keys of a user or every key (the last two in the local mode only).

```text
secure_hands apikey revoke [<id>] [flags]
```

| Argument | Description |
| --- | --- |
| `[<id>]` | ID of the API key |

| Option | Description |
| --- | --- |
| `--all` | Revoke every key in use (local mode only) |
| `--user=USER` | Revoke every key in use of this user (local mode only; email address or ID) |
| `-y, --yes` | Do not ask for confirmation (--all and --user) |

### `apikey delete`

Delete an API key.

```text
secure_hands apikey delete <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the API key |

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation |

## Files

### `file list`

List the files.

```text
secure_hands file list [flags]
```

| Option | Description |
| --- | --- |
| `--q=TEXT` | Words that the names contain |
| `--scope=all\|mine\|group\|shared\|others` | Which files: all that you see (default), your own, those of your groups, the shared area, or those of others |
| `--owner-group=GROUP` | Only the files of this group, a name or ID |
| `--owner=USER` | Only the files of this user, an email address or ID |
| `--uploaded-by=USER` | Only the files uploaded by this user, an email address or ID |
| `--[no-]has-expiry` | Only the files with (or without) an expiration |
| `--expires-within-days=N` | Only the files that expire within N days |
| `--[no-]has-password` | Only the files with (or without) a password |
| `--[no-]has-download-limit` | Only the files with (or without) a download limit |
| `--[no-]has-hotlink` | Only the files with (or without) a hotlink |
| `--remaining-lte=N` | Only the files with at most N downloads left |
| `--[no-]downloaded` | Only the files downloaded at least once (or never) |
| `--[no-]inactive` | Only the files that nobody downloaded for a long time (or the others) |
| `--encryption=LIST,...` | Only these encryptions: none, server, e2e, both (repeated or comma-separated) |
| `--type=LIST,...` | Only these types: image, video, audio, document, archive, other (repeated or comma-separated) |
| `--size-min=SIZE` | Only the files of at least this size, such as 10MiB |
| `--size-max=SIZE` | Only the files of at most this size |
| `--uploaded-from=DATE` | Only the files uploaded on or after this day (YYYY-MM-DD) |
| `--uploaded-to=DATE` | Only the files uploaded on or before this day (YYYY-MM-DD) |
| `--sort=KEY` | Sort by uploaded (default), expires, name, size or downloads |
| `--order=asc\|desc` | Sort order (default: desc for uploaded and downloads, asc for the others) |
| `--filter=NAME` | Start from a saved filter (remote mode only); the other arguments change its conditions |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |
| `--e2e-names` | Open the names and comments of the end-to-end encrypted files with your keys and search those names with --q (remote mode only) |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file show`

Show a file.

```text
secure_hands file show <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file |

| Option | Description |
| --- | --- |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file upload`

Send files; folders are skipped.

```text
secure_hands file upload <path> ... [flags]
```

| Argument | Description |
| --- | --- |
| `<path> ...` | Files to send, or - for the standard input (with --name); directories are skipped |

| Option | Description |
| --- | --- |
| `--owner=USER` | Owner of the new file, an email address or ID (local mode only) |
| `--shared` | Put the new file in the shared area |
| `--owner-group=GROUP` | Group that owns the new file, a name or ID |
| `--name=NAME` | Name of the file (one file only; required for the standard input) |
| `--expires-in=D` | Expire after this time: an integer followed by d, h or m, such as 14d |
| `--expires-at=T` | Expire at this time: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown |
| `--no-expiry` | Never expire |
| `--downloads=N` | Number of downloads allowed |
| `--unlimited` | Allow any number of downloads |
| `--password-file=FILE\|-` | File with the download password on its first line |
| `--[no-]server-encryption` | Encrypt the files on the server, or not (default: the policy of the site) |
| `--parallel=N` | Chunks sent at once: 1 to 4 (default: the setting upload.parallel) |
| `--e2e` | Encrypt the files end to end on this device; the link with its key is shown at the end (remote mode only) |
| `--no-owner-copy` | With --e2e, keep no envelope of the file key for the owner: the link cannot be shown again |
| `--url-out=PATH` | With --e2e, write the links with their keys to this file (readable by you only) instead of the standard output |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |
| `--to-request=URL` | Send the files to this file request link, as anyone who knows its URL (needs neither --remote nor an API key); the link decides the owner, the expiration and the encryption |
| `--request-password-file=FILE\|-` | File with the access password of the link on its first line, with --to-request (default: ask on the terminal) |
| `--comment=TEXT` | Comment on every file sent, with --to-request |
| `--comment-file=FILE\|-` | File with the comment on every file sent, with --to-request |
| `--uploader-token-file=PATH` | File that keeps the token of the person who sent the files, with --to-request: created when missing (readable by you only) and needed by "request my-files" |

### `file download`

Download a file by its ID or by its download link.

```text
secure_hands file download [<target>] [flags]
```

| Argument | Description |
| --- | --- |
| `[<target>]` | ID of the file (local or remote mode), or its download link (the page or the direct link); a link with a key (#k=) goes through --url-file or the terminal |

| Option | Description |
| --- | --- |
| `--url-file=FILE\|-` | File with the download link on its first line (default without ID\|URL: ask on the terminal) |
| `-o, --output=PATH` | Where to write the file: a path, or an existing directory (default: the name of the file in the current directory) |
| `--password-file=FILE\|-` | File with the download password on its first line (default: ask on the terminal) |
| `--force` | Replace an existing file |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file edit`

Change the name, expiration, download limit or password of a file.

```text
secure_hands file edit <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file |

| Option | Description |
| --- | --- |
| `--name=NAME` | New name (of an end-to-end encrypted file: remote mode only, sealed on this device) |
| `--expires-in=D` | Expire after this time: an integer followed by d, h or m, such as 14d |
| `--expires-at=T` | Expire at this time: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown |
| `--no-expiry` | Never expire |
| `--downloads=N` | Number of downloads allowed |
| `--unlimited` | Allow any number of downloads |
| `--password-file=FILE\|-` | File with the new download password on its first line |
| `--no-password` | Remove the download password |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file replace`

Replace the content of a file; its download link stays the same.

```text
secure_hands file replace <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file to replace |

| Option | Description |
| --- | --- |
| `--with-file=PATH` | Replace with this local file, sent as a new upload |
| `--with-id=ID2` | Replace with the content of another file |
| `--name=NAME` | Name after the replacement (default: the name of the new content) |
| `--[no-]server-encryption` | Encrypt the new content on the server, or not (with --with-file; default: the policy of the site) |
| `--parallel=N` | Chunks sent at once with --with-file: 1 to 4 (default: the setting upload.parallel) |
| `--e2e` | Encrypt the new content end to end on this device (remote mode only); an end-to-end encrypted file keeps its key and link, as it does without this argument |
| `--no-e2e` | Replace an end-to-end encrypted file with plain content: its link without the key then reads it (remote mode only) |
| `--new-key` | Encrypt the new content end to end with a new file key: the part of the link after #k= changes (remote mode only) |
| `-y, --yes` | Do not ask for confirmation |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file duplicate`

Copy a file into a new file with links of its own.

```text
secure_hands file duplicate <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file to copy |

| Option | Description |
| --- | --- |
| `--owner=USER` | Owner of the new file, an email address or ID (local mode only) |
| `--shared` | Put the new file in the shared area |
| `--owner-group=GROUP` | Group that owns the new file, a name or ID |
| `--expires-in=D` | Expire after this time: an integer followed by d, h or m, such as 14d |
| `--expires-at=T` | Expire at this time: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown |
| `--no-expiry` | Never expire |
| `--downloads=N` | Number of downloads allowed |
| `--unlimited` | Allow any number of downloads |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file delete`

Delete files; they can be restored during the grace period.

```text
secure_hands file delete <id> ... [flags]
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the files |

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation |

### `file restore`

Restore deleted files during the grace period.

```text
secure_hands file restore <id> ...
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the files |

### `file move-to-shared`

Move files to the shared area.

```text
secure_hands file move-to-shared <id> ...
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the files |

### `file set-owner`

Give files to a user or a group.

```text
secure_hands file set-owner <id> ... [flags]
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the files, then the new owner (an email address or ID) unless --owner-group is given |

| Option | Description |
| --- | --- |
| `--owner-group=GROUP` | Give the files to this group, a name or ID |
| `--accept-e2e-loss` | Accept that end-to-end encrypted received files without a link become unreadable when nobody on the side of the new owner can open them |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file hotlink create`

Create the hotlink of an image or a video and print it (the same one when it exists).

```text
secure_hands file hotlink create <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file |

### `file hotlink delete`

Delete the hotlink of a file.

```text
secure_hands file hotlink delete <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file |

### `file regenerate-links`

Issue new links for a file; the old ones stop working.

```text
secure_hands file regenerate-links <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the file |

| Option | Description |
| --- | --- |
| `--share` | Issue a new download link (the default when neither is given) |
| `--hotlink` | Issue a new hotlink (only for a file that has one) |

### `file reissue-links`

Give new links to the files of a user, a group, the shared area or all of them (local mode only).

```text
secure_hands file reissue-links [flags]
```

| Option | Description |
| --- | --- |
| `--all` | All the files |
| `--shared` | The files of the shared area |
| `--user=USER` | The files that this user owns (not those of the groups of the user), an email address or ID |
| `--group=GROUP` | The files that this group owns, a name or ID |
| `-y, --yes` | Do not ask for confirmation |

### `file url`

Print the links of files, or write the QR code of one.

```text
secure_hands file url <id> ... [flags]
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the files; the links are printed in this order |

| Option | Description |
| --- | --- |
| `--kind=page\|direct\|hotlink` | Which link: the download page (default), the direct download or the hotlink |
| `--url-out=PATH` | Write the links to this file, readable by its owner only, instead of the standard output |
| `--qr` | Also write the QR code of the link as SVG to -o (one ID only) |
| `-o, --output=FILE.svg` | File of the QR code (with --qr) |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `file zip`

Download files as one ZIP archive.

```text
secure_hands file zip --output=FILE <id> ... [flags]
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the files; end-to-end encrypted files are left out |

| Option | Description |
| --- | --- |
| `-o, --output=FILE` | Where to write the ZIP archive |
| `--force` | Replace an existing file |

## File request links

### `request list`

List the file request links.

```text
secure_hands request list [flags]
```

| Option | Description |
| --- | --- |
| `--scope=all\|mine\|group\|member\|shared\|others` | Which links: all that you see (default), your own, those of your groups, those you are a member of, the shared area, or those of others |
| `--owner-group=GROUP` | Only the links of this group, a name or ID |
| `--rekey-suggested` | Only the links whose end-to-end key should be made again |
| `--sort=KEY` | Sort by created (default), expires or title |
| `--order=asc\|desc` | Sort order (default: desc for created, asc for the others) |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |

### `request show`

Show a file request link.

```text
secure_hands request show <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

### `request create`

Create a file request link, through which anyone who knows its URL sends files.

```text
secure_hands request create <title> [flags]
```

| Argument | Description |
| --- | --- |
| `<title>` | Title of the link, shown on its page (1 to 200 characters) |

| Option | Description |
| --- | --- |
| `--note=TEXT` | Note shown on the page of the link (up to 2000 characters) |
| `--expires-in=D` | Expire after this time: an integer followed by d, h or m, such as 14d |
| `--expires-at=T` | Expire at this time: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown |
| `--no-expiry` | Never expire |
| `--max-files=N` | Most files the link accepts (default: the setting requests.max_files) |
| `--unlimited-files` | Accept any number of files (administrators only) |
| `--max-file-size=SIZE` | Largest file the link accepts, such as 2GiB (default: the setting requests.max_file_bytes) |
| `--unlimited-file-size` | Accept files up to the largest size of the site (administrators only) |
| `--[no-]server-encryption` | Encrypt the received files on the server, or not (default: the policy of the site) |
| `--[no-]e2e` | Receive the files with end-to-end encryption, or not (end-to-end encryption needs --remote) |
| `--password-file=FILE\|-` | File with the access password of the link on its first line |
| `--owner=USER` | Owner of the new link, an email address or ID (local mode only) |
| `--shared` | Put the new link in the shared area |
| `--owner-group=GROUP` | Group that owns the new link, a name or ID |
| `--member=USER,...` | Members of the link (email address or ID), repeated or comma-separated |
| `--member-group=GROUP,...` | Groups whose members become members of the link (name or ID), repeated |

### `request edit`

Change the title, note, expiration, limits, encryption or access password of a link.

```text
secure_hands request edit <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--title=TITLE` | New title |
| `--note=TEXT` | New note (empty to remove it) |
| `--expires-in=D` | Expire after this time: an integer followed by d, h or m, such as 14d |
| `--expires-at=T` | Expire at this time: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (the end of the day), without an offset in the time zone of the dates shown |
| `--no-expiry` | Never expire |
| `--max-files=N` | Most files the link accepts (default: the setting requests.max_files) |
| `--unlimited-files` | Accept any number of files (administrators only) |
| `--max-file-size=SIZE` | Largest file the link accepts, such as 2GiB (default: the setting requests.max_file_bytes) |
| `--unlimited-file-size` | Accept files up to the largest size of the site (administrators only) |
| `--[no-]server-encryption` | Encrypt the files received from now on, or not |
| `--[no-]e2e` | Receive the files from now on with end-to-end encryption, or not (end-to-end encryption needs --remote) |
| `--password-file=FILE\|-` | File with the new access password on its first line; uploads in progress go on |
| `--no-password` | Remove the access password |

### `request delete`

Delete a link; it can be restored during the grace period.

```text
secure_hands request delete <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--received=delete\|move` | What to do with the received files of the link (required when it has any): delete them with it, or move them to you (in the local mode to --to-user) as received files without a link |
| `--to-user=USER` | User who receives the received files with --received move (local mode only, and required there) |
| `--accept-e2e-loss` | Accept that moved end-to-end encrypted files which the user who receives them cannot read become unreadable |
| `-y, --yes` | Do not ask for confirmation |

### `request restore`

Restore a deleted link during the grace period.

```text
secure_hands request restore <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

### `request url`

Print the URL of a link.

```text
secure_hands request url <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

### `request regenerate-link`

Give a link a new URL; the old one stops working.

```text
secure_hands request regenerate-link <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

### `request reissue-links`

Give new URLs to the links of a user, a group, the shared area or all of them (local mode only).

```text
secure_hands request reissue-links [flags]
```

| Option | Description |
| --- | --- |
| `--all` | All the links |
| `--shared` | The links of the shared area |
| `--user=USER` | The links that this user owns (not those of the groups of the user), an email address or ID |
| `--group=GROUP` | The links that this group owns, a name or ID |
| `-y, --yes` | Do not ask for confirmation |

### `request files`

List the files received through a link.

```text
secure_hands request files <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--q=TEXT` | Words that the names contain |
| `--encryption=LIST,...` | Only these encryptions: none, server, e2e, both (repeated or comma-separated) |
| `--type=LIST,...` | Only these types: image, video, audio, document, archive, other (repeated or comma-separated) |
| `--size-min=SIZE` | Only the files of at least this size, such as 10MiB |
| `--size-max=SIZE` | Only the files of at most this size |
| `--uploaded-from=DATE` | Only the files received on or after this day (YYYY-MM-DD) |
| `--uploaded-to=DATE` | Only the files received on or before this day (YYYY-MM-DD) |
| `--sort=KEY` | Sort by uploaded (the time received, default), name or size |
| `--order=asc\|desc` | Sort order (default: desc for uploaded, asc for the others) |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |
| `--e2e-names` | Open the names and comments of the end-to-end encrypted files with your keys and search those names with --q (remote mode only) |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `request received`

List the received files across the links, including those whose link was deleted.

```text
secure_hands request received [flags]
```

| Option | Description |
| --- | --- |
| `--request=ID` | Only the files received through this link |
| `--unlinked` | Only the received files without a link (kept when their link was deleted) |
| `--owner-group=GROUP` | Only the received files of this group (of its links, or without a link), a name or ID |
| `--q=TEXT` | Words that the names contain |
| `--encryption=LIST,...` | Only these encryptions: none, server, e2e, both (repeated or comma-separated) |
| `--type=LIST,...` | Only these types: image, video, audio, document, archive, other (repeated or comma-separated) |
| `--size-min=SIZE` | Only the files of at least this size, such as 10MiB |
| `--size-max=SIZE` | Only the files of at most this size |
| `--uploaded-from=DATE` | Only the files received on or after this day (YYYY-MM-DD) |
| `--uploaded-to=DATE` | Only the files received on or before this day (YYYY-MM-DD) |
| `--sort=KEY` | Sort by uploaded (the time received, default), name or size |
| `--order=asc\|desc` | Sort order (default: desc for uploaded, asc for the others) |
| `--limit=N` | Items per page: 1 to 200 (default: 50) |
| `--cursor=C` | Start after the page that printed this next cursor |
| `--with-total` | Also print the number of items |
| `--all-pages` | Fetch every page and print them as one list |
| `--e2e-names` | Open the names and comments of the end-to-end encrypted files with your keys and search those names with --q (remote mode only) |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `request zip`

Download received files of a link as one ZIP archive.

```text
secure_hands request zip --output=FILE <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--file=FILE_ID,...` | Only these received files of the link (default: all of them), repeated or comma-separated |
| `-o, --output=FILE` | Where to write the ZIP archive |
| `--force` | Replace an existing file |

### `request members`

Add and remove the members (users and groups) of a link, or list them.

```text
secure_hands request members <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--add=USER,...` | Users to add (email address or ID), repeated or comma-separated |
| `--remove=USER,...` | Users to remove (email address or ID), repeated or comma-separated |
| `--add-group=GROUP,...` | Groups to add (name or ID), repeated; their members become members of the link |
| `--remove-group=GROUP,...` | Groups to remove (name or ID), repeated |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `request recipients`

List who receives the end-to-end key of a link and whether they hold it.

```text
secure_hands request recipients <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

### `request share-keys`

Hand the end-to-end key of a link to the recipients waiting for it (remote mode only).

```text
secure_hands request share-keys <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `request rekey`

Make a new end-to-end key for links; files received so far keep their key (remote mode only).

```text
secure_hands request rekey <id> ...
```

| Argument | Description |
| --- | --- |
| `<id> ...` | IDs of the links |

### `request move-to-shared`

Move a link to the shared area.

```text
secure_hands request move-to-shared <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |

| Option | Description |
| --- | --- |
| `--accept-e2e-loss` | Accept that nobody can read the end-to-end encrypted files of the link afterwards |

### `request set-owner`

Give a link to a user or a group.

```text
secure_hands request set-owner <id> [<user>] [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the link |
| `[<user>]` | New owner, an email address or ID (or give --owner-group) |

| Option | Description |
| --- | --- |
| `--owner-group=GROUP` | Give the link to this group, a name or ID |
| `--accept-e2e-loss` | Accept that nobody can read the end-to-end encrypted files of the link afterwards |

### `request my-files`

List, download, rename, comment on, delete and restore the files you sent to a link (needs neither --remote nor an API key).

```text
secure_hands request my-files --uploader-token-file=PATH <action> <url> [<id>] [flags]
```

| Argument | Description |
| --- | --- |
| `<action>` | What to do: list the files, or download, edit, delete or restore the file ID |
| `<url>` | URL of the file request link |
| `[<id>]` | ID of the file (from the list), for every action but list |

| Option | Description |
| --- | --- |
| `--uploader-token-file=PATH` | File that "file upload --to-request" wrote with --uploader-token-file |
| `--request-password-file=FILE\|-` | File with the access password of the link on its first line (default: ask on the terminal) |
| `-o, --output=PATH` | Where download writes the file: a path, or an existing directory (default: the name of the file in the current directory) |
| `--force` | Let download replace an existing file |
| `--name=NAME` | New name of the file, with edit |
| `--comment=TEXT` | New comment of the file, with edit (empty to remove it) |
| `--comment-file=FILE\|-` | File with the new comment of the file, with edit |
| `-y, --yes` | Let delete go on without asking for confirmation |

## Unfinished uploads

### `upload list`

List your unfinished uploads (remote mode only).

```text
secure_hands upload list
```

### `upload show`

Show an unfinished upload (remote mode only).

```text
secure_hands upload show <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the upload (upload list) |

### `upload abort`

Cancel an unfinished upload, such as one stopped on another device (remote mode only).

```text
secure_hands upload abort <id>
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the upload (upload list) |

## Your account

### `me show`

Show your account with the groups, the effective permissions and the storage use.

```text
secure_hands me show
```

### `me update`

Change your display name, language, time zone, theme or list display. Filter chips (at most 6): has_expiry, has_password, has_download_limit, expires_within_7d, e2e, server_encrypted, has_hotlink, not_downloaded, images.

```text
secure_hands me update [flags]
```

| Option | Description |
| --- | --- |
| `--display-name=NAME` | New display name |
| `--language=CODE` | New language |
| `--timezone=ZONE` | New time zone |
| `--theme=auto\|light\|dark` | New theme |
| `--chips=LIST` | Filter chips of the file lists, comma-separated (empty for the default chips; the names are listed above) |
| `--[no-]shortcuts` | Enable or disable the keyboard shortcuts of the file lists |

### `me password`

Change your password.

```text
secure_hands me password [flags]
```

| Option | Description |
| --- | --- |
| `--current-password-file=FILE\|-` | File with your current password on its first line (default: ask on the terminal); it also serves as the re-authentication |
| `--password-file=FILE\|-` | File with the new password on its first line (default: ask twice on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code, for the re-authentication |

### `me email change`

Ask to change your email address; a verification code is sent to the new address.

```text
secure_hands me email change <address> [flags]
```

| Argument | Description |
| --- | --- |
| `<address>` | New email address |

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `me email verify`

Confirm the change of your email address with the code sent to the new address.

```text
secure_hands me email verify [flags]
```

| Option | Description |
| --- | --- |
| `--code=CODE` | Verification code from the mail sent to the new address (default: ask on the terminal) |

### `me email cancel`

Cancel the pending change of your email address.

```text
secure_hands me email cancel
```

### `me groups`

List your groups.

```text
secure_hands me groups
```

### `me group-key`

Show the end-to-end key of a group, or make a new generation of it with --rekey.

```text
secure_hands me group-key <group> [flags]
```

| Argument | Description |
| --- | --- |
| `<group>` | Group, a name or ID |

| Option | Description |
| --- | --- |
| `--rekey` | Make a new generation of the key and hand it to every member with an end-to-end key |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `me share-keys`

Hand the end-to-end keys that you hold to the members and recipients waiting for them.

```text
secure_hands me share-keys [flags]
```

| Option | Description |
| --- | --- |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |

### `me e2e status`

Show your end-to-end key.

```text
secure_hands me e2e status
```

### `me e2e init`

Create your end-to-end key; the recovery key is shown only once.

```text
secure_hands me e2e init [flags]
```

| Option | Description |
| --- | --- |
| `--passphrase-file=FILE\|-` | File with the new passphrase on its first line (default: ask twice on the terminal) |
| `--recovery-key-out=PATH` | Write the recovery key to this file (readable by you only) instead of the standard output |

### `me e2e change-passphrase`

Change the passphrase of your end-to-end key.

```text
secure_hands me e2e change-passphrase [flags]
```

| Option | Description |
| --- | --- |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |
| `--new-passphrase-file=FILE\|-` | File with the new passphrase on its first line (default: ask twice on the terminal) |

### `me e2e rotate-recovery-key`

Issue a new recovery key; the earlier one stops working.

```text
secure_hands me e2e rotate-recovery-key [flags]
```

| Option | Description |
| --- | --- |
| `--passphrase-file=FILE\|-` | File with the passphrase of your end-to-end key on its first line (default: ask on the terminal) |
| `--recovery-key-file=FILE\|-` | File with the recovery key of your end-to-end key, used instead of the passphrase |
| `--recovery-key-out=PATH` | Write the new recovery key to this file (readable by you only) instead of the standard output |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `me e2e reset`

Revoke your end-to-end key; what only it could open is lost.

```text
secure_hands me e2e reset [flags]
```

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `me sessions list`

List your browser sessions.

```text
secure_hands me sessions list
```

### `me sessions revoke`

Remove one browser session, or every one with --all (the API keys stay valid).

```text
secure_hands me sessions revoke [<id>] [flags]
```

| Argument | Description |
| --- | --- |
| `[<id>]` | ID of the session |

| Option | Description |
| --- | --- |
| `--all` | Remove every browser session of your account |
| `-y, --yes` | Do not ask for confirmation |

### `me filters list`

List your saved filters of the file list.

```text
secure_hands me filters list
```

### `me filters save`

Save conditions of the file list under a name (file list --filter NAME uses them).

```text
secure_hands me filters save <name> [flags]
```

| Argument | Description |
| --- | --- |
| `<name>` | Name of the saved filter |

| Option | Description |
| --- | --- |
| `--q=TEXT` | Words that the names contain |
| `--scope=all\|mine\|group\|shared\|others` | Which files: all that you see (default), your own, those of your groups, the shared area, or those of others |
| `--owner-group=GROUP` | Only the files of this group, a name or ID |
| `--owner=USER` | Only the files of this user, an email address or ID |
| `--uploaded-by=USER` | Only the files uploaded by this user, an email address or ID |
| `--[no-]has-expiry` | Only the files with (or without) an expiration |
| `--expires-within-days=N` | Only the files that expire within N days |
| `--[no-]has-password` | Only the files with (or without) a password |
| `--[no-]has-download-limit` | Only the files with (or without) a download limit |
| `--[no-]has-hotlink` | Only the files with (or without) a hotlink |
| `--remaining-lte=N` | Only the files with at most N downloads left |
| `--[no-]downloaded` | Only the files downloaded at least once (or never) |
| `--[no-]inactive` | Only the files that nobody downloaded for a long time (or the others) |
| `--encryption=LIST,...` | Only these encryptions: none, server, e2e, both (repeated or comma-separated) |
| `--type=LIST,...` | Only these types: image, video, audio, document, archive, other (repeated or comma-separated) |
| `--size-min=SIZE` | Only the files of at least this size, such as 10MiB |
| `--size-max=SIZE` | Only the files of at most this size |
| `--uploaded-from=DATE` | Only the files uploaded on or after this day (YYYY-MM-DD) |
| `--uploaded-to=DATE` | Only the files uploaded on or before this day (YYYY-MM-DD) |
| `--sort=KEY` | Sort by uploaded (default), expires, name, size or downloads |
| `--order=asc\|desc` | Sort order (default: desc for uploaded and downloads, asc for the others) |

### `me filters rename`

Rename a saved filter.

```text
secure_hands me filters rename <filter> <name>
```

| Argument | Description |
| --- | --- |
| `<filter>` | Name or ID of the saved filter |
| `<name>` | New name |

### `me filters delete`

Delete a saved filter.

```text
secure_hands me filters delete <filter> [flags]
```

| Argument | Description |
| --- | --- |
| `<filter>` | Name or ID of the saved filter |

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation |

### `me 2fa enable`

Turn on two-factor authentication: add the account to an authenticator app and enter one of its codes.

```text
secure_hands me 2fa enable [flags]
```

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with your password, for the re-authentication (default: ask on the terminal) |

### `me 2fa disable`

Turn off two-factor authentication, unless the security policy requires it of you.

```text
secure_hands me 2fa disable [flags]
```

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `me 2fa recovery-codes`

Replace your recovery codes with new ones.

```text
secure_hands me 2fa recovery-codes [flags]
```

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

## Imported links

### `compat status`

Show whether imported links are forwarded (the local mode also shows how many there are).

```text
secure_hands compat status
```

### `compat enable`

Forward imported links to the pages of their files (the setting compat.enabled).

```text
secure_hands compat enable [flags]
```

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `compat disable`

Stop forwarding imported links; their URLs then answer 404.

```text
secure_hands compat disable [flags]
```

| Option | Description |
| --- | --- |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `compat links`

List the imported links and the files they lead to (local mode only).

```text
secure_hands compat links [flags]
```

| Option | Description |
| --- | --- |
| `--kind=download\|hotlink` | Only the links of this kind |
| `--show-ids` | Show the legacy IDs in full (each opens its file: do not share the output) |

## Storage

### `storage status`

List the storages with the number and size of their stored files.

```text
secure_hands storage status
```

### `storage test`

Check the connection to a storage without saving anything.

```text
secure_hands storage test [flags]
```

| Option | Description |
| --- | --- |
| `--storage=local\|s3` | Storage of new uploads: local (the blobs directory of the data directory) or s3 (an S3 compatible service) |
| `--s3-endpoint=URL` | Endpoint of the S3 service: an https URL (http needs --s3-allow-http); empty for AWS |
| `--s3-region=REGION` | Region of the bucket (required with --storage s3) |
| `--s3-bucket=BUCKET` | Bucket (required with --storage s3) |
| `--s3-prefix=PREFIX` | Prefix of the object keys in the bucket |
| `--[no-]s3-path-style` | Use path-style URLs (default: on with --s3-endpoint, off for AWS) |
| `--s3-access-key-id=ID` | Access key ID, with --s3-secret-file; without both, the standard AWS credentials are used |
| `--s3-secret-file=FILE\|-` | File with the secret access key on its first line (- for the standard input) |
| `--s3-allow-http` | Allow an http endpoint (the traffic to the storage is not encrypted) |
| `--s3-ca-file=FILE` | PEM file of CA certificates trusted besides those of the system |
| `--s3-delivery=proxy\|redirect` | Delivery of downloads: proxy (through the server, default) or redirect (presigned URLs for some downloads) |
| `--s3-checksum=when_required\|when_supported` | Checksums of the requests: when_required (default) or when_supported |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `storage set`

Make a storage the storage of new uploads (an S3 storage is checked first).

```text
secure_hands storage set [flags]
```

| Option | Description |
| --- | --- |
| `--storage=local\|s3` | Storage of new uploads: local (the blobs directory of the data directory) or s3 (an S3 compatible service) |
| `--s3-endpoint=URL` | Endpoint of the S3 service: an https URL (http needs --s3-allow-http); empty for AWS |
| `--s3-region=REGION` | Region of the bucket (required with --storage s3) |
| `--s3-bucket=BUCKET` | Bucket (required with --storage s3) |
| `--s3-prefix=PREFIX` | Prefix of the object keys in the bucket |
| `--[no-]s3-path-style` | Use path-style URLs (default: on with --s3-endpoint, off for AWS) |
| `--s3-access-key-id=ID` | Access key ID, with --s3-secret-file; without both, the standard AWS credentials are used |
| `--s3-secret-file=FILE\|-` | File with the secret access key on its first line (- for the standard input) |
| `--s3-allow-http` | Allow an http endpoint (the traffic to the storage is not encrypted) |
| `--s3-ca-file=FILE` | PEM file of CA certificates trusted besides those of the system |
| `--s3-delivery=proxy\|redirect` | Delivery of downloads: proxy (through the server, default) or redirect (presigned URLs for some downloads) |
| `--s3-checksum=when_required\|when_supported` | Checksums of the requests: when_required (default) or when_supported |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |
| `--name=NAME` | Name of a new S3 storage (default: s3-\<ID>) |

### `storage update`

Change the access key or the options of an S3 storage (it is checked first).

```text
secure_hands storage update <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the storage (see storage status) |

| Option | Description |
| --- | --- |
| `--s3-region=REGION` | Region of the bucket |
| `--[no-]s3-path-style` | Use path-style URLs |
| `--s3-access-key-id=ID` | Access key ID |
| `--s3-secret-file=FILE\|-` | File with the secret access key on its first line (- for the standard input) |
| `--s3-standard-credentials` | Remove the access key ID and the secret and use the standard AWS credentials |
| `--s3-ca-file=FILE` | PEM file of CA certificates trusted besides those of the system (empty for none) |
| `--s3-delivery=proxy\|redirect` | Delivery of downloads: proxy (through the server) or redirect (presigned URLs for some downloads) |
| `--s3-checksum=when_required\|when_supported` | Checksums of the requests |
| `--reauth-password-file=FILE\|-` | File with the password of the API key owner, for the re-authentication in the remote mode (default: ask on the terminal) |
| `--totp-code=CODE` | Two-factor authentication code of the API key owner, for the re-authentication in the remote mode |

### `storage encrypt-existing`

Encrypt on the server the stored files that have no server-side encryption (local mode only).

```text
secure_hands storage encrypt-existing [flags]
```

| Option | Description |
| --- | --- |
| `--dry-run` | Only count the files that would be encrypted |

### `storage move`

Move the stored files to another storage while the server may keep running (local mode only).

```text
secure_hands storage move [flags]
```

| Option | Description |
| --- | --- |
| `--to=ID` | ID of the storage to move to (default: the storage of new uploads) |
| `--from=ID` | ID of the storage to move from (default: every storage other than the one moved to) |
| `--dry-run` | Only count the files that would be moved |

### `storage delete`

Delete a storage that holds nothing (local mode only).

```text
secure_hands storage delete <id> [flags]
```

| Argument | Description |
| --- | --- |
| `<id>` | ID of the storage (see storage status) |

| Option | Description |
| --- | --- |
| `-y, --yes` | Do not ask for confirmation |

## Keys

### `key rotate`

Add a new key generation to secret.key and encrypt the stored keys and secrets with it (server stopped, local mode only).

```text
secure_hands key rotate
```

## Maintenance

### `maintenance verify`

Check the database, secret.key and the storages against each other (local mode only).

```text
secure_hands maintenance verify [flags]
```

| Option | Description |
| --- | --- |
| `--fix` | Remove the stored objects and temporary files that nothing refers to, abort the leftover S3 multipart uploads and store the folded file names again |
| `--content` | Read every stored object and compare it with its digest |

### `maintenance backup`

Back up the database while the server may keep running (local mode only).

```text
secure_hands maintenance backup [flags]
```

| Option | Description |
| --- | --- |
| `-o, --output=PATH` | File to create, or a directory to create it in (default: the backups directory of the data directory) |

## Version

### `version`

Show the version of this executable (system info shows the version of the server).

```text
secure_hands version [flags]
```

## Licenses

### `licenses`

Show the license texts.

```text
secure_hands licenses [flags]
```

| Option | Description |
| --- | --- |
| `--file=NAME` | Print only one text: license, notice or third-party |
