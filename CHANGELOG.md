# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `setup` creates a new installation in the data directory, asking for the public URL, how the server is reached (directly or behind a reverse proxy), the listen address and port, an optional TLS certificate, the site name, the default language and time zone (taken from the operating system) and the encryption policies. Every answer can also be given as an argument, so setup can run without questions in scripts.
- Running `setup` again on an installation shows the current values and changes them while the server is stopped; the database is backed up first, nothing is saved when nothing changes, and a change of the public URL asks for confirmation (or `-y`). The key file is never replaced.
- When setup fails or is cancelled, it removes everything it created, so it can simply be run again.
- Setup warns when the public URL does not use HTTPS or has a path, and when the TLS certificate expires within 30 days or does not match the public URL.
- Setup and the server warn when the TLS private key file can be read by other users; the server still starts.
- A warning is printed at start while no active administrator exists.
- The web interface, the API and a `/healthz` health check are served on a single port (default `127.0.0.1:8080`), set with `--listen` and `--port`.
- `service stop`, `service status` and `service reload` reach the running server only through a local socket in the data directory, never over the network.
- The server and the commands refuse to use a data directory or key file that other users can access, and print the command that fixes the permissions.
- Every command accepts `-q` to print only the result and `--json` to print the result, warnings and errors as JSON.
- Running from source with `go run` requires `--data-dir`, so that no data is written into a temporary build directory.
- Before an upgrade changes the database, a backup of it is saved in the `backups` folder of the data directory; the three newest are kept. The upgrade stops without changing anything when there is not enough free disk space for the backup.
- A data directory path that contains `?` or `#` is rejected with a clear message.
- The server refuses to start when `secret.key` does not belong to the database or lacks keys that the database needs, and asks you to restore the matching key file from your backup; it never creates a new key for an existing installation. A missing or unreadable key file stops the server and setup before they upgrade or back up the database.
- Settings are checked when saved and when read: a saved value that is no longer valid is reported and replaced by its default, an invalid `server.*` value stops the server with a message naming the setting, and settings changed by a command are picked up by the running server within about two seconds.
- A warning is printed at start when the public URL does not use HTTPS.
- Time zone names in settings follow the IANA time zone database bundled with the program, so they work even on systems without time zone data.
- The server can run under a sub-path of a domain (for example `https://example.org/share`) by including the path in the public URL; visiting the sub-path without a trailing slash redirects to it.
- Setting a certificate file and a key file makes the server use HTTPS with HTTP/2. Renewed certificate files are picked up without a restart, within a minute or right away with `service reload`; a broken renewal keeps the previous certificate in use and prints a warning.
- Pages are served with strict security headers, including HSTS when the public URL uses HTTPS, and ask search engines not to index the site.
- Requests from other websites that would change data are rejected.
- Pages open in the language of the browser when it is one of the 15 supported languages, and in English otherwise. The browser tab title and link previews show the site name and the kind of page.
- Browsers that cannot run the web interface, or have JavaScript turned off, see a message asking to use a current browser.
- The web interface can be installed as an app under the site name.
- Static files are sent compressed when the browser accepts it, and files that have not changed are not downloaded again. Their content types do not depend on the MIME settings of the host, so the web interface also loads on systems that map `.js` to another type.
- The server writes its own log files in the `logs` folder of the data directory, one folder per kind of log, with a new file each day. They are kept for a number of days that can be set per kind, and older files are deleted automatically.
- When a log file cannot be written (for example because the disk is full), the server keeps running, prints a warning at most every 10 minutes and shows how many lines were lost in `service status`.
- When the server stops because of an error after it has taken the data directory (for example a port in use or a wrong key file), the reason is also written to the error log file.
- Requests that the browser abandons (for example by leaving a page or closing a tab, also while a sign-in waits for a busy server) are not reported in the error log.
- IP addresses in the access and audit records are cleared, and the records themselves deleted, automatically after the retention periods set in the settings.
- `service status` shows when the server next has scheduled work to do. While idle, the server does no background work and writes nothing to disk.
- Pages follow the light or dark appearance of the operating system and switch as soon as it changes, including the browser's address bar color.
- Pages shown in a language other than Japanese or English say at the bottom that they are machine translated.
- SecureHands is licensed under the Apache License 2.0. `licenses` prints the license, the NOTICE and the licenses of the third-party software included in SecureHands (`--file license`, `notice` or `third-party` prints one of them), and the site serves the same texts at `/legal/LICENSE.txt`, `/legal/NOTICE.txt` and `/legal/THIRD_PARTY_LICENSES.txt`.
- Each release archive contains the executable together with the license, the NOTICE and the third-party licenses, and a `SHA256SUMS` file next to the archives lets you verify a download.
- Security vulnerabilities can be reported privately through GitHub; `SECURITY.md` describes the process, the response times and the format of API keys for secret scanners.
- The whole API is described in OpenAPI 3.1 format at `/api/v1/openapi.json`, for signed-in users and API keys. For every operation it states whether it needs signing in, which API key scope it needs and which command does the same from the command line.
- Signed-in browser sessions end after 7 days without use and after 30 days at the latest (both are settings); shortening either setting also shortens the sessions that are already open. The session cookie is renewed in the background every 12 hours, and requests from other tabs keep working during the switch.
- Passwords are stored with Argon2id. When too many password checks run at the same time, the server answers that it is busy and asks to try again in a few seconds instead of slowing down for everyone.
- After 10 failed sign-ins or password confirmations within 15 minutes (both numbers are settings), further attempts from the same IP address or for the same account are refused until the 15 minutes are over. Failed API keys are refused for 10 minutes after 20 failures in a minute from one IP address, and each API key can make up to 50 requests per second (200 in a burst).
- Every failed sign-in or API key is written to `logs/auth/auth.log` with the client IP address, in a fixed format that tools such as fail2ban can match; the log never contains e-mail addresses or passwords.
- Behind a reverse proxy, the client IP address is read from `X-Forwarded-For` only when the request comes from a trusted proxy (`server.trusted_proxies`, by default the local machine).
- Sensitive operations need the password again when the last sign-in or confirmation is more than 10 minutes old. API keys send the password with every sensitive operation.
- Signing in and out works through the API with an email address and password. Every failed sign-in gets the same answer, so it does not reveal whether an address is registered, and signing out also clears the pages the browser cached.
- Administrators can list, search, create, edit and delete users through the API. A new user can get a generated one-time password and be asked to choose a new password at the first sign-in; permissions can be set per user; a reissued password signs the user out everywhere. Deleted users stay visible in their own list and can no longer be changed. The last active administrator cannot be demoted or deleted, and administrators change their own email address and password in their personal settings, not in user management.
- Signed-in users can change their display name, language, time zone, theme and list preferences, change their password (which signs out their other sessions), and see and end their sessions. While no mail server is set up, changing one's own email address asks the user to contact an administrator.
- Users who belong to a group, own a file request, or may create file requests or view shared or other users' files can look up a user by email address, up to 30 lookups per minute.
- Administrators can create, rename, describe and delete groups through the API, set their permissions, and add or remove members by user ID or email address. Members get the permissions of their groups in addition to their own from their next request on, and lose them just as quickly when removed, without their API keys being revoked. Groups contain users only and cannot be given the administrator role. Group names are unique regardless of letter case and full-width characters; the name of a deleted group can be used again.
- Users can list the groups they belong to, with the members and permissions of each, and users who can look up users can also find a group by its exact name. Finding one's own group does not count against the lookup limit.
- An administrator who has just been demoted or deleted can no longer change users or groups, even from a session or API key that was already open.
- API keys can only do what their scopes allow; other requests are refused with the missing scope named.
- Sign-ins, sign-outs, password confirmations and changes to users, groups and sessions are recorded in the audit log, in the database and as one JSON line per event in `logs/audit/`. The audit log never contains passwords, and the file never contains e-mail addresses.
- Expired sessions are removed automatically, and API keys that expired or were revoked are deleted 90 days later.
- The operations guide includes a fail2ban filter and jail for the authentication log, and explains how to lift a sign-in lockout and how an administrator who forgot the password gets back in.
- Users with the API key permission can create API keys through the API, choosing a name, the scopes and an expiry (90 days by default, at most 365 days; both limits are settings). The full key is shown only once, right after it is created; afterwards only its first characters are shown. Creating a key asks for the password again.
- API keys can be renamed, given fewer scopes or an earlier expiry, revoked and deleted, also by owners who may no longer create keys. Administrators can list every key and revoke any key. A key created with another API key gets no more scopes and no later expiry than that key.
- API keys that are revoked, expired or belong to a deleted user are refused with the reason (revoked or expired). The time a key was last used is shown, updated at most every five minutes.
- Creating, changing, revoking, deleting and showing API keys is recorded in the audit log. Changes made from the command line on the server itself record the operating system user who ran the command.
- Open pages are notified within moments when users, groups, API keys, the settings or the own account change, and when the session ends, so they can refresh what they show. A browser can keep up to 10 such connections per user. After `service reload` (as after changes made from the command line on the server), every open page refreshes. `service status` shows how many pages are connected.
- The operations guide explains how to set up nginx and Apache for these notifications and recommends short expiry and only the needed scopes for administrator API keys.
- `setup` creates the first administrator: it asks for the login (email address), display name, password, language and time zone, or takes them from `--admin-email` and `--admin-password-file` (plus optional `--admin-display-name`, `--admin-language` and `--admin-timezone`); `--no-admin` skips it. Running setup again can add another administrator.
- The next steps printed after setup say where to sign in as the new administrator, or give the command that creates one. The warning printed at start while no active administrator exists also gives that command.
- The `user`, `group` and `apikey` commands manage users, groups and API keys from the command line with the same rules as the web interface. On the server's host they work directly on the data directory, also while the server runs, and the audit log records the operating system user who ran them.
- On the server's host, `user revoke-sessions --all` signs out every browser session, `apikey revoke --all` and `apikey revoke --user USER` revoke the API keys of everyone or of one user, `apikey show` shows a key in full again, `user unlock` lifts the sign-in lockout of an email address and `service unblock-ip` lifts it for an IP address (for IPv6, its /64 network). Commands that delete or revoke many things ask for confirmation unless `-y` is given.
- `secure_hands remote login URL` saves a site and an API key in a file only you can read; adding `--remote` to a command then runs it through the API from any machine. `remote status` checks the connection and `remote logout` forgets it; `--remote --server URL --api-key-file FILE` uses a site without saving it.
- From another machine, plain HTTP is refused unless `--allow-http` is given (with a warning), `--ca-file` trusts a private certificate authority, and sensitive operations ask for the password of the API key owner or read it from `--reauth-password-file`.
- The `me` commands let the owner of the API key see and change their account, change their password, request or cancel a change of their email address, list their groups and end their browser sessions.
- `system info` shows the version of the server, `system openapi` saves the API description to a file and `system timezones` lists the available time zones.
- Dates are shown, and dates without an offset are read, in your own time zone when the API key has the `me:read` scope, otherwise in UTC with a warning. Lists can be paged with `--limit` and `--cursor`, counted with `--with-total`, or fetched whole with `--all-pages`.
- When a server is older than the command line and lacks an operation, the command names the server version and asks you to update the server.
- Audit log files written by commands on the server's host are deleted after their retention period like the files the server writes.
- The web interface has a sign-in page that asks for the login ID and password. After signing in you return to the page you first opened, and a user whose password was set by an administrator chooses a new one before anything else.
- After signing in, a menu (a drawer on small screens) leads to the files, the API keys and, for administrators, users and groups, and shows the version and links to the API description and the licenses. The user menu switches the theme and signs out; signing out in one tab signs out every open tab.
- In the personal settings you can change your display name, language, time zone and theme, which apply right away and on every device you sign in to, see your role, storage use, effective permissions and groups, change your password and sign out your other browser sessions. Without a mail server, the page tells you how to have your email address changed.
- The API keys page creates keys from ready-made sets of scopes or chosen scopes with an expiry, shows the full key only once, and renames, narrows, revokes and deletes keys. Administrators can also see the keys of every user.
- Administrators can manage users in the web interface: search, create them with a generated or chosen initial password (shown only once), change their profile, role, permissions and groups, reissue passwords, sign them out and delete them, choosing whether their files are deleted, moved to shared or handed to another user or group.
- Administrators can manage groups in the web interface: create them with first members, rename and describe them, set their permissions, add and remove members and delete them.
- When an operation needs your password again, a dialog asks for it and the operation then continues.
- Open pages update by themselves when something changes, with a single connection per browser however many tabs are open, and reconnect after an interruption.
- `system config` shows the site values that the web interface uses (site name, upload limits, encryption and available features), on the server's host or through the API.
